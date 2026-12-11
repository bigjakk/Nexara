package handlers

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// A guest's own firewall options and the refs its rules may name, on the
// /vms/:vm_id/firewall tree its rules use (:vm_id the Proxmox VMID): the vms
// row gives the node and the kind, through resolveGuest.

// guestFirewallOptionsStaleMessage is the 409 an options write answers when
// the guest's options changed since the digest it carried was read.
const guestFirewallOptionsStaleMessage = "This guest's firewall options changed since they were loaded, so " +
	"nothing was changed. Reload them and try again."

// GetGuestFirewallOptions handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/options.
func (h *NetworkHandler) GetGuestFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmid := int(p.Int("vm_id"))
	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetGuestFirewallOptions(c.Context(), nodeName, guestType, vmid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(opts)
}

// SetGuestFirewallOptions handles PUT /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/options.
// Each option is sent only when the caller sent it, and delete resets the
// ones it names; the digest, when given, makes options changed since a 409.
func (h *NetworkHandler) SetGuestFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmid := int(p.Int("vm_id"))
	digest, _ := p.OptString("digest")
	req := proxmox.GuestFirewallOptionsUpdate{
		Enable:      optIntPtr(p.OptInt("enable")),
		DHCP:        optIntPtr(p.OptInt("dhcp")),
		NDP:         optIntPtr(p.OptInt("ndp")),
		RAdv:        optIntPtr(p.OptInt("radv")),
		MACFilter:   optIntPtr(p.OptInt("macfilter")),
		IPFilter:    optIntPtr(p.OptInt("ipfilter")),
		PolicyIn:    optStringPtr(p.OptString("policy_in")),
		PolicyOut:   optStringPtr(p.OptString("policy_out")),
		LogLevelIn:  optStringPtr(p.OptString("log_level_in")),
		LogLevelOut: optStringPtr(p.OptString("log_level_out")),
		Delete:      p.Strings("delete"),
		Digest:      digest,
	}
	if err := refuseSentAndDeleted(sentOptionKeys(req), req.Delete); err != nil {
		return err
	}
	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.SetGuestFirewallOptions(c.Context(), nodeName, guestType, vmid, req); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, guestFirewallOptionsStaleMessage, staleDigestPhrases, err)
	}
	details, _ := json.Marshal(guestFirewallOptionsAudit(req, vmid, guestType, nodeName))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_options", fmt.Sprintf("vm/%d", vmid),
		"firewall_options_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// sentOptionKeys names the options an update gives a value, as a set for
// refuseSentAndDeleted: the update's own JSON keys, minus delete and digest.
func sentOptionKeys(req any) map[string]string {
	raw, _ := json.Marshal(req)
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	delete(fields, "delete")
	delete(fields, "digest")
	set := make(map[string]string, len(fields))
	for key := range fields {
		set[key] = ""
	}
	return set
}

// guestFirewallOptionsAudit is what an options write set and reset, beside
// the guest it was for, as a guest rule's row names it.
func guestFirewallOptionsAudit(req proxmox.GuestFirewallOptionsUpdate, vmid int, guestType, node string) map[string]any {
	set := map[string]any{}
	for key, v := range map[string]*int{
		"enable": req.Enable, "dhcp": req.DHCP, "ndp": req.NDP, "radv": req.RAdv,
		"macfilter": req.MACFilter, "ipfilter": req.IPFilter,
	} {
		if v != nil {
			set[key] = *v
		}
	}
	for key, v := range map[string]*string{
		"policy_in": req.PolicyIn, "policy_out": req.PolicyOut,
		"log_level_in": req.LogLevelIn, "log_level_out": req.LogLevelOut,
	} {
		if v != nil {
			set[key] = *v
		}
	}
	details := map[string]any{"vmid": vmid, "guest_type": guestType, "node": node, "set": set}
	if len(req.Delete) > 0 {
		cleared := slices.Clone(req.Delete)
		slices.Sort(cleared)
		details["cleared"] = cleared
	}
	return details
}

// ListGuestFirewallRefs handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/refs.
func (h *NetworkHandler) ListGuestFirewallRefs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmid := int(p.Int("vm_id"))
	refType, _ := p.OptString("type")
	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	refs, err := pxClient.GetGuestFirewallRefs(c.Context(), nodeName, guestType, vmid, refType)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, refs)
}

// GetGuestFirewallLog handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/firewall/log.
// The lines are the guest's own, read on the node it runs on.
func (h *NetworkHandler) GetGuestFirewallLog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmid := int(p.Int("vm_id"))
	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	entries, total, err := pxClient.GetGuestFirewallLog(c.Context(), nodeName, guestType, vmid, firewallLogQuery(p))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondList(c, entries, int64(total))
}
