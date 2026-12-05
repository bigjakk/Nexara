package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerNodeBulkEndpoints declares a node's Wake-on-LAN and its bulk guest
// actions (Nodes.pm: wakeonlan, startall, stopall, suspendall, migrateall).
func registerNodeBulkEndpoints(reg *Registry, h *handlers.NodeHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/wakeonlan",
		Description: "Send a Wake-on-LAN packet to a node that is off, from the node Nexara is connected to, " +
			"using the MAC address stored in the target's options. Answers that MAC address. Proxmox refuses " +
			"a node without a stored MAC and the node that receives the call (it cannot wake itself): both " +
			"answer 400 with Proxmox's sentence.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.WakeNode,
	})
}
