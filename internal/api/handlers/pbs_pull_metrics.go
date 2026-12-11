package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsPullMetricsNeed is the refusal for a PBS older than GET /status/metrics.
const pbsPullMetricsNeed = "PBS's own metrics need Proxmox Backup Server " + proxmox.CapPBSPullMetrics + " or newer."

// GetPBSPullMetrics handles GET /api/v1/pbs-servers/:pbs_id/pull-metrics: the
// metrics PBS sends its metric servers (host and datastores), read live. PBS
// shows the host's to a token holding Sys.Audit on /system/status and each
// datastore's to Datastore.Audit, and an empty list to one holding neither, so
// a role needs view:pbs and view:backup here, as the status it comes with.
func (h *BackupHandler) GetPBSPullMetrics(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "view")
	if err != nil {
		return err
	}
	if err := requirePBSScopePerm(c, scope, "view", "backup"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	history, _ := p.OptBool("history")
	startTime, _ := p.OptInt("start-time")
	points, err := client.GetPullMetrics(ctx, history, startTime)
	if err != nil {
		if pbsCallNotOffered(err) && pbsKnownBelow(ctx, client, proxmox.CapPBSPullMetrics) {
			return fiber.NewError(fiber.StatusNotImplemented, pbsPullMetricsNeed)
		}
		return mapPBSHostError(err, "")
	}
	if points == nil {
		points = []proxmox.PBSMetricPoint{}
	}
	return RespondItems(c, points)
}
