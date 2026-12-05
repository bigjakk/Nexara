package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetZFSPool handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs/:pool_name.
func (h *NodeHandler) GetZFSPool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	detail, err := pxClient.GetZFSPoolDetail(c.Context(), nodeName, p.String("pool_name"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(detail)
}
