package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSJobEndpoints declares the routes of a PBS server's verify and
// prune jobs beyond their lists and a verify job's run
// (registerBackupEndpoints): a job's configuration, and a prune job's run. Like
// every route under /pbs-servers/:pbs_id each gates through requirePBSPerm.
func registerPBSJobEndpoints(reg *Registry, h *handlers.BackupHandler) {
	jobParams := func(extra apischema.Properties) apischema.Properties {
		return pbsParams(withParams(apischema.Properties{"job_id": pbsJobIDParam}, extra))
	}

	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/verify-jobs",
		Description: "Add a verify job, under PBS's own option names, as PBS's Add Verify Job does; its id is " +
			"job_id, and without one Nexara makes one as PBS's GUI does (v- and 13 characters of a UUID). Answers " +
			"{status: created, id}. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is " +
			"standalone; PBS asks Nexara's token for Datastore.Verify on the job's datastore and namespace, " +
			"here and on a change or removal.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(pbsVerifyJobParams(false)),
		Handler:     h.CreateVerifyJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/verify-jobs/:job_id",
		Description: "Read a verify job live from PBS, as {config, digest}: the job under PBS's own option names, " +
			"and the digest of PBS's configuration file, which a change sends back. Requires view:backup on the " +
			"server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  jobParams(nil),
		Handler:     h.GetVerifyJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/verify-jobs/:job_id",
		Description: "Change a verify job, as PBS's Edit does: only what the body names is sent, delete clears the " +
			"options it names, an empty ns moves the job to the root namespace, and digest, the job read's, makes " +
			"PBS refuse the change (409) when its configuration has changed since; a job PBS no longer holds is " +
			"404. The job's row is written from PBS's read-back, and its audit row (verify_job_updated) names the options the change " +
			"moved. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when " +
			"it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  jobParams(pbsVerifyJobParams(true)),
		Handler:     h.UpdateVerifyJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/verify-jobs/:job_id",
		Description: "Remove a verify job; the snapshots it verified keep their verification. With digest PBS " +
			"refuses (409) when its configuration has changed since that read. A job PBS no longer holds is 404, " +
			"and its row goes. Requires delete:backup on the " +
			"server's cluster, or the instance-wide delete:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  jobParams(apischema.Properties{"digest": pbsDigestParam}),
		Handler:     h.DeleteVerifyJob,
	})

	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/prune-jobs",
		Description: "Add a prune job, under PBS's own option names, as PBS's Add Prune Job does: store and schedule " +
			"are required; its id is job_id, and without one Nexara makes one as PBS's GUI does (s- and 13 " +
			"characters of a UUID). Answers {status: created, id}. Requires delete:backup on the server's cluster, or the " +
			"instance-wide delete:backup when it is standalone, as the job deletes backups; PBS asks Nexara's " +
			"token for Datastore.Modify on the job's datastore and namespace, here and on a change, removal or run.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(pbsPruneJobParams(false)),
		Handler:     h.CreatePruneJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/prune-jobs/:job_id",
		Description: "Read a prune job live from PBS, as {config, digest}: the job under PBS's own option names, " +
			"and the digest of PBS's configuration file, which a change sends back. Requires view:backup on the " +
			"server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  jobParams(nil),
		Handler:     h.GetPruneJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/prune-jobs/:job_id",
		Description: "Change a prune job, as PBS's Edit does: only what the body names is sent, delete clears the " +
			"options it names, an empty ns moves the job to the root namespace, and digest, the job read's, makes " +
			"PBS refuse the change (409) when its configuration has changed since; a job PBS no longer holds is 404. " +
			"Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone, " +
			"as the job deletes backups.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  jobParams(pbsPruneJobParams(true)),
		Handler:     h.UpdatePruneJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/prune-jobs/:job_id",
		Description: "Remove a prune job; it prunes nothing more, and removes no snapshot itself. With digest PBS " +
			"refuses (409) when its configuration has changed since that read. Requires delete:backup on the " +
			"server's cluster, or the instance-wide delete:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  jobParams(apischema.Properties{"digest": pbsDigestParam}),
		Handler:     h.DeletePruneJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/prune-jobs/:job_id/run",
		Description: "Run a prune job now, a disabled one too, as PBS's Run now does: PBS prunes the job's " +
			"datastore and namespace by its keep counts as a background task, whose UPID is answered and " +
			"audited as prune_job_triggered with pbs_upid. Requires " +
			"delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone, as " +
			"it deletes backups.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  jobParams(nil),
		Handler:     h.RunPruneJob,
	})
}

// pbsVerifyJobDeletable are the verify job options a change may clear, as PBS's
// update takes them (src/api2/config/verify.rs DeletableProperty).
var pbsVerifyJobDeletable = []string{
	"ignore-verified", "comment", "schedule", "outdated-after", "ns", "max-depth", "read-threads", "verify-threads",
}

// pbsPruneJobDeletable are the prune job options a change may clear, as PBS's
// update takes them (src/api2/config/prune.rs DeletableProperty).
var pbsPruneJobDeletable = []string{
	"comment", "disable", "ns", "max-depth", "keep-last", "keep-hourly", "keep-daily", "keep-weekly",
	"keep-monthly", "keep-yearly",
}

// pbsJobStoreParam is a job's datastore, DATASTORE_SCHEMA: PROXMOX_SAFE_ID, 3
// to 32 characters.
var pbsJobStoreParam = apischema.Property{
	Type: apischema.String, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(32),
	Typetext: "<datastore>", Description: "The datastore the job works on.",
}

// pbsNewJobIDParam is a new job's id, PBS's id (JOB_ID_SCHEMA: PROXMOX_SAFE_ID,
// 3 to 32 characters), as job_id: the permission gate reads a parameter named
// id as a cluster.
var pbsNewJobIDParam = apischema.Property{
	Type: apischema.String, Optional: true, Pattern: pbsSafeIDPattern,
	MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(32), Typetext: "<job id>",
	Description: "The new job's id, PBS's id. Omitted, Nexara makes one as PBS's GUI does.",
}

// pbsJobCommentParam is SINGLE_LINE_COMMENT_SCHEMA (pbsSingleLineCommentParam).
var pbsJobCommentParam = func() apischema.Property {
	p := pbsSingleLineCommentParam()
	p.Description = "One line of up to 128 characters."
	return p
}()

// pbsJobCommonParams are what PBS's jobs take under one name and bound
// (pbs-api-types): the datastore, required on a new job, the namespace, its
// depth, the schedule and the comment; a new job's id (job_id); a change's
// options to clear and the digest of its read.
func pbsJobCommonParams(change bool, deletable []string) apischema.Properties {
	store := pbsJobStoreParam
	store.Optional = change
	props := apischema.Properties{
		"store":     store,
		"ns":        pbsNamespaceParam(apischema.SourceAuto),
		"max-depth": pbsMaxDepthParam,
		"schedule": {
			Type: apischema.String, Optional: true, Typetext: "<calendar-event>",
			Description: "When PBS runs the job, as a calendar event, e.g. \"daily\".",
		},
		"comment": pbsJobCommentParam,
	}
	if !change {
		props["job_id"] = pbsNewJobIDParam
		return props
	}
	props["delete"] = apischema.Property{
		Type: apischema.Array, Optional: true,
		Items:       &apischema.Property{Type: apischema.String, Enum: slices.Clone(deletable)},
		MaxLength:   apischema.Ptr(len(deletable)),
		Typetext:    "<option>[,<option>...]",
		Description: "Options to clear: " + strings.Join(deletable, ", ") + ".",
	}
	props["digest"] = pbsDigestParam
	return props
}

// pbsVerifyJobParams are a verify job's options, under PBS's own names and
// bounds (pbs-api-types VerificationJobConfig), so a job read can be sent back
// as it was. PBS judges the calendar event itself.
func pbsVerifyJobParams(change bool) apischema.Properties {
	return withParams(pbsJobCommonParams(change, pbsVerifyJobDeletable), apischema.Properties{
		"ignore-verified": {
			Type: apischema.Boolean, Optional: true,
			Description: "Skip snapshots already verified, unless their verification is older than outdated-after. " +
				"PBS's default is on.",
		},
		"outdated-after": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Typetext: "<days>",
			Description: "Days after which a verification is outdated and verified again (0 is deprecated).",
		},
		"read-threads": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(32.0),
			Typetext:    "<1-32>",
			Description: "Threads reading chunks (PBS 4.0.20). Omitted, the datastore's default-verification-readers, or 1.",
		},
		"verify-threads": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(32.0),
			Typetext:    "<1-32>",
			Description: "Threads verifying chunks (PBS 4.0.20). Omitted, the datastore's default-verification-workers, or 4.",
		},
	})
}

// pbsPruneJobParams are a prune job's options, under PBS's own names and bounds
// (pbs-api-types PruneJobConfig): a new job's schedule is required, as PBS
// requires it, and each keep count is at least 1.
func pbsPruneJobParams(change bool) apischema.Properties {
	props := withParams(pbsJobCommonParams(change, pbsPruneJobDeletable), apischema.Properties{
		"disable": {
			Type: apischema.Boolean, Optional: true,
			Description: "Disable the job: it then prunes only when run now. PBS's default is off.",
		},
	})
	schedule := props["schedule"]
	schedule.Optional = change
	props["schedule"] = schedule
	for _, keep := range []string{"last", "hourly", "daily", "weekly", "monthly", "yearly"} {
		props["keep-"+keep] = apischema.Property{
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Typetext: "<count>",
			Description: "How many of the " + keep + " backups to keep.",
		}
	}
	return props
}
