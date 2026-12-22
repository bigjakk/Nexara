package portalbackup

import (
	"context"
	"fmt"
	"time"

	"errors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The origins a listed backup is marked with.
const (
	OriginYou      = "you"      // made by the caller
	OriginMember   = "member"   // made by another person of the machine
	OriginSchedule = "schedule" // made by the schedule
	OriginProvider = "provider" // not made in the portal
)

// MarkKey is a listed backup's place: its storage, node key (” for a shared storage) and volume id.
type MarkKey struct {
	Storage string
	Node    string
	Volid   string
}

// Mark is what the portal shows of one backup besides its time and size.
type Mark struct {
	Origin   string
	Deleting bool
}

// Marks answers each key's origin and whether its delete is under way. Only a backup the portal
// verifiably made (the present or deleting row of the machine's current tenure whose facts vouch for
// it) is marked as the portal's; anything else is the provider's.
func (e *Engine) Marks(ctx context.Context, machineID, caller uuid.UUID, keys []MarkKey) (map[MarkKey]Mark, error) {
	rows, err := e.q.ListPortalBackupsOfMachine(ctx, db.ListPortalBackupsOfMachineParams{MachineID: machineID, States: []string{statePresent, stateDeleting, stateDeleted}})
	if err != nil {
		return nil, fmt.Errorf("list the machine's portal backups: %w", err)
	}
	byKey := make(map[MarkKey]db.ListPortalBackupsOfMachineRow, len(rows))
	for _, r := range rows {
		k := MarkKey{r.Storage, r.KeyNode, r.Volid}
		// A row the portal deleted (not one found gone) is still listed until the inventory's next pass:
		// it reads as being deleted, so Restore stays off it.
		if r.State == stateDeleted {
			if r.Failure == failGone {
				continue
			}
			r.State = stateDeleting
			if _, ok := byKey[k]; ok {
				continue
			}
		}
		byKey[k] = r
	}
	// The backup the machine's backup made before the reconcile (every 15 seconds) has matched it is
	// the portal's at once, by the same rule.
	if k, r, ok, err := e.unmatched(ctx, machineID); err != nil {
		e.logger.Warn("portal backups: matching a just-made backup for the marks failed", "machine_id", machineID, "error", err)
	} else if ok {
		if _, held := byKey[k]; !held {
			byKey[k] = db.ListPortalBackupsOfMachineRow{Storage: k.Storage, KeyNode: k.Node, Volid: k.Volid,
				Scheduled: r.Scheduled, CreatedBy: r.CreatedBy, State: statePresent}
		}
	}
	out := make(map[MarkKey]Mark, len(keys))
	for _, k := range keys {
		r, ok := byKey[k]
		switch {
		case !ok:
			out[k] = Mark{Origin: OriginProvider}
		case r.Scheduled:
			out[k] = Mark{Origin: OriginSchedule, Deleting: r.State == stateDeleting}
		case r.CreatedBy.Valid && r.CreatedBy.Bytes == caller:
			out[k] = Mark{Origin: OriginYou, Deleting: r.State == stateDeleting}
		default:
			out[k] = Mark{Origin: OriginMember, Deleting: r.State == stateDeleting}
		}
	}
	return out, nil
}

// unmatched is the backup the machine's running backup made, once its task succeeded and exactly one
// backup is it with none unread: what match marks present on its next pass.
func (e *Engine) unmatched(ctx context.Context, machineID uuid.UUID) (MarkKey, db.ListOpenPortalBackupsRow, bool, error) {
	var none db.ListOpenPortalBackupsRow
	if _, err := e.q.GetOpenPortalBackupOfMachine(ctx, machineID); errors.Is(err, pgx.ErrNoRows) {
		return MarkKey{}, none, false, nil // the usual case, one indexed read
	} else if err != nil {
		return MarkKey{}, none, false, fmt.Errorf("read the open backup: %w", err)
	}
	open, err := e.q.ListOpenPortalBackups(ctx)
	if err != nil {
		return MarkKey{}, none, false, fmt.Errorf("list the open backups: %w", err)
	}
	for _, r := range open {
		if r.MachineID != machineID || r.State != stateRunning || r.Upid == "" {
			continue
		}
		th, err := e.q.GetTaskByUpid(ctx, r.Upid)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // not recorded yet: the reconcile decides
		}
		if err != nil {
			return MarkKey{}, none, false, fmt.Errorf("read the backup's task: %w", err)
		}
		succeeded, done, ended := taskOutcome(th)
		if !done || !succeeded {
			continue
		}
		found, waiting, err := e.candidatesFor(ctx, r, ended)
		if err != nil {
			return MarkKey{}, none, false, err
		}
		if !waiting && len(found) == 1 {
			return MarkKey{found[0].Storage, found[0].Key.Node, found[0].Key.Volid}, r, true, nil
		}
	}
	return MarkKey{}, none, false, nil
}

// Running is the machine's open backup.
type Running struct {
	StartedAt time.Time
	Scheduled bool
}

// Summary is the listing's own_backups numbers: how many portal-made backups are present, the limit,
// the Back up now requests left today, and the open backup if there is one.
type Summary struct {
	Count     int
	Limit     int
	LeftToday int
	Running   *Running
	// LastFailure is the machine's newest backup when it failed; nil once a later one ran or runs.
	LastFailure *Failure
}

// Failure is a backup that failed.
type Failure struct {
	At        time.Time
	Scheduled bool
}

// Summarize reads the machine's Summary.
func (e *Engine) Summarize(ctx context.Context, machineID uuid.UUID) (Summary, error) {
	m, err := e.q.GetPortalMachineBackupState(ctx, machineID)
	if err != nil {
		return Summary{}, fmt.Errorf("read the machine: %w", err)
	}
	rows, err := e.q.ListPortalBackupsOfMachine(ctx, db.ListPortalBackupsOfMachineParams{MachineID: machineID, States: []string{statePresent}})
	if err != nil {
		return Summary{}, fmt.Errorf("list the machine's portal backups: %w", err)
	}
	manual, err := e.q.CountManualPortalBackupsSince(ctx, db.CountManualPortalBackupsSinceParams{MachineID: machineID, Since: e.now().Add(-24 * time.Hour)})
	if err != nil {
		return Summary{}, fmt.Errorf("count today's backups: %w", err)
	}
	s := Summary{Count: len(rows), Limit: int(m.BackupLimit), LeftToday: max(0, ManualPerDay-int(manual))}
	open, err := e.q.GetOpenPortalBackupOfMachine(ctx, machineID)
	switch {
	case err == nil:
		s.Running = &Running{StartedAt: open.CreatedAt, Scheduled: open.Scheduled}
	case !errors.Is(err, pgx.ErrNoRows):
		return Summary{}, fmt.Errorf("read the open backup: %w", err)
	}
	newest, err := e.q.GetNewestPortalBackupOfMachine(ctx, machineID)
	switch {
	case err == nil:
		if newest.State == stateFailed {
			s.LastFailure = &Failure{At: newest.CreatedAt, Scheduled: newest.Scheduled}
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return Summary{}, fmt.Errorf("read the newest backup: %w", err)
	}
	return s, nil
}
