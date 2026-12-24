package portalbackup

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// StartRequest asks for one backup of a machine. DueAt is set for a scheduled run: the slot it answers.
// AcceptStopped is a person's yes to CodeStoppedBackup; a scheduled run is not asked.
type StartRequest struct {
	MachineID     uuid.UUID
	Actor         Actor
	DueAt         *time.Time
	AcceptStopped bool
}

// Started is a backup that was begun. State is running, or starting when the call may or may not have
// reached Proxmox (an ambiguous dispatch: reconcile settles it).
type Started struct {
	ID        uuid.UUID
	State     string
	StartedAt time.Time
}

// The names of the unique indexes the claim can trip (migration 000185).
const (
	idxOneOpen = "idx_portal_backups_one_open"
	idxSlot    = "idx_portal_backups_slot"
)

// Start makes a backup of the machine (PLAN-P4 Decisions 3, 10 and 11). The first refusal wins, each a
// *Refusal: the claim's caps are checked under the machine's row lock and the cluster's advisory
// lock, then, with the claim held, the guest's lock, the target's free space and whether a container
// can be backed up as it is now, and only then is the call made. A refusal gives the claim back. track
// records the task when Proxmox accepted one.
func (e *Engine) Start(ctx context.Context, req StartRequest, track Tracker) (Started, error) {
	scheduled := req.DueAt != nil
	m, err := e.q.GetPortalMachineBackupState(ctx, req.MachineID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Started{}, refuse(CodeBackupsOff, "no_machine")
		}
		return Started{}, fmt.Errorf("read the machine: %w", err)
	}
	vm, node, err := e.guest(ctx, m.ClusterID, m.Vmid)
	if err != nil {
		return Started{}, refuse(CodeUnavailableNow, "guest_unknown")
	}
	if m.PveUid != "" && vm.Uid != m.PveUid { // another guest on the VMID: nothing is backed up under this record
		return Started{}, refuse(CodeNeedsProvider, "identity_changed")
	}
	row, target, err := e.Claim(ctx, req, Found{ClusterID: m.ClusterID, VMID: m.Vmid, Node: node.Name})
	if err != nil {
		return Started{}, err
	}

	// From here the claim is held: every way out but a call that may have been made gives it back.
	release := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := e.q.DeletePortalBackupClaim(rctx, row.ID); err != nil {
			e.logger.Error("portal backups: giving a claim back failed", "backup_id", row.ID, "error", err)
		}
	}
	refused := func(code, reason string, audited bool) (Started, error) {
		release()
		r := refuse(code, reason)
		r.Audited = audited
		return Started{}, r
	}

	// The guest, fresh: a lock Proxmox holds on it (a backup of its own, a migration, …) or a move to
	// another node since the claim.
	fresh, err := e.q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: m.ClusterID, Vmid: m.Vmid})
	if err != nil || fresh.LockState != "" || fresh.NodeID != vm.NodeID {
		return refused(CodeMachineBusy, "guest_locked_or_moved", false)
	}
	_, minFree, err := e.settings.BackupLimits(ctx)
	if err != nil {
		release()
		return Started{}, fmt.Errorf("read the backup limits: %w", err)
	}
	pool, err := e.q.GetStoragePoolOnNode(ctx, db.GetStoragePoolOnNodeParams{ClusterID: m.ClusterID, NodeID: vm.NodeID, Storage: target})
	// avail/total < minFree/100 without a division; unknown (no row, inactive, no size) counts as no.
	if err != nil || !pool.Active || pool.Total <= 0 || pool.Avail*100 < int64(minFree)*pool.Total {
		return refused(CodeUnavailableNow, "target_space", false)
	}
	c, err := e.client(ctx, m.ClusterID)
	if err != nil {
		e.logger.Warn("portal backups: no client to start a backup", "machine_id", m.ID, "error", err)
		return refused(CodeUnavailableNow, "no_client", false)
	}
	params := vzdumpParams(m.Vmid, target, pool.Type, node.PveVersion)
	if m.GuestType == portal.GuestLXC {
		// Last, so that nobody stops a machine only to be refused for something else.
		mode, code, reason := e.containerMode(ctx, c, node.Name, int(m.Vmid))
		if code != "" {
			return refused(code, reason, false)
		}
		if mode == "stop" && !scheduled && !req.AcceptStopped {
			return refused(CodeStoppedBackup, "not_accepted", true) // a question, which nobody audits
		}
		params.Mode = mode
	}

	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	upid, err := c.TriggerBackup(callCtx, node.Name, params)
	cancel()
	auditFailed := func(reason string) {
		e.audit(ctx, req.Actor, m.ClusterID, m.GuestType, vm.ID, m.Vmid, "backup_created_failed",
			map[string]any{"outcome": "refused", "reason": reason, "scheduled": scheduled, "machine_id": m.ID.String()})
	}
	switch {
	case err != nil && portal.DispatchAmbiguous(err):
		// The request may have reached Proxmox: the claim stays, and reconcile settles it.
		e.logger.Warn("portal backups: the backup call may have gone through", "machine_id", m.ID, "error", err)
		return Started{ID: row.ID, State: stateStarting, StartedAt: row.CreatedAt}, nil
	case err != nil:
		e.logger.Warn("portal backups: Proxmox refused a backup", "machine_id", m.ID, "error", err)
		auditFailed(refusalReasonProxmox)
		return refused(CodeUnavailableNow, refusalReasonProxmox, true)
	case !strings.HasPrefix(upid, "UPID:"):
		// "OK": vzdump found the guest is not on that node, so nothing was started.
		auditFailed(refusalReasonNotOnNode)
		return refused(CodeMachineBusy, refusalReasonNotOnNode, true)
	}

	if _, err := e.q.SetPortalBackupRunning(ctx, db.SetPortalBackupRunningParams{ID: row.ID, Upid: upid}); err != nil {
		// The task runs whatever the row says; reconcile fails a starting row, and the collector
		// ingests the task as Proxmox's.
		e.logger.Error("portal backups: marking a backup running failed", "backup_id", row.ID, "error", err)
	}
	if track != nil {
		tctx, tcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		track(tctx, Task{Kind: TaskCreate, ClusterID: m.ClusterID, Node: node.Name, GuestType: m.GuestType, VMID: m.Vmid, VMRowID: vm.ID, MachineID: m.ID,
			BackupID: row.ID, UPID: upid, Actor: req.Actor, Scheduled: scheduled, Storage: target})
		tcancel()
	}
	return Started{ID: row.ID, State: stateRunning, StartedAt: row.CreatedAt}, nil
}

// containerMode is the vzdump mode a container can be backed up in as it is now, or why it cannot be. One
// whose every volume can be snapshotted takes snapshot mode, on or off: vzdump itself treats one that is off
// as stopped, and one started before its turn gets a live snapshot. Any other that runs by then would in that
// mode quietly be paused and copied whole to a folder on the node first. So one that is off takes stop mode,
// which never does that: started before its turn, it is shut down, backed up and started again.
func (e *Engine) containerMode(ctx context.Context, c Client, node string, vmid int) (mode, code, reason string) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	fctx, fcancel := context.WithTimeout(ctx, callTimeout/2) // a slow storage leaves time to read the state
	live, err := c.GetCTSnapshotFeature(fctx, node, vmid)
	fcancel()
	if err == nil && live {
		return "snapshot", "", ""
	}
	state, stateErr := c.GetGuestState(ctx, node, true, vmid)
	if err = errors.Join(err, stateErr); err != nil {
		e.logger.Warn("portal backups: asking how a container can be backed up now failed", "node", node, "vmid", vmid, "error", err)
	}
	switch {
	case stateErr == nil && state.Status == "stopped":
		return "stop", "", ""
	case err != nil:
		return "", CodeUnavailableNow, "snapshot_support_unread"
	}
	return "", CodeStopFirst, "no_snapshot_support"
}

// CanSchedule refuses a schedule for a container that can only be backed up while it is stopped, whatever
// its state now: its runs would find it running.
func (e *Engine) CanSchedule(ctx context.Context, guest db.Vm) error {
	if guest.Type != portal.GuestLXC {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	live := false
	node, err := e.q.GetNode(ctx, guest.NodeID)
	if err == nil {
		var c Client
		if c, err = e.client(ctx, guest.ClusterID); err == nil {
			live, err = c.GetCTSnapshotFeature(ctx, node.Name, int(guest.Vmid))
		}
	}
	switch {
	case err != nil:
		e.logger.Warn("portal backups: asking whether a container can be backed up while it runs failed", "vmid", guest.Vmid, "error", err)
		return refuse(CodeUnavailableNow, "snapshot_support_unread")
	case !live:
		return refuse(CodeNoLiveBackups, "no_snapshot_support")
	}
	return nil
}

// guest is the machine's guest and the node it is on, from the inventory.
func (e *Engine) guest(ctx context.Context, clusterID uuid.UUID, vmid int32) (db.Vm, db.Node, error) {
	vm, err := e.q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: clusterID, Vmid: vmid})
	if err != nil {
		return db.Vm{}, db.Node{}, fmt.Errorf("read the guest: %w", err)
	}
	node, err := e.q.GetNode(ctx, vm.NodeID)
	if err != nil {
		return db.Vm{}, db.Node{}, fmt.Errorf("read the guest's node: %w", err)
	}
	return vm, node, nil
}

// vzdumpParams is the vzdump call (PLAN-P4 Decision 3):
//   - keep-all, so vzdump forces remove=0 and prunes nothing, neither the provider's backups nor the
//     customers' (rotation is Nexara's);
//   - a fixed notes template, protected=0, snapshot mode, zstd except on PBS;
//   - notification-mode none on a node known to take it (VZDump.pm's send_notification returns before
//     any mail, even with a mailto default in vzdump.conf); legacy-sendmail with no mailto on a known
//     8.1.0 to 9.2.26 node (mails only mailto); nothing for an unknown or older node.
func vzdumpParams(vmid int32, storage, storageType, nodeVersion string) proxmox.BackupParams {
	no := false
	p := proxmox.BackupParams{
		VMID: strconv.Itoa(int(vmid)), Storage: storage, Mode: "snapshot", NotesTemplate: "portal backup", Protected: &no,
		BackupOptions: proxmox.BackupOptions{PruneBackups: "keep-all=1"},
	}
	if storageType != "pbs" {
		p.Compress = "zstd"
	}
	switch {
	case proxmox.NodeVersionAtLeast(nodeVersion, proxmox.CapNodeBackupNotifyNone):
		p.NotificationMode = "none"
	case proxmox.NodeVersionAtLeast(nodeVersion, proxmox.CapNodeBackupNotificationMode):
		p.NotificationMode = "legacy-sendmail"
	}
	return p
}

// Found is where Start found the machine's guest, which the claim holds the record to.
type Found struct {
	ClusterID uuid.UUID
	VMID      int32
	Node      string // the call goes to it
}

// Claim is the claim step of Start, exported for the database test: under the machine's row lock and
// the cluster's advisory lock it checks the caps in order, the first refusal winning, and inserts the
// 'starting' row that holds the machine's one open slot. The
// returned string is the target storage.
func (e *Engine) Claim(ctx context.Context, req StartRequest, at Found) (db.PortalBackup, string, error) {
	concurrency, _, err := e.settings.BackupLimits(ctx)
	if err != nil {
		return db.PortalBackup{}, "", fmt.Errorf("read the backup limits: %w", err)
	}
	scheduled := req.DueAt != nil
	var row db.PortalBackup
	var target string
	err = e.tx.Do(ctx, func(q Queries) error {
		lm, err := q.LockPortalMachineForBackup(ctx, req.MachineID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return refuse(CodeBackupsOff, "no_machine")
			}
			return fmt.Errorf("lock the machine: %w", err)
		}
		// Asked after the lock, in its own statement: a claim that waited behind a
		// migration's start sees the move it wrote.
		moving, err := q.HasPendingPortalMove(ctx, lm.ID)
		if err != nil {
			return fmt.Errorf("read the move: %w", err)
		}
		if moving || lm.ClusterID != at.ClusterID || lm.Vmid != at.VMID {
			return refuse(CodeMachineBusy, "machine_moving")
		}
		if err := q.LockPortalBackupCluster(ctx, lm.ClusterID.String()); err != nil {
			return fmt.Errorf("lock the cluster: %w", err)
		}
		switch {
		case lm.DetachedAt.Valid:
			return refuse(CodeBackupsOff, "detached")
		case lm.PveUid == "":
			return refuse(CodeBackupsOff, "no_uid")
		case lm.BackupLimit == 0:
			return refuse(CodeBackupsOff, "limit_zero")
		case portal.Denied(lm.DeniedPermissions, portal.BackupCreate):
			// A schedule set before staff turned backups off stays stored, and runs again when they allow them.
			return refuse(CodeBackupsOff, "permission_denied")
		}
		target, err = q.GetPortalBackupTarget(ctx, lm.ClusterID)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(CodeBackupsOff, "no_target")
		}
		if err != nil {
			return fmt.Errorf("read the target storage: %w", err)
		}
		if lm.SuspendedAt.Valid || lm.ReviewNeededAt.Valid {
			return refuse(CodeMachineBusy, "suspended_or_in_review")
		}
		if scheduled && (!lm.BackupNextAt.Valid || !lm.BackupNextAt.Time.Equal(*req.DueAt)) {
			return refuse(CodeSlotGone, "slot_moved")
		}
		if n, err := q.CountOpenPortalRestoresOfMachine(ctx, lm.ID); err != nil {
			return fmt.Errorf("count the open restores: %w", err)
		} else if n > 0 {
			return refuse(CodeRestoreRunning, "restore_open")
		}
		// The raw flag, not the portal's "retryable" reading of it: a machine a failed restore emptied would be
		// backed up empty, and that backup would rotate a good one away. Staff clear it by resolving the restore.
		if lm.RestoreAttentionAt.Valid {
			return refuse(CodeNeedsProvider, "restore_needs_attention")
		}
		if scheduled {
			gap := dailyGap
			if lm.BackupSchedule == ScheduleWeekly {
				gap = weeklyGap
			}
			last, err := q.GetLastScheduledPortalBackupDue(ctx, lm.ID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read the last scheduled backup: %w", err)
			}
			if err == nil && req.DueAt.Sub(last) < gap {
				return refuse(CodeSlotGone, "ran_recently") // the slot counts as done
			}
		}
		if n, err := q.CountOpenPortalBackupsOfMachine(ctx, lm.ID); err != nil {
			return fmt.Errorf("count the open backups: %w", err)
		} else if n > 0 {
			return refuse(CodeBackupRunning, "backup_open")
		}
		if !scheduled {
			n, err := q.CountManualPortalBackupsSince(ctx, db.CountManualPortalBackupsSinceParams{MachineID: lm.ID, Since: e.now().Add(-24 * time.Hour)})
			if err != nil {
				return fmt.Errorf("count today's backups: %w", err)
			}
			if n >= ManualPerDay {
				return refuse(CodeTooManyBackups, "manual_cap")
			}
		}
		if n, err := q.CountOpenPortalBackupsOfCluster(ctx, lm.ClusterID); err != nil {
			return fmt.Errorf("count the cluster's open backups: %w", err)
		} else if n >= int64(concurrency) {
			return refuse(CodeBackupsBusy, "cluster_concurrency")
		}
		if lm.GuestType == portal.GuestLXC {
			// A container's backup can hold a node's one vzdump lock for hours (runLimit), so one owner's
			// never take every slot of the cluster.
			n, err := q.CountOpenContainerBackupsOfOwner(ctx, db.CountOpenContainerBackupsOfOwnerParams{ClusterID: lm.ClusterID, OwnerID: lm.OwnerID})
			if err != nil {
				return fmt.Errorf("count the owner's open backups: %w", err)
			}
			if n >= int64(max(1, concurrency-1)) {
				return refuse(CodeBackupsBusy, "owner_containers")
			}
		}
		p := db.InsertPortalBackupClaimParams{MachineID: lm.ID, ClusterID: lm.ClusterID, Vmid: lm.Vmid, Node: at.Node, Storage: target,
			Scheduled: scheduled}
		if scheduled {
			p.DueAt = pgtype.Timestamptz{Time: *req.DueAt, Valid: true}
		}
		if !req.Actor.System {
			p.CreatedBy = pgtype.UUID{Bytes: req.Actor.UserID, Valid: true}
		}
		row, err = q.InsertPortalBackupClaim(ctx, p)
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				switch pg.ConstraintName {
				case idxSlot:
					return refuse(CodeSlotGone, "slot_taken")
				case idxOneOpen:
					return refuse(CodeBackupRunning, "backup_open")
				}
			}
			return fmt.Errorf("claim the backup: %w", err)
		}
		return nil
	})
	if err != nil {
		return db.PortalBackup{}, "", err
	}
	return row, target, nil
}
