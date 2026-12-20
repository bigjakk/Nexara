package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// pbsJobMirror mirrors a job route's parameters (registry_pbs_jobs.go), for
// the reason pbsTaskUPIDMirror gives: kind is verify or prune.
func pbsJobMirror(kind, route string) apischema.Properties {
	text := apischema.Property{Type: apischema.String, Optional: true}
	number := apischema.Property{Type: apischema.Integer, Optional: true}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	props := apischema.Properties{"job_id": {Type: apischema.String}}
	switch route {
	case "read", "run":
		return props
	case "removal":
		props["digest"] = text
		return props
	}
	for _, key := range []string{"store", "ns", "schedule", "comment"} {
		props[key] = text
	}
	props["max-depth"] = number
	if kind == "verify" {
		props["outdated-after"], props["read-threads"], props["verify-threads"] = number, number, number
		props["ignore-verified"] = flag
	} else {
		for _, keep := range []string{"last", "hourly", "daily", "weekly", "monthly", "yearly"} {
			props["keep-"+keep] = number
		}
		props["disable"] = flag
	}
	if route == "create" {
		props["job_id"] = text
		return props
	}
	props["delete"] = apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	props["digest"] = text
	return props
}

// newPBSJobHarness is newPBSHarness with every job route mounted.
func newPBSJobHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/prune-jobs", apischema.Properties{
		"store": {Type: apischema.String, Optional: true},
	}, h.handler.ListPruneJobs)
	for _, kind := range []string{"verify", "prune"} {
		base := "/" + kind + "-jobs"
		create, read, update, remove := h.handler.CreateVerifyJob, h.handler.GetVerifyJob,
			h.handler.UpdateVerifyJob, h.handler.DeleteVerifyJob
		if kind == "prune" {
			create, read, update, remove = h.handler.CreatePruneJob, h.handler.GetPruneJob,
				h.handler.UpdatePruneJob, h.handler.DeletePruneJob
			h.mount(http.MethodPost, base+"/:job_id/run", pbsJobMirror(kind, "run"), h.handler.RunPruneJob)
		}
		h.mount(http.MethodPost, base, pbsJobMirror(kind, "create"), create)
		h.mount(http.MethodGet, base+"/:job_id", pbsJobMirror(kind, "read"), read)
		h.mount(http.MethodPut, base+"/:job_id", pbsJobMirror(kind, "change"), update)
		h.mount(http.MethodDelete, base+"/:job_id", pbsJobMirror(kind, "removal"), remove)
	}
	return h
}

// pbsJobRoute is one route a job test mounts, and what PBS answers it.
type pbsJobRoute struct {
	method, suffix string
	answers        []pbsAnswer
}

// A verify or prune job's create, read, change, removal and a prune job's run
// reach PBS's /config/{verify,prune} and /admin/prune in its own names, sending
// only what was named (a root ns as a delete) and the digest. A verify job's
// row is written from PBS's read-back, and the audit row names the job and only
// what the change moved, or every sent field, unverified, when the job could
// not be read first. A stale digest is a 409 that records nothing.
func TestPBSJobConfigReachesPBS(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	const id, pruneID = "v-0000000a-0001", "s-0000000a-0001"
	const target, pruneTarget = "/api2/json/config/verify/" + id, "/api2/json/config/prune/" + pruneID
	before := `{"id":"` + id + `","store":"datastore01","ns":"ns01","max-depth":0,"ignore-verified":true,` +
		`"outdated-after":30,"schedule":"daily","comment":"old"}`
	after := `{"id":"` + id + `","store":"datastore01","max-depth":0,"ignore-verified":true,` +
		`"outdated-after":30,"schedule":"daily","comment":"new","read-threads":2}`
	change := `{"comment":"new","ns":"","read-threads":2,"schedule":"daily","digest":"` + digest + `"}`
	changeForm := url.Values{"comment": {"new"}, "schedule": {"daily"}, "read-threads": {"2"},
		"delete": {"ns"}, "digest": {digest}}
	pruneJob := `{"id":"` + pruneID + `","store":"datastore01","ns":"ns01","max-depth":0,"schedule":"daily",` +
		`"disable":true,"keep-last":5,"keep-daily":7}`
	stale := pbsRefusal(http.StatusBadRequest, "detected modified configuration - file changed by other user? Try again.")
	job := func(jobID, jobType string, more map[string]any) map[string]any {
		details := map[string]any{"job_id": jobID, "job_type": jobType, "resource_name": jobID, "datastore": "datastore01"}
		for k, v := range more {
			details[k] = v
		}
		return details
	}
	for _, tt := range []struct {
		name, method, path, body string
		pbs                      []pbsJobRoute
		status                   int
		answer                   string // the body, when it is asserted
		calls                    []pbsCall
		action                   string
		details                  map[string]any
		row                      string // the config a verify job's row is written with
		removed                  bool
	}{
		{
			name: "verify create", method: http.MethodPost, path: "/verify-jobs",
			body: `{"job_id":"` + id + `","store":"datastore01","ns":"ns01","max-depth":0,"ignore-verified":false,` +
				`"read-threads":2,"schedule":"daily"}`,
			pbs: []pbsJobRoute{{http.MethodPost, "/config/verify", []pbsAnswer{pbsData("null")}},
				{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(after, digest)}}},
			status: http.StatusOK, answer: `{"id":"` + id + `","status":"created"}`,
			calls: []pbsCall{{Method: http.MethodPost, Target: "/api2/json/config/verify", Form: url.Values{"id": {id},
				"store": {"datastore01"}, "ns": {"ns01"}, "max-depth": {"0"}, "ignore-verified": {"0"},
				"read-threads": {"2"}, "schedule": {"daily"}}}, {Method: http.MethodGet, Target: target}},
			action: "verify_job_created",
			details: job(id, "verify", map[string]any{"ns": "ns01", "schedule": "daily",
				"fields": []any{"ignore-verified", "max-depth", "ns", "read-threads", "schedule", "store"}}),
			row: after,
		},
		{
			name: "verify change", method: http.MethodPut, path: "/verify-jobs/" + id, body: change,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(before, digest), pbsData(after, digest)}},
				{http.MethodPut, "/config/verify/" + id, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodGet, Target: target},
				{Method: http.MethodPut, Target: target, Form: changeForm}, {Method: http.MethodGet, Target: target}},
			action:  "verify_job_updated",
			details: job(id, "verify", map[string]any{"ns": "", "schedule": "daily", "fields": []any{"comment", "ns", "read-threads"}}),
			row:     after,
		},
		{
			name: "verify change of a job PBS would not show first", method: http.MethodPut, path: "/verify-jobs/" + id, body: change,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsRefusal(http.StatusForbidden, "permission check failed"), pbsData(after, digest)}},
				{http.MethodPut, "/config/verify/" + id, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodGet, Target: target},
				{Method: http.MethodPut, Target: target, Form: changeForm}, {Method: http.MethodGet, Target: target}},
			action: "verify_job_updated",
			details: job(id, "verify", map[string]any{"ns": "", "schedule": "daily", "fields_unverified": true,
				"fields": []any{"comment", "ns", "read-threads", "schedule"}}),
			row: after,
		},
		{
			name: "verify change from a stale read", method: http.MethodPut, path: "/verify-jobs/" + id, body: change,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(before, digest)}},
				{http.MethodPut, "/config/verify/" + id, []pbsAnswer{stale}}},
			status: http.StatusConflict,
			calls: []pbsCall{{Method: http.MethodGet, Target: target},
				{Method: http.MethodPut, Target: target, Form: changeForm}},
		},
		{
			name: "verify read", method: http.MethodGet, path: "/verify-jobs/" + id,
			pbs:    []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(before, digest)}}},
			status: http.StatusOK, answer: `{"config":` + before + `,"digest":"` + digest + `"}`,
			calls: []pbsCall{{Method: http.MethodGet, Target: target}},
		},
		{
			name: "verify removal", method: http.MethodDelete, path: "/verify-jobs/" + id + "?digest=" + digest,
			pbs:    []pbsJobRoute{{http.MethodDelete, "/config/verify/" + id, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls:  []pbsCall{{Method: http.MethodDelete, Target: target + "?digest=" + digest}},
			action: "verify_job_deleted", details: job(id, "verify", nil), removed: true,
		},
		{
			name: "prune create", method: http.MethodPost, path: "/prune-jobs",
			body:   `{"job_id":"` + pruneID + `","store":"datastore01","schedule":"daily","disable":true,"keep-last":5,"ns":""}`,
			pbs:    []pbsJobRoute{{http.MethodPost, "/config/prune", []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK, answer: `{"id":"` + pruneID + `","status":"created"}`,
			calls: []pbsCall{{Method: http.MethodPost, Target: "/api2/json/config/prune", Form: url.Values{"id": {pruneID},
				"store": {"datastore01"}, "schedule": {"daily"}, "disable": {"1"}, "keep-last": {"5"}}}},
			action: "prune_job_created",
			details: job(pruneID, "prune", map[string]any{"schedule": "daily",
				"fields": []any{"disable", "keep-last", "schedule", "store"}}),
		},
		{
			name: "prune change", method: http.MethodPut, path: "/prune-jobs/" + pruneID,
			body: `{"disable":false,"keep-last":5,"delete":["keep-daily"],"digest":"` + digest + `"}`,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/prune/" + pruneID, []pbsAnswer{pbsData(pruneJob, digest)}},
				{http.MethodPut, "/config/prune/" + pruneID, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodGet, Target: pruneTarget}, {Method: http.MethodPut, Target: pruneTarget,
				Form: url.Values{"disable": {"0"}, "keep-last": {"5"}, "delete": {"keep-daily"}, "digest": {digest}}}},
			action:  "prune_job_updated",
			details: job(pruneID, "prune", map[string]any{"fields": []any{"disable", "keep-daily"}}),
		},
		{
			name: "prune change from a stale read", method: http.MethodPut, path: "/prune-jobs/" + pruneID,
			body: `{"comment":"daily","digest":"` + digest + `"}`,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/prune/" + pruneID, []pbsAnswer{pbsData(pruneJob, digest)}},
				{http.MethodPut, "/config/prune/" + pruneID, []pbsAnswer{stale}}},
			status: http.StatusConflict,
			calls: []pbsCall{{Method: http.MethodGet, Target: pruneTarget}, {Method: http.MethodPut, Target: pruneTarget,
				Form: url.Values{"comment": {"daily"}, "digest": {digest}}}},
		},
		{
			name: "prune read", method: http.MethodGet, path: "/prune-jobs/" + pruneID,
			pbs:    []pbsJobRoute{{http.MethodGet, "/config/prune/" + pruneID, []pbsAnswer{pbsData(pruneJob, digest)}}},
			status: http.StatusOK, answer: `{"config":` + pruneJob + `,"digest":"` + digest + `"}`,
			calls: []pbsCall{{Method: http.MethodGet, Target: pruneTarget}},
		},
		{
			name: "prune removal", method: http.MethodDelete, path: "/prune-jobs/" + pruneID + "?digest=" + digest,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/prune/" + pruneID, []pbsAnswer{pbsData(pruneJob, digest)}},
				{http.MethodDelete, "/config/prune/" + pruneID, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodGet, Target: pruneTarget},
				{Method: http.MethodDelete, Target: pruneTarget + "?digest=" + digest}},
			action: "prune_job_deleted", details: job(pruneID, "prune", nil),
		},
		{
			// A job of one namespace alone keeps its max-depth 0, not "every level".
			name: "prune list", method: http.MethodGet, path: "/prune-jobs",
			pbs:    []pbsJobRoute{{http.MethodGet, "/admin/prune", []pbsAnswer{pbsData("[" + pruneJob + "]")}}},
			status: http.StatusOK, answer: `{"items":[` + pruneJob + `],"total":1}`,
			calls: []pbsCall{{Method: http.MethodGet, Target: "/api2/json/admin/prune"}},
		},
		{
			// PBS's schema calls the answer null; run_prune_job returns the UPID.
			name: "prune run", method: http.MethodPost, path: "/prune-jobs/" + pruneID + "/run",
			pbs: []pbsJobRoute{{http.MethodPost, "/admin/prune/" + pruneID + "/run", []pbsAnswer{pbsData(`"` + pbsUPIDSample + `"`)}},
				{http.MethodGet, "/config/prune/" + pruneID, []pbsAnswer{pbsData(pruneJob, digest)}}},
			status: http.StatusOK, answer: `{"upid":"` + pbsUPIDSample + `"}`,
			calls: []pbsCall{{Method: http.MethodPost, Target: "/api2/json/admin/prune/" + pruneID + "/run"},
				{Method: http.MethodGet, Target: pruneTarget}},
			action: "prune_job_triggered", details: job(pruneID, "prune", map[string]any{"pbs_upid": pbsUPIDSample}),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSJobHarness(t)
			for _, r := range tt.pbs {
				h.answer(r.method, r.suffix, r.answers...)
			}
			h.dbtx.allow("SetPBSVerifyJobConfig")
			h.dbtx.allow("DeletePBSVerifyJob")
			h.dbtx.allow("ListPBSVerifyJobsByServer", db.PbsVerifyJob{PbsServerID: h.pbsID, JobID: id, Store: "datastore01"})

			status, body := h.call(t, tt.method, tt.path, tt.body)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			if tt.answer != "" && !jsonEqual(body, tt.answer) {
				t.Errorf("answered %s, want %s", body, tt.answer)
			}
			calls := h.capture.received()
			for i := range calls {
				if len(calls[i].Form) == 0 {
					calls[i].Form = nil
				}
			}
			if !reflect.DeepEqual(calls, tt.calls) {
				t.Errorf("PBS saw %+v\nwant %+v", calls, tt.calls)
			}

			audits := h.dbtx.auditInserts(t)
			rows := h.dbtx.queried("SetPBSVerifyJobConfig")
			if tt.action == "" {
				if len(audits) != 0 || len(rows) != 0 {
					t.Errorf("a refused or read-only call recorded %+v", audits)
				}
				return
			}
			var details map[string]any
			if len(audits) != 1 || audits[0].Action != tt.action || audits[0].ResourceID != h.pbsID.String() ||
				json.Unmarshal(audits[0].Details, &details) != nil || !reflect.DeepEqual(details, tt.details) {
				t.Errorf("audit rows %+v, want one %s with %v", audits, tt.action, tt.details)
			}
			if tt.row == "" && len(rows) != 0 || tt.row != "" && (len(rows) != 1 ||
				!reflect.DeepEqual(rows[0][:5], []any{h.pbsID, id, "datastore01", "daily", "new"}) ||
				!jsonEqual(string(rows[0][5].(json.RawMessage)), tt.row)) {
				t.Errorf("the job's row was written %v, want %q", rows, tt.row)
			}
			if gone := h.dbtx.queried("DeletePBSVerifyJob"); tt.removed != (len(gone) == 1) {
				t.Errorf("the job's row removed %v, want %v", gone, tt.removed)
			}
			if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
				return ev.Kind == events.KindPBSChange && ev.Action == tt.action
			}) {
				t.Errorf("no %s event names %s", events.KindPBSChange, tt.action)
			}
		})
	}
}

// A new job without an id is given one as PBS's GUI makes it, v- or s- and 13
// characters of a UUID, which PBS is sent and the answer names; a root ns
// is not sent.
func TestCreatePBSJobMakesTheIDAsPBSsGUIDoes(t *testing.T) {
	t.Parallel()
	for kind, prefix := range map[string]string{"verify": "v", "prune": "s"} {
		h := newPBSJobHarness(t)
		h.answer(http.MethodPost, "/config/"+kind, pbsData("null"))
		h.answer(http.MethodGet, "", pbsRefusal(http.StatusForbidden, "permission check failed"))

		status, body := h.call(t, http.MethodPost, "/"+kind+"-jobs", `{"store":"datastore01","schedule":"daily","ns":""}`)
		var out struct{ ID string }
		if status != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil ||
			!regexp.MustCompile(`^`+prefix+`-[0-9a-f]{8}-[0-9a-f]{4}$`).MatchString(out.ID) {
			t.Fatalf("%s: status %d, answer %s: want a %s-xxxxxxxx-xxxx id", kind, status, body, prefix)
		}
		if calls := h.capture.received(); len(calls) == 0 || !reflect.DeepEqual(calls[0].Form,
			url.Values{"id": {out.ID}, "store": {"datastore01"}, "schedule": {"daily"}}) {
			t.Errorf("%s: PBS saw %+v, want the id, the store and the schedule alone", kind, calls)
		}
	}
}

// jsonEqual reports whether two JSON documents hold the same value.
func jsonEqual(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

// A prune job deletes backups, on its schedule or when run, so adding,
// changing or running one takes delete:backup (operator decision 4): with
// manage:backup alone each is refused before PBS is asked.
func TestPBSPruneJobWritesTakeDelete(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/prune-jobs", `{"store":"datastore01","schedule":"hourly","keep-last":1}`},
		{http.MethodPut, "/prune-jobs/s-0000000a-0001", `{"keep-last":1}`},
		{http.MethodPost, "/prune-jobs/s-0000000a-0001/run", ""},
	} {
		h := newPBSJobHarness(t)
		h.engine = newGrantEngine("manage:backup")
		status, out := h.call(t, tc.method, tc.path, tc.body)
		if calls := h.capture.received(); status != http.StatusForbidden || len(calls) != 0 {
			t.Errorf("%s %s with manage:backup alone: status %d (%s), PBS asked %v; want 403 and nothing sent",
				tc.method, tc.path, status, out, calls)
		}
	}
}

// A job PBS does not hold is 404 to a read, a change and a removal, not the 502 of section-config's
// plain "no such" 400; the removal of a verify job drops its row too, which would otherwise stay
// listed until the next PBS pass.
func TestPBSMissingJobIs404(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ method, kind, cfg string }{
		{http.MethodGet, "verify", "verification"}, {http.MethodPut, "verify", "verification"}, {http.MethodDelete, "verify", "verification"},
		{http.MethodGet, "prune", "prune"}, {http.MethodPut, "prune", "prune"}, {http.MethodDelete, "prune", "prune"},
	} {
		h := newPBSJobHarness(t)
		h.dbtx.allow("DeletePBSVerifyJob")
		h.answer(tc.method, "/config/"+tc.kind+"/gone", pbsRefusal(http.StatusBadRequest, "no such "+tc.cfg+" 'gone'"))
		body := ""
		if tc.method == http.MethodPut {
			body = `{"comment":"c1"}`
		}
		if status, out := h.call(t, tc.method, "/"+tc.kind+"-jobs/gone", body); status != http.StatusNotFound {
			t.Errorf("%s %s job: status %d (%s), want 404", tc.method, tc.kind, status, out)
		}
		dropped := len(h.dbtx.queried("DeletePBSVerifyJob")) == 1
		if dropped != (tc.method == http.MethodDelete && tc.kind == "verify") {
			t.Errorf("%s %s job: row dropped %v", tc.method, tc.kind, dropped)
		}
		// The open list refreshes on the change event, as after a removal PBS answered.
		if dropped && !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
			return ev.Kind == events.KindPBSChange && ev.Action == "verify_job_deleted"
		}) {
			t.Errorf("a dropped row published no %s event", events.KindPBSChange)
		}
	}
}
