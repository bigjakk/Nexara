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
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/gc",
		Description: "Read a datastore's garbage collection status, live from PBS, in its own words: the last " +
			"run's task and figures (index and disk bytes, removed and pending bytes and chunks, bad chunks), " +
			"and from PBS 3.2 the schedule, the next run and how the last run ended, each left out when there " +
			"is none. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.GetGCStatus,
	})
}
