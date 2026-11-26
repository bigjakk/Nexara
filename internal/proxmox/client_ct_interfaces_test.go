package proxmox

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

// GET …/lxc/{vmid}/interfaces as get_interfaces answers it: from pve-container
// 5.2.6 every address in ip-addresses, beside the one inet and inet6 of each
// family; before it inet, inet6 and hwaddr alone; and null for a stopped CT.
func TestGetCTInterfaces_ReadsEachShapeProxmoxAnswers(t *testing.T) {
	t.Parallel()
	const current = `[{"name":"lo","hwaddr":"00:00:00:00:00:00","hardware-address":"00:00:00:00:00:00",` +
		`"inet":"127.0.0.1/8","ip-addresses":[{"ip-address-type":"inet","ip-address":"127.0.0.1","prefix":8}]},` +
		`{"name":"eth0","hwaddr":"02:00:00:00:00:01","hardware-address":"02:00:00:00:00:01",` +
		`"inet":"192.0.2.10/24","inet6":"fe80::1/64","ip-addresses":[` +
		`{"ip-address-type":"inet","ip-address":"192.0.2.10","prefix":24},` +
		`{"ip-address-type":"inet6","ip-address":"2001:db8::10","prefix":64},` +
		`{"ip-address-type":"inet6","ip-address":"fe80::1","prefix":64}]}]`
	eth0 := GuestNetworkInterface{Name: "eth0", HardwareAddress: "02:00:00:00:00:01", IPAddresses: []GuestIPAddress{
		{IPAddress: "192.0.2.10", IPAddressType: "ipv4", Prefix: 24},
		{IPAddress: "2001:db8::10", IPAddressType: "ipv6", Prefix: 64},
		{IPAddress: "fe80::1", IPAddressType: "ipv6", Prefix: 64},
	}}
	for _, tt := range []struct {
		name, body string
		want       []GuestNetworkInterface
	}{
		{"pve-container 5.2.6 and later", current, []GuestNetworkInterface{
			{Name: "lo", HardwareAddress: "00:00:00:00:00:00", IPAddresses: []GuestIPAddress{
				{IPAddress: "127.0.0.1", IPAddressType: "ipv4", Prefix: 8},
			}},
			eth0,
		}},
		{"stopped", `null`, []GuestNetworkInterface{}},
		{"before 5.2.6", `[{"name":"eth0","hwaddr":"02:00:00:00:00:01","inet":"192.0.2.10/24","inet6":"fe80::1/64"}]`,
			[]GuestNetworkInterface{{Name: "eth0", HardwareAddress: "02:00:00:00:00:01", IPAddresses: []GuestIPAddress{
				{IPAddress: "192.0.2.10", IPAddressType: "ipv4", Prefix: 24},
				{IPAddress: "fe80::1", IPAddressType: "ipv6", Prefix: 64},
			}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve-01/lxc/101/interfaces": func(w http.ResponseWriter, _ *http.Request) {
					jsonResponse(w, json.RawMessage(tt.body))
				},
			})
			defer srv.Close()
			got, err := newTestClient(t, srv.URL).GetCTInterfaces(context.Background(), "pve-01", 101)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v (err %v), want %+v", got, err, tt.want)
			}
		})
	}
}
