package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetClusterLog handles GET /api/v1/clusters/:cluster_id/log, Proxmox's cluster
// log. Proxmox decides how much of it the token may read.
func (h *VMHandler) GetClusterLog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	maxEntries, _ := p.OptInt("max")
	entries, err := pxClient.GetClusterLog(c.Context(), int(maxEntries))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, entries)
}
