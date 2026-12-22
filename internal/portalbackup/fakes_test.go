package portalbackup

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// fakeDB is the engine's database in memory. Each method does what its query does, on the points the
// engine relies on: the compare-and-set on state, the unique indexes of migration 000185, the facts join.
type fakeDB struct {
	mu  sync.Mutex
	now func() time.Time

	machines     map[uuid.UUID]*db.LockPortalMachineForBackupRow
	target       map[uuid.UUID]string
	openRestores map[uuid.UUID]int64
	backups      []*db.PortalBackup
	facts        []db.BackupFact
	archives     []db.ListPortalBackupArchiveCandidatesRow
	vm           db.Vm
	nodes        []db.Node
	pools        []db.StoragePool
	tasks        map[string]db.TaskHistory
	gone         []uuid.UUID
	afterList    func()                               // runs once, as the machine's backups have been listed
	noted        []db.ListPortalBackupNotedVolumesRow // the backups whose notes are the portal's
	due          []db.ListDuePortalBackupMachinesRow

	audit    []db.InsertAuditLogParams
	taskRows []db.InsertTaskHistoryParams
	advanced []db.AdvancePortalBackupNextParams
}

func (f *fakeDB) get(id uuid.UUID) *db.PortalBackup {
	for _, b := range f.backups {
		if b.ID == id {
			return b
		}
	}
	return nil
}

func (f *fakeDB) touch(b *db.PortalBackup) { b.UpdatedAt = f.now() }

func (f *fakeDB) HasPendingPortalMove(context.Context, uuid.UUID) (bool, error) { return false, nil }

func (f *fakeDB) LockPortalMachineForBackup(_ context.Context, id uuid.UUID) (db.LockPortalMachineForBackupRow, error) {
	m := f.machines[id]
	if m == nil {
		return db.LockPortalMachineForBackupRow{}, pgx.ErrNoRows
	}
	return *m, nil
}

func (f *fakeDB) GetPortalMachineBackupState(ctx context.Context, id uuid.UUID) (db.GetPortalMachineBackupStateRow, error) {
	m, err := f.LockPortalMachineForBackup(ctx, id)
	return db.GetPortalMachineBackupStateRow(m), err
}

func (f *fakeDB) LockPortalBackupCluster(context.Context, string) error { return nil }

func (f *fakeDB) GetPortalBackupTarget(_ context.Context, cluster uuid.UUID) (string, error) {
	if s, ok := f.target[cluster]; ok {
		return s, nil
	}
	return "", pgx.ErrNoRows
}

func (f *fakeDB) CountOpenPortalRestoresOfMachine(_ context.Context, id uuid.UUID) (int64, error) {
	return f.openRestores[id], nil
}

func (f *fakeDB) GetLastScheduledPortalBackupDue(_ context.Context, id uuid.UUID) (time.Time, error) {
	var last time.Time
	for _, b := range f.backups {
		slot := b.CreatedAt
		if b.DueAt.Valid {
			slot = b.DueAt.Time
		}
		if b.MachineID == id && b.Scheduled && !b.CreatedAt.Before(f.machines[id].TenureStartedAt) && slot.After(last) {
			last = slot
		}
	}
	if last.IsZero() {
		return last, pgx.ErrNoRows
	}
	return last, nil
}

func (f *fakeDB) count(match func(*db.PortalBackup) bool) int64 {
	var n int64
	for _, b := range f.backups {
		if match(b) {
			n++
		}
	}
	return n
}

func open(b *db.PortalBackup) bool { return b.State == "starting" || b.State == "running" }

func (f *fakeDB) CountOpenPortalBackupsOfMachine(_ context.Context, id uuid.UUID) (int64, error) {
	return f.count(func(b *db.PortalBackup) bool { return b.MachineID == id && open(b) }), nil
}

func (f *fakeDB) CountManualPortalBackupsSince(_ context.Context, a db.CountManualPortalBackupsSinceParams) (int64, error) {
	return f.count(func(b *db.PortalBackup) bool {
		return b.MachineID == a.MachineID && !b.Scheduled && !b.CreatedAt.Before(a.Since)
	}), nil
}

func (f *fakeDB) CountOpenPortalBackupsOfCluster(_ context.Context, id uuid.UUID) (int64, error) {
	return f.count(func(b *db.PortalBackup) bool { return b.ClusterID == id && open(b) }), nil
}

func (f *fakeDB) CountOpenContainerBackupsOfOwner(_ context.Context, a db.CountOpenContainerBackupsOfOwnerParams) (int64, error) {
	return f.count(func(b *db.PortalBackup) bool {
		m := f.machines[b.MachineID]
		return m != nil && b.ClusterID == a.ClusterID && open(b) && m.GuestType == "lxc" && m.OwnerID == a.OwnerID
	}), nil
}

func (f *fakeDB) InsertPortalBackupClaim(_ context.Context, a db.InsertPortalBackupClaimParams) (db.PortalBackup, error) {
	for _, b := range f.backups {
		if b.MachineID == a.MachineID && open(b) {
			return db.PortalBackup{}, &pgconn.PgError{Code: "23505", ConstraintName: idxOneOpen}
		}
		if a.DueAt.Valid && b.MachineID == a.MachineID && b.DueAt.Valid && b.DueAt.Time.Equal(a.DueAt.Time) {
			return db.PortalBackup{}, &pgconn.PgError{Code: "23505", ConstraintName: idxSlot}
		}
	}
	b := &db.PortalBackup{ID: uuid.New(), MachineID: a.MachineID, ClusterID: a.ClusterID, Vmid: a.Vmid, Node: a.Node,
		Storage: a.Storage, Scheduled: a.Scheduled, DueAt: a.DueAt, CreatedBy: a.CreatedBy, State: "starting",
		CreatedAt: f.now(), UpdatedAt: f.now()}
	f.backups = append(f.backups, b)
	return *b, nil
}

func (f *fakeDB) DeletePortalBackupClaim(_ context.Context, id uuid.UUID) (int64, error) {
	for i, b := range f.backups {
		if b.ID == id && b.State == "starting" && b.Upid == "" {
			f.backups = slices.Delete(f.backups, i, i+1)
			return 1, nil
		}
	}
	return 0, nil
}

func (f *fakeDB) SetPortalBackupRunning(_ context.Context, a db.SetPortalBackupRunningParams) (uuid.UUID, error) {
	b := f.get(a.ID)
	if b == nil || b.State != "starting" || b.Upid != "" {
		return uuid.Nil, pgx.ErrNoRows
	}
	b.State, b.Upid = "running", a.Upid
	f.touch(b)
	return b.ID, nil
}

func (f *fakeDB) GetStoragePoolOnNode(_ context.Context, a db.GetStoragePoolOnNodeParams) (db.StoragePool, error) {
	for _, p := range f.pools {
		if p.ClusterID == a.ClusterID && p.NodeID == a.NodeID && p.Storage == a.Storage {
			return p, nil
		}
	}
	return db.StoragePool{}, pgx.ErrNoRows
}

func (f *fakeDB) ListOpenPortalBackups(context.Context) ([]db.ListOpenPortalBackupsRow, error) {
	var out []db.ListOpenPortalBackupsRow
	for _, b := range f.backups {
		if b.State != "starting" && b.State != "running" && b.State != "deleting" {
			continue
		}
		m := f.machines[b.MachineID]
		out = append(out, db.ListOpenPortalBackupsRow{ID: b.ID, MachineID: b.MachineID, ClusterID: b.ClusterID, Vmid: b.Vmid,
			Node: b.Node, Storage: b.Storage, KeyNode: b.KeyNode, Volid: b.Volid, Ctime: b.Ctime, Size: b.Size,
			Scheduled: b.Scheduled, CreatedBy: b.CreatedBy, State: b.State, Upid: b.Upid, DeleteUpid: b.DeleteUpid,
			DeletedBy: b.DeletedBy, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
			PveUid: m.PveUid, GuestType: m.GuestType, TenureStartedAt: m.TenureStartedAt, DetachedAt: m.DetachedAt})
	}
	return out, nil
}

func (f *fakeDB) FailPortalBackup(_ context.Context, a db.FailPortalBackupParams) (uuid.UUID, error) {
	b := f.get(a.ID)
	if b == nil || b.State != a.FromState {
		return uuid.Nil, pgx.ErrNoRows
	}
	b.State, b.Failure = "failed", a.Failure
	f.touch(b)
	return b.ID, nil
}

func (f *fakeDB) MarkPortalBackupPresent(_ context.Context, a db.MarkPortalBackupPresentParams) (uuid.UUID, error) {
	b := f.get(a.ID)
	if b == nil || b.State != "running" {
		return uuid.Nil, pgx.ErrNoRows
	}
	b.State, b.KeyNode, b.Volid, b.Ctime, b.Size = "present", a.KeyNode, a.Volid, a.Ctime, a.Size
	b.PresentAt, b.Rotated = pgtype.Timestamptz{Time: f.now(), Valid: true}, false
	f.touch(b)
	return b.ID, nil
}

func (f *fakeDB) ListPortalBackupVolumesInUse(_ context.Context, a db.ListPortalBackupVolumesInUseParams) ([]db.ListPortalBackupVolumesInUseRow, error) {
	var out []db.ListPortalBackupVolumesInUseRow
	for _, b := range f.backups {
		if b.ClusterID == a.ClusterID && b.Storage == a.Storage && (b.State == "present" || b.State == "deleting") {
			out = append(out, db.ListPortalBackupVolumesInUseRow{KeyNode: b.KeyNode, Volid: b.Volid})
		}
	}
	return out, nil
}

// verified is the facts join of ListPortalBackupsOfMachine and GetPortalBackupForDelete.
func (f *fakeDB) verified(b *db.PortalBackup) bool {
	m := f.machines[b.MachineID]
	if m == nil || m.PveUid == "" {
		return false
	}
	for _, x := range f.facts {
		if x.ClusterID == b.ClusterID && x.Node == b.KeyNode && x.Volid == b.Volid && x.Ctime == b.Ctime && x.Size == b.Size &&
			x.State == "ok" && x.Uid == m.PveUid && x.GuestType == m.GuestType {
			return true
		}
	}
	return false
}

func (f *fakeDB) ListPortalBackupsOfMachine(_ context.Context, a db.ListPortalBackupsOfMachineParams) ([]db.ListPortalBackupsOfMachineRow, error) {
	m := f.machines[a.MachineID]
	var rows []*db.PortalBackup
	for _, b := range f.backups {
		if b.MachineID == a.MachineID && slices.Contains(a.States, b.State) && !b.CreatedAt.Before(m.TenureStartedAt) && f.verified(b) {
			rows = append(rows, b)
		}
	}
	slices.SortFunc(rows, func(x, y *db.PortalBackup) int { return int(x.Ctime - y.Ctime) })
	if hook := f.afterList; hook != nil {
		f.afterList = nil
		hook()
	}
	out := make([]db.ListPortalBackupsOfMachineRow, 0, len(rows))
	for _, b := range rows {
		out = append(out, db.ListPortalBackupsOfMachineRow{ID: b.ID, Storage: b.Storage, KeyNode: b.KeyNode, Volid: b.Volid, Ctime: b.Ctime,
			Size: b.Size, Scheduled: b.Scheduled, CreatedBy: b.CreatedBy, State: b.State, Node: b.Node, Rotated: b.Rotated, CreatedAt: b.CreatedAt, Failure: b.Failure})
	}
	return out, nil
}

func (f *fakeDB) ListUnrotatedPortalBackups(context.Context) ([]db.ListUnrotatedPortalBackupsRow, error) {
	var out []db.ListUnrotatedPortalBackupsRow
	for _, b := range f.backups {
		if b.State == "present" && !b.Rotated {
			m := f.machines[b.MachineID]
			out = append(out, db.ListUnrotatedPortalBackupsRow{ID: b.ID, MachineID: b.MachineID, ClusterID: b.ClusterID,
				PresentAt: b.PresentAt, BackupLimit: m.BackupLimit, DetachedAt: m.DetachedAt})
		}
	}
	return out, nil
}

func (f *fakeDB) SetPortalBackupRotated(_ context.Context, id uuid.UUID) (int64, error) {
	if b := f.get(id); b != nil && b.State == "present" && !b.Rotated {
		b.Rotated = true
		f.touch(b)
		return 1, nil
	}
	return 0, nil
}

func (f *fakeDB) CountDeletingPortalBackupsOfMachine(_ context.Context, id uuid.UUID) (int64, error) {
	return f.count(func(b *db.PortalBackup) bool { return b.MachineID == id && b.State == "deleting" }), nil
}

func (f *fakeDB) GetPortalBackupForDelete(_ context.Context, a db.GetPortalBackupForDeleteParams) (db.GetPortalBackupForDeleteRow, error) {
	b := f.get(a.ID)
	if b == nil || b.MachineID != a.MachineID {
		return db.GetPortalBackupForDeleteRow{}, pgx.ErrNoRows
	}
	m := f.machines[b.MachineID]
	return db.GetPortalBackupForDeleteRow{ID: b.ID, MachineID: b.MachineID, ClusterID: b.ClusterID, Vmid: b.Vmid, Node: b.Node,
		Storage: b.Storage, KeyNode: b.KeyNode, Volid: b.Volid, Ctime: b.Ctime, Size: b.Size, State: b.State,
		CurrentTenure: !b.CreatedAt.Before(m.TenureStartedAt), Verified: f.verified(b)}, nil
}

func (f *fakeDB) ClaimPortalBackupDelete(_ context.Context, a db.ClaimPortalBackupDeleteParams) (uuid.UUID, error) {
	b := f.get(a.ID)
	if b == nil || b.State != "present" {
		return uuid.Nil, pgx.ErrNoRows
	}
	b.State, b.DeletedBy = "deleting", a.DeletedBy
	f.touch(b)
	return b.ID, nil
}

func (f *fakeDB) RevertPortalBackupDelete(_ context.Context, id uuid.UUID) (int64, error) {
	if b := f.get(id); b != nil && b.State == "deleting" {
		b.State, b.DeletedBy, b.DeleteUpid = "present", pgtype.UUID{}, ""
		f.touch(b)
		return 1, nil
	}
	return 0, nil
}

func (f *fakeDB) SetPortalBackupDeleteUPID(_ context.Context, a db.SetPortalBackupDeleteUPIDParams) (int64, error) {
	if b := f.get(a.ID); b != nil && b.State == "deleting" && b.DeleteUpid == "" {
		b.DeleteUpid = a.Upid
		f.touch(b)
		return 1, nil
	}
	return 0, nil
}

func (f *fakeDB) SettlePortalBackupDeleted(_ context.Context, a db.SettlePortalBackupDeletedParams) (int64, error) {
	if b := f.get(a.ID); b != nil && b.State == "deleting" {
		b.State, b.Failure = "deleted", a.Failure
		f.touch(b)
		return 1, nil
	}
	return 0, nil
}

func (f *fakeDB) FindPortalBackupByVolume(_ context.Context, a db.FindPortalBackupByVolumeParams) (db.FindPortalBackupByVolumeRow, error) {
	for _, b := range f.backups {
		if b.MachineID == a.MachineID && b.Storage == a.Storage && b.KeyNode == a.KeyNode && b.Volid == a.Volid &&
			(b.State == "present" || b.State == "deleting") {
			return db.FindPortalBackupByVolumeRow{ID: b.ID, State: b.State}, nil
		}
	}
	return db.FindPortalBackupByVolumeRow{}, pgx.ErrNoRows
}

func (f *fakeDB) ListGonePortalBackups(context.Context, time.Time) ([]uuid.UUID, error) {
	return f.gone, nil
}

func (f *fakeDB) MarkPortalBackupGone(_ context.Context, id uuid.UUID) (int64, error) {
	if b := f.get(id); b != nil && b.State == "present" {
		b.State, b.Failure = "deleted", "gone"
		return 1, nil
	}
	return 0, nil
}

func (f *fakeDB) ListDuePortalBackupMachines(context.Context, time.Time) ([]db.ListDuePortalBackupMachinesRow, error) {
	return f.due, nil
}

func (f *fakeDB) AdvancePortalBackupNext(_ context.Context, a db.AdvancePortalBackupNextParams) (int64, error) {
	m := f.machines[a.ID]
	if m == nil || !m.BackupNextAt.Valid || !m.BackupNextAt.Time.Equal(a.Expected) {
		return 0, nil
	}
	m.BackupNextAt = a.NextAt
	f.advanced = append(f.advanced, a)
	return 1, nil
}

func (f *fakeDB) GetNewestPortalBackupOfMachine(_ context.Context, id uuid.UUID) (db.GetNewestPortalBackupOfMachineRow, error) {
	var newest *db.PortalBackup
	for _, b := range f.backups {
		if b.MachineID == id && !b.CreatedAt.Before(f.machines[id].TenureStartedAt) && (newest == nil || b.CreatedAt.After(newest.CreatedAt)) {
			newest = b
		}
	}
	if newest == nil {
		return db.GetNewestPortalBackupOfMachineRow{}, pgx.ErrNoRows
	}
	return db.GetNewestPortalBackupOfMachineRow{State: newest.State, Scheduled: newest.Scheduled, CreatedAt: newest.CreatedAt}, nil
}

func (f *fakeDB) GetOpenPortalBackupOfMachine(_ context.Context, id uuid.UUID) (db.GetOpenPortalBackupOfMachineRow, error) {
	for _, b := range f.backups {
		if b.MachineID == id && open(b) {
			return db.GetOpenPortalBackupOfMachineRow{CreatedAt: b.CreatedAt, Scheduled: b.Scheduled}, nil
		}
	}
	return db.GetOpenPortalBackupOfMachineRow{}, pgx.ErrNoRows
}

func (f *fakeDB) GetVMByClusterAndVmid(context.Context, db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	return f.vm, nil
}

func (f *fakeDB) GetNode(_ context.Context, id uuid.UUID) (db.Node, error) {
	for _, n := range f.nodes {
		if n.ID == id {
			return n, nil
		}
	}
	return db.Node{}, pgx.ErrNoRows
}

func (f *fakeDB) ListNodesByCluster(context.Context, uuid.UUID) ([]db.Node, error) {
	return f.nodes, nil
}

func (f *fakeDB) ListStoragePoolsByCluster(context.Context, uuid.UUID) ([]db.StoragePool, error) {
	return f.pools, nil
}

func (f *fakeDB) GetTaskByUpid(_ context.Context, upid string) (db.TaskHistory, error) {
	if t, ok := f.tasks[upid]; ok {
		return t, nil
	}
	return db.TaskHistory{}, pgx.ErrNoRows
}

func (f *fakeDB) InsertTaskHistory(_ context.Context, a db.InsertTaskHistoryParams) (db.TaskHistory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taskRows = append(f.taskRows, a)
	return db.TaskHistory{}, nil
}

func (f *fakeDB) InsertAuditLog(_ context.Context, a db.InsertAuditLogParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audit = append(f.audit, a)
	return nil
}

func (f *fakeDB) ListPortalBackupArchiveCandidates(_ context.Context, a db.ListPortalBackupArchiveCandidatesParams) ([]db.ListPortalBackupArchiveCandidatesRow, error) {
	var out []db.ListPortalBackupArchiveCandidatesRow
	for _, r := range f.archives {
		if slices.Contains(a.Storages, r.Storage) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeDB) ListPortalBackupPBSCandidates(context.Context, db.ListPortalBackupPBSCandidatesParams) ([]db.ListPortalBackupPBSCandidatesRow, error) {
	return nil, nil
}

func (f *fakeDB) ListBackupFactsByVolids(_ context.Context, a db.ListBackupFactsByVolidsParams) ([]db.BackupFact, error) {
	var out []db.BackupFact
	for _, x := range f.facts {
		if slices.Contains(a.Volids, x.Volid) {
			out = append(out, x)
		}
	}
	return out, nil
}

// actions are the audit actions written, in order.
func (f *fakeDB) actions() []string {
	out := make([]string, 0, len(f.audit))
	for _, a := range f.audit {
		out = append(out, a.Action)
	}
	return out
}

// fakeTx runs a transaction on the fake: a failed one leaves the rows as they were.
type fakeTx struct{ f *fakeDB }

func (t fakeTx) Do(_ context.Context, fn func(Queries) error) error {
	saved := make([]db.PortalBackup, len(t.f.backups))
	for i, b := range t.f.backups {
		saved[i] = *b
	}
	if err := fn(t.f); err != nil {
		t.f.backups = t.f.backups[:len(saved)]
		for i := range saved {
			*t.f.backups[i] = saved[i] // in place: the tests hold the rows
		}
		return err
	}
	return nil
}

// fakeClient answers vzdump and the volume calls in the shapes Proxmox does: a UPID for a started task,
// "OK" for a vzdump of a guest that is not on the node, 500 sentences for a missing volume.
type fakeClient struct {
	mu        sync.Mutex
	dumps     []proxmox.BackupParams
	dumpNodes []string
	deletes   []string // volids
	deleteOn  []string // nodes
	reply     string   // the vzdump answer; "" for a UPID
	dumpErr   error
	volumes   map[string]proxmox.StorageVolume // by volid; absent: the volume does not exist
	readErr   error
	deleteErr error

	stopped     bool // the container
	snapshots   bool // every volume of the container can be snapshotted
	stateErr    error
	snapshotErr error
	config      proxmox.VMConfig
	log         []proxmox.TaskLogEntry
	stops       []string // UPIDs
}

func (c *fakeClient) GetCTConfig(context.Context, string, int) (proxmox.VMConfig, error) {
	return c.config, nil
}

func (c *fakeClient) GetTaskLog(context.Context, string, string, int) ([]proxmox.TaskLogEntry, error) {
	return c.log, nil
}

func (c *fakeClient) StopNodeTask(_ context.Context, _, upid string) error {
	c.stops = append(c.stops, upid)
	return nil
}

func (c *fakeClient) GetGuestState(context.Context, string, bool, int) (proxmox.GuestState, error) {
	return proxmox.GuestState{Status: map[bool]string{true: "stopped", false: "running"}[c.stopped]}, c.stateErr
}

func (c *fakeClient) GetCTSnapshotFeature(context.Context, string, int) (bool, error) {
	return c.snapshots, c.snapshotErr
}

const upidFmt = "UPID:pve-01:00001234:0005678A:6764A1B0:"

func (c *fakeClient) TriggerBackup(_ context.Context, node string, p proxmox.BackupParams) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dumps, c.dumpNodes = append(c.dumps, p), append(c.dumpNodes, node)
	if c.dumpErr != nil {
		return "", c.dumpErr
	}
	if c.reply != "" {
		return c.reply, nil
	}
	return upidFmt + "vzdump:" + p.VMID + ":alice@pve:", nil
}

func (c *fakeClient) GetStorageVolume(_ context.Context, _, _, volume string) (proxmox.StorageVolume, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readErr != nil {
		return proxmox.StorageVolume{}, c.readErr
	}
	v, ok := c.volumes[volume]
	if !ok {
		return proxmox.StorageVolume{}, &proxmox.APIError{StatusCode: 500, Message: "volume '" + volume + "' does not exist"}
	}
	return v, nil
}

func (c *fakeClient) DeleteStorageContent(_ context.Context, node, _, volume string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.deleteErr != nil {
		return "", c.deleteErr
	}
	c.deletes, c.deleteOn = append(c.deletes, volume), append(c.deleteOn, node)
	return upidFmt + "imgdel:" + strings.ReplaceAll(volume, ":", "_") + ":alice@pve:", nil
}

type fakeSettings struct{ concurrency, minFree int }

func (s fakeSettings) BackupLimits(context.Context) (int, int, error) {
	return s.concurrency, s.minFree, nil
}

func (f *fakeDB) ListPortalBackupNotedVolumes(context.Context, db.ListPortalBackupNotedVolumesParams) ([]db.ListPortalBackupNotedVolumesRow, error) {
	return f.noted, nil
}

func (f *fakeDB) SetMachinePortalBackupsRotated(_ context.Context, id uuid.UUID) (int64, error) {
	var n int64
	for _, b := range f.backups {
		if b.MachineID == id && b.State == "present" && !b.Rotated {
			b.Rotated = true
			n++
		}
	}
	return n, nil
}
