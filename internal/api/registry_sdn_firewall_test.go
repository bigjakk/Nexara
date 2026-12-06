package api

import (
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// A VNet's firewall options and rules reach /cluster/sdn/vnets/{vnet}/firewall,
// a write sends only the keys given, a key both set and in delete is refused
// before Proxmox is asked, and a stale digest is a 409 with nothing audited.
// (The rule digest and 409 of update and delete run in fwRuleRoutes.)
func TestVNetFirewallRoutesReachTheVNetsTree(t *testing.T) {
	t.Parallel()
	base := "/api/v1/clusters/" + testClusterID + "/sdn/vnets/vnet01/firewall"
	pveBase := "/api2/json/cluster/sdn/vnets/vnet01/firewall"
	for _, tt := range []struct {
		name, method, route, suffix, body string
		pick                              func(*handlers.NetworkHandler, *handlers.NodeHandler) Handler
		status                            int
		wantForm                          url.Values
		audits                            int
	}{
		{"options write", fiber.MethodPut, "/options", "/options", `{"policy_forward":"DROP"}`,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.SetSDNVNetFirewallOptions },
			fiber.StatusOK, url.Values{"policy_forward": {"DROP"}}, 1},
		{"options reset", fiber.MethodPut, "/options", "/options", `{"enable":1,"delete":["log_level_forward"]}`,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.SetSDNVNetFirewallOptions },
			fiber.StatusOK, url.Values{"enable": {"1"}, "delete": {"log_level_forward"}}, 1},
		{"sent and deleted", fiber.MethodPut, "/options", "/options", `{"policy_forward":"DROP","delete":["policy_forward"]}`,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.SetSDNVNetFirewallOptions },
			fiber.StatusBadRequest, nil, 0},
		{"stale digest", fiber.MethodPut, "/options", "/options", `{"enable":0,"digest":"` + fwStaleDigest + `"}`,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.SetSDNVNetFirewallOptions },
			fiber.StatusConflict, url.Values{"enable": {"0"}, "digest": {fwStaleDigest}}, 0},
		{"rule create", fiber.MethodPost, "/rules", "/rules", `{"type":"forward","action":"DROP","enable":1}`,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.CreateSDNVNetFirewallRule },
			fiber.StatusCreated, url.Values{"type": {"forward"}, "action": {"DROP"}, "enable": {"1"}}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := fwRuleRoute{method: tt.method, path: vnetFirewallScope + tt.route, target: base + tt.suffix, pick: tt.pick}
			pve := &fwRulePVE{}
			app, dbtx := newFWRuleApp(t, r, pve)
			req := jsonRequest(tt.method, r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != tt.status {
				t.Fatalf("status = %d (%s: %q), want %d", status, env.Error, env.Message, tt.status)
			}
			if tt.wantForm != nil {
				w := pve.only(t)
				if w.method != tt.method || w.path != pveBase+tt.suffix || !reflect.DeepEqual(w.form, tt.wantForm) {
					t.Errorf("Proxmox received %s %s %v, want %s %s %v", w.method, w.path, w.form, tt.method, pveBase+tt.suffix, tt.wantForm)
				}
			} else if len(pve.writes) != 0 {
				t.Errorf("Proxmox was asked %d times, want 0", len(pve.writes))
			}
			if n := dbtx.auditCount(); n != tt.audits {
				t.Errorf("audit rows = %d, want %d", n, tt.audits)
			}
			if tt.audits == 1 {
				if got := dbtx.lastAudit[3]; got != "vnet/vnet01" {
					t.Errorf("audited under %v, want vnet/vnet01", got)
				}
			}
		})
	}
}

// The reads answer Proxmox's list and options, and the VNet name is one path segment.
func TestVNetFirewallReadsAndTheVNetName(t *testing.T) {
	t.Parallel()
	base := "/api/v1/clusters/" + testClusterID + "/sdn/vnets/"
	r := fwRuleRoute{method: fiber.MethodGet, path: vnetFirewallScope + "/options", target: base + "vnet01/firewall/options",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.GetSDNVNetFirewallOptions }}
	pve := &fwRulePVE{reply: `{"enable":1,"policy_forward":"DROP","digest":"` + fwCurrentDigest + `"}`}
	app, _ := newFWRuleApp(t, r, pve)
	req := httptest.NewRequest(r.method, r.target, nil)
	req.Header.Set("X-Test-User", "yes")
	status, _ := send(t, app, req)
	if status != fiber.StatusOK {
		t.Fatalf("read status = %d, want 200", status)
	}
	if w := pve.only(t); w.path != "/api2/json/cluster/sdn/vnets/vnet01/firewall/options" {
		t.Errorf("Proxmox received %s", w.path)
	}

	for _, bad := range []string{"..", "a%2Fb"} {
		pve = &fwRulePVE{}
		app, _ = newFWRuleApp(t, r, pve)
		req = httptest.NewRequest(r.method, base+bad+"/firewall/options", nil)
		req.Header.Set("X-Test-User", "yes")
		if status, _ := send(t, app, req); status != fiber.StatusBadRequest && status != fiber.StatusNotFound {
			t.Errorf("VNet %q answered %d, want a refusal", bad, status)
		}
		if len(pve.writes) != 0 {
			t.Errorf("VNet %q reached Proxmox", bad)
		}
	}
}
