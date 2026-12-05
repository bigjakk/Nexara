package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerNodeSystemEndpoints declares the node's system routes that sit
// beside the disk and service routes of registerNodeEndpoints: a ZFS pool's
// Detail, and the hosts file and subscription that NS1 and NS2 add.
func registerNodeSystemEndpoints(reg *Registry, h *handlers.NodeHandler) {
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/disks/zfs/:pool_name",
		Description: "Read one ZFS pool's status: its state, status, action, last scan, errors and the vdev tree with each device's read, write and checksum counters and message.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters: nodeParams(apischema.Properties{
			"pool_name": storageObjectNameParam("ZFS pool to read."),
		}),
		Handler: h.GetZFSPool,
	})
}
