package proxmox

import (
	"context"
	"net/http"
	"net/url"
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
