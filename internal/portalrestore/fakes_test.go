package portalrestore

import (
	"context"
	"slices"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// fakeDB is the engine's database in memory: restore rows, the machines flagged and the audit rows.
type fakeDB struct {
	mu        sync.Mutex
	rows      []db.ListOpenPortalRestoresRow
	attention map[uuid.UUID]bool
	audit     []db.InsertAuditLogParams
	fwChanges int64
	nodeName  string
	fwOK      map[uuid.UUID]bool // the machines whose settled restore verified the firewall
}

func (f *fakeDB) ListOpenPortalRestores(context.Context) ([]db.ListOpenPortalRestoresRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rows), nil
}

func (f *fakeDB) find(id uuid.UUID, from string) *db.ListOpenPortalRestoresRow {
	for i := range f.rows {
		if f.rows[i].ID == id && f.rows[i].State == from {
			return &f.rows[i]
		}
	}
	return nil
}

func (f *fakeDB) AdvancePortalRestore(_ context.Context, a db.AdvancePortalRestoreParams) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.find(a.ID, a.FromState)
	if r == nil {
		return uuid.Nil, pgx.ErrNoRows
	}
	r.State = a.ToState
	return r.ID, nil
}

func (f *fakeDB) SettlePortalRestore(_ context.Context, a db.SettlePortalRestoreParams) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.find(a.ID, a.FromState)
	if r == nil {
		return uuid.Nil, pgx.ErrNoRows
	}
	r.State, r.Outcome = a.ToState, a.Outcome
	if f.fwOK == nil {
		f.fwOK = map[uuid.UUID]bool{}
	}
	f.fwOK[r.MachineID] = a.FirewallOk
	return r.ID, nil
}

func (f *fakeDB) DeleteStalePortalRestoreClaim(_ context.Context, a db.DeleteStalePortalRestoreClaimParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.ID == a.ID && r.State == "checking" && r.CreatedAt.Before(a.Before) {
			f.rows = slices.Delete(f.rows, i, i+1)
			return 1, nil
		}
	}
	return 0, nil
}

func (f *fakeDB) RecordPortalRestoreTaskEndByID(_ context.Context, a db.RecordPortalRestoreTaskEndByIDParams) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.find(a.ID, "running")
	if r == nil || r.TaskEndedAt.Valid {
		return uuid.Nil, pgx.ErrNoRows
	}
	r.TaskEndedAt, r.TaskStatus = pgtype.Timestamptz{Time: a.EndedAt, Valid: true}, a.TaskStatus
	return r.ID, nil
}

func (f *fakeDB) SettlePortalRestoreFlagged(ctx context.Context, a db.SettlePortalRestoreFlaggedParams) (uuid.UUID, error) {
	id, err := f.SettlePortalRestore(ctx, db.SettlePortalRestoreParams(a))
	if err != nil {
		return id, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.ID == id {
			f.attention[r.MachineID] = true
		}
	}
	return id, nil
}

func (f *fakeDB) CountGuestFirewallChangesSince(context.Context, db.CountGuestFirewallChangesSinceParams) (int64, error) {
	return f.fwChanges, nil
}

func (f *fakeDB) GetVMByClusterAndVmid(context.Context, db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	return db.Vm{NodeID: uuid.New()}, nil
}

func (f *fakeDB) GetNode(context.Context, uuid.UUID) (db.Node, error) {
	return db.Node{Name: f.nodeName}, nil
}

func (f *fakeDB) InsertAuditLog(_ context.Context, a db.InsertAuditLogParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audit = append(f.audit, a)
	return nil
}

func (f *fakeDB) actions() []string {
	out := make([]string, 0, len(f.audit))
	for _, a := range f.audit {
		out = append(out, a.Action)
	}
	return out
}
