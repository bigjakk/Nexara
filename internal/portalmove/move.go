// Package portalmove takes a customer's handover along when a migration moves their guest to
// another cluster: it settles the pending rows of portal_moves once their job is over. The guest
// is found on the target by the record's Proxmox identity and the VMID the job sent it to, never
// by the VMID alone.
package portalmove

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The audit actions, on the portal machine.
const (
	actionMoved  = "portal_machine_moved"
	actionFailed = "portal_machine_move_failed"
)

// The states a move is settled in, and why.
const (
	stateMoved   = "moved"
	stateFailed  = "failed"
	stateDropped = "dropped"

	reasonCancelled = "cancelled"
	reasonNotMoved  = "not_moved"       // the guest never left, or is back
	reasonBothSides = "on_both_sides"   // a failed job left the guest on both
	reasonNotFound  = "guest_not_found" // it was not seen on the target in time
	reasonOccupied  = "target_occupied" // another handover already holds the guest's new place
	reasonChanged   = "record_changed"  // not the handover that was decided on
	reasonDetached  = "detached"
	reasonBusy      = "busy" // a restore stayed open
)

// Proxmox's locks on a migration's two sides. Any other lock (a backup, a snapshot, a
// hibernation) says nothing about one.
const (
	// settleLimit bounds what a request waits for before it plans another move.
	settleLimit = 5 * time.Second

	lockMigrate = "migrate"
	lockCreate  = "create" // the target's, while it is being received
)

// Mover settles the moves of handovers.
type Mover struct {
	pool   *pgxpool.Pool
	q      *db.Queries
	pub    audit.Publisher
	logger *slog.Logger
	now    func() time.Time
}

// New creates the mover. pub may be nil.
func New(pool *pgxpool.Pool, q *db.Queries, pub audit.Publisher, logger *slog.Logger) *Mover {
	return &Mover{pool: pool, q: q, pub: pub, logger: logger, now: time.Now}
}

// Run is one pass over every pending move.
func (m *Mover) Run(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			m.logger.Error("portal move pass panicked", "panic", r)
		}
	}()
	ids, err := m.q.ListPendingPortalMoves(ctx)
	if err != nil {
		m.logger.Warn("portal move: listing the moves failed", "error", err)
		return
	}
	m.settleAll(ctx, ids)
}

// SettleFor settles, now, the pending moves into this guest and the own pending move of the
// machine handed over there, so that a migration of it is planned from where the handover is
// by then. held reports that one still stands in the way (HasHeldPortalMove).
func (m *Mover) SettleFor(ctx context.Context, clusterID uuid.UUID, vmid int32) (held bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, settleLimit)
	defer cancel()
	ids, err := m.q.ListPendingPortalMovesFor(ctx, db.ListPendingPortalMovesForParams{ClusterID: clusterID, Vmid: vmid})
	if err != nil {
		return false, fmt.Errorf("list the moves: %w", err)
	}
	for _, id := range ids {
		if err := m.settleOne(ctx, id); err != nil {
			return false, fmt.Errorf("settle the move %s: %w", id, err)
		}
	}
	held, err = m.q.HasHeldPortalMove(ctx, db.HasHeldPortalMoveParams{ClusterID: clusterID, Vmid: vmid})
	if err != nil {
		return false, fmt.Errorf("read the moves: %w", err)
	}
	return held, nil
}

func (m *Mover) settleAll(ctx context.Context, ids []uuid.UUID) {
	for _, id := range ids {
		if err := m.settleOne(ctx, id); err != nil {
			m.logger.Warn("portal move: a move was not settled", "move_id", id, "error", err)
		}
	}
}

// settleOne is one move in one transaction; its audit entries are announced once that commits.
func (m *Mover) settleOne(ctx context.Context, id uuid.UUID) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // a no-op once committed
	announce, err := m.settle(ctx, m.q.WithTx(tx), id)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	for _, a := range announce {
		a()
	}
	return nil
}

// settle gathers what decide needs of one pending move and carries out its answer.
func (m *Mover) settle(ctx context.Context, q *db.Queries, id uuid.UUID) ([]func(), error) {
	move, err := q.LockPendingPortalMove(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock the move: %w", err)
	}
	end := func(state, reason string) error {
		if err := q.SettlePortalMove(ctx, db.SettlePortalMoveParams{ID: move.ID, State: state, Reason: reason}); err != nil {
			return fmt.Errorf("settle the move: %w", err)
		}
		return nil
	}
	switch move.JobStatus {
	case "completed", "failed": // a restart ends a job as failed although Proxmox goes on
	case "cancelled":
		return nil, end(stateDropped, reasonCancelled)
	default:
		return nil, nil
	}
	rec, err := q.LockPortalMoveMachine(ctx, move.MachineID)
	if err != nil {
		return nil, fmt.Errorf("lock the record: %w", err)
	}

	details := map[string]any{
		"machine_id": rec.ID.String(), "job_id": move.JobID.String(), "decided_by": move.DecidedBy.String(),
		"from_cluster_id": move.SourceClusterID.String(), "to_cluster_id": move.TargetClusterID.String(),
		"from_vmid": move.SourceVmid,
	}
	if move.TargetVmid.Valid {
		details["to_vmid"] = move.TargetVmid.Int32
	}
	// record files an entry on each of the two clusters, with that cluster's VMID.
	record := func(action string) ([]func(), error) {
		var out []func()
		for _, at := range []struct {
			cluster uuid.UUID
			vmid    any
		}{{move.SourceClusterID, move.SourceVmid}, {move.TargetClusterID, details["to_vmid"]}} {
			details["vmid"] = at.vmid
			raw, _ := json.Marshal(details)
			announce, err := audit.WriteDeferred(ctx, q, m.pub, db.InsertAuditLogParams{
				ClusterID: pgtype.UUID{Bytes: at.cluster, Valid: true}, UserID: pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
				ResourceType: "portal_machine", ResourceID: rec.ID.String(), Action: action, Details: raw,
			})
			if err != nil {
				return nil, fmt.Errorf("audit: %w", err)
			}
			out = append(out, announce)
		}
		return out, nil
	}
	found, guest, err := m.gather(ctx, q, move, rec)
	if err != nil {
		return nil, err
	}
	v := decide(found)
	switch v.act {
	case actMove:
		movedAt := m.now()
		if move.CompletedAt.Valid {
			// The VMID was free until the migration, so the job's end bounds what it may show.
			movedAt = move.CompletedAt.Time
		}
		if _, err := q.MovePortalMachine(ctx, db.MovePortalMachineParams{
			ID: rec.ID, ClusterID: move.TargetClusterID, Vmid: guest.Vmid, GuestFirstSeen: guest.CreatedAt, MovedAt: movedAt,
		}); err != nil {
			return nil, fmt.Errorf("move the record: %w", err)
		}
		if err := end(stateMoved, ""); err != nil {
			return nil, err
		}
		return record(actionMoved)
	case actDrop:
		if err := end(stateDropped, v.reason); err != nil {
			return nil, err
		}
		if found.failed {
			return nil, nil // the job's own failure says it
		}
		if err := q.SetPortalMachineMovedAt(ctx, db.SetPortalMachineMovedAtParams{ID: rec.ID, MovedAt: found.backAt}); err != nil {
			return nil, fmt.Errorf("start the history again: %w", err)
		}
		details["reason"] = v.reason
		return record(actionFailed)
	case actFail: // the record is left for staff to look at
		if err := q.MarkPortalMoveFailed(ctx, rec.ID); err != nil {
			return nil, fmt.Errorf("mark the record for review: %w", err)
		}
		if err := end(stateFailed, v.reason); err != nil {
			return nil, err
		}
		details["reason"] = v.reason
		return record(actionFailed)
	default:
		return nil, nil
	}
}

// gather reads the facts of a move whose job is over, under the record's lock. guest is the
// one on the target, when it is there or arriving.
func (m *Mover) gather(ctx context.Context, q *db.Queries, move db.LockPendingPortalMoveRow, rec db.PortalMachine) (facts, db.Vm, error) {
	f := facts{failed: move.JobStatus == "failed"}
	switch {
	case rec.DetachedAt.Valid:
		f.changed = reasonDetached
	case !rec.OwnerID.Valid || uuid.UUID(rec.OwnerID.Bytes) != move.OwnerID || rec.PveUid != move.PveUid ||
		rec.ClusterID != move.SourceClusterID || rec.Vmid != move.SourceVmid:
		f.changed = reasonChanged
	}
	ended := move.CompletedAt.Time
	if !move.CompletedAt.Valid {
		ended = m.now()
	}
	f.age = m.now().Sub(ended)

	var err error
	if f.readTarget, err = q.HasClusterBeenReadSince(ctx, db.HasClusterBeenReadSinceParams{ClusterID: move.TargetClusterID, Since: ended}); err != nil {
		return f, db.Vm{}, fmt.Errorf("read the target's inventory: %w", err)
	}
	if f.readSrc, err = q.HasClusterBeenReadSince(ctx, db.HasClusterBeenReadSinceParams{ClusterID: move.SourceClusterID, Since: ended}); err != nil {
		return f, db.Vm{}, fmt.Errorf("read the source's inventory: %w", err)
	}
	guest, listed, err := listedOnTarget(ctx, q, move, rec.GuestType)
	if err != nil {
		return f, db.Vm{}, err
	}
	switch {
	case listed && (guest.LockState == lockMigrate || guest.LockState == lockCreate):
		f.target = targetArriving
	case listed:
		f.target = targetThere
	}
	source, err := q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: move.SourceClusterID, Vmid: move.SourceVmid})
	gone := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !gone {
		return f, db.Vm{}, fmt.Errorf("read the source: %w", err)
	}
	switch {
	case !f.readSrc:
		f.source = sourceUnknown
	case gone || source.Type != rec.GuestType:
		f.source = sourceGone
	case source.Uid == "":
		f.source = sourceUnknown
	case source.Uid != move.PveUid:
		f.source = sourceGone
	case source.LockState == lockMigrate && source.Status == "running":
		f.source = sourceMoving
	case source.LockState == lockMigrate:
		f.source = sourceLeft
	default:
		f.source = sourceHere
		f.back, f.backAt = source.CreatedAt.After(ended), source.CreatedAt
		f.stillThere = source.LastSeenAt.Sub(ended) >= lateStart
	}
	if listed {
		occupant, err := q.LockActivePortalMachineByGuest(ctx, db.LockActivePortalMachineByGuestParams{ClusterID: move.TargetClusterID, Vmid: guest.Vmid})
		switch {
		case err == nil:
			f.occupied = true
			if f.leaving, err = q.HasPendingPortalMove(ctx, occupant.ID); err != nil {
				return f, db.Vm{}, fmt.Errorf("read the occupant's move: %w", err)
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return f, db.Vm{}, fmt.Errorf("read the new place: %w", err)
		}
	}
	// A restore of the old place finishes there first. Its claim takes the record's row lock,
	// held here, so none starts under the move.
	restores, err := q.CountOpenPortalRestoresOfMachine(ctx, rec.ID)
	if err != nil {
		return f, db.Vm{}, fmt.Errorf("count the open restores: %w", err)
	}
	f.restoreOpen = restores > 0
	return f, guest, nil
}

// listedOnTarget is the guest the target lists with the decided identity and kind at the VMID
// the job sent it to. A guest with that identity anywhere else there is not it.
func listedOnTarget(ctx context.Context, q *db.Queries, move db.LockPendingPortalMoveRow, guestType string) (db.Vm, bool, error) {
	if !move.TargetVmid.Valid {
		return db.Vm{}, false, nil
	}
	guests, err := q.ListGuestsByUID(ctx, db.ListGuestsByUIDParams{ClusterID: move.TargetClusterID, Uid: move.PveUid, Type: guestType})
	if err != nil {
		return db.Vm{}, false, fmt.Errorf("look for the guest: %w", err)
	}
	for _, g := range guests {
		if g.Vmid == move.TargetVmid.Int32 && !g.Template { // a template cannot be handed over
			return g, true, nil
		}
	}
	return db.Vm{}, false, nil
}
