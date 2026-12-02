package handlers

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/events"
)

// A PBS task Nexara starts is recorded as a running task_history row of its
// server (no cluster), beside the audit row, and announced as task_created.
// Before, the eight dispatchers wrote the audit row only, so the task had no
// Activity status, no Tasks page row and no outcome.
func TestPBSDispatchersTrackTheirTask(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, method, path string
		description        string
	}{
		{"garbage collection", http.MethodPost, "/datastores/datastore01/gc", "Garbage collection on datastore datastore01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSUPIDHarness(t)
			req := httptest.NewRequest(tt.method, "/api/v1/pbs-servers/"+h.pbsID.String()+tt.path, nil)
			resp, err := h.app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}

			rows := h.dbtx.queried("InsertPBSTaskHistory")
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
				return ev.Kind == events.KindTaskCreated && ev.Action == "garbage_collection" && ev.ResourceID == ""
			}) {
				t.Errorf("no %s event for the task, or it names the UPID", events.KindTaskCreated)
			}
		})
	}
}
