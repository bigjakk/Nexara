package api

import (
	"maps"
	"strings"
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
