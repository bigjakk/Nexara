package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsDatastoreKeepKeys are the retention keys a datastore create takes: PBS
// turns them, with prune-schedule, into a prune job (KeepOptions).
var pbsDatastoreKeepKeys = []string{
	"keep-last", "keep-hourly", "keep-daily", "keep-weekly", "keep-monthly", "keep-yearly",
}

// pbsNewDatastoreNameParam is the name of a datastore to create, DATASTORE_SCHEMA:
// a PBS safe id of 3 to 32 characters.
var pbsNewDatastoreNameParam = apischema.Property{
	Type: apischema.String, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(32),
	Typetext: "<name>", Description: "The new datastore's name, 3 to 32 characters.",
}

// pbsDatastoreCreateParams are the body of POST …/datastores, under PBS's own
// names: the datastore's identity and where its data lives, then the options
// the Configuration card edits (pbsDatastoreOptionParams, less delete and
// digest, which belong to a change).
func pbsDatastoreCreateParams() apischema.Properties {
	params := pbsDatastoreOptionParams()
	delete(params, "delete")
	delete(params, "digest")
	params["name"] = pbsNewDatastoreNameParam
	params["path"] = apischema.Property{
		Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(4096), Typetext: "<path>",
		Description: "Where the datastore keeps its data: an absolute path on the server, or, with backing-device, " +
			"a path relative to the device. For an S3 datastore, the local cache.",
	}
	params["backing-device"] = apischema.Property{
		Type: apischema.String, Optional: true, Pattern: `^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`,
		Typetext: "<uuid>", Description: "The UUID of the filesystem partition of a removable datastore (PBS 3.2.12).",
	}
	params["backend"] = optString(256, "type=s3,client=<endpoint>,bucket=<bucket>",
		"An S3 datastore's backend as a property string (PBS 4.0.4); omitted, the datastore is local.")
	params["reuse-datastore"] = apischema.Property{
		Type: apischema.Boolean, Optional: true,
		Description: "Re-use the existing datastore at the path instead of creating one (PBS 3.2.9).",
	}
	params["overwrite-in-use"] = apischema.Property{
		Type: apischema.Boolean, Optional: true,
		Description: "Overwrite the in-use marker of an S3 datastore (PBS 4.0.4).",
	}
	params["prune-schedule"] = apischema.Property{
		Type: apischema.String, Optional: true, Typetext: "<calendar-event>",
		Description: "When PBS prunes the datastore, as a calendar event: PBS makes a prune job of it.",
	}
	for _, key := range pbsDatastoreKeepKeys {
		params[key] = apischema.Property{
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Typetext: "<N>",
			Description: "How many " + key[len("keep-"):] + " snapshots the prune job keeps.",
		}
	}
	return params
}

// registerPBSDatastoreAdminEndpoints declares adding and removing a datastore
// (Backup > PBS, beside the datastore panel). Both change the server's own
// configuration, so they gate through requirePBSHostPerm (resource pbs), as PBS
// itself asks Datastore.Allocate; removing with destroy-data also takes
// delete:backup through requirePBSScopePerm.
func registerPBSDatastoreAdminEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores",
		Description: "Add a datastore to a PBS server, as PBS's Add Datastore does: local (a path), removable " +
			"(backing-device and a relative path, PBS 3.2.12) or S3 (backend, PBS 4.0.4). An S3 bucket PBS " +
			"cannot reach is refused before any task starts. The path must be clean (no . or .. segment), absolute " +
			"or, with a backing device, relative; it cannot be / or inside a system directory (/etc, /usr, /bin, " +
			"/sbin, /lib, /lib64, /root, /boot, /proc, /sys, /dev, /run, /var, /home), and an S3 " +
			"datastore's cache cannot be a top-level directory. Answers {upid}, the create-datastore task, which " +
			"Nexara records. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when " +
			"it is standalone, and delete:backup too with reuse-datastore or overwrite-in-use, which destroy what " +
			"another datastore holds; PBS asks Nexara's token for Datastore.Allocate on /datastore, and for a " +
			"backing-device also Sys.Modify on /system/disks.",
		Group: "Backup",
		Permissions: Permissions{Deferred: pbsHostDeferredReason +
			"; delete:backup is checked in the handler for reuse-datastore or overwrite-in-use"},
		Parameters: pbsParams(pbsDatastoreCreateParams()),
		Handler:    h.CreatePBSDatastore,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/datastores/:store",
		Description: "Remove a datastore's configuration from a PBS server and, with destroy-data, its contents " +
			"(for an S3 datastore the bucket's objects and the local cache). Unless keep-job-configs is set PBS " +
			"also removes the datastore's verify, sync, prune and tape jobs and its permissions; the audit row " +
			"counts what was removed. Answers {upid}, the delete-datastore task, which Nexara records. Requires " +
			"delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone, and " +
			"delete:backup too with destroy-data, and, unless keep-job-configs is set, delete:backup and " +
			"manage:access too, whatever Nexara can see of the datastore's jobs and permissions: PBS removes them " +
			"all, and lists only what its token may audit. PBS asks Nexara's token for Datastore.Allocate on /datastore, " +
			"and for a removable datastore also Sys.Modify on /system/disks.",
		Group: "Backup",
		Permissions: Permissions{Deferred: pbsHostDeferredReason +
			"; delete:backup and manage:access are checked in the handler, unless keep-job-configs is set " +
			"(delete:backup also with destroy-data)"},
		Parameters: pbsStoreParams(apischema.Properties{
			"destroy-data":     optFlag("Delete the datastore's contents as well."),
			"keep-job-configs": optFlag("Keep the datastore's jobs and permissions."),
			"digest":           pbsDigestParam,
		}),
		Handler: h.DeletePBSDatastore,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/s3-refresh",
		Description: "Refresh an S3 datastore's local cache from its bucket (PBS 4.0.4), as PBS's Refresh " +
			"contents from S3 bucket does: the datastore is in maintenance while the task runs. Answers {upid}, " +
			"the task, which Nexara records. Requires manage:backup on the server's cluster, or the " +
			"instance-wide manage:backup when it is standalone; PBS asks Nexara's token for Datastore.Modify on " +
			"the datastore.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.RefreshPBSS3Datastore,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/s3-statistics",
		Description: "Read a datastore's backend type and, for an S3 datastore from PBS 4.1.7, its counters since " +
			"they were last reset: bytes downloaded and uploaded and the GET, POST, PUT, HEAD and DELETE " +
			"requests; s3-statistics is null otherwise. Requires view:backup on the server's cluster, or the " +
			"instance-wide view:backup when it is standalone; PBS asks Nexara's token for Datastore.Audit on " +
			"the datastore.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.GetPBSS3Statistics,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/status",
		Description: "Read a datastore's status live from PBS, as its Summary does: total, used and avail bytes " +
			"(0 where the token may not audit the datastore), the backend type and, from PBS 4.1.7, an S3 " +
			"datastore's counters. With verbose PBS also walks the datastore and answers counts, the groups " +
			"holding snapshots and those snapshots per backup type ct, host, vm and other (a type with none is " +
			"left out), and gc-status, the last garbage collection. Requires view:backup on the server's " +
			"cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for " +
			"Datastore.Audit or Datastore.Backup on the datastore for the sizes. A datastore in offline maintenance " +
			"or S3 refresh maintenance, or being unmounted or deleted, answers 409 datastore_in_maintenance with PBS's own sentence.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(apischema.Properties{
			"verbose": optFlag("Include the per-type counts and the last garbage collection."),
		}),
		Handler: h.GetPBSDatastoreStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/active-operations",
		Description: "Read the read and write operations running on a datastore, which a maintenance mode " +
			"waits on. Requires view:backup on the server's cluster, or the instance-wide view:backup when it " +
			"is standalone; PBS asks Nexara's token for Datastore.Audit on the datastore.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.GetPBSDatastoreActiveOperations,
	})
	registerPBSDatastoreMountEndpoints(reg, h)
}
