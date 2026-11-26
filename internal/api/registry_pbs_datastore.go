package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSDatastoreEndpoints declares the routes of the Backup page's
// datastore panel. Like every route under /pbs-servers/:pbs_id it gates through
// requirePBSPerm, and it speaks the vocabulary of registry_backup.go and
// registry_pbs_common.go. Its first route, the configuration read, came from
// registerBackupEndpoints unchanged.
func registerPBSDatastoreEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/config",
		Description: "Read a datastore's PBS configuration — its backing path, notification settings and " +
			"tuning. Requires view:backup on the server's cluster, or the instance-wide view:backup when " +
			"it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.GetDatastoreConfig,
	})
}
