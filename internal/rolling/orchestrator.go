// Package rolling implements the rolling update orchestrator for Proxmox nodes.
package rolling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	auditlog "github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/drs"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/nodemember"
	"github.com/bigjakk/nexara/internal/notifications"
	"github.com/bigjakk/nexara/internal/proxmox"
	sshpkg "github.com/bigjakk/nexara/internal/ssh"
)

// PackageNamePattern is the shape of a package an automated upgrade holds back:
// an exact Debian package name. apt-mark reads anything else as a pattern over
// every package apt knows of (libc6* puts hundreds on hold), and the node's
// shell, which the names reach, must never see a metacharacter. The API refuses
// anything else when a job is created, and upgradeCommand refuses it again.
const PackageNamePattern = `^[a-z0-9][a-z0-9.+\-]{0,127}$`

var validDebianPkgName = regexp.MustCompile(PackageNamePattern)

func isValidDebianPkgName(name string) bool {
	return validDebianPkgName.MatchString(name)
}

// CVEScanner is the subset of the scanner.Engine API the orchestrator
// uses to trigger a post-upgrade rescan. Kept as a small interface so the
// rolling package doesn't import scanner directly (and so tests don't
// need to construct a real engine).
type CVEScanner interface {
	ScanCluster(ctx context.Context, clusterID uuid.UUID) (uuid.UUID, error)
}

// Orchestrator drives the rolling update state machine on a scheduler tick.
type Orchestrator struct {
	queries        *db.Queries
	encryptionKey  string
	cache          *proxmox.ClientCache // nil-safe; falls back to per-call construction
	logger         *slog.Logger
	eventPub       *events.Publisher
	notifyRegistry *notifications.Registry
	cveScanner     CVEScanner // nil-safe; when set, a post-upgrade scan fires on successful completion
	// shutdownCtx is the parent for goroutines that must outlive a
	// scheduler tick (SSH upgrade, task polling, notification dispatch)
	// but should still be cancelled on graceful shutdown (SIGTERM).
	shutdownCtx context.Context
	// sshProbe logs in to a node before its drain (sshReady):
	// sshpkg.RequireRoot, which tests replace, having no SSH server to reach.
	sshProbe func(context.Context, sshpkg.Config) error
	// cephConfirm holds each job's first clean Ceph reading; see cephConfirm.
	cephConfirm *cephConfirm
	// pollEvery, when set, replaces how often waitForTask and
	// waitForGuestState look, and settleWait waitForGuestState's bound
	// (haSettleTimeout). Only tests set them.
	pollEvery, settleWait time.Duration
	// busyClusters holds the clusters a job pass or a cleanup release is
	// running on (cluster ID → struct{}); see onCluster. It lives as long as
	// the engine, not a leader term: the task waits are rooted in shutdownCtx
	// and can outlive the term that started them.
	busyClusters sync.Map
	// passes counts what onCluster started, for tests to wait on.
	passes sync.WaitGroup
}

// sshProbeTimeout bounds sshReady's login, which runs on the tick: Execute caps
// the connect and the handshake at 30 s each, and nothing else caps the command.
const sshProbeTimeout = 90 * time.Second

// SetProxmoxCache attaches the shared per-server cache. Nil-safe.
func (o *Orchestrator) SetProxmoxCache(cache *proxmox.ClientCache) {
	o.cache = cache
}

// SetCVEScanner attaches the CVE scanner used to refresh the cluster's
// security posture after a rolling update completes successfully. Nil-safe.
func (o *Orchestrator) SetCVEScanner(s CVEScanner) {
	o.cveScanner = s
}

// NewOrchestrator creates a new rolling update orchestrator. shutdownCtx
// should be the per-server context that's cancelled on SIGTERM; nil falls
// back to context.Background() for tests / partial construction.
func NewOrchestrator(shutdownCtx context.Context, queries *db.Queries, encryptionKey string, logger *slog.Logger, eventPub *events.Publisher, notifyRegistry *notifications.Registry) *Orchestrator {
	if shutdownCtx == nil {
		shutdownCtx = context.Background()
	}
	return &Orchestrator{
		queries:        queries,
		encryptionKey:  encryptionKey,
		logger:         logger,
		eventPub:       eventPub,
		notifyRegistry: notifyRegistry,
		shutdownCtx:    shutdownCtx,
		sshProbe:       sshpkg.RequireRoot,
		cephConfirm:    newCephConfirm(time.Now),
	}
}

// Tick is called on each scheduler interval. It starts a pass of each running
// job, and the cleanup sweep's retried releases for terminal jobs that still
// hold something, each on its cluster (onCluster), and waits for none of them.
func (o *Orchestrator) Tick(ctx context.Context) {
	jobs, err := o.queries.ListRunningRollingUpdateJobs(ctx)
	if err != nil {
		o.logger.Error("failed to list running rolling update jobs", "error", err)
		return
	}

	for _, listed := range jobs {
		o.onCluster(listed.ClusterID, func() {
			// The listing can predate the end of the job's last pass: go on from
			// the job as that pass left it (failed, say), not as it was listed.
			job, err := o.queries.GetRollingUpdateJob(ctx, listed.ID)
			if err != nil {
				o.logger.Error("failed to re-read rolling update job", "job_id", listed.ID, "error", err)
				return
			}
			if job.Status == "running" {
				o.processJob(ctx, job)
			}
		})
	}

	o.sweepPendingCleanups(ctx)
	o.expireUnstartedJobs(ctx)
}

// onCluster runs fn in a goroutine of its own, unless something onCluster
// started for the cluster is still running, in which case it does nothing. A
// pass can wait 30 minutes on one Proxmox task, and passes used to run one
// after another, so one cluster's drain held back every other cluster's job.
// Keyed by cluster, not by job: a cluster has one job at a time, and a job that
// ended can still be winding down its last pass, or releasing what it held,
// when the next one starts on the cluster.
func (o *Orchestrator) onCluster(clusterID uuid.UUID, fn func()) {
	if _, busy := o.busyClusters.LoadOrStore(clusterID, struct{}{}); busy {
		o.logger.Debug("rolling update: cluster's last pass still running, skipped", "cluster_id", clusterID)
		return
	}
	o.passes.Go(func() {
		defer o.busyClusters.Delete(clusterID)
		// Nothing above this goroutine would catch a panic: it would end the process.
		defer func() {
			if r := recover(); r != nil {
				o.logger.Error("rolling update pass panicked", "cluster_id", clusterID, "panic", r)
			}
		}()
		fn()
	})
}

// unstartedJobTTL is how long a created job may wait to be started. A pending
// job counts as active, so one nobody starts (the wizard's start call lost, a
// job created for later and forgotten) blocks every later job on its cluster.
// A day leaves room to create a job in the morning for an evening window, by
// when its pre-flight findings and package lists are a day old anyway.
const unstartedJobTTL = 24 * time.Hour

const unstartedJobReason = "Never started: cancelled automatically 24 hours after it was created"

// expireUnstartedJobs cancels the jobs that have waited longer than
// unstartedJobTTL to be started. Such a job holds nothing on the cluster, so
// there is nothing to release.
func (o *Orchestrator) expireUnstartedJobs(ctx context.Context) {
	expired, err := o.queries.ExpireUnstartedRollingUpdateJobs(ctx, db.ExpireUnstartedRollingUpdateJobsParams{
		Reason:        unstartedJobReason,
		CreatedBefore: time.Now().Add(-unstartedJobTTL),
	})
	if err != nil {
		o.logger.Error("failed to cancel rolling update jobs that were never started", "error", err)
		return
	}
	for _, j := range expired {
		o.logger.Info("cancelled a rolling update job that was never started", "job_id", j.ID, "cluster_id", j.ClusterID)
		o.auditLog(ctx, j.ClusterID, j.ID, "rolling_update_expired", map[string]string{"reason": unstartedJobReason})
		o.publishEvent(ctx, j.ClusterID, j.ID, "cancelled")
	}
}

func (o *Orchestrator) processJob(ctx context.Context, job db.RollingUpdateJob) {
	// Disable DRS for this cluster while the rolling update is running.
	// We do this once on the first tick and record it so we can restore later.
	if !job.DrsWasEnabled {
		o.disableDRSIfEnabled(ctx, job)
	}

	client, err := o.createClient(ctx, job.ClusterID)
	if err != nil {
		o.logger.Error("failed to create proxmox client for rolling update",
			"job_id", job.ID, "cluster_id", job.ClusterID, "error", err)
		return
	}

	// Pause Proxmox's native CRS dynamic auto-rebalancer (PVE 9.2+) for the
	// duration of the job so it can't migrate HA guests back onto a node we're
	// draining/rebooting. Runs after the client is built (it needs cluster
	// options). Mirrors the DRS-disable above; restored on completion/failure.
	if !job.NativeCrsPaused {
		o.pauseNativeCRSIfActive(ctx, client, job)
	}

	nodes, err := o.queries.ListRollingUpdateNodes(ctx, job.ID)
	if err != nil {
		o.logger.Error("failed to list rolling update nodes", "job_id", job.ID, "error", err)
		return
	}

	// Advance each active node through the state machine.
	for _, node := range nodes {
		o.advanceNode(ctx, client, job, node)
	}

	// Check if a node failed during this tick.
	for _, node := range nodes {
		if node.Step == "draining" || node.Step == "upgrading" || node.Step == "rebooting" || node.Step == "health_check" || node.Step == "restoring" {
			// Re-read to check for failure.
			updated, err := o.queries.GetRollingUpdateNode(ctx, node.ID)
			if err == nil && updated.Step == "failed" {
				o.failJob(ctx, job, fmt.Sprintf("node %s failed: %s", node.NodeName, updated.FailureReason))
				return
			}
		}
	}

	if !o.startNextNode(ctx, client, job) {
		return
	}

	// Check if job is done.
	counts, err := o.queries.CountCompletedNodes(ctx, job.ID)
	if err != nil {
		return
	}
	finishedCount := counts.Completed + counts.Failed + counts.Skipped
	if finishedCount == counts.Total {
		if counts.Failed > 0 {
			o.failJob(ctx, job, "one or more nodes failed")
		} else {
			rows, err := o.queries.CompleteRollingUpdateJob(ctx, job.ID)
			if err != nil {
				o.logger.Error("failed to complete rolling update job", "job_id", job.ID, "error", err)
				return
			}
			if rows == 0 {
				// The job went terminal through another path mid-tick (a
				// cancel) — that path owns the terminal events and release.
				o.logger.Info("job already terminal, skipping completion", "job_id", job.ID)
				return
			}
			o.publishEvent(ctx, job.ClusterID, job.ID, "completed")
			o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_completed", nil)
			// A node that finished with a reboot still owed did not fully
			// finish, and the notification is the only part of this the
			// operator sees without going looking. Reporting a bare success
			// would leave a node running a stale kernel with nothing anywhere
			// saying so.
			o.sendJobNotification(ctx, job, "completed",
				"Rolling update completed successfully"+o.rebootPendingSuffix(ctx, job.ID))
			o.logger.Info("rolling update job completed", "job_id", job.ID)
			o.triggerPostUpgradeCVEScan(job)
			// Release everything the job held (DRS pause, native CRS pause,
			// disabled HA rules, any passthrough guest not confirmed running).
			// Anything this one-shot attempt can't release is retried by the
			// cleanup sweep. failJob releases on the failure branch itself.
			o.releaseJobState(ctx, job.ID, true)
		}
	}
}

// cephParallelism is how many nodes the job may have under way at once. With
// ceph_wait on a cluster that runs Ceph, or one not yet known not to, it is one
// whatever parallelism says: Ceph is still clean while a node drains, so a
// second node started then would reboot with the first and leave PGs below
// min_size.
func cephParallelism(job db.RollingUpdateJob) int64 {
	if job.CephWait && (!job.CephPresent.Valid || job.CephPresent.Bool) {
		return 1
	}
	return int64(job.Parallelism)
}

// startNextNode starts the next pending node when the job has room for one and
// Ceph allows it. False means the active nodes could not be counted.
func (o *Orchestrator) startNextNode(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob) bool {
	activeCount, err := o.queries.CountActiveNodes(ctx, job.ID)
	if err != nil {
		o.logger.Error("failed to count active nodes", "job_id", job.ID, "error", err)
		return false
	}
	if activeCount < cephParallelism(job) {
		nextNode, err := o.queries.GetNextPendingNode(ctx, job.ID)
		if err == nil && o.cephAllowsStart(ctx, client, &job, nextNode) {
			o.startNode(ctx, client, job, nextNode)
		}
	}
	return true
}

// advanceNode moves one node of a running job through its next automatic step.
func (o *Orchestrator) advanceNode(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	switch node.Step {
	case "draining", "upgrading", "rebooting", "health_check", "restoring":
		if o.requireDialableNode(ctx, job, node) != nil {
			return
		}
	default:
		// pending is started by startNode; awaiting_upgrade needs manual
		// confirmation; the rest are terminal.
		return
	}
	switch node.Step {
	case "draining":
		o.advanceDraining(ctx, client, job, node)
	case "upgrading":
		o.advanceUpgrading(ctx, client, job, node)
	case "rebooting":
		o.advanceRebooting(ctx, client, job, node)
	case "health_check":
		if o.cephAllowsHealthy(ctx, client, &job, node) {
			o.publishEvent(ctx, job.ClusterID, job.ID, "node_health_check_passed")
			o.advanceHealthCheck(ctx, client, job, node)
		}
	case "restoring":
		o.advanceRestoring(ctx, client, job, node)
	}
}

// requireDialableNode holds a job's node to its cluster before a step sends it
// to Proxmox (see package nodemember). The job's nodes are what the caller
// named at creation, and every step sends the name as /nodes/{node}/… — apt
// refresh, drain, reboot, status. The API refuses a non-member at creation,
// but a job can predate that check, so every step checks again: the automatic
// ones (startNode, advanceNode) and the confirmed one (ConfirmUpgrade).
//
// A node the cluster does not hold is failed, with the reason on the node, and
// the *nodemember.NotMemberError is returned. A lookup that fails fails
// nothing — a database hiccup is no reason to abandon an upgrade half done —
// and leaves the node for the next tick. Either way, nothing may be sent.
func (o *Orchestrator) requireDialableNode(ctx context.Context, job db.RollingUpdateJob, node db.RollingUpdateNode) error {
	err := nodemember.Require(ctx, o.queries, job.ClusterID, node.NodeName)
	if err == nil {
		return nil
	}
	if lookupErr := (*nodemember.LookupError)(nil); errors.As(err, &lookupErr) {
		o.logger.Error("rolling update: node membership lookup failed",
			"job_id", job.ID, "node", node.NodeName, "error", lookupErr.Err)
		return err
	}
	// failNode's job-level message names the node already.
	o.failNode(ctx, job, node, "not one of this cluster's nodes; it was not contacted")
	return err
}

// sshReady reports whether the automated upgrade can run on a node, asked by
// startNode before the node is drained. It resolves the node's SSH settings and
// then logs in with them as the upgrade will, as root (sshProbe). Anything the
// upgrade would fail on fails the node now, with the reason: no address yet, no
// pinned or a corrupt host key, unusable credentials, a refused login, a
// changed host key, an sshd that does not answer, a user that is not root.
// A lookup that fails, or a login cut off by the tick ending (shutdown, or
// leadership lost), fails nothing and leaves the node pending for the next
// tick, as requireDialableNode does.
func (o *Orchestrator) sshReady(ctx context.Context, job db.RollingUpdateJob, node db.RollingUpdateNode) bool {
	cfg, stamp, err := nodeSSHConfig(ctx, o.queries, o.encryptionKey, job.ClusterID, node.NodeName)
	if err == nil {
		// Under the login back-off every SSH call to a node goes through.
		err = loginBackoff.through(nodeKey{job.ClusterID, node.NodeName}, stamp, func() error {
			probeCtx, cancel := context.WithTimeout(ctx, sshProbeTimeout)
			defer cancel()
			return o.sshProbe(probeCtx, cfg)
		})
	}
	switch {
	case err == nil:
		return true
	case errors.Is(err, ErrSSHLookup):
		o.logger.Error("rolling update: SSH settings lookup failed",
			"job_id", job.ID, "node", node.NodeName, "error", err)
	case o.interrupted(err):
		o.logger.Info("rolling update: SSH check interrupted, retrying next tick",
			"job_id", job.ID, "node", node.NodeName)
	default:
		o.failNode(ctx, job, node, "not drained, since the automated upgrade cannot run on it: "+err.Error())
	}
	return false
}

// leftToUpgrade reports whether a node's pending updates hold anything the job
// would install. For an automated upgrade, the packages it holds back do not
// count, and nor do new ones (no OldVersion): Proxmox lists those only as the
// dependencies of an upgrade it lists (a kernel point release is the series
// package and the new build it pulls in), so with every upgrade held back none
// is installed. A manual upgrade is the operator's own apt run, which holds
// nothing back. (An update kept back only because it needs a newer held package
// still counts.)
func leftToUpgrade(job db.RollingUpdateJob, updates []proxmox.AptUpdate) bool {
	if !job.AutoUpgrade || len(job.PackageExcludes) == 0 {
		return len(updates) > 0
	}
	for _, u := range updates {
		if u.OldVersion != "" && !slices.Contains(job.PackageExcludes, u.Package) {
			return true
		}
	}
	return false
}

func (o *Orchestrator) startNode(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	if o.requireDialableNode(ctx, job, node) != nil {
		return
	}
	o.logger.Info("starting rolling update for node", "job_id", job.ID, "node", node.NodeName)

	// Check if the node actually has pending updates. Refresh apt index first
	// to get the current state, then skip if there's nothing to update.
	upid, err := client.RefreshNodeAptIndex(ctx, node.NodeName)
	if err == nil {
		o.waitForTask(ctx, client, node.NodeName, upid)
	}
	updates, err := client.GetNodeAptUpdates(ctx, node.NodeName)
	if err == nil && !leftToUpgrade(job, updates) {
		reason := "no pending updates"
		if len(updates) > 0 {
			// Draining the node, and maybe rebooting it, would install nothing.
			reason = "no pending updates but the packages the job holds back"
		}
		o.logger.Info("node has nothing to upgrade, skipping", "node", node.NodeName, "reason", reason)
		_ = o.queries.SkipRollingUpdateNodeAny(ctx, db.SkipRollingUpdateNodeAnyParams{
			ID:         node.ID,
			SkipReason: reason,
		})
		o.publishEvent(ctx, job.ClusterID, job.ID, "node_skipped")
		return
	}
	// Update the packages_json with the fresh data.
	if err == nil {
		freshPkgs, _ := json.Marshal(updates)
		_ = o.queries.SetNodePackagesJSON(ctx, db.SetNodePackagesJSONParams{
			ID:           node.ID,
			PackagesJson: freshPkgs,
		})
	}

	// The automated upgrade reaches the node over SSH. Found unreachable only
	// at the upgrade step, the node had already been drained; checked here,
	// with the same settings and a real login, it fails with nothing moved.
	if job.AutoUpgrade && !o.sshReady(ctx, job, node) {
		return
	}

	// The node is about to go down, drained or upgraded in place.
	o.holdNoout(ctx, client, job)

	// In-place job: upgrade this node without moving anything off it.
	//
	// Branches here, ahead of the guest snapshot rather than just ahead of the
	// drain, and that placement is the point. Everything between here and
	// completeDrain exists to make the node empty — snapshotting guests,
	// disabling the HA rules that would block their migration, choosing target
	// nodes, shutting down passthrough guests. None of it applies when the
	// guests are staying, and disabling a cluster's HA rules for an upgrade
	// that never migrates anything would be a real side effect for no reason.
	//
	// Leaving guests_json empty also makes the restore step a no-op by
	// construction: advanceHealthCheck completes the node immediately when the
	// snapshot is empty, so there is no path that tries to migrate guests
	// "back" to the node they never left.
	if !job.DrainGuests {
		o.logger.Info("in-place upgrade, not draining node", "job_id", job.ID, "node", node.NodeName)
		o.beginUpgrade(ctx, job, node)
		return
	}

	// Snapshot running guests on this node.
	guests, err := o.snapshotGuests(ctx, client, node.NodeName)
	if err != nil {
		o.logger.Error("failed to snapshot guests", "node", node.NodeName, "error", err)
		o.failNode(ctx, job, node, fmt.Sprintf("snapshot guests: %v", err))
		return
	}

	// Build a set of SIDs for guests on this node.
	guestSIDs := make(map[string]bool, len(guests))
	for _, g := range guests {
		sid := fmt.Sprintf("%s:%d", guestTypeToSIDPrefix(g.Type), g.VMID)
		guestSIDs[sid] = true
	}

	// Last check before this node starts mutating cluster state — a cancel
	// racing this window would otherwise disable HA rules after the cancel
	// cleanup already ran. The cleanup sweep would still catch it, but skip
	// the mutation entirely when we can see the cancel coming.
	if o.isJobCancelled(ctx, job.ID) {
		o.logger.Info("job cancelled or paused before drain start, not starting node", "node", node.NodeName)
		return
	}

	guestsJSON, _ := json.Marshal(guests)
	_ = o.queries.SetNodeGuestsJSON(ctx, db.SetNodeGuestsJSONParams{
		ID:         node.ID,
		GuestsJson: guestsJSON,
	})

	// Find HA rules (affinity/anti-affinity) that reference any guest on this
	// node. Disabling them prevents ha-manager from blocking migrations due to
	// rule violations. We only disable rules, NOT resource states — disabling
	// HA resource state stops VMs. Rules already disabled (by the admin, or by
	// an earlier node of this job) are left alone and stay unrecorded.
	var toDisable []DisabledHARule
	// The listing is the only way to know which rules exist, so a failure is
	// "could not look", not "there are none". Ignoring it drained the node with
	// every affinity rule still armed — and silently, because an empty list and
	// an unreadable one produced the same empty toDisable.
	//
	// Stopping is not cheap: failNode fails the whole job, and a failed job is
	// recreated rather than resumed. That is why listHARules retries before it
	// gives up — the blip has to be persistent to cost the operator a job, and
	// draining unconstrained is the worse of the two outcomes.
	haRulesList, err := listHARules(ctx, client, listingRetryAttempts)
	if err != nil {
		if o.interrupted(err) {
			return
		}
		o.failNode(ctx, job, node, fmt.Sprintf("before disabling HA rules: %v", err))
		return
	}
	for _, rule := range haRulesList {
		if rule.Disable == 1 {
			continue // Already disabled.
		}
		// Check if this rule references any guest being drained.
		ruleSIDs := strings.Split(rule.Resources, ",")
		affectsGuest := false
		for _, rs := range ruleSIDs {
			if guestSIDs[strings.TrimSpace(rs)] {
				affectsGuest = true
				break
			}
		}
		if !affectsGuest {
			continue
		}
		toDisable = append(toDisable, DisabledHARule{Rule: rule.Rule, Type: rule.Type})
	}

	// Record first, then disable: re-enabling an already-enabled rule at
	// release time is a harmless no-op, but a rule disabled without a
	// persisted record can never be restored automatically. The record is
	// job-scoped because rules are cluster-wide objects — a per-node record
	// meant node A's completion could re-enable a rule that node B (still
	// draining, parallelism >= 2) depended on. Rules are re-enabled when the
	// job reaches a terminal state.
	if len(toDisable) > 0 {
		if err := o.recordJobDisabledHARules(ctx, job.ID, toDisable); err != nil {
			o.failNode(ctx, job, node, fmt.Sprintf("record HA rules before disabling: %v", err))
			return
		}
		o.disableHARules(ctx, client, job, node.NodeName, toDisable)

		// A cancel racing the disable loop may have run its cleanup against
		// the pre-disable state (its re-enable was a no-op and it may have
		// cleared the record). Re-record unconditionally — the merge is
		// idempotent, and recordJobDisabledHARules re-arms cleanup_pending on
		// a terminal job so even a DB blip on the status read below can't
		// hide the disabled rules from the sweep.
		if err := o.recordJobDisabledHARules(ctx, job.ID, toDisable); err != nil {
			o.logger.Warn("failed to re-record HA rules after disabling", "job_id", job.ID, "error", err)
		}
		switch o.jobStatus(ctx, job.ID) {
		case "running":
			// Proceed to drain.
		case "cancelled":
			o.logger.Info("job cancelled while disabling HA rules, releasing them", "node", node.NodeName)
			o.releaseJobState(ctx, job.ID, true)
			return
		case "paused":
			// A paused job keeps its held state on purpose; stop before
			// draining and let resume re-run this node from 'pending'.
			o.logger.Info("job paused while disabling HA rules, not starting drain", "node", node.NodeName)
			return
		default:
			// Unknown status (read error) — don't start migrating guests for
			// a job we can't confirm is still running. The rules are recorded
			// and armed above; the next tick or the sweep sorts it out.
			o.logger.Warn("could not confirm job status after disabling HA rules, not starting drain",
				"job_id", job.ID, "node", node.NodeName)
			return
		}
	}

	if err := o.queries.SetNodeDrainStarted(ctx, node.ID); err != nil {
		o.logger.Error("failed to set node drain started", "node_id", node.ID, "error", err)
		return
	}

	o.publishEvent(ctx, job.ClusterID, job.ID, "node_draining")

	// If no running guests, skip drain and go straight to awaiting_upgrade.
	if len(guests) == 0 {
		o.logger.Info("no running guests on node, skipping drain", "node", node.NodeName)
		o.completeDrain(ctx, client, job, node)
		return
	}

	// Find target nodes for migration.
	clusterNodes, err := client.GetNodes(ctx)
	if err != nil {
		o.failNode(ctx, job, node, fmt.Sprintf("list cluster nodes: %v", err))
		return
	}

	var targets []string
	for _, cn := range clusterNodes {
		if cn.Node != node.NodeName && cn.Status == "online" {
			targets = append(targets, cn.Node)
		}
	}

	targets, failure := o.drainTargets(ctx, client, node.NodeName, targets)
	if failure != "" {
		o.failNode(ctx, job, node, failure)
		return
	}

	// Build HA constraint data for smart target selection.
	ha, haErr := loadHAConstraints(ctx, client, listingRetryAttempts)
	if haErr != nil {
		if o.interrupted(haErr) {
			return
		}
		o.failNode(ctx, job, node, fmt.Sprintf("read HA constraints for target selection: %v", haErr))
		return
	}
	dbRules, _ := o.queries.ListDRSRules(ctx, job.ClusterID)
	drsRules := drs.ParseDBRules(dbRules)

	// Build workload map for constraint checking.
	nodeWorkloads := BuildNodeWorkloads(ctx, client, clusterNodes)
	mem := NewMemoryLedger(clusterNodes)

	// Migrate all guests using HA-aware target selection.
	// Passthrough guests (PCI/USB) cannot be live-migrated — shut them down
	// in-place and restart them on the same node after the update completes.
	for _, guest := range guests {
		// Check for a cancel or a pause between each guest operation.
		if o.isJobCancelled(ctx, job.ID) {
			o.logger.Info("job paused or cancelled during drain, not moving more guests off", "node", node.NodeName)
			return
		}

		// Verify the guest is still on this node (DRS or manual action may have moved it).
		if !o.isGuestOnNode(ctx, client, node.NodeName, guest) {
			o.logger.Info("guest no longer on node, skipping",
				"vmid", guest.VMID, "type", guest.Type, "node", node.NodeName)
			continue
		}

		if guest.Passthrough {
			// Gracefully shut down the passthrough guest — it stays on this node.
			o.logger.Info("shutting down passthrough guest (cannot live-migrate)",
				"vmid", guest.VMID, "type", guest.Type, "name", guest.Name, "node", node.NodeName)

			if halt, failure := o.shutDownPassthrough(ctx, client, job, node, guest); halt {
				return
			} else if failure != "" {
				o.failNode(ctx, job, node, failure)
				return
			}

			o.logger.Info("passthrough guest shut down, will restart after update",
				"vmid", guest.VMID, "name", guest.Name)
			continue
		}

		// Wait out any in-flight lock on this guest before migrating. An
		// HA-managed migration from the just-completed previous node's restore
		// can still be settling (hamigrate → async qmigrate holds
		// lock=migrate); issuing our migrate now would fail hard with "VM is
		// locked (migrate)". Once it clears, re-confirm the guest is still here
		// — the settling migration may have moved it off this node entirely.
		// Mirrors resumeDrain's pre-migrate handling.
		if pre := o.waitForGuestUnlocked(ctx, client, guest.Type, guest.VMID, ""); pre == "interrupted" {
			o.logger.Info("drain interrupted by shutdown while waiting for pre-migrate unlock; next leader will resume",
				"node", node.NodeName, "vmid", guest.VMID)
			return
		}
		if !o.isGuestOnNode(ctx, client, node.NodeName, guest) {
			o.logger.Info("guest migrated off node while its lock cleared, skipping",
				"vmid", guest.VMID, "type", guest.Type, "node", node.NodeName)
			continue
		}

		gs := GuestSnapshot{VMID: guest.VMID, Name: guest.Name, Type: guest.Type, Status: guest.Status}
		target, err := SelectTarget(gs, node.NodeName, targets, ha, drsRules, nodeWorkloads, mem)
		if err != nil {
			o.failNode(ctx, job, node, fmt.Sprintf("no valid target for %s %d: %v", guest.Type, guest.VMID, err))
			return
		}

		params := migrateParams(job, target, guest.Status == "running")

		upid, migrateErr := o.migrateWithRetry(ctx, client, node.NodeName, guest, params)
		if migrateErr != nil {
			o.failNode(ctx, job, node, fmt.Sprintf("migrate %s %d: %v", guest.Type, guest.VMID, migrateErr))
			return
		}
		o.recordGuestTask(ctx, job, node.NodeName, guest, upid, "migrate", target, true)

		o.logger.Info("migrating guest for drain",
			"vmid", guest.VMID, "type", guest.Type,
			"from", node.NodeName, "to", target, "upid", upid)

		// Wait for migration to complete.
		status := o.waitForTask(ctx, client, node.NodeName, upid)
		if status == "interrupted" {
			o.logger.Info("drain interrupted by shutdown while waiting for migration; next leader will resume",
				"node", node.NodeName, "vmid", guest.VMID, "upid", upid)
			return
		}
		if status != "completed" {
			o.failNode(ctx, job, node, fmt.Sprintf("migration of %s %d failed (status: %s)", guest.Type, guest.VMID, status))
			return
		}
		lockStatus := o.waitForGuestUnlocked(ctx, client, guest.Type, guest.VMID, target)
		if lockStatus == "interrupted" {
			o.logger.Info("drain interrupted by shutdown while waiting for guest unlock; next leader will resume",
				"node", node.NodeName, "vmid", guest.VMID)
			return
		}
		if lockStatus != "completed" {
			o.failNode(ctx, job, node, fmt.Sprintf("%s %d still locked after migrate (status: %s)", guest.Type, guest.VMID, lockStatus))
			return
		}
		if o.stillOnSource(ctx, client, node.NodeName, guest) {
			o.failNode(ctx, job, node, migrationLeftGuest(guest, node.NodeName, target))
			return
		}

		// Update workload map so next guest picks an accurate target.
		mem.MoveGuest(nodeWorkloads, guest, node.NodeName, target)
		w := drs.Workload{VMID: guest.VMID, Name: guest.Name, Type: guest.Type, Node: target}
		nodeWorkloads[target] = append(nodeWorkloads[target], w)
		// Remove from source.
		remaining := nodeWorkloads[node.NodeName][:0]
		for _, wl := range nodeWorkloads[node.NodeName] {
			if wl.VMID != guest.VMID {
				remaining = append(remaining, wl)
			}
		}
		nodeWorkloads[node.NodeName] = remaining
	}

	// All guests migrated — complete drain.
	o.completeDrain(ctx, client, job, node)
}

func (o *Orchestrator) completeDrain(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	// The drain loop only handles the snapshot taken at drain start. Verify
	// nothing landed here since (a manual migration, HA recovery after some
	// other node died) — an unnoticed guest would be hard-stopped by the
	// upcoming reboot. Verification errors don't fail the node: a transient
	// API blip at the last step shouldn't kill the job, and the pre-reboot
	// check runs again later.
	if violations, err := o.verifyNodeDrained(ctx, client, node.NodeName); err != nil {
		o.logger.Warn("could not verify node is empty after drain, proceeding",
			"node", node.NodeName, "error", err)
	} else if len(violations) > 0 {
		o.failNode(ctx, job, node, fmt.Sprintf("node still has running guests after drain (moved here mid-drain?): %s", formatGuestList(violations)))
		return
	}

	// Refresh apt index on the node. Only on this path: the drain took minutes,
	// so the index startNode refreshed is stale by now. The in-place path
	// reaches beginUpgrade milliseconds after that refresh and would just be
	// dispatching a second identical Proxmox task and waiting out its poll.
	upid, err := client.RefreshNodeAptIndex(ctx, node.NodeName)
	if err != nil {
		o.logger.Warn("failed to refresh apt index", "node", node.NodeName, "error", err)
	} else {
		o.waitForTask(ctx, client, node.NodeName, upid)
	}

	o.beginUpgrade(ctx, job, node)
}

// beginUpgrade moves a node from "ready to upgrade" to the upgrade itself.
//
// Shared by the drained path (completeDrain, which verifies the node is empty
// first) and the in-place path (startNode, which deliberately does not). Split
// out so the two cannot drift: the difference between them is only whether the
// node had to be emptied, never what happens next.
func (o *Orchestrator) beginUpgrade(ctx context.Context, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	// An in-place node has no drain timestamps to write. Same step transition,
	// different query, so the progress panel does not report a drain that never
	// happened.
	drained := job.DrainGuests

	if job.AutoUpgrade {
		// Auto-upgrade mode: transition to 'upgrading' step — the scheduler
		// tick will pick this up and run apt dist-upgrade via SSH.
		var err error
		if drained {
			err = o.queries.SetNodeDrainCompletedAuto(ctx, node.ID)
		} else {
			err = o.queries.SetNodeInPlaceUpgradeAuto(ctx, node.ID)
		}
		if err != nil {
			o.logger.Error("failed to set node ready for automated upgrade", "node_id", node.ID, "error", err)
			return
		}
		o.publishEvent(ctx, job.ClusterID, job.ID, "node_upgrading")
		o.logger.Info("node ready for its automated upgrade, which a running job starts on its next tick", "node", node.NodeName, "drained", drained)
	} else {
		// Manual mode: pause for admin confirmation.
		var err error
		if drained {
			err = o.queries.SetNodeDrainCompletedManual(ctx, node.ID)
		} else {
			err = o.queries.SetNodeInPlaceUpgradeManual(ctx, node.ID)
		}
		if err != nil {
			o.logger.Error("failed to set node awaiting manual upgrade", "node_id", node.ID, "error", err)
			return
		}
		o.publishEvent(ctx, job.ClusterID, job.ID, "node_awaiting_upgrade")
		o.logger.Info("node ready, awaiting manual upgrade", "node", node.NodeName, "drained", drained)
	}
}

// resumeDrain re-runs the drain for guests that are still on the node after a
// container restart interrupted the original drain goroutine.
func (o *Orchestrator) resumeDrain(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode, remaining []GuestSnapshot) {
	// Touch updated_at so the next tick doesn't also try to resume.
	_ = o.queries.TouchRollingUpdateNode(ctx, node.ID)

	clusterNodes, err := client.GetNodes(ctx)
	if err != nil {
		o.failNode(ctx, job, node, fmt.Sprintf("resume drain — list cluster nodes: %v", err))
		return
	}

	var targets []string
	for _, cn := range clusterNodes {
		if cn.Node != node.NodeName && cn.Status == "online" {
			targets = append(targets, cn.Node)
		}
	}
	targets, failure := o.drainTargets(ctx, client, node.NodeName, targets)
	if failure != "" {
		o.failNode(ctx, job, node, "resume drain — "+failure)
		return
	}

	ha, haErr := loadHAConstraints(ctx, client, listingRetryAttempts)
	if haErr != nil {
		if o.interrupted(haErr) {
			return
		}
		o.failNode(ctx, job, node, fmt.Sprintf("resume drain — read HA constraints for target selection: %v", haErr))
		return
	}
	dbRules, _ := o.queries.ListDRSRules(ctx, job.ClusterID)
	drsRules := drs.ParseDBRules(dbRules)
	nodeWorkloads := BuildNodeWorkloads(ctx, client, clusterNodes)
	mem := NewMemoryLedger(clusterNodes)

	for _, guest := range remaining {
		if o.isJobCancelled(ctx, job.ID) {
			return
		}

		if guest.Passthrough {
			o.logger.Info("resume drain: shutting down passthrough guest",
				"vmid", guest.VMID, "name", guest.Name, "node", node.NodeName)
			if halt, failure := o.shutDownPassthrough(ctx, client, job, node, guest); halt {
				return
			} else if failure != "" {
				o.failNode(ctx, job, node, "resume drain — "+failure)
				return
			}
			continue
		}

		// Before issuing a new migration, wait for any in-flight Proxmox
		// lock to clear. A previous orchestrator instance may have started
		// a migrate that's still progressing (or has just completed) — if
		// we issue a fresh MigrateVM call while the guest is locked, Proxmox
		// returns "VM is locked (migrate)" and we'd falsely mark the node
		// failed. After the lock clears, re-check whether the guest is even
		// still on the source node before deciding to migrate again.
		lockStatus := o.waitForGuestUnlocked(ctx, client, guest.Type, guest.VMID, "")
		if lockStatus == "interrupted" {
			o.logger.Info("resume drain interrupted by shutdown while waiting for prior lock to clear",
				"node", node.NodeName, "vmid", guest.VMID)
			return
		}
		if !o.isGuestOnNode(ctx, client, node.NodeName, guest) {
			o.logger.Info("resume drain: guest already migrated by prior orchestrator instance, skipping",
				"vmid", guest.VMID, "type", guest.Type, "node", node.NodeName)
			// Track the moved guest as an additional workload on its current
			// location so subsequent target selections stay accurate.
			continue
		}

		gs := GuestSnapshot{VMID: guest.VMID, Name: guest.Name, Type: guest.Type, Status: guest.Status}
		target, err := SelectTarget(gs, node.NodeName, targets, ha, drsRules, nodeWorkloads, mem)
		if err != nil {
			o.failNode(ctx, job, node, fmt.Sprintf("resume drain — no valid target for %s %d: %v", guest.Type, guest.VMID, err))
			return
		}

		params := migrateParams(job, target, guest.Status == "running")

		upid, migrateErr := o.migrateWithRetry(ctx, client, node.NodeName, guest, params)
		if migrateErr != nil {
			o.failNode(ctx, job, node, fmt.Sprintf("resume drain — migrate %s %d: %v", guest.Type, guest.VMID, migrateErr))
			return
		}
		o.recordGuestTask(ctx, job, node.NodeName, guest, upid, "migrate", target, true)

		o.logger.Info("resume drain: migrating guest",
			"vmid", guest.VMID, "type", guest.Type, "from", node.NodeName, "to", target, "upid", upid)

		status := o.waitForTask(ctx, client, node.NodeName, upid)
		if status == "interrupted" {
			o.logger.Info("resume drain interrupted by shutdown while waiting for migration; next leader will resume",
				"node", node.NodeName, "vmid", guest.VMID, "upid", upid)
			return
		}
		if status != "completed" {
			o.failNode(ctx, job, node, fmt.Sprintf("resume drain — migration of %s %d failed (status: %s)", guest.Type, guest.VMID, status))
			return
		}
		postLockStatus := o.waitForGuestUnlocked(ctx, client, guest.Type, guest.VMID, target)
		if postLockStatus == "interrupted" {
			o.logger.Info("resume drain interrupted by shutdown while waiting for guest unlock; next leader will resume",
				"node", node.NodeName, "vmid", guest.VMID)
			return
		}
		if postLockStatus != "completed" {
			o.failNode(ctx, job, node, fmt.Sprintf("resume drain — %s %d still locked after migrate (status: %s)", guest.Type, guest.VMID, postLockStatus))
			return
		}
		if o.stillOnSource(ctx, client, node.NodeName, guest) {
			o.failNode(ctx, job, node, "resume drain — "+migrationLeftGuest(guest, node.NodeName, target))
			return
		}

		mem.MoveGuest(nodeWorkloads, guest, node.NodeName, target)
		w := drs.Workload{VMID: guest.VMID, Name: guest.Name, Type: guest.Type, Node: target}
		nodeWorkloads[target] = append(nodeWorkloads[target], w)
	}

	o.completeDrain(ctx, client, job, node)
}

// getGuestStatus returns the current status of a guest on a node ("running", "stopped", etc.).
func (o *Orchestrator) getGuestStatus(ctx context.Context, client *proxmox.Client, nodeName string, guest GuestSnapshot) string {
	status, _, _ := o.guestStatusOnNode(ctx, client, nodeName, guest)
	return status
}

// guestStatusOnNode reports a guest's status on a node, distinguishing "not
// present on this node" (found=false) from "couldn't tell" (err != nil) —
// the release path drops record entries for the former but must retry the
// latter.
func (o *Orchestrator) guestStatusOnNode(ctx context.Context, client *proxmox.Client, nodeName string, guest GuestSnapshot) (status string, found bool, err error) {
	switch guest.Type {
	case "qemu":
		vms, verr := client.GetVMs(ctx, nodeName)
		if verr != nil {
			return "", false, verr
		}
		for _, vm := range vms {
			if vm.VMID == guest.VMID {
				return vm.Status, true, nil
			}
		}
	case "lxc":
		cts, cerr := client.GetContainers(ctx, nodeName)
		if cerr != nil {
			return "", false, cerr
		}
		for _, ct := range cts {
			if ct.VMID == guest.VMID {
				return ct.Status, true, nil
			}
		}
	}
	return "", false, nil
}

// upgradeAbsoluteTimeout caps the time we'll keep retrying a node's
// apt dist-upgrade from the first launch. Long enough to cover one full
// re-launch cycle after a container restart plus dpkg-lock waits.
const upgradeAbsoluteTimeout = 60 * time.Minute

// upgradeHeartbeatStale is how long updated_at can go without a touch
// before we conclude the SSH goroutine died (Swarm reschedule, K8s
// rolling restart, OOM-kill) and re-launch the upgrade. The runSSHUpgrade
// heartbeat ticks every 30s, so 3 minutes catches a dead goroutine
// quickly while tolerating transient DB hiccups.
const upgradeHeartbeatStale = 3 * time.Minute

// stepInProgress reports whether a drain or restore whose node row was last
// written at updated may still be running, so the tick leaves it alone. Two
// minutes of silence say it died with its container. A resume since that write
// says it stopped for the pause: both loops run in the job's pass, which holds
// its cluster (onCluster), and return at their next status check, so nothing
// else is moving the node's guests, and waiting out the two minutes only held
// the resumed drain still.
func stepInProgress(job db.RollingUpdateJob, updated time.Time) bool {
	if updated.IsZero() || (job.ResumedAt.Valid && job.ResumedAt.Time.After(updated)) {
		return false
	}
	return time.Since(updated) < 2*time.Minute
}

// stepElapsed is how long a node has been in the step that started at started,
// as that step's timeout counts it: from the later of the start and the job's
// last resume. Counting the pause failed a healthy node on resume (a node that
// came back from its reboot during a 20-minute pause read as a 20-minute
// reboot). A resume gives the step its whole allowance again rather than what
// was left of it, which can only make a timeout later, never sooner.
func stepElapsed(job db.RollingUpdateJob, started time.Time) time.Duration {
	if job.ResumedAt.Valid && job.ResumedAt.Time.After(started) {
		started = job.ResumedAt.Time
	}
	return time.Since(started)
}

func (o *Orchestrator) advanceUpgrading(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	// If upgrade already started, check the absolute timeout first.
	if node.UpgradeStartedAt.Valid {
		if stepElapsed(job, node.UpgradeStartedAt.Time) > upgradeAbsoluteTimeout {
			o.failNode(ctx, job, node, fmt.Sprintf("automated upgrade timed out after %s", upgradeAbsoluteTimeout))
			return
		}
		// If the heartbeat is fresh, an SSH goroutine is still working —
		// just wait for the next tick.
		if node.UpdatedAt.IsZero() || time.Since(node.UpdatedAt) <= upgradeHeartbeatStale {
			return
		}
		// Heartbeat is stale: the previous SSH goroutine died with its
		// container. Fall through to re-launch. The remote apt command
		// is resume-safe — it waits for any still-running dpkg to release
		// the lock and exits 0 when there's nothing left to upgrade.
		o.logger.Info("upgrade heartbeat stale, re-launching SSH upgrade after orchestrator restart",
			"node", node.NodeName,
			"last_heartbeat", node.UpdatedAt,
			"upgrade_started_at", node.UpgradeStartedAt.Time)
	}

	// First time seeing this node in 'upgrading' (or resuming after a
	// dead SSH goroutine) — kick off the SSH upgrade. An unpinned host key
	// fails closed; startNode made the same check before the drain.
	sshCfg, stamp, err := nodeSSHConfig(ctx, o.queries, o.encryptionKey, job.ClusterID, node.NodeName)
	if errors.Is(err, ErrSSHLookup) {
		// The database, not the node: try again next tick, as sshReady does.
		o.logger.Error("rolling update: SSH settings lookup failed, retrying next tick",
			"job_id", job.ID, "node", node.NodeName, "error", err)
		return
	}
	if err != nil {
		o.failNode(ctx, job, node, err.Error())
		return
	}

	_ = o.queries.SetNodeUpgradeStarted(ctx, node.ID)
	if !node.UpgradeStartedAt.Valid {
		o.publishEvent(ctx, job.ClusterID, job.ID, "node_upgrade_started")
		o.logger.Info("starting automated apt dist-upgrade via SSH", "node", node.NodeName)
	}

	// Run apt dist-upgrade in a goroutine so we don't block the tick.
	// Detach from the tick scope so a tick rollover doesn't cancel a
	// long-running SSH session, but stay rooted in shutdownCtx so a
	// graceful SIGTERM aborts the SSH call cleanly. The 45-minute SSH
	// timeout gives breathing room for dpkg-lock waits when this is a
	// re-launch after a prior orchestrator instance was killed mid-upgrade.
	upgradeCtx, upgradeCancel := context.WithTimeout(o.shutdownCtx, 45*time.Minute)
	login := nodeLogin{cfg: &sshCfg, key: nodeKey{job.ClusterID, node.NodeName}, stamp: stamp}
	go o.runSSHUpgrade(upgradeCtx, upgradeCancel, job, node, client, login)
}

// startUpgradeHeartbeat spawns a 30-second-interval goroutine that bumps
// updated_at on the rolling_update_nodes row while the SSH upgrade is in
// flight. advanceUpgrading on a different scheduler-leader instance uses
// the staleness of updated_at to detect a goroutine that died with its
// container (Swarm reschedule, K8s rolling restart, OOM) and re-launch.
//
// Parented to the SSH upgrade ctx so the heartbeat stops promptly when
// SSH returns or shutdownCtx cancels.
func (o *Orchestrator) startUpgradeHeartbeat(ctx context.Context, nodeID uuid.UUID) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = o.queries.TouchRollingUpdateNode(ctx, nodeID)
			}
		}
	}()
}

// Where an automated upgrade keeps its own state on a node.
const (
	heldPackagesFile = "/var/lib/nexara-rolling-update-holds"
	upgradeLockFile  = "/run/nexara-rolling-update.lock"
)

// upgradeCommand is the script an automated upgrade runs on a node: apt's
// upgrade, with the job's excluded packages put on hold around it, since
// apt-get has no --exclude.
//
// A hold is dpkg state that outlives the run, so:
//   - heldFile names each hold before it is made. Whatever it names is released
//     when the run ends, whatever the upgrade did, and a release that fails
//     fails the node with what is still held.
//   - A run that was cut off leaves heldFile behind, and the next automated
//     upgrade of the node releases it before anything else.
//   - A package already on hold when the run starts is the operator's: it is
//     neither held nor released, and a list of holds that cannot be read stops
//     the run. One not installed has nothing to keep back.
//   - lockFile keeps a re-launch (after Nexara restarted mid-upgrade) from
//     starting while the run it replaces is still going. apt-get inherits the
//     lock, so it is held as long as that apt-get runs, even with its shell gone.
//
// apt-mark does not wait for the dpkg lock as apt-get does, so it is retried for
// up to 10 minutes. The rest is as before and safe to re-run: dpkg --configure
// finishes what an interrupted run unpacked, apt-get waits up to 30 minutes for
// the dpkg lock, and a dist-upgrade with nothing left to do exits 0.
func upgradeCommand(excludes []string, heldFile, lockFile string) (string, error) {
	var pkgs []string
	for _, p := range excludes {
		if !isValidDebianPkgName(p) {
			return "", fmt.Errorf("invalid package exclude name: %q", p)
		}
		if quoted := "'" + p + "'"; !slices.Contains(pkgs, quoted) {
			pkgs = append(pkgs, quoted)
		}
	}
	var b strings.Builder
	b.WriteString(`export DEBIAN_FRONTEND=noninteractive
exec 2>&1
exec 9>'` + lockFile + `' || exit 1
flock -w 1800 9 || { echo 'nexara: another automated upgrade of this node is still running'; exit 1; }
held='` + heldFile + `'
retry() { n=0; until out=$("$@" 2>&1); do n=$((n+1)); if [ "$n" -ge 120 ]; then echo "$out"; return 1; fi; sleep 5; done; echo "$out"; }
release() {
	[ -s "$held" ] || { rm -f "$held"; return 0; }
	if r=$(retry apt-mark unhold $(cat "$held")); then rm -f "$held"; echo "$r"; return 0; fi
	echo "$r"
	echo "nexara: could not release the hold on $(tr '\n' ' ' < "$held")- run apt-mark unhold on them"
	return 1
}
release || exit 1
`)
	if len(pkgs) > 0 {
		b.WriteString(`holds=$(apt-mark showhold) || { echo 'nexara: could not list the packages on hold, so nothing was upgraded'; exit 1; }
for p in ` + strings.Join(pkgs, " ") + `; do
	if printf '%s\n' "$holds" | grep -qxF "$p"; then echo "nexara: $p was already on hold and is left on hold"; continue; fi
	if ! dpkg-query -W -f='${Status}' "$p" 2>/dev/null | grep -q ' installed$'; then echo "nexara: $p is not installed, so it is not held"; continue; fi
	echo "$p" >> "$held" || exit 1
done
if [ -s "$held" ]; then
	retry apt-mark hold $(cat "$held") || { echo 'nexara: could not hold the excluded packages, so nothing was upgraded'; release; exit 1; }
fi
`)
	}
	b.WriteString(`(dpkg --configure -a || true) && apt-get update -o DPkg::Lock::Timeout=1800 &&
	apt-get dist-upgrade -y -o DPkg::Lock::Timeout=1800 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold
rc=$?
if ! release && [ "$rc" -eq 0 ]; then rc=1; fi
exit "$rc"
`)
	return b.String(), nil
}

func (o *Orchestrator) runSSHUpgrade(ctx context.Context, cancel context.CancelFunc, job db.RollingUpdateJob, node db.RollingUpdateNode, client *proxmox.Client, login nodeLogin) {
	defer cancel()

	// Heartbeat: keep updated_at fresh so advanceUpgrading on another
	// scheduler-leader instance can distinguish a live SSH session from a
	// goroutine that died with its container. Without this, a leader
	// takeover during an SSH session can't tell whether to wait or resume.
	//
	// Parented to ctx (the SSH upgrade context) so the ticker stops as
	// soon as the SSH call returns or shutdownCtx cancels — at that point
	// it's correct for the heartbeat to stop, since the next leader
	// should treat us as dead and re-launch.
	o.startUpgradeHeartbeat(ctx, node.ID)

	cmd, err := upgradeCommand(job.PackageExcludes, heldPackagesFile, upgradeLockFile)
	if err != nil {
		o.failNode(ctx, job, node, err.Error())
		return
	}

	result, err := login.execute(ctx, cmd)
	if err != nil {
		// A graceful container shutdown (Swarm reschedule, K8s rolling
		// restart) cancels upgradeCtx mid-SSH and surfaces here as a
		// context.Canceled error. The dpkg/apt process on the remote
		// keeps running independently of our SSH stream, so marking the
		// node failed here would discard work that the OS is still doing.
		// Instead, exit cleanly. The next scheduler leader's
		// advanceUpgrading will detect the stalled UpgradeStartedAt and
		// re-launch the upgrade — apt is idempotent (a re-run after
		// completion is a no-op), and if dpkg is still running it'll
		// block on the dpkg lock and report so via exit code.
		if o.interrupted(err) {
			o.logger.Info("SSH upgrade interrupted by shutdown — dpkg may still be running on remote; next leader will resume",
				"node", node.NodeName)
			return
		}
		reason := fmt.Sprintf("SSH upgrade failed: %v", err)
		if len(job.PackageExcludes) > 0 {
			reason += fmt.Sprintf("; if the upgrade was cut off, the packages it put on hold stay on hold, listed in %s on the node, until the node's next automated upgrade releases them", heldPackagesFile)
		}
		o.failNode(ctx, job, node, reason)
		return
	}

	// Store the output (truncate to 64KB).
	output := result.Stdout
	if len(output) > 65536 {
		output = output[len(output)-65536:]
	}
	_ = o.queries.SetNodeUpgradeOutput(ctx, db.SetNodeUpgradeOutputParams{
		ID:            node.ID,
		UpgradeOutput: output,
	})

	if result.ExitCode != 0 {
		// The apt command uses `2>&1` so Stderr is empty on failure. Tail the
		// combined output (capped to keep the failure_reason readable) so the
		// real cause — mirror sync error, broken package, etc. — is visible
		// without having to query the upgrade_output column in the DB.
		tail := output
		const maxTail = 2000
		if len(tail) > maxTail {
			tail = "…(truncated)…\n" + tail[len(tail)-maxTail:]
		}
		o.failNode(ctx, job, node, fmt.Sprintf("apt dist-upgrade exited with code %d:\n%s", result.ExitCode, tail))
		return
	}

	o.logger.Info("automated upgrade completed", "node", node.NodeName)
	o.finishUpgrade(ctx, job, node, client, login)
}

// finishUpgrade takes a node whose automated upgrade has just finished on to its
// reboot, or straight to the health check.
func (o *Orchestrator) finishUpgrade(ctx context.Context, job db.RollingUpdateJob, node db.RollingUpdateNode, client *proxmox.Client, login nodeLogin) {
	// Only while the job is still running. Another node's failure fails it
	// and releases what keeps guests off this node (its HA rules, the
	// rebalancer), and a failed or cancelled job is never ticked again, so a
	// reboot now would land with nothing to follow it up. A paused job, or a
	// status that cannot be read, is picked up by the re-launch once the
	// heartbeat goes stale; apt then has nothing left to do.
	if status := o.jobStatus(ctx, job.ID); status != "running" {
		o.logger.Info("job no longer running after the upgrade, not going on to the reboot",
			"node", node.NodeName, "status", status)
		return
	}

	// Check if a reboot is actually required: a kernel was installed, or a
	// package asked for one.
	needsReboot := job.RebootAfterUpdate
	if !needsReboot && upgradeInstallsKernel(job, node.PackagesJson) {
		o.logger.Info("reboot required after upgrade: it installed a kernel", "node", node.NodeName)
		needsReboot = true
	}
	if !needsReboot {
		rebootCheck, rebootErr := login.execute(ctx, rebootCheckCommand)
		var stdout string
		switch {
		case rebootErr == nil:
			stdout = rebootCheck.Stdout
		case o.interrupted(rebootErr):
			o.logger.Info("reboot check interrupted by shutdown; next leader will resume", "node", node.NodeName)
			return
		default:
			o.logger.Warn("could not check whether the upgrade left a reboot owed; treating it as owed",
				"node", node.NodeName, "error", rebootErr)
		}
		if rebootOwed(stdout, rebootErr) {
			o.logger.Info("reboot required after upgrade (the node asked for one, or the check failed)", "node", node.NodeName)
			needsReboot = true
		}
	}

	if needsReboot {
		// Guests can land on the node during a long apt run (manual
		// migration, HA recovery) — re-verify it's still empty right before
		// pulling the trigger on the reboot.
		violations, verr := o.verifyNodeDrained(ctx, client, node.NodeName)
		switch decideReboot(job, violations, verr) {
		case rebootDefer:
			o.logger.Info("upgrade complete, reboot deferred",
				"node", node.NodeName, "guests", formatGuestList(violations), "verify_error", verr)
			if err := o.queries.SetNodeUpgradeCompletedRebootPending(ctx, node.ID); err != nil {
				o.logger.Error("failed to set node upgrade completed (reboot pending)", "node_id", node.ID, "error", err)
				return
			}
			o.publishEvent(ctx, job.ClusterID, job.ID, "node_health_check")
			return
		case rebootFail:
			o.failNode(ctx, job, node, fmt.Sprintf("refusing to reboot: running guests present on node: %s", formatGuestList(violations)))
			return
		case rebootProceed:
			if verr != nil {
				o.logger.Warn("could not verify node is empty before reboot, proceeding",
					"node", node.NodeName, "error", verr)
			}
		}

		if err := o.queries.SetNodeUpgradeCompleted(ctx, node.ID); err != nil {
			o.logger.Error("failed to set node upgrade completed", "node_id", node.ID, "error", err)
			return
		}

		if err := o.rebootNode(ctx, client, job, node.NodeName); err != nil {
			o.failNode(ctx, job, node, fmt.Sprintf("reboot node after upgrade: %v", err))
			return
		}

		o.publishEvent(ctx, job.ClusterID, job.ID, "node_rebooting")
		o.logger.Info("node rebooting after automated upgrade", "node", node.NodeName)
	} else {
		if err := o.queries.SetNodeUpgradeCompletedNoReboot(ctx, node.ID); err != nil {
			o.logger.Error("failed to set node upgrade completed (no reboot)", "node_id", node.ID, "error", err)
			return
		}

		o.publishEvent(ctx, job.ClusterID, job.ID, "node_health_check")
		o.logger.Info("automated upgrade completed, no reboot needed", "node", node.NodeName)
	}
}

func (o *Orchestrator) advanceDraining(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	// Check if drain has been going on too long (1 hour timeout).
	if node.DrainStartedAt.Valid && stepElapsed(job, node.DrainStartedAt.Time) > time.Hour {
		o.failNode(ctx, job, node, "drain timed out after 1 hour")
		return
	}

	// Resilience: if the drain hasn't progressed in 2 minutes (e.g. container
	// restart killed the goroutine), or a pause stopped it, check Proxmox and
	// resume or complete.
	if stepInProgress(job, node.UpdatedAt) {
		return // Drain is actively progressing.
	}

	// Parse the original guest list from the snapshot.
	var guests []GuestSnapshot
	if err := json.Unmarshal(node.GuestsJson, &guests); err != nil || len(guests) == 0 {
		o.completeDrain(ctx, client, job, node)
		return
	}

	// Check how many guests are still on this node.
	var remaining []GuestSnapshot
	for _, g := range guests {
		if o.isGuestOnNode(ctx, client, node.NodeName, g) {
			// For passthrough guests, check if already stopped (shutdown succeeded before restart).
			if g.Passthrough {
				status := o.getGuestStatus(ctx, client, node.NodeName, g)
				if status == "stopped" {
					continue // Already shut down, don't count as remaining.
				}
			}
			remaining = append(remaining, g)
		}
	}

	if len(remaining) == 0 {
		o.logger.Info("drain resume: all guests already drained, completing",
			"node", node.NodeName)
		o.completeDrain(ctx, client, job, node)
		return
	}

	// Re-trigger drain for the remaining guests.
	o.logger.Info("drain resume: re-triggering drain for remaining guests",
		"node", node.NodeName, "remaining", len(remaining), "total", len(guests))
	o.resumeDrain(ctx, client, job, node, remaining)
}

func (o *Orchestrator) advanceRebooting(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	// Don't even probe for the first 30s — a Proxmox node usually takes 10-30s
	// to start its actual shutdown sequence after `RebootNode` returns success,
	// and during that window the API still answers with the *old* uptime.
	if node.RebootStartedAt.Valid && time.Since(node.RebootStartedAt.Time) < 30*time.Second {
		return
	}

	// Look before timing out. The reboot is stamped outside the tick (by the
	// upgrade goroutine, or the confirm request), so the first look can come
	// long after the node came back, and a timeout checked first failed it.
	// Connection errors are expected (the node is down).
	status, err := client.GetNodeStatus(ctx, node.NodeName)

	// The node only counts as "rebooted" when its uptime is shorter than the
	// time elapsed since we issued the reboot. Otherwise we're seeing the
	// pre-reboot process (the OS hasn't shut down yet) and must keep waiting.
	// A small skew buffer guards against clock drift between Nexara and the node.
	const clockSkewBuffer = 10 * time.Second
	elapsed := time.Since(node.RebootStartedAt.Time)
	if err != nil || time.Duration(status.Uptime)*time.Second >= elapsed+clockSkewBuffer {
		// Not back after 10 minutes: timed out. Only the timeout discounts a
		// pause: the uptime check needs the real time since the reboot.
		if node.RebootStartedAt.Valid && stepElapsed(job, node.RebootStartedAt.Time) > 10*time.Minute {
			o.failNode(ctx, job, node, "reboot timed out after 10 minutes")
			return
		}
		if err == nil {
			o.logger.Debug("node still reporting pre-reboot uptime, waiting",
				"node", node.NodeName, "uptime_s", status.Uptime, "elapsed_s", int64(elapsed.Seconds()))
		}
		return
	}

	if err := o.queries.SetNodeRebootCompleted(ctx, node.ID); err != nil {
		o.logger.Error("failed to set node reboot completed", "node_id", node.ID, "error", err)
		return
	}
	if err := o.queries.SetNodeHealthCheckPassed(ctx, node.ID); err != nil {
		o.logger.Error("failed to set node health check passed", "node_id", node.ID, "error", err)
		return
	}
	o.publishEvent(ctx, job.ClusterID, job.ID, "node_health_check")
	o.logger.Info("node back online after reboot",
		"node", node.NodeName, "uptime_s", status.Uptime, "elapsed_s", int64(elapsed.Seconds()))
}

func (o *Orchestrator) advanceHealthCheck(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	// Node is healthy — start restoring guests if configured.
	if !job.AutoRestoreGuests {
		// auto_restore_guests only skips migrating guests back to this node.
		// Passthrough guests weren't migrated anywhere — the drain shut them
		// down in place — so they must be started back up regardless. Move
		// the node to 'restoring' first so the stall detector and restore
		// timeout cover the start-task waits, instead of re-entering this
		// branch every tick.
		if len(o.stoppedPassthroughFor(node)) > 0 {
			if node.Step != "restoring" {
				if err := o.queries.SetNodeRestoreStarted(ctx, node.ID); err != nil {
					o.logger.Error("failed to set node restore started", "node_id", node.ID, "error", err)
					return
				}
				o.publishEvent(ctx, job.ClusterID, job.ID, "node_restoring")
			}
			if _, res := o.restartStoppedPassthrough(ctx, client, job, node, true, true); res == "interrupted" {
				return
			}
		}
		if err := o.queries.SetNodeRestoreCompleted(ctx, node.ID); err != nil {
			o.logger.Error("failed to set node restore completed", "node_id", node.ID, "error", err)
			return
		}
		o.publishEvent(ctx, job.ClusterID, job.ID, "node_completed")
		o.logger.Info("node update completed (no auto-restore)", "node", node.NodeName)
		return
	}

	// Parse guests snapshot.
	var guests []GuestSnapshot
	_ = json.Unmarshal(node.GuestsJson, &guests)

	if len(guests) == 0 {
		if err := o.queries.SetNodeRestoreCompleted(ctx, node.ID); err != nil {
			o.logger.Error("failed to set node restore completed", "node_id", node.ID, "error", err)
		}
		o.publishEvent(ctx, job.ClusterID, job.ID, "node_completed")
		return
	}

	if err := o.queries.SetNodeRestoreStarted(ctx, node.ID); err != nil {
		o.logger.Error("failed to set node restore started", "node_id", node.ID, "error", err)
		return
	}

	o.publishEvent(ctx, job.ClusterID, job.ID, "node_restoring")

	// Find where guests currently are so we can migrate them back.
	var clusterNodes []proxmox.NodeListEntry
	err := o.callWithRetryFailover(ctx, job.ClusterID, client, func(c *proxmox.Client) error {
		var ferr error
		clusterNodes, ferr = c.GetNodes(ctx)
		return ferr
	})
	if err != nil {
		o.failNode(ctx, job, node, fmt.Sprintf("list nodes for restore: %v", err))
		return
	}

	// Passthrough guests were shut down in place during the drain — start
	// them back up first. Failures are non-fatal here: the guest stays in
	// the stopped-passthrough record and the cleanup sweep retries it after
	// the job finishes.
	if _, res := o.restartStoppedPassthrough(ctx, client, job, node, true, true); res == "interrupted" {
		o.logger.Info("restore interrupted by shutdown during passthrough start; next leader will resume",
			"node", node.NodeName)
		return
	}

	// An upgrade that left this node below 9.2.33 cannot take back a guest from
	// a node at 9.2.33 or later, whose migration refuses a guest with a uid.
	online := make([]string, 0, len(clusterNodes))
	for _, cn := range clusterNodes {
		if cn.Status == "online" {
			online = append(online, cn.Node)
		}
	}
	versions := client.NodeVersions(ctx, online)

	for _, guest := range guests {
		if guest.Passthrough {
			continue // Started above; passthrough guests never migrate.
		}

		// Between guests, as the drain does: a pause or a cancel stops the
		// restore here, not once every guest has been moved back, which at up
		// to 30 minutes a migration can take hours. A paused node stays in
		// restoring, and the stall check carries on from here after a resume.
		if o.isJobCancelled(ctx, job.ID) {
			o.logger.Info("job paused or cancelled during restore, not moving more guests back", "node", node.NodeName)
			return
		}

		// Find the guest on other nodes.
		currentNode := o.findGuestLocation(ctx, client, clusterNodes, guest, node.NodeName)
		if currentNode == "" || currentNode == node.NodeName {
			continue // Already on this node or not found.
		}
		if proxmox.IdentityRefusesTarget(versions[currentNode], versions[node.NodeName]) {
			o.logger.Warn("not restoring guest: "+identityRefusal(node.NodeName, versions[node.NodeName], currentNode),
				"vmid", guest.VMID, "type", guest.Type)
			continue
		}

		params := migrateParams(job, node.NodeName, true)

		var upid string
		var migrateErr error

		switch guest.Type {
		case "qemu":
			upid, migrateErr = client.MigrateVM(ctx, currentNode, guest.VMID, params)
		case "lxc":
			upid, migrateErr = client.MigrateCT(ctx, currentNode, guest.VMID, params)
		}

		if migrateErr != nil {
			o.logger.Warn("failed to restore guest, skipping",
				"vmid", guest.VMID, "type", guest.Type, "error", migrateErr)
			continue // Non-fatal for restore — skip the guest.
		}
		o.recordGuestTask(ctx, job, currentNode, guest, upid, "migrate", node.NodeName, true)

		o.logger.Info("restoring guest to node",
			"vmid", guest.VMID, "type", guest.Type,
			"from", currentNode, "to", node.NodeName, "upid", upid)

		status := o.waitForTask(ctx, client, currentNode, upid)
		if status == "interrupted" {
			o.logger.Info("restore interrupted by shutdown while waiting for migration; next leader will resume",
				"node", node.NodeName, "vmid", guest.VMID, "upid", upid)
			return
		}
		if status != "completed" {
			o.logger.Warn("guest restore migration failed",
				"vmid", guest.VMID, "status", status)
			continue
		}
		// HA-managed guests redirect to a fast hamigrate UPID; wait for the
		// underlying qmigrate to drop the lock so the next node's drain
		// doesn't race the in-flight restore migration. Pass the restore
		// target so the wait confirms the guest actually arrived there before
		// declaring the node done — the hamigrate returns before the HA CRM
		// sets lock=migrate, so a bare unlock check can return prematurely and
		// let the next node's drain race this still-pending migration (the
		// "VM is locked (migrate)" drain failure).
		lockStatus := o.waitForGuestUnlocked(ctx, client, guest.Type, guest.VMID, node.NodeName)
		if lockStatus == "interrupted" {
			o.logger.Info("restore interrupted by shutdown while waiting for guest unlock; next leader will resume",
				"node", node.NodeName, "vmid", guest.VMID)
			return
		}
		if lockStatus != "completed" {
			o.logger.Warn("guest still locked after restore migrate",
				"vmid", guest.VMID, "status", lockStatus)
		}
	}

	if err := o.queries.SetNodeRestoreCompleted(ctx, node.ID); err != nil {
		o.logger.Error("failed to set node restore completed", "node_id", node.ID, "error", err)
		return
	}

	o.publishEvent(ctx, job.ClusterID, job.ID, "node_completed")
	o.logger.Info("node update completed", "node", node.NodeName)
}

func (o *Orchestrator) advanceRestoring(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode) {
	// Check for timeout (30 minutes). Anything not restored by now (guests
	// still elsewhere, passthrough guests still recorded stopped) is left to
	// the job-end release / cleanup sweep.
	if node.RestoreStartedAt.Valid && stepElapsed(job, node.RestoreStartedAt.Time) > 30*time.Minute {
		o.logger.Warn("guest restore timed out, marking node completed", "node", node.NodeName)
		_ = o.queries.SetNodeRestoreCompleted(ctx, node.ID)
		o.publishEvent(ctx, job.ClusterID, job.ID, "node_completed")
		return
	}

	// Resilience: if restore hasn't progressed in 2 minutes, or a pause
	// stopped it, re-trigger.
	if stepInProgress(job, node.UpdatedAt) {
		return
	}

	o.logger.Info("restore resume: re-triggering guest restore after stall", "node", node.NodeName)
	o.advanceHealthCheck(ctx, client, job, node)
}

// rebootNode asks Proxmox to reboot the node and, once it has accepted, files
// the reboot under the key the node reboot handler uses.
func (o *Orchestrator) rebootNode(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, nodeName string) error {
	if err := client.RebootNode(ctx, nodeName); err != nil {
		return err
	}
	o.auditObject(ctx, job.ClusterID, job.ID, "node", nodeName, "reboot", nil)
	return nil
}

// ConfirmUpgrade is called by the API when an admin confirms a node upgrade is done.
func (o *Orchestrator) ConfirmUpgrade(ctx context.Context, job db.RollingUpdateJob, node db.RollingUpdateNode) error {
	// Only a running job's node can be confirmed. A failed or cancelled job
	// leaves its awaiting node where it was, but it has released what kept
	// guests off that node (its HA rules and the rebalancer are back on) and
	// is never ticked again, so a reboot sent now could hit guests moving back
	// and nothing would follow it up. A paused job is held still on purpose.
	if job.Status != "running" {
		return fmt.Errorf("the job is %s, not running: only a running job's node can be confirmed", job.Status)
	}
	if node.Step != "awaiting_upgrade" {
		return fmt.Errorf("node is not awaiting upgrade (current step: %s)", node.Step)
	}
	// The reboot below, and the drain check before it, send the node to
	// Proxmox by name. A *nodemember.NotMemberError or LookupError comes back
	// as it is, for the handler to answer 409 or 500.
	if err := o.requireDialableNode(ctx, job, node); err != nil {
		return err
	}

	// A kernel the operator installed by hand is owed a reboot as one the
	// automated upgrade installed is; decideReboot says when it is taken.
	reboot := job.RebootAfterUpdate || upgradeInstallsKernel(job, node.PackagesJson)
	var client *proxmox.Client
	if reboot {
		var err error
		client, err = o.createClient(ctx, job.ClusterID)
		if err != nil {
			return fmt.Errorf("create client for reboot: %w", err)
		}

		// Guests can land on the node while it waits for confirmation
		// (manual migration, HA recovery after another node died). Refuse
		// the reboot before confirming anything, so the node stays
		// awaiting_upgrade and the admin can move the guests off and retry.
		violations, verr := o.verifyNodeDrained(ctx, client, node.NodeName)
		switch decideReboot(job, violations, verr) {
		case rebootDefer:
			// The upgrade is confirmed and finished; only the reboot is put
			// off. Refusing instead would leave an in-place node upgraded but
			// stuck in awaiting_upgrade, and the only way out would be draining
			// it — the thing the operator chose not to do.
			o.logger.Info("upgrade confirmed, reboot deferred",
				"node", node.NodeName, "guests", formatGuestList(violations), "verify_error", verr)
			if err := o.queries.SetNodeUpgradeCompletedRebootPending(ctx, node.ID); err != nil {
				return fmt.Errorf("confirm node upgrade (reboot pending): %w", err)
			}
			o.publishEvent(ctx, job.ClusterID, job.ID, "node_health_check")
			return nil
		case rebootFail:
			return fmt.Errorf("node has running guests, refusing to reboot: %s — migrate them off and confirm again", formatGuestList(violations))
		case rebootProceed:
			if verr != nil {
				o.logger.Warn("could not verify node is empty before confirmed reboot, proceeding",
					"node", node.NodeName, "error", verr)
			}
		}
	}

	rows, err := o.queries.ConfirmNodeUpgrade(ctx, node.ID)
	if err != nil {
		return fmt.Errorf("confirm node upgrade: %w", err)
	}
	if rows == 0 {
		// A cancel or a pause landed while the node was being checked.
		return errors.New("the node is no longer awaiting its upgrade, or its job is no longer running; nothing was confirmed")
	}

	if reboot {
		if err := o.rebootNode(ctx, client, job, node.NodeName); err != nil {
			// Mark reboot started even on failure — the node might still reboot.
			_ = o.queries.SetNodeRebootStarted(ctx, node.ID)
			o.failNode(ctx, job, node, fmt.Sprintf("reboot node: %v", err))
			return fmt.Errorf("reboot node: %w", err)
		}

		if err := o.queries.SetNodeRebootStarted(ctx, node.ID); err != nil {
			return fmt.Errorf("set node reboot started: %w", err)
		}

		o.publishEvent(ctx, job.ClusterID, job.ID, "node_rebooting")
		o.logger.Info("node rebooting after upgrade", "node", node.NodeName)
	} else {
		// No reboot — go straight to health check / completed.
		if err := o.queries.SetNodeHealthCheckPassed(ctx, node.ID); err != nil {
			return fmt.Errorf("set health check: %w", err)
		}

		o.publishEvent(ctx, job.ClusterID, job.ID, "node_health_check")
		o.logger.Info("upgrade confirmed, no reboot", "node", node.NodeName)
	}

	return nil
}

func (o *Orchestrator) snapshotGuests(ctx context.Context, client *proxmox.Client, nodeName string) ([]GuestSnapshot, error) {
	var guests []GuestSnapshot

	vms, err := client.GetVMs(ctx, nodeName)
	if err != nil {
		return nil, fmt.Errorf("get VMs: %w", err)
	}
	for _, vm := range vms {
		if vm.Template == 1 {
			continue
		}
		if vm.Status == "running" || vm.Status == "paused" {
			gs := GuestSnapshot{
				VMID:   vm.VMID,
				Name:   vm.Name,
				Type:   "qemu",
				Status: vm.Status,
			}
			// Check for PCI/USB passthrough — these VMs cannot be live-migrated.
			config, cfgErr := client.GetVMConfig(ctx, nodeName, vm.VMID)
			if cfgErr == nil && hasPassthrough(config) {
				gs.Passthrough = true
				o.logger.Info("detected hardware passthrough on VM",
					"vmid", vm.VMID, "name", vm.Name, "node", nodeName)
			}
			guests = append(guests, gs)
		}
	}

	cts, err := client.GetContainers(ctx, nodeName)
	if err != nil {
		return nil, fmt.Errorf("get containers: %w", err)
	}
	for _, ct := range cts {
		if ct.Status == "running" {
			guests = append(guests, GuestSnapshot{
				VMID:   ct.VMID,
				Name:   ct.Name,
				Type:   "lxc",
				Status: ct.Status,
			})
		}
	}

	return guests, nil
}

func (o *Orchestrator) findGuestLocation(ctx context.Context, client *proxmox.Client, clusterNodes []proxmox.NodeListEntry, guest GuestSnapshot, excludeNode string) string {
	for _, cn := range clusterNodes {
		if cn.Node == excludeNode || cn.Status != "online" {
			continue
		}

		switch guest.Type {
		case "qemu":
			vms, err := client.GetVMs(ctx, cn.Node)
			if err != nil {
				continue
			}
			for _, vm := range vms {
				if vm.VMID == guest.VMID {
					return cn.Node
				}
			}
		case "lxc":
			cts, err := client.GetContainers(ctx, cn.Node)
			if err != nil {
				continue
			}
			for _, ct := range cts {
				if ct.VMID == guest.VMID {
					return cn.Node
				}
			}
		}
	}
	return ""
}

// stillOnSource reports a migration that ended with the guest where it was.
// An HA guest's hamigrate task is OK once the request is queued, and the
// qmigrate Proxmox runs for it can still fail without our seeing a task.
// A read error is not evidence: completeDrain's check runs again.
func (o *Orchestrator) stillOnSource(ctx context.Context, client *proxmox.Client, source string, guest GuestSnapshot) bool {
	_, found, err := o.guestStatusOnNode(ctx, client, source, guest)
	return err == nil && found
}

func migrationLeftGuest(guest GuestSnapshot, source, target string) string {
	return fmt.Sprintf("%s %d has not moved to %s: it is still on %s; its migration failed or, for an HA guest, may still be queued (see its task log and the HA status)",
		guest.Type, guest.VMID, target, source)
}

// isGuestOnNode checks if a guest (VM/CT) is still present on the given node.
func (o *Orchestrator) isGuestOnNode(ctx context.Context, client *proxmox.Client, nodeName string, guest GuestSnapshot) bool {
	_, found, err := o.guestStatusOnNode(ctx, client, nodeName, guest)
	if err != nil {
		return true // Assume still there on error to avoid skipping incorrectly.
	}
	return found
}

// isJobCancelled re-reads the job from the DB to check if it's been cancelled or paused.
func (o *Orchestrator) isJobCancelled(ctx context.Context, jobID uuid.UUID) bool {
	status := o.jobStatus(ctx, jobID)
	return status == "cancelled" || status == "paused"
}

// jobStatus re-reads the job's current status; "" on read error.
func (o *Orchestrator) jobStatus(ctx context.Context, jobID uuid.UUID) string {
	job, err := o.queries.GetRollingUpdateJob(ctx, jobID)
	if err != nil {
		return ""
	}
	return job.Status
}

// disableDRSIfEnabled checks if DRS is enabled for the cluster and disables it
// during the rolling update to prevent DRS from migrating VMs back to nodes being drained.
func (o *Orchestrator) disableDRSIfEnabled(ctx context.Context, job db.RollingUpdateJob) {
	cfg, err := o.queries.GetDRSConfig(ctx, job.ClusterID)
	if err != nil {
		// No DRS config = DRS not set up, nothing to do.
		return
	}
	if !cfg.Enabled {
		return
	}

	o.logger.Info("disabling DRS during rolling update",
		"job_id", job.ID, "cluster_id", job.ClusterID)

	// Record that DRS was enabled so we can restore it later.
	_ = o.queries.SetJobDRSWasEnabled(ctx, db.SetJobDRSWasEnabledParams{
		ID:            job.ID,
		DrsWasEnabled: true,
	})

	// Disable DRS.
	if err := o.queries.SetDRSEnabled(ctx, db.SetDRSEnabledParams{
		ClusterID: job.ClusterID,
		Enabled:   false,
	}); err != nil {
		o.logger.Warn("failed to disable DRS during rolling update",
			"job_id", job.ID, "error", err)
		return
	}
	// Under the key the DRS settings handler files a change under.
	o.auditObject(ctx, job.ClusterID, job.ID, "drs", cfg.ID.String(), "config_update", map[string]any{"enabled": false})
}

// releaseDRSPause turns Nexara's DRS back on for a job that paused it, files
// the change as disableDRSIfEnabled filed the pause, and clears the job's
// marker. It reports whether the pause is released.
func (o *Orchestrator) releaseDRSPause(ctx context.Context, job db.RollingUpdateJob) bool {
	// Only for the audit row's key; a failed read files it under the cluster,
	// which the DRS tab reads too.
	resourceID := job.ClusterID.String()
	if cfg, err := o.queries.GetDRSConfig(ctx, job.ClusterID); err == nil {
		resourceID = cfg.ID.String()
	}
	if err := o.queries.SetDRSEnabled(ctx, db.SetDRSEnabledParams{
		ClusterID: job.ClusterID,
		Enabled:   true,
	}); err != nil {
		o.logger.Warn("failed to re-enable DRS after rolling update", "job_id", job.ID, "error", err)
		return false
	}
	o.auditObject(ctx, job.ClusterID, job.ID, "drs", resourceID, "config_update", map[string]any{"enabled": true})
	if err := o.queries.SetJobDRSWasEnabled(ctx, db.SetJobDRSWasEnabledParams{
		ID:            job.ID,
		DrsWasEnabled: false,
	}); err != nil {
		return false
	}
	o.logger.Info("re-enabled DRS after rolling update", "job_id", job.ID, "cluster_id", job.ClusterID)
	return true
}

// releaseJobState re-reads the job and releases everything it may still
// hold: the DRS pause (DB-only), the native CRS pause and Ceph's noout flag
// when the job set it (Proxmox), disabled HA
// rules (the job-level record plus legacy per-node records written by
// pre-000073 versions), and passthrough guests the drain shut down that
// haven't been confirmed running again. Each marker is cleared only once its
// restore is confirmed, so a partial release stays visible and the cleanup
// sweep retries it until nothing is left.
//
// auditFailures controls whether restore failures write audit entries. The
// inline first-chance callers (job completion, failJob, cancel cleanup) pass
// true; the retry sweep passes false so a long cluster outage doesn't flood
// the audit log with identical entries every attempt.
//
// Returns what is still held (nothing once all is released) and didWork
// (there was at least one held resource at entry).
func (o *Orchestrator) releaseJobState(ctx context.Context, jobID uuid.UUID, auditFailures bool) (h held, didWork bool) {
	if o.cephConfirm != nil {
		o.cephConfirm.reset(jobID) // The job is over; nothing reads its run again.
	}
	const unread = "state Nexara could not read back from its database"
	job, err := o.queries.GetRollingUpdateJob(ctx, jobID)
	if err != nil {
		o.logger.Warn("rolling: release could not re-read job", "job_id", jobID, "error", err)
		h.add(unread)
		return h, false
	}
	nodes, err := o.queries.ListRollingUpdateNodes(ctx, job.ID)
	if err != nil {
		o.logger.Warn("rolling: release could not list nodes", "job_id", job.ID, "error", err)
		h.add(unread)
		return h, false
	}

	jobRules := parseDisabledRules(job.DisabledHaRules)
	var nodesWithRules, nodesWithStopped []db.RollingUpdateNode
	for _, n := range nodes {
		if len(parseDisabledRules(n.DisabledHaRules)) > 0 {
			nodesWithRules = append(nodesWithRules, n)
		}
		if len(o.stoppedPassthroughFor(n)) > 0 {
			nodesWithStopped = append(nodesWithStopped, n)
		}
	}

	nooutHeldByJob := job.CephNooutState == nooutHeld
	didWork = job.DrsWasEnabled || job.NativeCrsPaused || nooutHeldByJob ||
		len(jobRules) > 0 || len(nodesWithRules) > 0 || len(nodesWithStopped) > 0

	// 1. Nexara DRS — DB-only, no client needed.
	if job.DrsWasEnabled && !o.releaseDRSPause(ctx, job) {
		h.add("Nexara's DRS (turned off)")
	}

	// The rest needs a Proxmox client.
	if job.NativeCrsPaused || nooutHeldByJob || len(jobRules) > 0 || len(nodesWithRules) > 0 || len(nodesWithStopped) > 0 {
		client, cerr := o.createClient(ctx, job.ClusterID)
		if cerr != nil {
			o.logger.Error("rolling: failed to build client to release job state; will retry via cleanup sweep",
				"job_id", job.ID, "cluster_id", job.ClusterID, "error", cerr)
			if auditFailures {
				o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_cleanup_failed",
					map[string]string{"error": cerr.Error()})
			}
			h.add("what it changed in Proxmox, as Nexara could not load the cluster's connection settings")
			return h, didWork
		}

		// 2. Native CRS auto-rebalance.
		if job.NativeCrsPaused && !o.restoreNativeCRS(ctx, client, job, auditFailures) {
			h.add("Proxmox's CRS auto-rebalance (paused)")
		}

		// 2b. Ceph noout, when this job set it.
		if !o.releaseHeldNoout(ctx, client, job, auditFailures) {
			h.add("Ceph's noout flag")
		}

		// 3. HA rules — the job-level record, plus legacy per-node records
		// written by pre-000073 versions (jobs in flight across the upgrade).
		var rulesHeld []DisabledHARule
		if len(jobRules) > 0 {
			rulesHeld = append(rulesHeld, o.releaseRuleRecord(ctx, client, job, jobRules, "", auditFailures, func(remaining []DisabledHARule) bool {
				return o.persistJobDisabledRules(ctx, job.ID, remaining)
			})...)
		}
		for _, n := range nodesWithRules {
			node := n
			rulesHeld = append(rulesHeld, o.releaseRuleRecord(ctx, client, job, parseDisabledRules(node.DisabledHaRules), node.NodeName, auditFailures, func(remaining []DisabledHARule) bool {
				raw, _ := json.Marshal(nonNilRules(remaining))
				if err := o.queries.SetNodeDisabledHARules(ctx, db.SetNodeDisabledHARulesParams{
					ID:              node.ID,
					DisabledHaRules: raw,
				}); err != nil {
					o.logger.Warn("failed to persist remaining disabled HA rules", "node_id", node.ID, "error", err)
					return false
				}
				return true
			})...)
		}
		if len(rulesHeld) > 0 {
			h.add("the HA rules it disabled (" + ruleNames(rulesHeld) + ")")
			h.haRules = true
		}

		// 4. Passthrough guests shut down by the drain and never confirmed
		// running again. No task waits here — starts are issued and confirmed
		// on a later pass so a sick cluster can't stall the whole tick. A
		// running guest may only be pruned from the record once no stop of the
		// drain's can turn it off any more: its stop is marked finished, or the
		// drain is provably dead (pruneRunningAfter). Before that, a "running"
		// observation may be a guest our own drain is about to stop.
		pruneRunning := job.CompletedAt.Valid && time.Since(job.CompletedAt.Time) > pruneRunningAfter
		var guestsHeld []string
		for _, n := range nodesWithStopped {
			pending, _ := o.restartStoppedPassthrough(ctx, client, job, n, false, pruneRunning)
			for _, g := range pending {
				guestsHeld = append(guestsHeld, fmt.Sprintf("%s %d", g.Type, g.VMID))
			}
		}
		if len(guestsHeld) > 0 {
			h.add("the passthrough guests it shut down (" + strings.Join(guestsHeld, ", ") + ")")
		}
	}

	if h.none() && job.CleanupPending {
		// Best-effort: if this write fails the next sweep re-confirms
		// (didWork will be false then) and clears it without a second audit.
		_ = o.queries.ClearJobCleanupPending(ctx, job.ID)
	}
	return h, didWork
}

// held is what a release left held: each item in words for the operator, and
// whether the HA rules are among them.
type held struct {
	items   []string
	haRules bool
}

func (h *held) add(item string) { h.items = append(h.items, item) }

func (h held) none() bool { return len(h.items) == 0 }

// message is the refusal of a job created on the cluster while h is held: what
// it is, and the remedy for the one hold that never clears by itself.
func (h held) message() string {
	if h.none() {
		return ""
	}
	items := h.items[0]
	if n := len(h.items); n > 1 {
		items = strings.Join(h.items[:n-1], ", ") + " and " + h.items[n-1]
	}
	msg := "A previous rolling update on this cluster still holds " + items + ". Cleanup keeps retrying in the background"
	if h.haRules {
		return msg + "; if Proxmox will not re-enable an HA rule because another rule conflicts with it, fix or delete one of them."
	}
	return msg + "."
}

// ReleaseJobState is the exported entry point for handlers that must ensure
// a terminal job's held cluster state is released before proceeding (e.g.
// creating a new job on the same cluster). It returns what the job still
// holds, as a sentence or two for the operator ("" once all is released), and
// whether there was anything to release.
func (o *Orchestrator) ReleaseJobState(ctx context.Context, jobID uuid.UUID) (stillHeld string, didWork bool) {
	h, didWork := o.releaseJobState(ctx, jobID, true)
	return h.message(), didWork
}

// cleanupBackoff returns how long to wait after the previous release attempt
// before retrying a terminal job's cleanup. Early attempts retry quickly to
// cover transient blips; later ones back off hard so a cluster that stays
// unreachable for days doesn't get hammered every tick.
func cleanupBackoff(attempts int32) time.Duration {
	switch {
	case attempts < 5:
		return 2 * time.Minute
	case attempts < 10:
		return 10 * time.Minute
	default:
		return time.Hour
	}
}

// sweepPendingCleanups retries the state release for terminal jobs that
// still hold something. The inline release attempts (completion, failJob,
// cancel) are one-shot — and the most common failure cause, an unreachable
// cluster, tends to make those inline attempts fail too. This sweep is what
// makes release eventual instead of best-effort. Each release runs on its
// job's cluster (onCluster), so an unreachable cluster delays no other's.
func (o *Orchestrator) sweepPendingCleanups(ctx context.Context) {
	jobs, err := o.queries.ListRollingUpdateJobsNeedingCleanup(ctx)
	if err != nil {
		o.logger.Error("failed to list rolling update jobs needing cleanup", "error", err)
		return
	}
	for _, job := range jobs {
		if time.Since(job.UpdatedAt) < cleanupBackoff(job.CleanupAttempts) {
			continue
		}
		o.onCluster(job.ClusterID, func() { o.retryRelease(ctx, job) })
	}
}

// retryRelease is the sweep's attempt at releasing what a terminal job holds.
func (o *Orchestrator) retryRelease(ctx context.Context, job db.RollingUpdateJob) {
	attempts, err := o.queries.IncrementJobCleanupAttempts(ctx, job.ID)
	if err != nil {
		return
	}
	h, didWork := o.releaseJobState(ctx, job.ID, false)
	if !h.none() {
		o.logger.Warn("rolling update cleanup did not fully release job state; will retry",
			"job_id", job.ID, "cluster_id", job.ClusterID, "attempts", attempts, "held", h.items)
		return
	}
	if didWork {
		o.logger.Info("released leftover rolling update state",
			"job_id", job.ID, "cluster_id", job.ClusterID, "attempts", attempts)
		o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_cleanup_recovered",
			map[string]string{"attempts": fmt.Sprintf("%d", attempts)})
	}
}

// pauseNativeCRSIfActive turns off Proxmox's native CRS dynamic auto-rebalancer
// for the duration of the rolling update. Because we drain nodes with plain
// live-migration (which leaves the node online and HA-eligible), the native
// balancer would otherwise migrate HA guests right back onto a node we're
// draining or rebooting. This mirrors disableDRSIfEnabled for Nexara's own DRS.
//
// Fail-open: any error leaves the cluster's CRS untouched and the update
// proceeds — the HA-rule disabling and Nexara-DRS disable still apply, and the
// operator can pause auto-rebalance manually. Only clusters on PVE 9.2+ with
// ha-auto-rebalance=1 are affected; for everyone else this is a no-op.
func (o *Orchestrator) pauseNativeCRSIfActive(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob) {
	opts, err := client.GetClusterOptions(ctx)
	if err != nil {
		o.logger.Warn("rolling: could not read cluster options to check native CRS; proceeding without pausing it",
			"job_id", job.ID, "cluster_id", job.ClusterID, "error", err)
		return
	}
	crs := proxmox.ParseCRSSettings(opts.CRS)
	if !crs.AutoRebalanceActive() {
		return // Native auto-rebalance off (or pre-9.2 cluster) — nothing to pause.
	}

	saved := crs.Restorable()
	paused := crs.PausedAutoRebalance()

	if err := client.SetClusterOptions(ctx, proxmox.UpdateClusterOptionsParams{CRS: &paused}); err != nil {
		o.logger.Warn("rolling: failed to pause native CRS auto-rebalance; proceeding (native balancer may contend with the drain)",
			"job_id", job.ID, "error", err)
		return
	}

	if err := o.queries.SetJobNativeCRSPaused(ctx, db.SetJobNativeCRSPausedParams{
		ID:             job.ID,
		SavedCrsConfig: saved,
	}); err != nil {
		// We changed Proxmox but couldn't persist the restore state. Roll the
		// pause back immediately so we don't leave the balancer off with no
		// record to restore it from later.
		o.logger.Error("rolling: paused native CRS but failed to persist restore state; rolling back",
			"job_id", job.ID, "error", err)
		if rbErr := client.SetClusterOptions(ctx, proxmox.UpdateClusterOptionsParams{CRS: &saved}); rbErr != nil {
			o.logger.Error("rolling: failed to roll back native CRS pause — auto-rebalance left off; restore manually via Datacenter Options → CRS",
				"job_id", job.ID, "saved_crs", saved, "error", rbErr)
		}
		return
	}

	o.logger.Info("paused native CRS auto-rebalance for rolling update",
		"job_id", job.ID, "cluster_id", job.ClusterID, "saved_crs", saved, "paused_crs", paused)
	o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_crs_paused",
		map[string]string{"saved_crs": saved, "paused_crs": paused})
	o.auditCRSChange(ctx, job)
}

// restoreNativeCRS puts the cluster's CRS setting back as pauseNativeCRSIfActive
// found it, and clears the job's marker once Proxmox has it. False means the
// pause is still held, for the cleanup sweep to retry.
func (o *Orchestrator) restoreNativeCRS(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, auditFailures bool) bool {
	saved := job.SavedCrsConfig
	if err := client.SetClusterOptions(ctx, proxmox.UpdateClusterOptionsParams{CRS: &saved}); err != nil {
		o.logger.Error("rolling: failed to restore native CRS auto-rebalance; will retry via cleanup sweep",
			"job_id", job.ID, "saved_crs", saved, "error", err)
		if auditFailures {
			o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_crs_restore_failed",
				map[string]string{"saved_crs": saved, "error": err.Error()})
		}
		return false
	}
	if err := o.queries.ClearJobNativeCRSPaused(ctx, job.ID); err != nil {
		return false
	}
	o.logger.Info("restored native CRS auto-rebalance after rolling update",
		"job_id", job.ID, "cluster_id", job.ClusterID, "crs", saved)
	o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_crs_restored",
		map[string]string{"crs": saved})
	o.auditCRSChange(ctx, job)
	return true
}

// auditCRSChange files the cluster-options row for a CRS pause or restore, in
// the shape the options handler files its own: the NAME of the option, never its
// value, which the job's row beside it already carries.
func (o *Orchestrator) auditCRSChange(ctx context.Context, job db.RollingUpdateJob) {
	o.auditObject(ctx, job.ClusterID, job.ID, "cluster_options", job.ClusterID.String(), "updated",
		map[string]any{"action": "update_options", "settings": []string{"crs"}, "cleared": []string{}})
}

// parseDisabledRules decodes a disabled-HA-rules record; nil, "null" and
// "[]" all mean "nothing recorded".
func parseDisabledRules(raw []byte) []DisabledHARule {
	if len(raw) == 0 {
		return nil
	}
	var rules []DisabledHARule
	if err := json.Unmarshal(raw, &rules); err != nil {
		return nil
	}
	return rules
}

// nonNilRules keeps json.Marshal from encoding an empty set as "null" —
// "[]" is the marker for "record cleared", distinct from NULL ("no record").
func nonNilRules(rules []DisabledHARule) []DisabledHARule {
	if rules == nil {
		return []DisabledHARule{}
	}
	return rules
}

func ruleNames(rules []DisabledHARule) string {
	names := make([]string, len(rules))
	for i, r := range rules {
		names[i] = r.Rule
	}
	return strings.Join(names, ", ")
}

// mergeDisabledRules unions add into existing, deduplicating by rule name
// (rule names are unique cluster-wide in Proxmox).
func mergeDisabledRules(existing, add []DisabledHARule) []DisabledHARule {
	seen := make(map[string]bool, len(existing))
	out := existing
	for _, r := range existing {
		seen[r.Rule] = true
	}
	for _, r := range add {
		if !seen[r.Rule] {
			seen[r.Rule] = true
			out = append(out, r)
		}
	}
	return out
}

// recordJobDisabledHARules merges rules into the job-level disabled-rules
// record and persists it. Called BEFORE the rules are actually disabled:
// re-enabling an already-enabled rule at release time is a harmless no-op,
// but a rule disabled without a persisted record can never be restored
// automatically, so a persist failure here must abort the disable.
func (o *Orchestrator) recordJobDisabledHARules(ctx context.Context, jobID uuid.UUID, rules []DisabledHARule) error {
	job, err := o.queries.GetRollingUpdateJob(ctx, jobID)
	if err != nil {
		return fmt.Errorf("re-read job: %w", err)
	}
	merged := mergeDisabledRules(parseDisabledRules(job.DisabledHaRules), rules)
	raw, err := json.Marshal(nonNilRules(merged))
	if err != nil {
		return err
	}
	if err := o.queries.SetJobDisabledHARules(ctx, db.SetJobDisabledHARulesParams{
		ID:              jobID,
		DisabledHaRules: raw,
	}); err != nil {
		return fmt.Errorf("persist disabled HA rules: %w", err)
	}
	// If the job already went terminal (the startNode cancel race), re-arm
	// the cleanup sweep: its terminal transition — and possibly a cleanup
	// pass — may have pre-dated this record. No-op for active jobs.
	if err := o.queries.ArmJobCleanupPending(ctx, jobID); err != nil {
		o.logger.Warn("failed to re-arm cleanup after recording HA rules", "job_id", jobID, "error", err)
	}
	return nil
}

// persistJobDisabledRules writes back what's still awaiting re-enable.
// Returns false when the write fails (the release must then be retried).
func (o *Orchestrator) persistJobDisabledRules(ctx context.Context, jobID uuid.UUID, remaining []DisabledHARule) bool {
	raw, _ := json.Marshal(nonNilRules(remaining))
	if err := o.queries.SetJobDisabledHARules(ctx, db.SetJobDisabledHARulesParams{
		ID:              jobID,
		DisabledHaRules: raw,
	}); err != nil {
		o.logger.Warn("failed to persist remaining disabled HA rules", "job_id", jobID, "error", err)
		return false
	}
	return true
}

// disableHARules turns off each rule before nodeName is drained and records it:
// once under the job for the node (rolling_update_ha_rules_disabled), and under
// each rule that went off as the update with disable=1 that it was — the row the
// rule's own History reads, which would otherwise show a rule that turned itself
// off. A rule Proxmox refused is logged and left out of the second.
func (o *Orchestrator) disableHARules(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, nodeName string, toDisable []DisabledHARule) {
	for _, rule := range toDisable {
		o.logger.Info("disabling HA rule before drain",
			"rule", rule.Rule, "type", rule.Type, "node", nodeName)
		if err := client.SetHARuleDisabled(ctx, rule.Rule, rule.Type, true); err != nil {
			o.logger.Warn("failed to disable HA rule",
				"rule", rule.Rule, "error", err)
			continue
		}
		o.auditObject(ctx, job.ClusterID, job.ID, "ha_rule", rule.Rule, "updated",
			map[string]any{"rule": rule.Rule, "type": rule.Type, "disable": 1, "node": nodeName})
	}
	o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_ha_rules_disabled",
		map[string]string{"rules": ruleNames(toDisable), "node": nodeName})
}

// releaseRuleRecord re-enables one disabled-HA-rules record (job-level, or a
// legacy per-node one when nodeName is set) and persists whatever failed for
// a later retry. It returns the rules the record still holds: none once every
// rule is re-enabled or dropped and the cleared record persisted.
func (o *Orchestrator) releaseRuleRecord(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, rules []DisabledHARule, nodeName string, auditFailures bool, persist func([]DisabledHARule) bool) []DisabledHARule {
	details := func(rs []DisabledHARule) map[string]string {
		d := map[string]string{"rules": ruleNames(rs)}
		if nodeName != "" {
			d["node"] = nodeName
		}
		return d
	}

	enabled, remaining := o.reenableHARulesDetailed(ctx, client, rules)
	for _, rule := range enabled {
		extra := map[string]any{"rule": rule.Rule, "type": rule.Type, "disable": 0}
		if nodeName != "" {
			extra["node"] = nodeName
		}
		o.auditObject(ctx, job.ClusterID, job.ID, "ha_rule", rule.Rule, "updated", extra)
	}
	persisted := persist(remaining)
	if len(remaining) > 0 {
		if auditFailures {
			o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_ha_restore_failed", details(remaining))
		}
		return remaining
	}
	if !persisted {
		return rules // Re-enabled, but still recorded.
	}
	// Fires once per record: the cleared record isn't re-entered.
	o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_ha_rules_restored", details(rules))
	return nil
}

// reenableHARules re-enables each disabled HA rule and returns the ones that
// failed so the caller can persist them for a later retry. Rules that no
// longer exist on the cluster are dropped — they can never be re-enabled and
// would otherwise keep the cleanup sweep retrying forever.
func (o *Orchestrator) reenableHARules(ctx context.Context, client *proxmox.Client, rules []DisabledHARule) []DisabledHARule {
	_, remaining := o.reenableHARulesDetailed(ctx, client, rules)
	return remaining
}

// reenableHARulesDetailed is reenableHARules that also returns the rules
// Proxmox accepted, which are the ones to record: a rule dropped for no longer
// existing, or kept for a retry, was not re-enabled.
func (o *Orchestrator) reenableHARulesDetailed(ctx context.Context, client *proxmox.Client, rules []DisabledHARule) (enabled, remaining []DisabledHARule) {
	for _, rule := range rules {
		o.logger.Info("re-enabling HA rule after rolling update", "rule", rule.Rule, "type", rule.Type)
		if err := client.SetHARuleDisabled(ctx, rule.Rule, rule.Type, false); err != nil {
			o.logger.Warn("failed to re-enable HA rule", "rule", rule.Rule, "type", rule.Type, "error", err)
			remaining = append(remaining, rule)
			continue
		}
		enabled = append(enabled, rule)
	}
	if len(remaining) > 0 {
		if current, err := client.GetHARules(ctx); err == nil {
			exists := make(map[string]bool, len(current))
			for _, r := range current {
				exists[r.Rule] = true
			}
			kept := remaining[:0]
			for _, r := range remaining {
				if exists[r.Rule] {
					kept = append(kept, r)
				} else {
					o.logger.Info("disabled HA rule no longer exists, dropping from restore record", "rule", r.Rule)
				}
			}
			remaining = kept
		}
	}
	return enabled, remaining
}

// sendJobNotification dispatches a notification to the configured channel when a job completes or fails.
// rebootPendingSuffix names the nodes that were upgraded but not rebooted, for
// appending to a completion message. Empty when every node is fully done, which
// is always the case for a drained job.
func (o *Orchestrator) rebootPendingSuffix(ctx context.Context, jobID uuid.UUID) string {
	nodes, err := o.queries.ListRollingUpdateNodes(ctx, jobID)
	if err != nil {
		return ""
	}
	var pending []string
	for _, n := range nodes {
		if n.RebootRequired {
			pending = append(pending, n.NodeName)
		}
	}
	if len(pending) == 0 {
		return ""
	}
	return " — reboot still required on: " + strings.Join(pending, ", ")
}

func (o *Orchestrator) sendJobNotification(ctx context.Context, job db.RollingUpdateJob, status, message string) {
	if o.notifyRegistry == nil || !job.NotifyChannelID.Valid {
		return
	}

	channelID := uuid.UUID(job.NotifyChannelID.Bytes)
	channel, err := o.queries.GetNotificationChannelEnabled(ctx, channelID)
	if err != nil {
		o.logger.Warn("notification channel not found or disabled", "channel_id", channelID, "error", err)
		return
	}

	configJSON, err := crypto.Decrypt(channel.ConfigEncrypted, o.encryptionKey)
	if err != nil {
		o.logger.Error("failed to decrypt channel config", "channel_id", channelID, "error", err)
		return
	}

	dispatcher, ok := o.notifyRegistry.Get(channel.ChannelType)
	if !ok {
		o.logger.Warn("no dispatcher for channel type", "type", channel.ChannelType)
		return
	}

	clusterName := job.ClusterID.String()
	if cluster, err := o.queries.GetCluster(ctx, job.ClusterID); err == nil {
		clusterName = cluster.Name
	}
	payload := jobNotificationPayload(job, clusterName, status, message)

	go func() {
		// Derive from shutdownCtx so SIGTERM aborts the dispatch quickly;
		// detach from the tick context so a tick rollover doesn't kill it.
		sendCtx, cancel := context.WithTimeout(o.shutdownCtx, 30*time.Second)
		defer cancel()
		sendCtx = notifications.ChannelContext(sendCtx, channel)

		if err := dispatcher.Send(sendCtx, json.RawMessage(configJSON), payload); err != nil {
			o.logger.Error("rolling update notification dispatch failed",
				"channel_id", channelID, "channel_type", channel.ChannelType, "error", err)
		} else {
			o.logger.Info("rolling update notification sent",
				"channel_id", channelID, "status", status)
		}
	}()
}

// jobNotificationPayload is the job's outcome as a notification. cluster_id
// carries the cluster's id and resource_name its name, as the alert engine's
// and the CVE notices' payloads do.
func jobNotificationPayload(job db.RollingUpdateJob, clusterName, status, message string) notifications.AlertPayload {
	severity := "info"
	if status == "failed" {
		severity = "critical"
	}
	return notifications.AlertPayload{
		RuleName:     "Rolling Update",
		Severity:     severity,
		State:        status,
		Metric:       "rolling_update",
		ResourceName: clusterName,
		ClusterID:    job.ClusterID.String(),
		Message:      message,
		FiredAt:      time.Now().UTC().Format(time.RFC3339Nano),
	}
}

// triggerPostUpgradeCVEScan kicks off a CVE rescan in the background after a
// rolling update completes successfully so the security posture reflects the
// new package state without waiting for the next scheduled tick. The scan
// itself handles a concurrent-running scan via the existing scheduler logic;
// here we only guard against firing while a scan is already in flight.
func (o *Orchestrator) triggerPostUpgradeCVEScan(job db.RollingUpdateJob) {
	if o.cveScanner == nil {
		return
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				o.logger.Error("post-upgrade CVE scan panicked",
					"job_id", job.ID, "cluster_id", job.ClusterID, "panic", r)
			}
		}()

		// Detach from the tick context (tick rollover would cancel it) but
		// derive from shutdownCtx so SIGTERM still aborts the scan cleanly.
		// CVE scans can take a while across many nodes, so cap the budget
		// generously rather than relying on the scheduler's per-tick deadline.
		scanCtx, cancel := context.WithTimeout(o.shutdownCtx, 30*time.Minute)
		defer cancel()

		// Skip if a scan is already running/pending for this cluster — the
		// existing scan will capture the post-upgrade state.
		if latest, err := o.queries.GetLatestCVEScan(scanCtx, job.ClusterID); err == nil {
			if latest.Status == "running" || latest.Status == "pending" {
				o.logger.Info("post-upgrade CVE scan skipped — scan already in progress",
					"job_id", job.ID, "cluster_id", job.ClusterID, "existing_scan_id", latest.ID)
				return
			}
		}

		o.logger.Info("triggering post-upgrade CVE scan",
			"job_id", job.ID, "cluster_id", job.ClusterID)
		scanID, err := o.cveScanner.ScanCluster(scanCtx, job.ClusterID)
		if err != nil {
			o.logger.Error("post-upgrade CVE scan failed",
				"job_id", job.ID, "cluster_id", job.ClusterID, "error", err)
			return
		}
		o.logger.Info("post-upgrade CVE scan completed",
			"job_id", job.ID, "cluster_id", job.ClusterID, "scan_id", scanID)
	}()
}

// passthroughGuests returns the subset of a guest snapshot that has PCI/USB
// passthrough — the guests the drain shuts down in place instead of migrating.
func passthroughGuests(guests []GuestSnapshot) []GuestSnapshot {
	out := []GuestSnapshot{}
	for _, g := range guests {
		if g.Passthrough {
			out = append(out, g)
		}
	}
	return out
}

// stoppedPassthroughFor returns the passthrough guests recorded as shut down
// and not yet confirmed running for a node. A NULL column means the row was
// written by a pre-000073 version (new rows default to '[]') — fall back to
// deriving the set from the guest snapshot, except for nodes that already
// finished under the old code: their passthrough guests were handled (or
// deliberately left) long ago, and "restoring" them now could power on a
// guest an admin has since shut down on purpose.
func (o *Orchestrator) stoppedPassthroughFor(node db.RollingUpdateNode) []GuestSnapshot {
	if len(node.StoppedPassthroughJson) > 0 {
		var list []GuestSnapshot
		if err := json.Unmarshal(node.StoppedPassthroughJson, &list); err == nil {
			return list
		}
		return nil
	}
	if node.Step == "completed" || node.Step == "skipped" {
		return nil
	}
	var guests []GuestSnapshot
	_ = json.Unmarshal(node.GuestsJson, &guests)
	return passthroughGuests(guests)
}

func (o *Orchestrator) persistStoppedPassthrough(ctx context.Context, nodeID uuid.UUID, list []GuestSnapshot) {
	if list == nil {
		list = []GuestSnapshot{}
	}
	raw, _ := json.Marshal(list)
	if err := o.queries.SetNodeStoppedPassthrough(ctx, db.SetNodeStoppedPassthroughParams{
		ID:                     nodeID,
		StoppedPassthroughJson: raw,
	}); err != nil {
		o.logger.Warn("failed to persist stopped-passthrough record", "node_id", nodeID, "error", err)
	}
}

// appendStoppedPassthrough records a passthrough guest just before the drain
// shuts it down. Record-then-mutate: a stopped guest with no record can
// never be restarted automatically, so callers must abort the shutdown when
// this fails.
func (o *Orchestrator) appendStoppedPassthrough(ctx context.Context, nodeID uuid.UUID, guest GuestSnapshot) error {
	node, err := o.queries.GetRollingUpdateNode(ctx, nodeID)
	if err != nil {
		return fmt.Errorf("re-read node: %w", err)
	}
	list := o.stoppedPassthroughFor(node)
	switch i := slices.IndexFunc(list, guest.sameGuest); {
	case i < 0:
		guest.StopFinished = false
		list = append(list, guest)
	case list[i].StopFinished:
		// Stopped again: until this stop is over too, it can still turn it off.
		list[i].StopFinished = false
	default:
		return nil
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := o.queries.SetNodeStoppedPassthrough(ctx, db.SetNodeStoppedPassthroughParams{
		ID:                     nodeID,
		StoppedPassthroughJson: raw,
	}); err != nil {
		return fmt.Errorf("persist stopped-passthrough record: %w", err)
	}
	// A job another node failed while this drain went on is past its release,
	// which may have cleared cleanup_pending already: re-arm the sweep, so it
	// starts this guest again too. A no-op for a running job.
	if err := o.queries.ArmJobCleanupPending(ctx, node.JobID); err != nil {
		o.logger.Warn("failed to re-arm cleanup after recording a passthrough shutdown", "job_id", node.JobID, "error", err)
	}
	return nil
}

// finishStoppedPassthrough marks a recorded guest's stop as over, once
// stopPassthroughGuest has seen it stopped or gone. A mark not written costs
// only time: the release then waits out pruneRunningAfter before dropping it.
func (o *Orchestrator) finishStoppedPassthrough(ctx context.Context, nodeID uuid.UUID, guest GuestSnapshot) {
	node, err := o.queries.GetRollingUpdateNode(ctx, nodeID)
	if err != nil {
		o.logger.Warn("could not mark a passthrough guest's shutdown over", "node_id", nodeID, "vmid", guest.VMID, "error", err)
		return
	}
	list := o.stoppedPassthroughFor(node)
	if i := slices.IndexFunc(list, guest.sameGuest); i >= 0 && !list[i].StopFinished {
		list[i].StopFinished = true
		o.persistStoppedPassthrough(ctx, nodeID, list)
	}
}

// nodeGuestStatuses lists a node's guests once and returns vmid→status maps
// for VMs and containers, so per-guest checks don't re-list the whole node.
func nodeGuestStatuses(ctx context.Context, client *proxmox.Client, nodeName string) (vmStatus, ctStatus map[int]string, err error) {
	vms, err := client.GetVMs(ctx, nodeName)
	if err != nil {
		return nil, nil, fmt.Errorf("list VMs: %w", err)
	}
	cts, err := client.GetContainers(ctx, nodeName)
	if err != nil {
		return nil, nil, fmt.Errorf("list containers: %w", err)
	}
	vmStatus = make(map[int]string, len(vms))
	for _, vm := range vms {
		vmStatus[vm.VMID] = vm.Status
	}
	ctStatus = make(map[int]string, len(cts))
	for _, ct := range cts {
		ctStatus[ct.VMID] = ct.Status
	}
	return vmStatus, ctStatus, nil
}

// restartStoppedPassthrough starts the passthrough guests recorded as shut
// down on a node, pruning the record as each is confirmed. Start failures
// are non-fatal: the guest stays recorded and is retried by the cleanup
// sweep after the job reaches a terminal state. Returns the guests still
// pending and "ok"/"interrupted" ("interrupted" = a shutdown cut a task wait
// short; callers should return and let the next leader resume).
//
// wait=true polls each start task to completion (the in-job restore path);
// wait=false issues starts and leaves confirmation to the next sweep pass so
// a sick cluster can't stall the tick.
//
// pruneRunning controls whether a guest observed already running is dropped
// from the record. The in-job restore path passes true — that node's drain
// is provably done. The cleanup sweep must pass false until the drain can't
// still be active: a cancelled drain keeps winding down its in-flight
// shutdown task after the job goes terminal, so an early "running"
// observation may be a guest our own drain is about to stop — pruning it
// then would leak the guest powered off with no record. A guest whose stop
// the record marks finished (StopFinished) is dropped once it runs whatever
// pruneRunning says: no stop of the drain's can turn it off any more, so a
// failed or cancelled job lets the next one start as soon as it runs again.
func (o *Orchestrator) restartStoppedPassthrough(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode, wait, pruneRunning bool) (pending []GuestSnapshot, result string) {
	list := o.stoppedPassthroughFor(node)
	if node.StoppedPassthroughJson == nil && len(list) > 0 {
		// Legacy row with derived work: materialize the record so future
		// passes and the cleanup sweep work from an explicit, prunable list.
		o.persistStoppedPassthrough(ctx, node.ID, list)
	}
	if len(list) == 0 {
		return nil, "ok"
	}

	vmStatus, ctStatus, listErr := nodeGuestStatuses(ctx, client, node.NodeName)
	if listErr != nil {
		// Can't observe the node — keep everything and retry later.
		o.logger.Warn("could not list guests for passthrough restart",
			"node", node.NodeName, "error", listErr)
		return list, "ok"
	}

	pending = []GuestSnapshot{}
	for i, guest := range list {
		var status string
		var found bool
		switch guest.Type {
		case "qemu":
			status, found = vmStatus[guest.VMID]
		case "lxc":
			status, found = ctStatus[guest.VMID]
		}
		if !found {
			continue // Gone from the node (deleted/moved) — nothing to undo.
		}
		// "stopped" needs a start; "paused" needs a resume, which the start
		// call also performs (a partial shutdown can leave a guest paused).
		if status != "stopped" && status != "paused" {
			if !pruneRunning && !guest.StopFinished {
				pending = append(pending, guest)
			}
			continue
		}

		o.logger.Info("starting passthrough guest after node update",
			"vmid", guest.VMID, "type", guest.Type, "name", guest.Name, "node", node.NodeName)
		var upid string
		var startErr error
		switch guest.Type {
		case "qemu":
			upid, startErr = client.StartVM(ctx, node.NodeName, guest.VMID)
		case "lxc":
			upid, startErr = client.StartCT(ctx, node.NodeName, guest.VMID)
		}
		if startErr != nil {
			o.logger.Warn("failed to start passthrough guest after update",
				"vmid", guest.VMID, "error", startErr)
			pending = append(pending, guest)
			continue
		}
		// Its audit row is the one below, which already carries the UPID.
		o.recordGuestTask(ctx, job, node.NodeName, guest, upid, "start", "", false)
		o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_passthrough_started",
			map[string]string{
				"vmid": fmt.Sprintf("%d", guest.VMID), "type": guest.Type,
				"name": guest.Name, "node": node.NodeName, "upid": upid,
			})
		if !wait {
			// Confirmation happens on the next sweep pass.
			pending = append(pending, guest)
			continue
		}

		taskStatus := o.waitForTask(ctx, client, node.NodeName, upid)
		if taskStatus == "completed" && proxmox.HAStateRequest(upid) {
			// An HA-managed guest's start task (hastart) only queues the start.
			taskStatus = o.waitForGuestState(ctx, client, node.NodeName, guest, "running")
		}
		if taskStatus == "interrupted" {
			pending = append(pending, guest)
			pending = append(pending, list[i+1:]...)
			o.dropStoppedPassthrough(ctx, node.ID, list, pending)
			return pending, "interrupted"
		}
		if taskStatus == "gone" {
			continue // Gone from the node while it started — nothing to undo.
		}
		if taskStatus != "completed" {
			o.logger.Warn("passthrough guest start failed", "vmid", guest.VMID, "status", taskStatus)
			pending = append(pending, guest)
			continue
		}
		o.logger.Info("passthrough guest started successfully", "vmid", guest.VMID, "name", guest.Name)
	}

	if len(pending) != len(list) {
		o.dropStoppedPassthrough(ctx, node.ID, list, pending)
	}
	return pending, "ok"
}

// dropStoppedPassthrough removes from a node's record the guests of list (the
// record as the caller read it) that it did not keep. It reads the record again
// first, and leaves an entry recorded or stopped again since: writing back what
// it read could erase a guest the drain has just recorded and is shutting down.
func (o *Orchestrator) dropStoppedPassthrough(ctx context.Context, nodeID uuid.UUID, list, kept []GuestSnapshot) {
	node, err := o.queries.GetRollingUpdateNode(ctx, nodeID)
	if err != nil {
		o.logger.Warn("could not re-read the stopped-passthrough record to prune it", "node_id", nodeID, "error", err)
		return
	}
	current := o.stoppedPassthroughFor(node)
	next := make([]GuestSnapshot, 0, len(current))
	for _, g := range current {
		if !slices.Contains(list, g) || slices.Contains(kept, g) {
			next = append(next, g)
		}
	}
	if len(next) != len(current) {
		o.persistStoppedPassthrough(ctx, nodeID, next)
	}
}

// verifyNodeDrained lists the node's current guests and returns the ones
// still running or paused. The drain loop only handles the snapshot taken at
// drain start; a guest that landed here since — a manual migration, an HA
// recovery after another node died — would be hard-stopped by the upcoming
// reboot. Templates never run and stopped guests survive a reboot untouched,
// so only running/paused guests count. Listing errors are retried a couple
// of times so a transient API blip doesn't degrade the safety check to
// advisory at the moment it matters (callers proceed with a warning only on
// persistent error).
func (o *Orchestrator) verifyNodeDrained(ctx context.Context, client *proxmox.Client, nodeName string) ([]string, error) {
	var lastErr error
	// Same budget as the HA listings, named rather than repeated: the two are
	// one policy — "a safety-critical listing should not be downgraded to
	// advisory by a single blip" — and two hardcoded copies is how they drift.
	for attempt := 0; attempt < listingRetryAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-o.shutdownCtx.Done():
				return nil, lastErr
			case <-time.After(listingRetryBackoff):
			}
		}
		var violations []string
		vms, err := client.GetVMs(ctx, nodeName)
		if err != nil {
			lastErr = fmt.Errorf("list VMs: %w", err)
			continue
		}
		for _, vm := range vms {
			if vm.Template == 1 {
				continue
			}
			if vm.Status == "running" || vm.Status == "paused" {
				violations = append(violations, fmt.Sprintf("qemu %d (%s)", vm.VMID, vm.Name))
			}
		}
		cts, err := client.GetContainers(ctx, nodeName)
		if err != nil {
			lastErr = fmt.Errorf("list containers: %w", err)
			continue
		}
		for _, ct := range cts {
			if ct.Status == "running" {
				violations = append(violations, fmt.Sprintf("lxc %d (%s)", ct.VMID, ct.Name))
			}
		}
		return violations, nil
	}
	return nil, lastErr
}

// formatGuestList joins guest descriptions for a failure reason, capped so a
// dense node can't blow up the message.
func formatGuestList(guests []string) string {
	const maxListed = 10
	if len(guests) <= maxListed {
		return strings.Join(guests, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(guests[:maxListed], ", "), len(guests)-maxListed)
}

// interrupted reports whether err is this process losing the job rather than
// the cluster failing it.
//
// Two different cancellations land here and neither is a node failure. A
// graceful shutdown cancels shutdownCtx; a lost leadership heartbeat cancels
// the tick ctx, which failNode's own shutdown guard cannot see. Both leave the
// node on its current step for the next leader to resume, and failing it
// instead would terminate a job that nothing is actually wrong with — which
// matters more now that a failed listing stops the drain rather than silently
// proceeding.
//
// Be precise about what the first half catches. api_client.go wraps a transport
// failure as fmt.Errorf("%w: %s", ErrConnectionFailed, err), so a cancellation
// that happened inside the HTTP call is flattened into text and errors.Is
// cannot see it — unlike the SSH path at the upgrade site, which wraps with %w
// and returns ctx.Err() directly. What reaches here as context.Canceled is what
// retryHAListing returns from its own ctx checks. That covers the handover
// window, and the second half still covers shutdown, but this is not a general
// "was anything cancelled" test.
func (o *Orchestrator) interrupted(err error) bool {
	return errors.Is(err, context.Canceled) || o.shutdownCtx.Err() != nil
}

func (o *Orchestrator) failNode(ctx context.Context, job db.RollingUpdateJob, node db.RollingUpdateNode, reason string) {
	// A graceful shutdown (SIGTERM) cancels in-flight Proxmox calls, and
	// those surface here as ordinary errors — but they aren't node failures.
	// Leave the node in its current step: every step has resume coverage
	// (drain/restore stall detectors, upgrade heartbeat, reboot poll), and a
	// genuine failure will re-occur and be recorded by the next leader.
	if o.shutdownCtx.Err() != nil {
		o.logger.Info("skipping node failure during shutdown; next leader will resume",
			"node", node.NodeName, "reason", reason)
		return
	}

	o.logger.Error("rolling update node failed", "node", node.NodeName, "reason", reason)
	dbCtx, cancel := cleanupCtxFor(ctx)
	defer cancel()
	rows, err := o.queries.FailRollingUpdateNode(dbCtx, db.FailRollingUpdateNodeParams{
		ID:            node.ID,
		FailureReason: reason,
	})
	if err == nil && rows == 0 {
		// The node reached a terminal step through another path (completed,
		// skipped) — a stale goroutine's failure must not take down the job.
		o.logger.Info("node already in a terminal step, not failing job",
			"node", node.NodeName, "reason", reason)
		return
	}
	o.publishEvent(dbCtx, job.ClusterID, job.ID, "node_failed")
	o.failJob(dbCtx, job, fmt.Sprintf("node %s failed: %s", node.NodeName, reason))
}

func (o *Orchestrator) failJob(ctx context.Context, job db.RollingUpdateJob, reason string) {
	o.logger.Error("rolling update job failed", "job_id", job.ID, "reason", reason)
	dbCtx, cancel := cleanupCtxFor(ctx)
	defer cancel()
	rows, err := o.queries.FailRollingUpdateJob(dbCtx, db.FailRollingUpdateJobParams{
		ID:            job.ID,
		FailureReason: reason,
	})
	if err == nil && rows == 0 {
		// Already terminal (e.g. cancelled concurrently) — don't emit a
		// second terminal event/notification. The release below still runs;
		// it's a no-op when the other path already released everything.
		o.logger.Info("job already terminal, skipping failure events", "job_id", job.ID)
	} else {
		o.publishEvent(dbCtx, job.ClusterID, job.ID, "failed")
		o.auditLog(dbCtx, job.ClusterID, job.ID, "rolling_update_failed", map[string]string{"reason": reason})
		o.sendJobNotification(dbCtx, job, "failed", fmt.Sprintf("Rolling update failed: %s", reason))
	}
	// Release everything the job held. This inline attempt is best-effort —
	// under SIGTERM the cleanup ctx gives it 5 seconds, and if the failure
	// cause is an unreachable cluster the Proxmox-side restores will fail
	// too. Whatever it can't release stays marked and the cleanup sweep
	// retries it until it's out.
	o.releaseJobState(dbCtx, job.ID, true)
}

// CleanupCancelledJob releases everything a cancelled job may still hold:
// the DRS pause, the native CRS pause, Ceph's noout, disabled HA rules, and passthrough
// guests the drain shut down. Cancelled jobs drop out of the running-jobs
// tick; this inline attempt covers the common case immediately and the
// cleanup sweep retries anything it couldn't release.
func (o *Orchestrator) CleanupCancelledJob(ctx context.Context, jobID uuid.UUID) {
	job, err := o.queries.GetRollingUpdateJob(ctx, jobID)
	if err != nil {
		o.logger.Warn("rolling: cancelled-job cleanup could not load job",
			"job_id", jobID, "error", err)
		return
	}
	o.releaseJobState(ctx, jobID, true)
	o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_cancel_cleanup", nil)
}

// cleanupCtxFor returns (ctx, no-op cancel) when ctx is still alive, or a
// fresh 5-second timeout context derived from Background when the parent
// is already cancelled. Use it for the DB / event writes that record a
// failure outcome — without it, a SIGTERM cancellation would leave the
// row in 'running' / 'migrating' status forever because the DB write
// silently no-ops on a cancelled context.
func cleanupCtxFor(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() == nil {
		return ctx, func() {}
	}
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// waitForGuestUnlocked polls the cluster until the guest's lock clears.
//
// HA-managed guests redirect the migrate call to the HA manager, which
// returns a fast "hamigrate" UPID that completes the moment the request is
// queued. The underlying qmigrate runs asynchronously and leaves the guest
// in lock=migrate state for the actual migration duration. Without this
// wait, the next orchestration step (next node's drain, restore, etc.)
// races the in-flight migration and fails with "VM is locked (migrate)".
//
// For non-HA guests the migration UPID itself tracks the work, so the
// post-task lock is normally clear on the first poll — making this safe
// to call unconditionally.
//
// Return values:
//   - "completed"   the guest is unlocked (or no longer visible)
//   - "timeout"     the 30-minute deadline elapsed while still locked
//   - "interrupted" the shutdown context was cancelled (graceful container
//     restart in Swarm/K8s). The lock may still be in place;
//     the next scheduler leader will resume polling via the
//     stall detector in advanceDraining / advanceRestoring.
//
// expectNode, when non-empty, additionally requires the guest to be observed
// at that node before returning "completed". This closes the HA
// hamigrate→async qmigrate gap where the lock isn't set yet at the first poll:
// pass the migration target so a node isn't declared settled while its
// migration is still pending. Pass "" to return as soon as the guest is
// unlocked on any node (e.g. a pre-migrate wait where the destination is
// whatever the caller is about to choose).
// taskWaitTimeout caps how long waitForTask / waitForGuestUnlocked poll a
// single Proxmox task or guest lock before giving up.
const taskWaitTimeout = 30 * time.Minute

// pruneRunningAfter is how long after a job's terminal transition the
// cleanup sweep may treat a running passthrough guest as "not ours to
// restart" and prune it from the record, when the record does not mark its
// stop finished (StopFinished prunes it at once). It must comfortably exceed
// taskWaitTimeout + haSettleTimeout: a cancelled drain goroutine can keep
// winding down its in-flight shutdown for up to one task wait and one HA
// settle after the job goes terminal (it sends no forced stop once the job is
// cancelled), and pruning during that window could drop a guest our own drain
// is about to stop — leaking it powered off with no record.
const pruneRunningAfter = 2 * taskWaitTimeout

// settleConfirmGrace bounds how long waitForGuestUnlocked waits for an
// expected migration to actually start (set its lock) when the guest is
// already unlocked but not yet at the expected target node. This bridges the
// HA hamigrate→async qmigrate gap: the migrate API call returns before the HA
// CRM sets lock=migrate, so a naive "first empty lock wins" check returns too
// early and the caller races the in-flight migration. If no lock appears
// within this window, the migration apparently isn't happening and we stop
// waiting rather than hang.
const settleConfirmGrace = 45 * time.Second

func (o *Orchestrator) waitForGuestUnlocked(_ context.Context, client *proxmox.Client, guestType string, vmid int, expectNode string) string {
	pollCtx, cancel := context.WithTimeout(o.shutdownCtx, taskWaitTimeout)
	defer cancel()

	ticker := time.NewTicker(o.every(3 * time.Second))
	defer ticker.Stop()

	matchesGuest := func(r proxmox.ClusterResource) bool {
		if r.VMID != vmid {
			return false
		}
		switch guestType {
		case "qemu":
			return r.Type == "qemu"
		case "lxc":
			return r.Type == "lxc"
		}
		return false
	}

	var lastLock string
	var sawLock bool
	var unlockedElsewhereSince time.Time
	for {
		select {
		case <-pollCtx.Done():
			// Discriminate: graceful shutdown (recoverable) vs real 30-min
			// deadline. shutdownCtx cancellation propagates into pollCtx,
			// so check it first.
			if o.shutdownCtx.Err() != nil {
				o.logger.Info("waitForGuestUnlocked interrupted by shutdown",
					"vmid", vmid, "type", guestType, "lock", lastLock)
				return "interrupted"
			}
			if lastLock == "" {
				return "completed"
			}
			o.logger.Warn("guest still locked at deadline",
				"vmid", vmid, "type", guestType, "lock", lastLock)
			return "timeout"
		case <-ticker.C:
			resources, err := client.GetClusterResources(pollCtx, "vm")
			if err != nil {
				continue
			}
			found := false
			var node string
			for _, r := range resources {
				if !matchesGuest(r) {
					continue
				}
				found = true
				lastLock = r.Lock
				node = r.Node
				break
			}
			if !found {
				// Guest is no longer visible (deleted/destroyed) — treat
				// as settled so we don't loop forever.
				return "completed"
			}
			if lastLock != "" {
				// A lock is held — a migration (or other task) is in flight.
				// Wait for it to clear; reset the no-lock grace window.
				sawLock = true
				unlockedElsewhereSince = time.Time{}
				continue
			}
			// Unlocked. If the caller doesn't care which node it lands on, or
			// it's already at the expected target, it's settled.
			if expectNode == "" || node == expectNode {
				return "completed"
			}
			// Unlocked but not yet at the expected target. If we already
			// observed the lock, the migration finished (the guest just ended
			// up somewhere else) — safe to proceed.
			if sawLock {
				return "completed"
			}
			// Never locked and not at the target yet: an HA migration may not
			// have started (hamigrate→qmigrate gap). Wait a bounded grace for
			// the lock to appear before giving up, so we neither race the
			// in-flight migration nor hang on one that never happens.
			if unlockedElsewhereSince.IsZero() {
				unlockedElsewhereSince = time.Now()
			} else if time.Since(unlockedElsewhereSince) > settleConfirmGrace {
				o.logger.Warn("guest unlocked but never reached expected node; proceeding",
					"vmid", vmid, "type", guestType, "expected_node", expectNode, "current_node", node)
				return "completed"
			}
		}
	}
}

// waitForTask polls a Proxmox task UPID until it reaches a terminal state.
//
// Return values:
//   - "completed"   the task finished with a successful exit status
//   - "failed"      the task finished with a non-OK exit status
//   - "timeout"     the 30-minute deadline elapsed before the task stopped
//   - "interrupted" the shutdown context was cancelled (graceful container
//     restart in Swarm/K8s) while the task was still running.
//     The task remains in flight on Proxmox; callers must NOT
//     mark the rolling-update node as failed — the next
//     scheduler leader will resume polling via the stall
//     detector in advanceDraining / advanceRestoring (which
//     re-checks guest state and re-attempts only what's still
//     pending).
func (o *Orchestrator) waitForTask(_ context.Context, client *proxmox.Client, node string, upid string) string {
	// Detach from the scheduler tick so a tick rollover doesn't abandon
	// in-flight Proxmox tasks, but root in shutdownCtx so SIGTERM cancels
	// the poll loop. The final-check block below uses context.Background()
	// on purpose so the outcome can still be recorded during graceful
	// shutdown instead of orphaning the task.
	pollCtx, cancel := context.WithTimeout(o.shutdownCtx, taskWaitTimeout)
	defer cancel()

	ticker := time.NewTicker(o.every(5 * time.Second))
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			// If shutdownCtx is cancelled, this is a graceful container
			// shutdown (Swarm reschedule / K8s rolling restart) — the task
			// on Proxmox is still progressing. Return "interrupted" so the
			// caller can exit cleanly without marking the node failed.
			// The next scheduler leader will resume via the stall detector.
			if o.shutdownCtx.Err() != nil {
				o.logger.Info("waitForTask interrupted by shutdown — task may still be running on Proxmox",
					"node", node, "upid", upid)
				return "interrupted"
			}
			// Real 30-minute deadline — try a final status read on a fresh
			// Background-derived ctx so the outcome can still be recorded.
			finalCtx, finalCancel := context.WithTimeout(context.Background(), 10*time.Second)
			ts, err := client.GetTaskStatus(finalCtx, node, upid)
			finalCancel()
			if err == nil && ts.Status == "stopped" {
				if proxmox.TaskSucceeded(ts.ExitStatus) {
					return "completed"
				}
				return "failed"
			}
			return "timeout"
		case <-ticker.C:
			ts, err := client.GetTaskStatus(pollCtx, node, upid)
			if err != nil {
				continue
			}
			if ts.Status == "stopped" {
				if proxmox.TaskSucceeded(ts.ExitStatus) {
					return "completed"
				}
				return "failed"
			}
		}
	}
}

// every is how often a wait polls: d, unless a test set pollEvery.
func (o *Orchestrator) every(d time.Duration) time.Duration {
	if o.pollEvery > 0 {
		return o.pollEvery
	}
	return d
}

// haSettleTimeout bounds how long waitForGuestState waits for a guest to reach
// the state a finished shutdown or start task asked for. For an HA-managed
// guest that task (hastop, hastart) only queues the request: HA acts on its
// next round, 10-20 s later, and gives a shutdown 60 s before forcing a VM off.
const haSettleTimeout = 5 * time.Minute

// waitForGuestState polls the guest on nodeName until its status is want, and
// looks once at the start, so a guest already there costs one listing. It
// returns "completed" when it is, "gone" when the guest is no longer on the
// node, "timeout" after haSettleTimeout and "interrupted" on shutdown.
func (o *Orchestrator) waitForGuestState(_ context.Context, client *proxmox.Client, nodeName string, guest GuestSnapshot, want string) string {
	bound := haSettleTimeout
	if o.settleWait > 0 {
		bound = o.settleWait
	}
	pollCtx, cancel := context.WithTimeout(o.shutdownCtx, bound)
	defer cancel()
	ticker := time.NewTicker(o.every(3 * time.Second))
	defer ticker.Stop()

	var last string
	for {
		status, found, err := o.guestStatusOnNode(pollCtx, client, nodeName, guest)
		switch {
		case err == nil && !found:
			return "gone"
		case err == nil && status == want:
			return "completed"
		case err == nil:
			last = status
		}
		select {
		case <-pollCtx.Done():
			if o.shutdownCtx.Err() != nil {
				return "interrupted"
			}
			o.logger.Warn("guest did not reach the state its task asked for",
				"vmid", guest.VMID, "type", guest.Type, "node", nodeName, "want", want, "status", last)
			return "timeout"
		case <-ticker.C:
		}
	}
}

// shutDownPassthrough is the drain's shutdown of a passthrough guest: recorded
// first, since a guest stopped with no record is never started again, and per
// guest, which keeps guests the drain never reached out of the record; then
// stopped (stopPassthroughGuest, whose halt and failure it returns); then marked
// in the record as stopped for good, so the release need not wait to drop it
// once it runs again (restartStoppedPassthrough).
func (o *Orchestrator) shutDownPassthrough(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode, guest GuestSnapshot) (halt bool, failure string) {
	if err := o.appendStoppedPassthrough(ctx, node.ID, guest); err != nil {
		return false, fmt.Sprintf("record passthrough shutdown of %s %d: %v", guest.Type, guest.VMID, err)
	}
	if halt, failure = o.stopPassthroughGuest(ctx, client, job, node.NodeName, guest); halt || failure != "" {
		return halt, failure
	}
	o.finishStoppedPassthrough(ctx, node.ID, guest)
	return false, ""
}

// stopPassthroughGuest shuts a passthrough guest down where it is, forcing it
// off when the shutdown does not stop it, and returns once it no longer runs
// there. halt means the drain must return now (the engine is shutting down, or
// the job was paused or cancelled; it logs which); failure, when set, is the
// reason to fail the node with.
//
// After an HA-managed guest's shutdown it waits for the guest, not the task:
// that task is an hastop, which only queues the request, and taking its end for
// the shutdown failed the drain's own empty-node check with the guest still up.
// Any other completed task is taken at its word, as it always was.
func (o *Orchestrator) stopPassthroughGuest(ctx context.Context, client *proxmox.Client, job db.RollingUpdateJob, nodeName string, guest GuestSnapshot) (halt bool, failure string) {
	interrupted := func() (bool, string) {
		o.logger.Info("drain interrupted by shutdown while stopping a passthrough guest; next leader will resume",
			"node", nodeName, "vmid", guest.VMID)
		return true, ""
	}
	for _, verb := range []string{"shutdown", "stop"} {
		var upid string
		var err error
		switch {
		case guest.Type == "qemu" && verb == "shutdown":
			upid, err = client.ShutdownVM(ctx, nodeName, guest.VMID)
		case guest.Type == "qemu":
			upid, err = client.StopVM(ctx, nodeName, guest.VMID)
		case verb == "shutdown":
			upid, err = client.ShutdownCT(ctx, nodeName, guest.VMID)
		default:
			upid, err = client.StopCT(ctx, nodeName, guest.VMID)
		}
		if err != nil {
			label := map[string]string{"shutdown": "shutdown", "stop": "force stop"}[verb]
			return false, fmt.Sprintf("%s passthrough %s %d: %v", label, guest.Type, guest.VMID, err)
		}
		o.recordGuestTask(ctx, job, nodeName, guest, upid, verb, "", true)

		status := o.waitForTask(ctx, client, nodeName, upid)
		switch {
		case status == "interrupted":
			return interrupted()
		case status == "completed" && proxmox.HAStateRequest(upid):
			status = o.waitForGuestState(ctx, client, nodeName, guest, "stopped")
		case status != "completed":
			// A failed task can still have stopped the guest: look once.
			if now, found, lerr := o.guestStatusOnNode(ctx, client, nodeName, guest); lerr == nil && (!found || now == "stopped") {
				status = "completed"
			}
		}
		switch status {
		case "interrupted":
			return interrupted()
		case "completed", "gone":
			return false, ""
		}
		if verb == "shutdown" {
			if o.isJobCancelled(ctx, job.ID) {
				o.logger.Info("job paused or cancelled, not forcing the passthrough guest off",
					"node", nodeName, "vmid", guest.VMID)
				return true, ""
			}
			o.logger.Warn("graceful shutdown failed, force stopping passthrough guest",
				"vmid", guest.VMID, "status", status)
		}
	}
	return false, fmt.Sprintf("passthrough %s %d still runs after a shutdown and a forced stop", guest.Type, guest.VMID)
}

// migrateMaxAttempts bounds how many times a drain migration is retried when
// it hits a transient "VM is locked (migrate)" error. A guest can be briefly
// locked by an HA-managed migration that's still settling when the drain
// reaches it; between attempts we wait for that lock to clear.
const migrateMaxAttempts = 3

// migrateWithRetry issues a guest migration and retries on a transient lock
// error, waiting for the lock to clear between attempts. Non-lock errors and
// the final attempt's error are returned unchanged so the caller's normal
// failure handling runs. A shutdown, or a lock that never clears within the
// wait deadline, also returns the last error (on shutdown the next scheduler
// leader resumes the drain via the stall detector). On success it returns the
// migration task UPID.
func (o *Orchestrator) migrateWithRetry(ctx context.Context, client *proxmox.Client, sourceNode string, guest GuestSnapshot, params proxmox.MigrateParams) (string, error) {
	var lastErr error
	for attempt := 1; attempt <= migrateMaxAttempts; attempt++ {
		var upid string
		var err error
		switch guest.Type {
		case "qemu":
			upid, err = client.MigrateVM(ctx, sourceNode, guest.VMID, params)
		case "lxc":
			upid, err = client.MigrateCT(ctx, sourceNode, guest.VMID, params)
		default:
			return "", fmt.Errorf("unsupported guest type %q", guest.Type)
		}
		if err == nil {
			return upid, nil
		}
		lastErr = err
		if !proxmox.IsLockedError(err) || attempt == migrateMaxAttempts {
			return "", err
		}
		o.logger.Warn("migrate hit transient lock, waiting for unlock before retry",
			"vmid", guest.VMID, "type", guest.Type, "from", sourceNode,
			"attempt", attempt, "max", migrateMaxAttempts, "error", err)
		// Only retry once the lock has actually cleared. A "timeout" (still
		// locked at the 30-min deadline) or "interrupted" (shutdown) means a
		// retry would just block again — surface the lock error instead so the
		// node fails promptly rather than after another full wait.
		if status := o.waitForGuestUnlocked(ctx, client, guest.Type, guest.VMID, ""); status != "completed" {
			return "", lastErr
		}
	}
	return "", lastErr
}

func (o *Orchestrator) createClient(ctx context.Context, clusterID uuid.UUID) (*proxmox.Client, error) {
	// The cache covers the primary-URL happy path. If it returns
	// successfully and a quick connectivity probe succeeds, we keep the
	// cached instance; otherwise we fall through to the failover-URL
	// loop below, which builds throwaway clients pointed at alternate
	// node addresses (those clients are not cached because they're
	// keyed by node-address, not cluster).
	if o.cache != nil {
		if client, err := o.cache.Get(ctx, clusterID); err == nil {
			if _, testErr := client.GetNodes(ctx); testErr == nil {
				return client, nil
			}
			o.logger.Warn("rolling: cached primary URL unreachable, trying failover nodes",
				"cluster_id", clusterID)
		} else {
			o.logger.Warn("rolling: proxmox cache get failed, building per-call",
				"cluster_id", clusterID, "error", err)
		}
	}

	cluster, err := o.queries.GetCluster(ctx, clusterID)
	if err != nil {
		return nil, fmt.Errorf("get cluster %s: %w", clusterID, err)
	}

	tokenSecret, err := crypto.Decrypt(cluster.TokenSecretEncrypted, o.encryptionKey)
	if err != nil {
		return nil, fmt.Errorf("token not decrypted: %w", err)
	}

	// Try the primary URL first.
	client, err := proxmox.NewClient(proxmox.ClientConfig{
		BaseURL:        cluster.ApiUrl,
		TokenID:        cluster.TokenID,
		TokenSecret:    tokenSecret,
		TLSFingerprint: cluster.TlsFingerprint,
		Timeout:        60 * time.Second,
	})
	if err == nil {
		// Quick connectivity check.
		_, testErr := client.GetNodes(ctx)
		if testErr == nil {
			return client, nil
		}
		// Only a connectivity failure warrants failover — an auth/permission
		// error would hit every member identically (same token), so return the
		// primary client and let the caller surface it.
		if !errors.Is(testErr, proxmox.ErrConnectionFailed) {
			return client, nil
		}
		o.logger.Warn("primary API URL unreachable, trying failover nodes",
			"cluster_id", clusterID, "url", cluster.ApiUrl, "error", testErr)
	}

	// Failover: try other node endpoints. Each cluster member presents its own
	// certificate, so every alternate is pinned to that node's own fingerprint
	// rather than the cluster's primary one (which only matches the api_url
	// node and would fail TLS verification everywhere else).
	endpoints, _ := o.queries.ListNodeEndpoints(ctx, clusterID)
	for _, t := range failoverTargets(cluster, tokenSecret, endpoints) {
		failClient, failErr := proxmox.NewClient(t.config)
		if failErr != nil {
			continue
		}
		if _, testErr := failClient.GetNodes(ctx); testErr == nil {
			o.logger.Info("failover to alternate node succeeded",
				"cluster_id", clusterID, "node", t.name, "url", t.config.BaseURL)
			return failClient, nil
		}
	}

	// If we got a client from primary but connectivity failed, return it anyway
	// (caller will get errors on actual operations).
	if client != nil {
		return client, nil
	}
	return nil, fmt.Errorf("create client: %w", err)
}

// buildFailoverClients returns clients pointing at all known cluster
// endpoints other than the primary. Used by callWithRetryFailover when the
// primary client's host has gone unreachable mid-tick.
func (o *Orchestrator) buildFailoverClients(ctx context.Context, clusterID uuid.UUID) []*proxmox.Client {
	cluster, err := o.queries.GetCluster(ctx, clusterID)
	if err != nil {
		return nil
	}
	tokenSecret, err := crypto.Decrypt(cluster.TokenSecretEncrypted, o.encryptionKey)
	if err != nil {
		return nil
	}
	endpoints, _ := o.queries.ListNodeEndpoints(ctx, clusterID)
	var clients []*proxmox.Client
	for _, t := range failoverTargets(cluster, tokenSecret, endpoints) {
		c, cerr := proxmox.NewClient(t.config)
		if cerr != nil {
			continue
		}
		clients = append(clients, c)
	}
	return clients
}

// failoverTarget is an alternate cluster endpoint to try when the primary
// api_url node is unreachable, paired with the node name for logging.
//
// config holds the cluster's decrypted token secret. Log or format `t.config`
// and the secret is redacted — proxmox.ClientConfig carries String, GoString,
// LogValue and MarshalJSON for exactly that. Log or format the whole
// failoverTarget and it is NOT: `config` is unexported, so fmt cannot call a
// method through it (reflect.Value.CanInterface is false) and %v/%+v/%#v of
// this struct print the raw fields, secret included. Exporting the field would
// close that, and is deliberately not done — nothing outside this package
// needs it, and an exported credential field is the larger hazard. Holding the
// config by POINTER would close it too, since fmt prints a pointer below the
// top level as its address rather than rendering the pointee, and that is not
// done either: the config is a small value built per target and handed to
// NewClient by value, so a pointer buys aliasing and an indirection for
// nothing. Name the pieces instead, as the failover log line in createClient
// above does with t.name and t.config.BaseURL.
type failoverTarget struct {
	name   string
	config proxmox.ClientConfig
}

// failoverTargets builds the client configs for every known cluster member
// other than the primary api_url node. Each config reuses the primary's scheme
// and port but is pinned to that node's own TLS fingerprint, since cluster
// members present distinct certificates. Nodes with no recorded address or
// fingerprint, and the primary endpoint itself, are skipped — a missing
// fingerprint would otherwise downgrade TLS to system-CA verification.
func failoverTargets(cluster db.Cluster, tokenSecret string, endpoints []db.ListNodeEndpointsRow) []failoverTarget {
	primaryHost := proxmox.APIURLHost(cluster.ApiUrl)
	var targets []failoverTarget
	for _, ep := range endpoints {
		if ep.Address == "" || ep.Address == primaryHost || ep.SslFingerprint == "" {
			continue
		}
		targets = append(targets, failoverTarget{
			name: ep.Name,
			config: proxmox.ClientConfig{
				BaseURL:        proxmox.FailoverBaseURL(cluster.ApiUrl, ep.Address),
				TokenID:        cluster.TokenID,
				TokenSecret:    tokenSecret,
				TLSFingerprint: ep.SslFingerprint,
				Timeout:        60 * time.Second,
			},
		})
	}
	return targets
}

// callWithRetryFailover invokes fn against the primary client. On
// proxmox.ErrConnectionFailed it retries with brief backoff, then iterates
// fallback endpoints. Non-connection errors are returned immediately. This
// covers two cases the per-tick createClient failover misses: transient
// blips on the primary, and the primary going offline mid-tick.
func (o *Orchestrator) callWithRetryFailover(
	ctx context.Context,
	clusterID uuid.UUID,
	primary *proxmox.Client,
	fn func(*proxmox.Client) error,
) error {
	backoffs := []time.Duration{0, 2 * time.Second, 5 * time.Second}
	var err error
	for _, delay := range backoffs {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		err = fn(primary)
		if err == nil {
			return nil
		}
		if !errors.Is(err, proxmox.ErrConnectionFailed) {
			return err
		}
	}

	for _, fb := range o.buildFailoverClients(ctx, clusterID) {
		fbErr := fn(fb)
		if fbErr == nil {
			o.logger.Warn("primary endpoint failed mid-call, succeeded via failover",
				"cluster_id", clusterID)
			return nil
		}
		if !errors.Is(fbErr, proxmox.ErrConnectionFailed) {
			return fbErr
		}
	}
	return err
}

func (o *Orchestrator) publishEvent(ctx context.Context, clusterID uuid.UUID, jobID uuid.UUID, action string) {
	if o.eventPub != nil {
		o.eventPub.ClusterEvent(ctx, clusterID.String(), events.KindRollingUpdate, "rolling_update", jobID.String(), action)
	}
}

// recordGuestTask records a guest task the engine started the way the DRS
// executor and the scheduler record theirs: a task_history row, running, for
// the collector's reconciler to finish, then an audit row on the job carrying
// the UPID, then task_created. Without the row the collector later ingests the
// task as Proxmox's own. A failed insert skips the rest, as trackTask does in
// the scheduler, so the collector still ingests the task. audit is false where
// the caller files its own audit row with the UPID.
func (o *Orchestrator) recordGuestTask(ctx context.Context, job db.RollingUpdateJob, node string, guest GuestSnapshot, upid, verb, target string, audit bool) {
	if upid == "" {
		return
	}
	ctx, cancel := cleanupCtxFor(ctx)
	defer cancel()
	description := fmt.Sprintf("Rolling update: %s %s %d on %s", verb, guest.Type, guest.VMID, node)
	if target != "" {
		description += " to " + target
	}
	if _, err := o.queries.InsertTaskHistory(ctx, db.InsertTaskHistoryParams{
		ClusterID:   job.ClusterID,
		UserID:      auth.SystemUserID,
		Upid:        upid,
		Description: description,
		Status:      "running",
		Node:        node,
		TaskType:    "rolling_" + verb,
	}); err != nil {
		o.logger.Warn("failed to insert task history for a rolling-update guest task",
			"job_id", job.ID, "upid", upid, "error", err)
		return
	}
	if audit {
		details := map[string]string{
			"vmid": strconv.Itoa(guest.VMID), "type": guest.Type, "name": guest.Name, "node": node, "upid": upid,
		}
		if target != "" {
			details["target"] = target
		}
		o.auditLog(ctx, job.ClusterID, job.ID, "rolling_update_guest_"+verb, details)
	}
	if o.eventPub != nil {
		o.eventPub.ClusterEvent(ctx, job.ClusterID.String(), events.KindTaskCreated, "task", upid, "rolling_"+verb)
	}
}

func (o *Orchestrator) auditLog(ctx context.Context, clusterID uuid.UUID, jobID uuid.UUID, action string, extra interface{}) {
	var details json.RawMessage
	if extra != nil {
		details, _ = json.Marshal(extra)
	} else {
		details = json.RawMessage(`{}`)
	}

	err := auditlog.Write(ctx, o.queries, o.eventPub, db.InsertAuditLogParams{
		ClusterID:    pgtype.UUID{Bytes: clusterID, Valid: true},
		UserID:       pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: "rolling_update",
		ResourceID:   jobID.String(),
		Action:       action,
		Details:      details,
	})
	if err != nil {
		o.logger.Warn("failed to insert rolling update audit log", "action", action, "error", err)
	}
}

// auditObject files a row for an object the engine changed — an HA rule, the
// cluster options, DRS, a node it rebooted — under the object's own key, the one the
// HTTP handlers file the same change under, beside the job's rolling_update
// row. The object's History reads its rows by that key. The actor is the system
// user, as for auditLog; "by" and job_id say whose doing it was.
func (o *Orchestrator) auditObject(ctx context.Context, clusterID, jobID uuid.UUID, resourceType, resourceID, action string, extra map[string]any) {
	details := map[string]any{"by": "rolling_update", "job_id": jobID.String()}
	for k, v := range extra {
		details[k] = v
	}
	raw, _ := json.Marshal(details)
	err := auditlog.Write(ctx, o.queries, o.eventPub, db.InsertAuditLogParams{
		ClusterID:    pgtype.UUID{Bytes: clusterID, Valid: true},
		UserID:       pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Action:       action,
		Details:      raw,
	})
	if err != nil {
		o.logger.Warn("failed to insert rolling update object audit log",
			"resource_type", resourceType, "action", action, "error", err)
	}
}
