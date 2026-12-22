package portalbackup

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// vzdump reads a container file by file, and for Proxmox Backup Server the holes of a sparse file too: one
// empty file of many terabytes would let a customer hold the node's vzdump lock for days, and with it every
// other backup of the node, the provider's included.
const (
	runLimitBase  = time.Hour
	runLimitPerGB = 3 * time.Minute
	runLimitMax   = 12 * time.Hour
)

// runLimit is how long a container's backup may run, by the size of the volumes it reads: the longest when
// one of them is unknown.
func runLimit(disks map[string]portal.DiskFact) time.Duration {
	limit := runLimitBase
	for _, d := range disks {
		if d.Path || !d.Backup {
			continue
		}
		gb := (d.Size + 1<<30 - 1) >> 30
		if d.Size == 0 || gb >= int64(runLimitMax/runLimitPerGB) {
			return runLimitMax
		}
		limit += time.Duration(gb) * runLimitPerGB
	}
	return min(limit, runLimitMax)
}

// containerRun is what the engine remembers of a container's backup that has begun.
type containerRun struct {
	stopAt  time.Time
	stopped bool // the engine has stopped it
}

// stopOverrun stops a container's backup that has run too long. Its time counts from the first pass that
// finds it begun: before that vzdump waits for the node's lock, which is not the customer's doing. The row
// is settled as the task's own end is recorded.
func (e *Engine) stopOverrun(ctx context.Context, r db.ListOpenPortalBackupsRow) {
	run, begun := e.runOf(r.ID)
	if begun && e.now().Before(run.stopAt) {
		return
	}
	// The container is on that node too: its backup lock keeps it there.
	node, err := proxmox.TaskNode(r.Upid)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	c, err := e.client(ctx, r.ClusterID)
	if err != nil {
		e.logger.Warn("portal backups: no client to look after a container's backup", "backup_id", r.ID, "error", err)
		return
	}
	if !begun {
		log, err := c.GetTaskLog(ctx, node, r.Upid, 0)
		if err != nil {
			e.logger.Warn("portal backups: reading the log of a container's backup failed", "backup_id", r.ID, "error", err)
			return
		}
		if slices.ContainsFunc(log, func(l proxmox.TaskLogEntry) bool { return strings.Contains(l.T, "Starting Backup of VM") }) {
			limit := runLimitMax
			if cfg, err := c.GetCTConfig(ctx, node, int(r.Vmid)); err == nil {
				limit = runLimit(portal.FactsFromLive(cfg, portal.GuestLXC).Disks)
			}
			e.setRun(r.ID, containerRun{stopAt: e.now().Add(limit)})
		}
		return
	}
	if err := c.StopNodeTask(ctx, node, r.Upid); err != nil { // the next pass tries again
		e.logger.Warn("portal backups: stopping a container's backup that runs too long failed", "backup_id", r.ID, "error", err)
		return
	}
	if run.stopped {
		return
	}
	run.stopped = true
	e.setRun(r.ID, run)
	// Not an action of the customer's Activity, which shows the failed backup.
	e.audit(ctx, Actor{System: true}, r.ClusterID, r.GuestType, e.vmRowID(ctx, r.ClusterID, r.Vmid), r.Vmid, "backup_stopped",
		map[string]any{"reason": failTooLong, "node": node, "scheduled": r.Scheduled, "machine_id": r.MachineID.String()})
}

func (e *Engine) runOf(id uuid.UUID) (containerRun, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	return run, ok
}

func (e *Engine) setRun(id uuid.UUID, run containerRun) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.runs[id] = run
}

// forgetEnded drops what is remembered of backups that no longer run.
func (e *Engine) forgetEnded(running []db.ListOpenPortalBackupsRow) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id := range e.runs {
		if !slices.ContainsFunc(running, func(r db.ListOpenPortalBackupsRow) bool { return r.ID == id }) {
			delete(e.runs, id)
		}
	}
}
