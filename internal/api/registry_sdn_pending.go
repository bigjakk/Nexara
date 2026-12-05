package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerSDNPendingEndpoints declares the routes that read what the pending
// SDN configuration would do. It is called from registerSDNEndpoints, so the
// routes count under that domain.
func registerSDNPendingEndpoints(reg *Registry, h *handlers.NetworkHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   sdnScope + "/dry-run",
		Description: "Dry-run an SDN apply on one node: the diff of its FRR and SDN interfaces files against the pending " +
			"configuration (Proxmox VE 9.1.9). Each key is empty when that file would not change. Credentials in the diffs " +
			"(BGP and routing passwords, authentication keys, WireGuard keys) are replaced with ******.",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters: clusterParams(apischema.Properties{
			"node": requiredNode("Node to dry-run the apply on."),
		}),
		Handler: h.SDNDryRun,
	})
}
