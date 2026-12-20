package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// NetworkHandler handles network, firewall, and SDN endpoints.
type NetworkHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewNetworkHandler creates a new NetworkHandler.
func NewNetworkHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *NetworkHandler {
	return &NetworkHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

// createProxmoxClient creates a Proxmox client for the given cluster ID.
func (h *NetworkHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

// --- Network Interface Endpoints ---

// ListNetworkInterfaces handles GET /api/v1/clusters/:cluster_id/networks.
func (h *NetworkHandler) ListNetworkInterfaces(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list nodes")
	}

	type nodeIfaces struct {
		Node       string                     `json:"node"`
		Interfaces []proxmox.NetworkInterface `json:"interfaces"`
	}

	result := make([]nodeIfaces, 0, len(nodes))
	for _, node := range nodes {
		ifaces, err := pxClient.GetNetworkInterfaces(c.Context(), node.Name)
		if err != nil {
			continue
		}
		result = append(result, nodeIfaces{
			Node:       node.Name,
			Interfaces: ifaces,
		})
	}

	return RespondItems(c, result)
}

// ListNodeNetworkInterfaces handles GET /api/v1/clusters/:cluster_id/networks/:node_name.
func (h *NetworkHandler) ListNodeNetworkInterfaces(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	ifaceType, _ := p.OptString("type")
	if ifaceType == "fabric" || ifaceType == "include_sdn" {
		if err := h.refuseParamsOnOlderNode(c, clusterID, nodeName, "type="+ifaceType, proxmox.CapNodeNetworkFabric); err != nil {
			return err
		}
	}
	ifaces, err := pxClient.GetNetworkInterfacesOfType(c.Context(), nodeName, ifaceType)
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, ifaces)
}

// GetNetworkInterface handles GET /api/v1/clusters/:cluster_id/networks/:node_name/:iface:
// one interface as Proxmox's editor loads it, with vrf-readonly.
func (h *NetworkHandler) GetNetworkInterface(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	iface, err := pxClient.GetNetworkInterface(c.Context(), nodeName, p.String("iface"))
	if err != nil {
		return mapNamedOpError("read network interface", err)
	}
	return c.JSON(iface)
}

// refuseVRFOnOlderNode refuses vrf and ip-forward on a node known to be older
// than CapNodeNetworkVRF (refuseParamsOnOlderNode).
func (h *NetworkHandler) refuseVRFOnOlderNode(c fiber.Ctx, clusterID uuid.UUID, nodeName string, o proxmox.NetworkInterfaceOptions) error {
	var sent []string
	if o.VRF != "" {
		sent = append(sent, "vrf")
	}
	if o.IPForward != nil {
		sent = append(sent, "ip-forward")
	}
	if len(sent) == 0 {
		return nil
	}
	return h.refuseParamsOnOlderNode(c, clusterID, nodeName, strings.Join(sent, ", "), proxmox.CapNodeNetworkVRF)
}

// refuseParamsOnOlderNode is the 400, before Proxmox is asked, for params sent
// to a node known to run a pve-manager older than minVer, which refuses the
// whole request. A node of no known version is asked.
func (h *NetworkHandler) refuseParamsOnOlderNode(c fiber.Ctx, clusterID uuid.UUID, nodeName, params, minVer string) error {
	node, err := h.queries.GetNodeByClusterAndName(c.Context(), db.GetNodeByClusterAndNameParams{ClusterID: clusterID, Name: nodeName})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to look up the node")
	}
	return refuseOnOlderNode(params, minVer, node)
}

// nodeNetworkPendingTimeout bounds the read of a node's pending network
// changes, so a node that does not answer cannot hold the Network tab.
const nodeNetworkPendingTimeout = 10 * time.Second

// NodeNetworkPending handles GET /api/v1/clusters/:cluster_id/networks/:node_name/pending:
// the diff of the node's staged interfaces.new, which Proxmox's Network view
// shows under "Pending changes" and without which it offers neither Apply nor
// Revert.
func (h *NetworkHandler) NodeNetworkPending(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(c.Context(), nodeNetworkPendingTimeout)
	defer cancel()
	diff, err := pxClient.GetNodeNetworkChanges(ctx, nodeName)
	if err != nil {
		return mapNamedOpError("read pending network changes", err)
	}
	return c.JSON(fiber.Map{"pending": diff != "", "diff": diff})
}

// networkAuditSettings names the interface settings a request carries a value
// for, in a stable order. Only the names: view:audit is granted to every Viewer
// by default, while reading the interfaces themselves needs view:network, so an
// audit row must not become a way around that. Which knobs an operator touched
// is the useful part anyway.
func networkAuditSettings(o proxmox.NetworkInterfaceOptions) []string {
	set := make([]string, 0, 8)
	add := func(name string, present bool) {
		if present {
			set = append(set, name)
		}
	}
	add("address", o.Address != "")
	add("address6", o.Address6 != "")
	add("bond-primary", o.BondPrimary != "")
	add("bond_mode", o.BondMode != "")
	add("bond_xmit_hash_policy", o.BondXmitHashPolicy != "")
	add("bridge_ports", o.BridgePorts != "")
	add("bridge_vids", o.BridgeVIDs != "")
	add("bridge_vlan_aware", o.BridgeVLANAware != 0)
	add("cidr", o.CIDR != "")
	add("cidr6", o.CIDR6 != "")
	add("comments", o.Comments != "")
	add("comments6", o.Comments6 != "")
	add("gateway", o.Gateway != "")
	add("gateway6", o.Gateway6 != "")
	add("ip-forward", o.IPForward != nil)
	add("mtu", o.MTU != 0)
	add("netmask", o.Netmask != "")
	add("netmask6", o.Netmask6 != "")
	add("ovs_bonds", o.OVSBonds != "")
	add("ovs_bridge", o.OVSBridge != "")
	add("ovs_options", o.OVSOptions != "")
	add("ovs_ports", o.OVSPorts != "")
	add("ovs_tag", o.OVSTag != 0)
	add("slaves", o.Slaves != "")
	add("vlan-id", o.VLANID != 0)
	add("vlan-raw-device", o.VLANRawDevice != "")
	add("vrf", o.VRF != "")
	return set
}

// networkInterfaceOptionsFromParams reads the settings the create and the
// update body share, in the shape the Proxmox client takes. The
// declaration is networkInterfaceOptionParams in
// internal/api/registry_networks.go.
//
// Every key is read with a string literal so that
// registry_paramkey_guard_test.go can check it against each route's own
// schema — the reason internal/api/handlers/params.go takes values rather
// than keys everywhere else.
//
// autostart and bridge_vlan_aware are declared as BOOLEANS and land in an
// int field, because that is the round trip Proxmox itself makes: both are
// boolean parameters it spells 0/1, and networkIfaceOptionsToForm renders
// the int back into that spelling. The two are not symmetric, and the
// declarations say which is which — autostart is sent when the caller gave
// it, so false means "autostart=0" and an omitted one keeps the interface's
// own; bridge_vlan_aware is omitted when false, so false means "say
// nothing" and clearing it on an existing bridge goes through delete.
// ip-forward is autostart's kind: sent when given, false as ip-forward=0.
func networkInterfaceOptionsFromParams(p *apischema.Params) proxmox.NetworkInterfaceOptions {
	return proxmox.NetworkInterfaceOptions{
		Address:  p.String("address"),
		Netmask:  p.String("netmask"),
		Gateway:  p.String("gateway"),
		CIDR:     p.String("cidr"),
		Address6: p.String("address6"),
		Netmask6: p.String("netmask6"),
		Gateway6: p.String("gateway6"),
		CIDR6:    p.String("cidr6"),

		Autostart: optIntPtr(autostartValue(p.OptBool("autostart"))),
		Comments:  p.String("comments"),
		Comments6: p.String("comments6"),
		MTU:       int(p.Int("mtu")),

		BridgePorts:     p.String("bridge_ports"),
		BridgeVLANAware: boolToInt(p.Bool("bridge_vlan_aware")),
		BridgeVIDs:      p.String("bridge_vids"),

		Slaves:             p.String("slaves"),
		BondMode:           p.String("bond_mode"),
		BondXmitHashPolicy: p.String("bond_xmit_hash_policy"),
		BondPrimary:        p.String("bond-primary"),

		OVSBridge:  p.String("ovs_bridge"),
		OVSPorts:   p.String("ovs_ports"),
		OVSBonds:   p.String("ovs_bonds"),
		OVSOptions: p.String("ovs_options"),
		OVSTag:     int(p.Int("ovs_tag")),

		VLANID:        int(p.Int("vlan-id")),
		VLANRawDevice: p.String("vlan-raw-device"),

		VRF:       p.String("vrf"),
		IPForward: optIntPtr(autostartValue(p.OptBool("ip-forward"))),
	}
}

// autostartValue is OptBool's pair in the shape optIntPtr takes.
func autostartValue(value, supplied bool) (int64, bool) {
	return int64(boolToInt(value)), supplied
}

// keepAddresses fills the address of a family the caller sent nothing for,
// from the interface as Proxmox holds it. update_network does not merge the
// addresses: with none in the request it writes method=manual and drops that
// family from the stanza (an IPv4 address line survives under inet manual
// unless an IPv6 address is sent), so editing the comment alone removed the
// address. Proxmox reads back cidr/cidr6 for every addressed interface, which
// is what is re-sent. A family the delete list names is cleared on purpose.
func keepAddresses(req *proxmox.UpdateNetworkInterfaceParams, current map[string]json.RawMessage) {
	o := &req.NetworkInterfaceOptions
	for _, f := range []struct {
		address, netmask, cidr *string
		keys                   []string
	}{
		{&o.Address, &o.Netmask, &o.CIDR, []string{"address", "netmask", "cidr"}},
		{&o.Address6, &o.Netmask6, &o.CIDR6, []string{"address6", "netmask6", "cidr6"}},
	} {
		if *f.address != "" || *f.netmask != "" || *f.cidr != "" || slices.ContainsFunc(req.Delete, func(k string) bool {
			return slices.Contains(f.keys, k)
		}) {
			continue
		}
		var cidr string
		if json.Unmarshal(current[f.keys[2]], &cidr) == nil {
			*f.cidr = cidr
		}
	}
}

// CreateNetworkInterface handles POST /api/v1/clusters/:cluster_id/networks/:node_name.
func (h *NetworkHandler) CreateNetworkInterface(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}

	// iface and type are REQUIRED by the schema on this route, which is the
	// pair the handler refused an empty value for, and type additionally
	// carries the CREATABLE enum — narrower than the editable one the PUT
	// route declares. proxmox.validateCreatableNetworkInterfaceType still
	// runs inside the client call, so a caller that reaches it another way
	// meets the same rule.
	req := proxmox.CreateNetworkInterfaceParams{
		Iface:                   p.String("iface"),
		Type:                    p.String("type"),
		NetworkInterfaceOptions: networkInterfaceOptionsFromParams(p),
	}
	if err := h.refuseVRFOnOlderNode(c, clusterID, nodeName, req.NetworkInterfaceOptions); err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.CreateNetworkInterface(c.Context(), nodeName, req); err != nil {
		return mapNamedOpError("create network interface", err)
	}

	details, _ := json.Marshal(map[string]any{
		"node":     nodeName,
		"iface":    req.Iface,
		"type":     req.Type,
		"settings": networkAuditSettings(req.NetworkInterfaceOptions),
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "network", fmt.Sprintf("%s/%s", nodeName, req.Iface), "interface_created", details)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateNetworkInterface handles PUT /api/v1/clusters/:cluster_id/networks/:node_name/:iface.
func (h *NetworkHandler) UpdateNetworkInterface(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	ifaceName := p.String("iface")

	req := proxmox.UpdateNetworkInterfaceParams{
		Type:                    p.String("type"),
		NetworkInterfaceOptions: networkInterfaceOptionsFromParams(p),
		// The schema's items enum is proxmox.DeletableNetworkInterfaceKeys,
		// so an entry outside the allow-list is a 400 naming it before this
		// runs. validateNetworkInterfaceDeleteKeys still runs inside
		// UpdateNetworkInterface, which is what keeps it a choke point.
		Delete: p.Strings("delete"),
	}
	// Before the read below: an older node is not asked anything.
	if err := h.refuseVRFOnOlderNode(c, clusterID, nodeName, req.NetworkInterfaceOptions); err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	// Proxmox rebuilds the stanza's addresses from the request, so what the
	// caller left out is filled from this read. When it fails nothing is
	// written: a blind write could drop an address.
	target, err := proxmox.ObjectNodeNetworkInterface(nodeName, ifaceName)
	if err != nil {
		return mapNamedOpError("read network interface", err)
	}
	raw, err := pxClient.ObserveRead(c.Context(), target)
	if err != nil {
		return mapNamedOpError("read network interface", err)
	}
	var before map[string]json.RawMessage
	if err := json.Unmarshal(raw, &before); err != nil {
		return fiber.NewError(fiber.StatusBadGateway, "Proxmox returned the interface unreadably; nothing was changed")
	}
	settings := networkAuditSettings(req.NetworkInterfaceOptions)
	keepAddresses(&req, before)
	if err := pxClient.UpdateNetworkInterface(c.Context(), nodeName, ifaceName, req); err != nil {
		return mapNamedOpError("update network interface", err)
	}

	details, _ := json.Marshal(auditFields(map[string]any{
		"node":     nodeName,
		"iface":    ifaceName,
		"type":     req.Type,
		"settings": settings,
		"cleared":  req.Delete,
	}, auditSentOf(req), before, pvefield.Network))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "network", fmt.Sprintf("%s/%s", nodeName, ifaceName), "interface_updated", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteNetworkInterface handles DELETE /api/v1/clusters/:cluster_id/networks/:node_name/:iface.
func (h *NetworkHandler) DeleteNetworkInterface(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	ifaceName := p.String("iface")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.DeleteNetworkInterface(c.Context(), nodeName, ifaceName); err != nil {
		return mapNamedOpError("delete network interface", err)
	}

	details, _ := json.Marshal(map[string]string{"node": nodeName, "iface": ifaceName})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "network", fmt.Sprintf("%s/%s", nodeName, ifaceName), "interface_deleted", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// ApplyNetworkConfig handles POST /api/v1/clusters/:cluster_id/networks/:node_name/apply.
func (h *NetworkHandler) ApplyNetworkConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	regenerateFRR := optBoolPtr(p.OptBool("regenerate-frr"))
	if regenerateFRR != nil {
		if err := h.refuseParamsOnOlderNode(c, clusterID, nodeName, "regenerate-frr", proxmox.CapNodeNetworkRegenerateFRR); err != nil {
			return err
		}
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	// The reload runs as a Proxmox task (srvreload, service "networking") whose
	// UPID comes back; tracked, so the collector does not ingest it again as one
	// Nexara never dispatched.
	upid, err := pxClient.ApplyNetworkConfig(c.Context(), nodeName, regenerateFRR)
	if err != nil {
		return mapNamedOpError("apply network configuration", err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "network",
		ResourceID:   nodeName,
		Action:       "network_applied",
		UPID:         upid,
		Description:  "Apply network configuration on " + nodeName,
	})

	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// RevertNetworkConfig handles POST /api/v1/clusters/:cluster_id/networks/:node_name/revert.
func (h *NetworkHandler) RevertNetworkConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.RevertNetworkConfig(c.Context(), nodeName); err != nil {
		return mapNamedOpError("revert network configuration", err)
	}

	details, _ := json.Marshal(map[string]string{"node": nodeName})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "network", nodeName, "network_reverted", details)

	return c.JSON(fiber.Map{"status": "ok"})
}
