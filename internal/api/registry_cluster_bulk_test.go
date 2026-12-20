package api

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// clusterBulkRouteCount is how many endpoints registerClusterBulkEndpoints declares.
const clusterBulkRouteCount = 4

// The four datacenter bulk calls reach Proxmox with vms repeated and its own
// key spelling (workers by the OLDEST node), hold the caller to execute on the
// kind of every guest they reach (no vms: both), refuse a node below the floor
// and track the worker as a cluster task listing the guests.
func TestClusterBulkRoutesReachProxmoxAndGateByGuestKind(t *testing.T) {
	t.Parallel()
	const live = `{"data":[{"id":"qemu/101","type":"qemu","node":"pve-02","vmid":101},` +
		`{"id":"lxc/200","type":"lxc","node":"pve-01","vmid":200}]}`
	both := []string{"execute:vm", "execute:container", "manage:node"}
	nodes := func(a, b string) []any {
		return []any{db.Node{Name: "pve-01", PveVersion: a}, db.Node{Name: "pve-02", PveVersion: b}}
	}
	for _, tt := range []struct {
		name, action, body string
		versions           []any
		grants             []string
		wantStatus         int
		wantForm           string
	}{
		{"start, repeated vms", "start", `{"vms":[200,101],"timeout":30,"max_workers":3}`,
			nodes("pve-manager/9.1.2/a", "pve-manager/9.1.3/a"), both, http.StatusOK,
			"max-workers=3&timeout=30&vms=200&vms=101"},
		{"workers spelled by the oldest node", "shutdown", `{"vms":[101],"force_stop":false,"max_workers":2}`,
			nodes("pve-manager/9.3.1/a", "pve-manager/9.1.1/a"), []string{"execute:vm"}, http.StatusOK,
			"force-stop=0&maxworkers=2&vms=101"},
		// 9.1.2 ignores the alias the older node needs, and either may receive the call.
		{"workers a 9.1.2 node would ignore", "shutdown", `{"vms":[101],"max_workers":2}`,
			nodes("pve-manager/9.1.2/a", "pve-manager/9.1.1/a"), []string{"execute:vm"}, http.StatusBadRequest, ""},
		{"the same nodes without workers", "shutdown", `{"vms":[101]}`,
			nodes("pve-manager/9.1.2/a", "pve-manager/9.1.1/a"), []string{"execute:vm"}, http.StatusOK, "vms=101"},
		{"suspend to disk", "suspend", `{"to_disk":true,"statestorage":"store01"}`,
			nodes("pve-manager/9.3.1/a", "pve-manager/9.3.1/a"), both, http.StatusOK, "statestorage=store01&to-disk=1"},
		{"migrate", "migrate", `{"target":"pve-02","online":true,"with_local_disks":true}`,
			nodes("pve-manager/9.3.1/a", "pve-manager/9.3.1/a"), both, http.StatusOK,
			"online=1&target=pve-02&with-local-disks=1"},
		{"a node below the floor", "start", `{}`, nodes("pve-manager/9.3.1/a", "pve-manager/9.0.12/a"), both,
			http.StatusBadRequest, ""},
		{"statestorage without to_disk", "suspend", `{"statestorage":"store01"}`,
			nodes("pve-manager/9.3.1/a", "pve-manager/9.3.1/a"), both, http.StatusBadRequest, ""},
		{"a container without execute:container", "start", `{"vms":[101,200]}`,
			nodes("pve-manager/9.3.1/a", "pve-manager/9.3.1/a"), []string{"execute:vm"}, http.StatusForbidden, ""},
		{"no vms needs manage:node too", "shutdown", `{}`,
			nodes("pve-manager/9.3.1/a", "pve-manager/9.3.1/a"), []string{"execute:vm", "execute:container"},
			http.StatusForbidden, ""},
		{"no vms means both kinds", "shutdown", `{}`,
			nodes("pve-manager/9.3.1/a", "pve-manager/9.3.1/a"), []string{"execute:vm", "manage:node"}, http.StatusForbidden, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var forms []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/api2/json/cluster/resources":
					_, _ = w.Write([]byte(live))
				case r.Method == http.MethodPost && r.URL.Path == "/api2/json/cluster/bulk-action/guest/"+tt.action:
					_ = r.ParseForm()
					mu.Lock()
					forms = append(forms, r.PostForm.Encode())
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":"` + bulkUPID + `"}`))
				default:
					return false
				}
				return true
			}}
			path := clusterScope + "/bulk-action/guest/" + tt.action
			handlerOf := map[string]func(*handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error{
				"start": func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error { return h.StartGuestsInCluster },
				"shutdown": func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error {
					return h.ShutDownGuestsInCluster
				},
				"suspend": func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error {
					return h.SuspendGuestsInCluster
				},
				"migrate": func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error {
					return h.MigrateGuestsInCluster
				},
			}
			app, dbtx := newPVEAppAs(t, pve, grantsOf(tt.grants...), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlerOf[tt.action](handlers.NewNodeHandler(q, backupRunEncKey, nil))
				})
			dbtx.lists = map[string][]any{"ListNodesByCluster": tt.versions}
			status, body := sendAs(t, app, http.MethodPost, nodeRoute(path), tt.body)
			mu.Lock()
			defer mu.Unlock()
			if status != tt.wantStatus {
				t.Fatalf("answered %d %s, want %d", status, body, tt.wantStatus)
			}
			if tt.wantForm == "" {
				if len(forms) != 0 {
					t.Errorf("sent %q to Proxmox, want nothing", forms)
				}
				return
			}
			if len(forms) != 1 || forms[0] != tt.wantForm {
				t.Errorf("sent %q, want one form %q", forms, tt.wantForm)
			}
			tasks, audits := dbtx.decodedTasks(t), dbtx.decodedAudits(t)
			if len(tasks) != 1 || tasks[0].upid != bulkUPID || len(audits) != 1 ||
				audits[0].resourceType != "cluster" || audits[0].action != "bulk_"+tt.action {
				t.Errorf("tasks %+v audits %+v, want the UPID tracked once as cluster bulk_%s", tasks, audits, tt.action)
			}
			if tt.name == "start, repeated vms" && !strings.Contains(audits[0].raw, `"vmids":[101,200]`) {
				t.Errorf("audit %s does not list the guests sorted", audits[0].raw)
			}
		})
	}
}

// clusterBulkRoutesOutsideTheClusterCheckShape: the route opens for either
// guest permission, and the handler holds the caller to the kinds it reaches.
var clusterBulkRoutesOutsideTheClusterCheckShape = map[string]string{
	"POST " + clusterScope + "/bulk-action/guest/start":    "Alternatives: execute:vm OR execute:container; the handler checks each kind it reaches",
	"POST " + clusterScope + "/bulk-action/guest/shutdown": "Alternatives: execute:vm OR execute:container; the handler checks each kind it reaches",
	"POST " + clusterScope + "/bulk-action/guest/suspend":  "Alternatives: execute:vm OR execute:container; the handler checks each kind it reaches",
	"POST " + clusterScope + "/bulk-action/guest/migrate":  "Alternatives: execute:vm OR execute:container; the handler checks each kind it reaches",
}

func TestClusterBulkRoutesAreDeclaredAsTallied(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, func(e Endpoint) bool {
		_, ok := clusterBulkRoutesOutsideTheClusterCheckShape[e.Method+" "+e.Path]
		return ok
	})
	if len(declared) != clusterBulkRouteCount || len(clusterBulkRoutesOutsideTheClusterCheckShape) != clusterBulkRouteCount {
		t.Fatalf("declared %d, tallied %d, want %d", len(declared), len(clusterBulkRoutesOutsideTheClusterCheckShape), clusterBulkRouteCount)
	}
	for key, e := range declared {
		if got := e.Permissions.Describe(); !strings.Contains(got, "execute:vm") || !strings.Contains(got, "execute:container") {
			t.Errorf("%s declares %q, want both execute permissions as alternatives", key, got)
		}
	}
}
