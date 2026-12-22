package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// portalClockSkew is the margin the hook gives for a Proxmox node's clock differing from Nexara's:
// it leans toward ending a handover after a destroy and toward review after a restore.
const portalClockSkew = 2 * time.Minute

// portalHookTypes are the worker types the hook acts on.
var portalHookTypes = map[string]bool{
	"qmdestroy": true, "vzdestroy": true, "qmrestore": true, "vzrestore": true, "qmtemplate": true, "vztemplate": true,
}

// errPortalHook marks a failed hook, which ingest answers by holding its watermark back.
var errPortalHook = errors.New("portal hook failed")

// portalGuestTaskFinished keeps the portal's record of a guest true to what a finished task did
// to it, whoever started the task (Nexara's own destroy, an import's cancel with delete_vm, a
// force restore, or Proxmox's GUI): a completed destroy, or conversion to a template (which cannot
// be handed over), ends the handover of that VMID when it started after the handover, and a completed restore puts a record handed over before it ended
// in review until staff confirm it (an unknown end counts as now; a confirmation after the end
// stands). A restore Nexara dispatched for the portal (its UPID on an open portal_restores row of the
// record) records its end, whatever its status, on that row instead, and is not reviewed. Both fail closed: PVE 9.3 keeps the target's uid on an in-place restore, so this hook
// is the only safeguard. It runs on q, the transaction of the task_history write it follows, so
// the two commit or roll back together: an error returned here undoes the write; reconcile finds the
// row still running and ingest holds its watermark back, so the next pass retries. The returned func announces the audit entry after the commit.
func (s *Syncer) portalGuestTaskFinished(ctx context.Context, q SyncQueries, cluster db.Cluster, upid, status string, finishedAt time.Time, endKnown bool) (announce func(), err error) {
	announce = func() {}
	taskType, id, ok := upidTypeAndID(upid)
	if !ok || !portalHookTypes[taskType] {
		return announce, nil
	}
	vmid, err := strconv.ParseInt(id, 10, 32)
	if (taskType == "qmrestore" || taskType == "vzrestore") && err == nil && vmid > 0 {
		// A restore Nexara dispatched for the portal (its UPID is on an open restore row of the
		// guest's active record) records its end there, whatever its status, and skips the review
		// below: its checks proved the backup is the machine's own (plan §8.9). Any other restore
		// finds no row and takes today's path.
		if !endKnown {
			finishedAt = time.Now()
		}
		row, rerr := q.RecordPortalRestoreTaskEnd(ctx, db.RecordPortalRestoreTaskEndParams{
			ClusterID: cluster.ID, Vmid: int32(vmid), Upid: upid, EndedAt: finishedAt, TaskStatus: status}) //nolint:gosec // parsed as int32
		switch {
		case rerr == nil && row.Outcome != "finalize_failed" && row.Outcome != "failed_unknown":
			s.logger.Debug("task: a portal restore ended, recorded on its row", "cluster_id", cluster.ID, "vmid", vmid, "status", status)
			return announce, nil
		case rerr == nil:
			// The guest did not keep its identity: today's path, review.
		case !errors.Is(rerr, pgx.ErrNoRows):
			return announce, fmt.Errorf("%w: record the end of the portal restore of vmid %d: %w", errPortalHook, vmid, rerr)
		}
	}
	if status != "completed" {
		s.logger.Debug("task: a portal-relevant task did not complete, the portal record is unchanged",
			"cluster_id", cluster.ID, "upid", upid, "status", status)
		return announce, nil
	}
	if err != nil || vmid <= 0 {
		s.logger.Warn("task: a finished destroy or restore names no usable VMID, the portal record is unchanged",
			"cluster_id", cluster.ID, "upid", upid)
		return announce, nil
	}
	if !endKnown {
		finishedAt = time.Now()
	}
	startedAt, ok := upidStartTime(upid)
	if !ok {
		startedAt = finishedAt // no start time: the latest it could be
		s.logger.Warn("task: a finished destroy or restore has no start time in its UPID, taking its end",
			"cluster_id", cluster.ID, "upid", upid)
	}
	var (
		machines []uuid.UUID
		action   string
		reason   string
	)
	if taskType != "qmrestore" && taskType != "vzrestore" {
		var machine uuid.UUID
		machine, err = q.DetachPortalMachineOfDestroyedGuest(ctx, db.DetachPortalMachineOfDestroyedGuestParams{
			ClusterID: cluster.ID, Vmid: int32(vmid), StartedAt: startedAt.Add(portalClockSkew)}) //nolint:gosec // parsed as int32
		if err == nil {
			machines = []uuid.UUID{machine}
		}
		action, reason = "portal_machine_detached", "destroyed"
		if strings.HasSuffix(taskType, "template") {
			reason = "template"
		}
	} else {
		// Two records at once while one is on its way to this place.
		machines, err = q.MarkPortalMachineRestored(ctx, db.MarkPortalMachineRestoredParams{
			ClusterID: cluster.ID, Vmid: int32(vmid), FinishedAt: finishedAt.Add(portalClockSkew)}) //nolint:gosec // parsed as int32
		action, reason = "portal_machine_review_needed", "restored"
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return announce, fmt.Errorf("%w: update the portal record of vmid %d after %s: %w", errPortalHook, vmid, taskType, err)
	}
	if len(machines) == 0 {
		s.logger.Debug("task: no portal record is affected by a finished destroy or restore",
			"cluster_id", cluster.ID, "vmid", vmid, "task_type", taskType)
		return announce, nil
	}
	details, _ := json.Marshal(map[string]any{"vmid": vmid, "reason": reason, "task_type": taskType})
	announces := []func(){announce}
	for _, machine := range machines {
		next, err := audit.WriteDeferred(ctx, q, s.eventPub, db.InsertAuditLogParams{
			ClusterID: pgtype.UUID{Bytes: cluster.ID, Valid: true}, UserID: pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
			ResourceType: "portal_machine", ResourceID: machine.String(), Action: action, Details: details,
		})
		if err != nil {
			return func() {}, fmt.Errorf("%w: audit the portal record change of vmid %d: %w", errPortalHook, vmid, err)
		}
		announces = append(announces, next)
	}
	return func() {
		for _, a := range announces {
			a()
		}
	}, nil
}

// txBeginner is the pool's Begin.
type txBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// SetTransactions makes the collector's task writes that a portal hook follows run in a
// transaction on pool, with q's statements. Unset, they run on the plain queries.
func (s *Syncer) SetTransactions(pool txBeginner, q *db.Queries) {
	s.txRunner = func(ctx context.Context, fn func(SyncQueries) error) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin: %w", err)
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // a no-op once committed
		if err := fn(q.WithTx(tx)); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit: %w", err)
		}
		return nil
	}
}

// inTx runs fn in one transaction (SetTransactions), or on the plain queries when none is set.
func (s *Syncer) inTx(ctx context.Context, fn func(SyncQueries) error) error {
	if s.txRunner == nil {
		return fn(s.queries)
	}
	return s.txRunner(ctx, fn)
}

// upidStartTime is the start time a UPID carries (field 5, hex seconds).
func upidStartTime(upid string) (time.Time, bool) {
	parts := strings.Split(upid, ":")
	if len(parts) < 8 || parts[0] != "UPID" {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(parts[4], 16, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}
