package handlers

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The built-in IPAM's address table: what a DHCP zone's VNets handed out. The
// writes go to the IPAM database, not the SDN configuration, so they carry no
// lock-token and no digest and are in effect at once (Proxmox's Ips.pm).

// ListSDNIPAMMappings handles GET /api/v1/clusters/:cluster_id/sdn/ipams/:ipam/status.
func (h *NetworkHandler) ListSDNIPAMMappings(c fiber.Ctx, p *apischema.Params) error {
	pxClient, err := h.sdnReadClient(c, p)
	if err != nil {
		return err
	}
	rows, err := pxClient.GetSDNIPAMMappings(c.Context(), p.String("ipam"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, rows)
}

// sdnIPMappingAudit files one mapping change under its VNet.
func (h *NetworkHandler) sdnIPMappingAudit(c fiber.Ctx, p *apischema.Params, action string, extra map[string]any) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vnet := p.String("vnet")
	details := map[string]any{"vnet": vnet, "ip": p.String("ip"), "mac": p.String("mac")}
	for k, v := range extra {
		details[k] = v
	}
	raw, _ := json.Marshal(details)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "sdn_vnet", vnet, action, raw)
	return nil
}

// CreateSDNIPMapping handles POST /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/ips.
func (h *NetworkHandler) CreateSDNIPMapping(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateSDNIPMapping(c.Context(), p.String("vnet"), p.String("zone"), p.String("ip"), p.String("mac")); err != nil {
		return mapProxmoxError(err)
	}
	if err := h.sdnIPMappingAudit(c, p, "sdn_ip_created", nil); err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateSDNIPMapping handles PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/ips.
func (h *NetworkHandler) UpdateSDNIPMapping(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	req := proxmox.UpdateSDNIPMappingParams{Zone: p.String("zone"), IP: p.String("ip"), MAC: p.String("mac")}
	extra := map[string]any{}
	if vmid, ok := p.OptInt("vmid"); ok {
		req.VMID = int(vmid)
		extra["vmid"] = req.VMID
	}
	if err := pxClient.UpdateSDNIPMapping(c.Context(), p.String("vnet"), req); err != nil {
		return mapProxmoxError(err)
	}
	if err := h.sdnIPMappingAudit(c, p, "sdn_ip_updated", extra); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteSDNIPMapping handles DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/ips.
func (h *NetworkHandler) DeleteSDNIPMapping(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteSDNIPMapping(c.Context(), p.String("vnet"), p.String("zone"), p.String("ip"), p.String("mac")); err != nil {
		return mapProxmoxError(err)
	}
	if err := h.sdnIPMappingAudit(c, p, "sdn_ip_deleted", nil); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"status": "ok"})
}
