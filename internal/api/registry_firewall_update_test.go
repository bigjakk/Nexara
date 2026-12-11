package api

import (
	"encoding/json"
	"net/http/httptest"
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
		{"cluster update", `{"moveto":1,"comment":"web"}`, url.Values{"moveto": {"1"}}},
		// moveto equal to pos is no move: Proxmox then applies the other fields.
		{"cluster update", `{"moveto":3,"comment":"web"}`, url.Values{"comment": {"web"}}},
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

// The IP set and security group edits are among the cluster page's object mutations
// (clusterObjectAudits, registry_history_guard_test.go); their rows are added
// here, as the catch-all rule for shared tables asks.
func init() {
	clusterObjectAudits["NetworkHandler.UpdateFirewallIPSet"] = []string{"firewall_ipset"}
	clusterObjectAudits["NetworkHandler.UpdateFirewallIPSetEntry"] = []string{"firewall_ipset_entry"}
	clusterObjectAudits["NetworkHandler.UpdateSecurityGroup"] = []string{"firewall_security_group"}
}

// A security group's edit is create_security_group given rename (Groups.pm):
// group is the new name and rename the current one, the same name for a
// comment edit; the digest is the group list's.
func TestFirewallSecurityGroupEditSendsGroupAndRename(t *testing.T) {
	t.Parallel()
	r := fwRuleRoute{method: fiber.MethodPut, path: firewallScope + "/groups/:group",
		target: "/api/v1/clusters/" + testClusterID + "/firewall/groups/group01",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
			return n.UpdateSecurityGroup
		}}
	for _, tt := range []struct {
		name string
		body string
		want url.Values
	}{
		{"rename", `{"rename":"group02","digest":"` + fwCurrentDigest + `"}`, url.Values{
			"group": {"group02"}, "rename": {"group01"}, "digest": {fwCurrentDigest}}},
		{"comment edit", `{"comment":"web"}`, url.Values{
			"group": {"group01"}, "rename": {"group01"}, "comment": {"web"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &fwRulePVE{}
			app, _ := newFWRuleApp(t, r, pve)
			req := jsonRequest(r.method, r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != fiber.StatusOK {
				t.Fatalf("status = %d (%s: %q), want 200", status, env.Error, env.Message)
			}
			w := pve.only(t)
			if w.method != fiber.MethodPost || w.path != "/api2/json/cluster/firewall/groups" {
				t.Errorf("Proxmox received %s %s, want POST /cluster/firewall/groups", w.method, w.path)
			}
			if !reflect.DeepEqual(w.form, tt.want) {
				t.Errorf("Proxmox received form %v, want %v", w.form, tt.want)
			}
		})
	}
}

// Proxmox's update_ip replaces both nomatch and comment, so an entry's edit
// reads the set first and sends what the caller left out as it stands: a
// comment edit that dropped nomatch would turn an exclusion into a match.
func TestFirewallIPSetEntryEditKeepsWhatItRead(t *testing.T) {
	t.Parallel()
	r := fwRuleRoute{method: fiber.MethodPut, path: firewallScope + "/ipset/:name/entries/:cidr",
		target: "/api/v1/clusters/" + testClusterID + "/firewall/ipset/set01/entries/192.0.2.0%2F24",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
			return n.UpdateFirewallIPSetEntry
		}}
	pve := &fwRulePVE{reply: `[{"cidr":"192.0.2.0/24","nomatch":1,"comment":"old","digest":"` + fwCurrentDigest + `"}]`}
	app, _ := newFWRuleApp(t, r, pve)
	req := jsonRequest(r.method, r.target, `{"comment":"new"}`)
	req.Header.Set("X-Test-User", "yes")
	if status, env := send(t, app, req); status != fiber.StatusOK {
		t.Fatalf("status = %d (%s: %q), want 200", status, env.Error, env.Message)
	}
	pve.mu.Lock()
	writes := pve.writes
	pve.mu.Unlock()
	if len(writes) != 2 || writes[0].method != fiber.MethodGet || writes[1].method != fiber.MethodPut {
		t.Fatalf("Proxmox received %+v, want the set read and then one PUT", writes)
	}
	want := url.Values{"nomatch": {"1"}, "comment": {"new"}, "digest": {fwCurrentDigest}}
	if got := writes[1].form; !reflect.DeepEqual(got, want) {
		t.Errorf("Proxmox received form %v, want %v", got, want)
	}
}

// The cluster options PUT as pve-firewall's set_options reads it: the options
// the route lacked reach the form, resets go out as one delete list, a host
// option (Proxmox refuses the whole PUT for one) is refused before Proxmox,
// and a stale digest is a 409.
func TestFirewallOptionsUpdateSendsTheClusterOptions(t *testing.T) {
	t.Parallel()
	r := fwRuleRoute{method: fiber.MethodPut, path: firewallScope + "/options",
		target: "/api/v1/clusters/" + testClusterID + "/firewall/options",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
			return n.SetFirewallOptions
		}}
	for _, tt := range []struct {
		name       string
		body       string
		wantStatus int
		want       url.Values
	}{
		{"forward policy with the digest", `{"policy_forward":"DROP","digest":"` + fwCurrentDigest + `"}`, fiber.StatusOK,
			url.Values{"policy_forward": {"DROP"}, "digest": {fwCurrentDigest}}},
		{"log rate limit and ebtables", `{"log_ratelimit":"enable=1,rate=5/minute,burst=10","ebtables":0}`, fiber.StatusOK,
			url.Values{"log_ratelimit": {"enable=1,rate=5/minute,burst=10"}, "ebtables": {"0"}}},
		{"resets", `{"delete":["ebtables","log_ratelimit"]}`, fiber.StatusOK, url.Values{"delete": {"ebtables,log_ratelimit"}}},
		{"a key sent and deleted", `{"policy_in":"DROP","delete":["policy_in"]}`, fiber.StatusBadRequest, nil},
		{"a host option", `{"log_level_in":"info"}`, fiber.StatusBadRequest, nil},
		{"stale digest", `{"policy_in":"DROP","digest":"` + fwStaleDigest + `"}`, fiber.StatusConflict, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &fwRulePVE{}
			app, _ := newFWRuleApp(t, r, pve)
			req := jsonRequest(r.method, r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != tt.wantStatus {
				t.Fatalf("status = %d (%s: %q), want %d", status, env.Error, env.Message, tt.wantStatus)
			}
			// The handler reads the options before and after the PUT.
			var puts []url.Values
			pve.mu.Lock()
			for _, w := range pve.writes {
				if w.method == fiber.MethodPut {
					puts = append(puts, w.form)
				}
			}
			pve.mu.Unlock()
			if tt.wantStatus == fiber.StatusBadRequest {
				if len(puts) != 0 {
					t.Errorf("Proxmox received %v, want nothing", puts)
				}
				return
			}
			if len(puts) != 1 {
				t.Fatalf("Proxmox received %d PUTs, want 1", len(puts))
			}
			if tt.want != nil && !reflect.DeepEqual(puts[0], tt.want) {
				t.Errorf("Proxmox received form %v, want %v", puts[0], tt.want)
			}
		})
	}
}

// The options read answers what Proxmox holds, the forward policy, ebtables,
// the log rate limit and the digest included (they were dropped), with an
// anti-lockout enable (a timestamp, Firewall.pm parse_clusterfw_option) as is.
func TestFirewallOptionsReadKeepsEveryOption(t *testing.T) {
	t.Parallel()
	r := fwRuleRoute{method: fiber.MethodGet, path: firewallScope + "/options",
		target: "/api/v1/clusters/" + testClusterID + "/firewall/options",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
			return n.GetFirewallOptions
		}}
	// get_options' copy_opject_with_digest: the parsed options (ints for enable
	// and ebtables, Firewall.pm parse_clusterfw_option) and the digest.
	pve := &fwRulePVE{reply: `{"enable":1700000000,"ebtables":0,"policy_in":"DROP","policy_forward":"DROP",` +
		`"log_ratelimit":"enable=1,rate=2/second,burst=10","digest":"` + fwCurrentDigest + `"}`}
	app, _ := newFWRuleApp(t, r, pve)
	req := httptest.NewRequest(r.method, r.target, nil)
	req.Header.Set("X-Test-User", "yes")
	status, body := sendBody(t, app, req)
	if status != fiber.StatusOK {
		t.Fatalf("status = %d (%s), want 200", status, body)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("the answer is not an object (%s): %v", body, err)
	}
	want := map[string]any{"enable": float64(1700000000), "ebtables": false, "policy_in": "DROP",
		"policy_forward": "DROP", "log_ratelimit": "enable=1,rate=2/second,burst=10", "digest": fwCurrentDigest}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the read answered %v, want %v", got, want)
	}
}

// What the deletes take beyond the name (IPSet.pm, Aliases.pm): a set's force,
// which deletes its entries too, and the digest of the list an alias or an
// entry was read from, in the DELETE's query; a stale one is a 409.
func TestFirewallDeletesSendForceAndTheListDigest(t *testing.T) {
	t.Parallel()
	fw := "/api/v1/clusters/" + testClusterID + "/firewall"
	alias := func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteFirewallAlias }
	for _, tt := range []struct {
		name       string
		r          fwRuleRoute
		query      string
		wantStatus int
		hasEntries bool
	}{
		{"IP set with force", fwRuleRoute{path: firewallScope + "/ipset/:name", target: fw + "/ipset/set01",
			pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteFirewallIPSet }},
			"force=1", fiber.StatusOK, true},
		{"IP set that still has entries", fwRuleRoute{path: firewallScope + "/ipset/:name", target: fw + "/ipset/set01",
			pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteFirewallIPSet }},
			"", fiber.StatusConflict, true},
		{"security group that still has rules", fwRuleRoute{path: firewallScope + "/groups/:group", target: fw + "/groups/grp01",
			pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteSecurityGroup }},
			"", fiber.StatusConflict, true},
		{"alias with its digest", fwRuleRoute{path: firewallScope + "/aliases/:name", target: fw + "/aliases/alias01",
			pick: alias}, "digest=" + fwCurrentDigest, fiber.StatusOK, false},
		{"alias with a stale digest", fwRuleRoute{path: firewallScope + "/aliases/:name", target: fw + "/aliases/alias01",
			pick: alias}, "digest=" + fwStaleDigest, fiber.StatusConflict, false},
		{"entry with its digest", fwRuleRoute{path: firewallScope + "/ipset/:name/entries/:cidr",
			target: fw + "/ipset/set01/entries/192.0.2.0%2F24",
			pick:   func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.DeleteFirewallIPSetEntry }},
			"digest=" + fwCurrentDigest, fiber.StatusOK, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.r.method = fiber.MethodDelete
			pve := &fwRulePVE{setHasEntries: tt.hasEntries}
			app, _ := newFWRuleApp(t, tt.r, pve)
			req := httptest.NewRequest(fiber.MethodDelete, tt.r.target+"?"+tt.query, nil)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != tt.wantStatus {
				t.Fatalf("status = %d (%s: %q), want %d", status, env.Error, env.Message, tt.wantStatus)
			}
			want, _ := url.ParseQuery(tt.query)
			if got := pve.only(t).query; !reflect.DeepEqual(got, want) {
				t.Errorf("Proxmox received query %v, want %v", got, want)
			}
		})
	}
}

// Both log routes read Proxmox's node log: since and until reach it, and its
// total comes back (the page's length used to), which is what a pager needs.
func TestFirewallLogsTakeAWindowAndAnswerProxmoxsTotal(t *testing.T) {
	t.Parallel()
	c := "/api/v1/clusters/" + testClusterID
	for _, r := range []fwRuleRoute{
		{name: "cluster log", method: fiber.MethodGet, path: firewallScope + "/log",
			target: c + "/firewall/log?node=pve-01&",
			pick:   func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler { return n.GetFirewallLog }},
		{name: "node log", method: fiber.MethodGet, path: nodeScope + "/:node_name/firewall/log",
			target: c + "/nodes/pve-01/firewall/log?",
			pick:   func(_ *handlers.NetworkHandler, n *handlers.NodeHandler) Handler { return n.GetNodeFirewallLog }},
	} {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			// Host.pm log: the page's {n, t} lines, and the window's count as total.
			pve := &fwRulePVE{reply: `[{"n":701,"t":"line 701"},{"n":702,"t":"line 702"}]`, total: "1200"}
			app, _ := newFWRuleApp(t, r, pve)
			req := httptest.NewRequest(r.method, r.target+"start=700&limit=500&since=1700000000&until=1700086400", nil)
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			if status != fiber.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}
			want := url.Values{"start": {"700"}, "limit": {"500"}, "since": {"1700000000"}, "until": {"1700086400"}}
			if got := pve.only(t).query; !reflect.DeepEqual(got, want) {
				t.Errorf("Proxmox received query %v, want %v", got, want)
			}
			var page struct {
				Items []map[string]any `json:"items"`
				Total int              `json:"total"`
			}
			if err := json.Unmarshal(body, &page); err != nil || page.Total != 1200 || len(page.Items) != 2 {
				t.Errorf("the answer is %s, want the two lines with Proxmox's total 1200", body)
			}
		})
	}
}
