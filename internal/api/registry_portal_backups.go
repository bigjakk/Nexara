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
		Description: "The cluster's backup-capable storages and which of them staff offer to the portal. " + shape,
		Group:       portalStaffGroup,
		Permissions: clusterCheck("manage", "portal"),
		Parameters:  clusterParams(nil),
		Handler:     h.List,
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
