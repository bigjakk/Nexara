package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSSyncEndpoints declares the routes of a PBS server's sync jobs
// beyond their collected list and their run (registerBackupEndpoints): a job's
// configuration, and the remotes a job syncs with. Like every route under
// /pbs-servers/:pbs_id each gates through requirePBSPerm.
func registerPBSSyncEndpoints(reg *Registry, h *handlers.BackupHandler) {
	jobID := apischema.Properties{"job_id": pbsJobIDParam}
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/sync-jobs",
		Description: "Create a sync job, as PBS's Add Pull and Add Push do, under PBS's own option names; " +
			"answered with the job's id. Without a remote the job syncs between two datastores of the server. " +
			"PBS makes root@pam the owner of what a job without an owner syncs, which it lets Nexara's token set " +
			"only with Datastore.Modify on the datastore. PBS refuses an option it does not know, and a local " +
			"job from a datastore to itself, in its own words. Requires manage:backup on the server's cluster, " +
			"or the instance-wide manage:backup when it is standalone, and delete:backup there too with " +
			"remove-vanished, whose runs delete the target's backups the source no longer has, and manage:pbs " +
			"there too when it sets active-encryption-key or associated-key; PBS asks " +
			"Nexara's token for " +
			"Datastore.Audit and Datastore.Backup on the datastore and Remote.Read on the remote's datastore " +
			"(a push job: Remote.DatastoreBackup there, and Datastore.Read or Datastore.Backup here), and " +
			"Datastore.Prune (Remote.DatastorePrune) for remove-vanished. Answers {status, id}. Audited as " +
			"sync_job_created, naming the options it set.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(pbsSyncJobParams(true)),
		Handler:     h.CreateSyncJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/sync-jobs/:job_id",
		Description: "Read a sync job's configuration, live from PBS, answered as {\"config\", \"digest\"}: " +
			"config is the job under PBS's own option names, and digest the one a change sends back. Requires " +
			"view:backup on the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(jobID),
		Handler:     h.GetSyncJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/sync-jobs/:job_id",
		Description: "Change a sync job, as PBS's Edit does: only what the body names is sent, delete clears " +
			"the options it names, and digest, the one the read answered, makes PBS refuse the change (409) " +
			"when its configuration has changed since. PBS refuses an option it does not know and changes " +
			"nothing. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when " +
			"it is standalone, and delete:backup there too when the job is left with remove-vanished, set by " +
			"the change or already (read from PBS, else from what Nexara last collected; a job neither tells " +
			"of counts as having it). A job that has encryption keys, before or after the change (or one that cannot " +
			"be read), is changed only with manage:pbs too, unless the change is limited to comment, schedule and " +
			"the rate and burst limits (403 otherwise); a change without a digest is pinned to the read it just " +
			"made. PBS asks Nexara's token for what a create would need, for the job as it " +
			"was and as it will be. Audited as sync_job_updated, naming the fields it changed.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(withParams(jobID, pbsSyncJobParams(false))),
		Handler:     h.UpdateSyncJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/sync-jobs/:job_id",
		Description: "Remove a sync job; what it synced stays. digest, the one the read answered, makes PBS " +
			"refuse (409) when its configuration has changed since. Requires delete:backup on the server's " +
			"cluster, or the instance-wide delete:backup when it is standalone; PBS asks Nexara's token for " +
			"what a change of the job would need. Audited as sync_job_deleted.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(withParams(jobID, apischema.Properties{"digest": pbsDigestParam})),
		Handler:     h.DeleteSyncJob,
	})

	// The remotes, for a job's pickers. A scan makes the PBS sign in to the
	// remote with the remote's own credentials; PBS asks Nexara's token only for
	// Remote.Audit, so view:backup gates them (operator decision 6).
	remote := apischema.Properties{"remote": pbsRemoteParam}
	remoteStore := withParams(remote, apischema.Properties{"store": pbsDatastoreParam})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/remotes",
		Description: "List the server's remotes, the PBS servers its sync jobs pull from and push to, read " +
			"live and never with their passwords: name, host, port, auth-id, fingerprint and comment (and " +
			"use-node-proxy from PBS 4.1.6), of " +
			"those Nexara's token holds Remote.Audit on. Requires view:backup on the server's cluster, or the " +
			"instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListRemotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/remotes/:remote/datastores",
		Description: "List a remote's datastores, which the server reads from the remote itself, signing in " +
			"with the remote's credentials, each as store and comment; a remote it cannot reach answers 502, " +
			"in one fixed sentence. Requires " +
			"view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS " +
			"asks Nexara's token for Remote.Audit on the remote.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(remote),
		Handler:     h.ScanRemoteDatastores,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/remotes/:remote/datastores/:store/namespaces",
		Description: "List the namespaces of a remote's datastore, each {\"ns\"} (empty for the root), read " +
			"from the remote as its datastores are. " +
			"Requires view:backup on the server's cluster, or the instance-wide view:backup when it is " +
			"standalone; PBS asks Nexara's token for Remote.Audit on the remote.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(remoteStore),
		Handler:     h.ScanRemoteNamespaces,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/remotes/:remote/datastores/:store/groups",
		Description: "List the backup groups of one namespace of a remote's datastore, read from the remote as " +
			"its datastores are: backup-type, backup-id, last-backup, backup-count and owner. Requires view:backup on the server's cluster, or the instance-wide view:backup " +
			"when it is standalone; PBS asks Nexara's token for Remote.Audit on the remote.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsParams(withParams(remoteStore, apischema.Properties{
			"ns": described(pbsNamespaceParam(apischema.SourceAuto),
				"The namespace whose groups to list. Empty or omitted is the root namespace."),
		})),
		Handler: h.ScanRemoteGroups,
	})
	registerPBSOneOffSyncEndpoints(reg, h)
}

// pbsSyncJobDeletable are the options a sync job change may clear: PBS's own
// (DeletableProperty, src/api2/config/sync.rs) less sync-direction, which only
// a create sets, as PBS's GUI does. resync-corrupt is not among PBS's: it is set false instead.
var pbsSyncJobDeletable = []string{
	"remote", "owner", "comment", "schedule", "remove-vanished", "group-filter", "rate-in", "burst-in",
	"rate-out", "burst-out", "ns", "remote-ns", "max-depth", "transfer-last", "encrypted-only", "verified-only",
	"run-on-mount", "unmount-on-done", "worker-threads", "active-encryption-key", "associated-key",
}

// described is p with description, its other facets kept.
func described(p apischema.Property, description string) apischema.Property {
	p.Description = description
	return p
}

// pbsSyncJobParams are a sync job's options under PBS's own names and bounds
// (pbs-api-types SyncJobConfig), so a value the read answers can be sent back
// as it was. create declares a new job's: store and remote-store required, its
// id and the direction; a change declares delete and the digest instead. PBS
// judges the rest itself: the calendar event, the byte sizes, the auth id and
// the group filters.
func pbsSyncJobParams(create bool) apischema.Properties {
	flag := func(description string) apischema.Property {
		return apischema.Property{Type: apischema.Boolean, Optional: true, Typetext: "<boolean>",
			Description: description}
	}
	rate := func(description string) apischema.Property {
		return apischema.Property{Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(64),
			Typetext: "<byte size>", Description: description}
	}
	store := described(pbsDatastoreParam, "The datastore the job syncs into (a push job: from).")
	remoteStore := described(pbsDatastoreParam, "The remote's datastore the job syncs from (a push job: into); "+
		"without a remote, another datastore of this server.")
	if !create {
		store, remoteStore = store.AsOptional(), remoteStore.AsOptional()
	}
	props := apischema.Properties{
		"store":        store,
		"remote-store": remoteStore,
		"remote": described(pbsRemoteParam.AsOptional(), "The remote the job syncs with, as the server's "+
			"remotes list names it. Without one the job syncs between two datastores of this server."),
		"ns": described(pbsNamespaceParam(apischema.SourceAuto), "The namespace of store. Empty or omitted is "+
			"the root namespace; on a change, empty moves the job there."),
		"remote-ns": described(pbsNamespaceParam(apischema.SourceAuto), "The namespace of remote-store. Empty or "+
			"omitted is the root namespace; on a change, empty moves the job there."),
		"max-depth": described(pbsMaxDepthParam, "How many namespace levels below ns and remote-ns the job "+
			"syncs, 0 being the namespace alone, at most 7 less the deeper of the two. Omitted, every level."),
		// PBS checks the auth id itself; the bounds only keep it finite.
		"owner": {
			Type: apischema.String, Optional: true, MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(128),
			Typetext: "<user@realm[!token]>",
			Description: "Who owns what the job syncs (a push job: whose access to the datastore it has). " +
				"Omitted, PBS makes it root@pam.",
		},
		"remove-vanished": flag("Remove from the target what the source no longer has. A job left with it " +
			"needs delete:backup too, as its runs delete backups."),
		"group-filter": {
			Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String},
			Typetext: "[exclude:|include:]<type:<vm|ct|host>|group:<type>/<id>|regex:<regex>>",
			Description: "The backup groups the job syncs, one filter per item: those included, less those " +
				"excluded. Omitted, every group.",
		},
		"transfer-last": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Typetext: "<integer>",
			Description: "Sync only the newest this many snapshots of each group. Omitted, all of them.",
		},
		"worker-threads": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(32.0),
			Typetext:    "<1-32>",
			Description: "How many backup groups the job syncs at once (PBS 4.1.8). Omitted, one.",
		},
		"active-encryption-key": {
			Type: apischema.String, Optional: true, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(3),
			MaxLength: apischema.Ptr(32), Typetext: "<key>",
			Description: "The encryption key a push job encrypts with, as the server's encryption keys list names it " +
				"(PBS 4.1.9). A pull job refuses one.",
		},
		"associated-key": {
			Type: apischema.Array, Optional: true,
			Items: &apischema.Property{Type: apischema.String, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(3),
				MaxLength: apischema.Ptr(32)},
			Typetext: "<key>[,<key>...]",
			Description: "Keys the job also knows (a pull job's decryption keys, archived ones included; PBS 4.1.9). " +
				"PBS holds the caller to Sys.Modify on each key.",
		},
		"resync-corrupt": flag("Sync again the snapshots whose verification failed (a pull job's; PBS 3.3)."),
		"encrypted-only": flag("Sync only encrypted snapshots (PBS 3.3.7)."),
		"verified-only":  flag("Sync only verified snapshots (PBS 3.3.7)."),
		"run-on-mount":   flag("Run the job when a removable datastore it syncs with is mounted (PBS 4.0.4)."),
		"unmount-on-done": flag("Unmount that datastore once the job is done; only with run-on-mount " +
			"(PBS 4.0.20)."),
		"rate-in":   rate("The rate limit of what a pull job reads, per second, e.g. \"10 MiB\"."),
		"burst-in":  rate("The burst of what a pull job reads."),
		"rate-out":  rate("The rate limit of what a push job writes, per second."),
		"burst-out": rate("The burst of what a push job writes."),
		"schedule": {
			Type: apischema.String, Optional: true, Typetext: "<calendar-event>",
			Description: "When PBS runs the job, as a calendar event, e.g. \"hourly\". Without one it runs " +
				"only on demand.",
		},
		// SINGLE_LINE_COMMENT_SCHEMA.
		"comment": described(pbsSingleLineCommentParam(),
			"The job's comment: one line of up to 128 characters. Empty clears it."),
	}
	if create {
		// PBS's id, under the name the PVE backup job create gives it: id is
		// the cluster gate's path parameter, which no body may name.
		props["job_id"] = described(pbsJobIDParam.AsOptional(), "The new job's id, PBS's id. Omitted, Nexara "+
			"makes one as PBS's GUI does: s- and the first 13 characters of a UUID.")
		props["sync-direction"] = apischema.Property{
			Type: apischema.String, Optional: true, Enum: []string{"pull", "push"}, Typetext: "<pull|push>",
			Description: "pull, PBS's default, copies from remote-store into store; push from store into " +
				"remote-store on a remote (PBS 3.3). Only a create sets it.",
		}
		return props
	}
	props["delete"] = apischema.Property{
		Type: apischema.Array, Optional: true,
		Items:       &apischema.Property{Type: apischema.String, Enum: slices.Clone(pbsSyncJobDeletable)},
		MaxLength:   apischema.Ptr(len(pbsSyncJobDeletable)),
		Typetext:    "<option>[,<option>...]",
		Description: "Options to clear: " + strings.Join(pbsSyncJobDeletable, ", ") + ".",
	}
	props["digest"] = pbsDigestParam
	return props
}
