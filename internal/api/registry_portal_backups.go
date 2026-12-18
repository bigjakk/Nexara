package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

const portalBackupStoragesPath = clusterScope + "/portal/backup-storages"

// registerPortalBackupEndpoints declares the staff choice of the backup storages the portal offers
// for a cluster's handed-over machines.
func registerPortalBackupEndpoints(reg *Registry, h *handlers.PortalBackupStorageHandler) {
	const shape = "Each entry is {storage, type, shared, chosen}: every storage of the cluster whose content " +
		"includes backup, once, and whether staff offer it to the portal. Nothing shows to a portal user until a " +
		"storage is chosen."
	storageID := apischema.StdOption("storage-id")
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        portalBackupStoragesPath,
		Description: "The cluster's backup-capable storages and which of them staff offer to the portal; it also needs view:storage on the cluster. " + shape,
		Group:       portalStaffGroup,
		Permissions: Permissions{AllOf: []Check{
			{Action: "manage", Resource: "portal", Scope: ScopeCluster},
			{Action: "view", Resource: "storage", Scope: ScopeCluster}, // it shows the storages' names
		}},
		Parameters: clusterParams(nil),
		Handler:    h.List,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   portalBackupStoragesPath,
		Description: "Set the backup storages offered to the portal: the set becomes exactly the names sent, in one " +
			"transaction (an empty list offers none). A name that is not a backup-capable storage of this cluster " +
			"answers 422 invalid_storages naming those names, and nothing changes. A restore overwrites a machine, so " +
			"this also needs manage:backup and delete:vm on the cluster. Audited as portal_backup_storages_update with " +
			"the names added and removed. " + shape,
		Group: portalStaffGroup,
		Permissions: Permissions{AllOf: []Check{
			{Action: "manage", Resource: "portal", Scope: ScopeCluster},
			{Action: "manage", Resource: "backup", Scope: ScopeCluster},
			{Action: "delete", Resource: "vm", Scope: ScopeCluster},
		}},
		Parameters: clusterParams(apischema.Properties{
			"storages": {
				Type: apischema.Array, Typetext: "<storage>[,<storage>…]", MaxLength: apischema.Ptr(64),
				Items:       &storageID,
				Description: "The storage ids to offer; an empty list offers none.",
			},
		}),
		Handler: h.Put,
	})
}

// registerPortalBackupListEndpoint declares the portal's list of a machine's own backups. It answers
// an opaque id, a time, a size and a status: nothing of where a backup lives.
func registerPortalBackupListEndpoint(reg *Registry, h *handlers.PortalBackupHandler, limiter fiber.Handler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id/backups",
		Description: "The machine's own backups that can be offered for a restore, newest first, at most 100: each " +
			"an opaque id, its time, its size in bytes and a status, available or unavailable (its last verification " +
			"failed). Only backups on the storages staff offer, taken after this owner's tenure began and read as " +
			"this machine's own are listed; a backup not read yet is only counted in checking_count. Made from what " +
			"Nexara already holds: no Proxmox call. A machine whose identity is not known answers no backups and unavailable \"ask_provider\". Limited per user (its own bucket). An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.read"},
		Parameters:  apischema.Properties{"machine_id": portalMachineIDParam},
		Handler:     h.List,
		RateLimiter: limiter,
	})
}
