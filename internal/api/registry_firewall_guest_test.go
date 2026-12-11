package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The four guest-firewall routes serve VMs AND containers: :vm_id is a
// Proxmox VMID, and the guest's vms row says which kind it is. Proxmox keeps
// the two firewalls in separate trees — /nodes/{node}/qemu/{vmid}/firewall
// and /nodes/{node}/lxc/{vmid}/firewall — so the request Proxmox receives
// must follow the row's type. Driven through the REAL declarations and
// handlers with the same stand-ins as registry_firewall_digest_test.go.

// The guest options write is one of the cluster page's object mutations
// (clusterObjectAudits, registry_history_guard_test.go), filed under
// firewall_options as a guest's rules are under firewall_rule. Added here, as
// the catch-all rule for shared tables asks.
func init() {
	clusterObjectAudits["NetworkHandler.SetGuestFirewallOptions"] = []string{"firewall_options"}
	for name, kind := range map[string]string{
		"CreateGuestFirewallAlias": "firewall_alias", "UpdateGuestFirewallAlias": "firewall_alias",
		"DeleteGuestFirewallAlias": "firewall_alias",
		"CreateGuestFirewallIPSet": "firewall_ipset", "UpdateGuestFirewallIPSet": "firewall_ipset",
		"DeleteGuestFirewallIPSet":      "firewall_ipset",
		"AddGuestFirewallIPSetEntry":    "firewall_ipset_entry",
		"UpdateGuestFirewallIPSetEntry": "firewall_ipset_entry",
		"DeleteGuestFirewallIPSetEntry": "firewall_ipset_entry",
	} {
		clusterObjectAudits["NetworkHandler."+name] = []string{kind}
	}
}

// guestFWRoute is one guest-firewall route, with the part of the Proxmox path
// after /nodes/pve-01/{type}/101/firewall/rules.
type guestFWRoute struct {
	fwRuleRoute
	suffix     string
	wantStatus int
}

func guestFWRoutes() []guestFWRoute {
	target := "/api/v1/clusters/" + testClusterID + "/vms/101/firewall/rules"
	return []guestFWRoute{
		{fwRuleRoute{name: "list", method: fiber.MethodGet, path: guestFirewallScope + "/rules", target: target,
			pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.ListVMFirewallRules }},
			"", fiber.StatusOK},
		{fwRuleRoute{name: "create", method: fiber.MethodPost, path: guestFirewallScope + "/rules", target: target,
			pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.CreateVMFirewallRule }},
			"", fiber.StatusCreated},
		{fwRuleRoute{name: "update", method: fiber.MethodPut, path: guestFirewallScope + "/rules/:pos", target: target + "/3",
			pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.UpdateVMFirewallRule }},
			"/3", fiber.StatusOK},
		{fwRuleRoute{name: "delete", method: fiber.MethodDelete, path: guestFirewallScope + "/rules/:pos", target: target + "/3",
			pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteVMFirewallRule }},
			"/3", fiber.StatusOK},
	}
}

func guestFWRequest(r guestFWRoute) *http.Request {
	var req *http.Request
	switch r.method {
	case fiber.MethodGet, fiber.MethodDelete:
		req = httptest.NewRequest(r.method, r.target, nil)
	default:
		req = jsonRequest(r.method, r.target, `{"type":"in","action":"ACCEPT","enable":1}`)
	}
	req.Header.Set("X-Test-User", "yes")
	return req
}

// TestGuestFirewallRoutesFollowTheGuestType: a VM row sends the request to the
// qemu tree and a container row to the lxc tree, on all four routes.
func TestGuestFirewallRoutesFollowTheGuestType(t *testing.T) {
	for _, r := range guestFWRoutes() {
		for _, guestType := range []string{"qemu", "lxc"} {
			t.Run(r.name+"/"+guestType, func(t *testing.T) {
				pve := &fwRulePVE{}
				app, dbtx := newFWRuleAppForGuest(t, r.fwRuleRoute, pve, guestType)

				if status, env := send(t, app, guestFWRequest(r)); status != r.wantStatus {
					t.Fatalf("status = %d (%s: %q), want %d", status, env.Error, env.Message, r.wantStatus)
				}
				w := pve.only(t)
				want := "/api2/json/nodes/pve-01/" + guestType + "/101/firewall/rules" + r.suffix
				if w.method != r.method || w.path != want {
					t.Fatalf("Proxmox received %s %s, want %s %s", w.method, w.path, r.method, want)
				}
				wantAudits := 1
				if r.method == fiber.MethodGet {
					wantAudits = 0
				}
				if n := dbtx.auditCount(); n != wantAudits {
					t.Errorf("recorded %d audit rows, want %d", n, wantAudits)
				}
			})
		}
	}
}

// TestGuestFirewallRoutesRefuseAnUnknownGuestType: a row whose type is
// neither "qemu" nor "lxc" reaches Proxmox on neither tree. It is Nexara's
// own inconsistency, so it is a 500 rather than a 400, and nothing is
// audited because nothing happened.
func TestGuestFirewallRoutesRefuseAnUnknownGuestType(t *testing.T) {
	for _, r := range guestFWRoutes() {
		t.Run(r.name, func(t *testing.T) {
			pve := &fwRulePVE{}
			app, dbtx := newFWRuleAppForGuest(t, r.fwRuleRoute, pve, "pve-01")

			if status, env := send(t, app, guestFWRequest(r)); status != fiber.StatusInternalServerError {
				t.Fatalf("status = %d (%s: %q), want 500", status, env.Error, env.Message)
			}
			pve.mu.Lock()
			n := len(pve.writes)
			pve.mu.Unlock()
			if n != 0 {
				t.Fatalf("Proxmox received %d requests, want none: %+v", n, pve.writes)
			}
			if a := dbtx.auditCount(); a != 0 {
				t.Errorf("recorded %d audit rows, want 0", a)
			}
		})
	}
}

// A guest's options are read and written on its own qemu or lxc tree, as its
// row says, and a write sends only the keys given: pve-firewall's
// update_options merges. The read answers in GET …/firewall/options's shape.
func TestGuestFirewallOptionsReachTheGuestsTree(t *testing.T) {
	t.Parallel()
	target := "/api/v1/clusters/" + testClusterID + "/vms/101/firewall/options"
	read := func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.GetGuestFirewallOptions }
	write := func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.SetGuestFirewallOptions }
	for _, guestType := range []string{"qemu", "lxc"} {
		for _, tt := range []struct {
			name, method, body string
			pick               func(*handlers.NetworkHandler, *handlers.NodeHandler) Handler
			want               url.Values
		}{
			{"read", fiber.MethodGet, "", read, url.Values{}},
			{"write", fiber.MethodPut, `{"policy_in":"ACCEPT"}`, write, url.Values{"policy_in": {"ACCEPT"}}},
		} {
			t.Run(guestType+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				r := fwRuleRoute{method: tt.method, path: guestFirewallScope + "/options", target: target, pick: tt.pick}
				pve := &fwRulePVE{reply: `{"enable":1,"policy_in":"DROP","digest":"` + fwCurrentDigest + `"}`}
				app, _ := newFWRuleAppForGuest(t, r, pve, guestType)
				req := httptest.NewRequest(tt.method, target, nil)
				if tt.body != "" {
					req = jsonRequest(tt.method, target, tt.body)
				}
				req.Header.Set("X-Test-User", "yes")
				if status, env := send(t, app, req); status != fiber.StatusOK {
					t.Fatalf("status = %d (%s: %q), want 200", status, env.Error, env.Message)
				}
				w := pve.only(t)
				if want := "/api2/json/nodes/pve-01/" + guestType + "/101/firewall/options"; w.method != tt.method || w.path != want {
					t.Fatalf("Proxmox received %s %s, want %s %s", w.method, w.path, tt.method, want)
				}
				if got := w.form; !reflect.DeepEqual(got, tt.want) {
					t.Errorf("Proxmox received form %v, want %v", got, tt.want)
				}
			})
		}
	}
}

// A guest option both given a value and in delete is a 400 before Proxmox.
func TestGuestFirewallOptionsRefuseAKeySentAndDeleted(t *testing.T) {
	t.Parallel()
	target := "/api/v1/clusters/" + testClusterID + "/vms/101/firewall/options"
	r := fwRuleRoute{method: fiber.MethodPut, path: guestFirewallScope + "/options", target: target,
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.SetGuestFirewallOptions }}
	pve := &fwRulePVE{}
	app, _ := newFWRuleAppForGuest(t, r, pve, "qemu")
	req := jsonRequest(r.method, target, `{"policy_in":"DROP","delete":["policy_in"]}`)
	req.Header.Set("X-Test-User", "yes")
	if status, env := send(t, app, req); status != fiber.StatusBadRequest {
		t.Fatalf("status = %d (%s: %q), want 400", status, env.Error, env.Message)
	}
	pve.mu.Lock()
	defer pve.mu.Unlock()
	if len(pve.writes) != 0 {
		t.Errorf("Proxmox received %v, want nothing", pve.writes)
	}
}

// A guest's alias and IP set routes reach its own qemu or lxc tree, as the
// cluster's reach /cluster/firewall, and an object is filed under vm/<vmid>/.
// The updates read the list or entries first, as the cluster's do.
func TestGuestFirewallSetRoutesReachTheGuestsTree(t *testing.T) {
	t.Parallel()
	base := "/api/v1/clusters/" + testClusterID + "/vms/101/firewall/"
	aliasList := `[{"name":"alias01","cidr":"192.0.2.0/24","digest":"` + fwCurrentDigest + `"}]`
	entryList := `[{"cidr":"192.0.2.0/24","digest":"` + fwCurrentDigest + `"}]`
	type pick = func(*handlers.NetworkHandler, *handlers.NodeHandler) Handler
	for _, tt := range []struct {
		name, method, route, target, body, reply, upstream string
		reads                                              int // GETs before the one request that is the route's own
		pick                                               pick
	}{
		{"alias list", "GET", "/aliases", "aliases", "", "[]", "aliases", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.ListGuestFirewallAliases }},
		{"alias create", "POST", "/aliases", "aliases", `{"name":"alias01","cidr":"192.0.2.1"}`, "", "aliases", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.CreateGuestFirewallAlias }},
		{"alias update", "PUT", "/aliases/:name", "aliases/alias01", `{"comment":"c"}`, aliasList, "aliases/alias01", 1,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.UpdateGuestFirewallAlias }},
		{"alias delete", "DELETE", "/aliases/:name", "aliases/alias01", "", "", "aliases/alias01", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteGuestFirewallAlias }},
		{"set list", "GET", "/ipset", "ipset", "", "[]", "ipset", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.ListGuestFirewallIPSets }},
		{"set create", "POST", "/ipset", "ipset", `{"name":"set01"}`, "", "ipset", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.CreateGuestFirewallIPSet }},
		{"set update", "PUT", "/ipset/:name", "ipset/set01", `{"comment":"c"}`, "", "ipset", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.UpdateGuestFirewallIPSet }},
		{"set delete", "DELETE", "/ipset/:name", "ipset/set01", "", "", "ipset/set01", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteGuestFirewallIPSet }},
		{"entries list", "GET", "/ipset/:name/entries", "ipset/set01/entries", "", "[]", "ipset/set01", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
				return n.ListGuestFirewallIPSetEntries
			}},
		{"entry add", "POST", "/ipset/:name/entries", "ipset/set01/entries", `{"cidr":"192.0.2.1"}`, "", "ipset/set01", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.AddGuestFirewallIPSetEntry }},
		{"entry update", "PUT", "/ipset/:name/entries/:cidr", "ipset/set01/entries/192.0.2.0%2F24", `{"comment":"c"}`, entryList,
			"ipset/set01/192.0.2.0/24", 1,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
				return n.UpdateGuestFirewallIPSetEntry
			}},
		{"entry delete", "DELETE", "/ipset/:name/entries/:cidr", "ipset/set01/entries/192.0.2.0%2F24", "", "",
			"ipset/set01/192.0.2.0/24", 0,
			func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
				return n.DeleteGuestFirewallIPSetEntry
			}},
	} {
		for _, guestType := range []string{"qemu", "lxc"} {
			t.Run(tt.name+"/"+guestType, func(t *testing.T) {
				t.Parallel()
				r := fwRuleRoute{method: tt.method, path: guestFirewallScope + tt.route, pick: tt.pick}
				pve := &fwRulePVE{reply: tt.reply}
				app, dbtx := newFWRuleAppForGuest(t, r, pve, guestType)
				req := httptest.NewRequest(tt.method, base+tt.target, nil)
				if tt.body != "" {
					req = jsonRequest(tt.method, base+tt.target, tt.body)
				}
				req.Header.Set("X-Test-User", "yes")
				if status, env := send(t, app, req); status/100 != 2 {
					t.Fatalf("status = %d (%s: %q)", status, env.Error, env.Message)
				}
				pve.mu.Lock()
				defer pve.mu.Unlock()
				if len(pve.writes) != tt.reads+1 {
					t.Fatalf("Proxmox received %d requests, want %d: %+v", len(pve.writes), tt.reads+1, pve.writes)
				}
				w := pve.writes[tt.reads]
				// Proxmox renames an IP set through the create route (client_firewall.go).
				wantMethod := tt.method
				if tt.name == "set update" {
					wantMethod = "POST"
				}
				want := "/api2/json/nodes/pve-01/" + guestType + "/101/firewall/" + tt.upstream
				if w.method != wantMethod || w.path != want {
					t.Fatalf("Proxmox received %s %s, want %s %s", w.method, w.path, wantMethod, want)
				}
				if audited := tt.method != "GET"; (dbtx.auditCount() == 1) != audited {
					t.Errorf("recorded %d audit rows", dbtx.auditCount())
				}
			})
		}
	}
}

// A guest's IP set entry is audited under vm/<vmid>/ in both the resource id and
// the details' set, so the cluster's same-named set (whose History reads the
// details key) does not list it.
func TestGuestFirewallEntryAuditNamesTheGuestsSet(t *testing.T) {
	t.Parallel()
	r := fwRuleRoute{method: fiber.MethodPost, path: guestFirewallScope + "/ipset/:name/entries",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.AddGuestFirewallIPSetEntry }}
	app, dbtx := newFWRuleApp(t, r, &fwRulePVE{})
	req := jsonRequest("POST", "/api/v1/clusters/"+testClusterID+"/vms/101/firewall/ipset/management/entries", `{"cidr":"192.0.2.1"}`)
	req.Header.Set("X-Test-User", "yes")
	if status, env := send(t, app, req); status/100 != 2 {
		t.Fatalf("status = %d (%s)", status, env.Message)
	}
	dbtx.mu.Lock()
	defer dbtx.mu.Unlock()
	var details map[string]string
	if len(dbtx.lastAudit) < 6 {
		t.Fatalf("audit args = %v", dbtx.lastAudit)
	}
	if raw, ok := dbtx.lastAudit[5].(json.RawMessage); !ok || json.Unmarshal(raw, &details) != nil {
		t.Fatalf("details = %v", dbtx.lastAudit[5])
	}
	if id := dbtx.lastAudit[3]; id != "vm/101/management/192.0.2.1" || details["set"] != "vm/101/management" {
		t.Errorf("resource id %v, set %q; want vm/101/management/192.0.2.1 and vm/101/management", id, details["set"])
	}
}

// A guest's log is read on its own tree with the page and window the caller
// gave, and Proxmox's total comes back beside the lines.
func TestGuestFirewallLogReachesTheGuestsTree(t *testing.T) {
	t.Parallel()
	target := "/api/v1/clusters/" + testClusterID + "/vms/101/firewall/log?limit=2&start=4&since=5"
	for _, guestType := range []string{"qemu", "lxc"} {
		t.Run(guestType, func(t *testing.T) {
			t.Parallel()
			r := fwRuleRoute{method: fiber.MethodGet, path: guestFirewallScope + "/log",
				pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.GetGuestFirewallLog }}
			pve := &fwRulePVE{reply: `[{"n":5,"t":"101 line"},{"n":6,"t":"101 line two"}]`, total: "42"}
			app, _ := newFWRuleAppForGuest(t, r, pve, guestType)
			req := httptest.NewRequest(fiber.MethodGet, target, nil)
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			var body struct {
				Total int `json:"total"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("status = %d, decode: %v; want 200", resp.StatusCode, err)
			}
			w := pve.only(t)
			if want := "/api2/json/nodes/pve-01/" + guestType + "/101/firewall/log"; w.path != want {
				t.Fatalf("Proxmox received %s, want %s", w.path, want)
			}
			if got, want := w.query, (url.Values{"limit": {"2"}, "start": {"4"}, "since": {"5"}}); !reflect.DeepEqual(got, want) {
				t.Errorf("Proxmox received query %v, want %v", got, want)
			}
			if body.Total != 42 {
				t.Errorf("total = %d, want Proxmox's 42", body.Total)
			}
		})
	}
}
