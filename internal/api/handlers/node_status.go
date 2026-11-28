package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetNodeStatus handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/status:
// the node's status read live, as Proxmox's Summary reads it. The collector
// stores only the part the node list carries; boot mode, kernel and KSM are not
// stored.
func (h *NodeHandler) GetNodeStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	status, err := pxClient.GetNodeStatus(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(status)
}
