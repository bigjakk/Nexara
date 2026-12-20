package collector

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/nodemember"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
)

// staleTaskGrace bounds how long a task_history row may stay "running" once
// Proxmox can no longer report its status (node reboot, task-log rotation)
// before we give up and mark it failed.
const staleTaskGrace = 24 * time.Hour

// vanishedExitStatus is the exit_status a task is finalized with once
// staleTaskGrace has passed with no status from Proxmox. It means "lost
// track", not "failed", and other readers match it literally: the failed-task
// alerts and the digest skip it (queries/tasks.sql), reports render it as lost
// (internal/reports), and the scheduled-task reconcile words it for the
// schedule (queries/scheduled_tasks.sql) — that last copy, and the hours it
// states, are pinned here by TestScheduleReconcileWordsTheCollectorsGiveUp.
const vanishedExitStatus = "vanished"

// errNodeNotAsked stands in for the status of a task on a node the pass does
// not ask (proxmox.AskableNodes).
var errNodeNotAsked = errors.New("node offline or not listed")

// reconcileRunningTasks updates task_history rows still marked "running" by
// polling each task's live status from Proxmox. The working set is small (the
// running tasks on the cluster — Nexara-dispatched plus the external PVE-native
// tasks ingested in Phase 4D), so one GetTaskStatus call per row per sync tick
// is cheap. Finished tasks are flipped to completed/failed and a task_update
// event is published so the activity feed refreshes.
//
// This is the source of truth that lets the UI stop polling Proxmox per entry.
//
// Not quite every running row: ListRunningTaskHistoryByCluster withholds the
// tasks of cross-cluster migrations, whose die message can carry the target
// cluster's API token and which only the migration orchestrator can scrub. The
// exclusion lives in that query and nowhere else — see its comment in
// queries/tasks.sql for why, and for what this pass gives up by not seeing
// those rows.
//
// Nor is a task polled whose node is not among the askable ones, those the
// pass's listing names and does not report offline (proxmox.AskableNodes): Proxmox
// cannot report on it until the node is back, so it waits, and ages out like
// any task Proxmox cannot report on.
func (s *Syncer) reconcileRunningTasks(ctx context.Context, client ProxmoxClient, cluster db.Cluster, askable map[string]bool) {
	rows, err := s.queries.ListRunningTaskHistoryByCluster(ctx, cluster.ID)
	if err != nil {
		s.logger.Warn("task reconcile: failed to list running tasks",
			"cluster_id", cluster.ID,
			"error", err,
		)
		return
	}

	for _, row := range rows {
		// A task is asked about on the node its UPID names, which is not
		// always row.Node: an upload's worker runs on the node that took the
		// request, whichever node the row records (proxmox.TaskNode).
		//
		// That node is what the UPID says, and the UPID can be what a caller
		// supplied (POST /api/v1/tasks); it goes to Proxmox as
		// /nodes/{node}/tasks/…, which pveproxy resolves and dials whatever
		// it names. The API refuses a non-member when the row is written, but
		// a row can predate that check, so it is checked again here: a UPID
		// that names no node, or one the cluster does not hold, is never
		// polled, and ages out through the staleTaskGrace path below like any
		// task Proxmox cannot report on. A failed lookup skips the row this
		// tick.
		node, err := proxmox.TaskNode(row.Upid)
		if err == nil {
			err = nodemember.Require(ctx, s.queries, cluster.ID, node)
		}
		if lookupErr := (*nodemember.LookupError)(nil); errors.As(err, &lookupErr) {
			s.logger.Warn("task reconcile: node membership lookup failed",
				"cluster_id", cluster.ID, "upid", row.Upid, "error", lookupErr.Err)
			continue
		}
		if err == nil && !askable[node] {
			err = errNodeNotAsked
		}
		var st *proxmox.TaskStatus
		if err == nil {
			st, err = client.GetTaskStatus(ctx, node, row.Upid)
		}
		if err != nil {
			// Task may have aged out of Proxmox's task log. If it has been
			// "running" well past any plausible lifetime, mark it failed so it
			// doesn't hang forever; otherwise leave it and retry next tick.
			if time.Since(row.StartedAt) > staleTaskGrace {
				s.finalizeTask(ctx, cluster, row.Upid, "failed", vanishedExitStatus, time.Now())
			}
			continue
		}
		if st.Status != "stopped" {
			continue // still running
		}
		status, exit := classifyTaskExit(st.ExitStatus)
		end, known := taskEndTime(ctx, client, node, row)
		s.finalizeTaskAt(ctx, cluster, row.Upid, status, exit, end, known)
	}
}

// nodeTaskFinder is the optional client call that reads a task's entry from
// the node task list, where its end time is; the status call carries none.
type nodeTaskFinder interface {
	FindNodeTask(ctx context.Context, node, upid string) (*proxmox.NodeTask, error)
}

// taskEndTime is when a stopped task ended by Proxmox's own record, so a row
// closed late (a node that was down, a missed tick) still says when the task
// ended rather than when a poll noticed. Now when Proxmox gives no end time;
// held between the row's start and now, as the node's clock is not ours. node
// is the task's own, checked by the caller (reconcileRunningTasks). known is false
// when the time is a fallback or a clamp, not Proxmox's own.
func taskEndTime(ctx context.Context, client ProxmoxClient, node string, row db.TaskHistory) (end time.Time, known bool) {
	now := time.Now()
	finder, ok := client.(nodeTaskFinder)
	if !ok {
		return now, false
	}
	task, err := finder.FindNodeTask(ctx, node, row.Upid)
	if err != nil || task == nil || task.EndTime <= 0 {
		return now, false
	}
	end = time.Unix(task.EndTime, 0)
	switch {
	case end.After(now):
		return now, false
	case end.Before(row.StartedAt):
		return row.StartedAt, false
	}
	return end, true
}

// finalizeTask flips a still-running task_history row to a terminal state and,
// when a row actually changed, publishes a task_update event.
//
// The underlying query is scoped to status='running', which means it never
// overwrites a row the migration orchestrator or DRS executor has already
// finalized. Read that narrowly: it does not make those components the winner,
// only the loser a no-op. Both sides run the same predicate, so whoever writes
// first decides the stored text. Where that mattered — the cross-cluster
// migration die message, which the orchestrator scrubs and this pass cannot —
// it is settled by keeping the row out of the caller's SELECT entirely.
//
// A task that failed (not one that vanished) first gets its entry back in the
// Activity feed, in case it was filed routine (routineTask). First, so a pass
// that stops between the two leaves the row running for the next one to retry.
func (s *Syncer) finalizeTask(ctx context.Context, cluster db.Cluster, upid, status, exitStatus string, finishedAt time.Time) {
	s.finalizeTaskAt(ctx, cluster, upid, status, exitStatus, finishedAt, false)
}

// finalizeTaskAt is finalizeTask for an end time that is Proxmox's own
// (endKnown): only then may the portal's record of the guest follow the task.
func (s *Syncer) finalizeTaskAt(ctx context.Context, cluster db.Cluster, upid, status, exitStatus string, finishedAt time.Time, endKnown bool) {
	if status == "failed" && exitStatus != vanishedExitStatus {
		if err := s.queries.ShowFailedRoutineTask(ctx, db.ShowFailedRoutineTaskParams{ClusterID: cluster.ID, Upid: upid}); err != nil {
			s.logger.Warn("task reconcile: could not show a failed task in Activity; it stays running until the next pass",
				"cluster_id", cluster.ID,
				"upid", upid,
				"error", err,
			)
			return
		}
	}
	// The portal hook follows the write in one transaction, so a failure between them
	// undoes the write and the next pass sees the task again.
	var n int64
	announce := func() {}
	err := s.inTx(ctx, func(q SyncQueries) (err error) {
		n, err = q.ReconcileTaskHistory(ctx, db.ReconcileTaskHistoryParams{
			Upid:       upid,
			Status:     status,
			ExitStatus: exitStatus,
			FinishedAt: pgtype.Timestamptz{Time: finishedAt, Valid: true},
		})
		if err != nil || n == 0 {
			return err
		}
		announce, err = s.portalGuestTaskFinished(ctx, q, cluster, upid, status, finishedAt, endKnown)
		return err
	})
	if err != nil {
		s.logger.Warn("task reconcile: failed to update task",
			"cluster_id", cluster.ID,
			"upid", upid,
			"error", err,
		)
		return
	}
	announce()
	if n > 0 && s.eventPub != nil {
		s.eventPub.ClusterEvent(ctx, cluster.ID.String(), events.KindTaskUpdate, "task", upid, status)
	}
	if n > 0 {
		s.noteFinishedTask(cluster.ID, upid)
	}
}

// classifyTaskExit maps a Proxmox task exitstatus to (status, exit_status),
// delegating the success rule to proxmox.TaskSucceeded so the collector agrees
// with the DRS/rolling/migration finalizers and the task-detail UI on every
// exit status (including "WARNINGS: N", "OK (with warnings)" and whitespace/
// case variants) — they all finalize the same status='running' row by UPID.
func classifyTaskExit(exitStatus string) (status, exit string) {
	if proxmox.TaskSucceeded(exitStatus) {
		return "completed", exitStatus
	}
	return "failed", redact.Text(exitStatus)
}
