package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// snapshotConfigApp mounts the real snapshot-config handler of one guest kind over the
// stand-in Proxmox, signed in with grants.
func snapshotConfigApp(t *testing.T, ct bool, method string, pve *accessUpdatePVE, grants ...string) (*fiber.App, *accessUpdateDB, uuid.UUID, string) {
	t.Helper()
	store := newClusterStore(t, pve.serve(t), "", "")
	nodeID, guestID := uuid.New(), uuid.New()
	guestType, route := "qemu", clusterScope+"/vms/:vm_id/snapshots/:snap_name/config"
	if ct {
		guestType, route = "lxc", clusterScope+"/containers/:ct_id/snapshots/:snap_name/config"
	}
	queries := db.New(blockJobsDB{
		accessUpdateDB: store,
		vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: guestType},
		node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
	})
	vmH, ctH := handlers.NewVMHandler(queries, accessUpdateEncKey, nil), handlers.NewContainerHandler(queries, accessUpdateEncKey, nil)
	var h realRoute
	switch {
	case !ct && method == http.MethodGet:
		h = realRoute{method, route, vmH.GetSnapshotConfig}
	case !ct:
		h = realRoute{method, route, vmH.SetSnapshotDescription}
	case method == http.MethodGet:
		h = realRoute{method, route, ctH.GetSnapshotConfig}
	default:
		h = realRoute{method, route, ctH.SetSnapshotDescription}
	}
	app := mountReal(t, stubAuth(grantsOf(grants...)), h)
	target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String(), ":ct_id", guestID.String()).Replace(route)
	return app, store, guestID, target
}

// A snapshot's section is read from Proxmox as it answers, except a container's env, which
// goes only to whoever may change the container (as its own config read does). "current"
// is no snapshot and never reaches Proxmox.
func TestSnapshotConfigRead(t *testing.T) {
	t.Parallel()
	const probe = "PROBE-ENV-SECRET-NOT-A-REAL-VALUE"
	for _, tt := range []struct {
		name, kind, snap string
		grants           []string
		answer, want     string // want: a fragment the answer must carry
		never            string
		status           int
	}{
		{"a VM's snapshot", "qemu", "snap01", []string{"view:vm"}, `{"data":{"description":"before upgrade","cipassword":"**********"}}`,
			`"description":"before upgrade"`, "", fiber.StatusOK},
		{"a container's, to a viewer", "lxc", "snap01", []string{"view:container"},
			`{"data":{"description":"d","env":"API_TOKEN=` + probe + `"}}`, `"env":"**********"`, probe, fiber.StatusOK},
		{"a container's, to whoever manages it", "lxc", "snap01", []string{"view:container", "manage:container"},
			`{"data":{"description":"d","env":"API_TOKEN=` + probe + `"}}`, probe, "", fiber.StatusOK},
		{"an unmasked cloud-init password (older Proxmox)", "qemu", "snap01", []string{"view:vm"},
			`{"data":{"cipassword":"PROBE-CIPASSWORD-NOT-REAL"}}`, `"cipassword":"**********"`, "PROBE-CIPASSWORD-NOT-REAL", fiber.StatusOK},
		{"a container's raw environment line, to a viewer", "lxc", "snap01", []string{"view:container"},
			`{"data":{"lxc":[["lxc.environment","API_TOKEN=PROBE-RAW-ENV-NOT-REAL"]]}}`, `**********`, "PROBE-RAW-ENV-NOT-REAL", fiber.StatusOK},
		{"a leftover vzdump snapshot", "lxc", "vzdump", []string{"view:container"}, `{"data":{"description":"d"}}`,
			`"description":"d"`, "", fiber.StatusOK},
		{"current", "qemu", "current", []string{"view:vm"}, `{"data":{}}`, "", "", fiber.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply("GET /api2/json/nodes/pve-01/"+tt.kind+"/101/snapshot/"+tt.snap+"/config", tt.answer)
			app, _, _, target := snapshotConfigApp(t, tt.kind == "lxc", http.MethodGet, pve, tt.grants...)
			target = strings.Replace(target, "/snapshots/:snap_name/", "/snapshots/"+tt.snap+"/", 1)
			status, _, body := sendFull(t, app, authedRequest(http.MethodGet, target))
			if status != tt.status || !strings.Contains(string(body), tt.want) ||
				(tt.never != "" && strings.Contains(string(body), tt.never)) {
				t.Fatalf("status %d, answer %s; want %d carrying %q and not %q", status, body, tt.status, tt.want, tt.never)
			}
			if tt.status != fiber.StatusOK && len(pve.requests()) != 0 {
				t.Errorf("a refused name reached Proxmox: %v", pve.lines())
			}
		})
	}
}

// The description alone goes to Proxmox, and the audit row names the snapshot, never the
// text (view:audit is every Viewer's).
func TestSnapshotConfigWriteDescription(t *testing.T) {
	t.Parallel()
	const note = "NOTE-TEXT-NOT-FOR-THE-AUDIT-LOG"
	for _, tt := range []struct {
		name, kind, resource string
	}{
		{"a VM's snapshot", "qemu", "vm"},
		{"a container's snapshot", "lxc", "container"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			app, store, guestID, target := snapshotConfigApp(t, tt.kind == "lxc", http.MethodPut, pve, "execute:vm", "execute:container")
			target = strings.Replace(target, "/snapshots/:snap_name/", "/snapshots/snap01/", 1)
			req := jsonRequest(http.MethodPut, target, `{"description":"`+note+`"}`)
			req.Header.Set("X-Test-User", "yes")
			requireAudited(t, app, pve, store, req, auditWant{
				status: fiber.StatusOK, method: http.MethodPut,
				path:  "/api2/json/nodes/pve-01/" + tt.kind + "/101/snapshot/snap01/config",
				form:  url.Values{"description": {note}},
				audit: auditRow(tt.resource, guestID.String(), "snapshot_updated", `{"snap_name":"snap01"}`),
				never: []string{note},
			})
		})
	}
	t.Run("current", func(t *testing.T) {
		t.Parallel()
		pve := &accessUpdatePVE{}
		app, store, _, target := snapshotConfigApp(t, false, http.MethodPut, pve, "execute:vm")
		target = strings.Replace(target, "/snapshots/:snap_name/", "/snapshots/current/", 1)
		req := jsonRequest(http.MethodPut, target, `{"description":"x"}`)
		req.Header.Set("X-Test-User", "yes")
		requireAudited(t, app, pve, store, req, auditWant{status: fiber.StatusBadRequest})
	})
}
