package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// newPBSAdminHarness is newPBSUPIDHarness with the server page's administration
// routes mounted. Their parameter mirrors are loose: the declarations' own
// limits are registry_pbs_admin.go's, not the handler's.
func newPBSAdminHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()
	h := newPBSUPIDHarness(t)
	h.mount(http.MethodGet, "/services", nil, h.handler.GetPBSServices)
	h.mount(http.MethodPost, "/services/:service/:action", apischema.Properties{
		"service": {Type: apischema.String}, "action": {Type: apischema.String},
	}, h.handler.RunPBSService)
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
