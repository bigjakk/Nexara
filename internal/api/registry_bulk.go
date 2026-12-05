package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// registerNodeBulkEndpoints declares a node's Wake-on-LAN and its bulk guest
// actions (Nodes.pm: wakeonlan, startall, stopall, suspendall, migrateall).
func registerNodeBulkEndpoints(reg *Registry, h *handlers.NodeHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/wakeonlan",
		Description: "Send a Wake-on-LAN packet to a node that is off, from the node Nexara is connected to, " +
			"using the MAC address stored in the target's options. Answers that MAC address. Proxmox refuses " +
			"a node without a stored MAC and the node that receives the call (it cannot wake itself): both " +
			"answer 400 with Proxmox's sentence.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.WakeNode,
	})

	for _, r := range []struct {
		action, name, desc string
		handler            Handler
		extra              apischema.Properties
	}{
		{"startall", "Start", "Start the guests of a node, in the task Proxmox's Bulk Start runs. Guests that Proxmox " +
			"keeps under HA are left to HA unless vms names them. The task ends OK although a guest failed to " +
			"start: its log says which.", h.StartAllGuests, apischema.Properties{
			"force": optTristateBool("Also start guests whose Start at boot is off. Proxmox's own default is off; " +
				"its Bulk Start window sends it on."),
		}},
		{"stopall", "Shut down", "Shut down the guests of a node, in the task Proxmox's Bulk Shutdown runs. Guests " +
			"under HA are left to HA unless vms names them. The task ends OK although a guest failed to stop: " +
			"its log says which.", h.StopAllGuests, apischema.Properties{
			"force_stop": optTristateBool("Stop a guest that has not shut down in time. Proxmox's default is on."),
			"timeout": bulkInt(0, 7200, "Seconds a guest gets to shut down before it is stopped (when "+
				"force_stop is on). Proxmox's default is 180."),
		}},
		{"suspendall", "Suspend", "Suspend the VMs of a node to disk (hibernate), in one task. Containers cannot " +
			"be suspended. Needs Proxmox VE " + proxmox.CapNodeSuspendAll + " or newer on the node.",
			h.SuspendAllGuests, nil},
		{"migrateall", "Migrate", "Migrate the guests of a node to another node, in one task. Running containers " +
			"are migrated in restart mode. It moves HA-managed guests and templates too, all to the one target, with " +
			"no HA or DRS placement. Without max_workers Proxmox needs the datacenter's own max_workers, and " +
			"answers 502 when none is set.", h.MigrateAllGuests, apischema.Properties{
			"target": requiredNode("Node to migrate the guests to; not the node they leave."),
			"with_local_disks": optTristateBool("Also migrate a running VM's local disks. Proxmox's Bulk " +
				"Migrate window ticks it by default; unset, Proxmox refuses such a VM."),
		}},
	} {
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   nodeScope + "/:node_name/" + r.action,
			Description: r.desc + " It acts on the guests vms names, or on every guest it can pick without. " +
				"manage:node is the gate; the caller also needs execute:vm for the VMs and execute:container " +
				"for the containers it reaches (both, without vms or for an id Nexara does not know), " +
				"because the token Nexara connects with could power any of them. " + bulkWorkersText,
			Group:       "Nodes",
			Permissions: clusterCheck("manage", "node"),
			Parameters:  nodeParams(withParams(bulkCommonParams(), r.extra)),
			Handler:     r.handler,
		})
	}
}

const bulkWorkersText = "max_workers is how many guests are handled at once (1 to 64), from Proxmox VE " +
	proxmox.CapNodeBulkMaxWorkers + "; on an older node only Migrate takes it."

// bulkCommonParams are the parameters all four node bulk calls take.
func bulkCommonParams() apischema.Properties {
	return apischema.Properties{
		"vms": {
			Type:     apischema.Array,
			Optional: true,
			Items: &apischema.Property{
				Type: apischema.Integer, Minimum: apischema.Ptr(100.0), Maximum: apischema.Ptr(999999999.0),
				Typetext: "<vmid>",
			},
			MinLength:   apischema.Ptr(1),
			MaxLength:   apischema.Ptr(1000),
			Typetext:    "<vmid>[,<vmid>…]",
			Description: "Only these guests (Proxmox VMIDs), at least one. Leave it out to act on every guest the call picks; an empty list is refused.",
		},
		"max_workers": bulkInt(1, 64, "Guests handled at once; Proxmox's own choice when omitted."),
	}
}

func bulkInt(minimum, maximum float64, description string) apischema.Property {
	return apischema.Property{
		Type: apischema.Integer, Optional: true, Typetext: "<integer>", Description: description,
		Minimum: apischema.Ptr(minimum), Maximum: apischema.Ptr(maximum),
	}
}
