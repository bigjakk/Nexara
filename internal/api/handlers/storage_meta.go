package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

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

type storageIdentityResponse struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// The registered PBS server whose instance id this storage's is, when the
	// caller may view it; absent otherwise, as for a server that is not registered.
	PBSServerID *uuid.UUID `json:"pbs_server_id,omitempty"`
}

// GetIdentity handles GET /api/v1/clusters/:cluster_id/storage/:storage_id/identity.
func (h *StorageHandler) GetIdentity(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}
	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}
	id, err := pxClient.GetStorageIdentity(c.Context(), node.Name, pool.Storage)
	if err != nil {
		var apiErr *proxmox.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented {
			return fiber.NewError(fiber.StatusNotImplemented,
				"A storage's identity needs Proxmox VE 9.2 or newer, and for a PBS storage Proxmox Backup Server 4.1.10 or newer for its instance id.")
		}
		return mapProxmoxError(err)
	}
	resp := storageIdentityResponse{ID: id.ID, Type: id.Type}
	if id.Type == "pbs" && id.ID != "" {
		servers, err := h.queries.ListPBSServers(c.Context())
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to list PBS servers")
		}
		resp.PBSServerID, err = viewablePBSServerFor(servers, id.ID, func(server db.PbsServer) (bool, error) {
			return pbsServerPerm(c, server, "view")
		})
		if err != nil {
			return err
		}
	}
	return c.JSON(resp)
}

// viewablePBSServerFor is the registered server whose instance id is instanceID
// and which canView allows: nil for none, so a server the caller may not view
// is indistinguishable from one that is not registered.
func viewablePBSServerFor(servers []db.PbsServer, instanceID string, canView func(db.PbsServer) (bool, error)) (*uuid.UUID, error) {
	for _, server := range servers {
		if server.InstanceID != instanceID {
			continue
		}
		ok, err := canView(server)
		if err != nil {
			return nil, err
		}
		if ok {
			id := server.ID
			return &id, nil
		}
	}
	return nil, nil
}
