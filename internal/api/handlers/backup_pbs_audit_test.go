package handlers

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// mountPBSAuditRoutes mounts the PBS datastore actions whose audit rows
// TestPBSDatastoreActionsAreAuditedUnderTheirServer reads, with the parameters
// registry_backup.go declares for them, mirrored for the reason
// pbsTaskUPIDMirror gives.
func mountPBSAuditRoutes(h *pbsUPIDHarness) {
	name := apischema.Property{Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(64)}
	ns := apischema.Property{Type: apischema.String, Optional: true}
	snapshot := apischema.Properties{
		"store":       name,
		"ns":          ns,
		"backup_type": {Type: apischema.String},
		"backup_id":   {Type: apischema.String},
		"backup_time": {Type: apischema.Integer},
	}
	protect := maps.Clone(snapshot)
	protect["protected"] = apischema.Property{Type: apischema.Boolean}

	h.mount(http.MethodPost, "/datastores/:store/gc", apischema.Properties{"store": name}, h.handler.TriggerGC)
	h.mount(http.MethodPost, "/sync-jobs/:job_id/run", apischema.Properties{"job_id": name}, h.handler.RunSyncJob)
	h.mount(http.MethodPost, "/verify-jobs/:job_id/run", apischema.Properties{"job_id": name}, h.handler.RunVerifyJob)
	h.mount(http.MethodGet, "/datastores/:store/snapshots/notes", snapshot, h.handler.GetSnapshotNotes)
	h.mount(http.MethodPut, "/datastores/:store/snapshots/protect", protect, h.handler.ProtectSnapshot)
	h.mount(http.MethodDelete, "/datastores/:store/snapshots", snapshot, h.handler.DeleteSnapshot)
	h.mount(http.MethodPut, "/datastores/:store/groups/owner", apischema.Properties{
		"store": name, "ns": ns, "backup_type": {Type: apischema.String},
		"backup_id": {Type: apischema.String}, "owner": {Type: apischema.String},
	}, h.handler.ChangeBackupGroupOwner)
}

// A datastore action is audited under its SERVER: pbs_server, the server's id,
// the datastore in details. A datastore's name is unique only within a server,
// so the "backup" row filed under the name named no server a History could find.
// The row is labelled (resource_name) by datastore, snapshot or job, and the PBS
// task a trigger started is pbs_upid, not the upid the feed opens as a PVE task.
// A job's datastore is the one the collector last synced for it, if any.
func TestPBSDatastoreActionsAreAuditedUnderTheirServer(t *testing.T) {
	t.Parallel()

	const protectBody = `{"backup_type":"vm","backup_id":"101","backup_time":1700000000,"protected":true}`
	tests := []struct {
		name, method, path, body string
		action                   string
		details                  map[string]any
		owner                    bool // the synced snapshots take the group's new owner
		deleted                  bool // the snapshot leaves the synced ones at once
	}{
		{
			name: "garbage collection", method: http.MethodPost, path: "/datastores/datastore01/gc",
			action:  "gc_triggered",
			details: map[string]any{"datastore": "datastore01", "resource_name": "datastore01", "pbs_upid": pbsUPIDSample},
		},
		{
			name: "sync job", method: http.MethodPost, path: "/sync-jobs/sync01/run",
			action:  "sync_job_triggered",
			details: map[string]any{"datastore": "datastore01", "job_id": "sync01", "resource_name": "sync01", "pbs_upid": pbsUPIDSample},
		},
		{
			name: "sync job the collector has not synced yet", method: http.MethodPost, path: "/sync-jobs/sync02/run",
			action:  "sync_job_triggered",
			details: map[string]any{"job_id": "sync02", "resource_name": "sync02", "pbs_upid": pbsUPIDSample},
		},
		{
			name: "verify job", method: http.MethodPost, path: "/verify-jobs/verify01/run",
			action:  "verify_job_triggered",
			details: map[string]any{"datastore": "datastore02", "job_id": "verify01", "resource_name": "verify01", "pbs_upid": pbsUPIDSample},
		},
		{
			name: "snapshot protect", method: http.MethodPut, path: "/datastores/datastore01/snapshots/protect",
			body: protectBody, action: "snapshot_protected",
			details: map[string]any{
				"datastore": "datastore01", "resource_name": "datastore01/vm/101", "backup_type": "vm",
				"backup_id": "101", "backup_time": float64(1700000000), "protected": true,
			},
		},
		{
			name: "snapshot delete", method: http.MethodDelete, path: "/datastores/datastore01/snapshots",
			body: `{"backup_type":"vm","backup_id":"101","backup_time":1700000000}`, action: "snapshot_deleted",
			details: map[string]any{
				"datastore": "datastore01", "resource_name": "datastore01/vm/101", "backup_type": "vm",
				"backup_id": "101", "backup_time": float64(1700000000),
			},
			deleted: true,
		},
		{
			name: "backup group owner", method: http.MethodPut, path: "/datastores/datastore01/groups/owner",
			body:   `{"backup_type":"vm","backup_id":"101","owner":"backup@pbs!test"}`,
			action: "backup_group_owner_changed",
			details: map[string]any{
				"datastore": "datastore01", "resource_name": "datastore01/vm/101", "backup_type": "vm",
				"backup_id": "101", "owner": "backup@pbs!test",
			},
			owner: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSUPIDHarness(t)
			h.dbtx.allow("ListPBSSyncJobsByServer", db.PbsSyncJob{PbsServerID: h.pbsID, JobID: "sync01", Store: "datastore01"})
			h.dbtx.allow("ListPBSVerifyJobsByServer", db.PbsVerifyJob{PbsServerID: h.pbsID, JobID: "verify01", Store: "datastore02"})
			h.dbtx.allow("SetPBSGroupOwner")
			h.dbtx.allow("DeletePBSSnapshot")

			req := httptest.NewRequest(tt.method, "/api/v1/pbs-servers/"+h.pbsID.String()+tt.path, strings.NewReader(tt.body))
			if tt.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			resp, err := h.app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200 — the action never reached its audit", resp.StatusCode)
			}

			audits := h.dbtx.auditInserts(t)
			if len(audits) != 1 {
				t.Fatalf("the action wrote %d audit rows, want exactly 1", len(audits))
			}
			got := audits[0]
			if got.ResourceType != "pbs_server" || got.ResourceID != h.pbsID.String() || got.Action != tt.action {
				t.Errorf("row is (%q, %q, %q), want (pbs_server, %s, %s)",
					got.ResourceType, got.ResourceID, got.Action, h.pbsID, tt.action)
			}
			var details map[string]any
			if err := json.Unmarshal(got.Details, &details); err != nil {
				t.Fatalf("details are not a JSON object: %v (%s)", err, got.Details)
			}
			if !reflect.DeepEqual(details, tt.details) {
				t.Errorf("details = %s\nwant %v", got.Details, tt.details)
			}
			if tt.owner {
				want := [][]any{{"backup@pbs!test", h.pbsID, "datastore01", "", "vm", "101"}}
				if got := h.dbtx.queried("SetPBSGroupOwner"); !reflect.DeepEqual(got, want) {
					t.Errorf("synced snapshots given owner %v, want %v", got, want)
				}
			}
			// Left in the cache, a deleted snapshot stayed listed for minutes
			// and a second delete of it failed on the PBS.
			if tt.deleted {
				want := [][]any{{h.pbsID, "datastore01", "", "vm", "101", int64(1700000000)}}
				if got := h.dbtx.queried("DeletePBSSnapshot"); !reflect.DeepEqual(got, want) {
					t.Errorf("synced snapshots deleted %v, want %v", got, want)
				}
			}
			// The open Backup pages refetch on the pbs_change that names it.
			if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
				return ev.Kind == events.KindPBSChange && ev.Action == tt.action
			}) {
				t.Errorf("no %s event names %s", events.KindPBSChange, tt.action)
			}
		})
	}
}

// The note editor starts from the whole note, not the list's first line: the
// read must ask PBS for the snapshot the caller named and hand back every line.
func TestGetSnapshotNotesReturnsTheWholeNoteOfTheNamedSnapshot(t *testing.T) {
	t.Parallel()
	h := newPBSUPIDHarness(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/pbs-servers/"+h.pbsID.String()+
		"/datastores/datastore01/snapshots/notes?backup_type=vm&backup_id=101&backup_time=1700000000", nil)
	resp, err := h.app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Comment string `json:"comment"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, body %s", resp.StatusCode, b)
	}
	if out.Comment != "first line\nsecond line" {
		t.Errorf("comment = %q, want both lines", out.Comment)
	}
	const want = "/api2/json/admin/datastore/datastore01/notes?backup-id=101&backup-time=1700000000&backup-type=vm"
	if got := h.capture.only(t); got != want {
		t.Errorf("PBS was asked for %q, want %q", got, want)
	}
}

// PBS answers a node status only to a token with Sys.Audit on /system/status;
// the version is open. A refused status must not fail the whole read: the
// server's header still needs the version.
func TestGetNodeStatusKeepsTheVersionWhenPBSRefusesTheStatus(t *testing.T) {
	t.Parallel()
	for _, refused := range []bool{false, true} {
		h := newPBSUPIDHarness(t)
		if refused {
			h.answer(http.MethodGet, "/nodes/localhost/status", pbsRefusal(http.StatusForbidden, "permission check failed"))
		}

		resp, err := h.app.Test(httptest.NewRequest(http.MethodGet,
			"/api/v1/pbs-servers/"+h.pbsID.String()+"/node-status", nil))
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		var out struct {
			Version       string         `json:"version"`
			Release       string         `json:"release"`
			Status        map[string]any `json:"status"`
			StatusRefused bool           `json:"status_refused"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || decodeErr != nil {
			t.Fatalf("refused=%v: status = %d, decode %v, want 200", refused, resp.StatusCode, decodeErr)
		}
		if out.Version != "4.2" || out.Release != "14" {
			t.Errorf("refused=%v: version %q.%q, want 4.2.14", refused, out.Version, out.Release)
		}
		if out.StatusRefused != refused || (out.Status == nil) != refused {
			t.Errorf("refused=%v: status_refused=%v, status null=%v", refused, out.StatusRefused, out.Status == nil)
		}
	}
}

// Stopping a PBS task sends DELETE to the task's own path on PBS and writes ONE
// audit row under the server, with the PBS UPID as stopped_upid (pbs_upid would mark it as started by Nexara) and its worker type
// (PBS's UPID has a task id before the start time, so it is field 6, not 5).
func TestStopPBSTaskDeletesTheTaskAndAuditsOnce(t *testing.T) {
	t.Parallel()
	h := newPBSUPIDHarness(t)

	resp, err := h.app.Test(httptest.NewRequest(http.MethodPost,
		"/api/v1/pbs-servers/"+h.pbsID.String()+"/tasks/"+browserEncodeURIComponent(pbsUPIDSample)+"/stop", nil))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	if got := h.capture.received(); len(got) != 1 || got[0].Method != http.MethodDelete {
		t.Fatalf("PBS saw %v, want one DELETE", got)
	}
	if got, want := h.capture.only(t), "/api2/json/nodes/localhost/tasks/"+url.PathEscape(pbsUPIDSample); got != want {
		t.Errorf("PBS was asked for %q, want %q", got, want)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 {
		t.Fatalf("the stop wrote %d audit rows, want 1", len(audits))
	}
	var details map[string]any
	if err := json.Unmarshal(audits[0].Details, &details); err != nil {
		t.Fatal(err)
	}
	if audits[0].ResourceType != "pbs_server" || audits[0].Action != "task_stopped" ||
		details["stopped_upid"] != pbsUPIDSample || details["task_type"] != "garbage_collection" ||
		details["datastore"] != "datastore01" {
		t.Errorf("row is (%s, %s) %v", audits[0].ResourceType, audits[0].Action, details)
	}
}

// PBS refuses another token's task with a plain bail! (a 400 with its own
// words), which would otherwise read as a gateway failure.
func TestStopPBSTaskAnswers403WhenPBSRefusesAnotherTokensTask(t *testing.T) {
	t.Parallel()
	h := newPBSUPIDHarness(t)
	// A plain bail!, which proxmox-rest-server sends as a 400.
	h.answer(http.MethodDelete, "", pbsRefusal(http.StatusBadRequest, "missing permissions 'Sys.Modify' on '/system/tasks'"))

	resp, err := h.app.Test(httptest.NewRequest(http.MethodPost,
		"/api/v1/pbs-servers/"+h.pbsID.String()+"/tasks/"+browserEncodeURIComponent(pbsUPIDSample)+"/stop", nil))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if n := len(h.dbtx.auditInserts(t)); n != 0 {
		t.Errorf("a refused stop wrote %d audit rows, want none", n)
	}
}

// A PBS worker id is escape_id'd: a dash in a datastore name arrives as \x2d.
func TestPBSTaskStoreFromUPID(t *testing.T) {
	t.Parallel()
	const tail = ":00000001:00000002:00000000:66F00000:"
	for _, tc := range []struct{ typ, id, want string }{
		{"garbage_collection", `datastore01`, "datastore01"},
		{"garbage_collection", `data\x2dstore01`, "data-store01"},
		{"verify_group", `data\x2dstore\x3avm\x2f100`, "data-store"},
		{"s3-refresh", `datastore01`, "datastore01"},
		{"syncjob", `remote01\x3adatastore01`, ""},
		{"prune", `a\x3ab`, ""},
	} {
		if got := pbsTaskStoreFromUPID("UPID:pbs-01" + tail + tc.typ + ":" + tc.id + ":root@pam:"); got != tc.want {
			t.Errorf("%s %s: store %q, want %q", tc.typ, tc.id, got, tc.want)
		}
	}
}
