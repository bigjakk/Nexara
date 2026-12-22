package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// validMetrics defines the supported metric names for alert rules.
var validMetrics = map[string]bool{
	"cpu_usage":   true,
	"mem_percent": true,
	"disk_read":   true,
	"disk_write":  true,
	"net_in":      true,
	"net_out":     true,
	// snapshot_age_days reads the guest_snapshots inventory, not the metric
	// hypertables — evaluateRule branches before the scope dispatch. The
	// threshold unit is days; supported scopes are cluster and vm only.
	"snapshot_age_days": true,
	// The Veeam metrics are inventory-backed in the same way, and branch in
	// the same place.
	//
	// veeam_rpo_hours   — hours since the newest restore point. Cluster and
	//                     vm scope; cluster reports the WORST guest.
	// veeam_malware_status — the newest restore point's verdict as a number:
	//                     Clean 0, Informative 1, Suspicious 2, Infected 3.
	//                     Cluster and vm scope.
	// veeam_repo_used_percent — the fullest repository. GLOBAL scope only: one
	//                     repository holds every cluster's backups, so there is
	//                     no cluster to attribute it to.
	// veeam_job_failed  — jobs whose LATEST run failed, excluding the ones
	//                     Nexara itself stopped. Cluster scope only: a job
	//                     protects many guests, so there is no one vm to
	//                     attribute its failure to.
	"veeam_rpo_hours":         true,
	"veeam_malware_status":    true,
	"veeam_repo_used_percent": true,
	"veeam_job_failed":        true,
	// The PVE task metrics read task_history — already collected, previously
	// notifying nobody. Counts of failures inside the rule's duration_seconds
	// window; cluster scope only. See alert_tasks.go.
	//
	// pve_backup_failed — failed vzdump tasks. The low-noise signal: an
	//                     operator does not cancel backups by hand.
	// pve_task_failed   — failed tasks of ANY type. Broader and noisier, since
	//                     a cancelled migration is recorded identically to one
	//                     that broke.
	"pve_backup_failed": true,
	"pve_task_failed":   true,
	// pbs_task_failed counts the PBS tasks Nexara started that failed in the same
	// window; scope global (every server) or cluster (those attached to it). See
	// alert_pbs_tasks.go.
	"pbs_task_failed": true,
	// The UPS metrics, which read the ups_devices rows the NUT poller keeps
	// current, are upsMetrics (alert_ups.go), read by ValidMetric.
}

// Veeam metric names, referenced by both the engine and the API's scope
// validation.
const (
	MetricVeeamRPOHours   = "veeam_rpo_hours"
	MetricVeeamMalware    = "veeam_malware_status"
	MetricVeeamRepoUsed   = "veeam_repo_used_percent"
	MetricVeeamJobFailed  = "veeam_job_failed"
	MetricSnapshotAgeDays = "snapshot_age_days"
)

// PVE task-failure metric names, and the worker type that distinguishes them.
const (
	MetricPVETaskFailed   = "pve_task_failed"
	MetricPVEBackupFailed = "pve_backup_failed"

	// backupTaskType is PVE's worker type for a backup run, as it appears in
	// task_history.task_type — the same string collector/task_mapping.go maps
	// to the "backup" resource type.
	backupTaskType = "vzdump"
)

// MetricBound is the inclusive range a metric's threshold must fall in.
type MetricBound struct{ Min, Max float64 }

// MetricBounds returns the range a metric's threshold must fall in, and
// whether the metric is bounded at all.
//
// Only for metrics whose values are drawn from a small fixed set. An
// out-of-range threshold there is not a preference, it is a rule that cannot
// ever be true — accepted, stored, and evaluated every tick forever. The
// percentage and rate metrics are deliberately unbounded: a CPU threshold
// above 100 is odd but a caller may have a reason, and refusing it would be
// this function overreaching.
func MetricBounds(metric string) (MetricBound, bool) {
	if metric == MetricVeeamMalware {
		// Clean 0, Informative 1, Suspicious 2, Infected 3.
		return MetricBound{Min: 0, Max: 3}, true
	}
	return MetricBound{}, false
}

// MetricScopes reports the scope types a metric supports, or nil when it
// supports the ordinary node/vm/cluster set. Exported so the API rejects an
// unsupported pairing at create time rather than letting the engine error out
// once per tick, forever, on a rule that can never fire.
func MetricScopes(metric string) []string {
	if IsUPSMetric(metric) {
		// Every UPS, or the one the rule names (ups_id).
		return []string{"global", "ups"}
	}
	switch metric {
	case MetricPBSTaskFailed:
		return []string{"global", "cluster"}
	case MetricPVETaskFailed, MetricPVEBackupFailed:
		// A task belongs to a node, but the rule stores a node UUID while the
		// task row stores its name; cluster scope only until someone needs the
		// per-node stream. See evaluatePVETaskFailedRule.
		return []string{"cluster"}
	case MetricSnapshotAgeDays, MetricVeeamRPOHours, MetricVeeamMalware:
		return []string{"cluster", "vm"}
	case MetricVeeamRepoUsed:
		return []string{"global"}
	case MetricVeeamJobFailed:
		return []string{"cluster"}
	default:
		return nil
	}
}

// windowedMetrics are the metrics whose duration_seconds is the WINDOW being
// counted over, rather than how long a level must persist above a threshold.
//
// The distinction is not cosmetic: it changes what a sane maximum is. "CPU has
// been over 90% for 24 hours" is already an extreme rule, so the ordinary cap
// is a day — but "how many backups failed in the last week" is the ordinary
// case for a weekly schedule, and capping it at a day makes the rule unable to
// see the backup it exists to watch.
var windowedMetrics = map[string]bool{
	MetricPVETaskFailed:   true,
	MetricPVEBackupFailed: true,
	MetricPBSTaskFailed:   true,
}

// IsWindowedMetric reports whether a metric counts events inside
// duration_seconds rather than requiring a level to persist for it. The API
// uses it to pick the duration cap; the form mirrors the same set.
func IsWindowedMetric(metric string) bool {
	return windowedMetrics[metric]
}

// pendingDuration is how long a rule's condition must hold before a pending
// alert transitions to firing.
//
// Zero for the windowed metrics, and that is load-bearing rather than a
// shortcut. duration_seconds is their measurement WINDOW: the value handed to
// handleRuleResult is already an aggregate over exactly that interval, so
// requiring it to *also* persist for that long counts the same interval twice.
//
// Worse than redundant, it is self-defeating. An alert goes pending at the tick
// that first sees the failure, which is necessarily AFTER the task itself
// finished — so the pending timer matures at (pending + D) while the failure
// leaves the window at (finished + D), strictly earlier. On the tick the alert
// would finally fire, the condition has already gone false and handleRuleResult
// takes the auto-resolve branch instead. The operator's only notification is a
// "resolved" one, a day late, for an alert that never fired.
//
// A count over a window is debounced by construction; the pending delay exists
// to stop a spiky instantaneous level flapping, which is not a thing a count
// can do.
func pendingDuration(rule db.AlertRule) time.Duration {
	if IsWindowedMetric(rule.Metric) {
		return 0
	}
	return time.Duration(rule.DurationSeconds) * time.Second
}

// ValidMetric returns true if the metric name is supported.
func ValidMetric(m string) bool {
	return validMetrics[m] || IsUPSMetric(m)
}

// Engine evaluates alert rules against incoming metrics.
type Engine struct {
	queries       *db.Queries
	logger        *slog.Logger
	eventPub      *events.Publisher
	registry      *Registry
	encryptionKey string
	rateLimiter   *channelRateLimiter
	// shutdownCtx is the parent process context. Detached dispatch
	// goroutines derive their own timeouts from it so a SIGTERM cancels
	// in-flight retries before the pgx pool is torn down — without this,
	// a retry that finishes after pool shutdown would lose its DLQ row.
	shutdownCtx context.Context
	// upsPollInterval is NUT_POLL_INTERVAL, for judging a UPS reading's age.
	upsPollInterval time.Duration
	// retrySchedule overrides RetrySchedule when non-nil (tests).
	retrySchedule []time.Duration
}

func (e *Engine) schedule() []time.Duration {
	if e.retrySchedule != nil {
		return e.retrySchedule
	}
	return RetrySchedule
}

// NewEngine creates a new alert engine. shutdownCtx is the per-process
// cancellation context (cancel on SIGTERM); pass nil for tests.
func NewEngine(shutdownCtx context.Context, queries *db.Queries, logger *slog.Logger, eventPub *events.Publisher, registry *Registry, encryptionKey string) *Engine {
	if shutdownCtx == nil {
		shutdownCtx = context.Background()
	}
	return &Engine{
		queries:       queries,
		logger:        logger,
		eventPub:      eventPub,
		registry:      registry,
		encryptionKey: encryptionKey,
		rateLimiter:   newChannelRateLimiter(),
		shutdownCtx:   shutdownCtx,
	}
}

// Evaluate runs a full evaluation cycle: load rules, check metrics, fire/resolve alerts.
func (e *Engine) Evaluate(ctx context.Context) {
	rules, err := e.queries.ListEnabledAlertRules(ctx)
	if err != nil {
		e.logger.Error("failed to list enabled alert rules", "error", err)
		return
	}

	if len(rules) == 0 {
		return
	}

	// Load active maintenance windows for suppression.
	windows, err := e.queries.ListActiveMaintenanceWindows(ctx)
	if err != nil {
		e.logger.Warn("failed to list maintenance windows", "error", err)
		// Continue — don't skip alerts because of a window lookup failure.
	}

	for _, rule := range rules {
		if err := e.evaluateRule(ctx, rule, windows); err != nil {
			e.logger.Error("rule evaluation failed",
				"rule_id", rule.ID, "rule_name", rule.Name, "error", err)
		}
	}

	// Check escalations for firing alerts that remain unacknowledged.
	e.checkEscalations(ctx)
}

// evaluateRule evaluates a single rule against its target resources.
func (e *Engine) evaluateRule(ctx context.Context, rule db.AlertRule, windows []db.MaintenanceWindow) error {
	// Inventory-backed metrics evaluate against their own tables and scope
	// semantics, not the per-node/per-VM metric read path below.
	switch rule.Metric {
	case MetricSnapshotAgeDays:
		return e.evaluateSnapshotAgeRule(ctx, rule, windows)
	case MetricVeeamRPOHours:
		return e.evaluateVeeamRPORule(ctx, rule, windows)
	case MetricVeeamMalware:
		return e.evaluateVeeamMalwareRule(ctx, rule, windows)
	case MetricVeeamRepoUsed:
		// Global scope: no cluster, and so no cluster maintenance window
		// either. A shared repository filling up is not silenced by one
		// cluster's maintenance.
		return e.evaluateVeeamRepoRule(ctx, rule)
	case MetricVeeamJobFailed:
		return e.evaluateVeeamJobFailedRule(ctx, rule, windows)
	case MetricPVEBackupFailed:
		return e.evaluatePVETaskFailedRule(ctx, rule, windows, backupTaskType)
	case MetricPBSTaskFailed:
		return e.evaluatePBSTaskFailedRule(ctx, rule, windows)
	case MetricPVETaskFailed:
		// "" = any worker type.
		return e.evaluatePVETaskFailedRule(ctx, rule, windows, "")
	}
	if IsUPSMetric(rule.Metric) {
		// No cluster's maintenance window applies to a UPS; its own do.
		return e.evaluateUPSRule(ctx, rule, windows)
	}

	switch rule.ScopeType {
	case "node":
		if !rule.NodeID.Valid {
			return fmt.Errorf("node rule %s has no node_id", rule.ID)
		}
		nodeID := uuidFromPgtype(rule.NodeID)
		if e.isInMaintenanceWindow(rule.ClusterID, rule.NodeID, windows) {
			return nil
		}
		return e.evaluateNodeRule(ctx, rule, nodeID)

	case "vm":
		if !rule.VmVmid.Valid {
			return fmt.Errorf("vm rule %s has no vmid", rule.ID)
		}
		if !rule.ClusterID.Valid {
			return fmt.Errorf("vm rule %s has no cluster_id", rule.ID)
		}
		if e.isInMaintenanceWindow(rule.ClusterID, pgtype.UUID{}, windows) {
			return nil
		}
		// Resolve the live vms row from the stable (cluster_id, vmid)
		// identity at evaluation time — the row's UUID is minted anew when
		// the collector churns it, which is exactly why the rule no longer
		// stores it (a CASCADE on vms.id used to delete the rule outright).
		vm, err := e.queries.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{
			ClusterID: uuidFromPgtype(rule.ClusterID),
			Vmid:      rule.VmVmid.Int32,
		})
		if err != nil {
			// Guest not currently in inventory (churn window, or genuinely
			// gone) — nothing to evaluate this tick; the rule survives.
			e.logger.Debug("vm rule target not in inventory",
				"rule_id", rule.ID, "vmid", rule.VmVmid.Int32)
			return nil
		}
		return e.evaluateVMRule(ctx, rule, vm.ID)

	case "cluster":
		if !rule.ClusterID.Valid {
			return fmt.Errorf("cluster rule %s has no cluster_id", rule.ID)
		}
		clusterID := uuidFromPgtype(rule.ClusterID)
		// Evaluate for each node in the cluster.
		nodes, err := e.queries.ListNodesByCluster(ctx, clusterID)
		if err != nil {
			return fmt.Errorf("list nodes: %w", err)
		}
		for _, node := range nodes {
			if e.isInMaintenanceWindow(rule.ClusterID, pgtype.UUID{Bytes: node.ID, Valid: true}, windows) {
				continue
			}
			if err := e.evaluateNodeRule(ctx, rule, node.ID); err != nil {
				e.logger.Warn("node evaluation failed",
					"rule_id", rule.ID, "node_id", node.ID, "error", err)
			}
		}
		return nil

	default:
		return fmt.Errorf("unsupported scope_type: %s", rule.ScopeType)
	}
}

// evaluateSnapshotAgeRule handles the snapshot_age_days metric, which reads
// the guest_snapshots inventory instead of the metric hypertables. The value
// is the age in days of the oldest dated snapshot in scope; rows with
// snap_time = 0 are excluded by the queries (age unknown must never
// false-fire as ~56 years). No dated snapshots at all → condition false, so
// the alert auto-resolves once the offenders are cleaned up.
//
// Scopes: cluster and vm — node is rejected at create/update time and
// surfaces here as an error only for pre-existing rows. The node dedupe
// dimension stays NULL so there is exactly one alert stream per rule: a
// valid-but-zero UUID would never match GetLatestAlertForRule (see the query
// comment) and the alert would re-insert every tick.
func (e *Engine) evaluateSnapshotAgeRule(ctx context.Context, rule db.AlertRule, windows []db.MaintenanceWindow) error {
	if !rule.ClusterID.Valid {
		return fmt.Errorf("snapshot rule %s has no cluster_id", rule.ID)
	}
	if e.isInMaintenanceWindow(rule.ClusterID, pgtype.UUID{}, windows) {
		return nil
	}
	clusterID := uuidFromPgtype(rule.ClusterID)

	switch rule.ScopeType {
	case "cluster":
		label := clusterID.String()
		if cluster, err := e.queries.GetCluster(ctx, clusterID); err == nil {
			label = cluster.Name
		}
		stats, err := e.queries.GetClusterSnapshotAgeStats(ctx, db.GetClusterSnapshotAgeStatsParams{
			ClusterID:     clusterID,
			ThresholdDays: rule.Threshold,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return e.handleRuleResult(ctx, rule, false, 0, label, pgtype.UUID{})
			}
			return fmt.Errorf("cluster snapshot age stats: %w", err)
		}
		resourceName := fmt.Sprintf("%s — %d snapshot(s) over threshold, oldest %q on guest %d",
			label, stats.OverCount, stats.OldestName, stats.OldestVmid)
		conditionMet := compareValue(stats.OldestAgeDays, rule.Operator, rule.Threshold)
		return e.handleRuleResult(ctx, rule, conditionMet, stats.OldestAgeDays, resourceName, pgtype.UUID{})

	case "vm":
		if !rule.VmVmid.Valid {
			return fmt.Errorf("snapshot vm rule %s has no vmid", rule.ID)
		}
		// Resolve the live vms row from the stable (cluster_id, vmid)
		// identity at evaluation time, mirroring evaluateRule's vm scope.
		vm, err := e.queries.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{
			ClusterID: clusterID,
			Vmid:      rule.VmVmid.Int32,
		})
		if err != nil {
			e.logger.Debug("snapshot vm rule target not in inventory",
				"rule_id", rule.ID, "vmid", rule.VmVmid.Int32)
			return nil
		}
		vmID := pgtype.UUID{Bytes: vm.ID, Valid: true}
		stats, err := e.queries.GetVMSnapshotAgeStats(ctx, db.GetVMSnapshotAgeStatsParams{
			ClusterID:     clusterID,
			Vmid:          rule.VmVmid.Int32,
			ThresholdDays: rule.Threshold,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return e.handleRuleResult(ctx, rule, false, 0, vm.Name, vmID)
			}
			return fmt.Errorf("vm snapshot age stats: %w", err)
		}
		resourceName := fmt.Sprintf("%s (vmid %d) — oldest snapshot %q",
			vm.Name, vm.Vmid, stats.OldestName)
		conditionMet := compareValue(stats.OldestAgeDays, rule.Operator, rule.Threshold)
		return e.handleRuleResult(ctx, rule, conditionMet, stats.OldestAgeDays, resourceName, vmID)

	default:
		return fmt.Errorf("snapshot_age_days does not support scope_type %q", rule.ScopeType)
	}
}

// evaluateNodeRule evaluates a rule against a single node's metrics.
func (e *Engine) evaluateNodeRule(ctx context.Context, rule db.AlertRule, nodeID uuid.UUID) error {
	metrics, err := e.queries.GetNodeRecentMetrics(ctx, db.GetNodeRecentMetricsParams{
		NodeID: nodeID,
		Time:   time.Now().Add(-metricLookback(rule)),
	})
	if err != nil {
		return fmt.Errorf("get node metrics: %w", err)
	}

	v, ok := nodeRuleOutcome(rule, metrics, time.Now())
	if !ok {
		return nil // No data in the window — can't evaluate.
	}

	// Get resource name for the alert message.
	resourceName := nodeID.String()
	node, err := e.queries.GetNode(ctx, nodeID)
	if err == nil {
		resourceName = node.Name
	}

	nodeIDPg := pgtype.UUID{Bytes: nodeID, Valid: true}
	return e.handleVerdict(ctx, rule, v, resourceName, nodeIDPg, pgtype.UUID{})
}

// evaluateVMRule evaluates a rule against a single VM's metrics.
func (e *Engine) evaluateVMRule(ctx context.Context, rule db.AlertRule, vmID uuid.UUID) error {
	metrics, err := e.queries.GetVMRecentMetrics(ctx, db.GetVMRecentMetricsParams{
		VmID: vmID,
		Time: time.Now().Add(-metricLookback(rule)),
	})
	if err != nil {
		return fmt.Errorf("get vm metrics: %w", err)
	}

	v, ok := vmRuleOutcome(rule, metrics, time.Now())
	if !ok {
		return nil
	}

	resourceName := vmID.String()
	vm, err := e.queries.GetVM(ctx, vmID)
	if err == nil {
		resourceName = vm.Name
	}

	vmIDPg := pgtype.UUID{Bytes: vmID, Valid: true}
	return e.handleVerdict(ctx, rule, v, resourceName, pgtype.UUID{}, vmIDPg)
}

// inWindow keeps the readings a level rule judges from a newest-first fetch:
// the latest alone at a zero duration, else those inside the rule's duration.
func inWindow[T any](rule db.AlertRule, rows []T, now time.Time, at func(T) time.Time) []T {
	if rule.DurationSeconds == 0 {
		return rows[:min(1, len(rows))]
	}
	cutoff := now.Add(-time.Duration(rule.DurationSeconds) * time.Second)
	kept := make([]T, 0, len(rows))
	for _, r := range rows {
		if !at(r).Before(cutoff) {
			kept = append(kept, r)
		}
	}
	return kept
}

// verdict is what a metric rule's readings say: met, that every reading in the
// rule's duration meets its condition; now, that the newest one does; and
// latest, that newest reading's value.
type verdict struct {
	met, now bool
	latest   float64
}

// judge reads a newest-first window of readings; ok is false when there is
// nothing to judge.
func judge[T any](rule db.AlertRule, rows []T, value func(T) float64) (v verdict, ok bool) {
	if len(rows) == 0 {
		return verdict{}, false
	}
	v.latest = value(rows[0])
	v.now = compareValue(v.latest, rule.Operator, rule.Threshold)
	v.met = v.now && !slices.ContainsFunc(rows[1:], func(r T) bool {
		return !compareValue(value(r), rule.Operator, rule.Threshold)
	})
	return v, true
}

// isCounterMetric reports whether a metric is stored as a cumulative byte
// counter — PVE's since the guest started; a node's is the sum of its guests'
// — while a rule's threshold is a rate ("Disk Read (bytes/s)").
func isCounterMetric(metric string) bool {
	switch metric {
	case "disk_read", "disk_write", "net_in", "net_out":
		return true
	}
	return false
}

// diskUnreported reports whether a sample's figure for metric is one the
// collector marks disk_unreported. Only disk counters are marked: a VM's
// network counters are always PVE's reading, and a node's network sums that
// miss the guests of a failed list fall unmarked, for counterRates to treat
// as any fall.
func diskUnreported(metric string, marked bool) bool {
	return marked && (metric == "disk_read" || metric == "disk_write")
}

// rateReading is a counter's rate in bytes/s, stamped with the newer of the
// two readings it was measured between.
type rateReading struct {
	at  time.Time
	bps float64
}

// counterReach is how far before a rule's window a counter metric's fetch
// reaches: back to the reading the window's first rate is measured from, and
// to the level a node's counter fell from while PVE left guests unreported in
// samples the collector did not mark (before disk_unreported, just after it
// restarted, or once a carry gave up). Reaching further bridges longer dips
// but holds a rule longer after a real fall; replaying a week of a test
// cluster's counters put the balance near ten minutes for the form's 300 s
// duration.
const counterReach = 10 * time.Minute

// counterRates turns a newest-first fetch of counter readings into
// newest-first rates, (newer − older) / seconds between them, leaving out
// readings the counter reports unreported. Each reading is measured from the
// newest one before it at the highest level reached so far, and one below
// that level has no rate: the counter fell because a guest restarted, stopped
// or left the node, a node's guest list could not be read, or a node's guest
// went unreported in an unmarked sample.
// Measuring from that level keeps the guest's return from counting its
// lifetime of bytes as one sample's, for as long as the level is in the fetch.
func counterRates[T any](rows []T, at func(T) time.Time, counter func(T) (bytes float64, reported bool)) []rateReading {
	rates := make([]rateReading, 0, len(rows))
	var (
		peak   float64
		peakAt time.Time
		based  bool
	)
	for i := len(rows) - 1; i >= 0; i-- {
		v, reported := counter(rows[i])
		if !reported {
			continue
		}
		t := at(rows[i])
		if based {
			if v < peak {
				continue
			}
			if dt := t.Sub(peakAt).Seconds(); dt > 0 {
				rates = append(rates, rateReading{at: t, bps: (v - peak) / dt})
			}
		}
		peak, peakAt, based = v, t, true
	}
	slices.Reverse(rates)
	return rates
}

// counterOutcome judges a counter metric on its rates in the rule's window,
// derived from the whole fetch, which reaches before the window
// (metricLookback). While the newest reading has no rate it holds — ok is
// false — rather than judge the rates before it as if they were current.
func counterOutcome[T any](rule db.AlertRule, rows []T, now time.Time, at func(T) time.Time, counter func(T) (float64, bool)) (verdict, bool) {
	rates := counterRates(rows, at, counter)
	if len(rates) == 0 || !rates[0].at.Equal(at(rows[0])) {
		return verdict{}, false
	}
	return judge(rule, inWindow(rule, rates, now, func(r rateReading) time.Time { return r.at }), func(r rateReading) float64 { return r.bps })
}

// nodeRuleOutcome judges a node's readings in the rule's window. A counter
// metric is judged on its rates, a disk one leaving out the samples the
// collector marks disk_unreported: the node's disk sums then include a guest
// PVE did not report, or miss guests whose list could not be read.
func nodeRuleOutcome(rule db.AlertRule, rows []db.GetNodeRecentMetricsRow, now time.Time) (verdict, bool) {
	at := func(r db.GetNodeRecentMetricsRow) time.Time { return r.Bucket }
	value := func(r db.GetNodeRecentMetricsRow) float64 { return extractNodeMetric(r, rule.Metric) }
	if isCounterMetric(rule.Metric) {
		return counterOutcome(rule, rows, now, at, func(r db.GetNodeRecentMetricsRow) (float64, bool) {
			return value(r), !diskUnreported(rule.Metric, r.DiskUnreported)
		})
	}
	return judge(rule, inWindow(rule, rows, now, at), value)
}

// vmRuleOutcome judges a VM's readings in the rule's window. A memory rule
// drops those known to be the host's view of the VM (mem_guest FALSE), which
// sits near 100 % once its RAM has been touched and says nothing about
// pressure inside it; a reading with no recorded source (stopped, or older
// than the column) is judged on its figure as before. A window of host views
// alone leaves the rule unmet, resolving an alert raised on host memory —
// unless the rest of the fetch holds a figure it can judge (the guest's own,
// or one with no recorded source): that is a lapse, and it holds the alert.
//
// A counter metric is judged on its rates. A disk sample the collector marks
// disk_unreported is no reading — PVE left the disk counters unreported, as it
// at times does under load, and they are carried forward — nor is a zero
// counter on a guest that shows CPU or memory: such a sample before that
// column, or a counter PVE never reports. A stopped guest's zeros are readings.
func vmRuleOutcome(rule db.AlertRule, rows []db.GetVMRecentMetricsRow, now time.Time) (verdict, bool) {
	at := func(r db.GetVMRecentMetricsRow) time.Time { return r.Bucket }
	value := func(r db.GetVMRecentMetricsRow) float64 { return extractVMMetric(r, rule.Metric) }
	if isCounterMetric(rule.Metric) {
		return counterOutcome(rule, rows, now, at, func(r db.GetVMRecentMetricsRow) (float64, bool) {
			v := value(r)
			return v, !diskUnreported(rule.Metric, r.DiskUnreported) && (v != 0 || (r.CpuUsage == 0 && r.MemUsed == 0))
		})
	}
	judgeable := func(r db.GetVMRecentMetricsRow) bool { return !r.MemGuest.Valid || r.MemGuest.Bool }
	fetched := rows
	rows = inWindow(rule, rows, now, at)
	if rule.Metric == "mem_percent" {
		judged := make([]db.GetVMRecentMetricsRow, 0, len(rows))
		for _, r := range rows {
			if judgeable(r) {
				judged = append(judged, r)
			}
		}
		if len(rows) > 0 && len(judged) == 0 {
			if slices.ContainsFunc(fetched, judgeable) {
				return verdict{}, false
			}
			return verdict{}, true
		}
		rows = judged
	}
	return judge(rule, rows, value)
}

// metricLookback floors the metrics fetch window at two collection ticks.
// The window used to be exactly duration_seconds wide, so a zero-duration
// rule ("fire on the latest sample") queried time >= now() — a zero-width
// window that matched nothing, meaning such rules never fired at all. The
// evaluators trim the floored fetch back to the configured duration so
// longer windows keep their sustained-condition semantics.
//
// A counter metric's fetch reaches counterReach before its window instead.
func metricLookback(rule db.AlertRule) time.Duration {
	const minLookback = 2 * time.Minute
	lookback := time.Duration(rule.DurationSeconds) * time.Second
	if isCounterMetric(rule.Metric) {
		return lookback + counterReach
	}
	if lookback < minLookback {
		return minLookback
	}
	return lookback
}

// handleRuleResult applies an evaluation that judges its condition at one
// instant: it has held throughout exactly when it holds now, and the pending
// timer alone times the rule's duration. None of these rules evaluates per
// node; a metric rule, which can, goes through handleVerdict.
func (e *Engine) handleRuleResult(ctx context.Context, rule db.AlertRule, conditionMet bool, value float64, resourceName string, vmID pgtype.UUID) error {
	return e.handleVerdict(ctx, rule, verdict{met: conditionMet, now: conditionMet, latest: value}, resourceName, pgtype.UUID{}, vmID)
}

// alertAction is what one evaluation does to a rule's alert.
type alertAction int

const (
	alertKeep    alertAction = iota
	alertOpen                // open a pending alert
	alertFire                // fire the pending alert
	alertResolve             // resolve the fired alert
	alertDiscard             // drop the pending alert, which never fired
)

// decideAlert is the alert lifecycle. An alert opens, pending, at the first
// evaluation that finds its condition holding, and fires once it has been
// pending for the rule's duration with every reading in that duration meeting
// the condition. An evaluation that finds the condition no longer holding
// resolves a fired alert and drops a pending one, which notified no one: kept
// as resolved, a single passing spike would start the rule's cooldown. state
// is the rule's latest alert's, "" for none.
//
// A metric rule's readings span its duration, so opening only once they all met
// it and then waiting the duration again, as the engine did, took twice as long.
func decideAlert(state string, pendingFor, duration time.Duration, v verdict) alertAction {
	switch {
	case !alertActive(state):
		if v.now {
			return alertOpen
		}
	case !v.now && state == "pending":
		return alertDiscard
	case !v.now:
		return alertResolve
	case state == "pending" && v.met && pendingFor >= duration:
		return alertFire
	}
	return alertKeep
}

// handleVerdict creates, fires or auto-resolves a rule's alert on one evaluation.
func (e *Engine) handleVerdict(ctx context.Context, rule db.AlertRule, v verdict, resourceName string, nodeID, vmID pgtype.UUID) error {
	// Find the existing active alert for this rule (+node for cluster-scoped
	// rules, which evaluate per node). The node param passes through as
	// pgtype.UUID so an absent dimension reaches SQL as NULL (uuid.Nil would
	// match nothing — see the query comment). vm_id is deliberately not a
	// dedup dimension: it churns with the collector.
	existing, err := e.queries.GetLatestAlertForRule(ctx, db.GetLatestAlertForRuleParams{
		RuleID: rule.ID,
		NodeID: nodeID,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		// A transient lookup failure must not be treated as "no existing
		// alert" — that would insert a duplicate row every tick.
		return fmt.Errorf("lookup existing alert: %w", err)
	}
	var state string
	var pendingFor time.Duration
	if err == nil {
		state, pendingFor = existing.State, time.Since(existing.PendingAt)
	}
	value := v.latest

	switch decideAlert(state, pendingFor, pendingDuration(rule), v) {
	case alertFire:
		return e.fireAlert(ctx, rule, existing.ID, value, resourceName)

	case alertResolve:
		resolved, err := e.queries.AutoResolveAlert(ctx, existing.ID)
		if err != nil {
			return fmt.Errorf("auto-resolve: %w", err)
		}
		if resolved == 0 {
			// Resolved by hand meanwhile, which sent the "resolved" itself.
			return nil
		}
		e.logger.Info("alert auto-resolved",
			"rule", rule.Name, "resource", resourceName, "alert_id", existing.ID, "was", existing.State)
		e.publishAlertEvent(ctx, rule, existing.ID, "resolved")
		if resolveNotifies(existing.State) {
			e.dispatchForRule(ctx, rule, existing.ID, value, resourceName, "resolved", int(existing.EscalationLevel))
		}

	case alertDiscard:
		if err := e.queries.DiscardPendingAlert(ctx, existing.ID); err != nil {
			return fmt.Errorf("discard pending alert: %w", err)
		}
		e.logger.Info("pending alert cleared before it fired",
			"rule", rule.Name, "resource", resourceName, "alert_id", existing.ID)
		e.publishAlertEvent(ctx, rule, existing.ID, "discarded")

	case alertOpen:
		// Check deduplication cooldown, measured from when the previous
		// alert resolved — measuring from creation would let an alert that
		// stayed active longer than the cooldown re-fire the instant it
		// resolves.
		if err == nil && existing.State == "resolved" {
			since := existing.CreatedAt
			if existing.ResolvedAt.Valid {
				since = existing.ResolvedAt.Time
			}
			if time.Since(since) < time.Duration(rule.CooldownSeconds)*time.Second {
				return nil // Within cooldown — suppress.
			}
		}

		// Create new pending alert.
		msg := alertMessage(rule, resourceName, value)

		// Get the first escalation channel if any.
		var channelID pgtype.UUID
		chain := parseEscalationChain(rule.EscalationChain)
		if len(chain) > 0 {
			channelID = pgtype.UUID{Bytes: chain[0].ChannelID, Valid: true}
		}

		alert, insertErr := e.queries.InsertAlertHistory(ctx, db.InsertAlertHistoryParams{
			RuleID:    rule.ID,
			State:     "pending",
			Severity:  rule.Severity,
			ClusterID: rule.ClusterID,
			NodeID:    nodeID,
			VmID:      vmID,
			// Stable guest identity — vm_id above churns with the collector
			// (ON DELETE SET NULL); vm_vmid is what per-VM views filter on.
			// Invalid (NULL) for node/cluster-scoped rules.
			VmVmid: rule.VmVmid,
			// The UPS a per-UPS rule judges; NULL for any other rule.
			UpsID:           rule.UpsID,
			ResourceName:    resourceName,
			Metric:          rule.Metric,
			CurrentValue:    value,
			Threshold:       rule.Threshold,
			Message:         msg,
			EscalationLevel: 0,
			ChannelID:       channelID,
		})
		if insertErr != nil {
			return fmt.Errorf("insert alert: %w", insertErr)
		}

		e.logger.Info("alert pending",
			"rule", rule.Name, "resource", resourceName, "alert_id", alert.ID)

		// Fire at once when nothing has to persist first — an explicit
		// duration of 0, or a windowed metric whose duration is its window.
		if decideAlert("pending", 0, pendingDuration(rule), v) == alertFire {
			return e.fireAlert(ctx, rule, alert.ID, value, resourceName)
		}
	}
	return nil
}

// fireAlert moves a pending alert to firing and notifies its rule's first step.
func (e *Engine) fireAlert(ctx context.Context, rule db.AlertRule, alertID uuid.UUID, value float64, resourceName string) error {
	if err := e.queries.TransitionAlertToFiring(ctx, alertID); err != nil {
		return fmt.Errorf("transition to firing: %w", err)
	}
	e.logger.Info("alert fired", "rule", rule.Name, "resource", resourceName, "value", value)
	e.publishAlertEvent(ctx, rule, alertID, "fired")
	e.dispatchForRule(ctx, rule, alertID, value, resourceName, "firing", 0)
	return nil
}

// alertActive reports whether an alert in this state still stands for its rule
// and resource. An acknowledged one does: acknowledging stops escalation, and a
// new alert while the condition held would fire and notify all over again.
func alertActive(state string) bool {
	return state == "pending" || state == "firing" || state == "acknowledged"
}

// resolveNotifies reports whether auto-resolving an alert in this state sends a
// "resolved" notification. Only a fired alert has notified anyone; a pending one
// that clears inside its duration (a power blip shorter than a UPS rule's 60 s)
// would otherwise send a lone "resolved" for an alert that never fired.
func resolveNotifies(state string) bool {
	return state == "firing" || state == "acknowledged"
}

// NotifyResolved sends, for an alert resolved by hand, the "resolved" an
// automatic resolve sends, under the same rules: only for an alert that fired,
// and only to the escalation step it reached. alert is the row as it stood
// before the resolve. A nil engine sends nothing.
func (e *Engine) NotifyResolved(ctx context.Context, alert db.AlertHistory) {
	if e == nil || e.queries == nil || !resolveNotifies(alert.State) {
		return
	}
	rule, err := e.queries.GetAlertRule(ctx, alert.RuleID)
	if err != nil {
		e.logger.Warn("resolved alert's rule not found; no resolution sent", "alert_id", alert.ID, "error", err)
		return
	}
	e.dispatchForRule(ctx, rule, alert.ID, alert.CurrentValue, alert.ResourceName, "resolved", int(alert.EscalationLevel))
}

// checkEscalations looks for firing alerts that need escalation.
// ruleStandsBehind reports whether a firing alert's rule still raises it: one
// turned off, or moved to another metric, escalates it no further. Turning a
// rule off is how an operator stops a bad one, and its chain — which the same
// update may have pointed anywhere — is no longer the alert's to follow.
func ruleStandsBehind(rule db.AlertRule, alertMetric string) bool {
	return rule.Enabled && rule.Metric == alertMetric
}

func (e *Engine) checkEscalations(ctx context.Context) {
	alerts, err := e.queries.ListFiringUnacknowledged(ctx)
	if err != nil {
		e.logger.Error("failed to list firing unacknowledged alerts", "error", err)
		return
	}

	for _, alert := range alerts {
		rule, err := e.queries.GetAlertRule(ctx, alert.RuleID)
		if err != nil || !ruleStandsBehind(rule, alert.Metric) {
			continue
		}

		chain := parseEscalationChain(rule.EscalationChain)
		if len(chain) == 0 {
			continue
		}

		nextLevel := int(alert.EscalationLevel) + 1
		if nextLevel >= len(chain) {
			continue // Already at max escalation.
		}

		step := chain[nextLevel]
		if !alert.FiredAt.Valid {
			continue
		}

		elapsed := time.Since(alert.FiredAt.Time)
		if elapsed < time.Duration(step.DelayMinutes)*time.Minute {
			continue // Not time to escalate yet.
		}

		channelID := pgtype.UUID{Bytes: step.ChannelID, Valid: true}
		// nextLevel is an escalation chain index (always small), but guard for gosec G115.
		escalationLevel := safeconv.Int32(nextLevel)
		if err := e.queries.UpdateAlertEscalation(ctx, db.UpdateAlertEscalationParams{
			ID:              alert.ID,
			EscalationLevel: escalationLevel,
			ChannelID:       channelID,
		}); err != nil {
			e.logger.Error("failed to escalate alert", "alert_id", alert.ID, "error", err)
			continue
		}

		e.logger.Info("alert escalated",
			"alert_id", alert.ID, "level", nextLevel, "channel_id", step.ChannelID)
		e.publishAlertEvent(ctx, rule, alert.ID, "escalated")
		e.dispatchToChannel(ctx, rule, alert.ID, step.ChannelID, alert.CurrentValue, alert.ResourceName, "escalated", nextLevel)
	}
}

// isInMaintenanceWindow checks if a resource is currently in a maintenance window.
func (e *Engine) isInMaintenanceWindow(clusterID pgtype.UUID, nodeID pgtype.UUID, windows []db.MaintenanceWindow) bool {
	for _, w := range windows {
		// Match cluster. A UPS's window names none (upsInMaintenance).
		if clusterID.Valid && w.ClusterID.Valid && w.ClusterID.Bytes == clusterID.Bytes {
			// If window has a specific node, only match that node.
			if w.NodeID.Valid {
				if nodeID.Valid && uuidFromPgtype(nodeID) == uuidFromPgtype(w.NodeID) {
					return true
				}
			} else {
				// Window covers entire cluster.
				return true
			}
		}
	}
	return false
}

func (e *Engine) publishAlertEvent(ctx context.Context, rule db.AlertRule, alertID uuid.UUID, action string) {
	if e.eventPub == nil {
		return
	}
	clusterID := ""
	if rule.ClusterID.Valid {
		clusterID = uuidFromPgtype(rule.ClusterID).String()
	}
	e.eventPub.ClusterEvent(ctx, clusterID, events.KindAlertFired, "alert", alertID.String(), action)
}

// --- Notification Dispatch ---

// dispatchForRule dispatches a notification using the rule's escalation chain at the given level.
func (e *Engine) dispatchForRule(ctx context.Context, rule db.AlertRule, alertID uuid.UUID, value float64, resourceName, state string, escalationLevel int) {
	chain := parseEscalationChain(rule.EscalationChain)
	if len(chain) == 0 {
		return
	}
	idx := escalationLevel
	if idx >= len(chain) {
		idx = len(chain) - 1
	}
	e.dispatchToChannel(ctx, rule, alertID, chain[idx].ChannelID, value, resourceName, state, escalationLevel)
}

// dispatchToChannel dispatches a notification to a specific channel.
//
// Three layers protect downstream services:
//
//  1. The per-channel rate-limiter (token bucket keyed by channel_id) drops
//     a flapping rule's notifications into the DLQ as `rate_limited` rather
//     than drowning Slack/PagerDuty.
//  2. The retry/backoff schedule wraps the actual Send() in 3 attempts with
//     1s/4s waits — absorbs transient endpoint outages.
//  3. On final failure (or rate-limit), a row is written to notification_dlq
//     so the operator can review and replay from the UI.
//
// Errors are deliberately swallowed inside the goroutine: an alert evaluation
// tick must not block on a dead Slack endpoint, and the DLQ row is the
// durable record of the failure.
func (e *Engine) dispatchToChannel(ctx context.Context, rule db.AlertRule, alertID uuid.UUID, channelID uuid.UUID, value float64, resourceName, state string, escalationLevel int) {
	payload := AlertPayload{
		AlertID:         alertID.String(),
		RuleName:        rule.Name,
		RuleID:          rule.ID.String(),
		Severity:        rule.Severity,
		State:           state,
		Metric:          rule.Metric,
		Operator:        rule.Operator,
		Threshold:       rule.Threshold,
		CurrentValue:    value,
		ResourceName:    resourceName,
		NodeName:        resourceName,
		FiredAt:         time.Now().UTC().Format(time.RFC3339Nano),
		EscalationLevel: escalationLevel,
	}
	if rule.ClusterID.Valid {
		payload.ClusterID = uuidFromPgtype(rule.ClusterID).String()
	}

	payload.Message = e.ruleMessage(rule, payload, alertMessage(rule, resourceName, value))

	_ = e.deliver(ctx, channelID, payload, dlqRef{alertID: alertID, ruleID: rule.ID, clusterID: rule.ClusterID}, false)
}

// dlqRef is what a dispatch's dead letter is filed under: its alert and rule,
// uuid.Nil for none, and the cluster the dead-letter reads are scoped by.
type dlqRef struct {
	alertID, ruleID uuid.UUID
	clusterID       pgtype.UUID
}

// SendNotice sends a notification no alert raised — a CVE notice — to one
// channel by the path an alert's takes: the channel's rate limit, the retry
// schedule and, once every attempt has failed, a dead letter filed under
// clusterID. It reports whether the notice was handed to the channel; one
// that was not is logged, and dead-lettered when the channel's settings could
// not be read or its rate limit refused it.
func (e *Engine) SendNotice(ctx context.Context, channelID, clusterID uuid.UUID, payload AlertPayload) bool {
	return e.deliver(ctx, channelID, payload, noticeRef(clusterID), false) == nil
}

// DeliverNotice is SendNotice that waits for the send, retries included: nil only if the channel
// took the notice, for a caller that goes on to say someone was told. ErrRateLimited is a refusal
// by the channel's rate limit, not a failure of the channel.
func (e *Engine) DeliverNotice(ctx context.Context, channelID, clusterID uuid.UUID, payload AlertPayload) error {
	return e.deliver(ctx, channelID, payload, noticeRef(clusterID), true)
}

func noticeRef(clusterID uuid.UUID) dlqRef {
	return dlqRef{clusterID: pgtype.UUID{Bytes: clusterID, Valid: clusterID != uuid.Nil}}
}

// ErrRateLimited is a notice the channel's rate limit refused.
var ErrRateLimited = errors.New("channel rate limit exceeded")

var errNotSent = errors.New("notification not sent")

// deliver hands payload to a channel. Its error says the send was not started, or with wait that
// it did not succeed.
func (e *Engine) deliver(ctx context.Context, channelID uuid.UUID, payload AlertPayload, ref dlqRef, wait bool) error {
	if e.registry == nil || channelID == uuid.Nil {
		return errNotSent
	}

	channel, err := e.queries.GetNotificationChannelEnabled(ctx, channelID)
	if err != nil {
		e.logger.Warn("channel not found or disabled for dispatch", "channel_id", channelID, "error", err)
		return errNotSent
	}

	configJSON, err := crypto.Decrypt(channel.ConfigEncrypted, e.encryptionKey)
	if err != nil {
		e.logger.Error("failed to decrypt channel config", "channel_id", channelID, "error", err)
		// Persistent failure — surface in DLQ so the operator can rotate the key.
		e.writeDLQ(ctx, channel, ref, AlertPayload{}, "decrypt channel config: "+err.Error(), 0, "config_error")
		return errNotSent
	}

	dispatcher, ok := e.registry.Get(channel.ChannelType)
	if !ok {
		e.logger.Warn("no dispatcher for channel type", "type", channel.ChannelType)
		return errNotSent
	}

	// Per-channel rate-limit: a flapping rule shouldn't drown the channel.
	// Refused dispatches are recorded in the DLQ so the operator sees what
	// got blocked rather than the throttling being silent.
	if !e.rateLimiter.Allow(channelID) {
		e.logger.Warn("notification rate-limited",
			"channel_id", channelID, "channel_type", channel.ChannelType, "rule", payload.RuleName)
		e.writeDLQ(ctx, channel, ref, payload,
			"channel rate limit exceeded; flapping rule throttled",
			0, "rate_limited")
		return ErrRateLimited
	}

	// Retry/backoff + DLQ on final failure happen in a detached goroutine so
	// the evaluation tick is never blocked on a dead endpoint.
	if wait {
		if !e.sendWithRetry(channel, ref, payload, json.RawMessage(configJSON), dispatcher) {
			return errNotSent
		}
		return nil
	}
	go e.sendWithRetry(channel, ref, payload, json.RawMessage(configJSON), dispatcher)
	return nil
}

// sendWithRetry runs the retry schedule for a single dispatch and persists
// either the success (MarkAlertNotificationSent) or the final failure (DLQ
// row), and reports which. Splits out from dispatchToChannel for unit testing — the goroutine
// is the boundary that makes the goroutine-internal cleanup ctx loadbearing.
func (e *Engine) sendWithRetry(
	channel db.NotificationChannel,
	ref dlqRef,
	payload AlertPayload,
	configJSON json.RawMessage,
	dispatcher Dispatcher,
) bool {
	// Derive from shutdownCtx so SIGTERM aborts in-flight retries before
	// the pgx pool is torn down. The 60-second cap is well above the
	// 5-second worst-case retry window and dispatcher HTTP timeouts.
	sendCtx, cancel := context.WithTimeout(e.shutdownCtx, 60*time.Second)
	defer cancel()
	sendCtx = ChannelContext(sendCtx, channel)

	attempts, err := retryableSend(sendCtx, func(c context.Context) error {
		return dispatcher.Send(c, configJSON, payload)
	}, e.schedule())

	if err == nil {
		e.logger.Info("notification dispatched",
			"channel_id", channel.ID, "channel_type", channel.ChannelType,
			"state", payload.State, "attempts", attempts)
		if ref.alertID != uuid.Nil {
			_ = e.queries.MarkAlertNotificationSent(sendCtx, ref.alertID)
		}
		return true
	}

	e.logger.Error("notification dispatch failed",
		"channel_id", channel.ID, "channel_type", channel.ChannelType,
		"attempts", attempts, "error", FailureReason(err, configJSON))
	// The dead letter, which every Viewer reads, keeps the failure's class.
	e.writeDLQ(sendCtx, channel, ref, payload, FailureClass(err, configJSON), attempts, "send_failed")
	return false
}

// writeDLQ persists a failure record. Errors during the DLQ write itself are
// logged loudly — at that point we have nowhere else to put the failure.
//
// cluster_id is denormalised from the rule (or directly via the rule's
// cluster_id) so the API layer can filter DLQ entries by the caller's
// accessible clusters even after the rule/alert FKs are SET NULL on delete.
func (e *Engine) writeDLQ(
	ctx context.Context,
	channel db.NotificationChannel,
	ref dlqRef,
	payload AlertPayload,
	lastErr string,
	attempts int,
	failureKind string,
) {
	// The send's own context may be what failed it, expired or cancelled.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	state := "pending"
	if failureKind == "rate_limited" {
		state = "rate_limited"
	}

	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		e.logger.Error("failed to marshal DLQ payload", "error", err)
		payloadJSON = []byte("{}")
	}

	channelIDPg := pgtype.UUID{}
	if channel.ID != uuid.Nil {
		channelIDPg = pgtype.UUID{Bytes: channel.ID, Valid: true}
	}
	alertIDPg := pgtype.UUID{}
	if ref.alertID != uuid.Nil {
		alertIDPg = pgtype.UUID{Bytes: ref.alertID, Valid: true}
	}
	ruleIDPg := pgtype.UUID{}
	if ref.ruleID != uuid.Nil {
		ruleIDPg = pgtype.UUID{Bytes: ref.ruleID, Valid: true}
	}
	// A global (no-cluster) rule's lands as NULL, a cluster-scoped one's
	// under its cluster.
	clusterIDPg := ref.clusterID

	if _, err := e.queries.InsertNotificationDLQ(ctx, db.InsertNotificationDLQParams{
		ChannelID:    channelIDPg,
		ChannelType:  channel.ChannelType,
		ChannelName:  channel.Name,
		AlertID:      alertIDPg,
		RuleID:       ruleIDPg,
		ClusterID:    clusterIDPg,
		Payload:      payloadJSON,
		LastError:    truncateError(lastErr),
		AttemptCount: safeconv.Int32(attempts),
		State:        state,
		FailureKind:  failureKind,
	}); err != nil {
		e.logger.Error("failed to write DLQ entry",
			"channel_id", channel.ID, "channel_type", channel.ChannelType, "error", err)
	}
}

// truncateError caps a stored error message to keep DLQ rows compact.
// 4KB is enough for stack traces with surrounding context but bounds the
// blast radius of an upstream service that returns multi-MB error bodies.
//
// Rewinds to the last UTF-8 rune boundary before the cut so we never
// produce a half-encoded rune — JSONB / TEXT in PostgreSQL would reject
// the insert with `invalid byte sequence for encoding "UTF8"` and we'd
// silently lose the failure record.
func truncateError(s string) string {
	const maxErrLen = 4096
	const marker = "…[truncated]"
	if len(s) <= maxErrLen {
		return s
	}
	end := maxErrLen - len(marker)
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + marker
}

// ErrDLQReplayInFlight is ReplayDLQ's answer when another replay holds the
// entry (or settled it meanwhile): nothing was sent.
var ErrDLQReplayInFlight = errors.New("DLQ entry is already being retried")

// ReplayDLQ retries a single DLQ entry. Looks up the channel referenced by
// the DLQ row (or returns a typed error if it's been deleted), re-decrypts
// the config, and runs the dispatcher with the full retry schedule. On
// success the row is marked `resolved`; on failure the row's attempt
// counter and last_error are updated and the row stays `pending`.
//
// Bypasses the per-channel rate limiter: replay is an explicit operator
// action and shouldn't get throttled by a still-flapping rule.
func (e *Engine) ReplayDLQ(ctx context.Context, dlqID uuid.UUID) error {
	if e.queries == nil || e.registry == nil {
		return fmt.Errorf("alert engine not configured for replay")
	}

	row, err := e.queries.GetNotificationDLQ(ctx, dlqID)
	if err != nil {
		return fmt.Errorf("get DLQ entry: %w", err)
	}
	if row.State == "resolved" || row.State == "dismissed" {
		return fmt.Errorf("DLQ entry already %s", row.State)
	}
	if !row.ChannelID.Valid {
		return fmt.Errorf("channel deleted; cannot replay")
	}

	channelID := uuidFromPgtype(row.ChannelID)
	channel, err := e.queries.GetNotificationChannelEnabled(ctx, channelID)
	if err != nil {
		return fmt.Errorf("channel %s not found or disabled: %w", channelID, err)
	}

	configJSON, err := crypto.Decrypt(channel.ConfigEncrypted, e.encryptionKey)
	if err != nil {
		return fmt.Errorf("decrypt channel config: %w", err)
	}

	dispatcher, ok := e.registry.Get(channel.ChannelType)
	if !ok {
		return fmt.Errorf("no dispatcher registered for channel type %q", channel.ChannelType)
	}

	var payload AlertPayload
	if perr := json.Unmarshal(row.Payload, &payload); perr != nil {
		return fmt.Errorf("unmarshal stored payload: %w", perr)
	}

	// Re-derive trusted rule fields from the live alert_rules row when
	// available. Defends against DLQ-row tampering: a writer with raw DB
	// access cannot rewrite the payload to inject a different rule_name,
	// severity, threshold, etc. into outbound notifications. Fields that
	// have no canonical source (current_value, resource_name, fired_at)
	// remain from the stored payload. If the rule has been deleted, the
	// stored payload is the fallback — by definition the only record left.
	if row.RuleID.Valid {
		ruleID := uuidFromPgtype(row.RuleID)
		if liveRule, rerr := e.queries.GetAlertRule(ctx, ruleID); rerr == nil {
			payload.RuleID = liveRule.ID.String()
			payload.RuleName = liveRule.Name
			payload.Severity = liveRule.Severity
			payload.Metric = liveRule.Metric
			payload.Operator = liveRule.Operator
			payload.Threshold = liveRule.Threshold
			if liveRule.ClusterID.Valid {
				payload.ClusterID = uuidFromPgtype(liveRule.ClusterID).String()
			} else {
				payload.ClusterID = ""
			}
		}
	}
	// Always refresh fired_at to the actual replay time so the downstream
	// service sees a current timestamp rather than the original failure's
	// stale one.
	payload.FiredAt = time.Now().UTC().Format(time.RFC3339Nano)

	// The replay claims the entry, which reads "retrying" while it is in
	// flight: a second replay meanwhile sends nothing. Its outcome is written
	// even when the caller has gone, so it is not left retrying.
	claimed, err := e.queries.ClaimNotificationDLQForReplay(ctx, dlqID)
	if err != nil {
		return fmt.Errorf("claim DLQ entry: %w", err)
	}
	if claimed == 0 {
		return ErrDLQReplayInFlight
	}
	done := context.WithoutCancel(ctx)
	// Bounded well inside the 5 minutes after which a claim may be taken again.
	sendCtx, cancel := context.WithTimeout(ChannelContext(ctx, channel), 2*time.Minute)
	defer cancel()

	attempts, sendErr := retryableSend(sendCtx, func(c context.Context) error {
		return dispatcher.Send(c, json.RawMessage(configJSON), payload)
	}, e.schedule())

	totalAttempts := safeconv.Int32(int(row.AttemptCount) + attempts)
	if sendErr != nil {
		// The entry and the caller get the failure's class; the log the detail.
		class := FailureClass(sendErr, json.RawMessage(configJSON))
		e.logger.Warn("DLQ replay failed", "dlq_id", dlqID, "attempts", attempts,
			"error", FailureReason(sendErr, json.RawMessage(configJSON)))
		_ = e.queries.UpdateNotificationDLQState(done, db.UpdateNotificationDLQStateParams{
			ID:           dlqID,
			State:        "pending",
			LastError:    truncateError(class),
			AttemptCount: totalAttempts,
		})
		return fmt.Errorf("replay failed after %d attempts: %s", attempts, class)
	}

	_ = e.queries.MarkNotificationDLQResolved(done, dlqID)
	if row.AlertID.Valid {
		_ = e.queries.MarkAlertNotificationSent(done, uuidFromPgtype(row.AlertID))
	}
	if !row.RuleID.Valid {
		if _, err := SettlePortalNotice(done, e.queries, payload); err != nil {
			e.logger.Error("recording a replayed portal notice failed", "dlq_id", dlqID, "error", err)
		}
	}
	e.logger.Info("DLQ entry replayed",
		"dlq_id", dlqID, "channel_id", channelID, "attempts", attempts)
	return nil
}

// alertMessage is an alert's own one-line message, the one its history row
// keeps.
func alertMessage(rule db.AlertRule, resourceName string, value float64) string {
	return fmt.Sprintf("%s %s %s on %s (current: %.2f)",
		rule.Metric, rule.Operator, formatThreshold(rule.Threshold), resourceName, value)
}

// ruleMessage is the message a rule's notification carries, on every channel
// type: its template rendered, in which {{.Message}} is the alert's own
// message (builtIn), or "" for a rule with no template, whose channels then
// send their own text alone. A template that fails to render sends builtIn.
func (e *Engine) ruleMessage(rule db.AlertRule, p AlertPayload, builtIn string) string {
	if rule.MessageTemplate == "" {
		return ""
	}
	p.Message = builtIn
	rendered, err := renderTemplate(rule.MessageTemplate, p)
	if err != nil {
		e.logger.Warn("alert rule message template did not render; sending the alert's own message",
			"rule_id", rule.ID, "error", err)
		return builtIn
	}
	return rendered
}

// --- Helpers ---

// escalationStep represents one step in an escalation chain.
type escalationStep struct {
	ChannelID    uuid.UUID `json:"channel_id"`
	DelayMinutes int       `json:"delay_minutes"`
}

func parseEscalationChain(data json.RawMessage) []escalationStep {
	var chain []escalationStep
	if len(data) == 0 {
		return nil
	}
	_ = json.Unmarshal(data, &chain)
	return chain
}

func formatThreshold(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

// compareValue evaluates: value <op> threshold.
func compareValue(value float64, operator string, threshold float64) bool {
	switch operator {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	case "<=":
		return value <= threshold
	case "==":
		return value == threshold
	case "!=":
		return value != threshold
	default:
		return false
	}
}

// cpuPercent turns the stored CPU figure, PVE's 0–1 ratio, into the percent a
// rule's threshold is written in ("CPU Usage (%)"), as the metrics API does.
func cpuPercent(ratio float64) float64 { return ratio * 100 }

// extractNodeMetric extracts the named metric from a node metrics row; for a
// counter metric that is the counter, which counterRates makes a rate.
func extractNodeMetric(m db.GetNodeRecentMetricsRow, metric string) float64 {
	switch metric {
	case "cpu_usage":
		return cpuPercent(m.CpuUsage)
	case "mem_percent":
		if m.MemTotal == 0 {
			return 0
		}
		return float64(m.MemUsed) / float64(m.MemTotal) * 100
	case "disk_read":
		return float64(m.DiskRead)
	case "disk_write":
		return float64(m.DiskWrite)
	case "net_in":
		return float64(m.NetIn)
	case "net_out":
		return float64(m.NetOut)
	default:
		return 0
	}
}

// extractVMMetric extracts the named metric from a VM metrics row; for a
// counter metric that is the counter, which counterRates makes a rate.
func extractVMMetric(m db.GetVMRecentMetricsRow, metric string) float64 {
	switch metric {
	case "cpu_usage":
		return cpuPercent(m.CpuUsage)
	case "mem_percent":
		if m.MemTotal == 0 {
			return 0
		}
		return float64(m.MemUsed) / float64(m.MemTotal) * 100
	case "disk_read":
		return float64(m.DiskRead)
	case "disk_write":
		return float64(m.DiskWrite)
	case "net_in":
		return float64(m.NetIn)
	case "net_out":
		return float64(m.NetOut)
	default:
		return 0
	}
}

func uuidFromPgtype(p pgtype.UUID) uuid.UUID {
	if !p.Valid {
		return uuid.Nil
	}
	id, _ := uuid.FromBytes(p.Bytes[:])
	return id
}
