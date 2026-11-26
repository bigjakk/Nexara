package api

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// A rule PUT changes only the fields it carries: an omitted enable is not
// sent (it used to write 0 and disable the rule), and a field sent as ""
// goes in PVE's `delete` list. Driven through the real declaration, handler
// and client; the node and guest paths get one row each, not a matrix.
func TestFirewallRuleUpdateSendsOnlyTheFieldsGiven(t *testing.T) {
	t.Parallel()
	routes := map[string]fwRuleRoute{}
	for _, r := range fwRuleRoutes() {
		routes[r.name] = r
	}
	for _, tt := range []struct {
		route string
		body  string
		want  url.Values
	}{
		{"cluster update", `{"comment":"web"}`, url.Values{"comment": {"web"}}},
		{"cluster update", `{"dport":"","comment":""}`, url.Values{"delete": {"dport,comment"}}},
		{"cluster update", `{"enable":0,"dport":"22"}`, url.Values{"enable": {"0"}, "dport": {"22"}}},
		{"cluster update", `{"icmp-type":"echo-request"}`, url.Values{"icmp-type": {"echo-request"}}},
		{"cluster update", `{"icmp-type":""}`, url.Values{"delete": {"icmp-type"}}},
		{"cluster update", `{"moveto":3,"comment":"web"}`, url.Values{"moveto": {"3"}}},
		{"node update", `{"comment":"web"}`, url.Values{"comment": {"web"}}},
		{"guest update", `{"source":"","action":"DROP"}`, url.Values{"action": {"DROP"}, "delete": {"source"}}},
		{"security group update", `{"comment":"web"}`, url.Values{"comment": {"web"}}},
	} {
		t.Run(tt.route+" "+tt.body, func(t *testing.T) {
			r := routes[tt.route]
			pve := &fwRulePVE{}
			app, _ := newFWRuleApp(t, r, pve)
			req := jsonRequest(r.method, r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != fiber.StatusOK {
				t.Fatalf("status = %d (%s: %q), want 200", status, env.Error, env.Message)
			}
			if got := pve.only(t).form; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Proxmox received form %v, want %v", got, tt.want)
			}
		})
	}
}

// The alias PUT reads the alias first and fills what the caller left out, so
// the semantics hold on a Proxmox that requires cidr and drops an omitted
// comment; the read's digest is sent unless the caller gave one.
func TestFirewallAliasUpdateRouteFillsFromTheRead(t *testing.T) {
	t.Parallel()
	r := fwRuleRoute{method: fiber.MethodPut, path: firewallScope + "/aliases/:name",
		target: "/api/v1/clusters/" + testClusterID + "/firewall/aliases/alias01",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
			return n.UpdateFirewallAlias
		}}
	const read = `[{"name":"Alias01","cidr":"192.0.2.0/24","comment":"web","digest":"` + fwCurrentDigest + `"}]`
	for _, tt := range []struct {
		name       string
		body       string
		wantStatus int
		want       url.Values
	}{
		{"rename only", `{"rename":"alias02"}`, fiber.StatusOK, url.Values{
			"rename": {"alias02"}, "cidr": {"192.0.2.0/24"}, "comment": {"web"}, "digest": {fwCurrentDigest}}},
		{"comment cleared", `{"comment":""}`, fiber.StatusOK, url.Values{
			"cidr": {"192.0.2.0/24"}, "comment": {""}, "digest": {fwCurrentDigest}}},
		{"alias read back without an address", `{"comment":""}`, fiber.StatusBadGateway, nil},
		{"stale digest", `{"digest":"` + fwStaleDigest + `"}`, fiber.StatusConflict, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			list := read
			if tt.name == "alias read back without an address" {
				list = `[{"name":"alias01","digest":"` + fwCurrentDigest + `"}]`
			}
			pve := &fwRulePVE{read: list}
			app, _ := newFWRuleApp(t, r, pve)
			req := jsonRequest(r.method, r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != tt.wantStatus {
				t.Fatalf("status = %d (%s: %q), want %d", status, env.Error, env.Message, tt.wantStatus)
			}
			if tt.want == nil {
				if tt.wantStatus == fiber.StatusBadGateway && len(pve.writes) != 0 {
					t.Errorf("a write went out: %v", pve.writes)
				}
				return
			}
			if got := pve.only(t).form; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Proxmox received form %v, want %v", got, tt.want)
			}
		})
	}
}
