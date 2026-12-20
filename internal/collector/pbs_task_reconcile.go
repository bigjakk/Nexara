package collector

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsReconcileRows bounds the tasks one pass asks PBS about, oldest first.
const pbsReconcileRows = 50

// reconcilePBSTasks settles the tasks Nexara started on server (trackPBSTask)
// from PBS's own status of each, as reconcileRunningTasks does for a cluster's:
// one read per running row, sequentially, under the pass's context. A PBS task
// is asked about on the one node PBS has ("localhost"), and the task's UPID is
// all the read needs.
//
// A task that PBS says stopped is settled with its exit text and PBS's end
// time. One whose status cannot be read stays running until staleTaskGrace,
// then ends as vanished. A server that stops answering mid-pass keeps its
// tasks running (the next pass reads PBS's own verdict) and ends the pass; only
// a certificate that no longer matches the pin ends a task, as outcome unknown,
// since no read succeeds until the operator trusts the new certificate.
func (s *Syncer) reconcilePBSTasks(ctx context.Context, server db.PbsServer, client PBSProxmoxClient) {
	rows, err := s.queries.ListRunningPBSTaskHistory(ctx, db.ListRunningPBSTaskHistoryParams{
		PbsServerID: pgtype.UUID{Bytes: server.ID, Valid: true}, RowLimit: pbsReconcileRows,
	})
	if err != nil {
		s.logger.Warn("PBS task reconcile: failed to list running tasks", "pbs_id", server.ID, "error", err)
		return
	}
	for _, row := range rows {
		st, err := client.GetTaskStatus(ctx, row.Upid)
		if err != nil {
			if proxmox.IsCertificateMismatch(err) {
				s.finalizePBSTask(ctx, server, row, "failed", proxmox.PBSOutcomeUnknownExit, time.Now())
				return
			}
			if errors.Is(err, proxmox.ErrConnectionFailed) {
				return // the server dropped mid-pass: the tasks stay running, and the next pass reads PBS's verdict
			}
			// A refused or malformed status read (PBS answers "unknown" for a task it no longer
			// holds): give up on one that has run past any plausible lifetime.
			if time.Since(row.StartedAt) > staleTaskGrace {
				s.finalizePBSTask(ctx, server, row, "failed", vanishedExitStatus, time.Now())
			}
			continue
		}
		if st.Status != "stopped" {
			continue // still running
		}
		// PBS's "unknown" is not success, so it is stored failed, with that exit text.
		status, exit := classifyTaskExit(st.ExitStatus)
		s.finalizePBSTask(ctx, server, row, status, exit, pbsTaskEndTime(st, row))
	}
}

// settleTasksOfFailedPass settles the server's running tasks when its pass
// failed, which never reaches reconcilePBSTasks. A certificate that no longer
// matches the pin ends them as outcome unknown: no read of the server will
// succeed until the operator trusts the new certificate. Any other failure
// (the server unreachable) keeps them running, since the real outcome is read
// once it answers, until its passes have failed for staleTaskGrace in a row:
// then they end as vanished, as a task whose status cannot be read does.
func (s *Syncer) settleTasksOfFailedPass(ctx context.Context, server db.PbsServer, passErr error) {
	exit := proxmox.PBSOutcomeUnknownExit
	if !proxmox.IsCertificateMismatch(passErr) {
		if s.pbsOutages.failingFor(server.ID) <= staleTaskGrace {
			return
		}
		exit = vanishedExitStatus
	}
	rows, err := s.queries.ListRunningPBSTaskHistory(ctx, db.ListRunningPBSTaskHistoryParams{
		PbsServerID: pgtype.UUID{Bytes: server.ID, Valid: true}, RowLimit: pbsReconcileRows,
	})
	if err != nil {
		s.logger.Warn("PBS task reconcile: failed to list running tasks", "pbs_id", server.ID, "error", err)
		return
	}
	for _, row := range rows {
		s.finalizePBSTask(ctx, server, row, "failed", exit, time.Now())
	}
}

// pbsTaskEndTime is PBS's end time of a stopped task, held between the row's
// start and now as the server's clock is not ours; now when PBS gave none.
func pbsTaskEndTime(st *proxmox.PBSTaskStatus, row db.TaskHistory) time.Time {
	now := time.Now()
	if st.EndTime <= 0 {
		return now
	}
	end := time.Unix(st.EndTime, 0)
	switch {
	case end.After(now):
		return now
	case end.Before(row.StartedAt):
		return row.StartedAt
	}
	return end
}

// finalizePBSTask flips a still-running PBS task row to a terminal state and,
// when a row changed, publishes task_update.
//
// A run of a job PBS scheduled itself is filed routine while it runs
// (ingestPBSJobTasks). One that ends in a real failure gets its entry back in the
// Activity feed first, unless the job's previous run failed too: a repeated failure
// is told once per outage. First, so a pass that stops between the two leaves the
// row running for the next one to retry.
func (s *Syncer) finalizePBSTask(ctx context.Context, server db.PbsServer, row db.TaskHistory, status, exitStatus string, finishedAt time.Time) {
	upid := row.Upid
	if status == "failed" && !slices.Contains(pbsNotFailureExits, exitStatus) &&
		!s.pbsPreviousRunFailed(ctx, server, upid, row.TaskType, row.StartedAt) {
		if err := s.queries.ShowFailedRoutinePBSTask(ctx, db.ShowFailedRoutinePBSTaskParams{
			PbsServerID: server.ID.String(), Upid: upid,
		}); err != nil {
			s.logger.Warn("PBS task reconcile: could not show a failed task in Activity; it stays running until the next pass",
				"pbs_id", server.ID, "upid", upid, "error", err)
			return
		}
	}
	n, err := s.queries.ReconcileTaskHistory(ctx, db.ReconcileTaskHistoryParams{
		Upid:       upid,
		Status:     status,
		ExitStatus: exitStatus,
		FinishedAt: pgtype.Timestamptz{Time: finishedAt, Valid: true},
	})
	if err != nil {
		s.logger.Warn("PBS task reconcile: failed to update task", "pbs_id", server.ID, "upid", upid, "error", err)
		return
	}
	if n == 0 || s.eventPub == nil {
		return
	}
	// The event names no UPID: it holds datastore, remote and job names, and
	// cluster:<id> needs only view:cluster. The SPA refetches on the type.
	cluster := ""
	if server.ClusterID.Valid {
		cluster = uuid.UUID(server.ClusterID.Bytes).String()
	}
	s.eventPub.ClusterEvent(ctx, cluster, events.KindTaskUpdate, "pbs_task", "", status)
}
