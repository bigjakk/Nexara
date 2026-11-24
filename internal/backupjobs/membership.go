// Package backupjobs answers which of a cluster's backup jobs cover a guest,
// by Proxmox's own rule: each job's included_volumes, which applies its all,
// exclude, pool, node and vmid settings. Nexara keeps no copy of the jobs; a
// cluster's answer is read live and kept for a short while (Cache).
package backupjobs

import (
	"context"
	"fmt"
	"slices"

	"golang.org/x/sync/errgroup"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// Client is the part of the Proxmox client a read needs.
type Client interface {
	ListBackupJobs(ctx context.Context) ([]proxmox.BackupJob, error)
	BackupJobGuests(ctx context.Context, id string) ([]proxmox.BackupJobGuest, error)
}

// Membership is a cluster's backup jobs and the guests each covers.
type Membership struct {
	Jobs   []proxmox.BackupJob
	guests map[string][]int // job id → the VMIDs it covers
}

// Enabled reports whether a job runs: Proxmox treats a job that never set
// enabled as on.
func Enabled(j proxmox.BackupJob) bool {
	return j.Enabled == nil || *j.Enabled != 0
}

// JobsOf lists the jobs that cover vmid, enabled or not, in Proxmox's order.
func (m Membership) JobsOf(vmid int) []proxmox.BackupJob {
	out := []proxmox.BackupJob{}
	for _, j := range m.Jobs {
		if slices.Contains(m.guests[j.ID], vmid) {
			out = append(out, j)
		}
	}
	return out
}

// InEnabledJob reports whether a job that runs covers vmid.
func (m Membership) InEnabledJob(vmid int) bool {
	return slices.ContainsFunc(m.JobsOf(vmid), Enabled)
}

// readFanOut bounds how many jobs' guests a read asks for at once.
const readFanOut = 4

// Read lists a cluster's backup jobs and asks Proxmox which guests each
// covers, a few jobs at a time. One job that cannot be read fails the whole
// answer: a partial one would call a guest of that job unscheduled.
func Read(ctx context.Context, client Client) (Membership, error) {
	jobs, err := client.ListBackupJobs(ctx)
	if err != nil {
		return Membership{}, err
	}
	vmids := make([][]int, len(jobs))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(readFanOut)
	for i, j := range jobs {
		g.Go(func() error {
			guests, err := client.BackupJobGuests(gctx, j.ID)
			if err != nil {
				return fmt.Errorf("backup job %s: %w", j.ID, err)
			}
			ids := make([]int, 0, len(guests))
			for _, guest := range guests {
				ids = append(ids, int(guest.VMID))
			}
			vmids[i] = ids
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return Membership{}, err
	}
	m := Membership{Jobs: jobs, guests: make(map[string][]int, len(jobs))}
	for i, j := range jobs {
		m.guests[j.ID] = vmids[i]
	}
	return m, nil
}
