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
	registerNodeHostsEndpoints(reg, h)
	registerNodeSubscriptionEndpoints(reg, h)
}

// nodeHostsMaxLength bounds the hosts text a write sends: pveproxy refuses a
// larger request body with 501, which the handler answers as 413.
const nodeHostsMaxLength = 65536

func registerNodeHostsEndpoints(reg *Registry, h *handlers.NodeHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/hosts",
		Description: "Read a node's /etc/hosts whole, with the digest a write must send back. " +
			"Proxmox answers only a token with Sys.Audit on /.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeHosts,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   nodeScope + "/:node_name/hosts",
		Description: "Replace a node's /etc/hosts. The whole file is written, so send every line you want kept. " +
			"A digest that no longer matches the file answers 409. An edit that adds, removes or changes a line " +
			"naming a cluster node, or a loopback line, also needs manage:cluster. The node's own name must keep resolving to its " +
			"cluster address, or the node stops working in the cluster.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"data": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(nodeHostsMaxLength),
				Typetext:    "<string>",
				Description: "The new content of /etc/hosts: one IP address and its names per line.",
			},
			"digest": {
				Type:        apischema.String,
				Pattern:     `^[0-9a-f]{40}$`,
				MaxLength:   apischema.Ptr(40),
				Typetext:    "<digest>",
				Description: "The digest the read returned. Required: an empty one would skip Proxmox's check.",
			},
		}),
		Handler: h.SetNodeHosts,
	})
}

// nodeSubscriptionAnswer is what the three writes say of their answer.
const nodeSubscriptionAnswer = " Answers the subscription as the GET shows it, never the key. Proxmox needs " +
	"Sys.Modify on the node."

func registerNodeSubscriptionEndpoints(reg *Registry, h *handlers.NodeHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   nodeScope + "/:node_name/subscription",
		Description: "Set a node's subscription key, which Proxmox stores and checks online. The key is " +
			"write-only: it is never returned, logged or audited." + nodeSubscriptionAnswer,
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"key": {
				Type:      apischema.String,
				Pattern:   `^\s*pve[1248][cbsp]-(arm-)?[0-9a-f]{10}\s*$`,
				MaxLength: apischema.Ptr(32),
				Typetext:  "<pve?x-xxxxxxxxxx>",
				Description: "The subscription key, as Proxmox's key pattern (pve, the socket count 1, 2, 4 or 8, " +
					"the level c, b, s or p, an optional arm- marker, then ten hexadecimal digits), with whitespace around it allowed and trimmed.",
			},
		}),
		Handler: h.SetNodeSubscriptionKey,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/subscription",
		Description: "Have a node check its subscription again, even one checked lately (force), as Proxmox's " +
			"Check does. A node without a key answers at once." + nodeSubscriptionAnswer,
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.CheckNodeSubscription,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        nodeScope + "/:node_name/subscription",
		Description: "Remove a node's subscription key." + nodeSubscriptionAnswer,
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.DeleteNodeSubscription,
	})
}
