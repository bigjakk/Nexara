package portalbackup

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The schedules a machine may have (portal_machines.backup_schedule).
const (
	ScheduleOff    = ""
	ScheduleDaily  = "daily"
	ScheduleWeekly = "weekly"
)

// ScheduleMinute is the minute of the hour a machine's runs start at, spread over the hour by a hash
// of its id so that machines on one hour do not all start together.
func ScheduleMinute(machineID uuid.UUID) int {
	h := fnv.New32a()
	_, _ = h.Write(machineID[:])
	return int(binary.BigEndian.Uint32(h.Sum(nil)) % 60)
}

// NextRun is the first run of a schedule strictly after `after`, in UTC: every day at hour:minute, or
// every week on weekday (0 is Sunday) at hour:minute. It is the zero time for an off schedule or a
// value out of range.
func NextRun(schedule string, weekday, hour, minute int, after time.Time) time.Time {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return time.Time{}
	}
	after = after.UTC()
	at := time.Date(after.Year(), after.Month(), after.Day(), hour, minute, 0, 0, time.UTC)
	switch schedule {
	case ScheduleDaily:
		if !at.After(after) {
			at = at.AddDate(0, 0, 1)
		}
		return at
	case ScheduleWeekly:
		if weekday < 0 || weekday > 6 {
			return time.Time{}
		}
		at = at.AddDate(0, 0, (weekday-int(at.Weekday())+7)%7)
		if !at.After(after) {
			at = at.AddDate(0, 0, 7)
		}
		return at
	}
	return time.Time{}
}

// RunSchedules is one pass of the scheduler (every minute, on the leader only): it starts the runs
// that are due. Clusters are handled side by side, a cluster's machines one after another.
//   - A run missed by more than six hours is skipped (the slot moves on, and backup_skipped is
//     audited once, by the replica whose compare-and-set moved it, with why it was last refused).
//   - A run that started, or whose machine has backups off, moves the slot on.
//   - Any other refusal or error leaves the run due: the next pass tries it again, until it is
//     missed.
func (e *Engine) RunSchedules(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			e.logger.Error("portal backup scheduler panicked", "panic", r)
		}
	}()
	now := e.now()
	rows, err := e.q.ListDuePortalBackupMachines(ctx, now)
	if err != nil {
		e.logger.Error("portal backup scheduler: listing the due machines failed", "error", err)
		return
	}
	perCluster(ctx, e, rows, func(r db.ListDuePortalBackupMachinesRow) uuid.UUID { return r.ClusterID },
		func(ctx context.Context, r db.ListDuePortalBackupMachinesRow) { e.runDue(ctx, now, r) })
}

// noteRefusal keeps why a machine's due run could not start ("" forgets it), for the audit row of one that
// is skipped in the end, and returns what was known before.
func (e *Engine) noteRefusal(machine uuid.UUID, why string) (before string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	before = e.refusals[machine]
	if why == "" {
		delete(e.refusals, machine)
	} else {
		e.refusals[machine] = why
	}
	return before
}

func (e *Engine) runDue(ctx context.Context, now time.Time, r db.ListDuePortalBackupMachinesRow) {
	due := r.BackupNextAt.Time
	refused := "" // why the run could not start, set as its slot moves on; "" when no pass here tried it
	// advance moves the slot on from `due` to the next run after now (NULL when the schedule is off),
	// and reports whether this call moved it.
	advance := func() bool {
		var next pgtype.Timestamptz
		if t := NextRun(r.BackupSchedule, int(r.BackupWeekday), int(r.BackupHour), ScheduleMinute(r.ID), now); !t.IsZero() {
			next = pgtype.Timestamptz{Time: t, Valid: true}
		}
		n, err := e.q.AdvancePortalBackupNext(ctx, db.AdvancePortalBackupNextParams{ID: r.ID, Expected: due, NextAt: next})
		if err != nil {
			e.logger.Warn("portal backup scheduler: moving a schedule on failed", "machine_id", r.ID, "error", err)
			return false
		}
		if n > 0 {
			refused = e.noteRefusal(r.ID, "")
		}
		return n > 0
	}
	if r.BackupSchedule == ScheduleOff {
		advance()
		return
	}
	if now.Sub(due) > missedAfter {
		if advance() {
			details := map[string]any{"due": due.UTC().Format(time.RFC3339), "backup_time": due.UTC().Format(time.RFC3339), "machine_id": r.ID.String()}
			if refused != "" {
				details["reason"] = refused
			}
			e.audit(ctx, Actor{System: true}, r.ClusterID, r.GuestType, e.vmRowID(ctx, r.ClusterID, r.Vmid), r.Vmid, "backup_skipped", details)
		}
		return
	}
	_, err := e.Start(ctx, StartRequest{MachineID: r.ID, Actor: Actor{System: true}, DueAt: &due}, e.SystemTracker)
	var ref *Refusal
	switch {
	case err == nil:
		advance()
	case errors.As(err, &ref) && (ref.Code == CodeBackupsOff || ref.Code == CodeSlotGone || ref.Audited && ref.Reason == refusalReasonProxmox):
		advance() // quietly: nothing is owed, another pass has the slot, or Proxmox refused for good (audited; the "OK" reply, a guest that moved, stays due)
	default:
		e.logger.Info("portal backup scheduler: a run could not start, it stays due", "machine_id", r.ID, "error", err)
		why := "error"
		if ref != nil {
			why = ref.Reason
		}
		e.noteRefusal(r.ID, why)
	}
}
