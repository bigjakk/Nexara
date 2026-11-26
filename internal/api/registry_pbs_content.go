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
			"max_depth levels deep, each one PBS lets the server's token see. Requires view:backup on the " +
			"server's cluster, or the instance-wide view:backup when it is standalone.",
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
			"more than 7 levels below the root. Requires manage:backup on the server's cluster, or the " +
			"instance-wide manage:backup when it is standalone.",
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
			"its own words; with it every group goes too, but protected snapshots. Requires delete:backup on " +
			"the server's cluster, or the instance-wide delete:backup when it is standalone.",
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
			"(proxmox-backup 4.1.9), as a PBS task answered as {\"upid\"}. Requires manage:backup on the " +
			"server's cluster, or the instance-wide manage:backup when it is standalone.",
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
