package collector

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsJobTaskPage is how many tasks one pass reads, as the PVE ingest reads one page
// of 500.
const pbsJobTaskPage = 500

// pbsJobTaskLookback is how far back a server's first read goes: a new leader term
// reads a day, and the UPIDs already recorded absorb the overlap.
const pbsJobTaskLookback = 24 * time.Hour

// pbsJobWorkers are the worker types of the scheduled jobs a PBS runs on its own
// (proxmox-backup-proxy.rs), the ones this pass records.
var pbsJobWorkers = map[string]bool{
	"garbage_collection": true, "syncjob": true, "verificationjob": true, "prunejob": true,
}

// pbsNotFailureExits are the exit texts of a failed row that do not say the task
// failed: PBS's "unknown", Nexara's "outcome unknown" and "vanished". The alert
// keeps the same list (pbsTaskNotFailureExits in notifications).
var pbsNotFailureExits = []string{vanishedExitStatus, proxmox.PBSExitUnknown, proxmox.PBSOutcomeUnknownExit}

// ingestPBSJobTasks records the runs of the jobs a PBS schedules itself, which
// trackPBSTask never sees, as task_history rows with an audit entry under the
// server, from one read of its task list. The tasks Nexara started (the server's
// own token) and those already on record are skipped. A failed read, or one whose
// rows could not all be recorded, leaves the watermark where it is.
func (s *Syncer) ingestPBSJobTasks(ctx context.Context, server db.PbsServer, client PBSProxmoxClient) {
	// The watermark is in memory (a restart or a new leader reads a day back), and never
	// older than the lookback: a token that sees no tasks would otherwise make PBS walk an
	// ever-longer stretch of its archive on every pass.
	since := time.Now().Add(-pbsJobTaskLookback).Unix()
	if v, ok := s.pbsJobTaskSince.Load(server.ID); ok {
		since = max(since, v.(int64))
	}
	tasks, total, err := client.GetTasks(ctx, proxmox.PBSTaskQuery{Since: &since, Limit: pbsJobTaskPage})
	if err != nil {
		s.logger.Warn("PBS task ingest: failed to read the task list", "pbs_id", server.ID, "error", err)
		return
	}
	if total > len(tasks) {
		s.logger.Warn("PBS task ingest: more tasks than one read holds; the older ones are not recorded",
			"pbs_id", server.ID, "read", len(tasks), "total", total)
	}

	newest := since
	var candidates []proxmox.PBSTask
	for _, t := range tasks {
		newest = max(newest, t.StartTime)
		if pbsJobWorkers[t.Type] && t.User != server.TokenID {
			candidates = append(candidates, t)
		}
	}
	if len(candidates) > 0 {
		upids := make([]string, len(candidates))
		for i, t := range candidates {
			upids[i] = t.UPID
		}
		recorded, err := s.queries.ListExistingTaskHistoryUPIDs(ctx, upids)
		if err != nil {
			s.logger.Warn("PBS task ingest: batch UPID check failed", "pbs_id", server.ID, "error", err)
			return
		}
		// Oldest first, so a run's previous run is on record when it is judged.
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].StartTime < candidates[j].StartTime })
		for _, t := range candidates {
			if slices.Contains(recorded, t.UPID) {
				continue
			}
			if err := s.recordPBSJobTask(ctx, server, t); err != nil {
				s.logger.Warn("PBS task ingest: failed to record a task", "pbs_id", server.ID, "upid", t.UPID, "error", err)
				return
			}
		}
	}
	s.pbsJobTaskSince.Store(server.ID, newest)
}

// recordPBSJobTask writes one task's row and, when the row is new, its audit entry.
func (s *Syncer) recordPBSJobTask(ctx context.Context, server db.PbsServer, t proxmox.PBSTask) error {
	status, exit := "running", ""
	var finished pgtype.Timestamptz
	if t.EndTime > 0 {
		status, exit = classifyTaskExit(t.Status)
		finished = pgtype.Timestamptz{Time: time.Unix(t.EndTime, 0), Valid: true}
	}
	started := time.Unix(t.StartTime, 0)
	worker := cleanTaskText(t.WorkerID)
	store, description := describePBSJobTask(t.Type, worker)
	n, err := s.queries.InsertExternalPBSTaskHistory(ctx, db.InsertExternalPBSTaskHistoryParams{
		PbsServerID: pgtype.UUID{Bytes: server.ID, Valid: true},
		UserID:      auth.SystemUserID,
		Upid:        t.UPID,
		Description: description,
		Status:      status,
		ExitStatus:  exit,
		TaskType:    t.Type,
		StartedAt:   started,
		FinishedAt:  finished,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return nil // another registration of this server, or a task Nexara started, got there first
	}
	details := map[string]any{
		"pbs_upid":     t.UPID,
		"task_type":    t.Type,
		"worker_id":    worker,
		"proxmox_user": cleanTaskText(t.User),
	}
	if store != "" {
		details["datastore"] = store
		details["resource_name"] = store
	}
	raw, _ := json.Marshal(details)
	cluster := ""
	if server.ClusterID.Valid {
		cluster = uuid.UUID(server.ClusterID.Bytes).String()
	}
	if err := audit.WriteSourced(ctx, s.queries, s.eventPub, db.InsertAuditLogWithSourceParams{
		ClusterID:    server.ClusterID,
		UserID:       pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: "pbs_server",
		ResourceID:   server.ID.String(),
		Action:       "pbs_job_task",
		Details:      raw,
		Source:       "proxmox",
		CreatedAt:    started,
		Routine:      s.pbsJobRunRoutine(ctx, server, t.UPID, t.Type, started, status, exit),
	}); err != nil {
		return err
	}
	if s.eventPub != nil {
		// The events name no UPID, as the reconcile's: the worker id holds datastore and job names.
		s.eventPub.ClusterEvent(ctx, cluster, events.KindTaskCreated, "pbs_task", "", t.Type)
		s.eventPub.ClusterEvent(ctx, cluster, events.KindAuditEntry, "pbs_server", server.ID.String(), "pbs_job_task")
	}
	return nil
}

// describePBSJobTask words a job run as trackPBSTask words the same job, and names
// the datastore it works on, from the worker id PBS gives it (garbage_collection
// "<store>", verificationjob "<store>:<job>", syncjob "<remote|->:<remote-store>:<store>:<ns>:<job>",
// prunejob "<store>[:<ns>]").
func describePBSJobTask(workerType, worker string) (store, description string) {
	parts := strings.Split(worker, ":")
	switch workerType {
	case "garbage_collection":
		return worker, "Garbage collection on datastore " + worker
	case "verificationjob":
		if len(parts) >= 2 {
			return parts[0], "Verify job " + parts[len(parts)-1]
		}
	case "syncjob":
		if len(parts) >= 5 {
			return parts[2], "Sync job " + parts[len(parts)-1]
		}
	case "prunejob":
		if len(parts) >= 2 && parts[1] != "" {
			return parts[0], "Prune job on " + parts[0] + "/" + parts[1]
		}
		return parts[0], "Prune job on " + parts[0]
	}
	return "", workerType + " " + worker
}

// pbsJobRunRoutine reports whether a job run's entry is kept out of the Activity
// feed: unless it ended in a real failure, which is shown, and only the first of
// a run of failures of one job (a failed job is told once per outage). One still
// running is routine; finalizePBSTask shows it if it fails.
func (s *Syncer) pbsJobRunRoutine(ctx context.Context, server db.PbsServer, upid, taskType string, started time.Time, status, exit string) bool {
	if status != "failed" || slices.Contains(pbsNotFailureExits, exit) {
		return true
	}
	return s.pbsPreviousRunFailed(ctx, server, upid, taskType, started)
}

// pbsPreviousRunFailed says whether the run of the same job before this one failed.
// A read that fails counts as no: the failure is then shown rather than lost.
func (s *Syncer) pbsPreviousRunFailed(ctx context.Context, server db.PbsServer, upid, taskType string, started time.Time) bool {
	parts := strings.Split(upid, ":")
	if len(parts) < 8 {
		return false
	}
	failed, err := s.queries.PreviousPBSJobRunFailed(ctx, db.PreviousPBSJobRunFailedParams{
		ExcludedExits: pbsNotFailureExits,
		PbsServerID:   server.ID,
		TaskType:      taskType,
		WorkerID:      parts[7],
		StartedAt:     started,
	})
	if err != nil {
		s.logger.Warn("PBS task ingest: could not read the job's previous run", "pbs_id", server.ID, "upid", upid, "error", err)
		return false
	}
	return failed
}
