package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// RebootPBSServer handles POST /api/v1/pbs-servers/:pbs_id/reboot.
func (h *BackupHandler) RebootPBSServer(c fiber.Ctx, p *apischema.Params) error {
	return h.powerPBSServer(c, p, proxmox.PBSPowerReboot, "pbs_rebooted")
}

// ShutdownPBSServer handles POST /api/v1/pbs-servers/:pbs_id/shutdown.
func (h *BackupHandler) ShutdownPBSServer(c fiber.Ctx, p *apischema.Params) error {
	return h.powerPBSServer(c, p, proxmox.PBSPowerShutdown, "pbs_shut_down")
}

// powerPBSServer sends PBS's power command. It is not a task (PBS answers null
// at once), so it is audited under the server, not tracked, and only after PBS
// has accepted it.
func (h *BackupHandler) powerPBSServer(c fiber.Ctx, p *apischema.Params, command, action string) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	if err := client.PowerCommand(ctx, command); err != nil {
		return mapPBSHostError(err, "power")
	}
	h.auditPBS(c, scope, pbsID, "", action, nil)
	return c.JSON(fiber.Map{"status": "ok"})
}
