package rolling

import (
	"context"
	"fmt"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// migrateParams is the request of every migration a job sends, the drain's and
// the restore's. with_local_disks is sent for every guest, as Proxmox's bulk
// migrate does: it lets a running VM's local disks move and changes nothing for
// any other VM, and MigrateCT does not send it.
func migrateParams(job db.RollingUpdateJob, target string, online bool) proxmox.MigrateParams {
	return proxmox.MigrateParams{Target: target, Online: online, WithLocalDisks: job.WithLocalDisks}
}

// AnalyzeLocalDisks is the pre-flight of a job with local disk migration off: it
// names each running VM on the nodes to drain that has local disks, whose live
// migration Proxmox refuses without with-local-disks, unless HA manages it: HA's
// migrate always sends it (pve-ha-manager PVEVM.pm), and HA manages none while
// a disarm in ignore mode lasts (proxmox.HAResourcesIgnored). A node or VM that
// cannot be read is left out, as the check only warns.
func AnalyzeLocalDisks(ctx context.Context, client *proxmox.Client, nodesToDrain []string) []HAConflict {
	managed := map[string]bool{}
	if resources, err := client.GetHAResources(ctx); err == nil {
		if status, err := client.GetHAStatus(ctx); err != nil || !proxmox.HAResourcesIgnored(status) {
			for _, r := range resources {
				managed[r.SID] = r.Managed()
			}
		}
	}
	var conflicts []HAConflict
	for _, node := range nodesToDrain {
		vms, err := client.GetVMs(ctx, node)
		if err != nil {
			continue
		}
		for _, vm := range vms {
			if vm.Template == 1 || (vm.Status != "running" && vm.Status != "paused") ||
				managed[fmt.Sprintf("vm:%d", vm.VMID)] {
				continue
			}
			pre, err := client.GetVMMigratePreconditions(ctx, node, vm.VMID)
			if err != nil || !pre.LiveLocalDisks() {
				continue
			}
			conflicts = append(conflicts, HAConflict{
				Source:   "local_disks",
				Type:     "local_disks",
				Severity: "warning",
				VMID:     vm.VMID,
				VMName:   vm.Name,
				Message: fmt.Sprintf("VM %d (%s) has local disks: with local disk migration off, Proxmox refuses "+
					"to move it off %s while it runs", vm.VMID, vm.Name, node),
				Node: node,
			})
		}
	}
	return conflicts
}
