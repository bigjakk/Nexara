package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/cronspec"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/drs"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/guesttools"
	"github.com/bigjakk/nexara/internal/nodemember"
	"github.com/bigjakk/nexara/internal/notifications"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
	"github.com/bigjakk/nexara/internal/reports"
	"github.com/bigjakk/nexara/internal/rolling"
	"github.com/bigjakk/nexara/internal/safeconv"
	"github.com/bigjakk/nexara/internal/scanner"
	"github.com/bigjakk/nexara/internal/virtiowin"
)

// Scheduler runs due scheduled tasks.
type Scheduler struct {
	queries       *db.Queries
	encryptionKey string
	taskRetention time.Duration
	logger        *slog.Logger
	drsEngine     drsEvaluator
	drsExecutor   drsMigrator
	cveScanner    *scanner.Engine
	alertEngine   *notifications.Engine
	reportGen     *reports.Generator
	rollingOrch   *rolling.Orchestrator
	virtioWin     *virtiowin.Engine
	guestTools    *guesttools.Engine
	eventPub      *events.Publisher
	cache         *proxmox.ClientCache // nil-safe; passed through to sub-engines

	// inTx runs fn in one transaction on the database pool; nil without a pool.
	inTx func(ctx context.Context, fn func(*db.Queries) error) error

	// drsLastEval is when this process last evaluated each cluster. drsMu
	// guards it, because clusters are evaluated side by side.
	drsMu       sync.Mutex
	drsLastEval map[uuid.UUID]time.Time

	// The clusters RunDRS, Run and RunVMImportReconcile have a pass running on.
	drsPasses    clusterPasses
	taskPasses   clusterPasses
	importPasses clusterPasses

	// newClient replaces createClient's cache-then-per-call build when set. nil
	// in production: it is the seam that lets a test point the scheduler at an
	// httptest Proxmox, as drs.Engine's is.
	newClient func(ctx context.Context, clusterID uuid.UUID) (*proxmox.Client, error)
}

// drsEvaluator and drsMigrator are what RunDRS uses of *drs.Engine and
// *drs.Executor, behind interfaces so that its handling of each cluster can be
// tested without one.
type drsEvaluator interface {
	Evaluate(ctx context.Context, clusterID uuid.UUID) (*drs.EvalResult, error)
}

type drsMigrator interface {
	Execute(ctx context.Context, client *proxmox.Client, clusterID uuid.UUID, mode string, recommendations []drs.Recommendation) error
}

// Deps are the pre-built domain engines the scheduler ticks. They come from
// the composition root (internal/app) so the HTTP handlers act on the same
// instances — the scheduler no longer constructs any of them itself.
type Deps struct {
	Queries       *db.Queries
	EncryptionKey string
	TaskRetention time.Duration
	Logger        *slog.Logger
	EventPub      *events.Publisher
	Cache         *proxmox.ClientCache
	Pool          *pgxpool.Pool // for the jobs that need a transaction

	DRSEngine   *drs.Engine
	DRSExecutor *drs.Executor
	CVEScanner  *scanner.Engine
	AlertEngine *notifications.Engine
	ReportGen   *reports.Generator
	RollingOrch *rolling.Orchestrator
	VirtioWin   *virtiowin.Engine
	GuestTools  *guesttools.Engine
}

// New creates a Scheduler over the shared engines in d.
func New(d Deps) *Scheduler {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	var inTx func(ctx context.Context, fn func(*db.Queries) error) error
	if d.Pool != nil {
		inTx = func(ctx context.Context, fn func(*db.Queries) error) error {
			tx, err := d.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			if err := fn(d.Queries.WithTx(tx)); err != nil {
				return err
			}
			return tx.Commit(ctx)
		}
	}
	return &Scheduler{
		inTx:          inTx,
		queries:       d.Queries,
		encryptionKey: d.EncryptionKey,
		taskRetention: d.TaskRetention,
		logger:        logger,
		drsEngine:     d.DRSEngine,
		drsExecutor:   d.DRSExecutor,
		cveScanner:    d.CVEScanner,
		alertEngine:   d.AlertEngine,
		reportGen:     d.ReportGen,
		rollingOrch:   d.RollingOrch,
		virtioWin:     d.VirtioWin,
		guestTools:    d.GuestTools,
		eventPub:      d.EventPub,
		cache:         d.Cache,
		drsLastEval:   make(map[uuid.UUID]time.Time),
	}
}

// taskClaimGuardSeconds is how far we push next_run_at into the future
// when claiming a task. This prevents a re-pickup by a subsequent tick
// (or another scheduler instance during a leader-takeover overlap) while
// the run is in flight; the completion path overwrites next_run_at with
// the real cron-computed value via UpdateTaskLastRun.
//
// taskClaimStaleSeconds is how long after the claim we allow the row to
// be reclaimed by another scheduler. Crash recovery: a process that
// takes the claim and dies stops heartbeating last_run_at; once the
// claim ages out, the row becomes eligible again so the task isn't
// stuck in 'running' forever. Set wider than typical task duration but
// narrow enough that a crashed leader's tasks resume on the new leader.
//
// A batch can still outlast the stale window here, on a cluster that stops
// answering, since its runs are dispatched one after another and each waits for
// the client's timeout. What keeps a later claim off its unstarted rows is that
// the claim leaves out every cluster with a batch still dispatching
// (ClaimDueTasks' busy_cluster_ids).
const (
	taskClaimGuardSeconds = 600 // 10 minutes
	taskClaimStaleSeconds = 600 // 10 minutes
)

// dueTaskClaimer is the subset of db.Querier used by claimDueTasks.
// Carved out so the param wiring (guard/stale) and error pass-through
// can be unit-tested with a small fake without touching the rest of
// the scheduler graph.
type dueTaskClaimer interface {
	ClaimDueTasks(ctx context.Context, arg db.ClaimDueTasksParams) ([]db.ScheduledTask, error)
}

// claimDueTasks invokes ClaimDueTasks with the standard guard/stale
// constants, leaving out the busy clusters. Extracted from Run() so tests can
// verify the params without spinning up a live Postgres.
func claimDueTasks(ctx context.Context, claimer dueTaskClaimer, busy []uuid.UUID) ([]db.ScheduledTask, error) {
	return claimer.ClaimDueTasks(ctx, db.ClaimDueTasksParams{
		GuardSeconds:   taskClaimGuardSeconds,
		StaleSeconds:   taskClaimStaleSeconds,
		BusyClusterIds: busy,
	})
}

// Run finds all due tasks and executes them. Uses an atomic claim
// (SELECT ... FOR UPDATE SKIP LOCKED + status=running + bumped
// next_run_at) so that the same task can't be picked up twice by
// concurrent ticks or by overlapping scheduler instances during a
// leader-takeover window.
//
// Each cluster's runs are dispatched in a goroutine of the cluster's own, one
// after another, so runs due on a cluster that stops answering no longer hold
// back another cluster's, which could push a scheduled reboot out of its
// maintenance window. cmd/nexara starts the next pass without waiting for this
// one, and its claim leaves out the clusters this one is still dispatching on.
// Run returns when its own runs are dispatched.
func (s *Scheduler) Run(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("scheduler Run panicked", "panic", r)
		}
	}()

	// Settle finished runs first, exactly as RunScheduledTaskReconcile's own
	// faster tick does. What that buys is the rows that are NOT due: the tick
	// that starts runs settles them too, even if the other tick were ever
	// unwired. A due row gains little — the claim below overwrites whatever
	// was settled with 'running' in the same pass, and only the log line and
	// the schedule_change event for its finished run remain. Called through
	// the tick's body, which has its own recover, so neither a failure nor a
	// panic in the settle keeps due runs from starting.
	s.RunScheduledTaskReconcile(ctx)

	tasks, err := claimDueTasks(ctx, s.queries, s.taskPasses.busy())
	if err != nil {
		s.logger.Error("failed to claim due tasks", "error", err)
		return
	}

	if len(tasks) == 0 {
		return
	}

	s.logger.Info("executing due scheduled tasks", "count", len(tasks))

	// Group tasks by cluster for client reuse.
	byCluster := make(map[uuid.UUID][]db.ScheduledTask)
	for _, t := range tasks {
		byCluster[t.ClusterID] = append(byCluster[t.ClusterID], t)
	}

	var wg sync.WaitGroup
	for clusterID, clusterTasks := range byCluster {
		// Joined rather than claimed: these rows are this pass's to run even
		// if a pass that overlapped this one started on the cluster too, and
		// the cluster counts as busy until both are done.
		s.taskPasses.join(clusterID)
		s.goClusterPass(&wg, &s.taskPasses, "scheduled_tasks", clusterID, func() {
			s.dispatchClusterTasks(ctx, clusterID, clusterTasks)
		})
	}
	wg.Wait()
}

// dispatchClusterTasks starts one cluster's claimed runs, one after another.
func (s *Scheduler) dispatchClusterTasks(ctx context.Context, clusterID uuid.UUID, tasks []db.ScheduledTask) {
	client, err := s.createClient(ctx, clusterID)
	if err != nil {
		s.logger.Error("failed to create proxmox client for cluster",
			"cluster_id", clusterID, "error", err)
		for _, t := range tasks {
			s.markFailed(ctx, t, fmt.Sprintf("create client: %v", err))
		}
		return
	}

	for _, t := range tasks {
		s.executeTask(ctx, client, t)
	}
}

// RunScheduledTaskReconcile settles scheduled-task runs whose Proxmox task has
// ended: 'dispatched' becomes 'success' or 'failed', from the task_history row
// of the run's UPID (queries/scheduled_tasks.sql,
// ReconcileDispatchedScheduledTasks, has the rules).
//
// Run settles as well, before it claims; this tick exists for responsiveness.
// Run ticks once a minute, and a task ends whenever it ends. The only source is
// task_history, which the collector finalizes on its own sync tick, so this
// reads the database and never Proxmox — one set-based UPDATE per tick, which
// touches nothing while no run is waiting.
func (s *Scheduler) RunScheduledTaskReconcile(ctx context.Context) {
	s.tick(ctx, "scheduled task reconcile panicked", "scheduled tasks: reconcile failed", s.settleDispatchedRuns)
}

// dispatchedRunSettler is the one-method slice of db.Querier that
// settleDispatchedRuns needs, carved out so its params can be asserted with a
// fake (the same shape as dueTaskClaimer).
type dispatchedRunSettler interface {
	ReconcileDispatchedScheduledTasks(
		ctx context.Context, arg db.ReconcileDispatchedScheduledTasksParams,
	) ([]db.ReconcileDispatchedScheduledTasksRow, error)
}

// settleDispatchedRunsOn hands the query the same status constants
// finishTaskRun writes, so the value a dispatched run is recorded with and the
// value the reconcile looks for cannot drift apart: the SQL names neither.
func settleDispatchedRunsOn(
	ctx context.Context, settler dispatchedRunSettler,
) ([]db.ReconcileDispatchedScheduledTasksRow, error) {
	return settler.ReconcileDispatchedScheduledTasks(ctx, db.ReconcileDispatchedScheduledTasksParams{
		DispatchedStatus: runStatusDispatched,
		SucceededStatus:  runStatusSucceeded,
		FailedStatus:     runStatusFailed,
	})
}

func (s *Scheduler) settleDispatchedRuns(ctx context.Context) error {
	return s.settleDispatchedRunsWith(ctx, s.queries)
}

// settleDispatchedRunsWith settles through settler, then logs and announces
// each run it settled.
//
// The announcement is a schedule_change event on the run's cluster, one per
// settled row. It is the only signal an open Schedules tab gets that the row
// changed: the run's own task_update is published when the collector
// finalizes the task, which is BEFORE this settles the row, so the re-read
// that event triggers still finds the run "dispatched". Nothing settled,
// nothing published. eventPub is nil-safe.
func (s *Scheduler) settleDispatchedRunsWith(ctx context.Context, settler dispatchedRunSettler) error {
	rows, err := settleDispatchedRunsOn(ctx, settler)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.LastStatus.String == runStatusFailed {
			s.logger.Warn("scheduled task run failed in Proxmox",
				"task_id", r.ID, "cluster_id", r.ClusterID, "error", r.LastError.String)
		} else {
			s.logger.Info("scheduled task run succeeded", "task_id", r.ID, "cluster_id", r.ClusterID)
		}
		s.eventPub.ClusterEvent(ctx, r.ClusterID.String(), events.KindScheduleChange,
			"schedule", r.ID.String(), r.LastStatus.String)
	}
	return nil
}

// RunDRS evaluates DRS for all enabled clusters, respecting each cluster's
// configured evaluation interval (eval_interval_seconds), and carries out what
// each evaluation recommends.
//
// Each cluster is evaluated and migrated in a goroutine of its own, and a
// cluster whose last pass is still running is left alone. Execute waits up to
// 30 minutes for each migration it starts, as long again for one that HA
// carries out, and a cluster that stops answering held each read of its
// evaluation for the client's whole timeout: handled in turn, one cluster
// migrating or hanging held back every other cluster's evaluation. cmd/nexara
// starts the next pass without waiting for this one. RunDRS returns when the
// clusters it started on are done.
func (s *Scheduler) RunDRS(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("scheduler RunDRS panicked", "panic", r)
		}
	}()

	configs, err := s.queries.ListEnabledDRSConfigs(ctx)
	if err != nil {
		s.logger.Error("failed to list enabled DRS configs", "error", err)
		return
	}

	if len(configs) == 0 {
		return
	}

	now := time.Now()

	var wg sync.WaitGroup
	for _, cfg := range configs {
		// Before the due check, so a cluster still busy with its last pass
		// keeps its queued request, and its last evaluation time, for the
		// pass after.
		if !s.drsPasses.claim(cfg.ClusterID) {
			continue
		}
		s.goClusterPass(&wg, &s.drsPasses, "drs", cfg.ClusterID, func() {
			if s.drsDue(cfg, now) {
				s.runClusterDRS(ctx, cfg, now)
			}
		})
	}
	wg.Wait()
}

// drsEvalTimeout bounds one cluster's evaluation, which only reads. The
// leader's context has no deadline, and a cluster that stopped answering held
// each of its reads for proxmox.CachedClientTimeout, one after another; a
// healthy cluster's evaluation takes seconds. Twice that timeout, so one read
// that takes the whole of it still leaves room for the rest.
const drsEvalTimeout = 2 * proxmox.CachedClientTimeout

// drsDue reports whether cfg's cluster is due an evaluation at now, and if it
// is, records now as its last.
func (s *Scheduler) drsDue(cfg db.DrsConfig, now time.Time) bool {
	s.drsMu.Lock()
	defer s.drsMu.Unlock()
	lastEval, seen := s.drsLastEval[cfg.ClusterID]
	if !drsShouldEvaluate(cfg, lastEval, seen, now) {
		return false
	}
	s.drsLastEval[cfg.ClusterID] = now
	return true
}

// runClusterDRS evaluates one cluster and executes what the evaluation
// recommends.
func (s *Scheduler) runClusterDRS(ctx context.Context, cfg db.DrsConfig, now time.Time) {
	evalCtx, cancel := context.WithTimeout(ctx, drsEvalTimeout)
	result, err := s.drsEngine.Evaluate(evalCtx, cfg.ClusterID)
	cancel()
	if err != nil {
		s.logger.Error("DRS evaluation failed",
			"cluster_id", cfg.ClusterID, "error", err)
		// Leave a queued request set so the next tick retries it, unless
		// it has aged past its own interval — otherwise a cluster whose
		// evaluation fails persistently would keep the bypass latched and
		// re-evaluate every tick forever.
		if cfg.EvalRequestedAt.Valid && now.Sub(cfg.EvalRequestedAt.Time) > drsEvalInterval(cfg) {
			s.clearDRSEvalRequest(ctx, cfg)
		}
		return
	}

	// Evaluation succeeded, so an operator's queued request has been
	// honoured. Clear it against the timestamp we READ rather than now():
	// a request stamped while this pass was running is newer, fails the
	// `<=` guard, and survives to be serviced by the following tick.
	s.clearDRSEvalRequest(ctx, cfg)

	if result != nil && result.BlockedByNativeCRS {
		s.logger.Debug("DRS skipped: Proxmox native CRS auto-rebalance is active",
			"cluster_id", cfg.ClusterID)
		return
	}

	if result == nil || len(result.Recommendations) == 0 {
		return
	}

	recommendations := result.Recommendations
	s.logger.Info("DRS produced recommendations",
		"cluster_id", cfg.ClusterID, "count", len(recommendations))

	client, err := s.createClient(ctx, cfg.ClusterID)
	if err != nil {
		s.logger.Error("failed to create proxmox client for DRS",
			"cluster_id", cfg.ClusterID, "error", err)
		return
	}

	if err := s.drsExecutor.Execute(ctx, client, cfg.ClusterID, cfg.Mode, recommendations); err != nil {
		s.logger.Error("DRS execution failed",
			"cluster_id", cfg.ClusterID, "error", err)
	}
}

// defaultDRSEvalInterval applies when a config carries a non-positive
// eval_interval_seconds.
const defaultDRSEvalInterval = 300 * time.Second

// drsEvalInterval is the per-cluster evaluation interval, defaulted.
func drsEvalInterval(cfg db.DrsConfig) time.Duration {
	if interval := time.Duration(cfg.EvalIntervalSeconds) * time.Second; interval > 0 {
		return interval
	}
	return defaultDRSEvalInterval
}

// drsTickSlack is how much earlier than its interval a cluster counts as due. The scheduler
// ticks every minute, a fraction of a second early or late, and without it a tick that came early
// left the evaluation to the next one, so a 60 s interval was often 120 s.
const drsTickSlack = 5 * time.Second

// drsShouldEvaluate decides whether a cluster is due. seen reports whether
// lastEval came from the in-memory map (a cluster never evaluated by this
// process always runs, which is what makes a new leader pick up the whole
// fleet on its first pass).
//
// A queued operator request (eval_requested_at, migration 000079) bypasses the
// interval for exactly one pass — that is the whole reason the manual trigger
// can hand execution to the leader without waiting out the interval.
func drsShouldEvaluate(cfg db.DrsConfig, lastEval time.Time, seen bool, now time.Time) bool {
	if cfg.EvalRequestedAt.Valid {
		return true
	}
	if !seen {
		return true
	}
	return now.Sub(lastEval) >= drsEvalInterval(cfg)-drsTickSlack
}

// drsEvalRequestClearer is the one-method slice of db.Querier that
// clearDRSEvalRequest needs, carved out so the params can be asserted with a
// fake (same shape as dueTaskClaimer).
type drsEvalRequestClearer interface {
	ClearDRSEvalRequest(ctx context.Context, arg db.ClearDRSEvalRequestParams) error
}

// clearDRSEvalRequestOn clears the queue slot using the timestamp read from
// cfg, never now(): the `eval_requested_at <= $2` guard in the query is what
// keeps a request stamped mid-pass alive for the next tick.
func clearDRSEvalRequestOn(ctx context.Context, clearer drsEvalRequestClearer, cfg db.DrsConfig) error {
	if !cfg.EvalRequestedAt.Valid {
		return nil
	}
	return clearer.ClearDRSEvalRequest(ctx, db.ClearDRSEvalRequestParams{
		ClusterID:       cfg.ClusterID,
		EvalRequestedAt: cfg.EvalRequestedAt,
	})
}

func (s *Scheduler) clearDRSEvalRequest(ctx context.Context, cfg db.DrsConfig) {
	if err := clearDRSEvalRequestOn(ctx, s.queries, cfg); err != nil {
		s.logger.Warn("failed to clear DRS evaluation request",
			"cluster_id", cfg.ClusterID, "error", err)
	}
}

// RunKEVRefresh refreshes the local CISA KEV catalog cache. The feed is small
// (~1500 entries) and updated multiple times per week — refreshing hourly is
// cheap and keeps the "actively exploited" signal current. Best-effort:
// failures are logged but don't impact scans (existing cache stays usable).
//
// Reuses the scanner Engine's shared KEV client (and its underlying HTTP
// client) so the hourly refresh and the per-cluster scan share a connection
// pool, redirect policy, and SSRF dial guard.
func (s *Scheduler) RunKEVRefresh(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("KEV refresh panicked", "panic", r)
		}
	}()

	kev := s.cveScanner.KEVClient()
	written, err := kev.Refresh(ctx)
	if err != nil {
		s.logger.Warn("KEV refresh failed", "error", err)
		return
	}
	s.logger.Info("KEV refresh complete", "entries", written)
}

// virtioWinHistoryRetention bounds how long finished virtio-win download rows
// are kept. Downloads are infrequent (one per release per cluster), so this is
// generous enough to stay a useful audit trail.
const virtioWinHistoryRetention = 90 * 24 * time.Hour

// RunVirtioWinCheck refreshes the upstream virtio-win catalog and brings every
// cluster whose check has come due in line with its target version.
//
// One upstream fetch serves every cluster: the catalog is global, and only the
// per-cluster reconciliation against storage is fanned out. Downloads are
// dispatched, not awaited — download-url returns a UPID and RunVirtioWinReconcile
// follows it, so an 837 MiB transfer never holds this tick open.
//
// The tick itself is now a cheap minutely poll rather than a six-hourly sweep:
// each cluster carries its own next_check_at, so an operator can aim the check
// — and the ~840 MiB fetch it dispatches — at a maintenance window. When
// nothing is due this costs one indexed query and returns.
func (s *Scheduler) RunVirtioWinCheck(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("virtio-win check panicked", "panic", r)
		}
	}()
	// Deferred, so retention covers the early returns below too: at the tail
	// it ran only on a tick that found work, and the tick that finds nothing
	// due is exactly the one a switched-off cluster produces forever.
	defer s.virtioWin.TrimHistory(ctx, virtioWinHistoryRetention)

	// Check who wants this BEFORE touching the network. Refreshing
	// unconditionally would make every install — air-gapped ones included —
	// reach out to fedorapeople.org for a feature nobody enabled. No cluster
	// due, no outbound request.
	configs, err := s.queries.ListDueVirtioWinConfigs(ctx)
	if err != nil {
		s.logger.Warn("virtio-win: list due configs failed", "error", err)
		return
	}
	if len(configs) == 0 {
		return
	}

	latest, err := s.virtioWin.RefreshCatalog(ctx)
	if err != nil {
		// Keep going: a cluster may still be behind on a version already in the
		// catalog, and that is worth acting on even when upstream is unreachable.
		s.logger.Warn("virtio-win: upstream catalog refresh failed", "error", err)
	} else {
		s.logger.Debug("virtio-win: catalog refreshed", "latest", latest.Version, "stable", latest.IsStable)
	}
	for _, cfg := range configs {
		download, syncErr := s.virtioWin.SyncCluster(ctx, cfg)
		// Unconditional, and before the logging: this is what arms the next
		// check. Skipping it on any path leaves next_check_at in the past, and
		// the cluster is then re-synced every single minute.
		s.virtioWin.MarkChecked(ctx, cfg, syncErr)
		switch {
		case syncErr != nil:
			s.logger.Warn("virtio-win: cluster sync failed",
				"cluster_id", cfg.ClusterID, "storage", cfg.Storage, "error", syncErr)
		case download != nil:
			s.logger.Info("virtio-win: download dispatched",
				"cluster_id", cfg.ClusterID, "storage", cfg.Storage,
				"version", download.Version, "node", download.Node, "upid", download.Upid)
			s.trackTask(ctx, virtioWinDownloadTask(*download))
		}
	}
}

// RunGuestToolsPass detects installed guest tools across every cluster with the
// feature on, and stages updates for guests that are behind.
//
// Hourly rather than minutely: this reaches into every running Windows guest
// with a registry read, and nothing about a driver version changes on a shorter
// timescale than an operator installing something.
func (s *Scheduler) RunGuestToolsPass(ctx context.Context) {
	s.tick(ctx, "guest tools pass panicked", "guest tools: pass failed", s.guestTools.RunPass)
}

// RunGuestToolsReconcile advances guests with an update in flight.
//
// Separate from the pass, and far more frequent, because a staged install fires
// on the guest's own reboot — which Nexara neither triggers nor observes. The
// only way to learn the outcome is to keep checking for the result file the
// in-guest updater leaves behind.
func (s *Scheduler) RunGuestToolsReconcile(ctx context.Context) {
	s.tick(ctx, "guest tools reconcile panicked", "guest tools: reconcile failed", s.guestTools.Reconcile)
}

// RunVirtioWinReconcile advances in-flight virtio-win downloads by polling the
// Proxmox tasks they became. Separate from the check tick because the check is
// a 6-hourly upstream poll while a download needs following minute by minute —
// and because the transfer outlives any in-process watcher.
func (s *Scheduler) RunVirtioWinReconcile(ctx context.Context) {
	s.tick(ctx, "virtio-win reconcile panicked", "virtio-win: reconcile failed", s.virtioWin.Reconcile)
}

// tick runs one engine pass, isolating the scheduler from it: a panic is
// logged instead of taking the process down, and a returned error is a warning
// rather than a reason to stop ticking.
//
// No nil check on the engine: internal/app builds every one of them whenever
// Queries is set, and the binary exits before that if it cannot reach the
// database — so a nil here is unreachable, and pretending otherwise made the
// guards read as a defence the unguarded call sites did not have.
func (s *Scheduler) tick(ctx context.Context, panicMsg, failMsg string, run func(context.Context) error) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error(panicMsg, "panic", r)
		}
	}()
	if err := run(ctx); err != nil {
		s.logger.Warn(failMsg, "error", err)
	}
}

// virtioWinDownloadTask describes a dispatched virtio-win download.
func virtioWinDownloadTask(row db.VirtioWinDownload) trackTaskParams {
	return trackTaskParams{
		ClusterID:    row.ClusterID,
		Node:         row.Node,
		ResourceType: "storage",
		ResourceID:   row.Storage,
		Action:       "virtio_win_download",
		UPID:         row.Upid,
		TaskType:     "download",
		Description:  "Download virtio-win " + row.Version + " to " + row.Storage,
		Source:       slog.String("download_id", row.ID.String()),
		Details: map[string]string{
			"upid":     row.Upid,
			"node":     row.Node,
			"storage":  row.Storage,
			"version":  row.Version,
			"filename": row.Filename,
		},
	}
}

// RunReportRetention deletes scheduled-report runs older than 90 days. The
// retention SQL was defined alongside the report generator but never invoked
// — without this tick, scheduled-report rows accumulate forever. On-demand
// runs (schedule_id IS NULL) are preserved unconditionally.
func (s *Scheduler) RunReportRetention(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("report retention panicked", "panic", r)
		}
	}()
	if err := s.queries.CleanupOldReportRuns(ctx); err != nil {
		s.logger.Warn("report retention failed", "error", err)
		return
	}
	s.logger.Debug("report retention complete")
}

// RunTaskRetention deletes terminal task_history rows older than the configured
// TASK_HISTORY_RETENTION window. Mirrors RunReportRetention; the underlying
// delete is guarded on status != 'running', so in-flight tasks (long disk
// moves, migrations) are never removed. Without this tick, completed/failed
// task rows would accumulate forever — ClearCompleted is manual-only.
func (s *Scheduler) RunTaskRetention(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("task retention panicked", "panic", r)
		}
	}()
	if err := s.queries.DeleteCompletedTasks(ctx, time.Now().Add(-s.taskRetention)); err != nil {
		s.logger.Warn("task retention failed", "error", err)
		return
	}
	s.logger.Debug("task retention complete")
}

// RunSessionRetention deletes the session rows that have expired. Mirrors
// RunTaskRetention. Nothing reads an expired row as anything but absent, and
// without this tick every sign-in's row was kept forever.
func (s *Scheduler) RunSessionRetention(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("session retention panicked", "panic", r)
		}
	}()
	deleted, err := s.queries.DeleteExpiredSessions(ctx)
	if err != nil {
		s.logger.Warn("session retention failed", "error", err)
		return
	}
	s.logger.Debug("session retention complete", "deleted_sessions", deleted)
}

// RunPendingAccountCleanup deletes the local accounts an invite created that never
// got a password: no password, no role, no live set-password link and no part in an
// active portal machine. Each deletion
// is audited, as a routine row: it stays in the audit log and out of the activity feed.
func (s *Scheduler) RunPendingAccountCleanup(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("pending account cleanup panicked", "panic", r)
		}
	}()
	if s.inTx == nil {
		s.logger.Warn("pending account cleanup has no database transaction to run in")
		return
	}
	var removed []uuid.UUID
	// Two statements in one transaction: the first locks the candidates (skipping any
	// an invite holds), the second deletes them and re-checks every condition on a
	// fresh snapshot, so an invite that committed in between keeps its account.
	err := s.inTx(ctx, func(q *db.Queries) error {
		ids, err := q.ListStalePendingAccountCandidates(ctx)
		if err != nil || len(ids) == 0 {
			return err
		}
		removed, err = q.DeleteStalePendingAccounts(ctx, ids)
		return err
	})
	if err != nil {
		s.logger.Warn("pending account cleanup failed", "error", err)
		return
	}
	details, _ := json.Marshal(map[string]string{"reason": "invite expired without a password"})
	for _, id := range removed {
		if err := audit.Write(ctx, s.queries, s.eventPub, db.InsertAuditLogParams{
			UserID:       pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
			ResourceType: "user", ResourceID: id.String(), Action: "pending_account_removed",
			Details: details, Routine: true,
		}); err != nil {
			s.logger.Warn("pending account cleanup: could not record a removal", "user_id", id, "error", err)
		}
	}
	if len(removed) > 0 {
		s.logger.Info("pending account cleanup complete", "removed", len(removed))
	}
}

// cveScanHistoryKeep is how many of each cluster's newest CVE scans
// RunCVEScanRetention keeps: the 20 the Security page's Scan History lists
// (?limit=20 in frontend/src/features/security/api/cve-queries.ts), so every
// scan it lists can be opened. Everything else that reads a scan reads one:
// the newest, as the Patch status report and the schedule's due check do, or
// the latest completed, which the posture card reads and the query keeps
// however old. A count rather than an age, because schedules differ: the same
// 20 are under a day of hourly scans and 20 days of the default daily ones.
const cveScanHistoryKeep = 20

// RunCVEScanRetention deletes each cluster's CVE scans beyond its newest
// cveScanHistoryKeep, with their node results and vulnerabilities. Mirrors
// RunTaskRetention; PruneCVEScanHistory never deletes a cluster's latest
// completed scan or one still running. Without this tick every scan's rows
// were kept forever, 24 scans a day on an hourly schedule.
func (s *Scheduler) RunCVEScanRetention(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("CVE scan retention panicked", "panic", r)
		}
	}()
	deleted, err := s.queries.PruneCVEScanHistory(ctx, cveScanHistoryKeep)
	if err != nil {
		s.logger.Warn("CVE scan retention failed", "error", err)
		return
	}
	// Info, so the first pass after an upgrade, which deletes every scan
	// beyond each cluster's newest, is on record.
	if deleted > 0 {
		s.logger.Info("CVE scan retention deleted old scans", "deleted_scans", deleted, "keep_newest", cveScanHistoryKeep)
		return
	}
	s.logger.Debug("CVE scan retention complete")
}

// CVEScanTick is how often RunCVEScanning looks for a cluster due a scan.
// Each cluster's own interval decides when one runs, so the tick only has to
// be fine enough for the shortest interval offered, one hour, to keep time; a
// tick with nothing due is a few small reads.
const CVEScanTick = time.Minute

// cveScanDue reports whether a cluster whose latest scan row was created at
// last is due another under interval. The row is created a moment after the
// tick that starts the scan, so one interval on, the tick sees a little less
// than the interval elapsed; half a tick of slack stops that pushing every
// scan a whole tick late. With the old 6-hour tick and no slack, a 24-hour
// schedule ran about every 30 hours and an hourly one every 6.
func cveScanDue(now, last time.Time, interval time.Duration) bool {
	return now.Sub(last) >= interval-CVEScanTick/2
}

// RunCVEScanning runs CVE scans for clusters based on their schedule configuration.
// Clusters with no schedule config default to enabled with a 24-hour interval.
func (s *Scheduler) RunCVEScanning(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("scheduler RunCVEScanning panicked", "panic", r)
		}
	}()

	// Self-heal scans stuck in running/pending by a crash or restart —
	// they block manual triggers and post-rolling-update rescans.
	if swept, err := s.queries.FailStaleCVEScans(ctx); err != nil {
		s.logger.Warn("failed to sweep stale CVE scans", "error", err)
	} else if swept > 0 {
		s.logger.Info("swept stale CVE scans", "count", swept)
	}

	clusters, err := s.queries.ListClusters(ctx)
	if err != nil {
		s.logger.Error("failed to list clusters for CVE scanning", "error", err)
		return
	}

	// Build a map of schedule configs for quick lookup
	schedules := make(map[uuid.UUID]struct {
		enabled  bool
		interval time.Duration
	})
	scheds, err := s.queries.ListEnabledCVEScanSchedules(ctx)
	if err != nil {
		s.logger.Warn("failed to list CVE scan schedules, using defaults", "error", err)
	}
	for _, sc := range scheds {
		schedules[sc.ClusterID] = struct {
			enabled  bool
			interval time.Duration
		}{enabled: sc.Enabled, interval: time.Duration(sc.IntervalHours) * time.Hour}
	}

	for _, cluster := range clusters {
		if !cluster.IsActive {
			continue
		}

		// Look up schedule config; default to enabled / 24h
		sched, hasConfig := schedules[cluster.ID]
		if hasConfig {
			if !sched.enabled {
				continue
			}
		} else {
			// Check if there's a disabled schedule (not in the "enabled" list)
			cfg, cfgErr := s.queries.GetCVEScanSchedule(ctx, cluster.ID)
			if cfgErr == nil && !cfg.Enabled {
				continue
			}
			sched.interval = 24 * time.Hour
		}

		// Check if last scan was within the configured interval
		lastScan, err := s.queries.GetLatestCVEScan(ctx, cluster.ID)
		if err == nil && !cveScanDue(time.Now(), lastScan.CreatedAt, sched.interval) {
			continue
		}

		// ScanCluster logs the start, once it has nodes to scan.
		scanID, err := s.cveScanner.ScanCluster(ctx, cluster.ID)
		if errors.Is(err, scanner.ErrNoNodes) {
			// No scan row is made, so it is due again next tick and its first
			// scan follows the nodes' first sync within a minute; Debug, or
			// it would be logged every minute until then.
			s.logger.Debug("CVE scan skipped: no nodes on record yet", "cluster_id", cluster.ID, "cluster_name", cluster.Name)
			continue
		}
		if err != nil {
			s.logger.Error("CVE scan failed",
				"cluster_id", cluster.ID, "error", err)
			continue
		}

		s.logger.Info("CVE scan completed",
			"cluster_id", cluster.ID, "cluster_name", cluster.Name, "scan_id", scanID)

		if s.eventPub != nil {
			s.eventPub.ClusterEvent(ctx, cluster.ID.String(), events.KindCVEScan, "cve_scan", scanID.String(), "completed")
		}
	}
}

// snapshotParams holds decoded params for snapshot actions.
type snapshotParams struct {
	// SnapName is the PREFIX of every run's snapshot name, not the name
	// itself; see scheduledSnapshotName.
	SnapName    string `json:"snap_name"`
	Description string `json:"description"`
	VMState     bool   `json:"vmstate"`
}

// The last_status values the scheduler writes for a scheduled task's run.
//
// A row goes NULL (never run) → 'running' → 'dispatched' or 'failed' → and,
// from 'dispatched', 'success' or 'failed'. 'running' is the claim, written as
// a literal by ClaimDueTasks while the run is being started. finishTaskRun
// records how the run left the scheduler: 'dispatched' with the UPID of the
// task it started, or 'failed' with the reason nothing could be followed.
// RunScheduledTaskReconcile settles a dispatched run once its task has ended.
//
// 'dispatched' is why this vocabulary exists. The call that starts a snapshot
// or reboot returns as soon as Proxmox has forked the worker, and Proxmox
// refuses much of what it refuses INSIDE the worker — "snapshot name '…'
// already used", "snapshot feature is not available". The scheduler used to
// write 'success' when that call returned, which recorded that the run had
// been SENT: the schedule read Success while every run's task failed, and the
// failure showed only in the task history.
//
// It is deliberately not 'running'. That is the claim's in-flight marker —
// ClaimDueTasks will not claim a row reading 'running' until the claim goes
// stale — so writing it for the life of a Proxmox task would give one field
// two meanings: a run that came due while the previous task was still going
// would be skipped as in flight, and then, once the stale window had passed,
// taken over as if its claimant had crashed.
//
// A schedule that fires again before its previous run's task has finished and
// been settled starts a new run over it: the claim clears the old UPID, so the
// status follows the newer run, and the older run's outcome stays in
// task_history (Events → Tasks) only.
//
// The SPA reads all four (frontend/src/features/vms/lib/schedule-status.ts),
// and the schedules listing's API description restates them;
// TestRunStatusVocabularyMatchesTheSPA and
// TestScheduleStatusVocabularyIsDescribed hold those copies to RunStatusValues.
const (
	// runStatusClaimed is the claim's marker. ClaimDueTasks writes it as a
	// literal; it is named here so the vocabulary is one list in Go, and
	// TestRunStatusVocabularyMatchesTheSPA pins it to that literal.
	runStatusClaimed    = "running"
	runStatusDispatched = "dispatched"
	runStatusSucceeded  = "success"
	runStatusFailed     = "failed"
)

// RunStatusValues returns every last_status value a scheduled task's run can
// leave, sorted. Exported for the guard in package api that compares it with
// what the schedules listing tells callers; package api imports this package,
// not the other way round.
func RunStatusValues() []string {
	return slices.Sorted(slices.Values([]string{
		runStatusClaimed, runStatusDispatched, runStatusSucceeded, runStatusFailed,
	}))
}

// noTaskIDError is what a run records when Proxmox accepted its call and gave
// back no UPID. Snapshot and reboot always start a task, so this is not
// expected — but with no UPID there is nothing to follow, and recording the
// run as anything but failed would claim an outcome nobody saw.
const noTaskIDError = "Proxmox returned no task ID for this run, so how it ended cannot be followed"

// runOutcome is how one run left the scheduler: what finishTaskRun records.
type runOutcome struct {
	// status is runStatusDispatched or runStatusFailed. It is never
	// runStatusSucceeded: only the end of the task itself can say that, and
	// the reconcile is what reads it.
	status string
	// err is why the run failed before there was a task to follow. Empty for
	// a dispatched run.
	err string
	// upid is the task the run started, which the reconcile follows. Empty for
	// a failed run.
	upid string
}

// dispatchOutcome is the record of a run whose dispatch returned upid and err.
func dispatchOutcome(upid string, err error) runOutcome {
	switch {
	case err != nil:
		return runOutcome{status: runStatusFailed, err: err.Error()}
	case upid == "":
		return runOutcome{status: runStatusFailed, err: noTaskIDError}
	default:
		return runOutcome{status: runStatusDispatched, upid: upid}
	}
}

func (s *Scheduler) executeTask(ctx context.Context, client *proxmox.Client, task db.ScheduledTask) {
	now := time.Now()
	var upid string

	// task.Node is the node the caller named when the schedule was created,
	// and both actions send it to Proxmox as /nodes/{node}/…, which pveproxy
	// resolves and dials whatever it names. The API refuses a non-member at
	// creation, but a row can predate that check, so it is checked again at
	// every run: a run for a node the cluster does not hold fails with the
	// reason in last_error and dials nothing. The schedule stays enabled.
	execErr := nodemember.Require(ctx, s.queries, task.ClusterID, task.Node)
	if lookupErr := (*nodemember.LookupError)(nil); errors.As(execErr, &lookupErr) {
		s.logger.Error("scheduled task: node membership lookup failed",
			"task_id", task.ID, "error", lookupErr.Err)
	}

	if execErr == nil {
		switch task.Action {
		case "snapshot":
			upid, execErr = s.executeSnapshot(ctx, client, task, now)
		case "reboot":
			upid, execErr = s.executeReboot(ctx, client, task)
		default:
			execErr = fmt.Errorf("unsupported action: %s", task.Action)
		}
	}

	run := dispatchOutcome(upid, execErr)
	if run.status == runStatusFailed {
		s.logger.Error("scheduled task failed",
			"task_id", task.ID, "action", task.Action, "error", run.err)
	} else {
		s.logger.Info("scheduled task dispatched",
			"task_id", task.ID, "action", task.Action, "upid", run.upid)
	}

	s.finishTaskRun(ctx, task, now, run)
}

// finishTaskRun records how a run left the scheduler and arms the next one.
// For a dispatched run that is not how the run ENDED — the task is still
// running in Proxmox — so it records the UPID, and RunScheduledTaskReconcile
// settles the row once the task has finished.
//
// now is when the run STARTED, not when it finished, so a long run does not
// push its own next occurrence out by its duration.
//
// When the cron can no longer yield a future run there is no safe value to
// write: a NULL next_run_at reads as "due now" in this table's due predicate,
// which would claim and RE-RUN this task — the reboot or snapshot it carries —
// on every tick. Park it instead, with the reason on the row. The run's own
// outcome rides along, independent of the schedule being unusable: a run that
// DID fail must not have its reason replaced by the schedule message, since
// last_error is the only field the operator sees, and a dispatched run is
// parked as dispatched, so that its task still settles it.
func (s *Scheduler) finishTaskRun(ctx context.Context, task db.ScheduledTask, now time.Time, run runOutcome) {
	nextRun, cronErr := cronspec.NextRunTime(task.Schedule, now)
	if cronErr != nil {
		s.parkUnschedulableTask(ctx, task, cronErr, run)
		return
	}

	if err := s.queries.UpdateTaskLastRun(ctx, db.UpdateTaskLastRunParams{
		ID:         task.ID,
		LastRunAt:  pgtype.Timestamptz{Time: now, Valid: true},
		NextRunAt:  pgtype.Timestamptz{Time: nextRun, Valid: true},
		LastStatus: pgtype.Text{String: run.status, Valid: true},
		LastError:  pgtype.Text{String: run.err, Valid: run.err != ""},
		LastUpid:   pgtype.Text{String: run.upid, Valid: run.upid != ""},
	}); err != nil {
		s.logger.Error("failed to update task last run", "task_id", task.ID, "error", err)
	}
}

// scheduledGuestFamily is the guest family a stored resource_type names.
//
// It starts at 1 so that the zero value — what the map lookup below yields for
// a resource_type nothing here handles — matches neither branch and falls to
// the default. A family of 0 that happened to mean "VM" would turn an unknown
// type into a qemu call on whatever resource_id was stored.
type scheduledGuestFamily int

const (
	guestFamilyVM scheduledGuestFamily = iota + 1
	guestFamilyCT
)

// scheduledResourceTypes is the resource_type vocabulary this scheduler has a
// branch for, and the single place it is written down.
//
// It exists because a value outside it fails in the worst way available: the
// row is accepted at creation, the UI shows the schedule as armed, and every
// fire from then on returns "unsupported resource type" into last_error where
// only someone already looking finds it. The API declaration that admits the
// value is a separate copy of this list — internal/api/registry_schedules.go
// carries it as the resource_type Enum — and
// TestScheduleResourceTypeVocabulary pins the two against each other, for the
// reason validScheduleActions records for the action vocabulary: two copies of
// one list drift, and this one drifted to "lxc" in the published docs while
// the branches below only ever matched "ct".
//
// "ct" rather than Proxmox's own "lxc" because "ct" is what is STORED. The SPA
// has always sent it (SchedulePanel.tsx), these branches have always read it,
// and internal/api/handlers.snapshotScheduleGuestKind keys on it; renaming the
// wire value would strand every scheduled_tasks row an install already holds.
var scheduledResourceTypes = map[string]scheduledGuestFamily{
	"vm": guestFamilyVM,
	"ct": guestFamilyCT,
}

// ResourceTypeKeys returns the resource types a scheduled task may name,
// sorted. Exported for the guard in package api that compares them against the
// declared Enum; package api imports this package rather than the other way
// round, so the comparison reads the list from here.
func ResourceTypeKeys() []string { return slices.Sorted(maps.Keys(scheduledResourceTypes)) }

// autoSnapshotPrefix is the prefix a run's snapshot takes when the task stores
// no snap_name.
const autoSnapshotPrefix = "auto"

// scheduledSnapshotName is the name one run of a snapshot task gives its
// snapshot: the stored snap_name as a PREFIX, then the run's date and time in
// UTC (proxmox.TimestampedSnapshotName) — "nightly-20260926-020000".
//
// Never the stored value alone. A guest holds each snapshot name once, so a
// name sent on every run worked exactly once: the first run took the snapshot
// and every later run's task failed with "snapshot name already used". An
// empty snap_name always got a timestamp; a typed one now gets the same one,
// which leaves "auto" as nothing more than the default prefix.
//
// A stored prefix longer than proxmox.SnapshotNamePrefixMaxLen is cut to it.
// Only a row written before the API began refusing such a prefix can hold one:
// snap_name was sent verbatim then, so up to 40 characters were accepted, and
// before v1.14.0 any length at all. Such a row had failed on every run after
// its first, like every row with a typed name; cutting lets it run again with
// nothing for the operator to do, where refusing would leave it failing until
// someone deleted and re-created it (the SPA has no edit form). The cut is at
// a byte, which is a character for every name Proxmox accepts, since
// pve-configid is ASCII; a stored name that is not ASCII fails the client's
// check however it is cut.
//
// The name is in UTC whatever zone now is in, and now itself is left alone. It
// is the server's local time — UTC unless the container is given a zone —
// because it is also what finishTaskRun records as last_run_at and computes
// the next run from, and a cron expression without a CRON_TZ= or TZ= prefix
// fires on that local clock. So on an install that sets TZ, a "0 2 * * *"
// schedule still fires at 02:00 local, and its names show that instant in UTC.
// Where the local zone has daylight saving, a cron time inside the hour a
// fall-back repeats fires twice. Named from the local clock, the second run
// could ask for the first one's name and fail "already used" — it did whenever
// the two started in the same second, which the steady one-minute tick makes
// likely. In UTC it gets a name of its own, so it succeeds, and takes a second
// snapshot that hour.
//
// Names were on the local clock until they moved to UTC, so on an install that
// sets TZ the time in new names, and sometimes the date, moves by the zone's
// offset while every schedule keeps its local times. East of UTC that can,
// rarely, fail runs in the first hours after the upgrade with "already used":
// only when a run's new UTC name matches, to the second, the local name of an
// earlier snapshot of the same guest taken exactly the offset before it. Only an "auto" schedule has
// such names — a typed snap_name was sent verbatim until it became a prefix —
// and a restart starts the one-minute tick afresh, so the same second is
// chance. Later runs succeed with nothing for the operator to do.
func scheduledSnapshotName(stored string, now time.Time) string {
	prefix := stored
	if prefix == "" {
		prefix = autoSnapshotPrefix
	}
	// The portal tells its own snapshots by this prefix: a schedule saved before the API refused
	// it takes the default one.
	if strings.HasPrefix(strings.ToLower(prefix+"-"), "portal-") {
		prefix = autoSnapshotPrefix
	}
	if len(prefix) > proxmox.SnapshotNamePrefixMaxLen {
		prefix = prefix[:proxmox.SnapshotNamePrefixMaxLen]
	}
	return proxmox.TimestampedSnapshotName(prefix, now)
}

// executeSnapshot takes one run's snapshot and returns the UPID of the task
// that takes it. now is when the run started — the instant finishTaskRun
// records as last_run_at — and it names the snapshot, so the name and the run's
// record are the same instant, the name showing it in UTC.
//
// A nil error says Proxmox STARTED the task, not that the snapshot exists:
// Proxmox refuses a name the guest already holds, or storage that cannot
// snapshot, inside the task, after this call has returned.
func (s *Scheduler) executeSnapshot(ctx context.Context, client *proxmox.Client, task db.ScheduledTask, now time.Time) (string, error) {
	var params snapshotParams
	if err := json.Unmarshal(task.Params, &params); err != nil {
		return "", fmt.Errorf("unmarshal snapshot params: %w", err)
	}

	snapName := scheduledSnapshotName(params.SnapName, now)

	sp := proxmox.SnapshotParams{
		SnapName:    snapName,
		Description: params.Description,
		VMState:     params.VMState,
	}

	var upid string
	var err error
	switch scheduledResourceTypes[task.ResourceType] {
	case guestFamilyVM:
		upid, err = client.CreateVMSnapshot(ctx, task.Node, mustAtoi(task.ResourceID), sp)
	case guestFamilyCT:
		upid, err = client.CreateCTSnapshot(ctx, task.Node, mustAtoi(task.ResourceID), sp)
	default:
		return "", fmt.Errorf("unsupported resource type for snapshot: %s", task.ResourceType)
	}
	if err != nil {
		return "", err
	}
	s.trackTask(ctx, scheduledTask(task, upid, "scheduled_snapshot",
		fmt.Sprintf("Scheduled snapshot %s — %s %s", snapName, task.ResourceType, task.ResourceID)))
	return upid, nil
}

// executeReboot reboots the guest and returns the UPID of the reboot task; as
// with executeSnapshot, a nil error says only that the task was started.
func (s *Scheduler) executeReboot(ctx context.Context, client *proxmox.Client, task db.ScheduledTask) (string, error) {
	vmid := mustAtoi(task.ResourceID)
	var upid string
	var err error
	switch scheduledResourceTypes[task.ResourceType] {
	case guestFamilyVM:
		upid, err = client.RebootVM(ctx, task.Node, vmid)
	case guestFamilyCT:
		upid, err = client.RebootCT(ctx, task.Node, vmid)
	default:
		return "", fmt.Errorf("unsupported resource type for reboot: %s", task.ResourceType)
	}
	if err != nil {
		return "", err
	}
	s.trackTask(ctx, scheduledTask(task, upid, "scheduled_reboot",
		fmt.Sprintf("Scheduled reboot — %s %s", task.ResourceType, task.ResourceID)))
	return upid, nil
}

// trackTaskParams is one UPID-producing action the scheduler dispatched on its
// own behalf. Built by scheduledTask and virtioWinDownloadTask so the recording
// below happens once, whatever produced the UPID.
type trackTaskParams struct {
	ClusterID    uuid.UUID
	Node         string
	ResourceType string
	ResourceID   string
	Action       string
	UPID         string
	TaskType     string
	Description  string
	Details      map[string]string
	// Source identifies the row that dispatched this in the warnings below —
	// task_id for a schedule, download_id for a download — so each keeps the
	// key every other log line about that row already uses.
	Source slog.Attr
}

// scheduledTask describes a UPID a scheduled_tasks row produced.
func scheduledTask(task db.ScheduledTask, upid, taskType, description string) trackTaskParams {
	return trackTaskParams{
		ClusterID:    task.ClusterID,
		Node:         task.Node,
		ResourceType: task.ResourceType,
		ResourceID:   task.ResourceID,
		Action:       taskType,
		UPID:         upid,
		TaskType:     taskType,
		Description:  description,
		Source:       slog.String("task_id", task.ID.String()),
		Details: map[string]string{
			"upid":        upid,
			"schedule_id": task.ID.String(),
			"node":        task.Node,
		},
	}
}

// trackTask records a UPID the scheduler produced the same way the DRS executor
// records its migrations: a task_history row (status running — the collector
// reconciler owns the running→done flip) and an audit entry attributed to the
// system user, each followed by the event that makes it visible live —
// task_created and audit_entry. Previously the UPID was discarded, so the
// action was invisible until the collector re-ingested it as an external
// "proxmox" task mis-attributed to the API token user.
//
// If the task_history insert fails, the event and audit row are skipped: with
// nothing recorded, the next collector tick ingests it as external, row and
// entry both — a degraded but visible fallback. (An audit row alone would now
// get its task row from the collector too, within an hour of the task's start,
// but as Proxmox's and without the entry the ingest would have written.) For a scheduled_tasks run that fallback also
// settles the schedule: RunScheduledTaskReconcile follows the run's UPID into
// task_history, and finds the row whichever of the two wrote it.
func (s *Scheduler) trackTask(ctx context.Context, p trackTaskParams) {
	if p.UPID == "" {
		return
	}
	if _, err := s.queries.InsertTaskHistory(ctx, db.InsertTaskHistoryParams{
		ClusterID:   p.ClusterID,
		UserID:      auth.SystemUserID,
		Upid:        p.UPID,
		Description: p.Description,
		Status:      "running",
		Node:        p.Node,
		TaskType:    p.TaskType,
	}); err != nil {
		s.logger.Warn("failed to insert task history for a scheduler-dispatched task",
			p.Source, "action", p.Action, "upid", p.UPID, "error", err)
		return
	}

	details, _ := json.Marshal(p.Details)
	if err := audit.Write(ctx, s.queries, s.eventPub, db.InsertAuditLogParams{
		ClusterID:    pgtype.UUID{Bytes: p.ClusterID, Valid: true},
		UserID:       pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: p.ResourceType,
		ResourceID:   p.ResourceID,
		Action:       p.Action,
		Details:      details,
	}); err != nil {
		s.logger.Warn("failed to insert audit log for a scheduler-dispatched task",
			p.Source, "action", p.Action, "upid", p.UPID, "error", err)
	}

	if s.eventPub != nil {
		s.eventPub.ClusterEvent(ctx, p.ClusterID.String(),
			events.KindTaskCreated, "task", p.UPID, p.Action)
	}
}

// createClient returns a cached *Client when the composition root supplied a
// cache (Deps.Cache), falling back to a per-call build. The sub-engines get
// the same cache wired directly in app.New, so nothing propagates it here.
func (s *Scheduler) createClient(ctx context.Context, clusterID uuid.UUID) (*proxmox.Client, error) {
	if s.newClient != nil {
		return s.newClient(ctx, clusterID)
	}
	if s.cache != nil {
		client, err := s.cache.Get(ctx, clusterID)
		if err == nil {
			return client, nil
		}
		s.logger.Warn("scheduler: proxmox cache get failed, building per-call",
			"cluster_id", clusterID, "error", err)
	}

	return proxmox.NewClientForCluster(ctx, s.queries, s.encryptionKey, clusterID, 60*time.Second)
}

// markFailed records a run that never reached an engine — the Proxmox client
// could not be built, so nothing was dispatched. The run still finished, and
// finishTaskRun still has to arm the next one.
func (s *Scheduler) markFailed(ctx context.Context, task db.ScheduledTask, errMsg string) {
	s.finishTaskRun(ctx, task, time.Now(), runOutcome{status: runStatusFailed, err: errMsg})
}

// parkUnschedulableTask disables a task whose cron cannot yield a future run,
// recording why on the row.
//
// Disabling is the only value that breaks the loop here. scheduled_tasks
// matches `next_run_at IS NULL OR next_run_at <= now()`, so neither NULL nor
// the zero time robfig returns for an unsatisfiable expression is inert — both
// mean due now. The API rejects such an expression on write, so reaching this
// is a row from before that check existed, or one edited by hand.
//
// run describes the run that just finished, and is recorded as-is rather than
// being replaced by the schedule problem, because the two are independent. A
// run that genuinely failed keeps its own reason in front of the schedule
// message, since last_error is the only field that surfaces either. A run that
// reached Proxmox is parked as dispatched, with its UPID: how it ends is not
// known yet, and recording 'success' now would claim the outcome this status
// exists not to guess, while 'failed' would send the operator looking for a
// problem in the wrong half. RunScheduledTaskReconcile settles it like any
// other dispatched run, and keeps the schedule message — a task that fails
// then puts its exit status in front of it, in the same "<run>; disabled: …"
// shape this writes for a run that failed before dispatch.
func (s *Scheduler) parkUnschedulableTask(
	ctx context.Context,
	task db.ScheduledTask,
	cronErr error,
	run runOutcome,
) {
	s.logger.Error("scheduled task disabled: its schedule can never fire",
		"task_id", task.ID, "action", task.Action, "schedule", task.Schedule,
		"error", cronErr, "run_status", run.status, "run_error", run.err, "upid", run.upid)
	msg := "disabled: " + cronErr.Error()
	if run.err != "" {
		msg = run.err + "; " + msg
	}
	if err := s.queries.DisableScheduledTaskForBadSchedule(ctx, db.DisableScheduledTaskForBadScheduleParams{
		ID:         task.ID,
		LastStatus: pgtype.Text{String: run.status, Valid: run.status != ""},
		LastError:  pgtype.Text{String: msg, Valid: true},
		LastUpid:   pgtype.Text{String: run.upid, Valid: run.upid != ""},
	}); err != nil {
		s.logger.Error("failed to disable task with an unusable schedule",
			"task_id", task.ID, "error", err)
	}
}

// RunAlertEvaluation evaluates all enabled alert rules against current metrics.
func (s *Scheduler) RunAlertEvaluation(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("alert evaluation panicked", "panic", r)
		}
	}()
	s.alertEngine.Evaluate(ctx)
}

// RunReportGeneration checks for due report schedules and generates reports.
func (s *Scheduler) RunReportGeneration(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("report generation panicked", "panic", r)
		}
	}()

	schedules, err := s.queries.ListDueReportSchedules(ctx)
	if err != nil {
		s.logger.Error("failed to list due report schedules", "error", err)
		return
	}

	if len(schedules) == 0 {
		return
	}

	s.logger.Info("processing due report schedules", "count", len(schedules))

	for _, sched := range schedules {
		s.generateScheduledReport(ctx, sched)
	}
}

func (s *Scheduler) generateScheduledReport(ctx context.Context, sched db.ReportSchedule) {
	params, pErr := reports.ParseParams(sched.Parameters)
	if pErr != nil {
		// The API validates parameters on write, so this is a row edited by
		// hand. Run with the defaults and say so rather than skip the report.
		s.logger.Warn("report schedule has invalid parameters, using defaults", "schedule_id", sched.ID, "error", pErr)
		params = reports.DefaultParams()
	}
	paramsJSON := sched.Parameters
	if len(paramsJSON) == 0 {
		paramsJSON = json.RawMessage(`{}`)
	}

	run, err := s.queries.InsertReportRun(ctx, db.InsertReportRunParams{
		ScheduleID:     pgtype.UUID{Bytes: sched.ID, Valid: true},
		ReportType:     sched.ReportType,
		ClusterID:      sched.ClusterID,
		Status:         "running",
		TimeRangeHours: sched.TimeRangeHours,
		Parameters:     paramsJSON,
		CreatedBy:      sched.CreatedBy,
	})
	if err != nil {
		s.logger.Error("failed to create report run", "schedule_id", sched.ID, "error", err)
		return
	}

	_ = s.queries.UpdateReportRunStarted(ctx, run.ID)

	// The run reads under the grants of whoever last saved the schedule
	// (run_as), and only while that account is active: a deactivated user's
	// grants must not keep producing reports on their behalf. A deleted user
	// leaves run_as NULL, which reads as the zero id: no user has it.
	runAs, uErr := s.queries.GetUserByID(ctx, sched.RunAs.Bytes)
	if uErr != nil || !runAs.IsActive {
		_ = s.queries.UpdateReportRunFailed(ctx, db.UpdateReportRunFailedParams{
			ID:           run.ID,
			ErrorMessage: "the user this schedule runs as is deactivated or gone; save the schedule again as an active user",
		})
		s.logger.Warn("report schedule skipped: run_as user inactive or missing", "schedule_id", sched.ID, "run_as", sched.RunAs, "error", uErr)
		s.updateScheduleNextRun(ctx, sched)
		return
	}
	data, err := s.reportGen.Generate(ctx, reports.Request{
		Type:           sched.ReportType,
		ClusterID:      sched.ClusterID,
		TimeRangeHours: int(sched.TimeRangeHours),
		Params:         params,
		RequestedBy:    runAs.ID,
	})
	if err != nil {
		_ = s.queries.UpdateReportRunFailed(ctx, db.UpdateReportRunFailedParams{
			ID:           run.ID,
			ErrorMessage: err.Error(),
		})
		s.logger.Error("report generation failed", "schedule_id", sched.ID, "error", err)
		s.updateScheduleNextRun(ctx, sched)
		return
	}

	htmlOutput, err := reports.RenderHTML(data)
	if err != nil {
		_ = s.queries.UpdateReportRunFailed(ctx, db.UpdateReportRunFailedParams{
			ID:           run.ID,
			ErrorMessage: fmt.Sprintf("render HTML: %v", err),
		})
		s.updateScheduleNextRun(ctx, sched)
		return
	}

	csvOutput, err := reports.RenderCSV(data)
	if err != nil {
		_ = s.queries.UpdateReportRunFailed(ctx, db.UpdateReportRunFailedParams{
			ID:           run.ID,
			ErrorMessage: fmt.Sprintf("render CSV: %v", err),
		})
		s.updateScheduleNextRun(ctx, sched)
		return
	}

	dataJSON, _ := json.Marshal(data)

	if err := s.queries.UpdateReportRunCompleted(ctx, db.UpdateReportRunCompletedParams{
		ID:         run.ID,
		ReportData: dataJSON,
		ReportHtml: pgtype.Text{String: htmlOutput, Valid: true},
		ReportCsv:  pgtype.Text{String: csvOutput, Valid: true},
		// The window the report covered, which can be shorter than the one asked for.
		TimeRangeHours: safeconv.Int32(data.TimeRange.Hours),
	}); err != nil {
		s.logger.Error("failed to save report", "run_id", run.ID, "error", err)
	}

	s.logger.Info("scheduled report generated",
		"schedule_id", sched.ID, "run_id", run.ID, "type", sched.ReportType)

	// Email: the digest as the body, the report attached. The schedule's
	// format decides the attachments — HTML always, CSV alongside it when the
	// schedule asks for CSV.
	if sched.EmailEnabled && sched.EmailChannelID.Valid {
		channelID, _ := uuid.FromBytes(sched.EmailChannelID.Bytes[:])
		msg := reports.ReportMessage(data, htmlOutput, csvOutput, sched.Format == "csv", reports.DigestOptions{
			ScheduleName: sched.Name,
			RunID:        run.ID.String(),
		})
		if err := reports.SendReportEmail(ctx, s.queries, s.encryptionKey, channelID, sched.EmailRecipients, msg, s.logger); err != nil {
			s.logger.Error("failed to send report email", "schedule_id", sched.ID, "error", err)
		}
	}

	if s.eventPub != nil {
		s.eventPub.SystemEvent(ctx, events.KindReportGenerated, "completed")
	}

	s.updateScheduleNextRun(ctx, sched)
}

func (s *Scheduler) updateScheduleNextRun(ctx context.Context, sched db.ReportSchedule) {
	now := time.Now()
	nextRun, err := cronspec.NextRunTime(sched.Schedule, now)
	if err != nil {
		// Unlike scheduled_tasks, this table's due predicate is a bare
		// `next_run_at <= now()`, so NULL is genuinely inert and leaving the
		// row enabled with no next run is a safe stop rather than a loop. Say
		// so loudly all the same: from the UI it just stops generating.
		s.logger.Error("report schedule will not run again: its schedule can never fire",
			"schedule_id", sched.ID, "schedule", sched.Schedule, "error", err)
	}
	next := pgtype.Timestamptz{Time: nextRun, Valid: err == nil}

	if uErr := s.queries.UpdateReportScheduleLastRun(ctx, db.UpdateReportScheduleLastRunParams{
		ID:        sched.ID,
		LastRunAt: pgtype.Timestamptz{Time: now, Valid: true},
		NextRunAt: next,
	}); uErr != nil {
		s.logger.Error("failed to update schedule last run", "schedule_id", sched.ID, "error", uErr)
	}
}

// RunRollingUpdates advances any running rolling update jobs.
func (s *Scheduler) RunRollingUpdates(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("rolling update orchestrator panicked", "panic", r)
		}
	}()
	s.rollingOrch.Tick(ctx)
}

// RunVMImportReconcile polls the Proxmox task behind each active VM-import job and flips
// the job to completed/failed once the create-with-import task reaches a terminal state.
// This is what gives the import history a durable status across process restarts (the
// dispatching API request returns as soon as the long disk conversion has started).
//
// Each cluster's jobs are read in a goroutine of the cluster's own, and a cluster whose last
// pass is still reading is left alone, so a cluster that stops answering no longer holds back
// another cluster's imports. cmd/nexara starts the next pass without waiting for this one.
func (s *Scheduler) RunVMImportReconcile(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("vm import reconcile panicked", "panic", r)
		}
	}()

	// Fail any jobs whose dispatch was interrupted before a UPID was recorded — they have
	// no task to reconcile against and would otherwise sit 'pending' forever.
	if err := s.queries.FailStalePendingVMImportJobs(ctx); err != nil {
		s.logger.Warn("vm import reconcile: stale-pending sweep failed", "error", err)
	}

	jobs, err := s.queries.ListActiveVMImportJobs(ctx)
	if err != nil {
		s.logger.Error("vm import reconcile: list active jobs failed", "error", err)
		return
	}
	if len(jobs) == 0 {
		return
	}

	byCluster := make(map[uuid.UUID][]db.VmImportJob)
	for _, job := range jobs {
		byCluster[job.ClusterID] = append(byCluster[job.ClusterID], job)
	}

	var wg sync.WaitGroup
	for clusterID, clusterJobs := range byCluster {
		if !s.importPasses.claim(clusterID) {
			continue
		}
		s.goClusterPass(&wg, &s.importPasses, "vm_import_reconcile", clusterID, func() {
			client, err := s.createClient(ctx, clusterID)
			if err != nil {
				s.logger.Warn("vm import reconcile: create client failed", "cluster_id", clusterID, "error", err)
				return
			}
			for _, job := range clusterJobs {
				s.reconcileImportJob(ctx, client, job)
			}
		})
	}
	wg.Wait()
}

// taskStatusTimeout bounds one read of an import's task status, a small read
// that otherwise waited for the client's whole timeout on a cluster that
// stopped answering.
const taskStatusTimeout = 30 * time.Second

func (s *Scheduler) reconcileImportJob(ctx context.Context, client *proxmox.Client, job db.VmImportJob) {
	statusCtx, cancel := context.WithTimeout(ctx, taskStatusTimeout)
	status, err := client.GetTaskStatus(statusCtx, job.TargetNode, job.Upid)
	cancel()
	if err != nil {
		s.logger.Warn("vm import reconcile: task status failed", "job_id", job.ID, "upid", job.Upid, "error", err)
		return
	}
	if status.Status != "stopped" {
		return // still running
	}
	// proxmox.TaskSucceeded is the single source of truth for the success rule —
	// it treats empty and "WARNINGS: N" exit statuses as success, which imports
	// (EFI-state-lost, guest-was-running, etc.) routinely emit.
	if proxmox.TaskSucceeded(status.ExitStatus) {
		if err := s.queries.CompleteVMImportJob(ctx, job.ID); err != nil {
			s.logger.Error("vm import reconcile: complete failed", "job_id", job.ID, "error", err)
			return
		}
		s.publishImport(ctx, job, "completed")
		return
	}
	reason := redact.Text(status.ExitStatus)
	if reason == "" {
		reason = "import task failed"
	}
	if err := s.queries.FailVMImportJob(ctx, db.FailVMImportJobParams{ID: job.ID, FailureReason: reason}); err != nil {
		s.logger.Error("vm import reconcile: fail update failed", "job_id", job.ID, "error", err)
		return
	}
	s.publishImport(ctx, job, "failed")
}

func (s *Scheduler) publishImport(ctx context.Context, job db.VmImportJob, action string) {
	if s.eventPub == nil {
		return
	}
	s.eventPub.ClusterEvent(ctx, job.ClusterID.String(), events.KindVMImport, "vm_import", job.ID.String(), action)
	if action == "completed" {
		// A newly-imported VM should surface in the inventory promptly.
		s.eventPub.ClusterEvent(ctx, job.ClusterID.String(), events.KindInventoryChange, "vm", "", "import_completed")
	}
}

// mustAtoi converts a string to int, returning 0 on failure.
func mustAtoi(s string) int {
	var n int
	for _, c := range s {
		if c < '0' || c > '9' {
			return n
		}
		n = n*10 + int(c-'0')
	}
	return n
}
