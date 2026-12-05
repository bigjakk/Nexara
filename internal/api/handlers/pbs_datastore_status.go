package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetPBSDatastoreStatus handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/status.
func (h *BackupHandler) GetPBSDatastoreStatus(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	status, err := client.GetDatastoreStatusDetail(ctx, p.String("store"), p.Bool("verbose"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(status)
}

// GetPBSDatastoreActiveOperations handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/active-operations.
func (h *BackupHandler) GetPBSDatastoreActiveOperations(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	ops, err := client.GetDatastoreActiveOperations(ctx, p.String("store"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(ops)
}
