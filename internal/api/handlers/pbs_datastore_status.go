package handlers

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// DatastoreInMaintenanceCode is the error slug of a datastore read PBS refuses
// because the datastore is in offline or S3 refresh maintenance, or being unmounted or deleted.
const DatastoreInMaintenanceCode = "datastore_in_maintenance"

// mapPBSDatastoreReadError is mapProxmoxError for a read that opens the
// datastore. MaintenanceMode::check (proxmox-api-types maintenance.rs) refuses
// every operation but a lookup with "offline maintenance mode: <message>", "S3 refresh maintenance mode: <message>",
// "datastore is being unmounted" or "datastore is being deleted"; that is the datastore's state, not a failing
// gateway, so it is 409 with PBS's own sentence.
func mapPBSDatastoreReadError(err error) error {
	mapped := mapProxmoxError(err)
	var fe *fiber.Error
	if !errors.As(mapped, &fe) || fe.Code != fiber.StatusBadGateway {
		return mapped
	}
	text := strings.ToLower(fe.Message)
	refused := false
	for _, marker := range []string{"offline maintenance mode", "datastore is being unmounted",
		"s3 refresh maintenance mode", "datastore is being deleted"} {
		refused = refused || strings.Contains(text, marker)
	}
	if !refused {
		return mapped
	}
	return slugError{slug: DatastoreInMaintenanceCode, err: fiber.NewError(fiber.StatusConflict, fe.Message)}
}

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
		return mapPBSDatastoreReadError(err)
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
