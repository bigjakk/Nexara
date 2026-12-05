package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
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
		Description: "Read a datastore's PBS configuration, as PBS gives it — its backing path, notification " +
			"settings and tuning, an S3 datastore's backend, a removable one's backing-device and " +
			"gc-on-unmount, and max-snapshot-time-skew among the rest — with the digest of PBS's configuration file, which a change sends back. Requires " +
			"view:backup on the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.GetDatastoreConfig,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/datastores/:store/config",
		Description: "Change a datastore's options, under PBS's own names, as PBS's Options do: only what the " +
			"body names is sent, delete clears the options it names, and digest, the one the config read " +
			"answered, makes PBS refuse the change (409) when its configuration has changed since. PBS refuses " +
			"an option it does not know and changes nothing. Requires manage:backup on the server's cluster, " +
			"or the instance-wide manage:backup when it is standalone; PBS asks Nexara's token for " +
			"Datastore.Modify on the datastore. The maintenance types PBS sets itself are refused with 400. " +
			"Audited as datastore_options_updated, naming the fields, the gc_schedule and the " +
			"maintenance_type (\"\" once cleared).",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(pbsDatastoreOptionParams()),
		Handler:     h.UpdateDatastoreConfig,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/gc",
		Description: "Read a datastore's garbage collection status, live from PBS, in its own words: the last " +
			"run's task and figures (index and disk bytes, removed and pending bytes and chunks, bad chunks), " +
			"and from PBS 3.2 the schedule, the next run and how the last run ended, each left out when there " +
			"is none; the upid is null before any run, and the deduplication factor is index-data-bytes over " +
			"disk-bytes. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.GetGCStatus,
	})
}

// pbsDatastoreDeletable are the datastore options a change may clear: those
// the Configuration card edits. PBS's delete takes more (the prune keys it
// moved into prune jobs, the S3 thresholds), which Nexara does not edit.
var pbsDatastoreDeletable = []string{
	"comment", "gc-schedule", "verify-new", "notify", "notify-user", "notification-mode", "maintenance-mode",
	"tuning", "gc-on-unmount", "max-snapshot-time-skew", "notification-thresholds", "counter-reset-schedule",
}

// pbsDatastoreOptionParams are the options the Configuration card edits,
// under PBS's own names (pbs-api-types DataStoreConfigUpdater), so a value
// the config read answers can be sent back as it was. PBS judges each one
// itself: the calendar event, the property strings, the user.
func pbsDatastoreOptionParams() apischema.Properties {
	return apischema.Properties{
		// PBS's DataStoreConfig comment (pbs-api-types datastore.rs): lines allowed,
		// no other control character, up to 8192 characters.
		"comment": {
			Type: apischema.String, Optional: true, Typetext: "<string>",
			Pattern: `\A(?:[^\p{Cc}]|\n)*\z`, MaxLength: apischema.Ptr(8192),
			Description: "The datastore's comment, which PBS shows on its Summary: several lines of Markdown " +
				"up to 8192 characters (PBS 4.2.15; an older PBS refuses more than one line of 128). Empty clears it.",
		},
		"gc-schedule": {
			Type: apischema.String, Optional: true, Typetext: "<calendar-event>",
			Description: "When PBS runs garbage collection on the datastore, as a calendar event, e.g. " +
				"\"daily\". Name it in delete to run it only on demand.",
		},
		"verify-new": {
			Type: apischema.Boolean, Optional: true,
			Description: "Verify each new snapshot as soon as its backup completes. Name it in delete to stop.",
		},
		"notification-mode": {
			Type: apischema.String, Optional: true, Enum: []string{"legacy-sendmail", "notification-system"},
			Typetext: "<legacy-sendmail|notification-system>",
			Description: "How PBS tells of the datastore's jobs: notification-system through its notification " +
				"targets and matchers, or legacy-sendmail, mail to notify-user as notify says when. No mode " +
				"is notification-system from PBS 4.0.2 and legacy-sendmail before. PBS 3.2 and later.",
		},
		"notify-user": {
			Type: apischema.String, Optional: true, Typetext: "<userid>",
			Description: "The PBS user legacy-sendmail mails, at the address PBS holds for them; none is root@pam.",
		},
		"notify": {
			Type: apischema.String, Optional: true, Typetext: "[gc=<when>][,prune=<when>][,sync=<when>][,verify=<when>]",
			Description: "When legacy-sendmail mails, for each kind of job: always, error or never. A kind left " +
				"out mails always, a prune job on errors.",
		},
		"maintenance-mode": {
			Type: apischema.String, Optional: true, Typetext: "type=<read-only|offline>[,message=\"<text>\"]",
			Description: "Put the datastore in maintenance: read-only refuses writes, offline every access, " +
				"each with an optional message of up to 64 characters, quoted, its quotes escaped. Name it " +
				"in delete to end the maintenance.",
		},
		"tuning": {
			Type: apischema.String, Optional: true,
			Typetext: "[chunk-order=<none|inode>][,sync-level=<none|file|filesystem>][,...]",
			Description: "PBS's tuning options as a property string: chunk-order, sync-level, from PBS 3.3.7 " +
				"gc-atime-safety-check, gc-atime-cutoff and gc-cache-capacity, from 4.0.22 " +
				"default-verification-readers and -workers. Name it in delete for PBS's defaults.",
		},
		"gc-on-unmount": {
			Type: apischema.Boolean, Optional: true,
			Description: "Collect a removable datastore's garbage before it is unmounted (PBS 4.1.8; PBS " +
				"refuses it for any other datastore). Name it in delete to stop.",
		},
		"max-snapshot-time-skew": {
			Type: apischema.String, Optional: true, Typetext: "<time span>",
			Description: "How far ahead of the server's clock a new snapshot's time may be, e.g. \"5m\", up " +
				"to a day (PBS 4.2.9). Name it in delete for PBS's minute.",
		},
		"notification-thresholds": {
			Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(512),
			Typetext: "[s3-get=<N>][,s3-put=<N>][,s3-post=<N>][,s3-head=<N>][,s3-delete=<N>][,s3-upload=<size>][,s3-download=<size>]",
			Description: "When PBS notifies of an S3 datastore's use: request counts (s3-get, s3-put, s3-post, " +
				"s3-head, s3-delete) and traffic sizes (s3-upload, s3-download, such as \"10 GiB\") that, once " +
				"passed, raise a notification. A property string (PBS 4.1.7). Name it in delete for none.",
		},
		"counter-reset-schedule": {
			Type: apischema.String, Optional: true, Typetext: "<calendar-event>",
			Description: "When PBS resets those counters, as a calendar event, e.g. \"monthly\" (PBS 4.1.7). Name " +
				"it in delete for never.",
		},
		"delete": {
			Type: apischema.Array, Optional: true,
			Items:       &apischema.Property{Type: apischema.String, Enum: slices.Clone(pbsDatastoreDeletable)},
			MaxLength:   apischema.Ptr(len(pbsDatastoreDeletable)),
			Typetext:    "<option>[,<option>...]",
			Description: "Options to clear: " + strings.Join(pbsDatastoreDeletable, ", ") + ".",
		},
		"digest": pbsDigestParam,
	}
}
