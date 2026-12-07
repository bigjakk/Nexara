package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetBackupJobVolumes handles GET /api/v1/clusters/:cluster_id/backup-jobs/:job_id/included-volumes:
// the guests and disks a job covers, with Proxmox's reason for each, as its Job Detail window shows.
func (h *BackupHandler) GetBackupJobVolumes(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}
	tree, err := client.BackupJobVolumes(c.Context(), p.String("job_id"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(tree)
}
