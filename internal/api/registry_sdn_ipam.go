package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// sdnMACPattern is Proxmox's mac-addr format (JSONSchema.pm pve_verify_mac_addr)
// as a Pattern: the format would lowercase the value, and the IPAM matches MACs
// case-sensitively (PVEPlugin.pm), where a guest's are uppercase.
const sdnMACPattern = `(?i)^[a-f0-9][02468ace](?::[a-f0-9]{2}){5}$`

// sdnIPMappingParams are the address and MAC every mapping route names. Proxmox
// validates both, so a bad one is a 400 here.
func sdnIPMappingParams(extra apischema.Properties) apischema.Properties {
	return clusterParams(withParams(apischema.Properties{
		"vnet": pveObjectNameParam("VNet the mapping is in."),
		"ip": {Type: apischema.String, Format: "ip", MaxLength: apischema.Ptr(45), Typetext: "<ip>",
			Description: "The IP address of the mapping."},
		"mac": {Type: apischema.String, Pattern: sdnMACPattern, MaxLength: apischema.Ptr(17), Typetext: "<mac>",
			Description: "The MAC address of the mapping, sent to Proxmox as written."},
		"zone": optZone,
	}, extra))
}

// optZone is the zone of the VNet, which PVE before libpve-network-perl 1.6.8
// (all of PVE 8) requires on these routes and later ones ignore.
var optZone = func() apischema.Property {
	z := pveObjectNameParam("Zone of the VNet. Send it: older Proxmox requires it, newer ignores it.")
	z.Optional = true
	return z
}()

// registerSDNIPAMMappingEndpoints declares the built-in IPAM's address table
// and its writes (PVE 8.1). It is called from registerSDNEndpoints, so the
// routes count under that domain. The writes take no lock-token: Proxmox's
// Ips.pm declares none, and an unknown parameter is a 400.
func registerSDNIPAMMappingEndpoints(reg *Registry, h *handlers.NetworkHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   sdnScope + "/ipams/:ipam/status",
		Description: "List the built-in IPAM's address mappings: zone, VNet, subnet, ip, mac, vmid, hostname and whether " +
			"it is the gateway. Only the pve IPAM answers, and only zones with DHCP are listed.",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"ipam": pveObjectNameParam("IPAM plugin; only pve has a table.")}),
		Handler:     h.ListSDNIPAMMappings,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   sdnScope + "/vnets/:vnet/ips",
		Description: "Reserve an IP address for a MAC in a DHCP VNet. It takes effect at once, without an apply. " +
			"Audited as sdn_ip_created on the VNet.",
		Group:       "SDN",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  sdnIPMappingParams(nil),
		Handler:     h.CreateSDNIPMapping,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   sdnScope + "/vnets/:vnet/ips",
		Description: "Move a MAC's mapping to another IP address and set the VMID it belongs to. Proxmox rewrites the mapping, " +
			"so a vmid left out is cleared and the hostname is dropped. It restores the old address when the new one " +
			"is refused. Audited as sdn_ip_updated on the VNet.",
		Group:       "SDN",
		Permissions: clusterCheck("manage", "network"),
		Parameters: sdnIPMappingParams(apischema.Properties{
			"vmid": {Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(100.0), Maximum: apischema.Ptr(999999999.0),
				Typetext: "<integer>", Description: "VMID of the guest the mapping belongs to."},
		}),
		Handler: h.UpdateSDNIPMapping,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   sdnScope + "/vnets/:vnet/ips",
		Description: "Remove the mapping of an IP address and MAC from a VNet (ip and mac in the query). " +
			"Audited as sdn_ip_deleted on the VNet.",
		Group:       "SDN",
		Permissions: clusterCheck("delete", "network"),
		Parameters:  sdnIPMappingParams(nil),
		Handler:     h.DeleteSDNIPMapping,
	})
}
