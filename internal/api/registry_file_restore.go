package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// filepathMaxLen and filepathPattern bound a file restore path: "/" or base64, as the
// list answers it. Proxmox sets no bound, but a path rides in a ticket and an audit row.
const (
	filepathMaxLen  = 4096
	filepathPattern = `^(/|[A-Za-z0-9+/]+={0,2})$`
)

// registerFileRestoreEndpoints declares the file restore of a PBS backup through
// Proxmox VE (pve-storage's file-restore routes).
func registerFileRestoreEndpoints(reg *Registry, h *handlers.BackupHandler) {
	filepath := apischema.Property{
		Type:        apischema.String,
		Optional:    true,
		Default:     "/",
		MaxLength:   apischema.Ptr(filepathMaxLen),
		Pattern:     filepathPattern,
		Typetext:    "<base64-path>",
		Description: "The directory to list: / for the top, else an entry's filepath as the previous list answered it (base64).",
	}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup-archives/file-restore",
		Description: "List the files and directories of a Proxmox Backup Server backup that Proxmox VE lists, one " +
			"directory at a time, read live through Proxmox's file restore; answered as {items, total}, each " +
			"{filepath, type, text, leaf, size, mtime}. A VM backup needs Proxmox to start a restore VM, which " +
			"answers 503 until it is ready. Requires manage:backup on the cluster, and view on the backup's guest " +
			"kind (vm or container; both for a backup of no known kind).",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters: clusterParams(withParams(backupArchiveRefParams(apischema.SourceAuto), apischema.Properties{
			"filepath": filepath,
		})),
		Handler: h.ListArchiveFiles,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/pbs-snapshots/file-restore",
		Description: "List the files and directories of a PBS snapshot, as the archive route does, read through the " +
			"cluster's storage for its server and datastore on target_node. A read Proxmox fails answers 502 " +
			"without Proxmox's own text. Requires manage:backup on the cluster, view on the snapshot's guest kind, " +
			"and view:backup on the PBS server, which answers 404 to a caller who may not view it.",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters: clusterParams(withParams(snapshotIdentityParams(), apischema.Properties{
			"filepath": filepath,
		})),
		Handler: h.ListSnapshotFiles,
	})
}
