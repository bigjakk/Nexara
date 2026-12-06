package proxmox

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// The mapping calls send exactly ip, mac and (on PUT) vmid, a DELETE in the
// query; the status read decodes Proxmox's 1/absent gateway and integer vmid.
func TestSDNIPMappings(t *testing.T) {
	t.Parallel()
	const status = `{"data":[{"zone":"zone01","vnet":"vnet01","subnet":"192.0.2.0/24","ip":"192.0.2.1","gateway":1},` +
		`{"zone":"zone01","vnet":"vnet01","subnet":"192.0.2.0/24","ip":"192.0.2.10","mac":"BC:24:11:00:00:01","vmid":"100","hostname":"linux01"}]}`
	tests := []struct {
		name, method, path, wantForm, wantQry string
		call                                  func(c *Client) error
	}{
		{"create", "POST", "/cluster/sdn/vnets/vnet01/ips", "ip=192.0.2.10&mac=02%3A00%3A00%3A00%3A00%3A01", "",
			func(c *Client) error {
				return c.CreateSDNIPMapping(context.Background(), "vnet01", "", "192.0.2.10", "02:00:00:00:00:01")
			}},
		{"update with a vmid", "PUT", "/cluster/sdn/vnets/vnet01/ips", "ip=192.0.2.11&mac=02%3A00%3A00%3A00%3A00%3A01&vmid=100", "",
			func(c *Client) error {
				return c.UpdateSDNIPMapping(context.Background(), "vnet01",
					UpdateSDNIPMappingParams{IP: "192.0.2.11", MAC: "02:00:00:00:00:01", VMID: 100})
			}},
		{"zone is sent when known", "PUT", "/cluster/sdn/vnets/vnet01/ips", "ip=192.0.2.11&mac=02%3A00%3A00%3A00%3A00%3A01&zone=zone01", "",
			func(c *Client) error {
				return c.UpdateSDNIPMapping(context.Background(), "vnet01",
					UpdateSDNIPMappingParams{Zone: "zone01", IP: "192.0.2.11", MAC: "02:00:00:00:00:01"})
			}},
		{"update without a vmid sends none", "PUT", "/cluster/sdn/vnets/vnet01/ips", "ip=192.0.2.11&mac=02%3A00%3A00%3A00%3A00%3A01", "",
			func(c *Client) error {
				return c.UpdateSDNIPMapping(context.Background(), "vnet01", UpdateSDNIPMappingParams{IP: "192.0.2.11", MAC: "02:00:00:00:00:01"})
			}},
		{"delete in the query", "DELETE", "/cluster/sdn/vnets/vnet01/ips", "", "ip=192.0.2.10&mac=02%3A00%3A00%3A00%3A00%3A01",
			func(c *Client) error {
				return c.DeleteSDNIPMapping(context.Background(), "vnet01", "", "192.0.2.10", "02:00:00:00:00:01")
			}},
		{"status", "GET", "/cluster/sdn/ipams/pve/status", "", "", func(c *Client) error {
			rows, err := c.GetSDNIPAMMappings(context.Background(), "pve")
			if err == nil && (len(rows) != 2 || !bool(rows[0].Gateway) || rows[1].VMID != 100 || rows[1].MAC != "BC:24:11:00:00:01") {
				t.Errorf("rows = %+v", rows)
			}
			return err
		}},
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
				if tt.method == "GET" {
					_, _ = w.Write([]byte(status))
					return
				}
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
}
