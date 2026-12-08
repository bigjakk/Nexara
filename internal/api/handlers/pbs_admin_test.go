package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// newPBSAdminHarness is newPBSUPIDHarness with the server page's administration
// routes mounted. Their parameter mirrors are loose: the declarations' own
// limits are registry_pbs_admin.go's, not the handler's.
func newPBSAdminHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()
	h := newPBSUPIDHarness(t)
	text := apischema.Property{Type: apischema.String, Optional: true}
	h.mount(http.MethodGet, "/services", nil, h.handler.GetPBSServices)
	h.mount(http.MethodPost, "/services/:service/:action", apischema.Properties{
		"service": {Type: apischema.String}, "action": {Type: apischema.String},
	}, h.handler.RunPBSService)
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	h.mount(http.MethodGet, "/journal", apischema.Properties{
		"priority": text, "service": text, "unit": text, "since": text, "until": text,
		"startcursor": text, "endcursor": text, "lastentries": {Type: apischema.Integer, Optional: true},
		"kernel": flag, "structured": flag, "identifiers": flag, "units": flag,
	}, h.handler.GetPBSJournal)
	h.mount(http.MethodGet, "/syslog", apischema.Properties{
		"since": text, "until": text, "service": text,
		"start": {Type: apischema.Integer, Optional: true, Default: -1},
		"limit": {Type: apischema.Integer, Optional: true, Default: 500},
	}, h.handler.GetPBSSyslog)
	h.mount(http.MethodGet, "/packages", nil, h.handler.GetPBSPackages)
	h.mount(http.MethodPost, "/packages/refresh", apischema.Properties{"notify": flag, "quiet": flag}, h.handler.RefreshPBSPackages)
	h.mount(http.MethodGet, "/packages/versions", nil, h.handler.GetPBSPackageVersions)
	h.mount(http.MethodGet, "/packages/changelog", apischema.Properties{"name": text, "version": text}, h.handler.GetPBSPackageChangelog)
	h.mount(http.MethodGet, "/packages/changelogs", nil, h.handler.GetPBSPackageChangelogs)
	repo := apischema.Properties{
		"path": text, "digest": text, "handle": text,
		"index":   {Type: apischema.Integer, Optional: true},
		"enabled": flag,
	}
	h.mount(http.MethodGet, "/apt/repositories", nil, h.handler.GetPBSAptRepositories)
	h.mount(http.MethodPut, "/apt/repositories", repo, h.handler.AddPBSAptRepository)
	h.mount(http.MethodPost, "/apt/repositories", repo, h.handler.SetPBSAptRepository)
	return h
}

// A service action goes to the service's own path on the server, and PBS runs
// it as a task: the dispatch leaves a task_history row of the server and an audit
// entry that names the service. The lab PBS allows none of it, so this is the one
// proof that the call reaches PBS as PBS's GUI sends it.
func TestPBSServiceActionIsPostedToTheServiceAndTracked(t *testing.T) {
	t.Parallel()
	tests := []struct {
		action, service, description string
	}{
		{"reload", "proxmox-backup-proxy", "Reload service proxmox-backup-proxy"},
		{"stop", "chrony", "Stop service chrony"},
	}
	t.Run("a unit PBS does not list is refused before PBS is asked", func(t *testing.T) {
		t.Parallel()
		h := newPBSAdminHarness(t)
		if status, _ := h.call(t, http.MethodPost, "/services/poweroff.target/start", ""); status != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", status)
		}
		if calls := h.capture.received(); len(calls) != 0 {
			t.Errorf("PBS was asked %v, want nothing", calls)
		}
	})
	for _, tt := range tests {
		t.Run(tt.action+" "+tt.service, func(t *testing.T) {
			t.Parallel()
			h := newPBSAdminHarness(t)
			status, body := h.call(t, http.MethodPost, "/services/"+tt.service+"/"+tt.action, "")
			if status != http.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}
			calls := h.capture.received()
			if len(calls) != 1 || calls[0].Method != http.MethodPost ||
				calls[0].Target != "/api2/json/nodes/localhost/services/"+tt.service+"/"+tt.action {
				t.Fatalf("PBS received %v, want one POST to the service's own path", calls)
			}
			rows := h.dbtx.queried("InsertPBSTaskHistory")
			if len(rows) != 1 {
				t.Fatalf("the action wrote %d task_history rows, want 1", len(rows))
			}
			got := []any{rows[0][0], rows[0][2], rows[0][3]}
			want := []any{pgtype.UUID{Bytes: h.pbsID, Valid: true}, pbsUPIDSample, tt.description}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("row (server, upid, description) = %v, want %v", got, want)
			}
			audits := h.dbtx.auditInserts(t)
			if len(audits) != 1 || audits[0].Action != "pbs_service_"+tt.action {
				t.Fatalf("audit rows = %v, want one pbs_service_%s", audits, tt.action)
			}
			var details map[string]any
			if err := json.Unmarshal(audits[0].Details, &details); err != nil || details["service"] != tt.service {
				t.Errorf("details = %s, want the service %q named", audits[0].Details, tt.service)
			}
		})
	}
}

// The journal's filters are PBS 4.2.3's: an older server refuses them as unknown
// parameters, so a server known to be older is not asked, and the plain read it
// does have still goes through.
func TestPBSJournalFiltersAreRefusedBeforeAnOlderServerIsAsked(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, query string
		wantStatus  int
		wantTarget  string // "" when PBS must not be asked for the journal
	}{
		{"a filter on 4.1", "?priority=3", http.StatusBadRequest, ""},
		{"structured on 4.1", "?structured=true", http.StatusBadRequest, ""},
		{"a plain read on 4.1", "", http.StatusOK, "/api2/json/nodes/localhost/journal?lastentries=500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSAdminHarness(t)
			h.answer(http.MethodGet, "/version", pbsData(`{"version":"4.1","release":"12","repoid":"0123abcd"}`))
			h.answer(http.MethodGet, "/journal", pbsData(`["line one","line two"]`))
			status, body := h.call(t, http.MethodGet, "/journal"+tt.query, "")
			if status != tt.wantStatus {
				t.Fatalf("status = %d (%s), want %d", status, body, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusBadRequest && !strings.Contains(body, "4.2.3") {
				t.Errorf("the refusal %q does not name the release that has the filters", body)
			}
			var asked string
			for _, target := range h.capture.seen() {
				if strings.Contains(target, "/journal") {
					asked = target
				}
			}
			if asked != tt.wantTarget {
				t.Errorf("PBS was asked for the journal as %q, want %q", asked, tt.wantTarget)
			}
		})
	}
}

// A relative syslog window is rendered in the clock PBS keeps: its own time
// answer decides the offset, so "an hour ago" is the wall clock of a server that
// is ahead of UTC, not UTC's.
func TestPBSSyslogRendersARelativeWindowInTheServersClock(t *testing.T) {
	t.Parallel()
	const offset = 19800 // +05:30
	h := newPBSAdminHarness(t)
	now := time.Now().Unix()
	h.answer(http.MethodGet, "/nodes/localhost/time",
		pbsData(fmt.Sprintf(`{"timezone":"zone01","time":%d,"localtime":%d}`, now, now+offset)))
	h.answer(http.MethodGet, "/nodes/localhost/syslog", pbsData(`[{"n":1,"t":"line"}]`))
	if status, body := h.call(t, http.MethodGet, "/syslog?since=-1h&start=0&limit=50", ""); status != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", status, body)
	}
	after := time.Now().Unix()
	var since string
	for _, target := range h.capture.seen() {
		if _, q, ok := strings.Cut(target, "/syslog?"); ok {
			v, _ := url.ParseQuery(q)
			since = v.Get("since")
		}
	}
	wall := func(at int64) string {
		return time.Unix(at-3600+offset, 0).UTC().Format("2006-01-02 15:04")
	}
	if !strings.HasPrefix(since, wall(now)) && !strings.HasPrefix(since, wall(after)) {
		t.Fatalf("since = %q, want an hour ago on the server's clock (%s)", since, wall(now))
	}
	if h.capture.seen()[0] != "/api2/json/nodes/localhost/time" {
		t.Errorf("the clock was not read first: %v", h.capture.seen())
	}
}

// PBS's journal can hold a secret (a failed notification test's error text), so
// its two readers need manage:pbs: view:pbs alone is refused before PBS is asked.
func TestPBSJournalAndSyslogNeedManagePBS(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/journal", "/syslog"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			h := newPBSAdminHarness(t)
			h.engine = newGrantEngine("view:pbs")
			if status, body := h.call(t, http.MethodGet, path, ""); status != http.StatusForbidden {
				t.Fatalf("view:pbs only: status %d (%s), want 403", status, body)
			}
			if calls := h.capture.received(); len(calls) > 0 {
				t.Errorf("PBS was asked %d times for a refused read", len(calls))
			}
		})
	}
}

// Refresh is apt-get update on the server, a PBS task (aptupdate) that is tracked
// as one. It reaches PBS with no parameters unless the caller sent one, and the
// lab PBS takes no refresh from a test, so this is the proof of its wire shape.
func TestPBSPackageRefreshPostsNoParametersAndTracksTheTask(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:aptupdate::root@pam:"
	tests := []struct {
		name, body string
		wantForm   map[string][]string
	}{
		{"no parameters", "", map[string][]string{}},
		{"notify", `{"notify":true}`, map[string][]string{"notify": {"1"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSAdminHarness(t)
			h.answer(http.MethodPost, "/apt/update", pbsData(`"`+upid+`"`))
			status, body := h.call(t, http.MethodPost, "/packages/refresh", tt.body)
			if status != http.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}
			calls := h.capture.received()
			if len(calls) != 1 || calls[0].Method != http.MethodPost ||
				calls[0].Target != "/api2/json/nodes/localhost/apt/update" {
				t.Fatalf("PBS received %v, want one POST to apt/update", calls)
			}
			if got := map[string][]string(calls[0].Form); !reflect.DeepEqual(got, tt.wantForm) {
				t.Errorf("PBS was sent %v, want %v", got, tt.wantForm)
			}
			rows := h.dbtx.queried("InsertPBSTaskHistory")
			if len(rows) != 1 || rows[0][2] != upid || rows[0][5] != "aptupdate" {
				t.Fatalf("task rows = %v, want one aptupdate task of %s", rows, upid)
			}
			if audits := h.dbtx.auditInserts(t); len(audits) != 1 || audits[0].Action != "pbs_apt_update" {
				t.Errorf("audit rows = %v, want one pbs_apt_update", audits)
			}
		})
	}
}

// A package's changelog is the text PBS answers (its schema says UPID, its body
// is the text), asked for by name and version. All changelogs is a newer call:
// a PBS without it answers 404 or 501, which is "not offered", never a failure.
func TestPBSChangelogsAreTextAndAMissingCallIsNotOffered(t *testing.T) {
	t.Parallel()
	h := newPBSAdminHarness(t)
	h.answer(http.MethodGet, "/apt/changelog", pbsData(`"pve (2.0) trixie; urgency=medium"`))
	status, body := h.call(t, http.MethodGet, "/packages/changelog?name=libc6&version=2.0", "")
	if status != http.StatusOK || !strings.Contains(body, `"changelog":"pve (2.0) trixie; urgency=medium"`) {
		t.Fatalf("changelog = %d %s, want PBS's text", status, body)
	}
	if got := h.capture.only(t); got != "/api2/json/nodes/localhost/apt/changelog?name=libc6&version=2.0" {
		t.Errorf("PBS was asked %q", got)
	}

	for _, refusal := range []pbsAnswer{
		pbsRefusal(http.StatusNotFound, "Path '/nodes/localhost/apt/update-changelogs' not found."),
		pbsRefusal(http.StatusNotImplemented, "Method 'GET /nodes/localhost/apt/update-changelogs' not implemented"),
	} {
		other := newPBSAdminHarness(t)
		other.answer(http.MethodGet, "/apt/update-changelogs", refusal)
		status, body := other.call(t, http.MethodGet, "/packages/changelogs", "")
		if status != http.StatusOK || !strings.Contains(body, `"offered":false`) || !strings.Contains(body, `"items":[]`) {
			t.Errorf("a %d from PBS answered %d %s, want 200 with offered false", refusal.status, status, body)
		}
	}
}

// A repository change reaches PBS as PBS's GUI sends it, the file, the entry's
// index, the new state and the digest of the read, and is audited under the
// server. PBS answers a stale digest with its own sentence, which is a 409.
func TestPBSAptRepositoryChangeSendsTheDigestAndAStaleOneIs409(t *testing.T) {
	t.Parallel()
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	h := newPBSAdminHarness(t)
	body := `{"path":"/etc/apt/sources.list.d/pbs-enterprise.sources","index":0,"enabled":false,"digest":"` + digest + `"}`
	if status, out := h.call(t, http.MethodPost, "/apt/repositories", body); status != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", status, out)
	}
	calls := h.capture.received()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Target != "/api2/json/nodes/localhost/apt/repositories" {
		t.Fatalf("PBS received %v, want one POST to apt/repositories", calls)
	}
	want := map[string][]string{
		"path": {"/etc/apt/sources.list.d/pbs-enterprise.sources"}, "index": {"0"},
		"enabled": {"false"}, "digest": {digest},
	}
	if !reflect.DeepEqual(map[string][]string(calls[0].Form), want) {
		t.Errorf("PBS was sent %v, want %v", calls[0].Form, want)
	}
	if audits := h.dbtx.auditInserts(t); len(audits) != 1 || audits[0].Action != "pbs_apt_repository_changed" {
		t.Errorf("audit rows = %v, want one pbs_apt_repository_changed", audits)
	}

	h.answer(http.MethodPut, "/apt/repositories", pbsRefusal(http.StatusBadRequest,
		"detected modified configuration - file changed by other user? Try again."))
	status, out := h.call(t, http.MethodPut, "/apt/repositories", `{"handle":"no-subscription","digest":"`+digest+`"}`)
	if status != http.StatusConflict {
		t.Errorf("a stale digest answered %d %s, want 409", status, out)
	}
}
