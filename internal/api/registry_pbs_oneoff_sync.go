package api

import (
	"maps"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsOneOffParams are a one-off pull's or push's options: a sync job's, under
// PBS's names, less what only a job has (id, direction, owner, schedule,
// comment, the mount triggers, the job's key options), with the key option the
// direction takes. A push names its remote, and a pull's resync-corrupt is
// not a push's (proxmox-backup src/api2/pull.rs and push.rs).
func pbsOneOffParams(push bool) apischema.Properties {
	params := maps.Clone(pbsSyncJobParams(true))
	for _, key := range []string{"job_id", "sync-direction", "store", "owner", "schedule", "comment", "run-on-mount",
		"unmount-on-done"} {
		delete(params, key)
	}
	// The job's key options, under the one-off's names.
	active, associated := params["active-encryption-key"], params["associated-key"]
	delete(params, "active-encryption-key")
	delete(params, "associated-key")
	if push {
		delete(params, "resync-corrupt")
		remote := params["remote"]
		remote.Optional = false
		remote.Description = "The remote to push to, as the server's remotes list names it."
		params["remote"] = remote
		active.Description = "The encryption key to encrypt with, as the server's encryption keys list names it " +
			"(PBS 4.1.9). Needs manage:pbs."
		params["encryption-key"] = active
		return params
	}
	associated.Typetext = "<key>[]"
	associated.Description = "Keys to decrypt with, archived ones included (PBS 4.1.9). Needs manage:pbs."
	params["decryption-keys"] = associated
	return params
}

// registerPBSOneOffSyncEndpoints declares the one-off pull and push, which
// registerPBSSyncEndpoints calls: PBS's GUI has no button for them, its CLI does.
func registerPBSOneOffSyncEndpoints(reg *Registry, h *handlers.BackupHandler) {
	const gate = "Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is " +
		"standalone, delete:backup there too with remove-vanished (PBS then deletes what the source no longer has), " +
		"and manage:pbs there too when it names an encryption key (PBS asks Nexara's token for Sys.Modify on " +
		"/system/encryption-keys/{id}). PBS asks Nexara's token for "
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/pull",
		Description: "Pull into a datastore once, as PBS's pull does, from a remote's datastore (remote-store; " +
			"without remote, another datastore of this server), with a sync job's options and no job: a PBS " +
			"task, answered as {\"upid\"} and audited as datastore_pull_started. PBS refuses what its own " +
			"rules refuse, such as a local pull from the datastore to itself, in its own words. " + gate +
			"Datastore.Backup here (a local pull: Datastore.Backup on the source datastore too) and Remote.Read on the " +
			"remote's datastore, and Datastore.Prune here with remove-vanished.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(pbsOneOffParams(false)),
		Handler:     h.PullDatastore,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/push",
		Description: "Push a datastore to a remote's datastore once (PBS 3.3; an older server answers 501), " +
			"with a sync job's options and no job: a PBS task, answered as {\"upid\"} and audited as " +
			"datastore_push_started. " + gate +
			"Datastore.Read or Datastore.Backup on the source datastore and Remote.DatastoreBackup on the remote's, " +
			"and Remote.DatastorePrune there with remove-vanished.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(pbsOneOffParams(true)),
		Handler:     h.PushDatastore,
	})
}
