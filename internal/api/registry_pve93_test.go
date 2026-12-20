package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Three routes Proxmox VE 9.3 changed, each through its real handler and client against a
// stand-in Proxmox.

// pve93Stub answers each "METHOD /path" in answers with its body (and status), recording
// the form of every write; any other request falls through to the stand-in's own routes.
type pve93Stub struct {
	answers map[string]string
	status  int
	// statuses overrides status for one "METHOD /path".
	statuses map[string]int
	mu       sync.Mutex
	forms    []string
}

func (s *pve93Stub) pve() *backupRunPVE {
	return &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		body, ok := s.answers[r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api2/json")]
		if !ok {
			return false
		}
		if r.Method != http.MethodGet {
			_ = r.ParseForm()
			s.mu.Lock()
			s.forms = append(s.forms, r.PostForm.Encode())
			s.mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		status := s.status
		if st, ok := s.statuses[r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api2/json")]; ok {
			status = st
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(body))
		return true
	}}
}

func (s *pve93Stub) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.forms)
}

func sendAs(t *testing.T, app *fiber.App, method, target, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Test-User", "yes")
	return sendBody(t, app, req)
}

// The create and clone dialogs fill in Proxmox's own suggestion, which follows the
// cluster's next-id range and 9.3's "unique"; a container-only operator may ask too.
func TestNextVMIDAnswersProxmoxsSuggestion(t *testing.T) {
	t.Parallel()
	stub := &pve93Stub{answers: map[string]string{"GET /cluster/nextid": `{"data":"5000"}`}}
	path := clusterScope + "/next-vmid"
	app, _ := newPVEAppAs(t, stub.pve(), grantsOf("view:container"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewVMHandler(q, backupRunEncKey, nil).GetNextVMID
		})
	status, body := sendAs(t, app, http.MethodGet, backupRoute(path), "")
	if status != http.StatusOK || strings.TrimSpace(string(body)) != `{"vmid":5000}` {
		t.Errorf("answered %d %s, want 200 {\"vmid\":5000}", status, body)
	}
}

// 9.3 pools hold VNets: a member reads back with its network and text, and leaves by
// `network`, not by `vms`.
func TestPoolVNetMember(t *testing.T) {
	t.Parallel()
	const member = `{"id":"network/vnet/zone01/vnet01","type":"network","network-type":"vnet",` +
		`"network":"vnet/zone01/vnet01","text":"vnet01 (zone01)"}`
	stub := &pve93Stub{answers: map[string]string{
		"GET /pools": `{"data":[{"poolid":"pool01","members":[` + member + `]}]}`,
		"PUT /pools": `{"data":null}`,
	}}
	path := clusterScope + "/pools/:pool_id"
	target := strings.Replace(backupRoute(path), ":pool_id", "pool01", 1)

	release := map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID), PveVersion: "9.3"}}
	read, readDB := newPVEAppAs(t, stub.pve(), grantsOf("view:pool"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewPoolHandler(q, backupRunEncKey, nil).GetPool
		})
	readDB.lookups = release
	if status, body := sendAs(t, read, http.MethodGet, target, ""); status != http.StatusOK ||
		!strings.Contains(string(body), `"network":"vnet/zone01/vnet01"`) ||
		!strings.Contains(string(body), `"text":"vnet01 (zone01)"`) {
		t.Errorf("read answered %d %s, want the member's network and text", status, body)
	}

	update, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("manage:pool"), fiber.MethodPut, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewPoolHandler(q, backupRunEncKey, nil).UpdatePool
		})
	dbtx.lookups = release
	status, body := sendAs(t, update, http.MethodPut, target, `{"network":"vnet/zone01/vnet01","delete":"1"}`)
	if want := []string{"delete=1&network=vnet%2Fzone01%2Fvnet01&poolid=pool01"}; status != http.StatusOK || !slices.Equal(stub.sent(), want) {
		t.Errorf("answered %d %s after sending %v; want 200 after %v", status, body, stub.sent(), want)
	}
	if audits := dbtx.decodedAudits(t); len(audits) != 1 || audits[0].details["network"] != "vnet/zone01/vnet01" {
		t.Errorf("audit rows %+v, want one naming the VNet", audits)
	}
}

// Entering maintenance has HA move every guest off the node, so it needs execute on the
// guests it moves, as Evacuate does, and an unreadable list refuses. Leaving it lets HA
// move guests back, and which ones is HA's choice, so it needs execute on both kinds.
func TestNodeMaintenanceNeedsExecuteOnTheGuestsItMoves(t *testing.T) {
	t.Parallel()
	const path = clusterScope + "/nodes/:node_name/maintenance"
	for _, tt := range []struct {
		name, body string
		grants     []string
		guests     bool
		want       int
		wantSent   []string
	}{
		{"manage:node alone, entering", `{"enable":true}`, []string{"manage:node"}, true, http.StatusForbidden, nil},
		{"with execute:vm, entering", `{"enable":true}`, []string{"manage:node", "execute:vm"}, true, http.StatusOK, []string{"maintenance-mode=enable"}},
		{"execute:vm alone, leaving", `{"enable":false}`, []string{"manage:node", "execute:vm"}, true, http.StatusForbidden, nil},
		{"with execute on both kinds, leaving", `{"enable":false}`, []string{"manage:node", "execute:vm", "execute:container"}, true,
			http.StatusOK, []string{"maintenance-mode=disable"}},
		{"the guest list cannot be read", `{"enable":true}`, []string{"manage:node"}, false, http.StatusBadGateway, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			answers := map[string]string{"PUT /nodes/pve-01/maintenance": `{"data":null}`, "GET /nodes/pve-01/lxc": `{"data":[]}`}
			stub := &pve93Stub{answers: answers, statuses: map[string]int{}}
			if tt.guests {
				answers["GET /nodes/pve-01/qemu"] = `{"data":[{"vmid":101,"name":"linux01","status":"running"}]}`
			} else {
				answers["GET /nodes/pve-01/qemu"] = `{"data":null}`
				stub.statuses["GET /nodes/pve-01/qemu"] = http.StatusInternalServerError
			}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(tt.grants...), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).SetNodeMaintenance
				})
			dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID), PveVersion: "9.3"}}
			status, body := sendAs(t, app, http.MethodPost, strings.Replace(backupRoute(path), ":node_name", "pve-01", 1), tt.body)
			if status != tt.want || !slices.Equal(stub.sent(), tt.wantSent) {
				t.Errorf("answered %d %s after sending %v; want %d after %v", status, body, stub.sent(), tt.want, tt.wantSent)
			}
		})
	}
}

// From 9.2.33 node maintenance goes through Proxmox's API. A cluster known to be older, an API
// node without the call (501) or a refusal (403) gets the ha-manager command over SSH, which
// first reads the SSH credential; with none stored here, a refusal is answered as itself.
func TestNodeMaintenanceUsesTheAPIFrom93(t *testing.T) {
	t.Parallel()
	const path = clusterScope + "/nodes/:node_name/maintenance"
	for _, tt := range []struct {
		name, version    string
		status, want     int
		wantAPI, wantSSH bool
	}{
		{"9.3", "9.3", 0, http.StatusOK, true, false},
		{"9.3, API node without the call", "9.3", http.StatusNotImplemented, http.StatusForbidden, true, true},
		{"9.3, token without Sys.Modify", "9.3", http.StatusForbidden, http.StatusForbidden, true, true},
		{"9.2, patch unknown", "9.2", 0, http.StatusOK, true, false},
		{"9.1", "9.1", 0, http.StatusBadGateway, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"PUT /nodes/pve-01/maintenance": `{"data":null}`,
				"GET /nodes/pve-01/qemu":        `{"data":[]}`, "GET /nodes/pve-01/lxc": `{"data":[]}`,
			}, status: tt.status, statuses: map[string]int{"GET /nodes/pve-01/qemu": 200, "GET /nodes/pve-01/lxc": 200}}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("manage:node"), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).SetNodeMaintenance
				})
			dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID), PveVersion: tt.version}}
			status, body := sendAs(t, app, http.MethodPost, strings.Replace(backupRoute(path), ":node_name", "pve-01", 1), `{"enable":true}`)

			var want []string
			if tt.wantAPI {
				want = []string{"maintenance-mode=enable"}
			}
			if got := stub.sent(); !slices.Equal(got, want) {
				t.Errorf("sent %v to Proxmox's maintenance call, want %v", got, want)
			}
			if ssh := slices.Contains(dbtx.asked, "GetClusterSSHCredentials"); ssh != tt.wantSSH {
				t.Errorf("read the SSH credential: %v, want %v (answered %d %s)", ssh, tt.wantSSH, status, body)
			}
			if status != tt.want {
				t.Errorf("answered %d %s, want %d", status, body, tt.want)
			}
		})
	}
}
