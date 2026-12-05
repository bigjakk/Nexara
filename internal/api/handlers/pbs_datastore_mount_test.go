package handlers

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Mount and unmount forward to PBS and track the task. A mount runs the store's
// run-on-mount jobs, so one that removes vanished snapshots, or jobs nobody can
// read, takes delete:backup too; a server without the route answers 501.
func TestPBSDatastoreMountRoutes(t *testing.T) {
	t.Parallel()
	const (
		removing = `{"id":"s-0000000a-0001","store":"datastore01","remote":"remote01","remote-store":"datastore09","run-on-mount":true,"remove-vanished":true}`
		local    = `{"id":"s-0000000a-0002","store":"datastore09","remote-store":"datastore01","run-on-mount":true,"remove-vanished":true}`
		manual   = `{"id":"s-0000000a-0003","store":"datastore01","remote":"remote01","remove-vanished":true}`
		other    = `{"id":"s-0000000a-0004","store":"datastore02","remote":"remote01","run-on-mount":true,"remove-vanished":true}`
		keeping  = `{"id":"s-0000000a-0005","store":"datastore01","remote":"remote01","run-on-mount":true,"remove-vanished":false}`
	)
	unreadable := pbsRefusal(http.StatusServiceUnavailable, "service unavailable")
	for _, tt := range []struct {
		name      string
		jobs      pbsAnswer
		collected string // "" stores no job
		perms     string // the token's privileges; "" holds both audits
		status    int
	}{
		{"no job runs on mount", pbsData(`[` + manual + `,` + other + `,` + keeping + `]`), `{}`, "", http.StatusOK},
		{"a pull removes vanished", pbsData(`[` + removing + `]`), `{}`, "", http.StatusForbidden},
		{"a local job reading this store removes vanished", pbsData(`[` + local + `]`), `{}`, "", http.StatusForbidden},
		{"PBS unread, the collected job is harmless", unreadable, keeping, "", http.StatusOK},
		{"the token cannot audit remotes, so the list may be short", pbsData(`[` + keeping + `]`), keeping,
			`{"/datastore":{"Datastore.Audit":true},"/remote":{}}`, http.StatusForbidden},
		{"PBS unread, no job collected", unreadable, "", "", http.StatusForbidden},
		{"PBS unread, a collected job says nothing", unreadable, `{}`, "", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.engine = newGrantEngine("manage:backup")
			h.mount(http.MethodPost, "/datastores/:store/mount", compiledMirror(t, apischema.Properties{"store": {Type: apischema.String}}), h.handler.MountPBSDatastore)
			h.answer(http.MethodGet, "/admin/sync", tt.jobs)
			h.answer(http.MethodPost, "/admin/datastore/datastore01/mount", pbsData(`"`+pbsUPIDSample+`"`))
			perms := cmp.Or(tt.perms, `{"/datastore":{"Datastore.Audit":true},"/remote":{"Remote.Audit":true}}`)
			h.answer(http.MethodGet, "/access/permissions", pbsData(perms))
			if tt.collected == "" {
				h.dbtx.allow("ListPBSSyncJobsByServer")
			} else {
				h.dbtx.allow("ListPBSSyncJobsByServer", db.PbsSyncJob{PbsServerID: h.pbsID, JobID: "s-0000000a-0001",
					Store: "datastore01", Config: json.RawMessage(tt.collected)})
			}

			status, body := h.call(t, http.MethodPost, "/datastores/datastore01/mount", "")
			sent := slices.Contains(syncJobTargets(h), "POST /api2/json/admin/datastore/datastore01/mount")
			if status != tt.status || sent != (tt.status == http.StatusOK) {
				t.Fatalf("status %d (%s), sent %v; want %d", status, body, sent, tt.status)
			}
			if tracked := len(h.dbtx.queried("InsertPBSTaskHistory")); (tracked == 1) != sent {
				t.Errorf("tracked task rows = %d, sent %v", tracked, sent)
			}
		})
	}

	t.Run("unmount tracks, and 404 or 501 name the version that has it", func(t *testing.T) {
		t.Parallel()
		h := newPBSHarness(t)
		h.mount(http.MethodPost, "/datastores/:store/unmount", compiledMirror(t, apischema.Properties{"store": {Type: apischema.String}}), h.handler.UnmountPBSDatastore)
		h.answer(http.MethodPost, "/admin/datastore/datastore01/unmount", pbsData(`"`+pbsUPIDSample+`"`))
		if status, body := h.call(t, http.MethodPost, "/datastores/datastore01/unmount", ""); status != http.StatusOK ||
			!strings.Contains(body, pbsUPIDSample) || len(h.dbtx.queried("InsertPBSTaskHistory")) != 1 {
			t.Fatalf("unmount = %d %s", status, body)
		}
		h.answer(http.MethodPost, "/admin/datastore/datastore01/unmount", pbsRefusal(http.StatusNotFound, "no such path"))
		if status, _ := h.call(t, http.MethodPost, "/datastores/datastore01/unmount", ""); status != http.StatusNotFound {
			t.Errorf("404 on a server with the route = %d, want 404", status)
		}
		h.answer(http.MethodGet, "/version", pbsData(`{"version":"3.2","release":"11","repoid":"x"}`))
		if status, body := h.call(t, http.MethodPost, "/datastores/datastore01/unmount", ""); status != http.StatusNotImplemented ||
			!strings.Contains(body, "3.2.12") {
			t.Errorf("404 below 3.2.12 = %d %s, want 501 naming 3.2.12", status, body)
		}
	})
}
