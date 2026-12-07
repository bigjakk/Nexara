package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// haMotionSent is the sentence both routes share about what their answer is.
const haMotionSent = "Proxmox only QUEUES a request: the HA manager acts on it on a later round, so status \"requested\" " +
	"says what was asked, never that the guest moved. When blocking_resources ({sid, cause}: node-affinity or " +
	"resource-affinity) is not empty Proxmox queues nothing, and status is \"blocked\". Answers sid, requested_node and " +
	"comigrated_resources (resources in positive affinity that go along; each needs execute on its kind too)."

// registerHAMotionEndpoints declares the 2 routes that ask the HA manager to move
// a resource. Each holds manage:ha, and the handler adds execute:vm or
// execute:container on the sid's kind (HAHandler.requireHAMotion), because the
// move is a guest's, and a relocate stops it.
func registerHAMotionEndpoints(reg *Registry, h *handlers.HAHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   haScope + "/resources/:sid/migrate",
		Description: "Ask the HA manager to migrate an HA resource to another node: online for a VM, while HA always stops a " +
			"container, moves it and starts it again. " + haMotionSent +
			" Needs execute:vm (execute:container for a container) as well as manage:ha.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"sid":  haSIDParam,
			"node": requiredNode("Node to migrate the resource to."),
			"skip_config_check": optFlag("Skip Proxmox's check that the target node can parse the guest's config. " +
				"Needs Proxmox VE " + proxmox.CapNodeHAMigrateOptions + " or newer on every node; 400 otherwise."),
			"with_conntrack_state": optFlag("Migrate a VM's conntrack entries, so its open connections survive. " +
				"VMs only. Needs Proxmox VE " + proxmox.CapNodeHAMigrateOptions + " or newer on every node; 400 otherwise."),
		}),
		Handler: h.MigrateResource,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   haScope + "/resources/:sid/relocate",
		Description: "Ask the HA manager to relocate an HA resource: stop the guest, move it and start it on another node. " +
			haMotionSent + " Needs execute:vm (execute:container for a container) as well as manage:ha.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"sid":  haSIDParam,
			"node": requiredNode("Node to relocate the resource to."),
		}),
		Handler: h.RelocateResource,
	})
}
