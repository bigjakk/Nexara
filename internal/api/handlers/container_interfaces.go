package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetContainerInterfaces handles GET /api/v1/clusters/:cluster_id/containers/:ct_id/interfaces:
// the live addresses of a running container's interfaces, as Proxmox reads them
// inside it, and none for a stopped one. It reads no configuration, so nothing
// here can carry the env that GetContainerConfig masks.
func (h *ContainerHandler) GetContainerInterfaces(c fiber.Ctx, p *apischema.Params) error {
	clusterID, ctID, err := containerIDs(p)
	if err != nil {
		return err
	}
	ct, node, _, pxClient, err := h.resolveCT(c, clusterID, ctID)
	if err != nil {
		return err
	}
	ifaces, err := pxClient.GetCTInterfaces(c.Context(), node.Name, int(ct.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, ifaces)
}
