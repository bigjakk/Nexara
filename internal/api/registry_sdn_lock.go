package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// sdnLockTokenParam is the token of Proxmox's global SDN lock. It is a
// credential: whoever holds it may write the SDN configuration while others are
// refused, so it is only sent on, never logged, audited or echoed in an error.
var sdnLockTokenParam = optString(128, "<lock-token>",
	"Token of the SDN lock, from POST /sdn/lock. Needed while a lock is held (PVE 9.0); without it Proxmox refuses the write: 423.")

// sdnReleaseLockParam is an apply's and a rollback's release-lock.
var sdnReleaseLockParam = apischema.Property{
	Type: apischema.Boolean, Optional: true,
	Description: "With a lock-token: whether Proxmox frees the lock once this succeeds. Default true.",
}

// sdnWriteParams is clusterParams for an SDN write, which takes the lock-token.
func sdnWriteParams(extra apischema.Properties) apischema.Properties {
	return clusterParams(withParams(extra, apischema.Properties{"lock-token": sdnLockTokenParam}))
}

// sdnDeleteParams is sdnWriteParams for a DELETE, whose lock-token is read from
// the BODY: a query string is what a reverse proxy logs, and the token is a
// credential. (ResolveSource would infer the query for a DELETE.) Nexara sends
// it to Proxmox in the query, where Proxmox reads it.
func sdnDeleteParams(extra apischema.Properties) apischema.Properties {
	token := sdnLockTokenParam
	token.Source = apischema.SourceBody
	return clusterParams(withParams(extra, apischema.Properties{"lock-token": token}))
}

// registerSDNLockEndpoints declares the SDN lock and the revert. It is called
// from registerSDNEndpoints, so the routes count under that domain.
func registerSDNLockEndpoints(reg *Registry, h *handlers.NetworkHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   sdnScope + "/pending",
		Description: "What a revert would discard: the staged zones, VNets, subnets and controllers by id and state " +
			"(new, changed, deleted), and the fingerprint POST /sdn/rollback asks for as confirm. Fabrics, route maps " +
			"and prefix lists are not listed.",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.SDNPending,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   sdnScope + "/rollback",
		Description: "Revert the cluster's pending SDN configuration to the running one (PVE 9.0). It discards EVERY " +
			"pending SDN change, whoever staged it: zones, VNets, subnets, controllers, fabrics, route maps and prefix lists. " +
			"IPAM entries made when an object was written are not given back. confirm is the fingerprint from " +
			"GET /sdn/pending; a mismatch means a change was staged since: 409. Pending fabrics, route maps and prefix lists are discarded too but not listed or fingerprinted (audited as unlisted). Requires manage:network AND delete:network, " +
			"as it deletes staged objects. Audited as sdn_reverted with the ids it discarded, also when it fails " +
			"(partial: true when Proxmox may have rewritten some files).",
		Group: "SDN",
		Permissions: Permissions{AllOf: []Check{
			{Action: "manage", Resource: "network", Scope: ScopeCluster},
			{Action: "delete", Resource: "network", Scope: ScopeCluster},
		}},
		Parameters: clusterParams(apischema.Properties{
			"confirm": {Type: apischema.String, MaxLength: apischema.Ptr(64), Typetext: "<fingerprint>",
				Description: "The fingerprint of GET /sdn/pending, as read before this call. Required."},
			"lock-token":   sdnLockTokenParam,
			"release-lock": sdnReleaseLockParam,
		}),
		Handler: h.RevertSDN,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   sdnScope + "/lock",
		Description: "Take Proxmox's global SDN lock (PVE 9.0) and answer {lock_token}. While it is held every SDN write " +
			"must carry that token (lock-token) or is refused with 423, including the writes of other clients. The token is " +
			"a credential: keep it, and release the lock when done.",
		Group:       "SDN",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"allow-pending": {Type: apischema.Boolean, Optional: true,
				Description: "Take the lock although changes are pending. Without it Proxmox refuses: 409."},
		}),
		Handler: h.AcquireSDNLock,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   sdnScope + "/lock",
		Description: "Release the SDN lock with its lock-token. force releases it without the token, which ends the " +
			"hold of whoever took it.",
		Group:       "SDN",
		Permissions: clusterCheck("manage", "network"),
		Parameters: sdnDeleteParams(apischema.Properties{
			"force": {Type: apischema.Boolean, Optional: true, Source: apischema.SourceBody,
				Description: "Release without the token. The holder's later writes are refused. Use it when the holder is gone: the lock never expires. The audit row names the likely holder."},
		}),
		Handler: h.ReleaseSDNLock,
	})
}
