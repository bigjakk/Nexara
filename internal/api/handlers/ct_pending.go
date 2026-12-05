package handlers

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// GetCTPending handles GET /api/v1/clusters/:cluster_id/containers/:ct_id/pending.
func (h *ContainerHandler) GetCTPending(c fiber.Ctx, p *apischema.Params) error {
	clusterID, ctID, err := containerIDs(p)
	if err != nil {
		return err
	}

	ct, node, _, pxClient, err := h.resolveCT(c, clusterID, ctID)
	if err != nil {
		return err
	}

	rows, err := pxClient.GetGuestPending(c.Context(), node.Name, "lxc", int(ct.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}

	canEnv, err := mayReadContainerEnv(c, clusterID)
	if err != nil {
		return err
	}
	if !canEnv {
		maskCTPendingEnv(rows)
	}
	return RespondItems(c, rows)
}

// maskCTPendingEnv hides a container's environment from a caller who may not
// read it: the value, the queued value, and whether a removal is queued. A
// change of any kind to an env key reads as a queued masked value, so the row
// says that something is queued and nothing about what.
func maskCTPendingEnv(rows []proxmox.GuestPendingEntry) {
	masked := proxmox.FlexString(maskedConfigValue)
	for i := range rows {
		row := &rows[i]
		if row.Key != "env" && !strings.HasPrefix(row.Key, "lxc.environment") {
			continue
		}
		if row.Value != nil {
			row.Value = &masked
		}
		if row.Pending != nil || row.Delete != 0 {
			row.Pending = &masked
		}
		row.Delete = 0
	}
}
