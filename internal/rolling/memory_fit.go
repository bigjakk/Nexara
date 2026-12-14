package rolling

import (
	"errors"
	"fmt"

	"github.com/bigjakk/nexara/internal/drs"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// ErrNoMemoryTarget: no candidate has the free memory a guest needs. Sending it
// anyway can OOM-kill the incoming migration and a resident guest with it.
var ErrNoMemoryTarget = errors.New("no target node has enough free memory")

// MemoryLedger is each online node's RAM in use, read once when a drain starts
// and moved along as the drain migrates guests, so the next pick sees the
// guests already sent. It counts live usage, not configured maxmem: clusters
// overcommit with ballooning, and the sum of maxmem already exceeds physical
// RAM on healthy nodes. Proxmox counts ZFS ARC as used (memused = total -
// MemAvailable), so a ZFS node looks fuller than it is. A nil ledger checks
// nothing.
type MemoryLedger map[string]*nodeMemory

type nodeMemory struct{ total, used int64 }

// NewMemoryLedger reads the nodes' live usage from a GET /nodes listing. A node
// that reports no total is left out, and is never refused for memory.
func NewMemoryLedger(nodes []proxmox.NodeListEntry) MemoryLedger {
	l := make(MemoryLedger, len(nodes))
	for _, n := range nodes {
		if n.Status == "online" && n.MaxMem > 0 {
			l[n.Node] = &nodeMemory{total: n.MaxMem, used: n.Mem}
		}
	}
	return l
}

// memoryReserve is the RAM a node keeps for itself: the pre-flight's 2 GiB, or
// 5% of the node on a large one, where ZFS ARC and the host's own use grow.
func memoryReserve(total int64) int64 {
	return max(nodeRAMOverhead, total/20)
}

// free is what node can still take; ok is false when the ledger has no figure.
func (l MemoryLedger) free(node string) (free int64, ok bool) {
	m, ok := l[node]
	if !ok {
		return 0, false
	}
	return m.total - m.used - memoryReserve(m.total), true
}

// MoveGuest books guest's memory from source to target. Call it before the
// guest's workload entry leaves source: that entry is where its size is read.
func (l MemoryLedger) MoveGuest(workloads map[string][]drs.Workload, guest GuestSnapshot, source, target string) {
	need := guestMemoryNeed(workloads, guest, source)
	if m, ok := l[source]; ok {
		m.used -= need
	}
	if m, ok := l[target]; ok {
		m.used += need
	}
}

// guestMemoryNeed is the memory guest holds on source now, which is what a
// migration lands on the target; 0 when it is not in the workload map.
func guestMemoryNeed(workloads map[string][]drs.Workload, guest GuestSnapshot, source string) int64 {
	for _, w := range workloads[source] {
		if w.VMID == guest.VMID && w.Type == guest.Type {
			return w.Mem
		}
	}
	return 0
}

// vmMemoryHeld is what a running VM holds on its node. Mem is the guest's own
// figure when its balloon driver reports one, and that can be below what the
// QEMU process holds; memhost is the host's view (PVE 9; absent before).
func vmMemoryHeld(vm proxmox.VirtualMachine) int64 {
	return max(vm.Mem, vm.MemHost)
}

func memoryShortError(guest GuestSnapshot, need int64, bestNode string, bestFree int64) error {
	return fmt.Errorf("%w: %s %d needs %s, the most any allowed node has free beyond its reserve is %s (%s; ZFS ARC, if any, counts as used)",
		ErrNoMemoryTarget, guestTypeLabel(guest.Type), guest.VMID,
		formatBytes(need), formatBytes(max(bestFree, 0)), bestNode)
}
