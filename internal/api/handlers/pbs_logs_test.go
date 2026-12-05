package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// pbsLogProps mirrors the parameters of the PBS log routes (registry_pbs_logs.go).
func pbsLogProps() apischema.Properties {
	text := apischema.Property{Type: apischema.String, Optional: true}
	num := apischema.Property{Type: apischema.Integer, Optional: true}
	props := apischema.Properties{
		"auth_id_exact": {Type: apischema.Boolean, Optional: true},
		"limit":         num, "top": num, "bucket": num, "start_time": num, "start_index": num,
		"min_status": num, "max_status": num, "since": num, "until": num,
	}
	for _, key := range []string{"user_agent", "auth_id", "client", "method", "path", "path_group", "search",
		"after", "cursor", "package", "name", "since_version", "to_version"} {
		props[key] = text
	}
	return props
}

// The PBS log routes reach PBS's own paths, sending user-agent only when it was
// set; a server before 4.2.15 has no such route (404), which says what it needs
// by name; and the terminal log is read under its own privilege.
func TestPBSLogRoutesReachPBSAsItSpellsThem(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, route, upstream, want string
		reply                       string
	}{
		{"access log user agent", "/access-log?user_agent=curl&limit=2", "access-log", "limit=2&user-agent=curl", `{"entries":[]}`},
		{"access log unset", "/access-log", "access-log", "", `{"entries":[]}`},
		{"statistics", "/access-log/stats?user_agent=curl&top=5", "access-log/stats", "top=5&user-agent=curl", `{}`},
		{"history", "/apt/history?package=proxmox-backup&limit=3", "apt/history", "limit=3&package=proxmox-backup", `[]`},
		{"changelogs", "/apt/transaction-changelogs?start_time=1764100000&start_index=2", "apt/transaction-changelogs",
			"start-index=2&start-time=1764100000", `[]`},
		{"termlog", "/apt/termlog?start_time=1764100000", "apt/termlog", "format=styled&start-time=1764100000", `"Unpacking\n"`},
		{"installed changelog", "/apt/installed-changelog?name=proxmox-backup&since_version=4.2.0", "apt/installed-changelog",
			"name=proxmox-backup&since-version=4.2.0", `[]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			props := pbsLogProps()
			h.mount(http.MethodGet, "/access-log", props, h.handler.GetPBSAccessLog)
			h.mount(http.MethodGet, "/access-log/stats", props, h.handler.GetPBSAccessLogStats)
			h.mount(http.MethodGet, "/apt/history", props, h.handler.GetPBSAptHistory)
			h.mount(http.MethodGet, "/apt/transaction-changelogs", props, h.handler.GetPBSAptTransactionChangelogs)
			h.mount(http.MethodGet, "/apt/termlog", props, h.handler.GetPBSAptTermlog)
			h.mount(http.MethodGet, "/apt/installed-changelog", props, h.handler.GetPBSAptInstalledChangelog)
			h.answer(http.MethodGet, "/nodes/localhost/"+tt.upstream, pbsData(tt.reply))

			if status, body := h.call(t, http.MethodGet, tt.route, ""); status != http.StatusOK {
				t.Fatalf("status %d: %s", status, body)
			}
			want := "/api2/json/nodes/localhost/" + tt.upstream
			if tt.want != "" {
				want += "?" + tt.want
			}
			if got := h.capture.only(t); got != want {
				t.Errorf("PBS was asked %q, want %q", got, want)
			}
		})
	}

	t.Run("a server before 4.2.15 answers 501 naming it", func(t *testing.T) {
		t.Parallel()
		h := newPBSHarness(t)
		h.mount(http.MethodGet, "/access-log", pbsLogProps(), h.handler.GetPBSAccessLog)
		status, body := h.call(t, http.MethodGet, "/access-log", "")
		if status != http.StatusNotImplemented || !strings.Contains(body, "The access log needs Proxmox Backup Server 4.2.15 or newer.") {
			t.Errorf("answered %d %s, want 501 naming 4.2.15", status, body)
		}
	})

	t.Run("a refused terminal log names the privilege on its own path", func(t *testing.T) {
		t.Parallel()
		h := newPBSHarness(t)
		h.mount(http.MethodGet, "/apt/termlog", pbsLogProps(), h.handler.GetPBSAptTermlog)
		h.answer(http.MethodGet, "/apt/termlog", pbsRefusal(http.StatusForbidden, "permission check failed."))
		status, body := h.call(t, http.MethodGet, "/apt/termlog?start_time=1", "")
		if status != http.StatusForbidden || !strings.Contains(body, "Sys.Audit on /system/log") {
			t.Errorf("answered %d %s, want 403 naming Sys.Audit on /system/log", status, body)
		}
	})
}

// A 404 on a transaction's or a package's read is a missing object on a server
// that has the route, and means "needs 4.2.15" only for a server known to be older.
func TestPBSNamedLogReadsKeepTheir404(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		version, release string
		want             int
	}{{"4.2", "15", http.StatusNotFound}, {"4.2", "14", http.StatusNotImplemented}} {
		t.Run(tt.version+"."+tt.release, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.mount(http.MethodGet, "/apt/installed-changelog", pbsLogProps(), h.handler.GetPBSAptInstalledChangelog)
			h.answer(http.MethodGet, "/version", pbsData(`{"version":"`+tt.version+`","release":"`+tt.release+`","repoid":"x"}`))
			if status, body := h.call(t, http.MethodGet, "/apt/installed-changelog?name=nosuchpkg", ""); status != tt.want {
				t.Errorf("answered %d %s, want %d", status, body, tt.want)
			}
		})
	}
}
