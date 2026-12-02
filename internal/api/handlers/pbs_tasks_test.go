package handlers

import (
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
)

// A PBS task Nexara starts is recorded as a running task_history row of its
// server (no cluster), beside the audit row, and announced as task_created.
// Before, the eight dispatchers wrote the audit row only, so the task had no
// Activity status, no Tasks page row and no outcome.
func TestPBSDispatchersTrackTheirTask(t *testing.T) {
	t.Parallel()
	// One loose mirror serves every route; the declarations' own limits are not the subject here.
	text := apischema.Property{Type: apischema.String, Optional: true}
	count := apischema.Property{Type: apischema.Integer, Optional: true}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	mirror := apischema.Properties{
		"store": text, "job_id": text, "ns": text, "target_ns": text, "backup_type": text, "backup_id": text,
		"backup_time": count, "max_depth": count, "outdated_after": count, "read_threads": count,
		"verify_threads": count, "ignore_verified": flag, "merge_groups": flag, "delete_source": flag,
		"merge_group": flag, "dry_run": flag,
	}
	for _, keep := range []string{"last", "hourly", "daily", "weekly", "monthly", "yearly"} {
		mirror["keep_"+keep] = count
	}
	const store = "/datastores/datastore01"
	tests := []struct {
		name, path, body, description string
		untracked                     bool // a dry run is no action of Nexara's: no row, no audit entry
	}{
		{name: "garbage collection", path: store + "/gc", description: "Garbage collection on datastore datastore01"},
		{name: "sync job", path: "/sync-jobs/sync01/run", description: "Sync job sync01"},
		{name: "verify job", path: "/verify-jobs/verify01/run", description: "Verify job verify01"},
		{name: "prune job", path: "/prune-jobs/prune01/run", description: "Prune job prune01"},
		{name: "move namespace", path: store + "/namespaces/move", body: `{"ns":"ns01","target_ns":"ns02"}`,
			description: "Move namespace ns01 to ns02 on datastore datastore01"},
		{name: "move group", path: store + "/groups/move", body: `{"backup_type":"vm","backup_id":"101","target_ns":"ns02"}`,
			description: "Move backup group vm/101 to ns02 on datastore datastore01"},
		{name: "move group to the root", path: store + "/groups/move", body: `{"backup_type":"vm","backup_id":"101"}`,
			description: "Move backup group vm/101 to the root namespace on datastore datastore01"},
		{name: "verify datastore", path: store + "/verify", description: "Verify datastore datastore01"},
		{name: "prune all", path: store + "/prune-datastore", body: `{"keep_daily":7}`, description: "Prune datastore datastore01"},
		{name: "prune all, dry run", path: store + "/prune-datastore", body: `{"keep_daily":7,"dry_run":true}`, untracked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSUPIDHarness(t)
			h.mount(http.MethodPost, "/prune-jobs/:job_id/run", mirror, h.handler.RunPruneJob)
			h.mount(http.MethodPost, "/datastores/:store/namespaces/move", mirror, h.handler.MoveNamespace)
			h.mount(http.MethodPost, "/datastores/:store/groups/move", mirror, h.handler.MoveBackupGroup)
			h.mount(http.MethodPost, "/datastores/:store/verify", mirror, h.handler.VerifyDatastore)
			h.mount(http.MethodPost, "/datastores/:store/prune-datastore", mirror, h.handler.PruneAll)
			status, body := h.call(t, http.MethodPost, tt.path, tt.body)
			if status != http.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}

			rows := h.dbtx.queried("InsertPBSTaskHistory")
			if tt.untracked {
				if len(rows) != 0 {
					t.Fatalf("a dry run wrote %d task_history rows, want none", len(rows))
				}
				return
			}
			if len(rows) != 1 {
				t.Fatalf("the dispatch wrote %d task_history rows, want 1", len(rows))
			}
			server := pgtype.UUID{Bytes: h.pbsID, Valid: true}
			got := []any{rows[0][0], rows[0][2], rows[0][3], rows[0][4], rows[0][5]}
			want := []any{server, pbsUPIDSample, tt.description, "pbs-01", "garbage_collection"}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("row (server, upid, description, node, type) = %v, want %v", got, want)
			}
			if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
				return ev.Kind == events.KindTaskCreated && ev.Action == "garbage_collection" && ev.ResourceType == "pbs_task" && ev.ResourceID == ""
			}) {
				t.Errorf("no %s event for the task, or it names the UPID", events.KindTaskCreated)
			}
		})
	}
}
