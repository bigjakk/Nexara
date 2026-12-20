package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// registerClusterBulkEndpoints declares the datacenter's Bulk actions
// (API2/Cluster/BulkAction/Guest.pm: start, shutdown, suspend, migrate).
func registerClusterBulkEndpoints(reg *Registry, h *handlers.NodeHandler) {
	for _, r := range []struct {
		action, desc string
		handler      Handler
		extra        apischema.Properties
	}{
		{"start", "Start or resume the guests of the cluster, in the one worker Proxmox's datacenter Bulk Start runs. " +
			"Guests are handled in their start order; those Proxmox keeps under HA are left to HA unless vms names them.",
			h.StartGuestsInCluster, apischema.Properties{
				"timeout": clusterBulkTimeout("Seconds a VM gets to start; Proxmox's default depends on the guest's own setting."),
			}},
		{"shutdown", "Shut down the guests of the cluster, in the one worker Proxmox's datacenter Bulk Shutdown runs.",
			h.ShutDownGuestsInCluster, apischema.Properties{
				"force_stop": optTristateBool("Stop a guest that has not shut down in time. Proxmox's default is on."),
				"timeout":    clusterBulkTimeout("Seconds a guest gets to shut down when its own setting names none. Proxmox's default is 180."),
			}},
		{"suspend", "Suspend the VMs of the cluster, in the one worker Proxmox's datacenter Bulk Suspend runs; " +
			"containers are skipped, as are VMs that are not running. Without to_disk, suspend only pauses the VMs in RAM " +
			"(Proxmox's window sends no to_disk).",
			h.SuspendGuestsInCluster, apischema.Properties{
				"to_disk": optTristateBool("Suspend to disk (hibernate): the VM is resumed by its next start. Proxmox's default is off."),
				"statestorage": func() apischema.Property {
					p := apischema.StdOption("storage-id").AsOptional()
					p.Description = "With to_disk: the storage for the VMs' saved state. Proxmox picks one when omitted."
					return p
				}(),
			}},
		{"migrate", "Migrate the guests of the cluster to one node, in the one worker Proxmox's datacenter Bulk Migrate " +
			"runs. A guest already on the target is skipped. There is no HA or DRS placement.",
			h.MigrateGuestsInCluster, apischema.Properties{
				"target":           requiredNode("Node to migrate the guests to."),
				"online":           optTristateBool("Migrate a running VM live and a container in restart mode. Proxmox's Bulk Migrate window sends it on."),
				"with_local_disks": optTristateBool("Also migrate a running VM's local disks. Proxmox's Bulk Migrate window ticks it by default."),
			}},
	} {
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   clusterScope + "/bulk-action/guest/" + r.action,
			Description: r.desc + " It acts on the guests vms names, or on every guest of the cluster without. " +
				"The caller needs execute:vm for the VMs and execute:container for the containers it reaches (both, " +
				"without vms or for an id Nexara does not list), because the token Nexara connects with could act on any " +
				"of them. The answer is the worker's task; it ends in error when a guest failed, and its log says which. " +
				"Needs Proxmox VE " + proxmox.CapClusterBulkActions + " or newer on every node. max_workers is how many guests are handled at once (1 to 64) on every " +
				"release; Nexara spells it for the oldest node, and refuses it when a node on 9.1.2, which ignores the " +
				"older spelling, shares the cluster with an older node or one whose version is not known. Without vms " +
				"the caller also needs manage:node, as the " +
				"node's calls do.",
			Group: "Clusters",
			// Either guest permission opens the route; the handler then holds the caller
			// to the kind of each guest the call reaches (both, without vms).
			Permissions: Permissions{Alternatives: []Check{
				{Action: "execute", Resource: "vm", Scope: ScopeCluster},
				{Action: "execute", Resource: "container", Scope: ScopeCluster},
			}},
			Parameters: clusterParams(withParams(bulkCommonParams(), r.extra)),
			Handler:    r.handler,
		})
	}
}

func clusterBulkTimeout(description string) apischema.Property {
	return apischema.Property{
		Type: apischema.Integer, Optional: true, Typetext: "<integer>", Description: description,
		Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(7200.0),
	}
}
