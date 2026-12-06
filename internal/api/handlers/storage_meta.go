package handlers

import "github.com/gofiber/fiber/v3"
import "github.com/bigjakk/nexara/internal/api/apischema"

// GetStorageRRD handles GET /api/v1/clusters/:cluster_id/storage/:storage_id/rrddata.
func (h *StorageHandler) GetStorageRRD(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}
	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}
	timeframe, cf := rrdQuery(p)
	steps, err := pxClient.GetStorageRRDData(c.Context(), node.Name, pool.Storage, timeframe, cf)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, steps)
}

// GetOCITags handles GET /api/v1/clusters/:cluster_id/storage/:storage_id/oci-tags.
// The node of the storage's row runs skopeo against the registry the reference names.
func (h *StorageHandler) GetOCITags(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}
	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}
	tags, err := pxClient.QueryOCIRepoTags(c.Context(), node.Name, p.String("reference"))
	if err != nil {
		return mapTemplateError(err)
	}
	return RespondItems(c, tags)
}
