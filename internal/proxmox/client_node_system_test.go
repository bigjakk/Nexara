package proxmox

import (
	"context"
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
