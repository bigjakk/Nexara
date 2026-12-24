// Package portalrestore finishes the portal's own-backup restores (PORTAL-BACKUP-RESTORE-PLAN.md
// §8.4): a leader-only loop that takes each restore whose task has ended through finalizing to its
// outcome, puts back what Proxmox's restore overwrote of the provider's (description, tags,
// firewall), and flags a machine for staff when it cannot.
package portalrestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The restore states and outcomes, as migrations 000184 and 000190 spell them.
const (
	stateChecking    = "checking"
	stateDispatching = "dispatching"
	stateRunning     = "running"
	stateFinalizing  = "finalizing"
	stateDone        = "done"
	stateFailed      = "failed"

	OutcomeRestored       = "restored"
	OutcomeUnchanged      = "failed_unchanged"
	OutcomeEmpty          = "failed_empty"
	OutcomeLocked         = "failed_locked"
	OutcomeGone           = "failed_gone" // a container: Proxmox removed it, its VMID is free
	OutcomeUnknown        = "failed_unknown"
	OutcomeFinalizeFailed = "finalize_failed"
)

const (
	// dispatchLostAfter is how long a row may sit in dispatching with no UPID before the call is
	// taken as lost (plan §8.3 step 10).
	dispatchLostAfter = 10 * time.Minute
	// staleRunningAfter is when the engine asks Proxmox about a running row the collector's hook
	// has not seen end.
	staleRunningAfter = 15 * time.Minute
	// finalizeDeadline bounds the retries of a step that keeps failing (plan §8.4 step 4).
	finalizeDeadline = 15 * time.Minute
	// staleClaimAfter is when a 'checking' row no request can still be working on is swept.
	staleClaimAfter = 10 * time.Minute
	// pollEvery spaces the engine's reads of one row's task status.
	pollEvery = 30 * time.Second
	// stepTimeout bounds one Proxmox call of a pass.
	stepTimeout = 30 * time.Second
	// rowBudget bounds one row's whole pass.
	rowBudget = 3 * time.Minute

	backoffFirst = 5 * time.Second
	backoffMax   = time.Minute
)

// Queries is the engine's slice of the database.
type Queries interface {
	ListOpenPortalRestores(ctx context.Context) ([]db.ListOpenPortalRestoresRow, error)
	AdvancePortalRestore(ctx context.Context, arg db.AdvancePortalRestoreParams) (uuid.UUID, error)
	SettlePortalRestore(ctx context.Context, arg db.SettlePortalRestoreParams) (uuid.UUID, error)
	SettlePortalRestoreFlagged(ctx context.Context, arg db.SettlePortalRestoreFlaggedParams) (uuid.UUID, error)
	DeleteStalePortalRestoreClaim(ctx context.Context, arg db.DeleteStalePortalRestoreClaimParams) (int64, error)
	RecordPortalRestoreTaskEndByID(ctx context.Context, arg db.RecordPortalRestoreTaskEndByIDParams) (uuid.UUID, error)
	CountGuestFirewallChangesSince(ctx context.Context, arg db.CountGuestFirewallChangesSinceParams) (int64, error)
	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	GetNode(ctx context.Context, id uuid.UUID) (db.Node, error)
	InsertAuditLog(ctx context.Context, arg db.InsertAuditLogParams) error
}

// Client is what the engine uses of the Proxmox client.
type Client interface {
	FirewallClient
	GetTaskStatus(ctx context.Context, node, upid string) (*proxmox.TaskStatus, error)
	GetVMConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	GetCTConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	SetVMConfig(ctx context.Context, node string, vmid int, fields map[string]string) error
	SetContainerConfig(ctx context.Context, node string, vmid int, fields map[string]string) error
	GetClusterResources(ctx context.Context, resourceType string) ([]proxmox.ClusterResource, error)
}

// ClientFor builds the cluster's client.
type ClientFor func(ctx context.Context, clusterID uuid.UUID) (Client, error)

// Engine is the finalize loop. Its pass is idempotent: every step is a compare-and-set on the
// row's state or a write that reads before it writes, so a replica, a restart or a repeated pass
// repeats nothing.
type Engine struct {
	q      Queries
	client ClientFor
	pub    audit.Publisher
	logger *slog.Logger
	now    func() time.Time

	mu     sync.Mutex
	failed map[uuid.UUID]int       // consecutive failed passes of a row, for its backoff
	notBef map[uuid.UUID]time.Time // the earliest next attempt of a row (backoff, poll spacing)
}

// New creates the engine. pub may be nil.
func New(q Queries, client ClientFor, pub audit.Publisher, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{q: q, client: client, pub: pub, logger: logger, now: time.Now,
		failed: map[uuid.UUID]int{}, notBef: map[uuid.UUID]time.Time{}}
}

// Run is one pass over every open restore. Clusters are handled side by side, a cluster's rows one
// after another, so one that stops answering holds back no other.
func (e *Engine) Run(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			e.logger.Error("portal restore engine panicked", "panic", r)
		}
	}()
	rows, err := e.q.ListOpenPortalRestores(ctx)
	if err != nil {
		e.logger.Error("portal restore engine: listing the open restores failed", "error", err)
		return
	}
	byCluster := map[uuid.UUID][]db.ListOpenPortalRestoresRow{}
	for _, r := range rows {
		byCluster[r.ClusterID] = append(byCluster[r.ClusterID], r)
	}
	var wg sync.WaitGroup
	for _, rs := range byCluster {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					e.logger.Error("portal restore engine panicked on a cluster", "panic", r)
				}
			}()
			for _, r := range rs {
				rowCtx, cancel := context.WithTimeout(ctx, rowBudget)
				e.handle(rowCtx, r)
				cancel()
			}
		}()
	}
	wg.Wait()
}

// waiting reports whether the row's backoff or poll spacing has not run out yet.
func (e *Engine) waiting(id uuid.UUID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now().Before(e.notBef[id])
}

// holdPoll spaces the next read of the row's task status.
func (e *Engine) holdPoll(id uuid.UUID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.notBef[id] = e.now().Add(pollEvery)
}

// backoff counts a failed pass of the row and holds it off for longer each time.
func (e *Engine) backoff(id uuid.UUID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := e.failed[id]
	e.failed[id] = n + 1
	d := backoffFirst << min(n, 4)
	e.notBef[id] = e.now().Add(min(d, backoffMax))
}

func (e *Engine) forget(id uuid.UUID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.failed, id)
	delete(e.notBef, id)
}

func (e *Engine) handle(ctx context.Context, r db.ListOpenPortalRestoresRow) {
	if e.waiting(r.ID) {
		return
	}
	now := e.now()
	switch r.State {
	case stateChecking:
		if n, err := e.q.DeleteStalePortalRestoreClaim(ctx, db.DeleteStalePortalRestoreClaimParams{ID: r.ID, Before: now.Add(-staleClaimAfter)}); err != nil {
			e.logger.Warn("portal restore engine: sweeping a stale claim failed", "restore_id", r.ID, "error", err)
		} else if n > 0 {
			e.logger.Info("portal restore engine: swept a claim no request was working on", "restore_id", r.ID)
		}
	case stateDispatching:
		// Never adopts a task: a later completed restore of the VMID takes today's path, review.
		if r.Upid == "" && now.Sub(r.UpdatedAt) > dispatchLostAfter {
			e.settle(ctx, r, stateDispatching, stateFailed, OutcomeUnknown, true, false, map[string]any{"reason": "dispatch_lost"})
		}
	case stateRunning:
		if !r.TaskEndedAt.Valid {
			status, ok := e.pollEnd(ctx, r)
			if !ok {
				return
			}
			r.TaskStatus, r.TaskEndedAt = status, pgtype.Timestamptz{Time: now, Valid: true}
		}
		if _, err := e.q.AdvancePortalRestore(ctx, db.AdvancePortalRestoreParams{ID: r.ID, FromState: stateRunning, ToState: stateFinalizing}); err != nil {
			if !errors.Is(err, pgx.ErrNoRows) { // another replica moved it
				e.logger.Warn("portal restore engine: moving a restore to finalizing failed", "restore_id", r.ID, "error", err)
			}
			return
		}
		r.State, r.UpdatedAt = stateFinalizing, now // the finalizing deadline runs from here
		e.finalize(ctx, r)
	case stateFinalizing:
		e.finalize(ctx, r)
	}
}

// pollEnd asks Proxmox for the status of a running row's task when the collector's hook has not
// recorded its end: a row 15 minutes old, or one whose record was detached (the hook skips
// those). It records the end and reports true once the task has stopped.
func (e *Engine) pollEnd(ctx context.Context, r db.ListOpenPortalRestoresRow) (status string, ended bool) {
	if !r.DetachedAt.Valid && e.now().Sub(r.CreatedAt) < staleRunningAfter {
		return "", false
	}
	if r.Upid == "" {
		return "", false
	}
	c, err := e.client(ctx, r.ClusterID)
	if err != nil {
		e.logger.Warn("portal restore engine: no client to poll a restore's task", "restore_id", r.ID, "error", err)
		e.holdPoll(r.ID)
		return "", false
	}
	// The task lives on the node that ran it, whichever node the guest is on now.
	node, err := proxmox.TaskNode(r.Upid)
	if err != nil {
		e.logger.Warn("portal restore engine: a restore's UPID names no node", "restore_id", r.ID, "error", err)
		e.holdPoll(r.ID)
		return "", false
	}
	callCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	st, err := c.GetTaskStatus(callCtx, node, r.Upid)
	cancel()
	if err != nil {
		e.logger.Warn("portal restore engine: reading a restore's task status failed", "restore_id", r.ID, "error", err)
		e.holdPoll(r.ID)
		return "", false
	}
	if st.Status != "stopped" {
		e.holdPoll(r.ID)
		return "", false
	}
	status = "failed"
	if proxmox.TaskSucceeded(st.ExitStatus) {
		status = "completed"
	}
	if _, err := e.q.RecordPortalRestoreTaskEndByID(ctx, db.RecordPortalRestoreTaskEndByIDParams{ID: r.ID, EndedAt: e.now(), TaskStatus: status}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		e.logger.Warn("portal restore engine: recording a polled task end failed", "restore_id", r.ID, "error", err)
		return "", false
	}
	return status, true
}

// nodeOf is the node the guest is on now (a restore leaves it where it was, but HA may have moved
// it by a later pass), falling back to the node the restore went to.
func (e *Engine) nodeOf(ctx context.Context, r db.ListOpenPortalRestoresRow) (string, error) {
	vm, err := e.q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: r.ClusterID, Vmid: r.Vmid})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) && r.Node != "" {
			return r.Node, nil
		}
		return "", fmt.Errorf("read the guest: %w", err)
	}
	n, err := e.q.GetNode(ctx, vm.NodeID)
	if err != nil {
		return "", fmt.Errorf("read the guest's node: %w", err)
	}
	return n.Name, nil
}

// readConfig is the guest's configuration as the node holds it.
func readConfig(ctx context.Context, c Client, r db.ListOpenPortalRestoresRow, node string) (proxmox.VMConfig, error) {
	callCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	if r.GuestType == portal.GuestLXC {
		return c.GetCTConfig(callCtx, node, int(r.Vmid))
	}
	return c.GetVMConfig(callCtx, node, int(r.Vmid))
}

// afterFailure is readConfig for a container whose restore failed. Proxmox removes the container when
// that happens after its old volumes went, so a node that holds no configuration of it (and says so:
// any other error is no answer) is not the end of it: the cluster's listing tells one that is gone
// from one that moved. A listing that cannot be read, or that names no node, settles nothing.
func afterFailure(ctx context.Context, c Client, r db.ListOpenPortalRestoresRow, node string) (cfg proxmox.VMConfig, at string, gone bool, err error) {
	cfg, err = readConfig(ctx, c, r, node)
	if !proxmox.IsGuestConfigMissingError(err) {
		return cfg, node, false, err
	}
	callCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	resources, lerr := c.GetClusterResources(callCtx, "")
	cancel()
	if lerr != nil {
		return nil, node, false, fmt.Errorf("look for the guest in the cluster: %w", lerr)
	}
	nodes := 0
	for _, res := range resources {
		if res.Type == "node" {
			nodes++
		}
		if res.VMID == int(r.Vmid) {
			cfg, err = readConfig(ctx, c, r, res.Node)
			return cfg, res.Node, false, err
		}
	}
	if nodes == 0 {
		return nil, node, false, errors.New("look for the guest in the cluster: the listing names no node")
	}
	return nil, node, true, nil
}

// finalize is the restore's last steps. A transient problem backs the row off and tries again;
// after finalizeDeadline of trying it settles as the failure it is.
func (e *Engine) finalize(ctx context.Context, r db.ListOpenPortalRestoresRow) {
	before, err := ParseBefore(r.Before)
	if err != nil {
		e.logger.Error("portal restore engine: a restore's before is unusable", "restore_id", r.ID, "error", err)
		e.settleFinal(ctx, r, OutcomeFinalizeFailed, true, false, map[string]any{"reason": "before_unreadable"})
		return
	}
	succeeded := r.TaskStatus == "completed"
	fwOK := false // the firewall was verified equal to before: the customer's retry over a placeholder needs it
	deadline := e.now().Sub(r.UpdatedAt) > finalizeDeadline
	// give up settles the row as failed for want of an answer, when the retries have run out.
	giveUp := func(cause string, err error) {
		if !deadline {
			e.logger.Warn("portal restore engine: a finalize step failed, trying again", "restore_id", r.ID, "step", cause, "error", err)
			e.backoff(r.ID)
			return
		}
		e.logger.Error("portal restore engine: a finalize step kept failing", "restore_id", r.ID, "step", cause, "error", err)
		outcome := OutcomeUnknown
		if succeeded {
			outcome = OutcomeFinalizeFailed
		}
		e.settleFinal(ctx, r, outcome, true, fwOK, map[string]any{"reason": "step_failed", "step": cause})
	}
	c, err := e.client(ctx, r.ClusterID)
	if err != nil {
		giveUp("client", err)
		return
	}
	node, err := e.nodeOf(ctx, r)
	if err != nil {
		giveUp("node", err)
		return
	}
	var cfg proxmox.VMConfig
	gone := false
	if r.GuestType == portal.GuestLXC && !succeeded {
		cfg, node, gone, err = afterFailure(ctx, c, r, node)
	} else {
		cfg, err = readConfig(ctx, c, r, node)
	}
	switch {
	case err != nil:
		giveUp("config", err)
		return
	case gone: // nothing is left to compare or to put back: staff restore a backup to the VMID
		e.settleFinal(ctx, r, OutcomeGone, true, false, nil)
		return
	}
	now := portal.FactsFromLive(cfg, r.GuestType)
	extra := map[string]any{}
	attention := false

	outcome := OutcomeRestored
	if succeeded {
		// 1. Identity: the restore kept the record's guest. Nothing else is written otherwise.
		if r.PveUid == "" || now.UID != r.PveUid {
			e.settleFinal(ctx, r, OutcomeFinalizeFailed, true, false, map[string]any{"reason": "identity_changed"})
			return
		}
		// 2. Settings: a difference is flagged, and the restore still counts.
		if diff := SettingsDiff(now, before.Facts); len(diff) > 0 {
			attention, extra["settings_changed"] = true, diff
		}
	} else {
		outcome = classifyFailure(r.GuestType, cfg, now, before)
		// A guest that is another guest's now is nobody's to write to.
		if now.UID != "" && r.PveUid != "" && now.UID != r.PveUid {
			e.settleFinal(ctx, r, OutcomeUnknown, true, false, map[string]any{"reason": "identity_changed"})
			return
		}
		attention = outcome != OutcomeUnchanged
	}

	// 3. The firewall, on a guest that exists, before anything that could starve it.
	restored, ferr := e.firewall(ctx, r, c, node, before)
	switch {
	case errors.Is(ferr, errStaffChanged):
		e.settleFinal(ctx, r, finalFailure(succeeded, outcome), true, false, map[string]any{"reason": "firewall_changed_by_staff"})
		return
	case ferr != nil && !deadline:
		giveUp("firewall", ferr)
		return
	case ferr != nil:
		extra["firewall_unrestored"] = true
		if succeeded {
			e.settleFinal(ctx, r, OutcomeFinalizeFailed, true, false, extra)
			return
		}
		attention = true
	default:
		fwOK = true
	}
	// 4. Description, tags and CD-ROM drives: only after a task that succeeded, and only if nobody edited the
	// configuration since it was read (a conflict is flagged, never retried over staff's edit).
	if succeeded {
		err := e.putBackNotes(ctx, c, r, node, cfg, before)
		if err == nil && before.CDROMs != nil {
			err = before.CDROMs.PutBack(nil,
				func() (proxmox.VMConfig, error) { return readConfig(ctx, c, r, node) },
				func(fields map[string]string) error { return writeConfig(ctx, c, r, node, fields) })
		}
		if err != nil {
			if errors.Is(err, errNotesConflict) {
				e.settleFinal(ctx, r, OutcomeFinalizeFailed, true, fwOK, map[string]any{"reason": "notes_changed_meanwhile"})
				return
			}
			giveUp("notes", err)
			return
		}
	}
	if restored {
		e.auditRow(ctx, r, "portal_restore_firewall_restored", map[string]any{"outcome": outcome})
	}
	e.settleFinal(ctx, r, outcome, attention, fwOK, extra)
}

// finalFailure is the outcome of a restore that cannot be finished: finalize_failed after a
// successful task, the classified failure after a failed one.
func finalFailure(succeeded bool, classified string) string {
	if succeeded {
		return OutcomeFinalizeFailed
	}
	return classified
}

// classifyFailure reads the guest after a failed restore (plan §8.4's table): locked wins, then
// the placeholder Proxmox leaves of a VM when the restore died past its point of no return, then a
// guest as it was, a container on the volumes it had; anything else is unknown.
func classifyFailure(guestType string, cfg proxmox.VMConfig, now portal.BackupFacts, before Before) string {
	container := guestType == portal.GuestLXC
	if _, locked := cfg["lock"]; locked {
		return OutcomeLocked
	}
	if !container && portal.IsPlaceholder(cfg) {
		return OutcomeEmpty
	}
	if len(SettingsDiff(now, before.Facts)) == 0 &&
		(!container || len(before.Volumes) > 0 && maps.Equal(ContainerVolumes(cfg), before.Volumes)) {
		return OutcomeUnchanged
	}
	return OutcomeUnknown
}

// putBackNotes writes before's description and tags when the restored configuration's differ: one
// configuration write, no task.
func (e *Engine) putBackNotes(ctx context.Context, c Client, r db.ListOpenPortalRestoresRow, node string, cfg proxmox.VMConfig, before Before) error {
	fields := map[string]string{}
	var del []string
	for key, want := range map[string]string{"description": before.Description, "tags": before.Tags} {
		have, _ := cfg[key].(string)
		switch {
		case have == want:
		case want == "":
			del = append(del, key)
		default:
			fields[key] = want
		}
	}
	if len(del) > 0 {
		fields["delete"] = strings.Join(del, ",")
	}
	if len(fields) == 0 {
		return nil
	}
	// The digest of the read these values were compared against: Proxmox refuses the write when staff
	// changed the configuration since, rather than have it overwritten.
	if d, ok := cfg["digest"].(string); ok && d != "" {
		fields["digest"] = d
	}
	if err := writeConfig(ctx, c, r, node, fields); err != nil {
		return fmt.Errorf("put back the description and tags: %w", err)
	}
	return nil
}

// writeConfig is one write of the guest's configuration, errNotesConflict when it changed since the
// digest among the fields was read.
func writeConfig(ctx context.Context, c Client, r db.ListOpenPortalRestoresRow, node string, fields map[string]string) error {
	callCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	write := c.SetVMConfig
	if r.GuestType == portal.GuestLXC {
		write = c.SetContainerConfig
	}
	err := write(callCtx, node, int(r.Vmid), fields)
	if proxmox.IsConfigStale(err) {
		return fmt.Errorf("%w: %v", errNotesConflict, err)
	}
	return err
}

// errNotesConflict is Proxmox refusing a write because the configuration changed since it was read.
var errNotesConflict = errors.New("the configuration changed since it was read")

var errStaffChanged = errors.New("staff changed the guest's firewall after the dispatch")

// firewall compares the guest's firewall with before's and puts it back when it differs, then
// reads it again. It reports whether it wrote. A difference with staff's own edits in between
// is flagged, never written over (errStaffChanged).
func (e *Engine) firewall(ctx context.Context, r db.ListOpenPortalRestoresRow, c Client, node string, before Before) (wrote bool, err error) {
	guestType := r.GuestType
	callCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	have, err := ReadFirewall(callCtx, c, node, guestType, int(r.Vmid))
	cancel()
	if err != nil {
		return false, err
	}
	if have.Equal(*before.Firewall) {
		return false, nil
	}
	n, err := e.q.CountGuestFirewallChangesSince(ctx, db.CountGuestFirewallChangesSinceParams{ClusterID: pgtype.UUID{Bytes: r.ClusterID, Valid: true}, Vmid: r.Vmid, Since: r.CreatedAt})
	if err != nil {
		return false, fmt.Errorf("look for staff's firewall edits: %w", err)
	}
	if n > 0 {
		return false, errStaffChanged
	}
	wctx, wcancel := context.WithTimeout(ctx, 2*stepTimeout)
	werr := WriteFirewall(wctx, c, node, guestType, int(r.Vmid), have, *before.Firewall)
	wcancel()
	if werr != nil {
		return false, werr
	}
	rctx, rcancel := context.WithTimeout(ctx, stepTimeout)
	again, err := ReadFirewall(rctx, c, node, guestType, int(r.Vmid))
	rcancel()
	if err != nil {
		return true, err
	}
	if !again.Equal(*before.Firewall) {
		return true, errors.New("the firewall still differs after it was put back")
	}
	return true, nil
}

// settleFinal ends a finalizing restore as done (restored) or failed, flags the machine when
// attention is set, and audits it.
func (e *Engine) settleFinal(ctx context.Context, r db.ListOpenPortalRestoresRow, outcome string, attention, fwOK bool, extra map[string]any) {
	to := stateFailed
	if outcome == OutcomeRestored {
		to = stateDone
	}
	e.settle(ctx, r, stateFinalizing, to, outcome, attention, fwOK, extra)
}

func (e *Engine) settle(ctx context.Context, r db.ListOpenPortalRestoresRow, from, to, outcome string, attention, fwOK bool, extra map[string]any) {
	// Flagging goes with the settle in one statement: an error between two could lose the flag.
	var err error
	if attention {
		_, err = e.q.SettlePortalRestoreFlagged(ctx, db.SettlePortalRestoreFlaggedParams{ID: r.ID, FromState: from, ToState: to, Outcome: outcome, FirewallOk: fwOK})
	} else {
		_, err = e.q.SettlePortalRestore(ctx, db.SettlePortalRestoreParams{ID: r.ID, FromState: from, ToState: to, Outcome: outcome, FirewallOk: fwOK})
	}
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			e.logger.Error("portal restore engine: settling a restore failed", "restore_id", r.ID, "error", err)
			e.backoff(r.ID)
		}
		return
	}
	e.forget(r.ID)
	action := "portal_restore_done"
	if to == stateFailed {
		action = "portal_restore_failed"
	}
	d := map[string]any{"outcome": outcome, "attention": attention}
	for k, v := range extra {
		d[k] = v
	}
	e.auditRow(ctx, r, action, d)
}

// auditRow files a row for the guest's machine under the system actor. Its details carry no UPID:
// the History cutoff reads restore UPIDs as births.
func (e *Engine) auditRow(ctx context.Context, r db.ListOpenPortalRestoresRow, action string, extra map[string]any) {
	d := map[string]any{"vmid": r.Vmid, "restore_id": r.ID.String(), "machine_id": r.MachineID.String(),
		"backup_time": r.BackupTime.UTC().Format(time.RFC3339), "volid": r.Volid}
	for k, v := range extra {
		d[k] = v
	}
	raw, err := json.Marshal(d)
	if err != nil {
		e.logger.Error("portal restore engine: encoding an audit row failed", "action", action, "error", err)
		return
	}
	if err := audit.Write(ctx, e.q, e.pub, db.InsertAuditLogParams{
		ClusterID: pgtype.UUID{Bytes: r.ClusterID, Valid: true}, UserID: pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: "portal_machine", ResourceID: r.MachineID.String(), Action: action, Details: raw,
	}); err != nil {
		e.logger.Error("portal restore engine: writing an audit row failed", "action", action, "error", err)
	}
}
