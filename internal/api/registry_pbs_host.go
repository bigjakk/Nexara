package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsHostDeferredReason is the Deferred justification the PBS server's host
// routes share (resource pbs: the server itself, not the backup data on it).
// requirePBSHostPerm makes requirePBSPerm's split for resource pbs: it loads
// the server row, then gates cluster-scoped on the cluster the server is
// attached to, and instance-wide when it is standalone.
const pbsHostDeferredReason = "the scope depends on a DB lookup: requirePBSHostPerm loads the PBS server row " +
	"and gates on the cluster it is attached to when there is one, and on the instance-wide grant when " +
	"the server is standalone — the same split requirePBSPerm makes for the backup routes"

// registerPBSHostEndpoints declares the routes about a PBS server's own host,
// every one under /pbs-servers/:pbs_id and gated through requirePBSHostPerm
// (the frame's, BF4). The groups that add host areas declare theirs in their
// own registry_pbs_<area>.go.
func registerPBSHostEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/permissions",
		Description: "Ask what Nexara's token may do on a PBS server. Without path: whether the server answers " +
			"and accepts the token, its version, and each privilege Nexara's token needs for the server's " +
			"screens (its ACL path, what it is for) with whether the token holds it, null when PBS could not " +
			"be asked; a server that does not answer is an answer, not an error. With path: PBS's own map " +
			"for that ACL path, each privilege the token holds there and whether it propagates. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"path": {
				Type:      apischema.String,
				Optional:  true,
				MaxLength: apischema.Ptr(128),
				Typetext:  "<acl path>",
				Description: "An ACL path, such as /system/status. Omitted, the answer is the probe of the " +
					"privileges Nexara's token needs.",
			},
		}),
		Handler: h.GetPBSPermissions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/pve-storages",
		Description: "List the Proxmox VE storages that read a PBS server, as the last archive pass tied them: " +
			"each {cluster_id, cluster, storage}, leaving out those of a cluster whose storage the caller may not " +
			"view (view:storage). They fail while the server is down, so the power confirm names them. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSPVEStorages,
	})
}
