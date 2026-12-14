package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A /vms route is gated as a VM, so a container's row (the table holds both)
// is "VM not found" before Proxmox is called. The two template routes serve
// both kinds on purpose and still resolve a container.
func TestVMRoutes_RefuseAContainersRow(t *testing.T) {
	t.Parallel()
	vmh := func(d db.DBTX) *handlers.VMHandler { return handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil) }
	for _, tt := range []struct {
		name, guestType, path, body string
		handler                     func(*handlers.VMHandler) Handler
		wantNotFound                bool
	}{
		{"container on the power route", "lxc", "/vms/:vm_id/status", `{"action":"start"}`,
			func(h *handlers.VMHandler) Handler { return h.PerformAction }, true},
		{"VM on the power route", "qemu", "/vms/:vm_id/status", `{"action":"start"}`,
			func(h *handlers.VMHandler) Handler { return h.PerformAction }, false},
		{"container on convert-to-template", "lxc", "/vms/:vm_id/convert-to-template", `{}`,
			func(h *handlers.VMHandler) Handler { return h.ConvertToTemplate }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: tt.guestType},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			e := declaredEndpoint(t, fiber.MethodPost, clusterScope+tt.path)
			e.Handler = tt.handler(vmh(d))
			e.Permissions = Permissions{SelfService: "route fixture; authorization is exercised separately"}
			// The template routes check their permissions in the handler.
			allow := func(c fiber.Ctx) error { c.Locals("rbac_engine", allowAllRBAC{}); return noAuth()(c) }
			app := newRegistryApp(t, allow, e)

			url := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(clusterScope + tt.path)
			status, raw := sendBody(t, app, jsonRequest(http.MethodPost, url, tt.body))
			notFound := status == fiber.StatusNotFound && strings.Contains(string(raw), "VM not found")
			if notFound != tt.wantNotFound {
				t.Fatalf("%d %s; want VM not found: %v", status, raw, tt.wantNotFound)
			}
			if tt.wantNotFound && len(pve.requests()) != 0 {
				t.Errorf("a refused row reached Proxmox %d times", len(pve.requests()))
			}
		})
	}
}
