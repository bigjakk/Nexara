package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerSDNStatusEndpoints declares the reads of a node's SDN status
// (pve-network Nodes/*.pm). It is called from registerSDNEndpoints, so the
// routes count under that domain. Proxmox filters each answer to the zones and
// VNets the token holds SDN.Audit on.
func registerSDNStatusEndpoints(reg *Registry, h *handlers.NetworkHandler) {
	zoneNode := func() apischema.Properties {
		return clusterParams(apischema.Properties{
			"zone":      pveObjectNameParam("Zone to read the status of."),
			"node_name": apischema.StdOption("node-name"),
		})
	}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   sdnScope + "/status",
		Description: "The status of every zone on each node: available, pending or error. A node that is offline is listed as such and not asked; " +
			"a node that could not be read carries an error rather than an empty list.",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.SDNStatus,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        sdnScope + "/zones/:zone/nodes/:node_name/content",
		Description: "The VNets of a zone with their status and status message on one node.",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  zoneNode(),
		Handler:     h.SDNZoneContent,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   sdnScope + "/zones/:zone/nodes/:node_name/bridges",
		Description: "The bridges of a zone on one node with their ports, each port naming the guest NIC it belongs to " +
			"(Proxmox VE 9.1). The zone may be localnetwork.",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  zoneNode(),
		Handler:     h.SDNZoneBridges,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        sdnScope + "/zones/:zone/nodes/:node_name/ip-vrf",
		Description: "The VRF routing table of an EVPN zone on one node (Proxmox VE 9.1).",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  zoneNode(),
		Handler:     h.SDNZoneIPVRF,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   sdnScope + "/vnets/:vnet/nodes/:node_name/mac-vrf",
		Description: "The MAC VRF routes of a VNet in an EVPN zone on one node: those it originates and those it learned " +
			"over BGP (Proxmox VE 9.1).",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters: clusterParams(apischema.Properties{
			"vnet":      pveObjectNameParam("VNet to read the MAC VRF of."),
			"node_name": apischema.StdOption("node-name"),
		}),
		Handler: h.SDNVNetMACVRF,
	})
}
