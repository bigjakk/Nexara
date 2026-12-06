package proxmox

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

// rrddata keeps numeric series only (a null or string is dropped, so is a step
// with no time) and sends the timeframe and cf it was given, nothing else.
func TestRRDReads_KeepNumericSeriesAndSendTheQuery(t *testing.T) {
	t.Parallel()
	const body = `[{"time":1700000000,"cpu":0.25,"memused":1024,"note":"x","maxcpu":null},{"cpu":1},{"time":1700000060}]`
	want := []RRDStep{{"time": 1700000000, "cpu": 0.25, "memused": 1024}, {"time": 1700000060}}
	for _, tt := range []struct {
		name, path, rawQuery string
		call                 func(*Client) ([]RRDStep, error)
	}{
		{"node", "/api2/json/nodes/pve-01/rrddata", "cf=MAX&timeframe=week", func(c *Client) ([]RRDStep, error) {
			return c.GetNodeRRD(context.Background(), "pve-01", "week", "MAX")
		}},
		{"vm", "/api2/json/nodes/pve-01/qemu/101/rrddata", "timeframe=hour", func(c *Client) ([]RRDStep, error) {
			return c.GetGuestRRD(context.Background(), "pve-01", "qemu", 101, "hour", "")
		}},
		{"ct", "/api2/json/nodes/pve-01/lxc/102/rrddata", "cf=AVERAGE&timeframe=day", func(c *Client) ([]RRDStep, error) {
			return c.GetGuestRRD(context.Background(), "pve-01", "lxc", 102, "day", "AVERAGE")
		}},
		{"storage", "/api2/json/nodes/pve-01/storage/store01/rrddata", "cf=MAX&timeframe=day", func(c *Client) ([]RRDStep, error) {
			return c.GetStorageRRDData(context.Background(), "pve-01", "store01", "day", "MAX")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var gotQuery string
			srv := newTestServer(t, map[string]http.HandlerFunc{
				tt.path: func(w http.ResponseWriter, r *http.Request) {
					gotQuery = r.URL.RawQuery
					jsonResponse(w, json.RawMessage(body))
				},
			})
			defer srv.Close()
			got, err := tt.call(newTestClient(t, srv.URL))
			if err != nil || !reflect.DeepEqual(got, want) || gotQuery != tt.rawQuery {
				t.Errorf("got %v (err %v) query %q, want %v query %q", got, err, gotQuery, want, tt.rawQuery)
			}
		})
	}
}
