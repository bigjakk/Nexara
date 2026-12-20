// Package portaltest is the canned portal data both the handlers' tests and the
// API route sweeps run on: one Directory, whose Load is the real portal.Load over
// canned rows, because only that can build a loaded portal.Access. Test support;
// nothing in production imports it.
package portaltest

import (
	"context"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// T0 is the guest's creation time and the record's guest_first_seen.
var T0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// Backend values the canned guest carries and no portal response may echo.
var (
	ClusterID = uuid.MustParse("00000000-0000-4000-8000-0000000000c1")
	NodeID    = uuid.MustParse("00000000-0000-4000-8000-0000000000d1")
)

const (
	// Vmid is a VMID that appears in no id, timestamp or size a body could carry.
	Vmid = 987654321
	Pool = "pool-sentinel"
	Tags = "tag-sentinel"
	HA   = "ha-sentinel"
)

// Machine is one record and the guest on its VMID. VM nil is "no such guest"; Err is
// what the access lookup answers when set.
type Machine struct {
	Row db.GetPortalAccessRow
	VM  *db.Vm
	Err error
	// Restore is what the restore-state read answers; nil is "no restore" (pgx.ErrNoRows).
	Restore *db.GetPortalRestoreStateRow
}

// Directory is a handlers.PortalDirectory over canned machines. Its reads may run on
// several goroutines (the portal socket's feeder builds rooms in parallel); a test
// changes its fields only between them.
type Directory struct {
	// mu guards the fields the reads record into.
	mu sync.Mutex

	On         bool
	EnabledErr error
	// AdmitAny makes an id nobody added the caller's own available machine, for a
	// sweep that sends ids it made up.
	AdmitAny bool
	Machines map[uuid.UUID]*Machine
	Order    []uuid.UUID
	Audits   []*portal.DetachedError
	// Opened records MarkOpened's machines; OpenedErr is what it answers.
	Opened    []uuid.UUID
	OpenedErr error
	// SampleRows and HistoryRows are the metric rows by guest row id (Machine.VM.ID),
	// newest first; UsageErr is what both reads answer when set.
	SampleRows  map[uuid.UUID][]db.ListPortalVMLatestSamplesRow
	HistoryRows map[uuid.UUID][]db.GetPortalVMHistoryRow
	UsageErr    error
	// Windows and HistoryNotBefore are what the last reads were bounded by.
	Windows          []portal.GuestWindow
	HistoryNotBefore time.Time
}

// NewMachine is an available machine the caller owns.
func NewMachine(id uuid.UUID) *Machine {
	return &Machine{
		Row: db.GetPortalAccessRow{
			ID: id, ClusterID: ClusterID, Vmid: Vmid, GuestType: "qemu", PveUid: "uid-1",
			GuestFirstSeen: T0, IsOwner: true, SnapshotLimit: 3, PeopleLimit: 5, MemorySnapshots: true, RestoreLimit: 3, BackupLimit: 3,
		},
		VM: &db.Vm{
			ID: uuid.New(), ClusterID: ClusterID, NodeID: NodeID, Vmid: Vmid, Name: "linux01", Type: "qemu", Status: "running",
			Uid: "uid-1", CreatedAt: T0, CpuCount: 2, MemTotal: 2 << 30, DiskTotal: 20 << 30, Uptime: 99,
			Ostype: "l26", Pool: Pool, Tags: Tags, HaState: HA,
		},
	}
}

// Add puts a new available, owned machine in the directory and returns it.
func (d *Directory) Add() (uuid.UUID, *Machine) {
	id := uuid.New()
	m := NewMachine(id)
	if d.Machines == nil {
		d.Machines = map[uuid.UUID]*Machine{}
	}
	d.Machines[id] = m
	d.Order = append(d.Order, id)
	return id, m
}

func (d *Directory) Enabled(context.Context) (bool, error) { return d.On, d.EnabledErr }

func (d *Directory) Load(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error) {
	return portal.Load(ctx, querier{d}, userID, machineID)
}

func (d *Directory) MarkOpened(_ context.Context, machineID, _ uuid.UUID) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Opened = append(d.Opened, machineID)
	return d.OpenedErr
}

func (d *Directory) AuditDetached(_ fiber.Ctx, _ uuid.UUID, e *portal.DetachedError) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Audits = append(d.Audits, e)
}

func (d *Directory) ListMachines(context.Context, uuid.UUID) ([]db.ListPortalMachinesForUserRow, error) {
	rows := make([]db.ListPortalMachinesForUserRow, 0, len(d.Order))
	for _, id := range d.Order {
		rows = append(rows, db.ListPortalMachinesForUserRow{ID: id})
	}
	return rows, nil
}

func (d *Directory) CountMachines(context.Context, uuid.UUID) (int64, error) {
	return int64(len(d.Order)), nil
}

func (d *Directory) LatestSamples(_ context.Context, guests []portal.GuestWindow, _ time.Time) ([]db.ListPortalVMLatestSamplesRow, error) {
	var rows []db.ListPortalVMLatestSamplesRow
	d.mu.Lock()
	d.Windows = guests
	d.mu.Unlock()
	for _, g := range guests {
		rows = append(rows, d.SampleRows[g.VMID]...)
	}
	return rows, d.UsageErr
}

func (d *Directory) History(_ context.Context, id uuid.UUID, _, notBefore time.Time) ([]db.GetPortalVMHistoryRow, error) {
	d.mu.Lock()
	d.HistoryNotBefore = notBefore
	d.mu.Unlock()
	return d.HistoryRows[id], d.UsageErr
}

type querier struct{ d *Directory }

func (q querier) GetPortalAccess(_ context.Context, a db.GetPortalAccessParams) (db.GetPortalAccessRow, error) {
	m, ok := q.d.Machines[a.MachineID]
	if !ok {
		if q.d.AdmitAny {
			return NewMachine(a.MachineID).Row, nil
		}
		return db.GetPortalAccessRow{}, pgx.ErrNoRows
	}
	return m.Row, m.Err
}

func (q querier) GetVMByClusterAndVmid(_ context.Context, a db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	for _, m := range q.d.Machines {
		if m.Row.ClusterID == a.ClusterID && m.Row.Vmid == a.Vmid && m.VM != nil {
			return *m.VM, nil
		}
	}
	if q.d.AdmitAny && len(q.d.Machines) == 0 {
		return *NewMachine(uuid.Nil).VM, nil
	}
	return db.Vm{}, pgx.ErrNoRows
}

func (querier) AdoptPortalMachineUID(context.Context, db.AdoptPortalMachineUIDParams) (int64, error) {
	return 1, nil
}

func (querier) ReanchorPortalMachineFirstSeen(context.Context, db.ReanchorPortalMachineFirstSeenParams) (int64, error) {
	return 1, nil
}

func (querier) DetachPortalMachine(context.Context, db.DetachPortalMachineParams) (int64, error) {
	return 1, nil
}

func (querier) MarkPortalMachineReviewNeeded(context.Context, db.MarkPortalMachineReviewNeededParams) (int64, error) {
	return 1, nil
}

func (q querier) GetPortalRestoreState(_ context.Context, machineID uuid.UUID) (db.GetPortalRestoreStateRow, error) {
	if m, ok := q.d.Machines[machineID]; ok && m.Restore != nil {
		return *m.Restore, nil
	}
	return db.GetPortalRestoreStateRow{}, pgx.ErrNoRows
}
