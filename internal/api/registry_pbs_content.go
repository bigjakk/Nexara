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
}
