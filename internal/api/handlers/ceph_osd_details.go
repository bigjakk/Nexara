package handlers

import (
	"encoding/json"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// CephOSDDeviceTypes is the lv-info `type` vocabulary, Proxmox's own.
var CephOSDDeviceTypes = proxmox.CephOSDDevices

// osdHostCall resolves the OSD and the node that runs it. Proxmox answers
// metadata and lv-info only there ("OSD does not exists on host"), so the
// request cannot go to whichever node answered the tree.
func (h *CephHandler) osdHostCall(c fiber.Ctx, p *apischema.Params) (*osdContext, string, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return nil, "", err
	}
	osdID := int(p.Int("osd_id"))
	octx, err := h.loadOSDContext(c, clusterID, osdID)
	if err != nil {
		return nil, "", err
	}
	node, err := h.daemonNode(c, clusterID, octx.target)
	if err != nil {
		return nil, "", err
	}
	return octx, node, nil
}

// GetOSDMetadata handles GET /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/metadata
func (h *CephHandler) GetOSDMetadata(c fiber.Ctx, p *apischema.Params) error {
	octx, node, err := h.osdHostCall(c, p)
	if err != nil {
		return err
	}
	osdID := octx.target.ID
	out, err := octx.client.GetCephOSDMetadata(c.Context(), node, osdID)
	if err != nil {
		return mapProxmoxError(err)
	}
	if out.Devices == nil {
		out.Devices = []proxmox.CephOSDDevice{}
	}
	return c.JSON(out)
}

// GetOSDLVInfo handles GET /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/lv-info
func (h *CephHandler) GetOSDLVInfo(c fiber.Ctx, p *apischema.Params) error {
	octx, node, err := h.osdHostCall(c, p)
	if err != nil {
		return err
	}
	osdID := octx.target.ID
	device, _ := p.OptString("type")
	out, err := octx.client.GetCephOSDLVInfo(c.Context(), node, osdID, device)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(out)
}

// ScrubOSD handles POST /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/scrub.
// Proxmox runs a mon command and answers null, so there is no task to track.
func (h *CephHandler) ScrubOSD(c fiber.Ctx, p *apischema.Params) error {
	deep, _ := p.OptBool("deep")
	octx, node, err := h.osdHostCall(c, p)
	if err != nil {
		return err
	}
	osdID := octx.target.ID
	if err := octx.client.ScrubCephOSD(c.Context(), node, osdID, deep); err != nil {
		return mapProxmoxError(err)
	}

	action, answer := "osd_scrub", "scrub"
	if deep {
		action, answer = "osd_deep_scrub", "deep-scrub"
	}
	clusterID, _ := parseParamUUID(p.String("cluster_id"))
	details, _ := json.Marshal(map[string]any{
		"osd_id": osdID, "osd": osdDisplayName(octx.target), "host": octx.target.Host, "node": node, "deep": deep,
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ceph_osd", strconv.Itoa(osdID), action, details)

	return c.JSON(osdActionResponse{Status: "applied", OSD: osdDisplayName(octx.target), Action: answer, Node: node})
}
