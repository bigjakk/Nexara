package portalbackup

import (
	"context"
	"errors"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// rotate keeps a machine within its backup limit once the backup u has become present (PLAN-P4
// Decision 7): it deletes the oldest portal-made backups, through Delete as the system with
// rotation set, until the machine holds no more than its limit. It never deletes u, a backup that is
// not verifiably the portal's, or one Proxmox protects (those are skipped). The row is marked
// rotated once the count is within the limit and no delete is still running; a rotation that cannot
// finish (a restore open, a node down, an error) is tried again each minute for an hour, then given
// up and logged. A limit of 0 rotates nothing. fresh says the call is the one that just made u present.
func (e *Engine) rotate(ctx context.Context, u db.ListUnrotatedPortalBackupsRow, fresh bool) {
	if !fresh && e.waiting(u.ID) {
		return
	}
	done := func() {
		if _, err := e.q.SetPortalBackupRotated(ctx, u.ID); err != nil {
			e.logger.Error("portal backups: marking a rotation done failed", "backup_id", u.ID, "error", err)
			return
		}
		e.forget(u.ID)
	}
	if u.PresentAt.Valid && e.now().Sub(u.PresentAt.Time) > rotationGiveUp {
		e.logger.Warn("portal backups: a rotation could not finish and was given up", "backup_id", u.ID, "machine_id", u.MachineID)
		done()
		return
	}
	if u.DetachedAt.Valid { // a handed-back machine is nobody's to rotate
		done()
		return
	}
	// The limit is the machine's now, not the value the listing read a moment ago.
	m, err := e.q.GetPortalMachineBackupState(ctx, u.MachineID)
	if err != nil {
		e.logger.Warn("portal backups: reading a machine to rotate failed", "backup_id", u.ID, "error", err)
		e.hold(u.ID)
		return
	}
	limit := int(m.BackupLimit)
	if limit == 0 {
		done()
		return
	}
	rows, err := e.q.ListPortalBackupsOfMachine(ctx, db.ListPortalBackupsOfMachineParams{MachineID: u.MachineID, States: []string{statePresent}})
	if err != nil {
		e.logger.Warn("portal backups: counting a machine's backups failed", "backup_id", u.ID, "error", err)
		e.hold(u.ID)
		return
	}
	present := false
	for _, r := range rows {
		present = present || r.ID == u.ID
	}
	if !present { // the facts do not vouch for the new backup yet: nothing is counted or deleted
		e.hold(u.ID)
		return
	}
	excess := len(rows) - limit
	newest := rows[len(rows)-1].ID // rows are oldest first, and hold u
	blocked := false
	for _, r := range rows {
		if excess <= 0 {
			break
		}
		if r.ID == u.ID || r.ID == newest { // never the backup that triggered this, never the machine's newest
			continue
		}
		_, err := e.Delete(ctx, DeleteRequest{MachineID: u.MachineID, BackupRowID: r.ID, Actor: Actor{System: true}, Rotation: true}, e.SystemTracker)
		var ref *Refusal
		switch {
		case err == nil:
			excess--
		case errors.As(err, &ref) && (ref.Code == CodeBackupDeleting || ref.Code == CodeBackupNotFound):
			excess-- // already on its way out (a person's delete, a race): it counts, no other one goes for it
		case errors.As(err, &ref) && (ref.Code == CodeBackupProtected || ref.Code == CodeNotPortalBackup):
			// never touched: another one is older enough to go instead
		case errors.As(err, &ref) && ref.Code == CodeUnavailableNow && ref.Audited:
			// Proxmox refused the delete, and said so once in the audit log: not asked again every pass.
			if _, err := e.q.SetMachinePortalBackupsRotated(ctx, u.MachineID); err != nil {
				e.logger.Error("portal backups: giving up a rotation failed", "backup_id", u.ID, "error", err)
				e.hold(u.ID)
				return
			}
			e.forget(u.ID)
			e.logger.Warn("portal backups: a rotation's delete was refused, the rotation is given up", "backup_id", u.ID, "machine_id", u.MachineID)
			return
		default:
			e.logger.Info("portal backups: a rotation's delete could not be made, trying again", "backup_id", u.ID, "error", err)
			blocked = true
		}
		if blocked {
			break
		}
	}
	if blocked {
		e.hold(u.ID)
		return
	}
	if excess > 0 {
		// Only backups that cannot be deleted are left over the limit: trying again changes nothing.
		e.logger.Warn("portal backups: a machine stays over its limit, the rest are protected", "backup_id", u.ID, "machine_id", u.MachineID)
		done()
		return
	}
	n, err := e.q.CountDeletingPortalBackupsOfMachine(ctx, u.MachineID)
	if err != nil {
		e.hold(u.ID)
		return
	}
	if n > 0 { // a delete is under way: done when it has finished, retried if it fails
		e.hold(u.ID)
		return
	}
	done()
}
