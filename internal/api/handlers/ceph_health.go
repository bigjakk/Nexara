package handlers

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// cephClusterError maps an error of a /cluster/ceph route. Those routes are
// answered by the node behind the API address only, so one without Ceph says
// "binary not installed" though another member runs it: say that, not a bare 502.
func cephClusterError(err error, change string) error {
	if proxmox.IsCephNotInstalled(err) {
		return fiber.NewError(fiber.StatusBadGateway,
			"The node behind the cluster's API address has no Ceph, and Proxmox "+change+" only through it")
	}
	return mapProxmoxError(err)
}

// SetHealthMute handles PUT /api/v1/clusters/:cluster_id/ceph/health-mute/:code.
// Proxmox answers it at once with no task, so it is audited with AuditLog.
func (h *CephHandler) SetHealthMute(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	code := p.String("code")
	mute := p.Bool("value")
	ttl, sticky := p.String("ttl"), p.Bool("sticky")

	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := px.SetCephHealthMute(c.Context(), code, mute, ttl, sticky); err != nil {
		return cephClusterError(err, "mutes health checks")
	}

	action, detail := "health_unmuted", map[string]any{}
	if mute {
		action = "health_muted"
		detail["ttl"], detail["sticky"] = ttl, sticky
	}
	details, _ := json.Marshal(detail)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ceph_health", code, action, details)
	return c.JSON(map[string]any{"status": "applied", "code": code, "muted": mute})
}
