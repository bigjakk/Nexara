package proxmox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// newFormCaptureServer records the decoded request body of each call, so the
// tests below can assert on the exact parameters Proxmox would receive.
func newFormCaptureServer(t *testing.T) (*httptest.Server, *[]url.Values) {
	t.Helper()
	var seen []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		seen = append(seen, r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":null}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestCreateNetworkInterface_SendsEveryOption(t *testing.T) {
	// The gap this closes: the create form used to carry six keys, so a bond's
	// mode or a bridge's MTU could be filled in and silently dropped.
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	err := c.CreateNetworkInterface(context.Background(), "pve1", CreateNetworkInterfaceParams{
		Iface: "bond1",
		Type:  "bond",
		NetworkInterfaceOptions: NetworkInterfaceOptions{
			CIDR:               "10.0.0.2/24",
			Gateway:            "10.0.0.1",
			CIDR6:              "fd00::2/64",
			Gateway6:           "fd00::1",
			Autostart:          intPtr(1),
			Comments:           "uplink",
			MTU:                9000,
			Slaves:             "eno1 eno2",
			BondMode:           "802.3ad",
			BondXmitHashPolicy: "layer3+4",
		},
	})
	if err != nil {
		t.Fatalf("CreateNetworkInterface: %v", err)
	}
	if len(*seen) != 1 {
		t.Fatalf("issued %d requests, want 1", len(*seen))
	}

	want := map[string]string{
		"iface":                 "bond1",
		"type":                  "bond",
		"cidr":                  "10.0.0.2/24",
		"gateway":               "10.0.0.1",
		"cidr6":                 "fd00::2/64",
		"gateway6":              "fd00::1",
		"autostart":             "1",
		"comments":              "uplink",
		"mtu":                   "9000",
		"slaves":                "eno1 eno2",
		"bond_mode":             "802.3ad",
		"bond_xmit_hash_policy": "layer3+4",
	}
	form := (*seen)[0]
	for k, v := range want {
		if got := form.Get(k); got != v {
			t.Errorf("form[%q] = %q, want %q", k, got, v)
		}
	}
	// Unset options must stay off the wire: Proxmox rejects several of these
	// when present but empty.
	for _, k := range []string{"ovs_bridge", "ovs_tag", "vlan-id", "address", "bond-primary"} {
		if _, ok := form[k]; ok {
			t.Errorf("form carries %q = %q, want it omitted", k, form.Get(k))
		}
	}
}

func TestNetworkInterfaceForm_FlagsFollowProxmoxSemantics(t *testing.T) {
	// Proxmox's own dialog splits these two: autostart is a checkbox with an
	// unchecked value of 0, so off is sent as 0; bridge_vlan_aware is
	// deleteEmpty, so off is expressed by omitting the key (and cleared on an
	// existing bridge via `delete`). Getting this backwards either fails to
	// turn VLAN-awareness off or writes a stray flag onto non-bridge types.
	tests := []struct {
		name                 string
		opts                 NetworkInterfaceOptions
		wantAutostart        string
		wantVLANAwarePresent bool
	}{
		{"vlan aware on", NetworkInterfaceOptions{Autostart: intPtr(1), BridgeVLANAware: 1}, "1", true},
		{"vlan aware off", NetworkInterfaceOptions{Autostart: intPtr(1), BridgeVLANAware: 0}, "1", false},
		{"autostart off is explicit", NetworkInterfaceOptions{Autostart: intPtr(0)}, "0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := url.Values{}
			networkIfaceOptionsToForm(form, tt.opts)

			if got := form.Get("autostart"); got != tt.wantAutostart {
				t.Errorf("autostart = %q, want %q", got, tt.wantAutostart)
			}
			if _, got := form["bridge_vlan_aware"]; got != tt.wantVLANAwarePresent {
				t.Errorf("bridge_vlan_aware present = %v, want %v", got, tt.wantVLANAwarePresent)
			}
		})
	}
}

func TestUpdateNetworkInterface_ClearsVLANAwareViaDelete(t *testing.T) {
	// Turning VLAN-awareness off on an existing bridge must name the key in
	// `delete`; sending bridge_vlan_aware=0 would rely on Proxmox's writer
	// treating a stored zero as falsy.
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	err := c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{
		Type:   "bridge",
		Delete: []string{"bridge_vlan_aware"},
	})
	if err != nil {
		t.Fatalf("UpdateNetworkInterface: %v", err)
	}
	if got := (*seen)[0].Get("delete"); got != "bridge_vlan_aware" {
		t.Errorf("delete = %q, want bridge_vlan_aware", got)
	}
	if _, ok := (*seen)[0]["bridge_vlan_aware"]; ok {
		t.Error("bridge_vlan_aware sent alongside its own delete")
	}
}

func TestEditableTypesCoverEveryCreatableType(t *testing.T) {
	// A type you can create but not edit is a bug that only shows up long
	// after the create path was verified.
	for ifaceType := range creatableNetworkInterfaceTypes {
		if err := validateEditableNetworkInterfaceType(ifaceType); err != nil {
			t.Errorf("creatable type %q is not editable: %v", ifaceType, err)
		}
	}
}

func TestUpdateNetworkInterface_SendsDeleteList(t *testing.T) {
	// Proxmox ignores an empty value, so clearing a gateway means naming it in
	// `delete`. Without this the field appears cleared in the UI and comes
	// straight back on the next refresh.
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	err := c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{
		Type:                    "bridge",
		NetworkInterfaceOptions: NetworkInterfaceOptions{CIDR: "10.0.0.2/24", Autostart: intPtr(1)},
		Delete:                  []string{"gateway", "comments"},
	})
	if err != nil {
		t.Fatalf("UpdateNetworkInterface: %v", err)
	}
	if got := (*seen)[0].Get("delete"); got != "gateway,comments" {
		t.Errorf("delete = %q, want %q", got, "gateway,comments")
	}
}

// vrf and ip-forward (pve-manager 9.2.34) go as Proxmox takes them: ip-forward
// whenever it is set, 0 being forwarding off, and delete clears either.
func TestUpdateNetworkInterface_SendsVRFAndIPForward(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		params UpdateNetworkInterfaceParams
		want   url.Values
	}{
		{"a VRF and forwarding on", UpdateNetworkInterfaceParams{Type: "bridge",
			NetworkInterfaceOptions: NetworkInterfaceOptions{VRF: "vrf01", IPForward: intPtr(1)}},
			url.Values{"type": {"bridge"}, "vrf": {"vrf01"}, "ip-forward": {"1"}}},
		{"forwarding off", UpdateNetworkInterfaceParams{Type: "bridge",
			NetworkInterfaceOptions: NetworkInterfaceOptions{IPForward: intPtr(0)}},
			url.Values{"type": {"bridge"}, "ip-forward": {"0"}}},
		{"both cleared", UpdateNetworkInterfaceParams{Type: "bridge", Delete: []string{"vrf", "ip-forward"}},
			url.Values{"type": {"bridge"}, "delete": {"vrf,ip-forward"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv, seen := newFormCaptureServer(t)
			err := newTestClient(t, srv.URL).UpdateNetworkInterface(context.Background(), "pve-01", "vmbr0", tt.params)
			if err != nil || len(*seen) != 1 || !reflect.DeepEqual((*seen)[0], tt.want) {
				t.Errorf("UpdateNetworkInterface = %v, sent %v; want %v", err, *seen, tt.want)
			}
		})
	}
}

func TestUpdateNetworkInterface_OmitsDeleteWhenNothingCleared(t *testing.T) {
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	err := c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{
		Type: "bridge",
	})
	if err != nil {
		t.Fatalf("UpdateNetworkInterface: %v", err)
	}
	if _, ok := (*seen)[0]["delete"]; ok {
		t.Error("delete parameter present with an empty Delete list")
	}
}

func TestUpdateNetworkInterface_RejectsDotSegments(t *testing.T) {
	// pveproxy reads "." here as an interface name, which pve-iface refuses
	// (see validatePathSegment). Behind a normalising proxy, though,
	// PUT /nodes/pve1/network/. collapses to /nodes/pve1/network, Proxmox's
	// reload endpoint — the one that applies every pending change — rather
	// than the one interface the caller named; ".." lands one level further,
	// on the node itself. Whether PVE would run either with this method's
	// form fields is its schema's call; the guard does not rest on that.
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	for _, iface := range []string{".", ".."} {
		if err := c.UpdateNetworkInterface(context.Background(), "pve1", iface, UpdateNetworkInterfaceParams{Type: "bridge"}); err == nil {
			t.Errorf("UpdateNetworkInterface(%q) succeeded, want rejection", iface)
		}
	}
	if len(*seen) != 0 {
		t.Errorf("issued %d request(s), want none", len(*seen))
	}
}

func TestUpdateNetworkInterface_RejectsUndeletableKeys(t *testing.T) {
	// `delete` takes raw Proxmox option names, so it is allow-listed: deleting
	// `type` or `iface` would corrupt the interface definition.
	//
	// Driven through UpdateNetworkInterface rather than the validator, because
	// the point of the check living in the client is that no caller can skip
	// it: a test that called the validator directly would still pass with the
	// call site deleted, which is the bug this shape exists to prevent.
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	for _, key := range []string{"type", "iface", "", "gateway,type", "../"} {
		err := c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{
			Type:   "bridge",
			Delete: []string{key},
		})
		if err == nil {
			t.Errorf("UpdateNetworkInterface(delete=%q) accepted, want rejection", key)
		} else if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("UpdateNetworkInterface(delete=%q) = %v, want ErrInvalidInput", key, err)
		}
	}
	// Rejected before the request is built, so nothing reaches the node.
	if len(*seen) != 0 {
		t.Errorf("issued %d request(s), want none", len(*seen))
	}

	// Allow-listed keys still go through: without this the test would pass
	// just as well with every key rejected.
	if err := c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{
		Type:   "bridge",
		Delete: []string{"gateway", "mtu", "bond-primary"},
	}); err != nil {
		t.Errorf("valid keys rejected: %v", err)
	}
}

func TestCreateNetworkInterface_RejectsUncreatableType(t *testing.T) {
	// eth, OVSPort, alias and unknown describe interfaces you don't create by
	// hand — but they ARE in PVE's own type enum, so a POST carrying one is
	// schema-valid and lands in the pending config. Nothing but this check
	// stops it, which is why it has to be in the client and not in one caller.
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	for _, bad := range []string{"eth", "OVSPort", "alias", "unknown", "", "Bridge"} {
		err := c.CreateNetworkInterface(context.Background(), "pve1", CreateNetworkInterfaceParams{
			Iface: "vmbr9",
			Type:  bad,
		})
		if err == nil {
			t.Errorf("CreateNetworkInterface(type=%q) accepted, want rejection", bad)
		} else if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("CreateNetworkInterface(type=%q) = %v, want ErrInvalidInput", bad, err)
		}
	}
	if len(*seen) != 0 {
		t.Errorf("issued %d request(s), want none", len(*seen))
	}

	// The creatable set still goes through, or the check above would pass just
	// as well with every type rejected.
	for _, ok := range []string{"bridge", "bond", "vlan", "OVSBridge", "OVSBond", "OVSIntPort"} {
		if err := c.CreateNetworkInterface(context.Background(), "pve1", CreateNetworkInterfaceParams{
			Iface: "vmbr9",
			Type:  ok,
		}); err != nil {
			t.Errorf("type %q rejected for create: %v", ok, err)
		}
	}
}

func TestUpdateNetworkInterface_RejectsUnknownType(t *testing.T) {
	srv, seen := newFormCaptureServer(t)
	c := newTestClient(t, srv.URL)

	for _, bad := range []string{"nonsense", "", "Bridge"} {
		err := c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{Type: bad})
		if err == nil {
			t.Errorf("UpdateNetworkInterface(type=%q) accepted, want rejection", bad)
		} else if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("UpdateNetworkInterface(type=%q) = %v, want ErrInvalidInput", bad, err)
		}
	}
	if len(*seen) != 0 {
		t.Errorf("issued %d request(s), want none", len(*seen))
	}

	// The edit path is wider — a physical NIC can still be given an address.
	for _, ok := range []string{"eth", "OVSPort", "bridge", "vlan"} {
		if err := c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{Type: ok}); err != nil {
			t.Errorf("type %q rejected for edit: %v", ok, err)
		}
	}
}

func TestNetworkInterfaceOptions_RangeCheckedOnBothWritePaths(t *testing.T) {
	tests := []struct {
		name    string
		opts    NetworkInterfaceOptions
		wantErr bool
	}{
		{"zero means unset", NetworkInterfaceOptions{}, false},
		{"mtu at lower bound", NetworkInterfaceOptions{MTU: 1280}, false},
		{"mtu at upper bound", NetworkInterfaceOptions{MTU: 65520}, false},
		{"mtu below bound", NetworkInterfaceOptions{MTU: 1279}, true},
		{"mtu above bound", NetworkInterfaceOptions{MTU: 65521}, true},
		{"vlan tag in range", NetworkInterfaceOptions{VLANID: 4094}, false},
		{"vlan tag above range", NetworkInterfaceOptions{VLANID: 4095}, true},
		{"ovs tag negative", NetworkInterfaceOptions{OVSTag: -1}, true},
	}
	// Create and update both carry these options, so both are driven here: a
	// check only one path ran would leave the other unguarded, and a test that
	// called the validator directly would pass with either call site deleted.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, seen := newFormCaptureServer(t)
			c := newTestClient(t, srv.URL)

			errs := map[string]error{
				"create": c.CreateNetworkInterface(context.Background(), "pve1", CreateNetworkInterfaceParams{
					Iface:                   "vmbr9",
					Type:                    "bridge",
					NetworkInterfaceOptions: tt.opts,
				}),
				"update": c.UpdateNetworkInterface(context.Background(), "pve1", "vmbr0", UpdateNetworkInterfaceParams{
					Type:                    "bridge",
					NetworkInterfaceOptions: tt.opts,
				}),
			}
			for op, err := range errs {
				if (err != nil) != tt.wantErr {
					t.Errorf("%s error = %v, wantErr %v", op, err, tt.wantErr)
				}
				if err != nil && !errors.Is(err, ErrInvalidInput) {
					t.Errorf("%s error = %v, want ErrInvalidInput", op, err)
				}
			}
			switch {
			case tt.wantErr && len(*seen) != 0:
				t.Errorf("issued %d request(s) for rejected options, want none", len(*seen))
			case !tt.wantErr && len(*seen) != 2:
				t.Errorf("issued %d request(s), want 2 (create + update)", len(*seen))
			}
		})
	}
}

func TestGetNetworkInterfaces_DecodesFullInterface(t *testing.T) {
	// Proxmox is inconsistent about quoting numbers, and the fields added for
	// the richer form are exactly the ones prone to it. A bridge whose file
	// sets no bridge-fd gets the number 0 from Proxmox's parser.
	body := `{"data":[{
		"iface":"vmbr0","type":"bridge","active":1,"autostart":1,
		"cidr":"192.0.2.40/24","gateway":"192.0.2.1",
		"cidr6":"fd00::2/64","gateway6":"fd00::1","netmask6":64,
		"bridge_ports":"bond0","bridge_stp":"off","bridge_fd":0,
		"bridge_vlan_aware":1,"bridge_vids":"2 4 100-200",
		"mtu":"9000","comments":"uplink"
	},{
		"iface":"bond0","type":"bond","active":1,"autostart":1,
		"slaves":"eno1 eno2","bond_mode":"802.3ad","bond_xmit_hash_policy":"layer3+4",
		"bond-primary":"eno1","mtu":9000
	}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	ifaces, err := newTestClient(t, srv.URL).GetNetworkInterfaces(context.Background(), "pve1")
	if err != nil {
		t.Fatalf("GetNetworkInterfaces: %v", err)
	}
	if len(ifaces) != 2 {
		t.Fatalf("decoded %d interfaces, want 2", len(ifaces))
	}

	br := ifaces[0]
	if br.CIDR6 != "fd00::2/64" || br.Gateway6 != "fd00::1" {
		t.Errorf("IPv6 = %q / %q, want fd00::2/64 / fd00::1", br.CIDR6, br.Gateway6)
	}
	if br.Netmask6.String() != "64" {
		t.Errorf("Netmask6 = %q, want 64", br.Netmask6)
	}
	if br.BridgeVLANAware != 1 || br.BridgeVIDs.String() != "2 4 100-200" {
		t.Errorf("VLAN aware = %d, vids = %q", br.BridgeVLANAware, br.BridgeVIDs)
	}
	if string(br.BridgeFD) != "0" { // filled in by Proxmox, so a number
		t.Errorf("BridgeFD = %q, want 0", br.BridgeFD)
	}
	if br.MTU != 9000 { // arrived quoted
		t.Errorf("MTU = %d, want 9000", br.MTU)
	}

	bond := ifaces[1]
	if bond.BondMode != "802.3ad" || bond.BondXmitHashPolicy != "layer3+4" {
		t.Errorf("bond mode = %q, hash policy = %q", bond.BondMode, bond.BondXmitHashPolicy)
	}
	if bond.BondPrimary != "eno1" {
		t.Errorf("bond-primary = %q, want eno1", bond.BondPrimary)
	}
	if bond.Slaves != "eno1 eno2" {
		t.Errorf("slaves = %q, want %q", bond.Slaves, "eno1 eno2")
	}
	if bond.MTU != 9000 { // arrived as a number
		t.Errorf("MTU = %d, want 9000", bond.MTU)
	}
}

func TestNetworkIfaceOptionsToForm_SkipsEmptyStrings(t *testing.T) {
	form := url.Values{}
	networkIfaceOptionsToForm(form, NetworkInterfaceOptions{CIDR: "10.0.0.1/24"})

	for key, values := range form {
		if key == "autostart" {
			continue // deliberately always sent, including as 0
		}
		if strings.Join(values, "") == "" {
			t.Errorf("form carries empty %q", key)
		}
	}
	if form.Get("cidr") != "10.0.0.1/24" {
		t.Errorf("cidr = %q, want 10.0.0.1/24", form.Get("cidr"))
	}
}

// The network index carries the staged diff in a top-level "changes", beside
// data; an index without it means nothing is staged.
func TestGetNodeNetworkChanges(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, body, want string }{
		{"staged", `{"data":[{"iface":"vmbr0","type":"bridge"}],"changes":"--- a\n+++ b\n"}`, "--- a\n+++ b\n"},
		{"none", `{"data":[{"iface":"vmbr0","type":"bridge"}]}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)
			got, err := newTestClient(t, srv.URL).GetNodeNetworkChanges(context.Background(), "pve-01")
			if err != nil || got != tt.want {
				t.Errorf("GetNodeNetworkChanges = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestGetSDNDryRun(t *testing.T) {
	t.Parallel()
	// Proxmox leaves a key out when its file would not change.
	for name, tc := range map[string]struct {
		body, frr, ifaces string
	}{
		"both":     {`{"data":{"frr-diff":"+a","interfaces-diff":"-b"}}`, "+a", "-b"},
		"absent":   {`{"data":{}}`, "", ""},
		"one only": {`{"data":{"interfaces-diff":"+x"}}`, "", "+x"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var gotPath, gotQuery string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)
			out, err := newTestClient(t, srv.URL).GetSDNDryRun(context.Background(), "pve-01")
			if err != nil {
				t.Fatalf("GetSDNDryRun: %v", err)
			}
			if gotPath != "/api2/json/cluster/sdn/dry-run" || gotQuery != "node=pve-01" {
				t.Errorf("asked %s?%s", gotPath, gotQuery)
			}
			if out.FRRDiff != tc.frr || out.InterfacesDiff != tc.ifaces {
				t.Errorf("got %+v", out)
			}
		})
	}
}

// A guest's NIC picker asks what Proxmox's BridgeSelector asks, type=any_bridge,
// so OVS bridges and VNets are offered; and the answer decodes whatever
// autostart an entry Proxmox builds outside its interfaces parser carries.
func TestGetNetworkBridges_AsksAnyBridgeAndDecodesVNets(t *testing.T) {
	t.Parallel()
	var query url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_, _ = w.Write([]byte(`{"data":[{"iface":"vnet01","type":"vnet","active":"1","autostart":"1","ipam":1,"vlanaware":0},` +
			`{"iface":"ovsbr0","type":"OVSBridge","active":1,"autostart":1}]}`))
	}))
	t.Cleanup(srv.Close)

	got, err := newTestClient(t, srv.URL).GetNetworkBridges(context.Background(), "pve-01")
	if err != nil {
		t.Fatalf("GetNetworkBridges: %v", err)
	}
	if query.Get("type") != "any_bridge" || len(got) != 2 || got[0].Iface != "ovsbr0" || got[1].Iface != "vnet01" || got[1].Active != 1 || got[1].Autostart != 1 {
		t.Errorf("asked type=%q and decoded %+v, want any_bridge and both entries sorted by name", query.Get("type"), got)
	}
}
