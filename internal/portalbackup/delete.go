package portalbackup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// DeleteRequest asks to delete one backup the portal made. Rotation is set for the engine's own
// delete of the oldest backups (the actor is then the system).
type DeleteRequest struct {
	MachineID   uuid.UUID
	BackupRowID uuid.UUID
	Actor       Actor
	Rotation    bool
}

// DeleteResult is a delete that was begun: the row is deleting (its task, when Proxmox gave one, is
// settled by reconcile).
type DeleteResult struct {
	ID    uuid.UUID
	State string
}

// FindRow is the current-tenure present or deleting row of the machine that names the backup by its
// storage, node key (” for a shared storage) and volume id, or the running row whose backup it is
// before the reconcile has matched it (Marks shows it as the portal's already). A route resolves a
// listed backup to its row with it; no row means the backup is not the portal's (found is false).
func (e *Engine) FindRow(ctx context.Context, machineID uuid.UUID, storage, keyNode, volid string) (id uuid.UUID, state string, found bool, err error) {
	r, err := e.q.FindPortalBackupByVolume(ctx, db.FindPortalBackupByVolumeParams{MachineID: machineID, Storage: storage, KeyNode: keyNode, Volid: volid})
	if errors.Is(err, pgx.ErrNoRows) {
		k, open, ok, err := e.unmatched(ctx, machineID)
		if err != nil {
			return uuid.Nil, "", false, err
		}
		if ok && k == (MarkKey{storage, keyNode, volid}) {
			return open.ID, stateRunning, true, nil
		}
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, fmt.Errorf("find the backup's row: %w", err)
	}
	return r.ID, r.State, true, nil
}

// Delete deletes a backup made in the portal (PLAN-P4 Decision 8). Only a row that is present, of the
// machine's current tenure, with a facts row read ok under the record's uid, is touched. It claims the
// row (present -> deleting) under the machine's row lock with no restore open, reads the volume live
// (protected: back to present; a failed read: back to present, check_failed), then deletes it and records the task. A
// refusal is a *Refusal; a definite refusal from Proxmox puts the row back to present.
func (e *Engine) Delete(ctx context.Context, req DeleteRequest, track Tracker) (DeleteResult, error) {
	var row db.GetPortalBackupForDeleteRow
	var machine db.LockPortalMachineForBackupRow
	err := e.tx.Do(ctx, func(q Queries) error {
		var err error
		machine, err = q.LockPortalMachineForBackup(ctx, req.MachineID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && machine.DetachedAt.Valid {
			return refuse(CodeBackupNotFound, "no_machine")
		}
		if err != nil {
			return fmt.Errorf("lock the machine: %w", err)
		}
		if n, err := q.CountOpenPortalRestoresOfMachine(ctx, machine.ID); err != nil {
			return fmt.Errorf("count the open restores: %w", err)
		} else if n > 0 {
			return refuse(CodeRestoreRunning, "restore_open")
		}
		if machine.RestoreAttentionAt.Valid { // the raw flag, as Start's claim reads it
			return refuse(CodeNeedsProvider, "restore_needs_attention")
		}
		row, err = q.GetPortalBackupForDelete(ctx, db.GetPortalBackupForDeleteParams{ID: req.BackupRowID, MachineID: machine.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(CodeBackupNotFound, "no_row")
		}
		if err != nil {
			return fmt.Errorf("read the backup's row: %w", err)
		}
		switch {
		case row.State == stateDeleting:
			return refuse(CodeBackupDeleting, "deleting")
		case row.State != statePresent:
			return refuse(CodeBackupNotFound, "state_"+row.State)
		case !row.CurrentTenure:
			return refuse(CodeNotPortalBackup, "other_tenure")
		case !row.Verified:
			return refuse(CodeNotPortalBackup, "facts_do_not_vouch")
		}
		p := db.ClaimPortalBackupDeleteParams{ID: row.ID, MachineID: machine.ID}
		if !req.Actor.System {
			p.DeletedBy = pgtype.UUID{Bytes: req.Actor.UserID, Valid: true}
		}
		if _, err := q.ClaimPortalBackupDelete(ctx, p); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return refuse(CodeBackupNotFound, "claim_lost")
			}
			return fmt.Errorf("claim the delete: %w", err)
		}
		return nil
	})
	if err != nil {
		return DeleteResult{}, err
	}

	// The claim is held: every way out but a call that may have been made puts the row back.
	revert := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := e.q.RevertPortalBackupDelete(rctx, row.ID); err != nil {
			e.logger.Error("portal backups: putting a backup back failed", "backup_id", row.ID, "error", err)
		}
	}
	vmRow := e.vmRowID(ctx, row.ClusterID, row.Vmid)
	failAudit := func(outcome, reason string) {
		e.audit(ctx, req.Actor, row.ClusterID, machine.GuestType, vmRow, row.Vmid, "backup_deleted_failed", map[string]any{
			"outcome": outcome, "reason": reason, "rotation": req.Rotation, "storage": row.Storage,
			"backup_time": time.Unix(row.Ctime, 0).UTC().Format(time.RFC3339), "machine_id": row.MachineID.String()})
	}
	refused := func(code, reason string) (DeleteResult, error) {
		revert()
		return DeleteResult{}, refuse(code, reason)
	}

	nodeName, ok := e.deleteNode(ctx, row)
	if !ok {
		return refused(CodeUnavailableNow, "node_unavailable")
	}
	c, err := e.client(ctx, row.ClusterID)
	if err != nil {
		e.logger.Warn("portal backups: no client to delete a backup", "backup_id", row.ID, "error", err)
		return refused(CodeUnavailableNow, "no_client")
	}
	readCtx, cancel := context.WithTimeout(ctx, callTimeout)
	vol, err := c.GetStorageVolume(readCtx, nodeName, row.Storage, row.Volid)
	cancel()
	switch {
	case err != nil:
		e.logger.Warn("portal backups: reading a backup before its delete failed", "backup_id", row.ID, "error", err)
		return refused(CodeCheckFailed, "volume_read")
	case bool(vol.Protected):
		return refused(CodeBackupProtected, "protected")
	}

	dctx, dcancel := context.WithTimeout(ctx, callTimeout)
	upid, err := c.DeleteStorageContent(dctx, nodeName, row.Storage, row.Volid)
	dcancel()
	switch {
	case err != nil && portal.DispatchAmbiguous(err):
		// It may have been deleted: the row stays deleting with no task; reconcile puts it back
		// after a while and the gone check settles it.
		e.logger.Warn("portal backups: the delete call may have gone through", "backup_id", row.ID, "error", err)
		failAudit("unknown", "dispatch_ambiguous")
		return DeleteResult{ID: row.ID, State: stateDeleting}, nil
	case err != nil:
		e.logger.Warn("portal backups: Proxmox refused a backup's delete", "backup_id", row.ID, "error", err)
		failAudit("refused", refusalReasonProxmox)
		r := refuse(CodeUnavailableNow, refusalReasonProxmox)
		r.Audited = true
		revert()
		return DeleteResult{}, r
	case !strings.HasPrefix(upid, "UPID:"):
		// No task to follow: the same as an ambiguous call.
		failAudit("unknown", "no_task")
		return DeleteResult{ID: row.ID, State: stateDeleting}, nil
	}

	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer scancel()
	if _, err := e.q.SetPortalBackupDeleteUPID(sctx, db.SetPortalBackupDeleteUPIDParams{ID: row.ID, Upid: upid}); err != nil {
		e.logger.Error("portal backups: recording a delete's task failed", "backup_id", row.ID, "error", err)
	}
	if track != nil {
		track(sctx, Task{Kind: TaskDelete, ClusterID: row.ClusterID, Node: nodeName, GuestType: machine.GuestType, VMID: row.Vmid, VMRowID: vmRow, MachineID: row.MachineID,
			BackupID: row.ID, UPID: upid, Actor: req.Actor, Rotation: req.Rotation, Storage: row.Storage, Volid: row.Volid,
			BackupTime: time.Unix(row.Ctime, 0).UTC()})
	}
	return DeleteResult{ID: row.ID, State: stateDeleting}, nil
}

// deleteNode is the node to send the delete to: the node the backup was made through when it is
// online, else, for a shared storage, another online node where the storage is active. A node-local
// backup whose node is down has no other way in.
func (e *Engine) deleteNode(ctx context.Context, row db.GetPortalBackupForDeleteRow) (string, bool) {
	nodes, err := e.q.ListNodesByCluster(ctx, row.ClusterID)
	if err != nil {
		e.logger.Warn("portal backups: listing the nodes failed", "error", err)
		return "", false
	}
	for _, n := range nodes {
		if n.Name == row.Node && n.Status == "online" {
			return n.Name, true
		}
	}
	if row.KeyNode != "" {
		return "", false
	}
	pools, err := e.q.ListStoragePoolsByCluster(ctx, row.ClusterID)
	if err != nil {
		e.logger.Warn("portal backups: listing the storage pools failed", "error", err)
		return "", false
	}
	for _, n := range nodes {
		if n.Status != "online" {
			continue
		}
		for _, p := range pools {
			if p.NodeID == n.ID && p.Storage == row.Storage && p.Active {
				return n.Name, true
			}
		}
	}
	return "", false
}
