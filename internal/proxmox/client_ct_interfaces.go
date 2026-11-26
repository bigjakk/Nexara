package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ctInterface is one item of GET /nodes/{node}/lxc/{vmid}/interfaces, as
// pve-container's get_interfaces (src/PVE/LXC.pm) builds it from `ip --json a`
// in the container's network namespace. ip-addresses lists every address;
// inet and inet6 hold one each, the last of its family, and are all a node
// before pve-container 5.2.6 answers with. hwaddr is hardware-address's older
// name.
type ctInterface struct {
	Name            string `json:"name"`
	HardwareAddress string `json:"hardware-address"`
	HWAddr          string `json:"hwaddr"`
	Inet            string `json:"inet"`
	Inet6           string `json:"inet6"`
	IPAddresses     []struct {
		IPAddress     string  `json:"ip-address"`
		IPAddressType string  `json:"ip-address-type"`
		Prefix        FlexInt `json:"prefix"`
	} `json:"ip-addresses"`
}

// ctAddressTypes maps the address families `ip` reports to the names the QEMU
// guest agent gives them, which GuestIPAddress carries.
var ctAddressTypes = map[string]string{"inet": "ipv4", "inet6": "ipv6"}

// GetCTInterfaces returns a running container's interfaces with their live
// addresses (DHCP and SLAAC ones included), in the shape of the guest agent's
// GuestNetworkInterface. A stopped container has none: Proxmox answers null.
func (c *Client) GetCTInterfaces(ctx context.Context, node string, vmid int) ([]GuestNetworkInterface, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validateVMID(vmid); err != nil {
		return nil, err
	}
	path := "/nodes/" + url.PathEscape(node) + "/lxc/" + strconv.Itoa(vmid) + "/interfaces"
	var raw []ctInterface
	if err := c.do(ctx, path, &raw); err != nil {
		return nil, fmt.Errorf("get CT %d interfaces on %s: %w", vmid, node, err)
	}
	out := make([]GuestNetworkInterface, 0, len(raw))
	for _, in := range raw {
		iface := GuestNetworkInterface{
			Name:            in.Name,
			HardwareAddress: in.HardwareAddress,
			IPAddresses:     []GuestIPAddress{},
		}
		if iface.HardwareAddress == "" {
			iface.HardwareAddress = in.HWAddr
		}
		for _, a := range in.IPAddresses {
			iface.IPAddresses = append(iface.IPAddresses, GuestIPAddress{
				IPAddress:     a.IPAddress,
				IPAddressType: ctAddressType(a.IPAddressType),
				Prefix:        int(a.Prefix),
			})
		}
		if in.IPAddresses == nil {
			for _, family := range []struct{ kind, cidr string }{{"inet", in.Inet}, {"inet6", in.Inet6}} {
				if addr, prefix, ok := strings.Cut(family.cidr, "/"); ok {
					n, _ := strconv.Atoi(prefix)
					iface.IPAddresses = append(iface.IPAddresses, GuestIPAddress{
						IPAddress: addr, IPAddressType: ctAddressType(family.kind), Prefix: n,
					})
				}
			}
		}
		out = append(out, iface)
	}
	return out, nil
}

// ctAddressType is ctAddressTypes' name for a family, or the family as `ip`
// gave it when it has none.
func ctAddressType(family string) string {
	if name, ok := ctAddressTypes[family]; ok {
		return name
	}
	return family
}
