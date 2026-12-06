package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// vnetFirewallScope is a VNet's firewall (Proxmox VE 8.3; pve-firewall
// API2/Firewall/Vnet.pm). Its rules are the cluster rule set's in shape, with
// the digest and the 409 of a stale list; Proxmox accepts type forward and
// group only, and no iface, and answers the rest itself.
const vnetFirewallScope = sdnScope + "/vnets/:vnet/firewall"

var vnetParam = pveObjectNameParam("VNet whose firewall the route acts on.")

// registerSDNFirewallEndpoints declares a VNet firewall's six routes. It is
// called from registerSDNEndpoints, so they count under that domain.
func registerSDNFirewallEndpoints(reg *Registry, h *handlers.NetworkHandler) {
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        vnetFirewallScope + "/rules",
		Description: "List a VNet's firewall rules in evaluation order (Proxmox VE 8.3).",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"vnet": vnetParam}),
		Handler:     h.ListSDNVNetFirewallRules,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        vnetFirewallScope + "/rules",
		Description: "Add a firewall rule to a VNet, at the top of its list. Proxmox takes type forward or group.",
		Group:       "SDN",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  clusterParams(withParams(firewallRuleBody(false), apischema.Properties{"vnet": vnetParam})),
		Handler:     h.CreateSDNVNetFirewallRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   vnetFirewallScope + "/rules/:pos",
		Description: "Change one of a VNet's firewall rules, or move it with moveto. A field left out keeps its " +
			"current value (enable included); a field sent as an empty string is cleared.",
		Group:       "SDN",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(withParams(firewallRuleUpdateBody(), apischema.Properties{
			"vnet":   vnetParam,
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		})),
		Handler: h.UpdateSDNVNetFirewallRule,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        vnetFirewallScope + "/rules/:pos",
		Description: "Delete one of a VNet's firewall rules by position. Every rule below it moves up.",
		Group:       "SDN",
		Permissions: clusterCheck("delete", "network"),
		Parameters: clusterParams(apischema.Properties{
			"vnet":   vnetParam,
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		}),
		Handler: h.DeleteSDNVNetFirewallRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   vnetFirewallScope + "/options",
		Description: "Read a VNet firewall's options: enable, the forward policy and the forward log level, " +
			"with their digest.",
		Group:       "SDN",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"vnet": vnetParam}),
		Handler:     h.GetSDNVNetFirewallOptions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   vnetFirewallScope + "/options",
		Description: "Change a VNet firewall's options. A field left out is not sent, delete resets the options it " +
			"names (one also sent is refused), and a stale digest is a 409.",
		Group:       "SDN",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  clusterParams(withParams(vnetFirewallOptionsParams(), apischema.Properties{"vnet": vnetParam})),
		Handler:     h.SetSDNVNetFirewallOptions,
	})
}

// vnetFirewallOptionsParams is the PUT body of a VNet firewall's options
// (Firewall.pm $vnet_option_properties), each optional and sent only when given.
func vnetFirewallOptionsParams() apischema.Properties {
	levels := []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug", "nolog"}
	return apischema.Properties{
		"enable": {
			Type: apischema.Integer, Optional: true,
			Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(1.0), Typetext: "<0|1>",
			Description: "1 turns the VNet's firewall on, 0 off. Omitted leaves it as it is.",
		},
		"policy_forward": {
			Type: apischema.String, Optional: true, Enum: []string{"ACCEPT", "DROP"}, Typetext: "<ACCEPT|DROP>",
			Description: "What happens to forwarded traffic no rule matches.",
		},
		"log_level_forward": {
			Type: apischema.String, Optional: true, Enum: slices.Clone(levels),
			Typetext:    "<" + strings.Join(levels, "|") + ">",
			Description: "Log level for forwarded traffic.",
		},
		"delete": {
			Type: apischema.Array, Optional: true,
			Items:       &apischema.Property{Type: apischema.String, Enum: slices.Clone(proxmox.VNetFirewallOptionKeys)},
			MaxLength:   apischema.Ptr(len(proxmox.VNetFirewallOptionKeys)),
			Typetext:    "<option>[,<option>...]",
			Description: "Options to reset to Proxmox's default: " + strings.Join(proxmox.VNetFirewallOptionKeys, ", ") + ".",
		},
		"digest": optString(64, "<digest>",
			"Digest of the options as read; the write is refused with 409 if the options changed since. "+
				"Omitted or empty, the write is unconditional."),
	}
}
