package proxmox

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The lock token is sent only when held, as a form on a write and in the query
// on a DELETE, and an error text never repeats it (a DELETE has no form to scrub).
func TestSDNLockToken(t *testing.T) {
	t.Parallel()
	const tok = "0197-lock-token"
	no := false
	tests := []struct {
		name              string
		call              func(c *Client) error
		method, path      string
		wantForm, wantQry string
	}{
		{"zone create sends it", func(c *Client) error {
			return c.CreateSDNZone(context.Background(), CreateSDNZoneParams{Zone: "zone01", Type: "simple", LockToken: tok})
		}, "POST", "/cluster/sdn/zones", "lock-token=" + tok + "&type=simple&zone=zone01", ""},
		{"zone create without a lock sends none", func(c *Client) error {
			return c.CreateSDNZone(context.Background(), CreateSDNZoneParams{Zone: "zone01", Type: "simple"})
		}, "POST", "/cluster/sdn/zones", "type=simple&zone=zone01", ""},
		{"vnet delete sends it in the query", func(c *Client) error {
			return c.DeleteSDNVNet(context.Background(), "vnet01", tok)
		}, "DELETE", "/cluster/sdn/vnets/vnet01", "", "lock-token=" + tok},
		{"apply", func(c *Client) error {
			_, err := c.ApplySDN(context.Background(), tok, &no)
			return err
		}, "PUT", "/cluster/sdn", "lock-token=" + tok + "&release-lock=0", ""},
		{"rollback with nothing set sends no body", func(c *Client) error {
			return c.RollbackSDN(context.Background(), "", nil)
		}, "POST", "/cluster/sdn/rollback", "", ""},
		{"release", func(c *Client) error {
			return c.ReleaseSDNLock(context.Background(), tok, true)
		}, "DELETE", "/cluster/sdn/lock", "", "force=1&lock-token=" + tok},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var method, path, form, qry string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				f, _ := url.ParseQuery(string(b))
				method, path, form, qry = r.Method, r.URL.Path, f.Encode(), r.URL.RawQuery
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":null}`))
			}))
			t.Cleanup(srv.Close)
			if err := tt.call(newTestClient(t, srv.URL)); err != nil {
				t.Fatalf("call: %v", err)
			}
			if method != tt.method || path != "/api2/json"+tt.path || form != tt.wantForm || qry != tt.wantQry {
				t.Errorf("got %s %s form %q query %q", method, path, form, qry)
			}
		})
	}

	t.Run("acquire returns the token", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":"` + tok + `"}`))
		}))
		t.Cleanup(srv.Close)
		got, err := newTestClient(t, srv.URL).AcquireSDNLock(context.Background(), false)
		if err != nil || got != tok {
			t.Errorf("got %q, %v", got, err)
		}
	})

	t.Run("an error text drops the token", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			_, _ = w.Write([]byte(`{"data":null,"message":"bad ` + r.URL.Query().Get("lock-token") + `"}`))
		}))
		t.Cleanup(srv.Close)
		err := newTestClient(t, srv.URL).DeleteSDNVNet(context.Background(), "vnet01", tok)
		if err == nil || strings.Contains(err.Error(), tok) {
			t.Errorf("err = %v", err)
		}
	})
}
