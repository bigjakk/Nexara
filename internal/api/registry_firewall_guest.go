package api

import (
	"maps"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerFirewallSetEndpoint registers one alias or IP set route of the
// cluster, and the same route on a guest's own firewall tree: pve-firewall
// serves them under /cluster/firewall and under each guest's /firewall with
// the same parameters and the same permissions (VM.Audit to read,
// VM.Config.Network to write), so the guest's declaration is the cluster's with
// the path moved under /vms/:vm_id and vm_id declared. guest is the handler
// that resolves the guest and runs the cluster's body on its tree.
func registerFirewallSetEndpoint(reg *Registry, cluster Endpoint, guest Handler) {
	reg.Register(cluster)

	g := cluster
	g.Path = guestFirewallScope + strings.TrimPrefix(cluster.Path, firewallScope)
	g.Handler = guest
	g.Description = strings.ReplaceAll(cluster.Description, "the cluster's", "one guest's (VM or container)") +
		" On a guest's own firewall; vm_id is the Proxmox VMID."
	g.Parameters = maps.Clone(cluster.Parameters)
	g.Parameters["vm_id"] = firewallVMIDParam
	reg.Register(g)
}

// registerGuestFirewallLogEndpoint declares a guest's firewall log: the lines
// of its node's log that start with its VMID. Proxmox asks VM.Console; Nexara's
// gate is view:network, as the node's log whose lines these are.
func registerGuestFirewallLogEndpoint(reg *Registry, h *handlers.NetworkHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   guestFirewallScope + "/log",
		Description: "Read a page of one guest's (VM or container) firewall log, with total, the lines it holds: " +
			"the lines of its node's firewall log that start with its VMID.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters: clusterParams(withParams(firewallLogWindowParams(), apischema.Properties{
			"vm_id": firewallVMIDParam,
			"limit": {
				Type: apischema.Integer, Optional: true, Default: 500,
				// 0 leaves Proxmox's own default (the client sends a limit only when positive).
				Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(5000.0),
				Typetext: "<integer>", Description: "Maximum entries to return. Omitted, 500; 0 leaves Proxmox's own default.",
			},
			"start": {
				Type: apischema.Integer, Optional: true, Default: 0, Minimum: apischema.Ptr(0.0),
				Typetext: "<integer>", Description: "Line offset into the log.",
			},
		})),
		Handler: h.GetGuestFirewallLog,
	})
}
