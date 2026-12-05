package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// rrdParams are the query parameters of an rrddata read. decade is left out:
// it is node-only and Proxmox's GUI does not offer it.
func rrdParams(base apischema.Properties) apischema.Properties {
	return withParams(base, apischema.Properties{
		"timeframe": {
			Type:        apischema.String,
			Enum:        []string{"hour", "day", "week", "month", "year"},
			Typetext:    "<hour|day|week|month|year>",
			Description: "How far back to read.",
		},
		"cf": {
			Type:        apischema.String,
			Optional:    true,
			Enum:        []string{"AVERAGE", "MAX"},
			Typetext:    "<AVERAGE|MAX>",
			Description: "Consolidation function: the step's average or its maximum. Proxmox averages when it is omitted.",
		},
	})
}

// registerRRDEndpoints declares Proxmox's RRD history reads for a node, a VM and
// a container. Each answers items of {time, <series>: number}: the series
// Proxmox holds, under its own names, with a missing value absent.
func registerRRDEndpoints(reg *Registry, nodes *handlers.NodeHandler, vms *handlers.VMHandler, cts *handlers.ContainerHandler) {
	const what = " from Proxmox's own RRD history (the series its web interface charts), not from Nexara's collected metrics."
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/rrddata",
		Description: "Read a node's history" + what,
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  rrdParams(nodeParams(nil)),
		Handler:     nodes.GetNodeRRD,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/vms/:vm_id/rrddata",
		Description: "Read a VM's history" + what,
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  rrdParams(vmParams(nil)),
		Handler:     vms.GetVMRRD,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        containerScope + "/:ct_id/rrddata",
		Description: "Read a container's history" + what,
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  rrdParams(ctParams(nil)),
		Handler:     cts.GetContainerRRD,
	})
}
