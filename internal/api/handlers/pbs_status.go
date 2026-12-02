package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetPBSNodeRRD handles GET /api/v1/pbs-servers/:pbs_id/rrd: the server's own
// RRD series, as PBS's Server Status charts read them. Both parameters are
// PBS's required ones and are forwarded as given.
func (h *BackupHandler) GetPBSNodeRRD(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()

	entries, err := client.GetNodeRRD(ctx, p.String("timeframe"), p.String("cf"))
	if err != nil {
		return mapPBSHostError(err, "status")
	}
	return RespondItems(c, entries)
}
