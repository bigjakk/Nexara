package proxmox

import (
	"context"
	"net/http"
	"testing"
)

// The live state in the inventory's words: a paused VM is "suspended", and a container's fractional
// cpus (which VirtualMachine cannot decode) does not fail the read.
func TestGetGuestState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		container bool
		path      string
		body      map[string]any
		want      GuestState
	}{
		{"a running VM", false, "/api2/json/nodes/pve-01/qemu/101/status/current",
			map[string]any{"status": "running", "qmpstatus": "running"}, GuestState{Status: "running"}},
		{"a paused VM is suspended", false, "/api2/json/nodes/pve-01/qemu/101/status/current",
			map[string]any{"status": "running", "qmpstatus": "paused", "lock": "backup"}, GuestState{Status: "suspended", Lock: "backup"}},
		{"a container", true, "/api2/json/nodes/pve-01/lxc/101/status/current",
			map[string]any{"status": "stopped", "cpus": 0.5}, GuestState{Status: "stopped"}},
		{"an HA-managed container", true, "/api2/json/nodes/pve-01/lxc/101/status/current",
			map[string]any{"status": "running", "ha": map[string]any{"managed": 1, "state": "started"}},
			GuestState{Status: "running", HAManaged: true}},
		{"a template", false, "/api2/json/nodes/pve-01/qemu/101/status/current",
			map[string]any{"status": "stopped", "template": 1}, GuestState{Status: "stopped", Template: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestServer(t, map[string]http.HandlerFunc{
				tc.path: func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, tc.body) },
			})
			defer srv.Close()
			got, err := newTestClient(t, srv.URL).GetGuestState(context.Background(), "pve-01", tc.container, 101)
			if err != nil || got != tc.want {
				t.Fatalf("= %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}
