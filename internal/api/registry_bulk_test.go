package api

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// nodeBulkRouteCount is how many endpoints registerNodeBulkEndpoints declares.
const nodeBulkRouteCount = 1

// nodeBulkPermissions is each route's gate; the bulk actions add execute checks
// in the handler, which TestNodeBulkAction... holds.
var nodeBulkPermissions = map[string]string{
	"POST " + nodeScope + "/:node_name/wakeonlan": "manage:node",
}

func TestNodeBulkRoutesAreDeclaredAsTallied(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, func(e Endpoint) bool {
		_, ok := nodeBulkPermissions[e.Method+" "+e.Path]
		return ok
	})
	if len(declared) != nodeBulkRouteCount || len(nodeBulkPermissions) != nodeBulkRouteCount {
		t.Fatalf("declared %d, tallied %d, want %d", len(declared), len(nodeBulkPermissions), nodeBulkRouteCount)
	}
	for key, want := range nodeBulkPermissions {
		if got := declared[key].Permissions.Describe(); got != want {
			t.Errorf("%s declares %q, want %q", key, got, want)
		}
	}
}

// A wake answers Proxmox's MAC and audits without it; Proxmox's two refusals
// (the receiving node, a node with no stored MAC) pass as 400 with its sentence.
func TestWakeNodeAnswersTheMACAndPassesProxmoxsRefusals(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, reply, wantBody string
		status, wantStatus    int
		audited               int
	}{
		{"sent", `{"data":"02:00:00:00:00:01"}`, `"mac":"02:00:00:00:00:01"`, http.StatusOK, http.StatusOK, 1},
		{"the receiving node", `{"data":null,"message":"'pve-01' is local node, cannot wake my self!\n"}`,
			"is local node, cannot wake my self!", http.StatusInternalServerError, http.StatusBadRequest, 0},
		{"no MAC stored", `{"data":null,"message":"No wake on LAN MAC address defined for 'pve-01'!\n"}`,
			"No wake on LAN MAC address defined for 'pve-01'!", http.StatusInternalServerError, http.StatusBadRequest, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPost || r.URL.Path != "/api2/json/nodes/pve-01/wakeonlan" {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.reply))
				return true
			}}
			path := nodeScope + "/:node_name/wakeonlan"
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:node"), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).WakeNode
				})
			status, body := sendAs(t, app, http.MethodPost, nodeRoute(path), "")
			if status != tt.wantStatus ||
				!containsAll(string(body), tt.wantBody) {
				t.Fatalf("answered %d %s, want %d containing %q", status, body, tt.wantStatus, tt.wantBody)
			}
			audits := dbtx.decodedAudits(t)
			if len(audits) != tt.audited {
				t.Fatalf("%d audit rows, want %d", len(audits), tt.audited)
			}
			if tt.audited == 1 && (audits[0].action != "wakeonlan" || containsAll(audits[0].raw, "02:00:00:00:00:01")) {
				t.Errorf("audit %+v: want action wakeonlan and no MAC", audits[0])
			}
		})
	}
}
