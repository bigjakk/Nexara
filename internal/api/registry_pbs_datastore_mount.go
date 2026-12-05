package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSDatastoreMountEndpoints declares mounting and unmounting a
// removable datastore (Backup > PBS, the datastore panel).
func registerPBSDatastoreMountEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/mount",
		Description: "Mount a removable datastore's device (PBS 3.2.12), as PBS's Mount does. PBS then runs the " +
			"datastore's run-on-mount sync jobs as a second task. Answers {upid}, the mount task, which Nexara " +
			"records. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it " +
			"is standalone, and delete:backup too when a run-on-mount job of the datastore removes vanished " +
			"snapshots or the jobs cannot be read; PBS asks Nexara's token for Datastore.Modify on the datastore " +
			"and Sys.Modify on /system/disks.",
		Group: "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason +
			"; delete:backup is checked in the handler when a run-on-mount job removes vanished snapshots"},
		Parameters: pbsStoreParams(nil),
		Handler:    h.MountPBSDatastore,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/unmount",
		Description: "Unmount a removable datastore's device (PBS 3.2.12), as PBS's Unmount does: PBS puts the " +
			"datastore in maintenance mode unmount, waits for its running tasks and, with gc-on-unmount, collects " +
			"garbage first. Answers {upid}, the unmount task, which Nexara records. Requires manage:backup on " +
			"the server's cluster, or the instance-wide manage:backup when it is standalone; PBS asks Nexara's " +
			"token for Datastore.Modify on the datastore and Sys.Modify on /system/disks.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.UnmountPBSDatastore,
	})
}
