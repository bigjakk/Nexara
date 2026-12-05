package api

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// nodeFirewallOptionRouteCount is how many endpoints registerNodeFirewallOptionEndpoints
// declares; the permissions are network's, not node's, as the node's firewall rules.
const nodeFirewallOptionRouteCount = 2

var nodeFirewallOptionPermissions = map[string]string{
	"GET " + nodeScope + "/:node_name/firewall/options": "view:network",
	"PUT " + nodeScope + "/:node_name/firewall/options": "manage:network",
}

func TestNodeFirewallOptionRoutesAreNetworkChecks(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, func(e Endpoint) bool {
		_, ok := nodeFirewallOptionPermissions[e.Method+" "+e.Path]
		return ok
	})
	if len(declared) != nodeFirewallOptionRouteCount {
		t.Fatalf("declared %d, want %d", len(declared), nodeFirewallOptionRouteCount)
	}
	for key, want := range nodeFirewallOptionPermissions {
		if got := declared[key].Permissions.Describe(); got != want {
			t.Errorf("%s declares %q, want %q", key, got, want)
		}
	}
}

// A node's firewall options are read and written on the node's own tree; a
// write sends the keys given only, refuses a key both sent and in delete, a
// key the node is too old for, and a stale digest. The read answers in
// pve-firewall's shape (0/1 flags, absent keys).
func TestNodeFirewallOptionsRoute(t *testing.T) {
	t.Parallel()
	target := "/api/v1/clusters/" + testClusterID + "/nodes/pve-01/firewall/options"
	read := func(_ *handlers.NetworkHandler, n *handlers.NodeHandler) Handler { return n.GetNodeFirewallOptions }
	write := func(_ *handlers.NetworkHandler, n *handlers.NodeHandler) Handler { return n.SetNodeFirewallOptions }
	for _, tt := range []struct {
		name, method, body, nodeVersion string
		wantStatus                      int
		want                            url.Values // nil: nothing may reach Proxmox
	}{
		{"read", fiber.MethodGet, "", "", 200, url.Values{}},
		{"helpers joined", fiber.MethodPut, `{"nf_conntrack_helpers":["ftp","sip"]}`, "", 200,
			url.Values{"nf_conntrack_helpers": {"ftp,sip"}}},
		{"sent keys only", fiber.MethodPut, `{"log_level_in":"info","nf_conntrack_max":65536,"enable":1,"digest":"` + fwCurrentDigest + `"}`, "",
			200, url.Values{"log_level_in": {"info"}, "nf_conntrack_max": {"65536"}, "enable": {"1"}, "digest": {fwCurrentDigest}}},
		{"delete", fiber.MethodPut, `{"delete":["nf_conntrack_max","tcpflags"]}`, "", 200,
			url.Values{"delete": {"nf_conntrack_max,tcpflags"}}},
		{"sent and deleted", fiber.MethodPut, `{"ndp":0,"delete":["ndp"]}`, "", 400, nil},
		{"below the integer minimum", fiber.MethodPut, `{"nf_conntrack_max":100}`, "", 400, nil},
		{"unknown helper", fiber.MethodPut, `{"nf_conntrack_helpers":["ftp","gopher"]}`, "", 400, nil},
		{"nftables on 8.1", fiber.MethodPut, `{"nftables":1}`, "8.1.4", 400, nil},
		{"forward level on 8.2", fiber.MethodPut, `{"log_level_forward":"info"}`, "8.2.2", 400, nil},
		{"forward level on 9.3", fiber.MethodPut, `{"log_level_forward":"info"}`, "9.3.1", 200,
			url.Values{"log_level_forward": {"info"}}},
		{"stale digest", fiber.MethodPut, `{"enable":1,"digest":"0000"}`, "", 409, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pick := write
			if tt.method == fiber.MethodGet {
				pick = read
			}
			r := fwRuleRoute{method: tt.method, path: nodeScope + "/:node_name/firewall/options", target: target, pick: pick}
			pve := &fwRulePVE{reply: `{"enable":1,"log_level_in":"nolog","digest":"` + fwCurrentDigest + `"}`}
			app, dbtx := newFWRuleApp(t, r, pve)
			dbtx.nodeVersion = tt.nodeVersion
			req := jsonRequest(tt.method, target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != tt.wantStatus {
				t.Fatalf("status = %d (%s: %q), want %d", status, env.Error, env.Message, tt.wantStatus)
			}
			pve.mu.Lock()
			writes := append([]fwRuleWrite(nil), pve.writes...)
			pve.mu.Unlock()
			if tt.want == nil && tt.wantStatus == 400 {
				if len(writes) != 0 {
					t.Fatalf("Proxmox received %+v, want nothing", writes)
				}
				return
			}
			if tt.wantStatus == 409 {
				if dbtx.auditCount() != 0 {
					t.Errorf("a refused write was audited")
				}
				return
			}
			w := pve.only(t)
			if w.method != tt.method || w.path != "/api2/json/nodes/pve-01/firewall/options" {
				t.Fatalf("Proxmox received %s %s", w.method, w.path)
			}
			if !reflect.DeepEqual(w.form, tt.want) {
				t.Errorf("Proxmox received form %v, want %v", w.form, tt.want)
			}
		})
	}
}
