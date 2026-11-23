package proxmox

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"testing"
)

func TestSetGuestPool(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		oldPool, new string
		want         url.Values
	}{
		{"flat to nested", "pool01", "a/b", url.Values{"poolid": {"a/b"}, "vms": {"101"}, "allow-move": {"1"}}},
		{"flat to flat", "pool01", "pool02", url.Values{"poolid": {"pool02"}, "vms": {"101"}, "allow-move": {"1"}}},
		{"no pool to nested", "", "a/b", url.Values{"poolid": {"a/b"}, "vms": {"101"}, "allow-move": {"1"}}},
		{"to no pool", "a/b", "", url.Values{"poolid": {"a/b"}, "vms": {"101"}, "delete": {"1"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := requireSentOnce(t, func(c *Client) error {
				return c.SetGuestPool(context.Background(), 101, tt.oldPool, tt.new)
			})
			if req.method != http.MethodPut || req.path != "/api2/json/pools" {
				t.Errorf("sent %s %s, want PUT /api2/json/pools", req.method, req.path)
			}
			if !reflect.DeepEqual(req.form, tt.want) {
				t.Errorf("form = %v, want %v", req.form, tt.want)
			}
		})
	}
}
