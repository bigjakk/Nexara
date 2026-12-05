package api

import (
	"net/http"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

const bulkUPID = "UPID:pve-01:00001234:0001ABCD:65000000:startall::user@pam:"

// The four bulk calls reach Proxmox under its spelling of each parameter (the
// workers key by node version), hold the caller to execute on the kind of each
// guest they reach, refuse suspend below its floor, and track the task.
func TestNodeBulkRoutesReachProxmoxAndGateByGuestKind(t *testing.T) {
	t.Parallel()
	// What /cluster/resources?type=vm answers: 101 a VM, 200 a container.
	const live = `{"data":[{"id":"qemu/101","type":"qemu","node":"pve-01","vmid":101},` +
		`{"id":"lxc/200","type":"lxc","node":"pve-01","vmid":200}]}`
	for _, tt := range []struct {
		name, action, body, version string
		grants                      []string
		wantStatus                  int
		wantForm                    string
	}{
		{"start, 9.1.2", "startall", `{"vms":[101],"force":true,"max_workers":3}`, "pve-manager/9.1.2/abc",
			[]string{"manage:node", "execute:vm"}, http.StatusOK, "force=1&max-workers=3&vms=101"},
		{"start, workers before 9.1.2", "startall", `{"max_workers":3}`, "pve-manager/9.1.1/abc",
			[]string{"manage:node", "execute:vm", "execute:container"}, http.StatusBadRequest, ""},
		{"shutdown", "stopall", `{"vms":[101,200],"force_stop":false,"timeout":60}`, "pve-manager/9.1.2/abc",
			[]string{"manage:node", "execute:vm", "execute:container"}, http.StatusOK, "force-stop=0&timeout=60&vms=101%2C200"},
		{"migrate, workers before 9.1.2", "migrateall", `{"target":"pve-02","with_local_disks":true,"max_workers":2}`,
			"pve-manager/9.1.1/abc", []string{"manage:node", "execute:vm", "execute:container"}, http.StatusOK,
			"maxworkers=2&target=pve-02&with-local-disks=1"},
		{"suspend below 8.0.8", "suspendall", `{}`, "pve-manager/8.0.7/abc",
			[]string{"manage:node", "execute:vm", "execute:container"}, http.StatusBadRequest, ""},
		{"a container without execute:container", "stopall", `{"vms":[101,200]}`, "pve-manager/9.1.2/abc",
			[]string{"manage:node", "execute:vm"}, http.StatusForbidden, ""},
		{"no vms means both kinds", "startall", `{}`, "pve-manager/9.1.2/abc",
			[]string{"manage:node", "execute:vm"}, http.StatusForbidden, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var forms []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/api2/json/cluster/resources" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(live))
					return true
				}
				if r.Method != http.MethodPost || r.URL.Path != "/api2/json/nodes/pve-01/"+tt.action {
					return false
				}
				_ = r.ParseForm()
				mu.Lock()
				forms = append(forms, r.PostForm.Encode())
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":"` + bulkUPID + `"}`))
				return true
			}}
			path := nodeScope + "/:node_name/" + tt.action
			handlerOf := map[string]func(*handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error{
				"startall":   func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error { return h.StartAllGuests },
				"stopall":    func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error { return h.StopAllGuests },
				"suspendall": func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error { return h.SuspendAllGuests },
				"migrateall": func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error { return h.MigrateAllGuests },
			}
			app, dbtx := newPVEAppAs(t, pve, grantsOf(tt.grants...), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlerOf[tt.action](handlers.NewNodeHandler(q, backupRunEncKey, nil))
				})
			dbtx.lookups = map[string]any{"GetNodeByClusterAndName": db.Node{Name: "pve-01", PveVersion: tt.version}}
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
			if tasks := dbtx.decodedTasks(t); len(tasks) != 1 || tasks[0].upid != bulkUPID || tasks[0].node != "pve-01" {
				t.Errorf("task rows %+v, want the UPID tracked once on pve-01", tasks)
			}
		})
	}
}

// nodeBulkRouteCount is how many endpoints registerNodeBulkEndpoints declares.
const nodeBulkRouteCount = 5

// nodeBulkPermissions is each route's gate; the bulk actions add execute checks
// in the handler, which TestNodeBulkAction... holds.
var nodeBulkPermissions = map[string]string{
	"POST " + nodeScope + "/:node_name/wakeonlan":  "manage:node",
	"POST " + nodeScope + "/:node_name/startall":   "manage:node",
	"POST " + nodeScope + "/:node_name/stopall":    "manage:node",
	"POST " + nodeScope + "/:node_name/suspendall": "manage:node",
	"POST " + nodeScope + "/:node_name/migrateall": "manage:node",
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

// The guests' kinds are read from Proxmox at the call, not from the inventory
// (a VMID recreated as the other kind is not yet there), and a failed read
// refuses; an empty vms is refused, not read as "every guest"; the audit row
// lists what was sent.
func TestNodeBulkReadsKindsLiveRefusesEmptyVMsAndAuditsWhatItSent(t *testing.T) {
	t.Parallel()
	const (
		recreated = `{"data":[{"id":"lxc/101","type":"lxc","node":"pve-01","vmid":101}]}`
		mixed     = `{"data":[{"id":"qemu/101","type":"qemu","node":"pve-01","vmid":101},` +
			`{"id":"lxc/200","type":"lxc","node":"pve-01","vmid":200}]}`
	)
	for _, tt := range []struct {
		name, body, resources string
		resourcesStatus       int
		grants                []string
		wantStatus            int
		wantAudit             []string
	}{
		{"recreated as a container", `{"vms":[101]}`, recreated, http.StatusOK,
			[]string{"manage:node", "execute:vm"}, http.StatusForbidden, nil},
		{"the read fails", `{"vms":[101]}`, `{"message":"down"}`, http.StatusInternalServerError,
			[]string{"manage:node", "execute:vm", "execute:container"}, http.StatusBadGateway, nil},
		{"an empty list", `{"vms":[]}`, mixed, http.StatusOK,
			[]string{"manage:node", "execute:vm", "execute:container"}, http.StatusBadRequest, nil},
		{"the audit row", `{"vms":[200,101,101],"force_stop":true,"timeout":60,"max_workers":2}`, mixed, http.StatusOK,
			[]string{"manage:node", "execute:vm", "execute:container"}, http.StatusOK,
			[]string{`"vmids":[101,200]`, `"force_stop":true`, `"timeout":60`, `"max_workers":2`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api2/json/cluster/resources":
					w.WriteHeader(tt.resourcesStatus)
					_, _ = w.Write([]byte(tt.resources))
				case "/api2/json/nodes/pve-01/stopall":
					_, _ = w.Write([]byte(`{"data":"` + bulkUPID + `"}`))
				default:
					return false
				}
				return true
			}}
			path := nodeScope + "/:node_name/stopall"
			app, dbtx := newPVEAppAs(t, pve, grantsOf(tt.grants...), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).StopAllGuests
				})
			dbtx.lookups = map[string]any{"GetNodeByClusterAndName": db.Node{Name: "pve-01", PveVersion: "pve-manager/9.1.2/abc"}}
			status, body := sendAs(t, app, http.MethodPost, nodeRoute(path), tt.body)
			if status != tt.wantStatus {
				t.Fatalf("answered %d %s, want %d", status, body, tt.wantStatus)
			}
			audits := dbtx.decodedAudits(t)
			if tt.wantAudit == nil && len(audits) != 0 {
				t.Errorf("audited %d rows for a refused call", len(audits))
			}
			for _, want := range tt.wantAudit {
				if len(audits) != 1 || !containsAll(audits[0].raw, want) {
					t.Errorf("audit %+v lacks %s", audits, want)
				}
			}
		})
	}
}
