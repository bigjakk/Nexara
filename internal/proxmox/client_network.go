package proxmox

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// GetNetworkBridges lists what a guest's NIC can attach to, as Proxmox's
// BridgeSelector asks it: type=any_bridge, the Linux and OVS bridges and the
// SDN VNets the token may use (Network.pm index; pve-manager BridgeSelector.js).
// Proxmox does the filtering but lists in hash order, and the pickers default to
// the first entry, so the list is sorted by name as BridgeSelector's store is.
func (c *Client) GetNetworkBridges(ctx context.Context, node string) ([]NetworkInterface, error) {
	bridges, err := c.GetNetworkInterfacesOfType(ctx, node, "any_bridge")
	if err != nil {
		return nil, err
	}
	if bridges == nil {
		bridges = []NetworkInterface{}
	}
	slices.SortStableFunc(bridges, func(a, b NetworkInterface) int { return strings.Compare(a.Iface, b.Iface) })
	return bridges, nil
}

func (c *Client) GetNetworkInterfaces(ctx context.Context, node string) ([]NetworkInterface, error) {
	return c.GetNetworkInterfacesOfType(ctx, node, "")
}

// NetworkInterfaceListTypes are the type filters the interface list takes
// (PVE/API2/Network.pm index): an interface type, any_bridge (Linux and OVS
// bridges, and the SDN VNets the caller may use), any_local_bridge (the bridges
// alone) and include_sdn (every interface, the VNets and the fabrics).
var NetworkInterfaceListTypes = []string{
	"bridge", "bond", "eth", "alias", "vlan", "fabric", "OVSBridge", "OVSBond", "OVSPort",
	"OVSIntPort", "vnet", "any_bridge", "any_local_bridge", "include_sdn",
}

// GetNetworkInterfacesOfType lists a node's interfaces, only those of
// ifaceType when it is not empty, which Proxmox filters.
func (c *Client) GetNetworkInterfacesOfType(ctx context.Context, node, ifaceType string) ([]NetworkInterface, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	path := "/nodes/" + url.PathEscape(node) + "/network"
	if ifaceType != "" {
		path += "?" + url.Values{"type": {ifaceType}}.Encode()
	}
	var ifaces []NetworkInterface
	if err := c.do(ctx, path, &ifaces); err != nil {
		return nil, fmt.Errorf("get network interfaces on %s: %w", node, err)
	}
	return ifaces, nil
}

// GetNodeNetworkChanges returns the diff of the node's staged network
// configuration (interfaces.new), which Proxmox reports as a "changes"
// attribute beside the interface list. Empty means nothing is staged.
func (c *Client) GetNodeNetworkChanges(ctx context.Context, node string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	path := "/nodes/" + url.PathEscape(node) + "/network"
	// The interface list is not decoded: an odd field in it must not turn a
	// clean node into an unreadable one.
	env, err := c.doEnvelope(ctx, path, nil)
	if err != nil {
		return "", fmt.Errorf("get pending network changes on %s: %w", node, err)
	}
	return env.Changes, nil
}

// SDNView is which configuration an SDN list answers with. The zero value is
// the plain view, the configuration as edited; Pending answers the running
// values with the staged ones under "pending" and a "state", and lists an
// object deleted but not applied; Running the running configuration alone.
type SDNView struct{ Pending, Running bool }

// query is the view's query string, "" for the plain view.
func (v SDNView) query() string {
	q := url.Values{}
	if v.Pending {
		q.Set("pending", "1")
	}
	if v.Running {
		q.Set("running", "1")
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

func (c *Client) GetSDNZones(ctx context.Context, view SDNView) ([]SDNZone, error) {
	var zones []SDNZone
	if err := c.do(ctx, "/cluster/sdn/zones"+view.query(), &zones); err != nil {
		return nil, fmt.Errorf("get SDN zones: %w", err)
	}
	return zones, nil
}
func (c *Client) GetSDNVNets(ctx context.Context, view SDNView) ([]SDNVNet, error) {
	var vnets []SDNVNet
	if err := c.do(ctx, "/cluster/sdn/vnets"+view.query(), &vnets); err != nil {
		return nil, fmt.Errorf("get SDN vnets: %w", err)
	}
	return vnets, nil
}

// GetSDNZone, GetSDNVNet, GetSDNSubnet and GetSDNController read one object
// in the plain view, the configuration as edited, which is what Proxmox's own
// editors load, with the digest of its file that an update sends back.
func (c *Client) GetSDNZone(ctx context.Context, zone string) (*SDNZone, error) {
	if err := validatePathSegment("SDN zone", zone); err != nil {
		return nil, err
	}
	var out SDNZone
	if err := c.do(ctx, "/cluster/sdn/zones/"+url.PathEscape(zone), &out); err != nil {
		return nil, fmt.Errorf("get SDN zone %s: %w", zone, err)
	}
	return &out, nil
}

func (c *Client) GetSDNVNet(ctx context.Context, vnet string) (*SDNVNet, error) {
	if err := validatePathSegment("SDN vnet", vnet); err != nil {
		return nil, err
	}
	var out SDNVNet
	if err := c.do(ctx, "/cluster/sdn/vnets/"+url.PathEscape(vnet), &out); err != nil {
		return nil, fmt.Errorf("get SDN vnet %s: %w", vnet, err)
	}
	return &out, nil
}

func (c *Client) GetSDNSubnet(ctx context.Context, vnet, subnet string) (*SDNSubnet, error) {
	if err := validatePathSegment("SDN vnet", vnet); err != nil {
		return nil, err
	}
	if err := validatePathSegment("SDN subnet", subnet); err != nil {
		return nil, err
	}
	var out SDNSubnet
	path := "/cluster/sdn/vnets/" + url.PathEscape(vnet) + "/subnets/" + url.PathEscape(subnet)
	if err := c.do(ctx, path, &out); err != nil {
		return nil, fmt.Errorf("get SDN subnet %s on %s: %w", subnet, vnet, err)
	}
	return &out, nil
}

func (c *Client) GetSDNController(ctx context.Context, controller string) (*SDNController, error) {
	if err := validatePathSegment("SDN controller", controller); err != nil {
		return nil, err
	}
	var out SDNController
	if err := c.do(ctx, "/cluster/sdn/controllers/"+url.PathEscape(controller), &out); err != nil {
		return nil, fmt.Errorf("get SDN controller %s: %w", controller, err)
	}
	return &out, nil
}
func (c *Client) CreateSDNZone(ctx context.Context, params CreateSDNZoneParams) error {
	form := sdnZoneCreateToForm(params)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPost(ctx, "/cluster/sdn/zones", form, nil); err != nil {
		return fmt.Errorf("create SDN zone %s: %w", params.Zone, err)
	}
	return nil
}
func (c *Client) UpdateSDNZone(ctx context.Context, zone string, params UpdateSDNZoneParams) error {
	form := sdnZoneUpdateToForm(params)
	path := "/cluster/sdn/zones/" + url.PathEscape(zone)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update SDN zone %s: %w", zone, err)
	}
	return nil
}
func (c *Client) DeleteSDNZone(ctx context.Context, zone string, lockToken string) error {
	path := "/cluster/sdn/zones/" + url.PathEscape(zone)
	if err := c.doDeleteSDN(ctx, path, lockToken); err != nil {
		return fmt.Errorf("delete SDN zone %s: %w", zone, err)
	}
	return nil
}
func (c *Client) CreateSDNVNet(ctx context.Context, params CreateSDNVNetParams) error {
	form := sdnVNetCreateToForm(params)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPost(ctx, "/cluster/sdn/vnets", form, nil); err != nil {
		return fmt.Errorf("create SDN vnet %s: %w", params.VNet, err)
	}
	return nil
}
func (c *Client) UpdateSDNVNet(ctx context.Context, vnet string, params UpdateSDNVNetParams) error {
	form := sdnVNetUpdateToForm(params)
	path := "/cluster/sdn/vnets/" + url.PathEscape(vnet)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update SDN vnet %s: %w", vnet, err)
	}
	return nil
}
func (c *Client) DeleteSDNVNet(ctx context.Context, vnet string, lockToken string) error {
	path := "/cluster/sdn/vnets/" + url.PathEscape(vnet)
	if err := c.doDeleteSDN(ctx, path, lockToken); err != nil {
		return fmt.Errorf("delete SDN vnet %s: %w", vnet, err)
	}
	return nil
}
func (c *Client) GetSDNSubnets(ctx context.Context, vnet string, view SDNView) ([]SDNSubnet, error) {
	path := "/cluster/sdn/vnets/" + url.PathEscape(vnet) + "/subnets" + view.query()
	var subnets []SDNSubnet
	if err := c.do(ctx, path, &subnets); err != nil {
		return nil, fmt.Errorf("get SDN subnets for %s: %w", vnet, err)
	}
	return subnets, nil
}
func (c *Client) CreateSDNSubnet(ctx context.Context, vnet string, params CreateSDNSubnetParams) error {
	form := sdnSubnetCreateToForm(params)
	path := "/cluster/sdn/vnets/" + url.PathEscape(vnet) + "/subnets"
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("create SDN subnet %s on %s: %w", params.Subnet, vnet, err)
	}
	return nil
}
func (c *Client) UpdateSDNSubnet(ctx context.Context, vnet string, subnet string, params UpdateSDNSubnetParams) error {
	form := sdnSubnetUpdateToForm(params)
	path := "/cluster/sdn/vnets/" + url.PathEscape(vnet) + "/subnets/" + url.PathEscape(subnet)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update SDN subnet %s on %s: %w", subnet, vnet, err)
	}
	return nil
}
func (c *Client) DeleteSDNSubnet(ctx context.Context, vnet string, subnet string, lockToken string) error {
	path := "/cluster/sdn/vnets/" + url.PathEscape(vnet) + "/subnets/" + url.PathEscape(subnet)
	if err := c.doDeleteSDN(ctx, path, lockToken); err != nil {
		return fmt.Errorf("delete SDN subnet %s on %s: %w", subnet, vnet, err)
	}
	return nil
}

// ApplySDN applies the pending SDN configuration. Proxmox does it in a
// reloadnetworkall task and returns its UPID.
//
// A held SDN lock needs its token (lockToken, sent only when set); releaseLock,
// when set, says whether Proxmox frees the lock after a successful apply
// (its default is to).
func (c *Client) ApplySDN(ctx context.Context, lockToken string, releaseLock *bool) (string, error) {
	var upid optionalUPID
	if err := c.doPut(ctx, "/cluster/sdn", sdnLockForm(lockToken, releaseLock), &upid); err != nil {
		return "", fmt.Errorf("apply SDN config: %w", err)
	}
	return string(upid), nil
}
func (c *Client) GetSDNControllers(ctx context.Context, view SDNView) ([]SDNController, error) {
	var controllers []SDNController
	if err := c.do(ctx, "/cluster/sdn/controllers"+view.query(), &controllers); err != nil {
		return nil, fmt.Errorf("get SDN controllers: %w", err)
	}
	return controllers, nil
}
func (c *Client) CreateSDNController(ctx context.Context, params CreateSDNControllerParams) error {
	form := url.Values{}
	form.Set("controller", params.Controller)
	form.Set("type", params.Type)
	if params.ASN != 0 {
		form.Set("asn", strconv.Itoa(params.ASN))
	}
	if params.Peers != "" {
		form.Set("peers", params.Peers)
	}
	if params.Nodes != "" {
		form.Set("nodes", params.Nodes)
	}
	if params.ISISDomain != "" {
		form.Set("isis-domain", params.ISISDomain)
	}
	if params.ISISIfaces != "" {
		form.Set("isis-ifaces", params.ISISIfaces)
	}
	if params.ISISNET != "" {
		form.Set("isis-net", params.ISISNET)
	}
	if params.EBGPMultihop != 0 {
		form.Set("ebgp-multihop", strconv.Itoa(params.EBGPMultihop))
	}
	if params.Loopback != "" {
		form.Set("loopback", params.Loopback)
	}
	if params.Node != "" {
		form.Set("node", params.Node)
	}
	sdnControllerOptionsToForm(form, params.EBGP, params.BGPMultipath,
		params.BGPMode, params.PeerGroupName, params.Fabric, params.RouteMapIn, params.RouteMapOut)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPost(ctx, "/cluster/sdn/controllers", form, nil); err != nil {
		return fmt.Errorf("create SDN controller %s: %w", params.Controller, err)
	}
	return nil
}
func (c *Client) UpdateSDNController(ctx context.Context, controller string, params UpdateSDNControllerParams) error {
	form := url.Values{}
	if params.ASN != 0 {
		form.Set("asn", strconv.Itoa(params.ASN))
	}
	if params.Peers != "" {
		form.Set("peers", params.Peers)
	}
	if params.Nodes != "" {
		form.Set("nodes", params.Nodes)
	}
	if params.ISISDomain != "" {
		form.Set("isis-domain", params.ISISDomain)
	}
	if params.ISISIfaces != "" {
		form.Set("isis-ifaces", params.ISISIfaces)
	}
	if params.ISISNET != "" {
		form.Set("isis-net", params.ISISNET)
	}
	if params.EBGPMultihop != 0 {
		form.Set("ebgp-multihop", strconv.Itoa(params.EBGPMultihop))
	}
	if params.Loopback != "" {
		form.Set("loopback", params.Loopback)
	}
	if params.Node != "" {
		form.Set("node", params.Node)
	}
	sdnControllerOptionsToForm(form, params.EBGP, params.BGPMultipath,
		params.BGPMode, params.PeerGroupName, params.Fabric, params.RouteMapIn, params.RouteMapOut)
	sdnSetDigest(form, params.Digest)
	sdnSetDelete(form, params.Delete)
	path := "/cluster/sdn/controllers/" + url.PathEscape(controller)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update SDN controller %s: %w", controller, err)
	}
	return nil
}
func (c *Client) DeleteSDNController(ctx context.Context, controller string, lockToken string) error {
	path := "/cluster/sdn/controllers/" + url.PathEscape(controller)
	if err := c.doDeleteSDN(ctx, path, lockToken); err != nil {
		return fmt.Errorf("delete SDN controller %s: %w", controller, err)
	}
	return nil
}
func (c *Client) GetSDNIPAMs(ctx context.Context) ([]SDNIPAM, error) {
	var ipams []SDNIPAM
	if err := c.do(ctx, "/cluster/sdn/ipams", &ipams); err != nil {
		return nil, fmt.Errorf("get SDN IPAMs: %w", err)
	}
	return ipams, nil
}
func (c *Client) CreateSDNIPAM(ctx context.Context, params CreateSDNIPAMParams) error {
	form := url.Values{}
	form.Set("ipam", params.IPAM)
	form.Set("type", params.Type)
	if params.URL != "" {
		form.Set("url", params.URL)
	}
	if params.Token != "" {
		form.Set("token", params.Token)
	}
	if params.SectionID != 0 {
		form.Set("section", strconv.Itoa(params.SectionID))
	}
	if params.Fingerprint != "" {
		form.Set("fingerprint", params.Fingerprint)
	}
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPost(ctx, "/cluster/sdn/ipams", form, nil); err != nil {
		return fmt.Errorf("create SDN IPAM %s: %w", params.IPAM, err)
	}
	return nil
}
func (c *Client) UpdateSDNIPAM(ctx context.Context, ipam string, params UpdateSDNIPAMParams) error {
	form := url.Values{}
	if params.URL != "" {
		form.Set("url", params.URL)
	}
	if params.Token != "" {
		form.Set("token", params.Token)
	}
	if params.SectionID != 0 {
		form.Set("section", strconv.Itoa(params.SectionID))
	}
	if params.Fingerprint != "" {
		form.Set("fingerprint", params.Fingerprint)
	}
	sdnSetDigest(form, params.Digest)
	sdnSetDelete(form, params.Delete)
	path := "/cluster/sdn/ipams/" + url.PathEscape(ipam)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update SDN IPAM %s: %w", ipam, err)
	}
	return nil
}
func (c *Client) DeleteSDNIPAM(ctx context.Context, ipam string, lockToken string) error {
	path := "/cluster/sdn/ipams/" + url.PathEscape(ipam)
	if err := c.doDeleteSDN(ctx, path, lockToken); err != nil {
		return fmt.Errorf("delete SDN IPAM %s: %w", ipam, err)
	}
	return nil
}
func (c *Client) GetSDNDNSPlugins(ctx context.Context) ([]SDNDNS, error) {
	var plugins []SDNDNS
	if err := c.do(ctx, "/cluster/sdn/dns", &plugins); err != nil {
		return nil, fmt.Errorf("get SDN DNS plugins: %w", err)
	}
	return plugins, nil
}
func (c *Client) CreateSDNDNS(ctx context.Context, params CreateSDNDNSParams) error {
	form := url.Values{}
	form.Set("dns", params.DNS)
	form.Set("type", params.Type)
	if params.URL != "" {
		form.Set("url", params.URL)
	}
	if params.Key != "" {
		form.Set("key", params.Key)
	}
	sdnDNSOptionsToForm(form, params.Fingerprint, params.TTL, params.ReverseMaskV6)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPost(ctx, "/cluster/sdn/dns", form, nil); err != nil {
		return fmt.Errorf("create SDN DNS %s: %w", params.DNS, err)
	}
	return nil
}
func (c *Client) UpdateSDNDNS(ctx context.Context, dns string, params UpdateSDNDNSParams) error {
	form := url.Values{}
	if params.URL != "" {
		form.Set("url", params.URL)
	}
	if params.Key != "" {
		form.Set("key", params.Key)
	}
	sdnDNSOptionsToForm(form, params.Fingerprint, params.TTL, params.ReverseMaskV6)
	sdnSetDigest(form, params.Digest)
	sdnSetDelete(form, params.Delete)
	path := "/cluster/sdn/dns/" + url.PathEscape(dns)
	sdnSetLockToken(form, params.LockToken)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update SDN DNS %s: %w", dns, err)
	}
	return nil
}
func (c *Client) DeleteSDNDNS(ctx context.Context, dns string, lockToken string) error {
	path := "/cluster/sdn/dns/" + url.PathEscape(dns)
	if err := c.doDeleteSDN(ctx, path, lockToken); err != nil {
		return fmt.Errorf("delete SDN DNS %s: %w", dns, err)
	}
	return nil
}

// sdnDNSOptionsToForm writes a DNS plugin's fingerprint, ttl and
// reversemaskv6, each only when set.
func sdnDNSOptionsToForm(form url.Values, fingerprint string, ttl, reverseMask int) {
	if fingerprint != "" {
		form.Set("fingerprint", fingerprint)
	}
	if ttl != 0 {
		form.Set("ttl", strconv.Itoa(ttl))
	}
	if reverseMask != 0 {
		form.Set("reversemaskv6", strconv.Itoa(reverseMask))
	}
}

// networkIfaceOptionsToForm encodes the settings shared by the create and
// update calls. Only non-empty values are sent: Proxmox treats a present-but-
// empty parameter as a validation error for most keys, and clearing a value on
// an existing interface goes through UpdateNetworkInterfaceParams.Delete.
func networkIfaceOptionsToForm(form url.Values, o NetworkInterfaceOptions) {
	strs := map[string]string{
		"address":               o.Address,
		"netmask":               o.Netmask,
		"gateway":               o.Gateway,
		"cidr":                  o.CIDR,
		"address6":              o.Address6,
		"netmask6":              o.Netmask6,
		"gateway6":              o.Gateway6,
		"cidr6":                 o.CIDR6,
		"comments":              o.Comments,
		"comments6":             o.Comments6,
		"bridge_ports":          o.BridgePorts,
		"bridge_vids":           o.BridgeVIDs,
		"slaves":                o.Slaves,
		"bond_mode":             o.BondMode,
		"bond_xmit_hash_policy": o.BondXmitHashPolicy,
		"bond-primary":          o.BondPrimary,
		"ovs_bridge":            o.OVSBridge,
		"ovs_ports":             o.OVSPorts,
		"ovs_bonds":             o.OVSBonds,
		"ovs_options":           o.OVSOptions,
		"vlan-raw-device":       o.VLANRawDevice,
		"vrf":                   o.VRF,
	}
	for k, v := range strs {
		if v != "" {
			form.Set(k, v)
		}
	}

	ints := map[string]int{
		"mtu":     o.MTU,
		"ovs_tag": o.OVSTag,
		"vlan-id": o.VLANID,
		// Off is expressed by omitting the key, and turning it off on an
		// existing bridge goes through Delete — the same split Proxmox's own
		// dialog makes (uncheckedValue for autostart, deleteEmpty for this).
		"bridge_vlan_aware": o.BridgeVLANAware,
	}
	for k, v := range ints {
		if v != 0 {
			form.Set(k, strconv.Itoa(v))
		}
	}

	// autostart is sent when given: Proxmox's checkbox uses an unchecked value
	// of 0, so 0 is how "do not start on boot" is expressed. Left out, an
	// update keeps what the interface has.
	if o.Autostart != nil {
		form.Set("autostart", strconv.Itoa(*o.Autostart))
	}
	// ip-forward likewise: 0 is forwarding off. Left out, a create follows the
	// interface's defaults and an update keeps what it has; back to the
	// defaults (Proxmox's Default) is delete.
	if o.IPForward != nil {
		form.Set("ip-forward", strconv.Itoa(*o.IPForward))
	}
}

func (c *Client) CreateNetworkInterface(ctx context.Context, node string, params CreateNetworkInterfaceParams) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	if err := validateCreatableNetworkInterfaceType(params.Type); err != nil {
		return err
	}
	if err := validateNetworkInterfaceOptions(params.NetworkInterfaceOptions); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("iface", params.Iface)
	form.Set("type", params.Type)
	networkIfaceOptionsToForm(form, params.NetworkInterfaceOptions)
	path := "/nodes/" + url.PathEscape(node) + "/network"
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("create network interface %s on %s: %w", params.Iface, node, err)
	}
	return nil
}

// GetNetworkInterface reads one interface as Proxmox's editor loads it, with
// vrf-readonly on an SDN fabric's interface. Proxmox answers the interface's
// keys without its name, which is filled in.
func (c *Client) GetNetworkInterface(ctx context.Context, node, iface string) (*NetworkInterfaceConfig, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validatePathSegment("interface name", iface); err != nil {
		return nil, err
	}
	var out NetworkInterfaceConfig
	path := "/nodes/" + url.PathEscape(node) + "/network/" + url.PathEscape(iface)
	if err := c.do(ctx, path, &out); err != nil {
		return nil, fmt.Errorf("get network interface %s on %s: %w", iface, node, err)
	}
	if out.Iface == "" {
		out.Iface = iface
	}
	return &out, nil
}

func (c *Client) UpdateNetworkInterface(ctx context.Context, node string, iface string, params UpdateNetworkInterfaceParams) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	if err := validatePathSegment("interface name", iface); err != nil {
		return err
	}
	if err := validateEditableNetworkInterfaceType(params.Type); err != nil {
		return err
	}
	if err := validateNetworkInterfaceOptions(params.NetworkInterfaceOptions); err != nil {
		return err
	}
	if err := validateNetworkInterfaceDeleteKeys(params.Delete); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("type", params.Type)
	networkIfaceOptionsToForm(form, params.NetworkInterfaceOptions)
	if len(params.Delete) > 0 {
		// No set-and-clear refusal here, unlike SetNodeACMEConfig. The two
		// endpoints order it oppositely: PVE::API2::Network's update_network
		// applies `delete` FIRST and assigns the parameters afterwards, so a
		// key in both ends up set; PVE/API2/NodeConfig.pm's set_options deletes
		// last, so there the set value is silently dropped and has to be
		// refused.
		form.Set("delete", strings.Join(params.Delete, ","))
	}
	path := "/nodes/" + url.PathEscape(node) + "/network/" + url.PathEscape(iface)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update network interface %s on %s: %w", iface, node, err)
	}
	return nil
}

func (c *Client) DeleteNetworkInterface(ctx context.Context, node string, iface string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	// Without this, iface="." reaches pveproxy as an interface named ".",
	// which pve-iface refuses (see validatePathSegment) — but a normalising
	// proxy in front of it collapses the path to /nodes/{node}/network,
	// Proxmox's revert-pending-config endpoint, which Nexara gates behind a
	// different permission than this delete, and ".." one level further, onto
	// the node itself.
	if err := validatePathSegment("interface name", iface); err != nil {
		return err
	}
	path := "/nodes/" + url.PathEscape(node) + "/network/" + url.PathEscape(iface)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete network interface %s on %s: %w", iface, node, err)
	}
	return nil
}

// ApplyNetworkConfig reloads a node's pending network configuration. Proxmox
// does it in a srvreload task (service "networking") and returns its UPID.
// regenerateFRR, when set, is regenerate-frr: whether the task regenerates the
// FRR configuration; left out, Proxmox does when the running SDN configuration
// has FRR parts.
func (c *Client) ApplyNetworkConfig(ctx context.Context, node string, regenerateFRR *bool) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	path := "/nodes/" + url.PathEscape(node) + "/network"
	var form url.Values
	if regenerateFRR != nil {
		form = url.Values{"regenerate-frr": {boolToPVE(*regenerateFRR)}}
	}
	var upid optionalUPID
	if err := c.doPut(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("apply network config on %s: %w", node, err)
	}
	return string(upid), nil
}
func (c *Client) RevertNetworkConfig(ctx context.Context, node string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	path := "/nodes/" + url.PathEscape(node) + "/network"
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("revert network config on %s: %w", node, err)
	}
	return nil
}

// creatableNetworkInterfaceTypes are the interface types Proxmox's own UI
// offers under Create. The API's `type` enum is wider — it also accepts eth,
// alias, vlan, OVSPort, vnet, fabric and unknown — but those describe
// interfaces that already exist (a physical NIC, an OVS port implied by its
// bridge) rather than ones an operator creates by hand.
var creatableNetworkInterfaceTypes = map[string]bool{
	"bridge":     true,
	"bond":       true,
	"vlan":       true,
	"OVSBridge":  true,
	"OVSBond":    true,
	"OVSIntPort": true,
}

// editableNetworkInterfaceTypes is every type an existing interface may report:
// the creatable ones plus the ones that only ever come into being on their own.
// Editing is allowed for all of them — a physical NIC gets an address, an OVS
// port gets a VLAN tag. Derived from the creatable set rather than restated, so
// adding a creatable type cannot leave it uneditable.
var editableNetworkInterfaceTypes = func() map[string]bool {
	types := map[string]bool{
		"eth":     true,
		"alias":   true,
		"OVSPort": true,
		"vnet":    true,
		"fabric":  true,
		"unknown": true,
	}
	for t := range creatableNetworkInterfaceTypes {
		types[t] = true
	}
	return types
}()

// validateCreatableNetworkInterfaceType rejects a type POST cannot sensibly
// create.
//
// Of the three checks here this is the one PVE will not make for you: eth,
// alias, OVSPort, vnet, fabric and unknown are all in its own type enum
// ($network_type_enum in PVE::API2::Network), so a POST carrying one passes
// schema validation and create_network writes the stanza into the pending
// config and answers 200. Nothing surfaces until someone reads the interfaces
// back — or applies the pending config with the junk entry in it. OVSPort is
// the one that does not go quietly: create_network dies early for any OVS*
// type on a node without openvswitch-switch, which arrives as a 502.
func validateCreatableNetworkInterfaceType(t string) error {
	if !creatableNetworkInterfaceTypes[t] {
		return fmt.Errorf("%w: %q is not a network interface type that can be created", ErrInvalidInput, t)
	}
	return nil
}

// validateEditableNetworkInterfaceType rejects a type PUT does not accept. The
// edit set is deliberately wider than the create set — a physical NIC can still
// be given an address — but it is not open-ended.
func validateEditableNetworkInterfaceType(t string) error {
	if !editableNetworkInterfaceTypes[t] {
		return fmt.Errorf("%w: %q is not a known network interface type", ErrInvalidInput, t)
	}
	return nil
}

// deletableNetworkInterfaceKeys are the settings PUT may unset. Proxmox's
// `delete` parameter takes raw option names, so it is allow-listed rather than
// passed through: `delete=type` or `delete=iface` would corrupt the interface.
// bridge_stp and bridge_fd stay although no create or update sets them: a file
// can hold them, and delete takes any key (delete=bridge_stp turns STP off).
var deletableNetworkInterfaceKeys = map[string]bool{
	"address": true, "netmask": true, "gateway": true, "cidr": true,
	"address6": true, "netmask6": true, "gateway6": true, "cidr6": true,
	"comments": true, "comments6": true, "mtu": true,
	"bridge_ports": true, "bridge_stp": true, "bridge_fd": true,
	"bridge_vlan_aware": true, "bridge_vids": true,
	"slaves": true, "bond_mode": true, "bond_xmit_hash_policy": true, "bond-primary": true,
	"ovs_bridge": true, "ovs_ports": true, "ovs_bonds": true, "ovs_options": true, "ovs_tag": true,
	"vlan-id": true, "vlan-raw-device": true,
	"vrf": true, "ip-forward": true,
}

// CreatableNetworkInterfaceTypes, EditableNetworkInterfaceTypes and
// DeletableNetworkInterfaceKeys are the three sets above in the sorted slice
// form an API parameter schema declares as an Enum.
//
// They are DERIVED from the maps rather than restated, so the declaration a
// request is rejected by and the check this package makes cannot drift apart
// — adding a creatable type widens both at once. The create and edit sets
// stay separate for the reason their maps do: a physical NIC can be given an
// address but cannot be created, so a single unified list would either make
// eth creatable or make it uneditable.
//
// What is exported is the VOCABULARY, not the checks:
// validateCreatableNetworkInterfaceType and its two siblings stay unexported
// and stay the choke point inside CreateNetworkInterface /
// UpdateNetworkInterface, so a caller that skips the schema still cannot skip
// them.
var (
	CreatableNetworkInterfaceTypes = sortedSetKeys(creatableNetworkInterfaceTypes)
	EditableNetworkInterfaceTypes  = sortedSetKeys(editableNetworkInterfaceTypes)
	DeletableNetworkInterfaceKeys  = sortedSetKeys(deletableNetworkInterfaceKeys)
)

// sortedSetKeys returns a set's keys in a stable order. Sorted rather than
// map order because the result is rendered into the API documentation, and a
// list that reshuffles on every process start reads as a change.
func sortedSetKeys(set map[string]bool) []string { return slices.Sorted(maps.Keys(set)) }

// validateNetworkInterfaceDeleteKeys checks every entry of an update's Delete
// list against the allow-list above.
//
// UpdateNetworkInterface calls this itself rather than leaving it to callers,
// so it is a choke point none of them can bypass. It is unexported to keep it
// one: an exported checker invites the opt-in shape it replaced, where a
// second caller that forgets the call silently gets the unguarded behaviour.
func validateNetworkInterfaceDeleteKeys(keys []string) error {
	for _, k := range keys {
		if !deletableNetworkInterfaceKeys[k] {
			return fmt.Errorf("%w: %q is not a network setting that can be cleared", ErrInvalidInput, k)
		}
	}
	return nil
}

// Proxmox's own bounds, echoed here so the value is rejected before the round
// trip. Unlike the create-type check above, PVE does enforce these itself —
// mtu carries minimum/maximum in the schema, so it answers 400 either way.
// Checking here names the bound that was missed rather than relaying Proxmox's
// wording for it.
//
// They are exported so the route declarations can state the same ceiling
// rather than a second copy of the number. Only the CEILINGS transfer: the
// MTU floor cannot become a schema Minimum, because 0 means "not set" here
// and a Minimum of 1280 would reject it — see the note on the mtu parameter
// in internal/api/registry_networks.go.
const (
	MinInterfaceMTU = 1280
	MaxInterfaceMTU = 65520
	MaxVLANTag      = 4094
)

// validateNetworkInterfaceOptions range-checks the numeric settings. Zero means
// "not set" for all three and is always allowed.
//
// Create and update both carry these options, so both call it: a check only one
// path ran would leave the other unguarded.
func validateNetworkInterfaceOptions(o NetworkInterfaceOptions) error {
	if o.MTU != 0 && (o.MTU < MinInterfaceMTU || o.MTU > MaxInterfaceMTU) {
		return fmt.Errorf("%w: MTU %d is outside %d-%d", ErrInvalidInput, o.MTU, MinInterfaceMTU, MaxInterfaceMTU)
	}
	for _, tag := range []struct {
		name  string
		value int
	}{{"ovs_tag", o.OVSTag}, {"vlan-id", o.VLANID}} {
		if tag.value != 0 && (tag.value < 1 || tag.value > MaxVLANTag) {
			return fmt.Errorf("%w: %s %d is outside 1-%d", ErrInvalidInput, tag.name, tag.value, MaxVLANTag)
		}
	}
	return nil
}
