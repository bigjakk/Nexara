package proxmox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// NS1 and NS2 wire: each call's method, path and form against Proxmox's
// API2/Nodes.pm (hosts) and API2/Subscription.pm.
func TestNodeSystemWrites(t *testing.T) {
	t.Parallel()
	type call struct {
		name       string
		do         func(*Client) error
		wantMethod string
		wantPath   string
		wantForm   url.Values
	}
	calls := []call{
		{"hosts", func(c *Client) error {
			return c.SetNodeHosts(context.Background(), "pve-01", "127.0.0.1 localhost\n", "d1")
		}, http.MethodPost, "/api2/json/nodes/pve-01/hosts", url.Values{"data": {"127.0.0.1 localhost\n"}, "digest": {"d1"}}},
		{"subscription key", func(c *Client) error {
			return c.SetNodeSubscriptionKey(context.Background(), "pve-01", "pve2c-0123456789")
		}, http.MethodPut, "/api2/json/nodes/pve-01/subscription", url.Values{"key": {"pve2c-0123456789"}}},
		{"subscription check", func(c *Client) error {
			return c.CheckNodeSubscription(context.Background(), "pve-01")
		}, http.MethodPost, "/api2/json/nodes/pve-01/subscription", url.Values{"force": {"1"}}},
		{"subscription remove", func(c *Client) error {
			return c.DeleteNodeSubscription(context.Background(), "pve-01")
		}, http.MethodDelete, "/api2/json/nodes/pve-01/subscription", url.Values{}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var method, path string
			var form url.Values
			srv := newTestServer(t, map[string]http.HandlerFunc{"/": func(w http.ResponseWriter, r *http.Request) {
				method, path = r.Method, r.URL.Path
				_ = r.ParseForm()
				form = r.PostForm
				jsonResponse(w, nil)
			}})
			defer srv.Close()
			if err := tc.do(newTestClient(t, srv.URL)); err != nil {
				t.Fatal(err)
			}
			if method != tc.wantMethod || path != tc.wantPath || form.Encode() != tc.wantForm.Encode() {
				t.Errorf("sent %s %s %v, want %s %s %v", method, path, form, tc.wantMethod, tc.wantPath, tc.wantForm)
			}
		})
	}
}

// A refusal that quotes the key or the hosts text reaches the caller without it.
func TestNodeSystemWritesScrubTheirSecretsFromErrors(t *testing.T) {
	t.Parallel()
	const key, hosts = "pve2c-0123456789", "192.0.2.5 linux01"
	srv := newTestServer(t, map[string]http.HandlerFunc{"/": func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"data":null,"message":"refused ` + key + ` and ` + hosts + `"}`))
	}})
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	for secret, err := range map[string]error{
		key:   c.SetNodeSubscriptionKey(context.Background(), "pve-01", key),
		hosts: c.SetNodeHosts(context.Background(), "pve-01", hosts, "d1"),
	} {
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("error %v, want a refusal without %q", err, secret)
		}
	}
}

// The list's read-only fields (API2/Network.pm index): altnames as an array, a
// lone string or absent, the booleans and numbers in either spelling, and what
// is absent stays absent in the answer.
func TestNetworkInterfaceDecodesTheListsReadOnlyFields(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, body string
		check      func(t *testing.T, i NetworkInterface, out string)
	}{
		{"array", `{"iface":"eno1","altnames":["enp1s0","enx02"],"exists":1,"families":["inet","inet6"],"priority":"3",
			"link-type":"eth","bridge-learning":"on","bridge-arp-nd-suppress":"yes","bridge-unicast-flood":"off","bridge-access":"20","vxlan-id":100,"vlan-protocol":"802.1q","uplink-id":"u1"}`,
			func(t *testing.T, i NetworkInterface, _ string) {
				if len(i.Altnames) != 2 || i.Altnames[1] != "enx02" || len(i.Families) != 2 || !bool(*i.Exists) ||
					*i.Priority != 3 || !bool(*i.BridgeLearning) || !bool(*i.BridgeARPNDSuppress) || bool(*i.BridgeUnicastFlood) || *i.BridgeAccess != 20 || *i.VXLANID != 100 ||
					i.LinkType != "eth" || i.VLANProtocol != "802.1q" || i.UplinkID != "u1" {
					t.Errorf("decoded %+v", i)
				}
			}},
		{"one string", `{"iface":"eno1","altnames":"enp1s0"}`,
			func(t *testing.T, i NetworkInterface, _ string) {
				if len(i.Altnames) != 1 || i.Altnames[0] != "enp1s0" {
					t.Errorf("altnames %v", i.Altnames)
				}
			}},
		{"absent", `{"iface":"eno1"}`,
			func(t *testing.T, i NetworkInterface, out string) {
				if i.Altnames != nil || i.Exists != nil || strings.Contains(out, "altnames") || strings.Contains(out, "exists") {
					t.Errorf("absent fields came back: %+v %s", i, out)
				}
			}},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var i NetworkInterface
			if err := json.Unmarshal([]byte(tc.body), &i); err != nil {
				t.Fatal(err)
			}
			out, _ := json.Marshal(i)
			tc.check(t, i, string(out))
		})
	}
}
