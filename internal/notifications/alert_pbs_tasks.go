package notifications

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// MetricPBSTaskFailed counts the PBS tasks in task_history that failed inside the
// rule's duration_seconds window (the windowed kind, as pve_task_failed is): those
// Nexara started and the runs of the server's own scheduled jobs the collector
// ingests (ingestPBSJobTasks). Scope global covers every PBS server; scope cluster
// the servers attached to that cluster.
const MetricPBSTaskFailed = "pbs_task_failed"

// pbsTaskNotFailureExits are the exit texts of a failed task_history row that do
// not say the task failed (Decision 6): PBS's "unknown" and Nexara's "outcome
// unknown, check the server" say the verdict is not known, and "vanished" that a
// read was refused or garbled. None may raise an alert that claims a failure.
var pbsTaskNotFailureExits = []string{"vanished", proxmox.PBSExitUnknown, proxmox.PBSOutcomeUnknownExit}

// evaluatePBSTaskFailedRule handles pbs_task_failed. The count is over every
// server in scope, so there is one alert stream per rule, as for the UPS metrics'
// global scope; the label names the server of the latest failure.
func (e *Engine) evaluatePBSTaskFailedRule(ctx context.Context, rule db.AlertRule, windows []db.MaintenanceWindow) error {
	var servers []db.PbsServer
	var err error
	switch rule.ScopeType {
	case "global":
		servers, err = e.queries.ListPBSServers(ctx)
	case "cluster":
		if !rule.ClusterID.Valid {
			return fmt.Errorf("%s rule %s has no cluster_id", rule.Metric, rule.ID)
		}
		if e.isInMaintenanceWindow(rule.ClusterID, pgtype.UUID{}, windows) {
			return nil
		}
		servers, err = e.queries.ListPBSServersByCluster(ctx, rule.ClusterID)
	default:
		return fmt.Errorf("%s does not support scope_type %q", rule.Metric, rule.ScopeType)
	}
	if err != nil {
		return fmt.Errorf("pbs servers: %w", err)
	}
	// A cluster's maintenance window silences the servers attached to it, whatever
	// the rule's scope.
	servers = slices.DeleteFunc(servers, func(s db.PbsServer) bool {
		return e.isInMaintenanceWindow(s.ClusterID, pgtype.UUID{}, windows)
	})

	window := metricLookback(rule)
	var rows []db.GetPBSFailedTaskStatsRow
	if len(servers) > 0 {
		ids := make([]uuid.UUID, len(servers))
		for i, s := range servers {
			ids[i] = s.ID
		}
		rows, err = e.queries.GetPBSFailedTaskStats(ctx, db.GetPBSFailedTaskStatsParams{
			PbsServerIds:  ids,
			ExcludedExits: pbsTaskNotFailureExits,
			Since:         time.Now().Add(-window),
		})
		if err != nil {
			return fmt.Errorf("pbs failed task stats: %w", err)
		}
	}

	failed, label := pbsTaskFailureVerdict(rows, servers, window)
	return e.handleRuleResult(ctx, rule, compareValue(failed, rule.Operator, rule.Threshold), failed, label, pgtype.UUID{})
}

// pbsTaskFailureVerdict is the failed count over every server in rows, and the
// sentence naming them: the server and the latest failure's type and exit text,
// and how many servers failed when it is more than one.
func pbsTaskFailureVerdict(rows []db.GetPBSFailedTaskStatsRow, servers []db.PbsServer, window time.Duration) (failed float64, label string) {
	var total int64
	var latest *db.GetPBSFailedTaskStatsRow
	for i := range rows {
		total += rows[i].FailedCount
		if latest == nil || rows[i].LatestAt.After(latest.LatestAt) {
			latest = &rows[i]
		}
	}
	if latest == nil {
		return 0, fmt.Sprintf("No PBS task failed in the last %s", humanizeWindow(window))
	}
	name := "a PBS server"
	for _, s := range servers {
		if latest.PbsServerID.Valid && s.ID == uuid.UUID(latest.PbsServerID.Bytes) {
			name = s.Name
		}
	}
	noun := "PBS tasks"
	if total == 1 {
		noun = "PBS task"
	}
	where := "on " + name
	if len(rows) > 1 {
		where = fmt.Sprintf("on %d servers, the latest on %s", len(rows), name)
	}
	return float64(total), fmt.Sprintf("%d %s failed %s in the last %s: %s — %s",
		total, noun, where, humanizeWindow(window), latest.LatestType, latest.LatestExit)
}
