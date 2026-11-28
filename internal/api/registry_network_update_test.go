package api

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// An interface PUT keeps what it leaves out: Proxmox rebuilds the stanza from
// the request, so a comment-only edit used to send autostart=0 and drop both
// addresses. They are filled from a read of the interface; if it fails,
// nothing is written. method, which Proxmox's update does not take (Network.pm
// $confdesc), is refused before anything is sent. Driven through the real
// declaration, handler and client.
func TestNetworkInterfaceUpdateKeepsWhatItLeavesOut(t *testing.T) {
	t.Parallel()
	r := fwRuleRoute{method: fiber.MethodPut, path: networkScope + "/:node_name/:iface",
		target: "/api/v1/clusters/" + testClusterID + "/networks/pve-01/vmbr99",
		pick: func(n *handlers.NetworkHandler, _ *handlers.NodeHandler) Handler {
			return n.UpdateNetworkInterface
		}}
	const read = `{"iface":"vmbr99","type":"bridge","autostart":1,"address":"192.0.2.99","netmask":"24",` +
		`"cidr":"192.0.2.99/24","address6":"2001:db8::99","netmask6":64,"cidr6":"2001:db8::99/64"}`
	for _, tt := range []struct {
		name       string
		body       string
		readFails  bool
		wantStatus int
		want       url.Values
	}{
		{"comment only", `{"type":"bridge","comments":"uplink"}`, false, fiber.StatusOK, url.Values{
			"type": {"bridge"}, "comments": {"uplink"}, "cidr": {"192.0.2.99/24"}, "cidr6": {"2001:db8::99/64"}}},
		{"autostart off sent", `{"type":"bridge","autostart":0,"cidr6":"2001:db8::98/64","delete":["cidr"]}`, false,
			fiber.StatusOK, url.Values{"type": {"bridge"}, "autostart": {"0"}, "cidr6": {"2001:db8::98/64"},
				"delete": {"cidr"}}},
		{"read failed", `{"type":"bridge","comments":"uplink"}`, true, fiber.StatusBadGateway, nil},
		{"method refused", `{"type":"bridge","method":"static"}`, false, fiber.StatusBadRequest, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &fwRulePVE{iface: read, readFails: tt.readFails}
			app, _ := newFWRuleApp(t, r, pve)
			req := jsonRequest(r.method, r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != tt.wantStatus {
				t.Fatalf("status = %d (%s: %q), want %d", status, env.Error, env.Message, tt.wantStatus)
			}
			if tt.want == nil {
				if len(pve.writes) != 0 {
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
