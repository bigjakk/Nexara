package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// The server page's administration (Phase 5, group BA): services, logs,
// updates, changelogs and repositories of a PBS server, each a route of
// registry_pbs_admin.go. Every one is gated on the server's host (resource
// pbs, requirePBSHostPerm) and speaks to the one node a PBS has, "localhost".

// pbsServiceVerbs are the words a service task is described and audited with.
var pbsServiceVerbs = map[string]string{
	"start": "Start", "stop": "Stop", "restart": "Restart", "reload": "Reload",
}

// GetPBSServices handles GET /api/v1/pbs-servers/:pbs_id/services: PBS's
// services with their state (Sys.Audit on /system/services).
func (h *BackupHandler) GetPBSServices(c fiber.Ctx, p *apischema.Params) error {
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

	services, err := client.GetServices(ctx)
	if err != nil {
		return mapPBSHostError(err, "services")
	}
	return RespondItems(c, services)
}

// RunPBSService handles POST /api/v1/pbs-servers/:pbs_id/services/:service/:action:
// start, stop, restart or reload one service. PBS runs it as a task
// (srv<action>), which is tracked; the call needs Sys.Modify on
// /system/services/{service}.
func (h *BackupHandler) RunPBSService(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	// The schema's enum is proxmox.PBSServiceCommands, so an action outside
	// the four is a 400 before this runs.
	service, action := p.String("service"), p.String("action")
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	upid, err := client.RunServiceCommand(c.Context(), service, action)
	if err != nil {
		return mapPBSHostError(err, "services-act")
	}
	h.trackPBSTask(c, pbsTaskParams{
		Cluster: scope, PBSID: pbsID, Action: "pbs_service_" + action, UPID: upid,
		Description: pbsServiceVerbs[action] + " service " + service,
		Extra:       map[string]any{"service": service, "resource_name": service},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}
