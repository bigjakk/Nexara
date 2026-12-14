package rolling

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// nodeRAMOverhead is reserved for the OS/hypervisor on each node (2 GiB).
// Proxmox typically reserves ~1-2 GiB for the kernel and core services.
const nodeRAMOverhead int64 = 2 * 1024 * 1024 * 1024

// guestResource tracks a guest's resource allocation for capacity checking.
type guestResource struct {
	VMID        int
	Name        string
	Type        string // "qemu" or "lxc"
	Held        int64  // memory it holds now (vmMemoryHeld), as the drain counts it
	CPUs        int    // configured vCPUs
	Passthrough bool   // PCI/USB passthrough — won't be migrated
}

// nodeCapacity tracks a node's total resources and running guest allocations.
type nodeCapacity struct {
	Name          string
	MaxMem        int64 // total physical RAM
	Used          int64 // RAM in use now, ZFS ARC included
	MaxCPU        int   // total logical CPUs
	Guests        []guestResource
	MigratableMem int64 // sum of Held for non-passthrough running guests
}

// capacityTarget represents a potential migration target with its free resources.
type capacityTarget struct {
	name    string
	freeMem int64
}

// AnalyzeCapacity checks if remaining cluster nodes can absorb the workloads
// when each batch of nodes is drained during a rolling update. It simulates
// draining nodes in order (respecting parallelism) and verifies that the
// remaining nodes have enough free memory to accept migrated guests. It counts
// memory as the drain's MemoryLedger does (live use, the same reserve), so it
// warns of what the drain will likely refuse; summed maxmem exceeds RAM on a
// ballooned cluster. The drain places by score, not best fit, so it can still
// refuse a guest this passes.
//
// Returns capacity conflicts using the HAConflict type so they integrate
// seamlessly with the existing pre-flight report and frontend rendering.
func AnalyzeCapacity(
	ctx context.Context,
	client *proxmox.Client,
	nodesToDrain []string,
	parallelism int32,
) ([]HAConflict, bool, error) {
	var conflicts []HAConflict
	hasErrors := false

	// Get all cluster nodes.
	clusterNodes, err := client.GetNodes(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("get cluster nodes: %w", err)
	}

	// Build capacity map for each online node.
	nodeMap := make(map[string]*nodeCapacity, len(clusterNodes))
	for _, cn := range clusterNodes {
		if cn.Status != "online" {
			continue
		}
		nc := &nodeCapacity{
			Name:   cn.Node,
			MaxMem: cn.MaxMem,
			Used:   cn.Mem,
			MaxCPU: cn.MaxCPU,
		}

		// Get VMs on this node.
		vms, vmErr := client.GetVMs(ctx, cn.Node)
		if vmErr == nil {
			for _, vm := range vms {
				if vm.Template == 1 || (vm.Status != "running" && vm.Status != "paused") {
					continue
				}
				gr := guestResource{
					VMID: vm.VMID,
					Name: vm.Name,
					Type: "qemu",
					Held: vmMemoryHeld(vm),
					CPUs: vm.CPUs,
				}
				config, cfgErr := client.GetVMConfig(ctx, cn.Node, vm.VMID)
				if cfgErr == nil && hasPassthrough(config) {
					gr.Passthrough = true
				}
				nc.Guests = append(nc.Guests, gr)
				if !gr.Passthrough {
					nc.MigratableMem += gr.Held
				}
			}
		}

		// Get containers on this node.
		cts, ctErr := client.GetContainers(ctx, cn.Node)
		if ctErr == nil {
			for _, ct := range cts {
				if ct.Template == 1 || ct.Status != "running" {
					continue
				}
				gr := guestResource{
					VMID: ct.VMID,
					Name: ct.Name,
					Type: "lxc",
					Held: ct.Mem,
					CPUs: int(ct.CPUs),
				}
				nc.Guests = append(nc.Guests, gr)
				nc.MigratableMem += gr.Held
			}
		}

		nodeMap[cn.Node] = nc
	}

	// Process each batch of nodes (determined by parallelism).
	// With parallelism=P, up to P nodes are drained simultaneously.
	// Remaining nodes must absorb all migratable guests from the batch.
	for batchStart := 0; batchStart < len(nodesToDrain); batchStart += int(parallelism) {
		batchEnd := batchStart + int(parallelism)
		if batchEnd > len(nodesToDrain) {
			batchEnd = len(nodesToDrain)
		}
		batch := nodesToDrain[batchStart:batchEnd]

		batchSet := make(map[string]bool, len(batch))
		for _, n := range batch {
			batchSet[n] = true
		}

		// Sum migratable guest memory from this batch.
		var batchMem int64
		var batchGuests []guestResource
		for _, nodeName := range batch {
			nc, ok := nodeMap[nodeName]
			if !ok {
				continue
			}
			for _, g := range nc.Guests {
				if g.Passthrough {
					continue
				}
				batchMem += g.Held
				batchGuests = append(batchGuests, g)
			}
		}

		if batchMem == 0 {
			continue
		}

		// Calculate free capacity on remaining nodes: total RAM, less what is
		// in use and the node's reserve.
		var totalFreeMem int64
		var targets []capacityTarget

		for name, nc := range nodeMap {
			if batchSet[name] {
				continue
			}
			freeMem := nc.MaxMem - nc.Used - memoryReserve(nc.MaxMem)
			if freeMem < 0 {
				freeMem = 0
			}
			totalFreeMem += freeMem
			targets = append(targets, capacityTarget{name: name, freeMem: freeMem})
		}

		// Check 1: total memory across remaining nodes.
		if batchMem > totalFreeMem {
			batchLabel := strings.Join(batch, ", ")
			deficit := batchMem - totalFreeMem
			conflicts = append(conflicts, HAConflict{
				Source:   "capacity",
				RuleName: "memory",
				Type:     "insufficient_memory",
				Severity: "error",
				Message: fmt.Sprintf(
					"Insufficient memory to drain node(s) %s: guests hold %s but remaining nodes only have %s free (short by %s; each node keeps the larger of 5%% and 2 GiB)",
					batchLabel,
					formatBytes(batchMem),
					formatBytes(totalFreeMem),
					formatBytes(deficit),
				),
				Node: batch[0],
			})
			hasErrors = true
		}

		// Check 2: place the guests, largest first, each on the node with the
		// most room, and take what it holds off that node: three 10 GiB guests
		// do not fit two nodes with 15 GiB free each, though each fits alone.
		slices.SortStableFunc(batchGuests, func(a, b guestResource) int { return cmp.Compare(b.Held, a.Held) })
		for _, g := range batchGuests {
			var roomiest *capacityTarget
			for i := range targets {
				if roomiest == nil || targets[i].freeMem > roomiest.freeMem {
					roomiest = &targets[i]
				}
			}
			if roomiest == nil {
				break
			}
			maxTargetFree := roomiest.freeMem
			if maxTargetFree >= g.Held {
				roomiest.freeMem -= g.Held
				continue
			}
			label := guestTypeLabel(g.Type)
			gNode := findGuestNodeInBatch(g.VMID, batch, nodeMap)
			conflicts = append(conflicts, HAConflict{
				Source:   "capacity",
				RuleName: "memory",
				Type:     "guest_too_large",
				Severity: "error",
				VMID:     g.VMID,
				VMName:   g.Name,
				Message: fmt.Sprintf(
					"%s %d (%s) holds %s memory but no remaining node has that much free once the larger guests are placed (most left: %s)",
					label, g.VMID, g.Name,
					formatBytes(g.Held),
					formatBytes(maxTargetFree),
				),
				Node: gNode,
			})
			hasErrors = true
		}
	}

	return conflicts, hasErrors, nil
}

// findGuestNodeInBatch finds which batch node a guest belongs to.
func findGuestNodeInBatch(vmid int, batch []string, nodeMap map[string]*nodeCapacity) string {
	for _, n := range batch {
		nc, ok := nodeMap[n]
		if !ok {
			continue
		}
		for _, g := range nc.Guests {
			if g.VMID == vmid {
				return n
			}
		}
	}
	return ""
}

func formatBytes(b int64) string {
	const gib = 1024 * 1024 * 1024
	if b >= gib {
		return fmt.Sprintf("%.1f GiB", float64(b)/float64(gib))
	}
	const mib = 1024 * 1024
	return fmt.Sprintf("%.0f MiB", float64(b)/float64(mib))
}

func guestTypeLabel(t string) string {
	if t == "lxc" {
		return "CT"
	}
	return "VM"
}
