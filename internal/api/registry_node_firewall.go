package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// registerNodeFirewallOptionEndpoints declares a node firewall's options, on
// the same /firewall tree as the node's rules and log. Requires view:network
// and manage:network, not the node permissions, as the rules do.
func registerNodeFirewallOptionEndpoints(reg *Registry, h *handlers.NodeHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/firewall/options",
		Description: "Read one node's firewall options, with the digest of those options. The flags come back as " +
			"booleans. Requires view:network, not view:node — see the resource note above.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "network"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeFirewallOptions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   nodeScope + "/:node_name/firewall/options",
		Description: "Change one node's firewall options. A field left out is not sent, delete resets the options " +
			"it names, and an option both sent and in delete is a 400. nftables needs Proxmox VE " + proxmox.CapNodeFirewallNftables +
			" and log_level_forward " + proxmox.CapNodeFirewallForward + " on the node; 400 otherwise. Requires manage:network, " +
			"not manage:node — see the resource note above.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  nodeParams(nodeFirewallOptionsParams()),
		Handler:     h.SetNodeFirewallOptions,
	})
}

// nodeFirewallOptionsParams is the PUT body of a node's firewall options,
// transcribed from pve-firewall's Firewall.pm $host_option_properties: each
// optional and sent only when given (update_options merges). The synflood
// rate and burst carry no maximum: only newer releases cap them, and
// Proxmox's own check answers for the rest.
func nodeFirewallOptionsParams() apischema.Properties {
	flag := func(description string) apischema.Property {
		return apischema.Property{
			Type: apischema.Integer, Optional: true,
			Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(1.0),
			Typetext: "<0|1>", Description: description,
		}
	}
	number := func(minimum, maximum *float64, description string) apischema.Property {
		return apischema.Property{
			Type: apischema.Integer, Optional: true, Minimum: minimum, Maximum: maximum,
			Typetext: "<integer>", Description: description,
		}
	}
	levels := []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug", "nolog"}
	level := func(description string) apischema.Property {
		return apischema.Property{
			Type: apischema.String, Optional: true, Enum: slices.Clone(levels),
			Typetext: "<" + strings.Join(levels, "|") + ">", Description: description,
		}
	}
	return apischema.Properties{
		"enable":                     flag("1 turns the node's firewall on, 0 off. Proxmox's default is 1."),
		"nosmurfs":                   flag("1 enables the SMURFS filter."),
		"tcpflags":                   flag("1 filters illegal combinations of TCP flags."),
		"ndp":                        flag("1 allows NDP (IPv6 neighbour discovery). Proxmox's default is 1."),
		"nf_conntrack_allow_invalid": flag("1 allows invalid packets through connection tracking."),
		"protection_synflood":        flag("1 enables synflood protection."),
		"log_nf_conntrack":           flag("1 logs conntrack information."),
		"nftables": flag("1 switches the node to the nftables based firewall (proxmox-firewall), a tech preview on Proxmox VE 8. " +
			"Proxmox VE " + proxmox.CapNodeFirewallNftables + " or newer."),
		"nf_conntrack_max":                     number(apischema.Ptr(32768.0), nil, "Maximum number of tracked connections, at least 32768."),
		"nf_conntrack_tcp_timeout_established": number(apischema.Ptr(7875.0), nil, "Conntrack established timeout, at least 7875 seconds."),
		"nf_conntrack_tcp_timeout_syn_recv":    number(apischema.Ptr(30.0), apischema.Ptr(60.0), "Conntrack syn recv timeout, 30 to 60 seconds."),
		"protection_synflood_rate":             number(nil, nil, "Synflood protection rate, SYN packets per second by source address."),
		"protection_synflood_burst":            number(nil, nil, "Synflood protection burst."),
		"nf_conntrack_helpers": {
			Type:     apischema.Array,
			Optional: true,
			Items:    &apischema.Property{Type: apischema.String, Enum: slices.Clone(proxmox.FirewallConntrackHelpers)},
			// One entry per helper; a longer list can only repeat itself.
			MaxLength:   apischema.Ptr(len(proxmox.FirewallConntrackHelpers)),
			Typetext:    "<helper>[,<helper>...]",
			Description: "Conntrack helpers to enable: " + strings.Join(proxmox.FirewallConntrackHelpers, ", ") + ". An empty list is not sent; delete resets it.",
		},
		"log_level_in":        level("Log level for incoming traffic."),
		"log_level_out":       level("Log level for outgoing traffic."),
		"log_level_forward":   level("Log level for forwarded traffic. Proxmox VE " + proxmox.CapNodeFirewallForward + " or newer."),
		"tcp_flags_log_level": level("Log level for the illegal TCP flags filter."),
		"smurf_log_level":     level("Log level for the SMURFS filter."),
		"delete": {
			Type:     apischema.Array,
			Optional: true,
			Items:    &apischema.Property{Type: apischema.String, Enum: proxmox.NodeFirewallOptionKeys()},
			// One entry per option; a longer list can only repeat itself.
			MaxLength:   apischema.Ptr(len(proxmox.NodeFirewallOptionKeys())),
			Typetext:    "<option>[,<option>...]",
			Description: "Options to reset to Proxmox's own value: " + strings.Join(proxmox.NodeFirewallOptionKeys(), ", ") + ".",
		},
		"digest": optString(64, "<digest>",
			"Digest of the options as read; the write is refused with 409 if the options changed since. "+
				"Omitted or empty, the write is unconditional."),
	}
}
