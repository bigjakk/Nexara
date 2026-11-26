package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetDatastoreConfig handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/config
func (h *BackupHandler) GetDatastoreConfig(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	store := p.String("store")

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	config, err := client.GetDatastoreConfig(c.Context(), store)
	if err != nil {
		return mapProxmoxError(err)
	}

	return c.JSON(config)
}
