package proxmox

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// The node-side SDN status reads (pve-network API2/Network/SDN/Nodes/*.pm).
// Each is proxied to the node it names. The zone list and a zone's content
// answer on every release that has SDN; bridges, ip-vrf and mac-vrf are
// PVE 9.1 (SDN_NODE_EVPN_STATUS) and an older node answers 501.

// SDNNodeZone is one zone's status on one node: available, pending or error.
type SDNNodeZone struct {
	Zone   string `json:"zone"`
	Status string `json:"status"`
}

// SDNZoneContentVNet is one VNet of a zone, with its status on the node.
type SDNZoneContentVNet struct {
	VNet      string `json:"vnet"`
	Status    string `json:"status,omitempty"`
	StatusMsg string `json:"statusmsg,omitempty"`
}

// SDNBridgePort is one port of a bridge; VMID and Index name the guest NIC
// that owns a tap, veth or firewall-bridge port.
type SDNBridgePort struct {
	Name        string      `json:"name"`
	VMID        *FlexInt    `json:"vmid,omitempty"`
	Index       string      `json:"index,omitempty"`
	PrimaryVLAN *FlexInt    `json:"primary_vlan,omitempty"`
	VLANs       FlexStrings `json:"vlans,omitempty"`
}

// SDNBridge is one bridge (VNet) of a zone with its member ports.
type SDNBridge struct {
	Name          string          `json:"name"`
	VLANFiltering FlexString      `json:"vlan_filtering"`
	Ports         []SDNBridgePort `json:"ports"`
}

// SDNIPVRFRoute is one entry of an EVPN zone's VRF table on a node.
type SDNIPVRFRoute struct {
	IP       string      `json:"ip"`
	Metric   FlexInt     `json:"metric"`
	Protocol string      `json:"protocol"`
	Nexthops FlexStrings `json:"nexthops"`
}

// SDNMACVRFRoute is one route of a VNet's MAC VRF on a node.
type SDNMACVRFRoute struct {
	IP      string `json:"ip"`
	MAC     string `json:"mac"`
	Nexthop string `json:"nexthop"`
}

func (c *Client) sdnNodeRead(ctx context.Context, node, kind, tail string, out any) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/sdn/"+tail, out); err != nil {
		return fmt.Errorf("get SDN %s on %s: %w", kind, node, err)
	}
	return nil
}

// GetNodeSDNZones lists the status of every zone on one node.
func (c *Client) GetNodeSDNZones(ctx context.Context, node string) ([]SDNNodeZone, error) {
	var out []SDNNodeZone
	if err := c.sdnNodeRead(ctx, node, "zone status", "zones", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// zoneTail is "zones/{zone}/{leaf}" with the zone checked as one path segment.
func zoneTail(zone, leaf string) (string, error) {
	if err := validatePathSegment("SDN zone", zone); err != nil {
		return "", err
	}
	return "zones/" + url.PathEscape(zone) + "/" + leaf, nil
}

// GetNodeSDNZoneContent lists a zone's VNets with their status on one node.
func (c *Client) GetNodeSDNZoneContent(ctx context.Context, node, zone string) ([]SDNZoneContentVNet, error) {
	tail, err := zoneTail(zone, "content")
	if err != nil {
		return nil, err
	}
	var out []SDNZoneContentVNet
	if err := c.sdnNodeRead(ctx, node, "zone content", tail, &out); err != nil {
		return nil, err
	}
	// Perl answers in hash order, which differs on every read.
	slices.SortFunc(out, func(a, b SDNZoneContentVNet) int { return strings.Compare(a.VNet, b.VNet) })
	return out, nil
}

// GetNodeSDNZoneBridges lists a zone's bridges and their ports on one node
// (PVE 9.1). The zone may be "localnetwork".
func (c *Client) GetNodeSDNZoneBridges(ctx context.Context, node, zone string) ([]SDNBridge, error) {
	tail, err := zoneTail(zone, "bridges")
	if err != nil {
		return nil, err
	}
	var out []SDNBridge
	if err := c.sdnNodeRead(ctx, node, "zone bridges", tail, &out); err != nil {
		return nil, err
	}
	// As the GUI sorts: bridges by name, ports by vmid then index.
	slices.SortFunc(out, func(a, b SDNBridge) int { return strings.Compare(a.Name, b.Name) })
	for i := range out {
		slices.SortStableFunc(out[i].Ports, func(a, b SDNBridgePort) int {
			return cmp.Or(
				cmp.Compare(portVMID(a), portVMID(b)),
				strings.Compare(a.Index, b.Index),
				strings.Compare(a.Name, b.Name),
			)
		})
	}
	return out, nil
}

// GetNodeSDNZoneIPVRF reads an EVPN zone's VRF table on one node (PVE 9.1).
func (c *Client) GetNodeSDNZoneIPVRF(ctx context.Context, node, zone string) ([]SDNIPVRFRoute, error) {
	tail, err := zoneTail(zone, "ip-vrf")
	if err != nil {
		return nil, err
	}
	var out []SDNIPVRFRoute
	if err := c.sdnNodeRead(ctx, node, "zone ip-vrf", tail, &out); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b SDNIPVRFRoute) int { return strings.Compare(a.IP, b.IP) })
	return out, nil
}

// GetNodeSDNVNetMACVRF reads a VNet's MAC VRF on one node (PVE 9.1).
func (c *Client) GetNodeSDNVNetMACVRF(ctx context.Context, node, vnet string) ([]SDNMACVRFRoute, error) {
	if err := validatePathSegment("SDN vnet", vnet); err != nil {
		return nil, err
	}
	var out []SDNMACVRFRoute
	if err := c.sdnNodeRead(ctx, node, "vnet mac-vrf", "vnets/"+url.PathEscape(vnet)+"/mac-vrf", &out); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b SDNMACVRFRoute) int { return strings.Compare(a.IP, b.IP) })
	return out, nil
}

// portVMID is a port's guest id; a port with none (a physical NIC) sorts first.
func portVMID(p SDNBridgePort) int {
	if p.VMID == nil {
		return 0
	}
	return int(*p.VMID)
}
