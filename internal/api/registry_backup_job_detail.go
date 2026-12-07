package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerBackupJobDetailEndpoints declares a backup job's Job Detail.
func registerBackupJobDetailEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup-jobs/:job_id/included-volumes",
		Description: "Read what a backup job covers, live from Proxmox (GET /cluster/backup/{id}/included_volumes), " +
			"as its Job Detail window shows: answers {children}, each a guest (id, name, type qemu, lxc or " +
			"unknown for a guest removed but not purged) with its disks (id, name, included, and Proxmox's " +
			"reason for the choice). Proxmox needs Sys.Audit on / from Nexara's API token and leaves out a " +
			"guest the token may not audit.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		Parameters:  clusterParams(apischema.Properties{"job_id": pveBackupJobIDParam}),
		Handler:     h.GetBackupJobVolumes,
	})
}
