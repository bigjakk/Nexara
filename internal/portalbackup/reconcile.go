package portalbackup

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/backuparchive"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/pbstie"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// RunReconcile is one pass of the reconcile loop (every 15 seconds, on the leader only). It settles
// what the portal started, from the database:
//   - a claim with no task for ten minutes is lost (failed, dispatch_lost);
//   - a running backup follows its task_history row: failed -> failed, done -> matched to its volume
//     in the inventory (present, then rotation) or, when none shows, waiting, then failed/not_found;
//   - a deleting row follows its delete task: done -> deleted, failed or no task -> present again;
//   - a present row whose backup neither inventory lists any more is gone;
//   - the rotations that could not finish are tried again.
//
// Of a container's backup whose task runs on, it asks Proxmox, and stops one that takes too long.
func (e *Engine) RunReconcile(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			e.logger.Error("portal backup reconcile panicked", "panic", r)
		}
	}()
	rows, err := e.q.ListOpenPortalBackups(ctx)
	if err != nil {
		e.logger.Error("portal backup reconcile: listing the open backups failed", "error", err)
		return
	}
	var containers []db.ListOpenPortalBackupsRow // their backups that still run
	for _, r := range rows {
		rowCtx, cancel := context.WithTimeout(ctx, rowBudget)
		if e.reconcileRow(rowCtx, r) && r.GuestType == portal.GuestLXC {
			containers = append(containers, r)
		}
		cancel()
	}
	e.forgetEnded(containers)
	perCluster(ctx, e, containers, func(r db.ListOpenPortalBackupsRow) uuid.UUID { return r.ClusterID }, e.stopOverrun)
	e.reconcileGone(ctx)
	e.reconcileRotations(ctx)
}

// perCluster runs fn on every row, a cluster's one after another and the clusters side by side, so one that
// stops answering holds back no other.
func perCluster[T any](ctx context.Context, e *Engine, rows []T, cluster func(T) uuid.UUID, fn func(context.Context, T)) {
	byCluster := map[uuid.UUID][]T{}
	for _, r := range rows {
		byCluster[cluster(r)] = append(byCluster[cluster(r)], r)
	}
	var wg sync.WaitGroup
	for _, rs := range byCluster {
		wg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					e.logger.Error("portal backups: a pass panicked on a cluster", "panic", r)
				}
			}()
			for _, r := range rs {
				rowCtx, cancel := context.WithTimeout(ctx, rowBudget)
				fn(rowCtx, r)
				cancel()
			}
		})
	}
	wg.Wait()
}

// reconcileRow settles a row as far as the database tells, and reports whether its backup may still run.
func (e *Engine) reconcileRow(ctx context.Context, r db.ListOpenPortalBackupsRow) (runs bool) {
	now := e.now()
	switch r.State {
	case stateStarting:
		if r.Upid == "" && now.Sub(r.UpdatedAt) > startingLostAfter {
			e.failRow(ctx, r, stateStarting, failDispatchLost, "unknown", time.Time{})
		}
	case stateRunning:
		return e.reconcileRunning(ctx, r)
	case stateDeleting:
		e.reconcileDeleting(ctx, r)
	}
	return false
}

// failRow ends a backup that will not be present, and audits it. ended is the task's end when known.
func (e *Engine) failRow(ctx context.Context, r db.ListOpenPortalBackupsRow, from, reason, outcome string, ended time.Time) {
	p := db.FailPortalBackupParams{ID: r.ID, FromState: from, Failure: reason}
	if !ended.IsZero() {
		p.TaskEndedAt = pgtype.Timestamptz{Time: ended, Valid: true}
	}
	if _, err := e.q.FailPortalBackup(ctx, p); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) { // another replica settled it
			e.logger.Error("portal backup reconcile: failing a backup failed", "backup_id", r.ID, "error", err)
		}
		return
	}
	// A failed task has its own failed task row, and a task that succeeded but left no backup to find
	// needs no second one: only a call nothing else tells the story of is audited.
	if reason == failDispatchLost {
		e.audit(ctx, creator(r.CreatedBy, r.Scheduled), r.ClusterID, r.GuestType, e.vmRowID(ctx, r.ClusterID, r.Vmid), r.Vmid, "backup_created_failed",
			map[string]any{"outcome": outcome, "reason": reason, "scheduled": r.Scheduled, "machine_id": r.MachineID.String()})
	}
}

// creator is the actor a backup's row stands for: the person who asked, else the system.
func creator(by pgtype.UUID, scheduled bool) Actor {
	if by.Valid && !scheduled {
		return Actor{UserID: by.Bytes}
	}
	return Actor{System: true}
}

func (e *Engine) reconcileRunning(ctx context.Context, r db.ListOpenPortalBackupsRow) (runs bool) {
	now := e.now()
	th, err := e.q.GetTaskByUpid(ctx, r.Upid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if now.Sub(r.CreatedAt) > noTaskAfter { // the task was never recorded, and has had its time
				e.failRow(ctx, r, stateRunning, failDispatchLost, "unknown", time.Time{})
				return false
			}
			return true
		}
		e.logger.Warn("portal backup reconcile: reading a backup's task failed", "backup_id", r.ID, "error", err)
		return true
	}
	succeeded, done, ended := taskOutcome(th)
	switch {
	case !done:
		return true
	case !succeeded:
		reason := failTask
		if run, _ := e.runOf(r.ID); run.stopped {
			reason = failTooLong
		}
		e.failRow(ctx, r, stateRunning, reason, "failed", ended)
	default:
		e.match(ctx, r, ended)
	}
	return false
}

// taskOutcome reads a backup's task row: done once it ended, whether it succeeded, and when it ended.
func taskOutcome(th db.TaskHistory) (succeeded, done bool, ended time.Time) {
	switch th.Status {
	case "completed":
		succeeded = true
	case "failed":
	case "stopped":
		succeeded = proxmox.TaskSucceeded(th.ExitStatus)
	default: // still running
		return false, false, time.Time{}
	}
	ended = th.UpdatedAt
	if th.FinishedAt.Valid {
		ended = th.FinishedAt.Time
	}
	return succeeded, true, ended
}

// match settles a finished backup task (PLAN-P4 Decision 5) by the backups candidatesFor finds:
// exactly one is present; none waits, then fails as not_found; several fail as ambiguous. It makes
// no Proxmox call.
func (e *Engine) match(ctx context.Context, r db.ListOpenPortalBackupsRow, ended time.Time) {
	found, waiting, err := e.candidatesFor(ctx, r, ended)
	if err != nil {
		e.logger.Warn("portal backup reconcile: matching a backup failed", "backup_id", r.ID, "error", err)
		return
	}
	if waiting && e.now().Sub(ended) <= notFoundAfter {
		return // not decided until every noted backup in the window has been read
	}
	switch len(found) {
	case 0:
		if e.now().Sub(ended) > notFoundAfter {
			e.failRow(ctx, r, stateRunning, failNotFound, "unknown", ended)
		}
	case 1:
		c := found[0]
		_, err := e.q.MarkPortalBackupPresent(ctx, db.MarkPortalBackupPresentParams{
			ID: r.ID, KeyNode: c.Key.Node, Volid: c.Key.Volid, Ctime: c.Key.Ctime, Size: c.Key.Size,
			TaskEndedAt: pgtype.Timestamptz{Time: ended, Valid: true},
		})
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				e.logger.Warn("portal backup reconcile: marking a backup present failed", "backup_id", r.ID, "error", err)
			}
			return
		}
		e.rotate(ctx, db.ListUnrotatedPortalBackupsRow{ID: r.ID, MachineID: r.MachineID, ClusterID: r.ClusterID,
			PresentAt: pgtype.Timestamptz{Time: e.now(), Valid: true}, DetachedAt: r.DetachedAt}, true)
	default:
		e.failRow(ctx, r, stateRunning, failAmbiguous, "unknown", ended)
	}
}

// candidatesFor is every backup a finished task can have made: found in the inventory by storage,
// node, time, the portal's notes and a facts row read ok with the machine's uid, that no other row of
// the cluster already names. waiting is true while a noted backup in the window has its facts unread.
// It writes nothing: match settles the row by it, and Marks shows the backup before match has run.
func (e *Engine) candidatesFor(ctx context.Context, r db.ListOpenPortalBackupsRow, ended time.Time) (found []backuparchive.Candidate, waiting bool, err error) {
	cands, err := backuparchive.Candidates(ctx, e.q, r.ClusterID,
		[]backuparchive.Scope{{VMID: r.Vmid, GuestType: r.GuestType, TenureStarted: r.TenureStartedAt}}, []string{r.Storage})
	if err != nil {
		return nil, false, fmt.Errorf("list the candidates: %w", err)
	}
	used, err := e.q.ListPortalBackupVolumesInUse(ctx, db.ListPortalBackupVolumesInUseParams{ClusterID: r.ClusterID, Storage: r.Storage})
	if err != nil {
		return nil, false, fmt.Errorf("list the volumes in use: %w", err)
	}
	taken := make(map[[2]string]bool, len(used))
	for _, u := range used {
		taken[[2]string{u.KeyNode, u.Volid}] = true
	}
	start := r.CreatedAt
	if t, ok := proxmox.UPIDStartTime(r.Upid); ok {
		start = time.Unix(t, 0)
	}
	from, to := start.Add(-matchSkewBefore), ended.Add(matchSkewAfter)

	// Only a backup carrying the notes the portal's vzdump writes can be the portal's: the provider's
	// own job may have backed this guest up to the same storage in the same window (ours can queue
	// behind it on the node's vzdump lock).
	noted, err := e.q.ListPortalBackupNotedVolumes(ctx, db.ListPortalBackupNotedVolumesParams{
		ClusterID: r.ClusterID, Storage: r.Storage, Vmid: r.Vmid, BackupType: portal.PBSBackupType(r.GuestType),
		Since: r.TenureStartedAt.Add(portal.BackupClockSkew).Unix()})
	if err != nil {
		return nil, false, fmt.Errorf("list the noted backups: %w", err)
	}
	isNoted := make(map[[2]string]bool, len(noted))
	for _, n := range noted {
		if n.Volid == "" { // a PBS snapshot: its volume id is built as a restore builds it
			n.Volid = pbstie.SnapshotVolume(r.Storage, portal.PBSBackupType(r.GuestType), n.BackupID, n.BackupTime)
		}
		isNoted[[2]string{n.Node, n.Volid}] = true
	}

	for _, c := range cands {
		switch {
		case c.Storage != r.Storage, !c.Shared && c.Node != r.Node:
		case c.Time.Before(from), c.Time.After(to):
		case c.GuestType != r.GuestType:
		case !isNoted[[2]string{c.Key.Node, c.Key.Volid}]:
		case taken[[2]string{c.Key.Node, c.Key.Volid}]:
		case c.Fact == nil, c.Fact.State != portal.FactsOK:
			waiting = true // its facts are not read yet: it may still turn out to be ours
		case r.PveUid == "", c.Fact.Uid != r.PveUid, c.Fact.GuestType != r.GuestType:
		default:
			found = append(found, c)
		}
	}
	return found, waiting, nil
}

func (e *Engine) reconcileDeleting(ctx context.Context, r db.ListOpenPortalBackupsRow) {
	now := e.now()
	back := func() {
		if _, err := e.q.RevertPortalBackupDelete(ctx, r.ID); err != nil {
			e.logger.Error("portal backup reconcile: putting a backup back failed", "backup_id", r.ID, "error", err)
		}
	}
	if r.DeleteUpid == "" {
		if now.Sub(r.UpdatedAt) > deleteStaleAfter { // the call was lost or never made; the gone check settles it if it went through
			back()
		}
		return
	}
	th, err := e.q.GetTaskByUpid(ctx, r.DeleteUpid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if now.Sub(r.UpdatedAt) > noTaskAfter {
				back()
			}
			return
		}
		e.logger.Warn("portal backup reconcile: reading a delete's task failed", "backup_id", r.ID, "error", err)
		return
	}
	succeeded := false
	switch th.Status {
	case "completed":
		succeeded = true
	case "failed":
	case "stopped":
		succeeded = proxmox.TaskSucceeded(th.ExitStatus)
	default:
		return
	}
	if succeeded {
		if _, err := e.q.SettlePortalBackupDeleted(ctx, db.SettlePortalBackupDeletedParams{ID: r.ID}); err != nil {
			e.logger.Error("portal backup reconcile: settling a delete failed", "backup_id", r.ID, "error", err)
		}
		return
	}
	back()
	if !r.DeletedBy.Valid {
		// A rotation's delete task failed: this trigger's rotation is given up, not re-sent every pass.
		// The next new backup's rotation may try again.
		if _, err := e.q.SetMachinePortalBackupsRotated(ctx, r.MachineID); err != nil {
			e.logger.Error("portal backup reconcile: giving up a rotation failed", "backup_id", r.ID, "error", err)
			return
		}
		e.logger.Warn("portal backup reconcile: a rotation's delete failed, the rotation is given up", "backup_id", r.ID, "machine_id", r.MachineID)
	}
}

// reconcileGone settles present rows whose backup has left both inventories (PLAN-P4 Decision 9). The
// query only sees a storage whose listing is healthy, so a listing that failed never reads as gone.
func (e *Engine) reconcileGone(ctx context.Context) {
	ids, err := e.q.ListGonePortalBackups(ctx, e.now().Add(-goneAfter))
	if err != nil {
		e.logger.Warn("portal backup reconcile: the gone check failed", "error", err)
		return
	}
	for _, id := range ids {
		if _, err := e.q.MarkPortalBackupGone(ctx, id); err != nil {
			e.logger.Warn("portal backup reconcile: marking a backup gone failed", "backup_id", id, "error", err)
			continue
		}
		e.forget(id)
		e.logger.Info("portal backup reconcile: a backup is no longer in the inventory", "backup_id", id)
	}
}

// reconcileRotations tries again the rotations that could not finish.
func (e *Engine) reconcileRotations(ctx context.Context) {
	rows, err := e.q.ListUnrotatedPortalBackups(ctx)
	if err != nil {
		e.logger.Warn("portal backup reconcile: listing the rotations failed", "error", err)
		return
	}
	perCluster(ctx, e, rows, func(u db.ListUnrotatedPortalBackupsRow) uuid.UUID { return u.ClusterID },
		func(ctx context.Context, u db.ListUnrotatedPortalBackupsRow) { e.rotate(ctx, u, false) })
}
