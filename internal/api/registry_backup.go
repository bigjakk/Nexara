package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The shared declaration vocabulary this file uses — clusterScope,
// clusterCheck, clusterParams, withParams, emptyOrNodeName, optFlag,
// optString, optCount and requiredNode — lives in registry_vms.go, where the
// first migrated domain defined it. pbsScope, and the Deferred reasoning
// this file inherits, live in registry_pbs.go; pathPrefix is the registry's
// own, in registry.go.

// pbsBackupScope is the per-server prefix the 20 PBS backup routes hang
// off. It is NOT the /pbs-servers/:id prefix registry_pbs.go declares: the
// PBSHandler routes spell the server's id :id, and these have always
// spelled it :pbs_id.
const pbsBackupScope = pbsScope + "/:pbs_id"

// pbsSafeIDPattern is the shape of every caller-supplied PBS object id that
// becomes a SEGMENT of a PBS request path — a datastore name, a sync job id,
// a verify job id.
//
// It exists for the reason the catalogue's pve-object-id does.
// internal/proxmox/pbs_client.go builds those paths by concatenation with
// url.PathEscape, and PathEscape escapes "/" but leaves "." and ".." alone,
// so an un-anchored value reaches PBS as a bare dot segment. PBS itself
// refuses one — its normalize_path rejects any component starting with "."
// (read from upstream source; pbs_client.go has the detail) — but a reverse
// proxy that normalises the path first resolves it upward instead: DELETE
// /admin/datastore/../snapshots onto /admin/snapshots, POST
// /admin/sync/../run onto /admin/run, neither what the caller named. The
// handlers only ever checked that the segment was non-empty, which ".."
// satisfies.
//
// The rule is the catalogue's pbs-safe-id, which is PBS's own
// PROXMOX_SAFE_ID character for character — so nothing PBS would accept is
// refused here and a datastore created outside Nexara cannot become
// unmanageable through it.
var pbsSafeIDPattern = apischema.Rule("pbs-safe-id")

// emptyOrPBSSafeID is pbsSafeIDPattern with the empty string allowed, for
// the two QUERY parameters where "" has always meant "do not filter" —
// ListSnapshots branches on `datastore != ""` and filterPruneJobsByStore on
// `store == ""`.
//
// The catalogue DERIVES it from pbs-safe-id rather than restating it, which
// is what stops the pair from parting company, and keeps the anchor on BOTH
// branches of the alternation: Go's regexp is a substring search, so
// `^$|[A-Za-z0-9_]...$` would match "..foo" from index 2 and let the
// traversal straight back in.
var emptyOrPBSSafeID = apischema.Rule("pbs-safe-id-or-empty")

// pbsDatastoreParam is a PBS datastore name as a PATH parameter.
//
// The 64-character cap is deliberately looser than PBS's own 32: it is here
// to keep a path segment finite, not to re-state a limit PBS enforces and
// may revise, and a name longer than PBS allows cannot exist to be named.
var pbsDatastoreParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     pbsSafeIDPattern,
	MaxLength:   apischema.Ptr(64),
	Typetext:    "<datastore>",
	Description: "PBS datastore name, as GET /pbs-servers/{pbs_id}/datastores reports it.",
}

// pbsTaskStoreFilterParam is pbsDatastoreParam as the task list's optional
// ?store= filter.
var pbsTaskStoreFilterParam = func() apischema.Property {
	p := pbsDatastoreParam
	p.Optional = true
	p.Description = "Only tasks of this datastore."
	return p
}()

// pbsJobIDParam is a PBS sync or verify job id as a PATH parameter. Same
// shape and same reason as pbsDatastoreParam; PBS assigns these ids from
// the same format.
var pbsJobIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     pbsSafeIDPattern,
	MaxLength:   apischema.Ptr(64),
	Typetext:    "<job id>",
	Description: "PBS job id, as the matching job listing reports it.",
}

// pbsTaskUPIDParam is a PBS task id as it arrives in a URL.
//
// It is NOT upidParam (registry_vms.go), and the difference is the anchor.
// A VM task route builds its path out of two caller-supplied halves and the
// client guards BOTH: the route unescapes the value, extractNodeFromUPID
// takes the node out of it, and that node goes through
// proxmox.validateNodeName while the UPID itself goes through
// proxmox.validateTaskUPID — each of which refuses "." and "..", so a
// traversal cannot ride in on either half. That is the whole reason
// upidParam can carry no anchor of its own. The PBS routes address the
// fixed node "localhost", so there is no node half here to carry a guard:
// what the route would build is /nodes/localhost/tasks/../status.
//
// The two claims above about the node half and the UPID guard are about the
// CLIENT rather than this file, and both moved after this declaration was
// written, which is why the anchor stays. validateNodeName
// (internal/proxmox/client.go) began refusing a bare "." only when it was
// changed to delegate to validatePathSegment; before that the node half of a
// VM task route accepted one. And the PBS UPID is now refused at the choke
// point too, by validatePBSTaskUPID (pbs_client.go). What the anchor adds is
// one cheap refusal a layer earlier, on the value as it ARRIVES — the only
// layer that does not depend on the client keeping its guard. (PBS would refuse the ".." path
// too: its REST server's normalize_path rejects any path component that
// starts with "." — validatePBSTaskUPID cites the upstream source — but
// Nexara should not be the layer that sends it.)
//
// The anchor is a leading alphanumeric and nothing more. A UPID starts with
// the literal "UPID" in both the raw form and the percent-encoded form the
// frontend sends (encodeURIComponent never encodes an alphanumeric), so it
// cannot refuse a real value — while a pattern over the REST of the string
// would have to guess which of the two forms arrived, which is exactly why
// upidParam carries none.
var pbsTaskUPIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     `^[A-Za-z0-9]`,
	MinLength:   apischema.Ptr(1),
	MaxLength:   apischema.Ptr(512),
	Typetext:    "<UPID>",
	Description: "PBS task id (UPID), percent-encoded.",
}

// vmidListPattern is vzdump's vmid and exclude list: digits split by commas,
// semicolons or white space.
var vmidListPattern = apischema.Rule("pve-vmid-list")

// pveBackupJobIDParam is a PVE vzdump job id as a PATH parameter.
//
// Same anchor, different server: internal/proxmox/client_backup.go builds
// /cluster/backup/<id> with url.PathEscape — to change or delete the job, and
// to read it back for a run — and the handlers only checked the segment was
// non-empty. PVE assigns these ids itself (a "backup-" prefix and a uuid), so
// the class is far wider than anything PVE produces — it is a traversal
// anchor, not a format. The rule is the catalogue's pve-object-id-colon: a job
// still in vzdump.cron is listed under a "$digest:$counter" id (PVE/VZDump.pm),
// which Proxmox accepts on every job route and the plain rule refuses.
var pveBackupJobIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     apischema.Rule("pve-object-id-colon"),
	MaxLength:   apischema.Ptr(128),
	Typetext:    "<job id>",
	Description: "PVE backup job id, as GET /clusters/{cluster_id}/backup-jobs reports it.",
}

// pbsParams is the one path parameter every per-server backup route carries.
func pbsParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"pbs_id": apischema.StdOption("pbs-id"),
	}, extra)
}

// pbsStoreParams is pbsParams for the nine routes that also name a
// datastore.
func pbsStoreParams(extra apischema.Properties) apischema.Properties {
	return pbsParams(withParams(apischema.Properties{"store": pbsDatastoreParam}, extra))
}

// backupDeferredReason is the Deferred justification the 20 per-server
// routes share.
//
// It is requirePBSPerm (handlers/backup.go) rather than PBSHandler's inline
// version, but it makes the identical split, and pbsDeferredReason
// (registry_pbs.go) describes it for the sibling routes in the same words:
// load the server row, then gate CLUSTER-SCOPED on the cluster it is
// attached to when there is one, and on the instance-wide grant when the
// server is standalone. A permission decided by a DB lookup cannot be
// hoisted into middleware, which runs before any query.
const backupDeferredReason = "the scope depends on a DB lookup: requirePBSPerm loads the PBS server row " +
	"and gates on the cluster it is attached to when there is one, and on the instance-wide grant when " +
	"the server is standalone — the same split PBSHandler makes inline for the /pbs-servers routes"

// restoreDeferredReason is the restore's Deferred justification: the second of
// its two checks is on something only the body names.
const restoreDeferredReason = "two checks, the second on something only the body names: manage:backup on the " +
	"cluster in the path, then view:backup on the PBS server the body's pbs_server_id picks — requirePBSPerm " +
	"loads its row and gates on its cluster, or instance-wide when it is standalone — refused as a 404, so " +
	"a server the caller cannot view looks like one that does not exist. Between the two, from the body " +
	"alone: force also needs delete on the archive's guest kind (delete:vm, delete:container for a ct), " +
	"and start_after_restore execute on it"

// groupRefParams is the (type, id) pair, in its namespace, that names one
// backup group, the snapshots of one guest: snapshotRefParams without the time.
func groupRefParams() apischema.Properties {
	props := snapshotRefParams(apischema.SourceAuto)
	delete(props, "backup_time")
	return props
}

// snapshotRefParams is the (type, id, time) triple that names one PBS
// snapshot, shared by the delete, protect and notes routes.
//
// All three are REQUIRED, which is exactly what each handler enforced:
// `req.BackupType == "" || req.BackupID == "" || req.BackupTime == 0` came
// back as one combined message. A Minimum of 1 on the timestamp is what
// keeps the zero refusal — apischema would otherwise accept an explicit 0 as
// a supplied value.
//
// The two strings carry no format. They reach PBS as QUERY parameters
// (url.Values), never as path segments, so what the schema owes them is a
// length bound rather than an anchor, and PBS owns the vocabulary of backup
// types it accepts.
//
// source is SourceBody on every one of them, and on the DELETE route that is
// load-bearing: ResolveSource infers QUERY for DELETE, while the handler has
// always read these from the body — which is what the delete dialog sends.
//
// ns, the snapshot's namespace, is optional: omitted or empty is the root,
// and PBS is sent it only when it names another (proxmox.setNS).
func snapshotRefParams(source apischema.Source) apischema.Properties {
	return apischema.Properties{
		"ns": pbsNamespaceParam(source),
		"backup_type": {
			Type:        apischema.String,
			Source:      source,
			MinLength:   apischema.Ptr(1),
			MaxLength:   apischema.Ptr(32),
			Typetext:    "<vm|ct|host>",
			Description: "Kind of guest the snapshot holds, as PBS records it.",
		},
		"backup_id": {
			Type:        apischema.String,
			Source:      source,
			MinLength:   apischema.Ptr(1),
			MaxLength:   apischema.Ptr(255),
			Typetext:    "<id>",
			Description: "Backup group id, which for a Proxmox guest is its VMID.",
		},
		"backup_time": {
			Type:   apischema.Integer,
			Source: source,
			// 1 rather than 0: zero was refused outright before the migration,
			// and it is not a snapshot time any PBS ever recorded.
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(99999999999.0),
			Typetext:    "<unix timestamp>",
			Description: "Snapshot time as a Unix timestamp in seconds.",
		},
	}
}

// registerBackupEndpoints declares the 40 routes served by BackupHandler.
//
// The split is the widest of any domain so far, and it is the domain's own
// shape rather than an accident of migration:
//
//	22  Deferred  the /pbs-servers/:pbs_id routes, every one of which gates
//	              through requirePBSPerm — see backupDeferredReason — and
//	              the restore, which checks the PBS server its body names
//	14  Check     the cluster-scoped backup-job, backup, guest-listing and
//	              archive routes, whose cluster is the first parameter of
//	              their path
//	 4  Advisory  the instance-wide listings, which filter through
//	              accessibleClusters instead of gating
//
// None of the Deferred can hoist and none of the Advisory can gate, so eight
// hand-placed calls move into middleware and the rest stay where they are.
// The tally in registry_backup_test.go states that out loud.
//
// refreshLimiter is the archive Refresh's own per-user bucket (each one lists
// every backup storage of the cluster), and configReadLimiter the one bucket of
// the two extractconfig reads; nil in tests not about them.
func registerBackupEndpoints(reg *Registry, h *handlers.BackupHandler, refreshLimiter, configReadLimiter fiber.Handler) {
	// ── PBS datastores ────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores",
		// Deferred renders as the bare word "deferred", so the permission an
		// operator building a role needs is spelled out here. Every route in
		// this group says it the same way.
		Description: "List the datastores a PBS server holds, in PBS's shape: store, comment (the first " +
			"line of its notes), mount-status (mounted or notmounted for a removable datastore, " +
			"nonremovable otherwise; PBS 3.3), maintenance (the maintenance mode as stored, " +
			"type=...[,message=\"...\"], absent for none) and backend-type (filesystem or s3; PBS 4.0). " +
			"Requires view:backup on the server's cluster, or the instance-wide view:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListDatastores,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/status",
		Description: "Read every datastore's usage in one call, as PBS answers it: the sizes, a month of usage " +
			"history, PBS's estimate of when it is full, and the last garbage collection's figures, the " +
			"deduplication and the bad chunks among them. A datastore PBS cannot size (unmounted, offline, " +
			"unreadable) has total, used and avail null, with PBS's error or mount-status. A sized one carries " +
			"what PBS reckons from a month of its RRD: history (usage as used over total, null where there is " +
			"no sample), history-start and history-delta (Unix seconds) and estimated-full-date (Unix seconds; " +
			"0 or a time already past means never; absent with fewer than seven samples), and gc-status, the " +
			"last garbage collection's figures as on .../datastores/{store}/gc, with still-bad the chunks " +
			"still marked bad. From PBS 4.0 each datastore has its backend-type (filesystem or s3). Requires " +
			"view:backup on the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetDatastoreStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/gc",
		Description: "Start garbage collection on a datastore, which reclaims the chunks no snapshot " +
			"references any more. Runs as a background PBS task. Requires manage:backup on the server's " +
			"cluster, or the instance-wide manage:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(nil),
		Handler:     h.TriggerGC,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/datastores/:store/snapshots",
		Description: "Delete one snapshot from a datastore. The snapshot is named in the request BODY, " +
			"not the query string. Requires delete:backup on the server's cluster, or the instance-wide " +
			"delete:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		// SourceBody explicitly: this is a DELETE, and ResolveSource would
		// otherwise infer the query string while the handler reads the body.
		Parameters: pbsStoreParams(snapshotRefParams(apischema.SourceBody)),
		Handler:    h.DeleteSnapshot,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/datastores/:store/snapshots/protect",
		Description: "Set or clear a snapshot's protected flag, which exempts it from pruning and from " +
			"deletion. Requires manage:backup on the server's cluster, or the instance-wide manage:backup " +
			"when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(withParams(snapshotRefParams(apischema.SourceAuto), apischema.Properties{
			// Required, as PBS requires it (admin/datastore.rs set_protection):
			// optional with a false default, a caller that left it out
			// unprotected the snapshot.
			"protected": {
				Type:        apischema.Boolean,
				Typetext:    "<boolean>",
				Description: "true protects the snapshot, false releases it.",
			},
		})),
		Handler: h.ProtectSnapshot,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/snapshots/notes",
		Description: "Read a snapshot's whole free-text note, answered as {\"comment\": \"...\"}. The snapshot " +
			"list carries only the note's first line. Requires view:backup on the server's cluster, or " +
			"the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(snapshotRefParams(apischema.SourceAuto)),
		Handler:     h.GetSnapshotNotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/datastores/:store/snapshots/notes",
		Description: "Replace a snapshot's whole free-text note. Requires manage:backup on the server's " +
			"cluster, or the instance-wide manage:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(withParams(snapshotRefParams(apischema.SourceAuto), apischema.Properties{
			// REQUIRED so a client that forgets it cannot wipe a note by
			// omission; an explicit empty string still clears one. The 4096
			// ceiling is Nexara's own sanity bound: PBS sets no maximum, so a
			// longer note written there opens but cannot be saved back here.
			"comment": {
				Type:        apischema.String,
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "<string>",
				Description: "The whole note to store on the snapshot, every line. Empty clears it.",
			},
		})),
		Handler: h.UpdateSnapshotNotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/datastores/:store/groups/owner",
		Description: "Give a backup group, every snapshot of one guest, to another user or API token. " +
			"PBS adds snapshots to a group only for its owner, or for the owner's user when the owner is " +
			"a token, so a storage that signs in as anyone else fails with \"backup owner check failed\". " +
			"Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it " +
			"is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(withParams(groupRefParams(), apischema.Properties{
			// A floor, not PBS's grammar: PBS checks the auth id itself and
			// refuses one it does not know in its own words. A user name may
			// hold an "@" of its own (an e-mail address on an LDAP realm), so
			// only "some @ some, no white space" is asked for here.
			"owner": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(3),
				MaxLength:   apischema.Ptr(128),
				Pattern:     `^\S+@\S+$`,
				Typetext:    "<user@realm[!token]>",
				Description: "The new owner: a PBS user (user@realm) or API token (user@realm!token).",
			},
		})),
		Handler: h.ChangeBackupGroupOwner,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/prune",
		Description: "Apply a retention policy to ONE backup group of a datastore, optionally as a dry run " +
			"that only reports what it would remove. Every keep-* count is optional and 0 means \"do not " +
			"send this rule\"; with none sent nothing is removed. A dry run requires manage:backup on the " +
			"server's cluster, or the instance-wide manage:backup when it is standalone; a real prune removes " +
			"snapshots and requires delete:backup there instead, as deleting a snapshot does.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(pruneDatastoreParams()),
		Handler:     h.PruneDatastore,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/rrd",
		Description: "Read a datastore's RRD performance series — transfer rate and IOPS. Requires " +
			"view:backup on the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(apischema.Properties{
			// No Enum on either, deliberately, and the contrast with the
			// /metrics timeframe below is the point: THAT one indexes a table
			// Nexara owns, so its vocabulary is ours to close, while these two
			// are PBS's own. They reach it as query parameters rather than path
			// segments (url.QueryEscape), and PBS rejects a value it does not
			// know with a message of its own; a copy here would date on the
			// next PBS release and refuse a timeframe the server in front of
			// the operator accepts.
			//
			// The Defaults are the ones the handler substituted for a missing
			// parameter. An EXPLICIT empty value does not reach them —
			// apischema counts "" as supplied — but it is not a behaviour
			// change either: proxmox.GetDatastoreRRD substitutes the same two
			// for an empty string before building the request.
			"timeframe": {
				Type:        apischema.String,
				Optional:    true,
				Default:     "hour",
				MaxLength:   apischema.Ptr(32),
				Typetext:    "<hour|day|week|month|year>",
				Description: "RRD window to read.",
			},
			"cf": {
				Type:        apischema.String,
				Optional:    true,
				Default:     "AVERAGE",
				MaxLength:   apischema.Ptr(32),
				Typetext:    "<AVERAGE|MAX>",
				Description: "RRD consolidation function.",
			},
		}),
		Handler: h.GetDatastoreRRD,
	})

	// ── Snapshots, jobs and tasks ─────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/snapshots",
		Description: "List the snapshots Nexara has collected for a PBS server, optionally narrowed to " +
			"one datastore, in every namespace. Each carries its ns (empty for the root), verify_state (PBS's " +
			"last verification, ok or failed; empty when never verified, and verified is ok) and crypt_mode " +
			"(none, mixed, sign-only or encrypt, as PBS's Content view sums the snapshot's archives). " +
			"Requires view:backup on the server's cluster, or the instance-wide view:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			// The empty string has always meant "every datastore" — the handler
			// branches on `datastore != ""` — so this carries the anchor pattern
			// with an empty alternative rather than pbsDatastoreParam's, which
			// would 400 a caller who spells "no filter" that way.
			"datastore": {
				Type:        apischema.String,
				Optional:    true,
				Pattern:     emptyOrPBSSafeID,
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<datastore>",
				Description: "Datastore to narrow to. Empty or omitted returns every datastore's snapshots.",
			},
		}),
		Handler: h.ListSnapshots,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/sync-jobs",
		Description: "List the sync jobs Nexara has collected for a PBS server. Each carries config, the " +
			"whole job as PBS answers it under PBS's own key names (ns, remote-ns, owner, remove-vanished, " +
			"group-filter and the rest; {} until a PBS pass has read it), beside last_run_state, " +
			"last_run_endtime (Unix seconds, 0 before a first run), last_run_upid and next_run. Requires " +
			"view:backup on the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListSyncJobs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/sync-jobs/:job_id/run",
		Description: "Run a PBS sync job now. Runs as a background PBS task. Requires manage:backup on " +
			"the server's cluster, or the instance-wide manage:backup when it is standalone, and delete:backup " +
			"there too for a job with remove-vanished, whose run deletes the target's backups the source no " +
			"longer has. Nexara reads the job from PBS, or else from what it last collected; a job neither " +
			"tells of counts as having it.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"job_id": pbsJobIDParam}),
		Handler:     h.RunSyncJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/prune-jobs",
		Description: "List the prune jobs configured on a PBS server, read live rather than from a " +
			"collected table, optionally narrowed to one datastore with ?store=. Retention is reported from " +
			"prune jobs, not from a datastore's own configuration. Requires view:backup on the server's " +
			"cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			// Same empty sentinel as ?datastore= above: filterPruneJobsByStore
			// reads "" as "no filter".
			"store": {
				Type:        apischema.String,
				Optional:    true,
				Pattern:     emptyOrPBSSafeID,
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<datastore>",
				Description: "Datastore to narrow to. Empty or omitted returns every job.",
			},
		}),
		Handler: h.ListPruneJobs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/verify-jobs",
		Description: "List the verify jobs Nexara has collected for a PBS server. Each carries config as " +
			"on the sync jobs (ns, max-depth, ignore-verified, outdated-after and the rest), last_run_state, " +
			"last_run_endtime, last_run_upid and next_run. Requires view:backup on the server's cluster, or " +
			"the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListVerifyJobs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/verify-jobs/:job_id/run",
		Description: "Run a PBS verify job now. Runs as a background PBS task. Requires manage:backup on " +
			"the server's cluster, or the instance-wide manage:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"job_id": pbsJobIDParam}),
		Handler:     h.RunVerifyJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/tasks",
		Description: "List a PBS server's tasks, newest first, filtered and paged on the server. The answer's " +
			"total is PBS's paging contract: the offset plus the rows returned, and one more while the page " +
			"was full, so more rows exist while total is above start plus the items. PBS shows a token only " +
			"its own tasks and the jobs it may run, unless it holds Sys.Audit on /system/tasks. Requires " +
			"view:backup on the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"start": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<integer>",
				Description: "List tasks beginning from this offset.",
			},
			"limit": {
				Type:     apischema.Integer,
				Optional: true,
				// The value the handler substituted for a missing, EMPTY,
				// unparseable or out-of-range ?limit=. The bounds now REFUSE
				// the last three rather than silently substituting this — the
				// same trade the migration and CVE listings made, and for the
				// same reason: a page size the caller did not choose is
				// indistinguishable from one they did, so a paging bug reads as
				// missing data. (Empty is in that list because apischema counts
				// "" as a value the caller supplied, while the handler's
				// `if l := c.Query("limit"); l != ""` did not.)
				Default:     50,
				Minimum:     apischema.Ptr(1.0),
				Maximum:     apischema.Ptr(500.0),
				Typetext:    "<integer>",
				Description: "Maximum tasks to return.",
			},
			"since": {
				Type:        apischema.Integer,
				Optional:    true,
				Typetext:    "<epoch>",
				Description: "Only tasks since this Unix time (seconds).",
			},
			"until": {
				Type:        apischema.Integer,
				Optional:    true,
				Typetext:    "<epoch>",
				Description: "Only tasks until this Unix time (seconds).",
			},
			"typefilter": {
				Type:        apischema.String,
				Optional:    true,
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<string>",
				Description: "Only tasks whose type contains this.",
			},
			"userfilter": {
				Type:        apischema.String,
				Optional:    true,
				MaxLength:   apischema.Ptr(128),
				Typetext:    "<string>",
				Description: "Only tasks whose user contains this.",
			},
			"statusfilter": {
				Type:     apischema.Array,
				Optional: true,
				Items: &apischema.Property{
					Type:     apischema.String,
					Enum:     []string{"ok", "warning", "error", "unknown"},
					Typetext: "<ok|warning|error|unknown>",
				},
				MaxLength:   apischema.Ptr(4),
				Typetext:    "<status>[,<status>…]",
				Description: "Only tasks that ended with any one of these. Send the key once per status.",
			},
			"store": pbsTaskStoreFilterParam,
			"running": {
				Type:        apischema.Boolean,
				Optional:    true,
				Description: "Only running tasks.",
			},
			"errors": {
				Type:        apischema.Boolean,
				Optional:    true,
				Description: "Only tasks that did not end OK: errors, warnings and unknown. From proxmox-backup 4.2.8 running tasks are left out; an older PBS lists them too.",
			},
		}),
		Handler: h.ListTasks,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node-status",
		Description: "Read a PBS server's version, release and repoid and, when its token may see it, its " +
			"CPU, IO delay, memory, swap, root disk, load, uptime, CPU model, kernel, boot mode and " +
			"certificate fingerprint. PBS shows the status only with Sys.Audit on " +
			"/system/status; without it status is null and status_refused is true, and the version is " +
			"still answered. Requires view:backup on the server's cluster, or the instance-wide " +
			"view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetNodeStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/tasks/:upid",
		Description: "Get one PBS task's status. Requires view:backup on the server's cluster, or the " +
			"instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"upid": pbsTaskUPIDParam}),
		Handler:     h.GetTaskStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/tasks/:upid/log",
		Description: "Read one PBS task's log lines and its whole line count, total. With neither start nor " +
			"limit the answer is the log's last 5,000 lines; with either, one page as PBS reads it, each sent " +
			"only when given (PBS reads 50 lines when limit is left out). Requires view:backup on the server's " +
			"cluster, or the instance-wide view:backup when it is standalone. With test_status the answer " +
			"also carries active, whether the task's worker still runs, read with the log: a client following " +
			"a running task stops once it is false, with one request per tick. A realm sync's log (realm-sync, " +
			"a preview's too) lists the directory's users, so it also needs manage:access on the same scope.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"upid": pbsTaskUPIDParam,
			// PBS's START_PARAM_SCHEMA and LIMIT_PARAM_SCHEMA (src/api2/node/tasks.rs).
			"start": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<line>",
				Description: "The line to start at; PBS counts them from 1.",
			},
			"limit": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<lines>",
				Description: "How many lines to read; 0 reads to the end.",
			},
			// PBS's TEST_STATUS_PARAM_SCHEMA, sent on as test-status=1 only when true.
			"test_status": {
				Type:        apischema.Boolean,
				Optional:    true,
				Typetext:    "<boolean>",
				Description: "Also answer active: whether the task's worker still runs.",
			},
		}),
		Handler: h.GetTaskLog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/tasks/:upid/stop",
		Description: "Stop a running PBS task. PBS aborts it without waiting. PBS lets Nexara's token stop " +
			"only its own tasks unless it holds Sys.Modify on /system/tasks, and answers 403 for the rest. " +
			"Audited as task_stopped. Requires manage:backup on the server's cluster, or the instance-wide " +
			"manage:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"upid": pbsTaskUPIDParam}),
		Handler:     h.StopTask,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/metrics",
		Description: "Read the collected per-datastore metrics for a PBS server — the latest sample per " +
			"datastore, or a history window downsampled to a fixed bucket width. Requires view:backup on " +
			"the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"timeframe": {
				Type: apischema.String,
				// Cloned rather than aliased: Property.Enum is only deep-copied
				// on the StdOption path, so sharing the package-level slice would
				// give every Server's schema the same backing array.
				Enum:     slices.Clone(handlers.PBSMetricsTimeframes),
				Optional: true,
				Default:  handlers.PBSMetricsLatestTimeframe,
				Typetext: "<latest|1h|6h|24h|7d>",
				Description: "latest returns the most recent sample per datastore; any other value is a " +
					"history window, each with its own bucket width chosen so the response stays a couple " +
					"of hundred points however long the window is. Unlike the RRD route's timeframe, " +
					"which is PBS's vocabulary, this one indexes a table Nexara owns — so an unrecognised " +
					"value is refused here rather than falling back to a window the caller did not ask for.",
			},
		}),
		Handler: h.GetDatastoreMetrics,
	})

	// ── Cluster-scoped: restore and vzdump jobs ───────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/restore",
		// The permission requirement is stated in the DESCRIPTION because a
		// Deferred route renders as the bare word "deferred".
		Description: "Restore a PBS snapshot onto this cluster as a guest. The archive is addressed " +
			"through the cluster's Proxmox storage for the snapshot's PBS server and datastore, so one " +
			"must be configured in Proxmox first. Requires manage:backup on this cluster and view:backup " +
			"on the PBS server (on the cluster it is attached to, or instance-wide when it is standalone); " +
			"a server the caller cannot view answers 404. start_after_restore also requires execute:vm " +
			"(execute:container for a ct) on this cluster, and so does a force restore over a guest that is " +
			"not stopped, on that guest's kind, since it stops it first. force also requires delete:vm " +
			"(delete:container for a ct) on this cluster, checked from the request before anything is " +
			"looked up, because overwriting a guest replaces it as deleting it would; Proxmox itself would " +
			"accept VM.Backup. live_restore requires execute:vm, and name, memory, cores, sockets and " +
			"unprivileged manage:vm (manage:container for a ct), from the request as well. 409 for a vm onto a VMID kept for a " +
			"portal customer's container. Runs as a background task.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: restoreDeferredReason},
		Parameters:  clusterParams(restoreBackupParams()),
		Handler:     h.RestoreBackup,
		NodesCheckedByHandler: map[string]string{
			"target_node": "checked against the path's cluster after both permission checks, since the permission is Deferred",
		},
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/backup",
		Description: "Run a one-off vzdump backup of a guest, a list of guests, a resource pool or every guest on a node " +
			"(vmid, pool, all and exclude; Proxmox's window offers vmid only). Runs as a background task, unless " +
			"stop leaves nothing to back up: the reply is then a 200 without a task. " +
			"notification-mode on a node older than Proxmox VE 8.1.0, its none on one older than 9.2.27, " +
			"pbs-change-detection-mode on one older than 8.2.4 and fleecing on one older than 8.1.11 are refused " +
			"with a 400 naming the version, before Proxmox is asked. Proxmox needs Sys.Modify on / from the " +
			"cluster's token for bwlimit, ionice and performance, and Datastore.Allocate on the storage for " +
			"prune-backups. A backup that prunes (remove, which Proxmox defaults to on, or a retention keeping " +
			"fewer than all backups) also needs delete:backup, stop needs manage:node, bwlimit, ionice or performance " +
			"need manage:cluster (Proxmox lets only Sys.Modify on / set them), and a mode of stop or suspend, " +
			"or none (vzdump.conf's may be either), needs execute on the guests' kind. The audit entry records protected and both modes, of the notes and recipients only " +
			"that they were set, and of the other options only their names (options).",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters: clusterParams(withParams(vzdumpOptionParams(), apischema.Properties{
			// A STRING rather than an integer, because that is the wire shape
			// this endpoint has always taken and vzdump's own --vmid accepts a
			// comma-separated list.
			"vmid": {
				Type:        apischema.String,
				Optional:    true,
				Pattern:     vmidListPattern,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(512),
				Typetext:    "<vmid>[,<vmid>...]",
				Description: "Proxmox VMID to back up, or a list of them separated by commas, semicolons or spaces. Name one of vmid, all, pool or stop.",
			},
			// The selections Proxmox's Back up now window does not offer; its own
			// 400s (vmid with all) pass through.
			"all": optTristateBool("Back up every guest on the node. Not with vmid."),
			"exclude": func() apischema.Property {
				p := optString(512, "<vmid>[,<vmid>...]", "Guests to skip from an all-guests backup; sending it implies all. Not with pool, where Proxmox ignores it.")
				p.Pattern = vmidListPattern
				return p
			}(),
			"pool": optPoolID("Back up every guest in this resource pool that runs on the node."),
			"stop": optTristateBool("Stop every backup already running on the node first (needs manage:node). Alone, it only " +
				"stops them. Answers 200 without a task when none of the selected guests is on the node."),
			"node":     requiredNode("Node to run the backup on."),
			"storage":  optString(100, "<storage>", "Storage to write the archive to. Omitted lets Proxmox use the node's default."),
			"mode":     optString(32, "<snapshot|suspend|stop>", "vzdump mode. Omitted leaves Proxmox's default."),
			"compress": optString(32, "<0|1|gzip|lzo|zstd>", "Compression for the archive. Omitted leaves Proxmox's default."),
			"remove": optTristateBool("Prune the guest's older backups by the storage's retention policy (or vzdump.conf's) once this one finishes. " +
				"Omitted leaves vzdump's default, which prunes; false keeps them, and Proxmox then refuses the backup " +
				"once the keep limit is reached."),
			// The five below are Proxmox's own options under Proxmox's names
			// (pve-guest-common VZDump/Common.pm), each sent only when given.
			"protected": {
				Type:        apischema.Boolean,
				Optional:    true,
				Requires:    []string{"storage"},
				Typetext:    "<boolean>",
				Description: "Keep the backup from pruning and deletion until it is released. Omitted leaves vzdump.conf's setting.",
			},
			"notes-template": {
				Type:      apischema.String,
				Optional:  true,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(1024),
				Requires:  []string{"storage"},
				Typetext:  "<string>",
				Description: "Notes for the backup; Proxmox fills in {{cluster}}, {{guestname}}, {{node}}, {{uid}} " +
					"(pve-manager 9.2.33 and later; an older node refuses the backup) and {{vmid}}. One line: a line " +
					"break is written \\n and a backslash \\\\.",
			},
			"notification-mode": {
				Type:     apischema.String,
				Optional: true,
				Enum:     []string{"auto", "legacy-sendmail", "notification-system", "none"},
				Typetext: "<auto|legacy-sendmail|notification-system|none>",
				Description: "How Proxmox tells about the backup: notification-system through its notification targets " +
					"and matchers, legacy-sendmail by email to mailto, none not at all, and auto as legacy-sendmail when " +
					"mailto is set and notification-system when it is not.",
			},
			"mailto": optString(512, "<address>[,<address>...]", "Addresses or Proxmox users that legacy-sendmail emails."),
			"pbs-change-detection-mode": {
				Type:        apischema.String,
				Optional:    true,
				Enum:        []string{"legacy", "data", "metadata"},
				Typetext:    "<legacy|data|metadata>",
				Description: "How a container backup to Proxmox Backup Server detects changed files.",
			},
			// Proxmox's options its Back up now window does not offer, beside
			// vzdumpOptionParams, each sent only when given.
			"bwlimit": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<integer> (0 - N)",
				Description: "I/O bandwidth limit in KiB/s; 0 is no limit. Omitted, the node's vzdump.conf applies.",
			},
			"zstd": {
				Type:        apischema.Integer,
				Optional:    true,
				Typetext:    "<integer>",
				Description: "Threads for zstd compression (not on Proxmox Backup Server); 0 uses half the cores.",
			},
			"fleecing": backupJobOption(256, "<property string>",
				"Backup fleecing for a VM, e.g. \"enabled=1,storage=local-lvm\": a storage that must hold disk "+
					"images, on which Nexara's Proxmox token needs Datastore.AllocateSpace. pve-manager 8.1.11 and later."),
			"performance": backupJobOption(128, "<property string>",
				"Performance settings, e.g. \"max-workers=16\" (IO workers for a VM, 1 to 256) or a container's "+
					"pbs-entries-max."),
			"prune-backups": backupJobOption(256, "<property string>",
				"The retention remove prunes by, instead of the storage's, e.g. \"keep-last=3\" or \"keep-all=1\"."),
			"mailnotification": {
				Type:        apischema.String,
				Optional:    true,
				Enum:        []string{"always", "failure"},
				Typetext:    "<always|failure>",
				Description: "When legacy-sendmail emails mailto: always, Proxmox's default, or on failure only.",
			},
		})),
		Handler: h.TriggerBackup,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup/defaults",
		Description: "Read what vzdump on a node would use for a backup to a storage, live from Proxmox " +
			"(GET /nodes/{node}/vzdump/defaults), as Proxmox's Back up now window reads it: storage, mode, " +
			"notification-mode, mailto, notes-template and prune-backups, each only when Proxmox sends it. " +
			"Proxmox needs Datastore.Audit or Datastore.AllocateSpace on the storage from Nexara's API token, " +
			"and sends mailto only with Sys.Audit on the node.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		Parameters: clusterParams(apischema.Properties{
			"node": requiredNode("Node whose vzdump settings to read: the one the backup runs on."),
			"storage": requiredStorage("Storage the backup would write to. Omitted, Proxmox reads the node's " +
				"default storage.").AsOptional(),
		}),
		Handler: h.GetBackupDefaults,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup-jobs",
		Description: "List the cluster's scheduled vzdump backup jobs, read live from Proxmox, each with every " +
			"option Proxmox returns, those its job editor does not show included: exclude-path (an array), " +
			"ionice, lockwait, stopwait, pigz, stdexcludes, protected, remove, quiet, stop, tmpdir, dumpdir and " +
			"script. With vmid, only the " +
			"jobs that cover that guest, enabled or not, by Proxmox's own rule (each job's included_volumes), read " +
			"through each Nexara replica's cache: fresh for two minutes, read again after a job is created, changed " +
			"or deleted through that replica, and while the cluster cannot be read its last answer is served for up " +
			"to 15 minutes.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		Parameters: clusterParams(apischema.Properties{
			"vmid": {Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0),
				Description: "Only the jobs that cover this guest."},
		}),
		Handler: h.ListBackupJobs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/backup-jobs",
		Description: "Create a scheduled vzdump backup job. Nothing is required: the handler has always " +
			"relayed whatever the body named and let Proxmox refuse an unusable combination with a " +
			"message of its own. There is no type: Proxmox takes none, and one sent is refused. Answers " +
			"{status: created, id} with the id the job was created under. Proxmox refuses a token " +
			"without Sys.Modify on / and Datastore.Allocate on the job's storage. A job that prunes (remove, which " +
			"Proxmox defaults to on, or a retention keeping fewer than all backups) also needs delete:backup, " +
			"one with stop needs manage:node, one with bwlimit, ionice or performance manage:cluster (Proxmox lets only " +
			"Sys.Modify on / set them), and one in stop or suspend mode, or with none (vzdump.conf's " +
			"may be either), execute on the guests' kind.",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters:  clusterParams(withParams(backupJobParams(), apischema.Properties{"job_id": backupJobNewIDParam()})),
		Handler:     h.CreateBackupJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/backup-jobs/:job_id",
		Description: "Change a scheduled vzdump backup job. Naming one guest selection clears the " +
			"others, an explicitly empty node or comment clears that property, and delete clears the " +
			"options it names — anything the body leaves out stays as it is. Setting remove or a retention " +
			"keeping fewer than all backups, or clearing either, also needs delete:backup, and so does any change to a " +
			"job that prunes, as it is after the change; stop needs manage:node, setting or clearing bwlimit, ionice " +
			"or performance manage:cluster (Proxmox lets only Sys.Modify on / set them), and stop or suspend mode, " +
			"or none, execute on the guests' kind, as the job is after the change. Proxmox refuses a token " +
			"without Sys.Modify on / and Datastore.Allocate on the job's storage.",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters: clusterParams(withParams(backupJobParams(), apischema.Properties{
			"job_id": pveBackupJobIDParam,
			"delete": backupJobDeleteParam(),
		})),
		Handler: h.UpdateBackupJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   clusterScope + "/backup-jobs/:job_id",
		Description: "Delete a scheduled vzdump backup job. Archives it already produced are left alone. " +
			"Its audit row records what the job was (schedule, storage, node, mode, enabled, the guests it " +
			"backed up), read before the delete, or prior_state_unknown: true; never its comment.",
		Group:       "Backup",
		Permissions: clusterCheck("delete", "backup"),
		Parameters:  clusterParams(apischema.Properties{"job_id": pveBackupJobIDParam}),
		Handler:     h.DeleteBackupJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/backup-jobs/:job_id/run",
		Description: "Run a scheduled vzdump backup job now, outside its schedule, as the Proxmox GUI's " +
			"Run now does: the job's own settings are sent to vzdump on the node the job names, or, when " +
			"it names none, on every node Proxmox reports online. Whether a node starts a background task " +
			"is vzdump's decision: a node holding none of the job's guests usually answers that it has " +
			"nothing to back up, but an all-guests job starts a task there too unless the job has stop " +
			"set, and a VMID list naming a guest that no longer exists starts one on every node, which " +
			"then fails for that guest. Each task started is recorded like any other. Answers 200 with " +
			"tasks (a node and upid per task), skipped (nodes that found nothing to back up), errors (a " +
			"node and message per node where no backup started: not online, or refused), unconfirmed (a " +
			"node and message per node whose answer did not say whether a backup started — check the task " +
			"list before running the job again) and stops_running_backups (the job's stop flag, with which " +
			"vzdump stops any backup already running on every node that answered with a task or with " +
			"nothing to back up, and possibly on a node refused afterwards). Answers 502 " +
			"when no task was confirmed and a node failed or went unconfirmed, and 409 when the job's own " +
			"node is not online, in which case nothing is sent. A job that prunes needs delete:backup, as saving " +
			"it does, one with stop needs manage:node, one with bwlimit, ionice or performance manage:cluster (Proxmox " +
			"lets only Sys.Modify on / set them), and one in stop or suspend mode, or with none, " +
			"execute on the guests' kind.",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters:  clusterParams(apischema.Properties{"job_id": pveBackupJobIDParam}),
		Handler:     h.RunBackupJob,
	})
	// Proxmox lets any user ask (user=all); Nexara asks view:cluster.
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/jobs/schedule-analyze",
		Description: "When a schedule fires next, as Proxmox works it out for its Schedule Simulator " +
			"(GET /cluster/jobs/schedule-analyze): each time as a UNIX timestamp and Proxmox's own UTC " +
			"text. Proxmox lets any user ask; Nexara asks view:cluster. A schedule Proxmox cannot parse is " +
			"its 400.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"schedule": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(128),
				Typetext:    "<calendar event>",
				Description: "The schedule, in Proxmox's calendar-event syntax, e.g. \"mon..fri 02:30\".",
			},
			"starttime": {
				Type:        apischema.Integer,
				Optional:    true,
				Typetext:    "<integer>",
				Description: "UNIX time to count from. Omitted, Proxmox counts from now.",
			},
			"iterations": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(1.0),
				Maximum:     apischema.Ptr(100.0),
				Typetext:    "<integer> (1 - 100)",
				Description: "How many times to list. Omitted, Proxmox lists 10.",
			},
		}),
		Handler: h.AnalyzeSchedule,
	})

	// ── Instance-wide listings ────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "pbs-snapshots",
		Description: "Find every PBS snapshot across every server for one backup id (a guest's VMID). " +
			"Filtered rather than gated: a cluster-bound server's snapshots need view:backup on its " +
			"cluster, and a standalone server's need it instance-wide.",
		Group: "Backup",
		Permissions: Permissions{Advisory: &AdvisoryCheck{
			Check: Check{Action: "view", Resource: "backup", Scope: ScopeCluster},
			Reason: "accessibleClusters(\"view\", \"backup\") builds the filter and the handler applies it " +
				"per PBS server — PermitsCluster for a cluster-bound one, HasGlobal for a standalone one; " +
				"the snapshots span every server, so there is no single cluster a gate could resolve",
		}},
		Parameters: apischema.Properties{
			// Required, matching the handler's own refusal of an empty one. The
			// value is a PBS backup group id, which for a Proxmox guest is its
			// VMID; it is used as a SQL parameter, never as a path segment.
			"backup_id": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(255),
				Typetext:    "<vmid>",
				Description: "Backup group id to look up, which for a Proxmox guest is its VMID.",
			},
		},
		Handler: h.ListSnapshotsByBackupID,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/pbs-snapshots",
		Description: "Find a guest's PBS snapshots by its VMID, keeping only those in a datastore and namespace one " +
			"of this cluster's PBS storages reads, so another cluster's guest with the same VMID is left out " +
			"unless both clusters write to the same datastore and namespace, which PBS cannot tell apart. Reads the " +
			"cluster's storage configuration from Proxmox. When the cluster's storages cannot be read from " +
			"Proxmox it filters by the last storage list it read from that cluster since it started (nothing " +
			"when there is none) and sets storage_unread: true beside items and total; the SPA then offers no " +
			"restore or delete on those rows. Snapshots on a PBS server the caller may not view are " +
			"left out as on /pbs-snapshots.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		Parameters: clusterParams(apischema.Properties{
			"backup_id": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(255),
				Typetext:    "<vmid>",
				Description: "Backup group id to look up, which for a Proxmox guest is its VMID.",
			},
		}),
		Handler: h.ListClusterSnapshotsByBackupID,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/pbs-snapshots/identity",
		Description: "Read the uid of the guest a PBS snapshot is a backup of, from the meta of the configuration " +
			"it holds, read live from Proxmox (vzdump extractconfig) through the cluster's storage for its server " +
			"and datastore on target_node, as a restore there reads it; answered as {\"uid\": \"...\"}, null when " +
			"it has none. Requires view:backup on the cluster, view on the backup's guest kind (vm or container), " +
			"and view:backup on the PBS server, which answers 404 to a caller who may not view it. A read Proxmox " +
			"fails answers 502 without Proxmox's own text. A user may read 20 backup configurations a minute, " +
			"with GET /backup-archives/config.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		RateLimiter: configReadLimiter,
		Parameters:  clusterParams(snapshotIdentityParams()),
		Handler:     h.GetClusterSnapshotIdentity,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "backup-coverage",
		Description: "Report which guests are covered by a backup and which are not, across every " +
			"cluster the caller can see. Filtered rather than gated: view:backup decides which clusters' " +
			"guests appear, and view:veeam — resolved separately — decides where Veeam data may be " +
			"consulted, so a caller holding only the first gets the report as it was before Veeam existed.",
		Group: "Backup",
		Permissions: Permissions{Advisory: &AdvisoryCheck{
			Check: Check{Action: "view", Resource: "backup", Scope: ScopeCluster},
			Reason: "accessibleClusters(\"view\", \"backup\") builds the guest scope and a second " +
				"accessibleClusters(\"view\", \"veeam\") builds the Veeam scope; both are handed to " +
				"backupcoverage.Compute as per-cluster predicates, and the report spans every cluster " +
				"at once so there is none for a gate to resolve",
		}},
		Parameters: apischema.Properties{
			"filter_cluster_id": backupFilterClusterParam,
			"vmid": {
				Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(999999999.0),
				Typetext:    "<vmid>",
				Description: "Report only the guest holding this VMID (on each cluster in scope), as a guest's Backups tab does.",
			},
		},
		Handler: h.GetBackupCoverage,
	})

	// ── Proxmox VE's own backups ──────────────────────────────────────
	// What Proxmox VE lists on each backup storage (NFS, SMB, directory,
	// CephFS, and a PBS storage whose server Nexara does not read), as the
	// collector last listed it.
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup-archives",
		Description: "List one guest's backups that Proxmox VE lists on this cluster's backup storages, newest " +
			"first, as the collector last listed them, together with every listing of the cluster: which storages " +
			"were read, when, which could not be, and whether Nexara's API token may see the backups there.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		Parameters: clusterParams(apischema.Properties{
			"vmid": {
				Type: apischema.Integer, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(999999999.0),
				Typetext:    "<vmid>",
				Description: "The guest whose archives to list, by its VMID.",
			},
		}),
		Handler: h.ListClusterBackupArchives,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "backup-archives",
		Description: "List every backup Proxmox VE lists on the backup storages of the clusters the caller can " +
			"see, newest first, with the name of the guest holding each one's VMID (null when none does).",
		Group: "Backup",
		Permissions: Permissions{Advisory: &AdvisoryCheck{
			Check:  Check{Action: "view", Resource: "backup", Scope: ScopeCluster},
			Reason: backupArchiveScopeReason,
		}},
		Parameters: apischema.Properties{"filter_cluster_id": backupFilterClusterParam},
		Handler:    h.ListBackupArchives,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "backup-storages",
		Description: "List every backup storage listing on the clusters the caller can see (a shared storage " +
			"once per cluster, a local one once per node): whether the last listing worked, what Nexara's API " +
			"token may see there, and how many backups, guests and bytes it holds.",
		Group: "Backup",
		Permissions: Permissions{Advisory: &AdvisoryCheck{
			Check:  Check{Action: "view", Resource: "backup", Scope: ScopeCluster},
			Reason: backupArchiveScopeReason,
		}},
		Parameters: apischema.Properties{"filter_cluster_id": backupFilterClusterParam},
		Handler:    h.ListBackupStorages,
	})

	// ── Acting on Proxmox VE's own backups ────────────────────────────
	// Each names an archive by its volume id and node, and acts only on one
	// the inventory holds, from a storage read at its last listing.
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/backup-archives/restore",
		Description: "Restore a guest from a backup Proxmox VE lists on one of this cluster's backup storages. " +
			"Requires manage:backup on the cluster; force also needs delete:vm (delete:container for a ct), " +
			"start_after_restore execute:vm (execute:container), live_restore execute:vm, and name, memory, cores, " +
			"sockets and unprivileged manage:vm (manage:container). An archive on a node's local storage restores on " +
			"that node only. The archive is read on the node that will restore it before any guest is stopped. " +
			"A bwlimit of 0, or one above the lowest restore limit the cluster configures (on the datacenter or a " +
			"storage), also needs manage:storage, except from Proxmox Backup Server, which Proxmox never limits. 409 for a " +
			"vm onto a VMID kept for a portal customer's container.",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters:  clusterParams(withParams(backupArchiveRefParams(apischema.SourceAuto), backupArchiveRestoreParams())),
		Handler:     h.RestoreBackupArchive,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   clusterScope + "/backup-archives",
		Description: "Delete one backup Proxmox VE lists on one of this cluster's backup storages, named in the " +
			"request BODY, as a task. A protected archive is refused. Requires delete:backup on the cluster.",
		Group:       "Backup",
		Permissions: clusterCheck("delete", "backup"),
		// SourceBody explicitly: this is a DELETE, and ResolveSource would
		// otherwise infer the query string while the handler reads the body.
		Parameters: clusterParams(backupArchiveRefParams(apischema.SourceBody)),
		Handler:    h.DeleteBackupArchive,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup-archives/notes",
		Description: "Read a backup's whole note from Proxmox, answered as {\"notes\": \"...\"}. The backup lists " +
			"carry its first line only. Requires view:backup on the cluster.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		Parameters:  clusterParams(backupArchiveRefParams(apischema.SourceAuto)),
		Handler:     h.GetBackupArchiveNotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup-archives/prune",
		Description: "Preview a prune of one guest's backups on a backup storage: each backup with what the prune " +
			"would do to it (keep, remove, protected, or renamed for one Proxmox will not touch). Requires " +
			"view:backup on the cluster.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		Parameters:  clusterParams(backupPruneParams(apischema.SourceAuto)),
		Handler:     h.PreviewPruneBackups,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   clusterScope + "/backup-archives/prune",
		Description: "Prune one guest's backups on a backup storage, as a task. Proxmox runs the prune again in " +
			"its task, so expect_remove names what the preview marked remove, and the prune is refused (409) when " +
			"a preview run just before it marks others. Requires delete:backup on the cluster.",
		Group:       "Backup",
		Permissions: clusterCheck("delete", "backup"),
		Parameters: clusterParams(withParams(backupPruneParams(apischema.SourceBody), apischema.Properties{
			"expect_remove": {
				Type:      apischema.Array,
				MaxLength: apischema.Ptr(100000),
				Items:     &apischema.Property{Type: apischema.String, MaxLength: apischema.Ptr(512), Typetext: "<volid>"},
				Source:    apischema.SourceBody,
				Typetext:  "<volid>[,<volid>…]",
				Description: "The volids the preview marked remove. The prune goes ahead only when a preview run " +
					"just before it marks exactly these.",
			},
		})),
		Handler: h.PruneBackups,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/backup-archives/config",
		Description: "Read the guest configuration a backup holds, live from Proxmox (vzdump extractconfig), " +
			"answered as {\"config\": \"...\"}. Requires view:backup on the cluster, and view on the backup's " +
			"guest kind (vm or container; both for a backup of no known kind). A cloud-init password reads as " +
			"**********, and so does a container's environment (its env, lxc.environment, .runtime and .hooks " +
			"lines) without manage:container. A user may read 20 backup configurations a minute, with " +
			"GET /pbs-snapshots/identity.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		RateLimiter: configReadLimiter,
		Parameters:  clusterParams(backupArchiveRefParams(apischema.SourceAuto)),
		Handler:     h.GetBackupArchiveConfig,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPut,
		Path:        clusterScope + "/backup-archives/notes",
		Description: "Replace a backup's whole note. Requires manage:backup on the cluster.",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters: clusterParams(withParams(backupArchiveRefParams(apischema.SourceAuto), apischema.Properties{
			// REQUIRED, as on the PBS snapshot's note, so a client that forgets
			// it cannot wipe a note by omission; an explicit empty one clears it.
			"notes": {
				Type:        apischema.String,
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "<string>",
				Description: "The whole note, every line. Empty clears it.",
			},
		})),
		Handler: h.UpdateBackupArchiveNotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/backup-archives/protected",
		Description: "Protect a backup from pruning and deletion, or release it. A storage can limit how many of " +
			"one guest's backups are protected (409 when this one would pass it). Requires manage:backup on the cluster.",
		Group:       "Backup",
		Permissions: clusterCheck("manage", "backup"),
		Parameters: clusterParams(withParams(backupArchiveRefParams(apischema.SourceAuto), apischema.Properties{
			"protected": {
				Type:        apischema.Boolean,
				Typetext:    "<boolean>",
				Description: "true protects the backup, false releases it.",
			},
		})),
		Handler: h.SetBackupArchiveProtected,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/backup-archives/refresh",
		Description: "List this cluster's backup storages now, rather than at the next pass, and wait up to " +
			"45 seconds for it: 200 when the listing is done, 202 while it still runs (it finishes on its own). " +
			"Requires view:backup on the cluster.",
		Group:       "Backup",
		Permissions: clusterCheck("view", "backup"),
		RateLimiter: refreshLimiter,
		Parameters:  clusterParams(nil),
		Handler:     h.RefreshBackupArchives,
	})
}

// backupArchiveRefParams names the backup an action is on: its volume id, and
// its node, empty for a shared storage. The node is a node name, so the
// registry checks it against the cluster in the path.
func backupArchiveRefParams(source apischema.Source) apischema.Properties {
	return apischema.Properties{
		"volid": {
			Type:        apischema.String,
			MinLength:   apischema.Ptr(3),
			MaxLength:   apischema.Ptr(512),
			Source:      source,
			Typetext:    "<volid>",
			Description: "The backup's volume id as Proxmox lists it, storage:backup/<file>.",
		},
		"node": {
			Type:        apischema.String,
			Optional:    true,
			Pattern:     emptyOrNodeName,
			MaxLength:   apischema.Ptr(63),
			Source:      source,
			Typetext:    "<node>",
			Description: "The node whose local storage holds the backup; empty or omitted for a shared storage.",
		},
	}
}

// backupPruneParams names a prune: one guest's backups of its kind on one
// storage Nexara lists, and the counts to keep (none sent: the storage's own
// retention).
func backupPruneParams(source apischema.Source) apischema.Properties {
	storage := requiredStorage("The backup storage to prune, as Nexara lists it.")
	storage.Source = source
	props := apischema.Properties{
		"storage": storage,
		"node": {
			Type:        apischema.String,
			Optional:    true,
			Pattern:     emptyOrNodeName,
			MaxLength:   apischema.Ptr(63),
			Source:      source,
			Typetext:    "<node>",
			Description: "The node whose local storage it is; empty or omitted for a shared storage.",
		},
		"vmid": {
			Type: apischema.Integer, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(999999999.0),
			Source: source, Typetext: "<vmid>", Description: "The guest whose backups to prune.",
		},
		"type": {
			Type: apischema.String, Enum: []string{"qemu", "lxc"}, Source: source, Typetext: "<qemu|lxc>",
			Description: "The guest's kind.",
		},
	}
	for _, k := range []string{"last", "hourly", "daily", "weekly", "monthly", "yearly"} {
		props["keep_"+k] = apischema.Property{
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(100000.0),
			Source: source, Typetext: "<n>",
			Description: "How many of the " + k + " backups to keep (Proxmox's keep-" + k + "). Send none of the " +
				"keep_ counts to use the storage's own retention; send every one 0 to keep everything.",
		}
	}
	return props
}

// snapshotIdentityParams names a PBS snapshot as the restore's body does, and
// the node to read it through.
func snapshotIdentityParams() apischema.Properties {
	pbs := restoreBackupParams()
	return apischema.Properties{
		"pbs_server_id": pbs["pbs_server_id"],
		"datastore":     pbs["datastore"],
		"ns":            pbs["ns"],
		"backup_type":   pbs["backup_type"],
		"backup_id":     pbs["backup_id"],
		"backup_time":   pbs["backup_time"],
		"target_node":   requiredNode("Node to read the snapshot through: the one a restore would run on."),
	}
}

// backupArchiveRestoreParams is the rest of an archive restore's body.
func backupArchiveRestoreParams() apischema.Properties {
	pbs := restoreBackupParams()
	return apischema.Properties{
		// The PBS restore's: the kind decides the permissions before any row is read.
		"backup_type": pbs["backup_type"],
		"target_node": requiredNode(
			"Node to restore onto: the archive's own for a local one. A force restore over an existing guest " +
				"runs on the node that guest lives on, because Proxmox requires it."),
		"vmid":                    pbs["vmid"],
		"target_storage":          pbs["storage"],
		"force":                   pbs["force"],
		"unique":                  pbs["unique"],
		"start_after_restore":     pbs["start_after_restore"],
		"allow_identity_mismatch": pbs["allow_identity_mismatch"],
		"bwlimit":                 pbs["bwlimit"],
		"live_restore":            pbs["live_restore"],
		"unprivileged":            pbs["unprivileged"],
		"name":                    pbs["name"],
		"memory":                  pbs["memory"],
		"cores":                   pbs["cores"],
		"sockets":                 pbs["sockets"],
	}
}

// backupArchiveScopeReason is the Advisory justification for the two listings
// of Proxmox VE's own backups.
const backupArchiveScopeReason = "accessibleClusters(\"view\", \"backup\") builds the scope, applied in SQL " +
	"and again per row; the listing spans every cluster, so there is none for a gate to resolve"

// backupFilterClusterParam narrows a backup listing that spans every cluster to
// one. Not "cluster_id": that name is the gate's, refused for a query parameter
// (registry.go checkPathParams), so it is accepted as an alias, as on
// /guest-snapshots. Empty means every cluster.
var backupFilterClusterParam = apischema.Property{
	Type:      apischema.String,
	Alias:     "cluster_id",
	Optional:  true,
	Pattern:   emptyOrUUID,
	MaxLength: apischema.Ptr(36),
	Typetext:  "<uuid>",
	Description: "Narrow the answer to one cluster; the caller must hold view:backup on it. Empty or omitted " +
		"covers every cluster the caller can see. Also accepted as \"cluster_id\".",
}

// pruneDatastoreParams is the body of POST .../datastores/:store/prune.
//
// The prune is PER GROUP, as PBS's own: its /admin/datastore/{store}/prune
// requires backup-type and backup-id, so both are required here. Every keep-*
// count is optional and 0 means "do not send this rule"; with none sent PBS
// keeps everything.
//
// The ceilings are sanity bounds rather than PBS limits: PBS itself takes
// any non-negative integer, and a keep count in the millions is a typo.
func pruneDatastoreParams() apischema.Properties {
	keep := func(description string) apischema.Property {
		p := optCount(100000, description)
		p.Default = 0
		return p
	}
	return apischema.Properties{
		"ns": pbsNamespaceParam(apischema.SourceAuto),
		"backup_type": {
			Type:        apischema.String,
			MinLength:   apischema.Ptr(1),
			MaxLength:   apischema.Ptr(32),
			Typetext:    "<vm|ct|host>",
			Description: "Kind of guest whose backup group is pruned.",
		},
		"backup_id": {
			Type:        apischema.String,
			MinLength:   apischema.Ptr(1),
			MaxLength:   apischema.Ptr(255),
			Typetext:    "<id>",
			Description: "The backup group to prune, which for a Proxmox guest is its VMID.",
		},
		"dry_run":      optFlag("Report what would be removed without removing anything. A dry run writes no audit row."),
		"keep_last":    keep("Keep this many of the most recent snapshots. 0 does not send the rule."),
		"keep_hourly":  keep("Keep one snapshot per hour for this many hours. 0 does not send the rule."),
		"keep_daily":   keep("Keep one snapshot per day for this many days. 0 does not send the rule."),
		"keep_weekly":  keep("Keep one snapshot per week for this many weeks. 0 does not send the rule."),
		"keep_monthly": keep("Keep one snapshot per month for this many months. 0 does not send the rule."),
		"keep_yearly":  keep("Keep one snapshot per year for this many years. 0 does not send the rule."),
	}
}

// restoreBackupParams is the body of POST /clusters/:cluster_id/restore.
//
// Seven parameters are required: the six the handler's one combined check
// refused — pbs_server_id, backup_type, backup_id, backup_time, target_node and
// vmid — and datastore, which the restore now chooses its storage by (every
// caller already sent it, the dialog from the snapshot it was opened on). The
// two numeric ones carry a Minimum of 1 because the handler refused
// `backup_time == 0` and `vmid <= 0`, which apischema would otherwise accept
// as supplied values.
//
// backup_type carries the Enum the handler enforced at the bottom of the
// function ("backup_type must be 'vm' or 'ct'") — a Nexara vocabulary rather
// than a Proxmox one, since it selects between RestoreVM and RestoreCT, so
// it is ours to close. What the Enum changes is WHEN the refusal happens: a
// value outside it used to be carried past the PBS-server lookup, the
// cluster lookup, the storage listing and the whole force branch before the
// switch at the bottom answered 400. Nothing destructive happened on that
// path — the force branch's own switch has no default, so an unknown type
// stopped no guest — but it is four reads and a Proxmox client for a request
// that was never going to work.
func restoreBackupParams() apischema.Properties {
	// The datastore name has the shape every other datastore parameter has.
	datastore := pbsDatastoreParam
	datastore.Description = "PBS datastore the snapshot lives in. With the PBS server it picks the cluster's " +
		"Proxmox storage the archive is read through."
	restoreNS := pbsNamespaceParam(apischema.SourceAuto)
	restoreNS.Description = "PBS namespace the snapshot lives in, empty or omitted for the root. The storage " +
		"the archive is read through is one with this namespace: a pbs storage reads its own namespace alone."
	bwlimit := apischema.StdOption("bwlimit")
	bwlimit.Description = "I/O limit for the restore in KiB/s; 0 lifts every limit. Omitted, the restore limit of " +
		"the datacenter or the target storage applies. Proxmox applies none to a restore from Proxmox Backup Server. " +
		"From an archive on another storage, 0 or a value above the lowest restore limit the cluster configures " +
		"(on the datacenter or a storage) needs manage:storage."
	// The backup's settings a restore may replace, as Proxmox's Restore window
	// does: each needs manage on the guest's kind (the operator's decision),
	// within Proxmox's minimum and the create routes' maximum.
	override := func(minimum, maximum float64, description string) apischema.Property {
		return apischema.Property{Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(minimum),
			Maximum: apischema.Ptr(maximum), Typetext: "<integer>", Description: description}
	}
	return apischema.Properties{
		"pbs_server_id": {
			Type:        apischema.String,
			Format:      "uuid",
			Typetext:    "<uuid>",
			Description: "Nexara PBS server the snapshot lives on.",
		},
		"backup_type": {
			Type:        apischema.String,
			Enum:        []string{"vm", "ct"},
			Typetext:    "<vm|ct>",
			Description: "Kind of guest to restore, which picks between qmrestore and pct restore.",
		},
		"backup_id": {
			Type:        apischema.String,
			MinLength:   apischema.Ptr(1),
			MaxLength:   apischema.Ptr(255),
			Typetext:    "<id>",
			Description: "Backup group id of the snapshot, which for a Proxmox guest is its VMID.",
		},
		"backup_time": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(99999999999.0),
			Typetext:    "<unix timestamp>",
			Description: "Snapshot time as a Unix timestamp in seconds.",
		},
		"target_node": requiredNode(
			"Node to restore onto. A force restore over an existing guest is redirected to the node that " +
				"guest already lives on, because Proxmox requires it."),
		"vmid": {
			Type: apischema.Integer,
			// 1 rather than Proxmox's own 100: the handler refused `vmid <= 0`
			// and nothing narrower, and tightening it here would refuse a
			// restore onto a low VMID that Proxmox itself accepts.
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(999999999.0),
			Typetext:    "<integer>",
			Description: "VMID to restore the guest as.",
		},
		"datastore": datastore,
		"ns":        restoreNS,
		// A storage id's shape, so that a value Proxmox would refuse is refused
		// before a force restore stops the guest it overwrites; "" has always
		// meant "left out", so it keeps the sentinel rule (emptyOrStorageID).
		"storage": {
			Type:      apischema.String,
			Optional:  true,
			Pattern:   emptyOrStorageID,
			MaxLength: apischema.Ptr(100),
			Typetext:  "<storage>",
			Description: "Storage to restore the disks onto. Required for a container (backup_type ct), since Proxmox " +
				"would otherwise use 'local'; for a VM, empty or omitted lets Proxmox use the archive's own storages.",
		},
		"force": optFlag("Overwrite an existing guest with this VMID. Requires delete:vm (delete:container for a ct) " +
			"on this cluster, whether or not a guest holds the VMID. The guest is stopped first, as a task of its own, " +
			"once the storage the archive is read through has been found."),
		"unique": optFlag("Assign fresh MAC addresses to the restored guest's network devices, and a VM a new " +
			"SMBIOS UUID (qemu-server's restore does both), which is what Veeam matches a guest on."),
		"start_after_restore": optFlag(
			"Start the guest once the restore finishes. Proxmox starts it at the end of the restore task " +
				"(its \"start\" option), which then needs VM.PowerMgmt on the guest as well."),
		"allow_identity_mismatch": optFlag(
			"Overwrite the guest even though the backup is of another guest, by a different uid in its meta: " +
				"Proxmox's allow-identity-mismatch. The guest keeps its own uid. Sent only to a node on pve-manager " +
				"9.2.33 or later; an older one has no such check and does not know the option."),
		"bwlimit": bwlimit,
		"live_restore": optFlag("Start the VM at once and restore its disks in the background (Proxmox's " +
			"live-restore): a VM backup on Proxmox Backup Server only. Needs execute:vm, and takes the place of " +
			"start_after_restore. If anything goes wrong during it, data the VM wrote meanwhile may be lost."),
		"unprivileged": optTristateBool("A container only: true restores it unprivileged, false privileged; " +
			"omitted keeps the backup's. Needs manage:container."),
		// pve-common JSONSchema.pm pve_verify_dns_name: qemu-server's name and
		// pve-container's hostname are both this format.
		"name": {
			Type:      apischema.String,
			Optional:  true,
			Pattern:   `^(([a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?)\.)*([a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?)$`,
			MaxLength: apischema.Ptr(255),
			Typetext:  "<dns name>",
			Description: "A name for the restored guest instead of the backup's: a VM's name, a container's " +
				"hostname. Needs manage:vm (manage:container for a ct).",
		},
		"memory":  override(16, 4194304, "Memory in MiB instead of the backup's. Needs manage:vm (manage:container for a ct)."),
		"cores":   override(1, 1024, "Cores instead of the backup's. Needs manage:vm (manage:container for a ct)."),
		"sockets": override(1, 16, "A VM only: CPU sockets instead of the backup's. Needs manage:vm."),
	}
}

// backupJobParams is the body shared by the vzdump job create and update
// routes.
//
// NOTHING is required on either, which is what both handlers enforced: each
// bound the body and checked nothing, so a PUT carrying one field is a
// partial update and a POST carrying none is a request Proxmox refuses with
// its own message. Making `schedule` or `storage` required here would look
// tidier and would reject a create that has always been Proxmox's to judge.
//
// SEVEN parameters carry no Default, and that is the load-bearing part.
// `enabled`, `all`, `node`, `comment`, `bwlimit`, `zstd` and `repeat-missed`
// are read back with OptInt/OptString so that "the caller never mentioned
// this" stays distinct from "the caller sent zero or empty": clearedProperties()
// unsets node and comment only on an explicit empty, selectionKeys() reads
// all=0 as "not a selection", and a 0 bandwidth limit (unlimited) is a value of
// its own. A Default would not collapse the two — OptInt and OptString report a
// default as not supplied (apischema.Property.Default) — but it would
// document a value an omitted field never gets. What WOULD collapse them,
// disabling jobs and clearing comments on every partial save, is reading any
// of them with a plain accessor (see backupJobRequestFromParams).
//
// The options Proxmox VE's job editor keeps on its Notifications, Retention,
// Note Template and Advanced tabs take Proxmox's own names and bounds
// (POST /cluster/backup), no stricter, and the three property strings stay
// strings, as the datacenter options do: apischema checks no object's keys,
// so Proxmox judges them. Each new string refuses an empty value: delete is
// how it is cleared. The API-only options after them (vzdumpOptionParams,
// protected, remove, stop), which Proxmox's editor does not offer, are cleared
// the same way and carry no Default either. There is no type: Proxmox's
// create_job and update_job take none.
func backupJobParams() apischema.Properties {
	return withParams(vzdumpOptionParams(), apischema.Properties{
		"enabled": {
			Type:     apischema.Integer,
			Optional: true,
			// NO Default — see the doc comment.
			Minimum:     apischema.Ptr(0.0),
			Maximum:     apischema.Ptr(1.0),
			Typetext:    "<integer>",
			Description: "1 enables the job's schedule, 0 disables it. Omitted leaves it as it is.",
		},
		"schedule": optString(256, "<calendar event>", "When the job runs, in Proxmox's calendar-event syntax, e.g. \"mon..fri 02:00\"."),
		"storage":  optString(100, "<storage>", "Storage to write archives to."),
		"node": {
			Type:     apischema.String,
			Optional: true,
			// NO Default, and no node-name format: the EMPTY string means "run
			// on any node" and is what clears the property, which every
			// registered format rejects.
			Pattern:     emptyOrNodeName,
			MaxLength:   apischema.Ptr(63),
			Typetext:    "<name>",
			Description: "Restrict the job to one node. An explicit empty value clears the restriction; omitting it leaves it as it is.",
		},
		"vmid": func() apischema.Property {
			p := optString(512, "<vmid>[,<vmid>...]", "Guests to back up, as a VMID list separated by commas, semicolons or spaces. Selecting this clears the other selections.")
			p.Pattern = vmidListPattern
			return p
		}(),
		"all": {
			Type:     apischema.Integer,
			Optional: true,
			// NO Default — see the doc comment.
			Minimum:     apischema.Ptr(0.0),
			Maximum:     apischema.Ptr(1.0),
			Typetext:    "<integer>",
			Description: "1 backs up every guest. 0 is not a selection at all and leaves the job's current one alone.",
		},
		"exclude": func() apischema.Property {
			p := optString(512, "<vmid>[,<vmid>...]", "Guests to skip from an all-guests job. Sending it implies all=1, which is the one combination Proxmox allows.")
			p.Pattern = vmidListPattern
			return p
		}(),
		"pool":             optPoolID("Back up every guest in this resource pool. Selecting this clears the other selections."),
		"mode":             optString(32, "<snapshot|suspend|stop>", "vzdump mode."),
		"compress":         optString(32, "<0|1|gzip|lzo|zstd>", "Compression for the archives."),
		"mailnotification": optString(32, "<always|failure>", "When Proxmox emails about this job. An empty value is accepted and sends nothing."),
		"mailto":           optString(512, "<address>[,<address>...]", "Addresses Proxmox notifies. No email format: Proxmox owns the list syntax. An empty value is accepted and sends nothing."),
		"comment": {
			Type:     apischema.String,
			Optional: true,
			// NO Default — see the doc comment.
			MaxLength:   apischema.Ptr(512),
			Typetext:    "<string>",
			Description: "Free-text note on the job. An explicit empty value clears it; omitting it leaves it as it is.",
		},
		"notification-mode": {
			Type:     apischema.String,
			Optional: true,
			Enum:     []string{"auto", "legacy-sendmail", "notification-system", "none"},
			Typetext: "<auto|legacy-sendmail|notification-system|none>",
			Description: "How Proxmox tells about the job's runs: notification-system through its notification " +
				"targets and matchers, legacy-sendmail by email to mailto, none not at all, and auto — Proxmox's " +
				"default — as legacy-sendmail when mailto is set and notification-system when it is not. " +
				"Proxmox VE 8.1 and later; none from pve-manager 9.2.27.",
		},
		"notes-template": backupJobOption(1024, "<string>",
			"Notes added to each backup the job makes; Proxmox fills in {{cluster}}, {{guestname}}, {{node}}, "+
				"{{uid}} (pve-manager 9.2.33 and later; an older node fails the job's backups) and {{vmid}}. One "+
				"line: a line break is written \\n and a backslash \\\\."),
		"prune-backups": backupJobOption(256, "<property string>",
			"The job's own retention, used instead of the storage's, e.g. \"keep-last=3,keep-daily=7\" or "+
				"\"keep-all=1\". Name it in delete to go back to the storage's."),
		"fleecing": backupJobOption(256, "<property string>",
			"Backup fleecing for VMs, e.g. \"enabled=1,storage=local-lvm\": a storage that must hold disk "+
				"images, on which Nexara's Proxmox token needs Datastore.AllocateSpace. Proxmox VE 8.2 and later."),
		"performance": backupJobOption(128, "<property string>",
			"Performance settings, e.g. \"max-workers=16\" (IO workers for VMs, 1 to 256). It is replaced "+
				"whole, so send pbs-entries-max too when the job has one."),
		"bwlimit": {
			Type:     apischema.Integer,
			Optional: true,
			// NO Default — see the doc comment.
			Minimum:  apischema.Ptr(0.0),
			Typetext: "<integer> (0 - N)",
			Description: "I/O bandwidth limit in KiB/s; 0 is no limit. A job without one uses the node's " +
				"vzdump.conf.",
		},
		"zstd": {
			Type:     apischema.Integer,
			Optional: true,
			// NO Default — see the doc comment.
			Typetext:    "<integer>",
			Description: "Threads for zstd compression (not on Proxmox Backup Server); 0 uses half the cores.",
		},
		"repeat-missed": {
			Type:     apischema.Integer,
			Optional: true,
			// NO Default — see the doc comment.
			Minimum:     apischema.Ptr(0.0),
			Maximum:     apischema.Ptr(1.0),
			Typetext:    "<integer>",
			Description: "1 runs the job as soon as it can when a run was missed while the scheduler was not running.",
		},
		"pbs-change-detection-mode": {
			Type:     apischema.String,
			Optional: true,
			Enum:     []string{"legacy", "data", "metadata"},
			Typetext: "<legacy|data|metadata>",
			Description: "How container backups to Proxmox Backup Server detect changed files. Proxmox VE 8.3 " +
				"and later.",
		},
		"protected": {
			Type:        apischema.Boolean,
			Optional:    true,
			Requires:    []string{"storage"},
			Typetext:    "<boolean>",
			Description: "Mark each backup the job makes protected, kept from pruning and deletion until released.",
		},
		"remove": optTristateBool("Prune the guest's older backups by the job's retention, else the storage's, " +
			"after each backup: Proxmox's default. false keeps them, and Proxmox then refuses a backup once the " +
			"retention's keep limit is reached."),
		"stop": optTristateBool("Stop any backup already running on a node before the job's run starts there. Needs manage:node."),
	})
}

// vzdumpOptionParams are vzdump's options that the job routes and the one-off
// backup share and Proxmox's GUI offers on neither (pve-guest-common
// VZDump/Common.pm), under Proxmox's names and bounds. Omitted, the node's
// vzdump.conf or Proxmox's own default applies; each is sent only when given.
func vzdumpOptionParams() apischema.Properties {
	minutes := func(description string) apischema.Property {
		return apischema.Property{Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0),
			Typetext: "<integer> (0 - N)", Description: description}
	}
	return apischema.Properties{
		"exclude-path": {
			Type:      apischema.Array,
			Optional:  true,
			MinLength: apischema.Ptr(1),
			Items:     &apischema.Property{Type: apischema.String, MinLength: apischema.Ptr(1)},
			Typetext:  "<path>[]",
			Description: "Files or directories a container backup leaves out, as shell globs: one starting with / is " +
				"anchored at the container's root, any other matches below every directory. Sent to Proxmox as " +
				"the key repeated.",
		},
		"ionice": {
			Type:     apischema.Integer,
			Optional: true,
			Minimum:  apischema.Ptr(0.0),
			Maximum:  apischema.Ptr(8.0),
			Typetext: "<integer> (0 - 8)",
			Description: "I/O priority under the BFQ scheduler: 8 is idle, 0 to 7 best-effort at that level " +
				"(Proxmox's default 7). For a VM in snapshot or suspend mode it applies to the compressor only.",
		},
		"lockwait": minutes("Minutes to wait for the node's backup lock (Proxmox's default 180)."),
		"stopwait": minutes("Minutes to wait for a guest to stop (Proxmox's default 10)."),
		"pigz": {
			Type:     apischema.Integer,
			Optional: true,
			Typetext: "<integer>",
			Description: "Compress gzip with pigz when above 0: 1 uses half the cores, more uses that many threads " +
				"(Proxmox's default 0, gzip itself).",
		},
		"stdexcludes": optTristateBool("Leave out temporary files and logs, as Proxmox does by default; false keeps them."),
	}
}

// backupJobOption is one of a job's string options: never empty, because
// delete is how one is cleared.
func backupJobOption(maxLen int, typetext, description string) apischema.Property {
	p := optString(maxLen, typetext, description)
	p.MinLength = apischema.Ptr(1)
	return p
}

// backupJobNewIDParam is the id a create gives the job (Proxmox's "id"), named
// job_id as the job's other routes name it in their paths: a body "id" is the
// name the permission middleware reads a cluster from. Proxmox takes any
// pve-configid there, but its own routes then address a job by an id of at
// most 50 characters (pve-backup-jobid, PVE/API2/Backup.pm), so a longer one
// would make a job nothing could change or delete.
func backupJobNewIDParam() apischema.Property {
	return apischema.Property{
		Type:      apischema.String,
		Optional:  true,
		Format:    "pve-configid",
		MaxLength: apischema.Ptr(50),
		Typetext:  "<job id>",
		Description: "Id for the new job: a letter, then letters, digits, - and _, up to 50 characters. Omitted, " +
			"Nexara makes one as Proxmox's own GUI does (backup- and 13 characters of a fresh UUID).",
	}
}

// backupJobDeleteParam is an update's list of options to clear, an allow-list
// stated here so the refusal names the entry: Proxmox's delete takes raw option
// names, and one of the job's guest selection or schedule would remake the job.
// Proxmox applies delete before the assignments, so a key in both ends up set.
func backupJobDeleteParam() apischema.Property {
	return apischema.Property{
		Type:     apischema.Array,
		Optional: true,
		Items: &apischema.Property{
			Type: apischema.String,
			Enum: slices.Clone(proxmox.DeletableBackupJobKeys),
		},
		// One entry per clearable option; a longer list can only repeat itself.
		MaxLength: apischema.Ptr(len(proxmox.DeletableBackupJobKeys)),
		Typetext:  "<option>[]",
		Description: "Options to clear: " + strings.Join(proxmox.DeletableBackupJobKeys, ", ") + ". A cleared " +
			"option falls back to the node's vzdump.conf, the storage's retention or Proxmox's default. " +
			"Proxmox clears before it sets, so an option both named here and sent keeps the value sent.",
	}
}
