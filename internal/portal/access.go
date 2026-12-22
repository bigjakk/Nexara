package portal

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Querier is the queries Load uses.
type Querier interface {
	GetPortalAccess(ctx context.Context, arg db.GetPortalAccessParams) (db.GetPortalAccessRow, error)
	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	AdoptPortalMachineUID(ctx context.Context, arg db.AdoptPortalMachineUIDParams) (int64, error)
	ReanchorPortalMachineFirstSeen(ctx context.Context, arg db.ReanchorPortalMachineFirstSeenParams) (int64, error)
	DetachPortalMachine(ctx context.Context, arg db.DetachPortalMachineParams) (int64, error)
	MarkPortalMachineReviewNeeded(ctx context.Context, arg db.MarkPortalMachineReviewNeededParams) (int64, error)
	// GetPortalRestoreState is the machine's open restore, else its latest, an earlier owner's included:
	// pgx.ErrNoRows for none.
	GetPortalRestoreState(ctx context.Context, machineID uuid.UUID) (db.GetPortalRestoreStateRow, error)
}

// Restore is what a machine shows of its restore: the open one, else the latest. State is the
// row's (checking, dispatching, running, finalizing, done or failed) and Outcome its result once it
// ended, "" before.
type Restore struct {
	State      string
	Outcome    string
	StartedAt  time.Time
	BackupTime time.Time
	Open       bool
	// FirewallOK is set when finalize verified the guest's firewall equal to what it was before.
	FirewallOK bool
}

// GuestWindow names a guest row (vms.id) and the earliest time its metrics may be shown
// from: the record's handover.
type GuestWindow struct {
	VMID      uuid.UUID
	NotBefore time.Time
}

// Access is what one person may do with one machine right now.
type Access struct {
	MachineID uuid.UUID
	// ClusterID is the record's cluster. Never part of an answer: the portal socket's
	// feeder uses it to tell which cluster's events touch the machine.
	ClusterID   uuid.UUID
	GuestType   string
	DisplayName string // the name stored at handover (filled in once if blank then), for a machine whose guest is not available
	IsOwner     bool
	Permissions []Permission // the member's stored set, normalized
	Suspended   bool
	State       State

	HandedOverAt time.Time // when the current owner's tenure began
	MovedAt      time.Time // when the handover last followed the guest to another cluster; zero: never

	SnapshotLimit   int  // the record's own limit
	PeopleLimit     int  // the most people besides the owner
	MemorySnapshots bool // whether the record allows snapshots with memory
	RestoreLimit    int  // the record's restores a day; 0 turns them off
	BackupLimit     int  // the backups made in the portal it keeps; 0 turns them off
	// RestoreAttention is set while a restore left the machine needing staff (restore_attention_at).
	RestoreAttention bool
	// ProviderTold is set once staff were sent a notice of the flag (or, when it is cleared, of this restore).
	ProviderTold bool

	// Restore is the open restore of the machine, else its latest; nil when it has had none.
	Restore *Restore

	vm     *db.Vm // set only while State is Available; read through Guest
	loaded bool   // set only by Load: a zero Access holds nothing
}

// RestoreNeedsProvider reports a machine a restore left flagged for staff: the portal does nothing
// with it until they resolve it. The one exception is a restore that failed leaving only Proxmox's
// placeholder with the firewall verified back: the customer may retry it.
func (a Access) RestoreNeedsProvider() bool {
	retryable := a.Restore != nil && a.Restore.Outcome == "failed_empty" && a.Restore.FirewallOK
	return a.RestoreAttention && !retryable
}

// Gone reports a container that a failed restore removed from Proxmox, until staff resolve that restore.
func (a Access) Gone() bool {
	return a.RestoreAttention && a.Restore != nil && a.Restore.Outcome == "failed_gone"
}

// RestoreOpen reports whether a restore of the machine is open: every action that would collide
// with it answers restore_running.
func (a Access) RestoreOpen() bool { return a.Restore != nil && a.Restore.Open }

// HistoryFrom is the earliest time of anything read by the guest's VMID or row that the
// portal shows: the tenure, or the move that gave the machine a VMID another guest may
// have held during it.
func (a Access) HistoryFrom() time.Time {
	if a.MovedAt.After(a.HandedOverAt) {
		return a.MovedAt
	}
	return a.HandedOverAt
}

// Guest returns the guest's row, only once its identity is confirmed.
func (a Access) Guest() (*db.Vm, error) {
	if a.State != Available || a.vm == nil {
		return nil, ErrUnavailable
	}
	return a.vm, nil
}

// Load resolves a person's access to a machine and settles the record's
// identity against the guest, applying the side effect Decide asks for. It
// returns ErrNoAccess when the person has no part in the machine or the guest
// is a different one (the record is detached then). A query error comes back
// wrapped, never as ErrNoAccess.
func Load(ctx context.Context, q Querier, userID, machineID uuid.UUID) (Access, error) {
	row, err := q.GetPortalAccess(ctx, db.GetPortalAccessParams{UserID: userID, MachineID: machineID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Access{}, ErrNoAccess
	}
	if err != nil {
		return Access{}, fmt.Errorf("portal access: %w", err)
	}

	var guest *Guest
	vm, err := q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: row.ClusterID, Vmid: row.Vmid})
	switch {
	case err == nil:
		guest = GuestOf(vm)
	case !errors.Is(err, pgx.ErrNoRows):
		return Access{}, fmt.Errorf("portal guest: %w", err)
	}
	// Read last: a restore that changed the guest above is open or ended here, not still to come.
	rs, err := q.GetPortalRestoreState(ctx, row.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Access{}, fmt.Errorf("portal restore state: %w", err)
	}
	restored := err == nil

	d := Decide(Record{
		PveUID:         row.PveUid,
		GuestFirstSeen: row.GuestFirstSeen,
		GuestType:      row.GuestType,
		ReviewNeeded:   row.ReviewNeededAt.Valid,
		RestoreOpen:    rs.IsOpen,
		RestoreFlagged: row.RestoreAttentionAt.Valid,
		RestoreOutcome: rs.Outcome,
	}, guest)
	// While the guest is on its way to another cluster the record is not settled against the
	// old place, and once the job is over whatever is listed there is not the customer's.
	if moving := row.MoveJobStatus; moving != "" {
		if d.Detach || moving == "completed" || moving == "failed" {
			d = Decision{State: Unavailable}
		}
		d = Decision{State: d.State}
	}

	switch {
	case d.Detach:
		n, err := q.DetachPortalMachine(ctx, db.DetachPortalMachineParams{ID: row.ID, ExpectedPveUid: row.PveUid, ExpectedFirstSeen: row.GuestFirstSeen})
		if err != nil {
			return Access{}, fmt.Errorf("portal detach: %w", err)
		}
		if n == 1 {
			return Access{}, &DetachedError{
				MachineID: row.ID, ClusterID: row.ClusterID, Vmid: row.Vmid, Rule: d.Rule,
				OldUID: row.PveUid, NewUID: guest.UID, OldType: row.GuestType, NewType: guest.Type,
			}
		}
		return Access{}, ErrNoAccess
	case d.AdoptUID != "":
		if _, err := q.AdoptPortalMachineUID(ctx, db.AdoptPortalMachineUIDParams{ID: row.ID, PveUid: d.AdoptUID, ExpectedFirstSeen: row.GuestFirstSeen}); err != nil {
			return Access{}, fmt.Errorf("portal adopt uid: %w", err)
		}
	case d.Reanchor:
		if _, err := q.ReanchorPortalMachineFirstSeen(ctx, db.ReanchorPortalMachineFirstSeenParams{ID: row.ID, GuestFirstSeen: guest.CreatedAt, ExpectedPveUid: row.PveUid}); err != nil {
			return Access{}, fmt.Errorf("portal reanchor: %w", err)
		}
	case d.MarkReview:
		if _, err := q.MarkPortalMachineReviewNeeded(ctx, db.MarkPortalMachineReviewNeededParams{ID: row.ID, ExpectedPveUid: row.PveUid, ExpectedFirstSeen: row.GuestFirstSeen}); err != nil {
			return Access{}, fmt.Errorf("portal mark review: %w", err)
		}
	}

	a := Access{
		MachineID:   row.ID,
		ClusterID:   row.ClusterID,
		GuestType:   row.GuestType,
		DisplayName: row.DisplayName,
		IsOwner:     row.IsOwner,
		Permissions: normalizeStored(row.MemberPermissions),
		Suspended:   row.SuspendedAt.Valid,
		State:       d.State,

		HandedOverAt: row.TenureStartedAt,
		MovedAt:      row.MovedAt.Time,

		SnapshotLimit:    int(row.SnapshotLimit),
		PeopleLimit:      int(row.PeopleLimit),
		MemorySnapshots:  row.MemorySnapshots,
		RestoreLimit:     int(row.RestoreLimit),
		BackupLimit:      int(row.BackupLimit),
		RestoreAttention: row.RestoreAttentionAt.Valid,
		loaded:           true,
	}
	if restored && !rs.FormerOwners {
		a.Restore = &Restore{State: rs.State, Outcome: rs.Outcome, StartedAt: rs.CreatedAt, BackupTime: rs.BackupTime, Open: rs.IsOpen, FirewallOK: rs.FirewallOk}
	}
	a.ProviderTold = providerTold(row.RestoreAttentionAt, row.RestoreAttentionNotifiedAt, a.Restore)
	if d.State == Available {
		a.vm = &vm
	}
	return a, nil
}

// providerTold reports a notice of the current flag; told is the time of the flag that was told.
// Once staff clear the flag it stays true only for the restore that was told: its flag was set when
// it ended, so after it began, and before any later one did.
func providerTold(flag, told pgtype.Timestamptz, r *Restore) bool {
	if !told.Valid {
		return false
	}
	if flag.Valid {
		return told.Time.Equal(flag.Time)
	}
	return r != nil && !told.Time.Before(r.StartedAt)
}

// Holds reports whether the person holds p: machine.read always, an owner
// every checkbox permission, a member their stored set. A permission outside
// the vocabulary is held by nobody, and a zero Access holds nothing.
func (a Access) Holds(p Permission) bool {
	if !a.loaded {
		return false
	}
	if p == MachineRead {
		return true
	}
	if !slices.Contains(checkbox, p) {
		return false
	}
	return a.IsOwner || slices.Contains(a.Permissions, p)
}

// Effective is the set to show as the person's own: every checkbox permission
// for an owner, the stored set for a member.
func (a Access) Effective() []Permission {
	if !a.loaded {
		return []Permission{}
	}
	if a.IsOwner {
		return Checkbox()
	}
	return slices.Clone(a.Permissions)
}

// Allow checks that p may be used now: held, and for anything that is not a
// read, the machine neither suspended nor unavailable.
func (a Access) Allow(p Permission) error {
	if !a.Holds(p) {
		return ErrForbidden
	}
	// Removing a person only takes access away, so it works on a suspended or unavailable
	// machine as a read does (a member leaving is a read already).
	if IsRead(p) || p == UserDelete {
		return nil
	}
	if a.Suspended {
		return ErrSuspended
	}
	if a.State != Available {
		return ErrUnavailable
	}
	return nil
}
