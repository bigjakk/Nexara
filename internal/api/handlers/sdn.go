package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auditkey"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// The Software Defined Networking routes: zones, VNets, subnets,
// controllers, IPAM and DNS plugins, and the apply that makes any of it
// real. The declarations are registerSDNEndpoints in
// internal/api/registry_sdn.go.
//
// Each of the six object kinds reads the same settings on create and on
// update, so each one has a single *FromParams helper below and the two
// handlers share it. Every key is read with a string literal so that
// registry_paramkey_guard_test.go can check it against each route's own
// schema — the reason internal/api/handlers/params.go takes values rather
// than keys everywhere else.
//
// HAZARD, named because nothing currently guards it: each Create* handler
// then COPIES that settings value field by field into the create struct,
// because proxmox's Create*Params and Update*Params are two flat structs
// rather than one embedding the other. Adding a setting means touching four
// places — both param structs, the declaration, and the *FromParams helper —
// and a fifth, the copy block, that no test covers:
// TestSDNBodiesDeclareEveryProxmoxParamField checks the SCHEMA declares every
// JSON tag, not that the handler carries it through, so a forgotten copy line
// drops the value on create only and every test still passes. All six copies
// were verified complete when this file was written. The shape that removes
// the failure mode is the one CreateNetworkInterfaceParams already uses —
// embedding the shared options struct — but CreateSDNVNetParams and
// UpdateSDNVNetParams both carry Zone, so embedding shadows a field there and
// it is a change to make deliberately rather than in passing.

// sdnConfigStaleMessage answers an update whose digest is not the config
// file's any more: Proxmox dies "detected modified configuration" (pve-common
// assert_if_modified), checked before anything is written.
const sdnConfigStaleMessage = "The SDN configuration changed since this opened. Reload and save again."

// sdnUpdateError maps an SDN update's error, a stale digest to 409.
func sdnUpdateError(err error) error {
	return sdnLockOr(err, mapProxmoxDieError(fiber.StatusConflict, sdnConfigStaleMessage, staleDigestPhrases, err))
}

// sdnViewOf is the view a list route was asked for: its pending and running
// flags, each sent to Proxmox only when set.
func sdnViewOf(p *apischema.Params) proxmox.SDNView {
	pending, _ := p.OptBool("pending")
	running, _ := p.OptBool("running")
	return proxmox.SDNView{Pending: pending, Running: running}
}

// sdnBodyKey is the body key behind an option name where the two differ.
var sdnBodyKey = map[string]string{"isolate-ports": "isolate"}

// sdnClears is what an update asks Proxmox to clear: explicit is the caller's
// own `delete` entries, implied what the body means by a flag sent as 0 or a
// list sent empty.
type sdnClears struct{ explicit, implied []string }

// sdnDeletes reads an update's clears. flags maps a flag's body key to its
// option name, and emptyLists names list parameters whose explicit empty list
// clears them. An option both deleted and set is a 400, where Proxmox would
// die with the same words.
func sdnDeletes(p *apischema.Params, flags map[string]string, emptyLists ...string) (sdnClears, error) {
	c := sdnClears{explicit: p.Strings("delete")}
	for _, option := range c.explicit {
		key := option
		if k, ok := sdnBodyKey[option]; ok {
			key = k
		}
		if sdnParamIsSet(p, key) {
			return c, fiber.NewError(fiber.StatusBadRequest, "cannot set and delete "+option+" in one request")
		}
	}
	for key, option := range flags {
		if v, supplied := p.OptInt(key); supplied && v == 0 {
			c.implied = append(c.implied, option)
		}
	}
	for _, key := range emptyLists {
		if p.Has(key) && len(p.Strings(key)) == 0 {
			c.implied = append(c.implied, key)
		}
	}
	return c, nil
}

// sdnIsSet is whether a body value is one the form builders would send: 0, ""
// and an empty list are how "not set" is spelled.
func sdnIsSet(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case int64:
		return v != 0
	case float64:
		return v != 0
	case []any:
		return len(v) > 0
	case []string:
		return len(v) > 0
	}
	return true
}

// sdnKeepDeletes is the sorted delete list to send. The implied options are
// kept only when the object read just before the write has them (as are the
// explicit ones): there is nothing to clear otherwise, and Proxmox refuses an
// option its plugin type does not know. When that read failed (before nil)
// only the caller's explicit entries go, since nothing says the implied ones
// exist.
func sdnKeepDeletes(c sdnClears, before map[string]json.RawMessage) []string {
	if before == nil {
		out := slices.Clone(c.explicit)
		slices.Sort(out)
		return slices.Compact(out)
	}
	out := slices.DeleteFunc(slices.Concat(c.explicit, c.implied), func(option string) bool {
		raw := before[option]
		return len(raw) == 0 || string(raw) == "null"
	})
	slices.Sort(out)
	return slices.Compact(out)
}

// --- SDN Zones ---

// sdnZoneSettingsFromParams reads the twenty-six settings a zone create and
// update share. The create adds zone and type; the update has neither,
// because proxmox.UpdateSDNZoneParams has neither.
func sdnZoneSettingsFromParams(p *apischema.Params) proxmox.UpdateSDNZoneParams {
	return proxmox.UpdateSDNZoneParams{
		Bridge:       p.String("bridge"),
		Tag:          int(p.Int("tag")),
		VLANProtocol: p.String("vlan-protocol"),
		Peers:        p.String("peers"),
		MTU:          int(p.Int("mtu")),
		Nodes:        p.String("nodes"),
		IPAM:         p.String("ipam"),
		DNS:          p.String("dns"),
		ReverseDNS:   p.String("reversedns"),
		DNSZone:      p.String("dnszone"),
		Controller:   p.String("controller"),
		VRFVxlan:     int(p.Int("vrf-vxlan")),
		ExitNodes:    p.String("exitnodes"),
		Mac:          p.String("mac"),
		AdvSubnets:   int(p.Int("advertise-subnets")),
		DisableArp:   int(p.Int("disable-arp-nd-suppression")),

		DHCP:                     p.String("dhcp"),
		ExitNodesPrimary:         p.String("exitnodes-primary"),
		ExitNodesLocalRouting:    int(p.Int("exitnodes-local-routing")),
		RTImport:                 p.String("rt-import"),
		SecondaryControllers:     p.Strings("secondary-controllers"),
		Fabric:                   p.String("fabric"),
		VXLANPort:                int(p.Int("vxlan-port")),
		BridgeDisableMacLearning: int(p.Int("bridge-disable-mac-learning")),
		DedicatedVRF:             int(p.Int("dedicated-vrf")),
		Route:                    p.Strings("route"),
	}
}

// ListSDNZones handles GET /api/v1/clusters/:cluster_id/sdn/zones.
func (h *NetworkHandler) ListSDNZones(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	zones, err := pxClient.GetSDNZones(c.Context(), sdnViewOf(p))
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, zones)
}

// CreateSDNZone handles POST /api/v1/clusters/:cluster_id/sdn/zones.
func (h *NetworkHandler) CreateSDNZone(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// zone and type are REQUIRED by the schema, which is the pair the
	// handler refused an empty value for.
	settings := sdnZoneSettingsFromParams(p)
	req := proxmox.CreateSDNZoneParams{
		Zone:         p.String("zone"),
		Type:         p.String("type"),
		Bridge:       settings.Bridge,
		Tag:          settings.Tag,
		VLANProtocol: settings.VLANProtocol,
		Peers:        settings.Peers,
		MTU:          settings.MTU,
		Nodes:        settings.Nodes,
		IPAM:         settings.IPAM,
		DNS:          settings.DNS,
		ReverseDNS:   settings.ReverseDNS,
		DNSZone:      settings.DNSZone,
		Controller:   settings.Controller,
		VRFVxlan:     settings.VRFVxlan,
		ExitNodes:    settings.ExitNodes,
		Mac:          settings.Mac,
		AdvSubnets:   settings.AdvSubnets,
		DisableArp:   settings.DisableArp,

		DHCP:                     settings.DHCP,
		ExitNodesPrimary:         settings.ExitNodesPrimary,
		ExitNodesLocalRouting:    settings.ExitNodesLocalRouting,
		RTImport:                 settings.RTImport,
		SecondaryControllers:     settings.SecondaryControllers,
		Fabric:                   settings.Fabric,
		VXLANPort:                settings.VXLANPort,
		BridgeDisableMacLearning: settings.BridgeDisableMacLearning,
		DedicatedVRF:             settings.DedicatedVRF,
		Route:                    settings.Route,
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	req.LockToken = p.String("lock-token")
	if err := pxClient.CreateSDNZone(c.Context(), req); err != nil {
		return sdnWriteError(err)
	}

	details, _ := json.Marshal(map[string]string{"zone": req.Zone, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_zone", req.Zone, "sdn_zone_created", details)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNZone handles PUT /api/v1/clusters/:cluster_id/sdn/zones/:zone.
func (h *NetworkHandler) UpdateSDNZone(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	zone := p.String("zone")
	req := sdnZoneSettingsFromParams(p)

	clears, err := sdnDeletes(p, map[string]string{
		"advertise-subnets": "advertise-subnets", "disable-arp-nd-suppression": "disable-arp-nd-suppression",
		"exitnodes-local-routing": "exitnodes-local-routing", "bridge-disable-mac-learning": "bridge-disable-mac-learning",
		"dedicated-vrf": "dedicated-vrf",
	}, "secondary-controllers", "route")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	before := readBefore(c.Context(), pxClient)(proxmox.ObjectSDN("zones", zone))
	req.Delete = sdnKeepDeletes(clears, before)
	req.Digest = p.String("digest")
	req.LockToken = p.String("lock-token")
	if err := pxClient.UpdateSDNZone(c.Context(), zone, req); err != nil {
		return sdnUpdateError(err)
	}

	// Routes are audited joined with commas, split again where each prefix begins.
	sent := req
	sent.Route = pvefield.RoutesPrefixFirst(req.Route)
	details, _ := json.Marshal(auditFields(map[string]any{"zone": zone}, auditSentOf(sent), before, pvefield.SDNZone))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_zone", zone, "sdn_zone_updated", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNZone handles DELETE /api/v1/clusters/:cluster_id/sdn/zones/:zone.
func (h *NetworkHandler) DeleteSDNZone(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	zone := p.String("zone")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.DeleteSDNZone(c.Context(), zone, p.String("lock-token")); err != nil {
		return sdnWriteError(err)
	}

	details, _ := json.Marshal(map[string]string{"zone": zone})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_zone", zone, "sdn_zone_deleted", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// --- SDN VNets ---

// sdnVNetSettingsFromParams reads the four settings a VNet create and update
// share. zone is read separately: it is required on create and optional on
// update, which is what proxmox.UpdateSDNVNetParams already expressed by
// sending it only when non-empty.
func sdnVNetSettingsFromParams(p *apischema.Params) proxmox.UpdateSDNVNetParams {
	return proxmox.UpdateSDNVNetParams{
		Tag:       int(p.Int("tag")),
		Alias:     p.String("alias"),
		VLANAware: int(p.Int("vlanaware")),
		Isolate:   int(p.Int("isolate")),
	}
}

// ListSDNVNets handles GET /api/v1/clusters/:cluster_id/sdn/vnets.
func (h *NetworkHandler) ListSDNVNets(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	vnets, err := pxClient.GetSDNVNets(c.Context(), sdnViewOf(p))
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, vnets)
}

// CreateSDNVNet handles POST /api/v1/clusters/:cluster_id/sdn/vnets.
func (h *NetworkHandler) CreateSDNVNet(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	settings := sdnVNetSettingsFromParams(p)
	req := proxmox.CreateSDNVNetParams{
		VNet:      p.String("vnet"),
		Zone:      p.String("zone"),
		Tag:       settings.Tag,
		Alias:     settings.Alias,
		VLANAware: settings.VLANAware,
		Isolate:   settings.Isolate,
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	req.LockToken = p.String("lock-token")
	if err := pxClient.CreateSDNVNet(c.Context(), req); err != nil {
		return sdnWriteError(err)
	}

	details, _ := json.Marshal(map[string]string{"vnet": req.VNet, "zone": req.Zone})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_vnet", req.VNet, "sdn_vnet_created", details)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNVNet handles PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet.
func (h *NetworkHandler) UpdateSDNVNet(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")

	req := sdnVNetSettingsFromParams(p)
	// Optional on this route only; an omitted zone stays empty and the form
	// builder drops it, which is how "keep the current zone" is spelled.
	req.Zone = p.String("zone")

	clears, err := sdnDeletes(p, map[string]string{"vlanaware": "vlanaware", "isolate": "isolate-ports"})
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	before := readBefore(c.Context(), pxClient)(proxmox.ObjectSDN("vnets", vnet))
	req.Delete = sdnKeepDeletes(clears, before)
	req.Digest = p.String("digest")
	req.LockToken = p.String("lock-token")
	if err := pxClient.UpdateSDNVNet(c.Context(), vnet, req); err != nil {
		return sdnUpdateError(err)
	}

	details, _ := json.Marshal(auditFields(map[string]any{"vnet": vnet}, auditSentOf(req), before, pvefield.SDNVNet))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_vnet", vnet, "sdn_vnet_updated", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNVNet handles DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet.
func (h *NetworkHandler) DeleteSDNVNet(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.DeleteSDNVNet(c.Context(), vnet, p.String("lock-token")); err != nil {
		return sdnWriteError(err)
	}

	details, _ := json.Marshal(map[string]string{"vnet": vnet})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_vnet", vnet, "sdn_vnet_deleted", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// --- SDN Subnets ---

// sdnSubnetSettingsFromParams reads the five settings a subnet create and
// update share.
func sdnSubnetSettingsFromParams(p *apischema.Params) proxmox.UpdateSDNSubnetParams {
	return proxmox.UpdateSDNSubnetParams{
		Gateway:       p.String("gateway"),
		SNAT:          int(p.Int("snat")),
		DHCPRange:     p.Strings("dhcp-range"),
		DHCPDNSServer: p.String("dhcp-dns-server"),
		DNSZonePrefix: p.String("dnszoneprefix"),
	}
}

// ListSDNSubnets handles GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets.
func (h *NetworkHandler) ListSDNSubnets(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	subnets, err := pxClient.GetSDNSubnets(c.Context(), vnet, sdnViewOf(p))
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, subnets)
}

// sdnLookupTimeout bounds the read that finds the id Proxmox gave a subnet: the
// audit row is owed whether or not the read answers.
const sdnLookupTimeout = 5 * time.Second

// sdnSubnetKey is the id Proxmox gave a subnet just created: its zone, then the
// CIDR with the slash dashed ("myzone-192.0.2.0-24"). Update and delete address a
// subnet by that id, so the create's row has to file under it too — the CIDR the
// create takes is another spelling of the same object, and a row under each would
// split one subnet's History in two. The vnet's listing reports the id (the zone
// is not in the request), so the entry ending in the dashed CIDR is the one just
// made. A listing that cannot be read in time, or that has no such entry, leaves
// the CIDR as sent, and the row is still written.
func sdnSubnetKey(ctx context.Context, pxClient *proxmox.Client, vnet, cidr string) string {
	list := func(ctx context.Context, vnet string) ([]proxmox.SDNSubnet, error) {
		return pxClient.GetSDNSubnets(ctx, vnet, proxmox.SDNView{})
	}
	return sdnSubnetKeyWithin(ctx, sdnLookupTimeout, list, vnet, cidr)
}

func sdnSubnetKeyWithin(ctx context.Context, timeout time.Duration,
	list func(context.Context, string) ([]proxmox.SDNSubnet, error), vnet, cidr string) string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	subnets, err := list(ctx, vnet)
	if err == nil {
		ids := make([]string, 0, len(subnets))
		for _, s := range subnets {
			ids = append(ids, s.Subnet)
		}
		if id, ok := auditkey.SDNSubnetID(cidr, ids); ok {
			return id
		}
	}
	slog.Warn("SDN subnet audit: could not find the id Proxmox gave the subnet; filing it under the CIDR as sent",
		"vnet", vnet, "subnet", cidr, "error", err)
	return cidr
}

// CreateSDNSubnet handles POST /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets.
func (h *NetworkHandler) CreateSDNSubnet(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")

	settings := sdnSubnetSettingsFromParams(p)
	req := proxmox.CreateSDNSubnetParams{
		// Carries apischema's cidr format, so it is normalized before it
		// gets here — and the "subnet is required" check the handler used to
		// make is the schema's now.
		Subnet: p.String("subnet"),
		// The declaration's Default covers an omitted type; an EMPTY one
		// meant the same thing before the registry, so it still does below.
		Type:          p.String("type"),
		Gateway:       settings.Gateway,
		SNAT:          settings.SNAT,
		DHCPRange:     settings.DHCPRange,
		DHCPDNSServer: settings.DHCPDNSServer,
		DNSZonePrefix: settings.DNSZonePrefix,
	}

	if req.Type == "" {
		req.Type = "subnet"
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	req.LockToken = p.String("lock-token")
	if err := pxClient.CreateSDNSubnet(c.Context(), vnet, req); err != nil {
		return sdnWriteError(err)
	}

	details, _ := json.Marshal(map[string]string{"vnet": vnet, "subnet": req.Subnet})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_subnet",
		auditkey.SDNSubnet(vnet, sdnSubnetKey(c.Context(), pxClient, vnet, req.Subnet)), "sdn_subnet_created", details)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNSubnet handles PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet.
func (h *NetworkHandler) UpdateSDNSubnet(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet, subnet := p.String("vnet"), p.String("subnet")
	req := sdnSubnetSettingsFromParams(p)

	clears, err := sdnDeletes(p, map[string]string{"snat": "snat"}, "dhcp-range")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	before := readBefore(c.Context(), pxClient)(proxmox.ObjectSDNSubnet(vnet, subnet))
	req.Delete = sdnKeepDeletes(clears, before)
	req.Digest = p.String("digest")
	req.LockToken = p.String("lock-token")
	if err := pxClient.UpdateSDNSubnet(c.Context(), vnet, subnet, req); err != nil {
		return sdnUpdateError(err)
	}

	details, _ := json.Marshal(auditFields(map[string]any{"vnet": vnet, "subnet": subnet}, auditSentOf(req), before, pvefield.SDNSubnet))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_subnet", auditkey.SDNSubnet(vnet, subnet), "sdn_subnet_updated", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNSubnet handles DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet.
func (h *NetworkHandler) DeleteSDNSubnet(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet, subnet := p.String("vnet"), p.String("subnet")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.DeleteSDNSubnet(c.Context(), vnet, subnet, p.String("lock-token")); err != nil {
		return sdnWriteError(err)
	}

	details, _ := json.Marshal(map[string]string{"vnet": vnet, "subnet": subnet})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_subnet", auditkey.SDNSubnet(vnet, subnet), "sdn_subnet_deleted", details)

	return c.JSON(fiber.Map{"status": "ok"})
}

// ApplySDN handles PUT /api/v1/clusters/:cluster_id/sdn/apply.
func (h *NetworkHandler) ApplySDN(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	// Proxmox applies in a background task (reloadnetworkall) and answers with
	// its UPID. Tracked, the task is this request's: left to the collector it
	// would be ingested a second time as one Nexara never dispatched.
	upid, err := pxClient.ApplySDN(c.Context(), p.String("lock-token"), sdnReleaseLock(p))
	if err != nil {
		return sdnLockOr(err, mapNamedOpError("apply SDN configuration", err))
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         extractNodeFromUPID(upid),
		ResourceType: "sdn",
		ResourceID:   "cluster",
		Action:       "sdn_applied",
		UPID:         upid,
		Description:  "Apply SDN configuration",
	})

	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// sdnApplyImpactNodeTimeout bounds one node's read, so a hung node cannot
// hold the dialog open.
const sdnApplyImpactNodeTimeout = 10 * time.Second

// sdnApplyImpactNode is one node's answer: a staged diff, a read error, or
// neither (clean). An unreadable node is never reported as clean.
type sdnApplyImpactNode struct {
	Node    string `json:"node"`
	Pending bool   `json:"pending"`
	Diff    string `json:"diff,omitempty"`
	Error   string `json:"error,omitempty"`
}

// SDNApplyImpact handles GET /api/v1/clusters/:cluster_id/sdn/apply-impact.
// An SDN apply reloads networking on every node, which also takes any node's
// staged interfaces.new live; this reports which nodes hold one.
func (h *NetworkHandler) SDNApplyImpact(c fiber.Ctx, p *apischema.Params) error {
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

	asked := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.Status != "offline" {
			asked = append(asked, n.Name)
		}
	}
	results := make([]sdnApplyImpactNode, len(asked))
	reqCtx := c.Context()
	var wg sync.WaitGroup
	for i, name := range asked {
		results[i].Node = name
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(reqCtx, sdnApplyImpactNodeTimeout)
			defer cancel()
			diff, err := pxClient.GetNodeNetworkChanges(ctx, name)
			switch {
			case err != nil:
				results[i].Error = "could not read this node's pending network changes"
				slog.Warn("SDN apply impact: node read failed", "node", name, "error", err)
			case diff != "":
				results[i].Pending, results[i].Diff = true, diff
			}
		}()
	}
	wg.Wait()

	return c.JSON(fiber.Map{"nodes": results})
}

// --- SDN Controllers ---

// sdnControllerSettingsFromParams reads the sixteen settings a controller
// create and update share.
func sdnControllerSettingsFromParams(p *apischema.Params) proxmox.UpdateSDNControllerParams {
	return proxmox.UpdateSDNControllerParams{
		ASN:          int(p.Int("asn")),
		Peers:        p.String("peers"),
		Nodes:        p.String("nodes"),
		ISISDomain:   p.String("isis-domain"),
		ISISIfaces:   p.String("isis-ifaces"),
		ISISNET:      p.String("isis-net"),
		EBGPMultihop: int(p.Int("ebgp-multihop")),
		Loopback:     p.String("loopback"),
		Node:         p.String("node"),

		EBGP:          int(p.Int("ebgp")),
		BGPMultipath:  int(p.Int("bgp-multipath-as-path-relax")),
		BGPMode:       p.String("bgp-mode"),
		PeerGroupName: p.String("peer-group-name"),
		Fabric:        p.String("fabric"),
		RouteMapIn:    p.String("route-map-in"),
		RouteMapOut:   p.String("route-map-out"),
	}
}

// ListSDNControllers handles GET /api/v1/clusters/:cluster_id/sdn/controllers.
func (h *NetworkHandler) ListSDNControllers(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	controllers, err := pxClient.GetSDNControllers(c.Context(), sdnViewOf(p))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, controllers)
}

// CreateSDNController handles POST /api/v1/clusters/:cluster_id/sdn/controllers.
func (h *NetworkHandler) CreateSDNController(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	settings := sdnControllerSettingsFromParams(p)
	req := proxmox.CreateSDNControllerParams{
		Controller:   p.String("controller"),
		Type:         p.String("type"),
		ASN:          settings.ASN,
		Peers:        settings.Peers,
		Nodes:        settings.Nodes,
		ISISDomain:   settings.ISISDomain,
		ISISIfaces:   settings.ISISIfaces,
		ISISNET:      settings.ISISNET,
		EBGPMultihop: settings.EBGPMultihop,
		Loopback:     settings.Loopback,
		Node:         settings.Node,

		EBGP:          settings.EBGP,
		BGPMultipath:  settings.BGPMultipath,
		BGPMode:       settings.BGPMode,
		PeerGroupName: settings.PeerGroupName,
		Fabric:        settings.Fabric,
		RouteMapIn:    settings.RouteMapIn,
		RouteMapOut:   settings.RouteMapOut,
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	req.LockToken = p.String("lock-token")
	if err := pxClient.CreateSDNController(c.Context(), req); err != nil {
		return sdnWriteError(err)
	}
	details, _ := json.Marshal(map[string]string{"controller": req.Controller, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_controller", req.Controller, "sdn_controller_created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNController handles PUT /api/v1/clusters/:cluster_id/sdn/controllers/:controller.
func (h *NetworkHandler) UpdateSDNController(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	controller := p.String("controller")
	req := sdnControllerSettingsFromParams(p)
	clears, err := sdnDeletes(p, map[string]string{
		"ebgp": "ebgp", "bgp-multipath-as-path-relax": "bgp-multipath-as-path-relax",
	})
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	before := readBefore(c.Context(), pxClient)(proxmox.ObjectSDN("controllers", controller))
	req.Delete = sdnKeepDeletes(clears, before)
	req.Digest = p.String("digest")
	req.LockToken = p.String("lock-token")
	if err := pxClient.UpdateSDNController(c.Context(), controller, req); err != nil {
		return sdnUpdateError(err)
	}
	details, _ := json.Marshal(auditFields(map[string]any{"controller": controller}, auditSentOf(req), before, pvefield.SDNController))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_controller", controller, "sdn_controller_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNController handles DELETE /api/v1/clusters/:cluster_id/sdn/controllers/:controller.
func (h *NetworkHandler) DeleteSDNController(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	controller := p.String("controller")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteSDNController(c.Context(), controller, p.String("lock-token")); err != nil {
		return sdnWriteError(err)
	}
	details, _ := json.Marshal(map[string]string{"controller": controller})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_controller", controller, "sdn_controller_deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- SDN IPAM plugins ---

// sdnIPAMSettingsFromParams reads the four settings an IPAM create and
// update share. token is a credential and is deliberately absent from every
// audit row these handlers write.
func sdnIPAMSettingsFromParams(p *apischema.Params) proxmox.UpdateSDNIPAMParams {
	return proxmox.UpdateSDNIPAMParams{
		URL:       p.String("url"),
		Token:     p.String("token"),
		SectionID: int(p.Int("section")),

		Fingerprint: p.String("fingerprint"),
	}
}

// ListSDNIPAMs handles GET /api/v1/clusters/:cluster_id/sdn/ipams.
func (h *NetworkHandler) ListSDNIPAMs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	ipams, err := pxClient.GetSDNIPAMs(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, sdnIPAMsForRead(ipams))
}

// sdnIPAMsForRead blanks the write-only API token on every plugin, the way
// metric_servers.go blanks the InfluxDB token: /cluster/sdn/ipams.cfg keeps a
// netbox or phpIPAM token in clear text and Proxmox hands it back on the read,
// while this route is gated on view:network (registry_sdn.go declares
// clusterCheck("view", "network") — there is no view:sdn permission), and
// migration 000016 grants every view permission to the built-in Viewer.
//
// Safe for the editor's round trip: CreateSDNIPAMDialog prefills its Token box
// from this response and only sends a non-empty one, and UpdateSDNIPAM in turn
// only sets the outbound form field when it is non-empty — so a blanked token
// is not resubmitted and the stored one is left alone. Token is `omitempty`,
// so blanking removes the key rather than publishing an empty string.
//
// The slice is the caller's own decoded response, so writing through it is
// safe — nothing else holds a reference.
func sdnIPAMsForRead(ipams []proxmox.SDNIPAM) []proxmox.SDNIPAM {
	for i := range ipams {
		ipams[i].Token = ""
	}
	return ipams
}

// CreateSDNIPAM handles POST /api/v1/clusters/:cluster_id/sdn/ipams.
func (h *NetworkHandler) CreateSDNIPAM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	settings := sdnIPAMSettingsFromParams(p)
	req := proxmox.CreateSDNIPAMParams{
		IPAM:      p.String("ipam"),
		Type:      p.String("type"),
		URL:       settings.URL,
		Token:     settings.Token,
		SectionID: settings.SectionID,

		Fingerprint: settings.Fingerprint,
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	req.LockToken = p.String("lock-token")
	if err := pxClient.CreateSDNIPAM(c.Context(), req); err != nil {
		return sdnWriteError(err)
	}
	// Name and type only: view:audit is granted to every Viewer by default,
	// and req.Token is a credential.
	details, _ := json.Marshal(map[string]string{"ipam": req.IPAM, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_ipam", req.IPAM, "sdn_ipam_created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNIPAM handles PUT /api/v1/clusters/:cluster_id/sdn/ipams/:ipam.
func (h *NetworkHandler) UpdateSDNIPAM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	ipam := p.String("ipam")
	req := sdnIPAMSettingsFromParams(p)
	clears, err := sdnDeletes(p, nil)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	before := readBefore(c.Context(), pxClient)(proxmox.ObjectSDN("ipams", ipam))
	req.Delete = sdnKeepDeletes(clears, before)
	req.Digest = p.String("digest")
	req.LockToken = p.String("lock-token")
	if err := pxClient.UpdateSDNIPAM(c.Context(), ipam, req); err != nil {
		return sdnUpdateError(err)
	}
	details, _ := json.Marshal(auditFields(map[string]any{"ipam": ipam}, auditSentOf(req), before, pvefield.SDNIPAM))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_ipam", ipam, "sdn_ipam_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNIPAM handles DELETE /api/v1/clusters/:cluster_id/sdn/ipams/:ipam.
func (h *NetworkHandler) DeleteSDNIPAM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	ipam := p.String("ipam")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteSDNIPAM(c.Context(), ipam, p.String("lock-token")); err != nil {
		return sdnWriteError(err)
	}
	details, _ := json.Marshal(map[string]string{"ipam": ipam})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_ipam", ipam, "sdn_ipam_deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- SDN DNS plugins ---

// sdnDNSSettingsFromParams reads the five settings a DNS create and update
// share. key is a credential, for the reason sdnIPAMSettingsFromParams gives
// about token.
func sdnDNSSettingsFromParams(p *apischema.Params) proxmox.UpdateSDNDNSParams {
	return proxmox.UpdateSDNDNSParams{
		URL: p.String("url"),
		Key: p.String("key"),

		Fingerprint:   p.String("fingerprint"),
		TTL:           int(p.Int("ttl")),
		ReverseMaskV6: int(p.Int("reversemaskv6")),
	}
}

// ListSDNDNS handles GET /api/v1/clusters/:cluster_id/sdn/dns.
func (h *NetworkHandler) ListSDNDNS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	plugins, err := pxClient.GetSDNDNSPlugins(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, sdnDNSForRead(plugins))
}

// sdnDNSForRead blanks the write-only API key on every plugin, for the reason
// sdnIPAMsForRead gives about the IPAM token — here it is the PowerDNS API key,
// stored in clear text in dns.cfg and returned by the same kind of read, and
// this route is gated on the same view:network.
//
// The round trip is safe for the same two reasons, verified on this half too:
// CreateSDNDNSDialog only puts `key` in the body when it is non-empty, and
// UpdateSDNDNS only sets the outbound form field when it is non-empty. Key is
// `omitempty`, so blanking removes it from the JSON rather than sending "".
func sdnDNSForRead(plugins []proxmox.SDNDNS) []proxmox.SDNDNS {
	for i := range plugins {
		plugins[i].Key = ""
	}
	return plugins
}

// CreateSDNDNS handles POST /api/v1/clusters/:cluster_id/sdn/dns.
func (h *NetworkHandler) CreateSDNDNS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	settings := sdnDNSSettingsFromParams(p)
	req := proxmox.CreateSDNDNSParams{
		DNS:  p.String("dns"),
		Type: p.String("type"),
		URL:  settings.URL,
		Key:  settings.Key,

		Fingerprint:   settings.Fingerprint,
		TTL:           settings.TTL,
		ReverseMaskV6: settings.ReverseMaskV6,
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	req.LockToken = p.String("lock-token")
	if err := pxClient.CreateSDNDNS(c.Context(), req); err != nil {
		return sdnWriteError(err)
	}
	// Name and type only: req.Key is a credential.
	details, _ := json.Marshal(map[string]string{"dns": req.DNS, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_dns", req.DNS, "sdn_dns_created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNDNS handles PUT /api/v1/clusters/:cluster_id/sdn/dns/:dns.
func (h *NetworkHandler) UpdateSDNDNS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	dns := p.String("dns")
	req := sdnDNSSettingsFromParams(p)
	clears, err := sdnDeletes(p, nil)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	before := readBefore(c.Context(), pxClient)(proxmox.ObjectSDN("dns", dns))
	req.Delete = sdnKeepDeletes(clears, before)
	req.Digest = p.String("digest")
	req.LockToken = p.String("lock-token")
	if err := pxClient.UpdateSDNDNS(c.Context(), dns, req); err != nil {
		return sdnUpdateError(err)
	}
	details, _ := json.Marshal(auditFields(map[string]any{"dns": dns}, auditSentOf(req), before, pvefield.SDNDNS))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_dns", dns, "sdn_dns_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNDNS handles DELETE /api/v1/clusters/:cluster_id/sdn/dns/:dns.
func (h *NetworkHandler) DeleteSDNDNS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	dns := p.String("dns")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteSDNDNS(c.Context(), dns, p.String("lock-token")); err != nil {
		return sdnWriteError(err)
	}
	details, _ := json.Marshal(map[string]string{"dns": dns})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_dns", dns, "sdn_dns_deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}
