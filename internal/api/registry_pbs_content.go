package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSContentEndpoints declares the routes of the Backup page's
// Snapshots tab that read and act on a datastore's content as PBS's own Content
// view does: its namespaces, and its backup groups. Like every route under
// /pbs-servers/:pbs_id each gates through requirePBSPerm.
func registerPBSContentEndpoints(reg *Registry, h *handlers.BackupHandler) {
	parent := pbsNamespaceParam(apischema.SourceAuto)
	parent.Description = "The namespace to list, with those below it. Empty or omitted is the root namespace."
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/namespaces",
		Description: "List a datastore's namespaces, read live from PBS: the parent first, then those below it " +
			"max_depth levels deep, each one PBS lets the server's token see. Each is {\"ns\"}, its levels " +
			"joined by /, with a comment where PBS sends one. A PBS before 2.2 has no namespaces and answers " +
			"404. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(apischema.Properties{
			"parent":    parent,
			"max_depth": pbsMaxDepthParam,
		}),
		Handler: h.ListNamespaces,
	})

	// The namespace's own name, the level Add Namespace adds: PBS's
	// PROXMOX_SAFE_ID_FORMAT, 1 to 32 characters (admin/namespace.rs).
	name := apischema.Property{
		Type:        apischema.String,
		Pattern:     pbsSafeIDPattern,
		MinLength:   apischema.Ptr(1),
		MaxLength:   apischema.Ptr(32),
		Typetext:    "<name>",
		Description: "The new namespace's name, the level it adds below parent.",
	}
	createParent := pbsNamespaceParam(apischema.SourceAuto)
	createParent.Description = "The namespace to add it below. Empty or omitted is the root namespace."
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/namespaces",
		Description: "Add a namespace to a datastore, answered as {\"ns\"}. PBS refuses one that exists and one " +
			"more than 7 levels below the root. Audited as namespace_created. Requires manage:backup on the " +
			"server's cluster, or the instance-wide manage:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(apischema.Properties{"name": name, "parent": createParent}),
		Handler:     h.CreateNamespace,
	})

	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/datastores/:store/namespaces",
		Description: "Remove a namespace and every namespace below it, named in the request BODY. Without " +
			"delete_groups PBS removes only the namespaces that hold no backup group and refuses the rest in " +
			"its own words; with it every group goes too, but protected snapshots. Audited as " +
			"namespace_deleted with delete_groups; PBS removes what it can before such a refusal, so one is " +
			"audited too, with partial: true and PBS's sentence as error, and still answered as PBS's " +
			"refusal. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when " +
			"it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		// SourceBody explicitly: ResolveSource would infer the query string
		// for a DELETE.
		Parameters: pbsStoreParams(apischema.Properties{
			"ns": nonRootNamespaceParam(apischema.SourceBody,
				"The namespace to remove. The root namespace cannot be removed, as PBS refuses it."),
			"delete_groups": {
				Type:     apischema.Boolean,
				Source:   apischema.SourceBody,
				Optional: true,
				Typetext: "<boolean>",
				Description: "true removes the backup groups in the namespace and below it, every snapshot " +
					"but the protected ones; omitted or false, only namespaces that hold none.",
			},
		}),
		Handler: h.DeleteNamespace,
	})

	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/namespaces/move",
		Description: "Move a namespace, with its backup groups and the namespaces below it, to target_ns " +
			"(proxmox-backup 4.1.9), as a PBS task answered as {\"upid\"}; audited as namespace_moved. " +
			"Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(apischema.Properties{
			"ns": nonRootNamespaceParam(apischema.SourceAuto, "The namespace to move."),
			"target_ns": nonRootNamespaceParam(apischema.SourceAuto,
				"Where it goes: its new parent and name, joined by \"/\"."),
			"max_depth": pbsMaxDepthParam,
			"merge_groups": {
				Type:     apischema.Boolean,
				Optional: true,
				Typetext: "<boolean>",
				Description: "Whether a group that exists at the target takes the moved snapshots; PBS " +
					"requires one owner and later snapshots. Omitted, PBS merges.",
			},
			"delete_source": {
				Type:        apischema.Boolean,
				Optional:    true,
				Typetext:    "<boolean>",
				Description: "Whether the emptied namespaces are removed. Omitted, PBS removes them.",
			},
		}),
		Handler: h.MoveNamespace,
	})

	// A backup group, the snapshots of one guest in one namespace, is named by
	// its type and id as a snapshot is (snapshotRefParams), the time left out:
	// in the BODY on the DELETE, for which ResolveSource would infer the query.
	deleteGroup := snapshotRefParams(apischema.SourceBody)
	delete(deleteGroup, "backup_time")
	listNS := pbsNamespaceParam(apischema.SourceAuto)
	listNS.Description = "The namespace whose backup groups to list. Empty or omitted is the root namespace."
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/groups",
		Description: "List the backup groups of one namespace of a datastore, read live from PBS and answered in " +
			"PBS's shape: backup-type, backup-id, last-backup (0 for a group with no snapshot, which PBS lists " +
			"from 4.1.9), backup-count, owner and comment, the first line of its note. Requires view:backup on " +
			"the server's cluster, or the instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(apischema.Properties{"ns": listNS}),
		Handler:     h.ListBackupGroups,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/datastores/:store/groups",
		Description: "Remove a backup group, every snapshot of one guest in one namespace, named in the request " +
			"BODY. PBS keeps the protected snapshots and refuses in its own words once it has removed the rest; " +
			"that is audited too, with partial: true and PBS's sentence as error. Audited as " +
			"backup_group_deleted. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(deleteGroup),
		Handler:     h.DeleteBackupGroup,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/groups/notes",
		Description: "Read a backup group's whole free-text note, answered as {\"comment\": \"...\"}. The group " +
			"list carries only its first line. Requires view:backup on the server's cluster, or the " +
			"instance-wide view:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(groupRefParams()),
		Handler:     h.GetGroupNotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/datastores/:store/groups/snapshots",
		Description: "List one backup group's snapshots, read live from PBS and answered in PBS's shape: each " +
			"one's backup-type, backup-id, backup-time, size, verification, protected, comment, owner, files " +
			"(filename, crypt-mode and size, the size absent for a file the snapshot's manifest does not list) " +
			"and the fingerprint of the key that encrypted or signed it, which the collected snapshot list " +
			"does not keep. Requires view:backup on the server's cluster, or the instance-wide view:backup " +
			"when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsStoreParams(groupRefParams()),
		Handler:     h.ListGroupSnapshots,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/datastores/:store/groups/notes",
		Description: "Replace a backup group's whole free-text note. Audited as backup_group_notes_updated. " +
			"Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is " +
			"standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(withParams(groupRefParams(), apischema.Properties{
			// Required, and bounded, as a snapshot's note is: a client that
			// forgets it cannot wipe a note by omission.
			"comment": {
				Type:        apischema.String,
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "<string>",
				Description: "The whole note to store on the group, every line. Empty clears it.",
			},
		})),
		Handler: h.UpdateGroupNotes,
	})
	targetNS := pbsNamespaceParam(apischema.SourceAuto)
	targetNS.Description = "The namespace it goes to. Empty or omitted is the root namespace."
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/groups/move",
		Description: "Move a backup group to another namespace of its datastore (proxmox-backup 4.1.9), as a PBS " +
			"task answered as {\"upid\"}; audited as backup_group_moved. Requires manage:backup on the " +
			"server's cluster, or the instance-wide manage:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(withParams(groupRefParams(), apischema.Properties{
			"target_ns": targetNS,
			"merge_group": {
				Type:     apischema.Boolean,
				Optional: true,
				Typetext: "<boolean>",
				Description: "Whether a group of the same type and id at the target takes the snapshots; PBS " +
					"requires one owner and later snapshots. Omitted, PBS merges.",
			},
		})),
		Handler: h.MoveBackupGroup,
	})

	// What a verify names: a namespace, a group of it (type and id) or one
	// snapshot (its time too), as snapshotRefParams declares the three, each
	// optional here: PBS refuses a time without its group in its own words.
	verifyTarget := snapshotRefParams(apischema.SourceAuto)
	for key, prop := range verifyTarget {
		prop.Optional = true
		verifyTarget[key] = prop
	}
	threads := func(description string) apischema.Property {
		return apischema.Property{
			Type:        apischema.Integer,
			Optional:    true,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(32.0),
			Typetext:    "<1-32>",
			Description: description,
		}
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/verify",
		Description: "Verify a namespace of a datastore (ns; empty or omitted, the root) and those max_depth levels " +
			"below it, or one backup group of it (backup_type and backup_id), or one snapshot (backup_time too), " +
			"as PBS's Verify All and a row's Verify do: a PBS task, answered as {\"upid\"} and audited as " +
			"datastore_verify_started. Requires manage:backup on the server's cluster, or the instance-wide " +
			"manage:backup when it is standalone.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(withParams(verifyTarget, apischema.Properties{
			"ignore_verified": optTristateBool("Whether a snapshot already verified is left out, unless its " +
				"verification is older than outdated_after. Omitted, PBS leaves them out."),
			"outdated_after": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<days>",
				Description: "The days after which a snapshot's verification is redone. Omitted, never.",
			},
			"max_depth":      pbsMaxDepthParam,
			"read_threads":   threads("Threads reading chunks (PBS 4.0.20). Omitted, the datastore's tuning."),
			"verify_threads": threads("Threads verifying chunks (PBS 4.0.20). Omitted, the datastore's tuning."),
		})),
		Handler: h.VerifyDatastore,
	})

	keep := func(description string) apischema.Property {
		return apischema.Property{
			Type:        apischema.Integer,
			Optional:    true,
			Minimum:     apischema.Ptr(1.0),
			Typetext:    "<count>",
			Description: description,
		}
	}
	pruneNS := pbsNamespaceParam(apischema.SourceAuto)
	pruneNS.Description = "The namespace whose groups are pruned. Empty or omitted is the root namespace."
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/datastores/:store/prune-datastore",
		Description: "Prune every backup group of a namespace, and of those max_depth levels below it, by the keep " +
			"counts, as PBS's Prune All does: a PBS task, answered as {\"upid\"}, whose log is the result. With no " +
			"keep count PBS keeps everything. A real prune is audited as datastore_prune_started. A dry run removes nothing and requires manage:backup on the " +
			"server's cluster, or the instance-wide manage:backup when it is standalone; a real prune requires " +
			"delete:backup there instead, as deleting a snapshot does.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsStoreParams(apischema.Properties{
			"ns":           pruneNS,
			"max_depth":    pbsMaxDepthParam,
			"dry_run":      optFlag("Report in the task's log what would be removed, removing nothing. A dry run writes no audit row."),
			"keep_last":    keep("Keep this many of each group's most recent snapshots."),
			"keep_hourly":  keep("Keep one snapshot per hour for this many hours."),
			"keep_daily":   keep("Keep one snapshot per day for this many days."),
			"keep_weekly":  keep("Keep one snapshot per week for this many weeks."),
			"keep_monthly": keep("Keep one snapshot per month for this many months."),
			"keep_yearly":  keep("Keep one snapshot per year for this many years."),
		}),
		Handler: h.PruneAll,
	})
}

// nonRootNamespaceParam is pbsNamespaceParam required and never the root, for
// a call PBS refuses the root on (backup/hierarchy.rs
// check_ns_modification_privs, "Cannot create/delete root namespace!").
func nonRootNamespaceParam(source apischema.Source, description string) apischema.Property {
	ns := pbsNamespaceParam(source)
	ns.Optional = false
	ns.MinLength = apischema.Ptr(1)
	ns.Description = description
	return ns
}
