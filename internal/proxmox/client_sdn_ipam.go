package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// SDNIPAMMapping is one entry of the built-in IPAM's table: an address a DHCP
// zone's VNet handed to (or reserved for) a MAC, from GET
// /cluster/sdn/ipams/pve/status. Gateway marks the subnet's gateway address,
// which Proxmox's own view never edits. Proxmox leaves a key out when unset.
type SDNIPAMMapping struct {
	Zone     string   `json:"zone"`
	VNet     string   `json:"vnet"`
	Subnet   string   `json:"subnet"`
	IP       string   `json:"ip"`
	MAC      string   `json:"mac,omitempty"`
	VMID     FlexInt  `json:"vmid,omitempty"` // PVE 8 sends it as a string
	Hostname string   `json:"hostname,omitempty"`
	Gateway  FlexBool `json:"gateway,omitempty"`
}

// UpdateSDNIPMappingParams is a mapping as PUT /cluster/sdn/vnets/{vnet}/ips
// takes it. The route carries no lock-token and no digest (pve-network
// API2/Network/SDN/Ips.pm, additionalProperties 0). Zone is deprecated and
// ignored from libpve-network-perl 1.6.8, but PVE 8 still requires it, so it
// is sent when the caller has it.
type UpdateSDNIPMappingParams struct {
	Zone string
	IP   string
	MAC  string
	VMID int // 0 leaves the mapping's VMID out
}

// sdnIPMappingForm is the form of a create or update.
func sdnIPMappingForm(zone, ip, mac string) url.Values {
	form := url.Values{"ip": {ip}, "mac": {mac}}
	if zone != "" {
		form.Set("zone", zone)
	}
	return form
}

// GetSDNIPAMMappings reads GET /cluster/sdn/ipams/{ipam}/status (PVE 8.1;
// only the built-in "pve" IPAM answers). Proxmox lists the entries of zones
// with ipam=pve and dhcp, each VNet filtered by SDN.Audit or SDN.Allocate.
func (c *Client) GetSDNIPAMMappings(ctx context.Context, ipam string) ([]SDNIPAMMapping, error) {
	var out []SDNIPAMMapping
	if err := c.do(ctx, "/cluster/sdn/ipams/"+url.PathEscape(ipam)+"/status", &out); err != nil {
		return nil, fmt.Errorf("get SDN IPAM %s mappings: %w", ipam, err)
	}
	return out, nil
}

func sdnIPMappingsPath(vnet string) string {
	return "/cluster/sdn/vnets/" + url.PathEscape(vnet) + "/ips"
}

// CreateSDNIPMapping reserves ip for mac in a VNet (POST …/ips).
func (c *Client) CreateSDNIPMapping(ctx context.Context, vnet, zone, ip, mac string) error {
	form := sdnIPMappingForm(zone, ip, mac)
	if err := c.doPost(ctx, sdnIPMappingsPath(vnet), form, nil); err != nil {
		return fmt.Errorf("create IP mapping in SDN VNet %s: %w", vnet, err)
	}
	return nil
}

// UpdateSDNIPMapping moves the mapping of params.MAC to params.IP (PUT …/ips).
func (c *Client) UpdateSDNIPMapping(ctx context.Context, vnet string, params UpdateSDNIPMappingParams) error {
	form := sdnIPMappingForm(params.Zone, params.IP, params.MAC)
	if params.VMID != 0 {
		form.Set("vmid", strconv.Itoa(params.VMID))
	}
	if err := c.doPut(ctx, sdnIPMappingsPath(vnet), form, nil); err != nil {
		return fmt.Errorf("update IP mapping in SDN VNet %s: %w", vnet, err)
	}
	return nil
}

// DeleteSDNIPMapping removes the mapping of ip and mac (DELETE …/ips?ip=&mac=).
func (c *Client) DeleteSDNIPMapping(ctx context.Context, vnet, zone, ip, mac string) error {
	sent := sdnIPMappingForm(zone, ip, mac)
	if err := c.doDeleteSent(ctx, sdnIPMappingsPath(vnet)+"?"+sent.Encode(), sent, nil); err != nil {
		return fmt.Errorf("delete IP mapping in SDN VNet %s: %w", vnet, err)
	}
	return nil
}
