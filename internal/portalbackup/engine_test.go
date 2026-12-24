package portalbackup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const testUID = "aaaaaaaaaaaaaaaaaaaa"

var t0 = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

// world is one machine on cluster01's pve-01, with store01 chosen as the portal's target, and the
// engine over the fakes.
type world struct {
	t       *testing.T
	f       *fakeDB
	cl      *fakeClient
	eng     *Engine
	now     time.Time
	cluster uuid.UUID
	machine uuid.UUID
	user    uuid.UUID
	tracked []Task
	vols    int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, now: t0, cluster: uuid.New(), machine: uuid.New(), user: uuid.New(), cl: &fakeClient{volumes: map[string]proxmox.StorageVolume{}}}
	nodeID := uuid.New()
	w.f = &fakeDB{
		now: func() time.Time { return w.now }, target: map[uuid.UUID]string{w.cluster: "store01"}, openRestores: map[uuid.UUID]int64{},
		machines: map[uuid.UUID]*db.LockPortalMachineForBackupRow{w.machine: {ID: w.machine, ClusterID: w.cluster, Vmid: 100, GuestType: "qemu",
			PveUid: testUID, TenureStartedAt: t0.Add(-30 * 24 * time.Hour), BackupLimit: 3}},
		vm:    db.Vm{ID: uuid.New(), ClusterID: w.cluster, NodeID: nodeID, Vmid: 100, Uid: testUID},
		nodes: []db.Node{{ID: nodeID, ClusterID: w.cluster, Name: "pve-01", Status: "online", PveVersion: "pve-manager/9.3.1/0123456789abcdef"}},
		pools: []db.StoragePool{{ClusterID: w.cluster, NodeID: nodeID, Storage: "store01", Type: "dir", Active: true, Total: 1000, Avail: 500}},
		tasks: map[string]db.TaskHistory{},
	}
	w.eng = New(w.f, fakeTx{w.f}, fakeSettings{concurrency: 2, minFree: 15},
		func(context.Context, uuid.UUID) (Client, error) { return w.cl, nil }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w.eng.now = func() time.Time { return w.now }
	return w
}

func (w *world) track(_ context.Context, task Task) { w.tracked = append(w.tracked, task) }

func (w *world) machineRow() *db.LockPortalMachineForBackupRow { return w.f.machines[w.machine] }

// present adds a backup the portal made, verified by a facts row, and the volume it names on the node.
func (w *world) present(ctime time.Time, mutate ...func(*db.PortalBackup)) *db.PortalBackup {
	w.t.Helper()
	w.vols++
	volid := fmt.Sprintf("store01:backup/vzdump-qemu-100-%d.vma.zst", w.vols)
	b := &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, ClusterID: w.cluster, Vmid: 100, Node: "pve-01", Storage: "store01",
		Volid: volid, Ctime: ctime.Unix(), Size: 1 << 30, State: "present", Rotated: true, CreatedBy: pgtype.UUID{Bytes: w.user, Valid: true},
		CreatedAt: ctime, UpdatedAt: ctime, PresentAt: pgtype.Timestamptz{Time: w.now, Valid: true}}
	for _, m := range mutate {
		m(b)
	}
	w.f.backups = append(w.f.backups, b)
	w.f.facts = append(w.f.facts, db.BackupFact{ClusterID: w.cluster, Node: b.KeyNode, Storage: "store01", Volid: volid, Ctime: b.Ctime,
		Size: b.Size, State: "ok", Uid: testUID, GuestType: "qemu"})
	w.cl.volumes[volid] = proxmox.StorageVolume{}
	return b
}

func newest(rows []*db.PortalBackup, id uuid.UUID) *db.PortalBackup {
	for _, b := range rows {
		if b.ID == id {
			return b
		}
	}
	return nil
}

func (w *world) row(id uuid.UUID) *db.PortalBackup { return newest(w.f.backups, id) }

func (w *world) start(req StartRequest) (Started, error) {
	w.t.Helper()
	if req.Actor == (Actor{}) {
		req.Actor = Actor{UserID: w.user}
	}
	req.MachineID = w.machine
	return w.eng.Start(context.Background(), req, w.track)
}

func code(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	if err != nil {
		return "error: " + err.Error()
	}
	return ""
}

func TestVzdumpParams(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, storageType, version string
		wantCompress, wantMode     string
	}{
		{"file storage, new node: no notification", "dir", "pve-manager/9.3.1/abc", "zstd", "none"},
		{"none is known from 9.2.27", "dir", "pve-manager/9.2.27/abc", "zstd", "none"},
		{"pbs storage has no compress", "pbs", "pve-manager/9.3.1/abc", "", "none"},
		{"9.2.26 knows legacy-sendmail only", "dir", "pve-manager/9.2.26/abc", "zstd", "legacy-sendmail"},
		{"8.1.0 knows legacy-sendmail", "dir", "pve-manager/8.1.0/abc", "zstd", "legacy-sendmail"},
		{"older node has no notification mode", "dir", "pve-manager/8.0.4/abc", "zstd", ""},
		{"unknown node version has none", "dir", "", "zstd", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := vzdumpParams(100, "store01", tc.storageType, tc.version)
			if p.VMID != "100" || p.Storage != "store01" || p.Mode != "snapshot" || p.NotesTemplate != "portal backup" ||
				p.Protected == nil || *p.Protected || p.PruneBackups != "keep-all=1" || p.MailTo != "" || p.All != nil {
				t.Errorf("params %+v", p)
			}
			if p.Compress != tc.wantCompress || p.NotificationMode != tc.wantMode {
				t.Errorf("compress %q mode %q, want %q %q", p.Compress, p.NotificationMode, tc.wantCompress, tc.wantMode)
			}
		})
	}
}

func TestStart(t *testing.T) {
	t.Parallel()
	container := func(and func(w *world)) func(w *world) {
		return func(w *world) {
			w.machineRow().GuestType, w.cl.snapshots = "lxc", true
			and(w)
		}
	}
	manual := func(w *world, n int) {
		for range n {
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, ClusterID: w.cluster, State: "failed", CreatedAt: w.now.Add(-time.Hour)})
		}
	}
	// Another container's running backup, of the same owner or not.
	otherContainer := func(w *world, owner pgtype.UUID) {
		id := uuid.New()
		w.f.machines[id] = &db.LockPortalMachineForBackupRow{ID: id, ClusterID: w.cluster, GuestType: "lxc", OwnerID: owner}
		w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: id, ClusterID: w.cluster, State: "running"})
	}
	otherOpen := func(w *world) {
		w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: uuid.New(), ClusterID: w.cluster, State: "running"},
			&db.PortalBackup{ID: uuid.New(), MachineID: uuid.New(), ClusterID: w.cluster, State: "starting"})
	}
	tests := []struct {
		name   string
		setup  func(w *world)
		req    StartRequest
		want   string
		dumped bool // a call went out
		added  int  // rows the call left behind: a started one's, never a refused one's
	}{
		{"started", func(w *world) {}, StartRequest{}, "", true, 1},
		{"no target storage", func(w *world) { delete(w.f.target, w.cluster) }, StartRequest{}, CodeBackupsOff, false, 0},
		{"limit zero", func(w *world) { w.machineRow().BackupLimit = 0 }, StartRequest{}, CodeBackupsOff, false, 0},
		{"turned off for the machine", func(w *world) { w.machineRow().DeniedPermissions = []string{"backup.create"} }, StartRequest{}, CodeBackupsOff, false, 0},
		{"no uid on the record", func(w *world) { w.machineRow().PveUid = "" }, StartRequest{}, CodeBackupsOff, false, 0},
		{"detached", func(w *world) { w.machineRow().DetachedAt = pgtype.Timestamptz{Time: t0, Valid: true} }, StartRequest{}, CodeBackupsOff, false, 0},
		{"suspended", func(w *world) { w.machineRow().SuspendedAt = pgtype.Timestamptz{Time: t0, Valid: true} }, StartRequest{}, CodeMachineBusy, false, 0},
		{"restore open", func(w *world) { w.f.openRestores[w.machine] = 1 }, StartRequest{}, CodeRestoreRunning, false, 0},
		{"a failed restore waits for staff, even a retryable one", func(w *world) { w.machineRow().RestoreAttentionAt = pgtype.Timestamptz{Time: t0, Valid: true} }, StartRequest{}, CodeNeedsProvider, false, 0},
		{"another guest holds the VMID", func(w *world) { w.f.vm.Uid = "bbbbbbbbbbbbbbbbbbbb" }, StartRequest{}, CodeNeedsProvider, false, 0},
		{"backup open", func(w *world) {
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, State: "running"})
		}, StartRequest{}, CodeBackupRunning, false, 0},
		{"three manual in a day", func(w *world) { manual(w, 3) }, StartRequest{}, CodeTooManyBackups, false, 0},
		{"two manual in a day", func(w *world) { manual(w, 2) }, StartRequest{}, "", true, 1},
		{"cluster concurrency", otherOpen, StartRequest{}, CodeBackupsBusy, false, 0},
		{"guest locked", func(w *world) { w.f.vm.LockState = "backup" }, StartRequest{}, CodeMachineBusy, false, 0},
		{"target nearly full", func(w *world) { w.f.pools[0].Avail = 100 }, StartRequest{}, CodeUnavailableNow, false, 0},
		{"target size unknown", func(w *world) { w.f.pools[0].Total = 0 }, StartRequest{}, CodeUnavailableNow, false, 0},
		{"target inactive", func(w *world) { w.f.pools[0].Active = false }, StartRequest{}, CodeUnavailableNow, false, 0},
		{"a container is not stopped for a backup it cannot have", container(func(w *world) {
			w.cl.snapshots = false
			manual(w, 3)
		}), StartRequest{}, CodeTooManyBackups, false, 0},
		{"an owner's second container at once", container(func(w *world) { otherContainer(w, w.machineRow().OwnerID) }), StartRequest{}, CodeBackupsBusy, false, 0},
		{"a container beside another owner's", container(func(w *world) { otherContainer(w, pgtype.UUID{Bytes: uuid.New(), Valid: true}) }), StartRequest{}, "", true, 1},
		{"a container where one backup runs at once", container(func(w *world) { w.eng.settings = fakeSettings{concurrency: 1, minFree: 15} }), StartRequest{}, "", true, 1},
		{"an owner's VM beside their container", func(w *world) { otherContainer(w, w.machineRow().OwnerID) }, StartRequest{}, "", true, 1},
		{"proxmox says OK: the guest is elsewhere", func(w *world) { w.cl.reply = "OK" }, StartRequest{}, CodeMachineBusy, true, 0},
		{"proxmox refuses", func(w *world) { w.cl.dumpErr = &proxmox.APIError{StatusCode: 500, Message: "no"} }, StartRequest{}, CodeUnavailableNow, true, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			tc.setup(w)
			before := len(w.f.backups)
			_, err := w.start(tc.req)
			if got := code(err); got != tc.want {
				t.Fatalf("answer %q, want %q", got, tc.want)
			}
			if (len(w.cl.dumps) > 0) != tc.dumped {
				t.Errorf("vzdump calls %d, want called=%v", len(w.cl.dumps), tc.dumped)
			}
			if got := len(w.f.backups) - before; got != tc.added {
				t.Errorf("rows added %d, want %d", got, tc.added)
			}
		})
	}
}

// A container that Proxmox can't snapshot, or that it says nothing of, is backed up only while it is off, and a
// person is asked first: started before its turn, it is shut down for its backup.
func TestAContainersBackupMode(t *testing.T) {
	t.Parallel()
	no := errors.New("no")
	for _, tt := range []struct {
		name                  string
		snapshots, stopped    bool
		snapshotErr, stateErr error
		want                  string // the mode, or the refusal
	}{
		{"can be snapshotted", true, false, nil, nil, "snapshot"},
		{"can, and is off", true, true, nil, nil, "snapshot"},
		{"can, its state unreadable", true, false, nil, no, "snapshot"},
		{"cannot", false, false, nil, nil, CodeStopFirst},
		{"cannot, and is off", false, true, nil, nil, "stop"},
		{"cannot, its state unreadable", false, true, nil, no, CodeUnavailableNow},
		{"unreadable", true, false, no, nil, CodeUnavailableNow},
		{"unreadable, and is off", true, true, no, nil, "stop"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			try := func(req StartRequest) string {
				w := newWorld(t)
				w.machineRow().GuestType, w.machineRow().BackupNextAt = "lxc", pgtype.Timestamptz{Time: t0, Valid: true}
				w.cl.snapshots, w.cl.stopped, w.cl.snapshotErr, w.cl.stateErr = tt.snapshots, tt.stopped, tt.snapshotErr, tt.stateErr
				_, err := w.start(req)
				if len(w.cl.dumps) != len(w.f.backups) {
					t.Errorf("%d calls and %d rows left", len(w.cl.dumps), len(w.f.backups))
				}
				var ref *Refusal
				if errors.As(err, &ref) && ref.Audited != (ref.Code == CodeStoppedBackup) {
					t.Errorf("%s: the caller audits it = %v", ref.Code, !ref.Audited)
				}
				if err != nil {
					return code(err)
				}
				return w.cl.dumps[0].Mode
			}
			asked := map[string]string{"stop": CodeStoppedBackup}[tt.want]
			if got := try(StartRequest{}); got != cmp.Or(asked, tt.want) {
				t.Errorf("asked by a person: %q, want %q", got, cmp.Or(asked, tt.want))
			}
			if got := try(StartRequest{AcceptStopped: true}); got != tt.want {
				t.Errorf("with their yes: %q, want %q", got, tt.want)
			}
			if got := try(StartRequest{DueAt: &t0, Actor: Actor{System: true}}); got != tt.want {
				t.Errorf("scheduled: %q, want %q", got, tt.want)
			}
		})
	}
}

// A container's backup is stopped once it has run longer than its volumes warrant, the wait for vzdump's lock
// not counted, and says so. A VM's never is.
func TestAContainersBackupThatRunsTooLongIsStopped(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		volumes string // of the configuration
		want    time.Duration
	}{
		{"rootfs: store01:subvol-100-disk-0,size=8G", time.Hour + 24*time.Minute},
		{"rootfs: store01:subvol-100-disk-0,size=8G;mp0: store01:subvol-100-disk-1,mp=/a,size=9T;mp1: /export/a,mp=/b", time.Hour + 24*time.Minute},
		{"rootfs: store01:subvol-100-disk-0,size=8G;mp0: store01:subvol-100-disk-1,mp=/a,backup=1,size=9T", 12 * time.Hour},
		{"rootfs: store01:subvol-100-disk-0", 12 * time.Hour},
		{"scsi0: store01:vm-100-disk-0,size=8G", 24 * time.Hour},
	} {
		w := newWorld(t)
		container := strings.HasPrefix(tt.volumes, "rootfs")
		if container {
			w.machineRow().GuestType = "lxc"
		}
		b := w.running(backupOpts{status: "running"})
		w.cl.config, w.cl.log = proxmox.VMConfig{}, []proxmox.TaskLogEntry{{N: 1, T: "INFO: trying to get global lock - waiting..."}}
		for _, line := range strings.Split(tt.volumes, ";") {
			k, v, _ := strings.Cut(line, ": ")
			w.cl.config[k] = v
		}
		pass := func(after time.Duration) {
			w.now = w.now.Add(after)
			w.eng.RunReconcile(context.Background())
		}
		pass(time.Minute)
		pass(20 * time.Hour)
		w.cl.log = append(w.cl.log, proxmox.TaskLogEntry{N: 2, T: "INFO: Starting Backup of VM 100 (lxc)"})
		pass(0)
		pass(tt.want - time.Second)
		if len(w.cl.stops) != 0 {
			t.Fatalf("%s: stopped before %s", tt.volumes, tt.want)
		}
		if !container {
			continue
		}
		pass(time.Second)
		pass(15 * time.Second) // the task has not ended yet: asked again, told once
		if len(w.cl.stops) != 2 || w.cl.stops[0] != b.Upid || strings.Join(w.f.actions(), ",") != "backup_stopped" || b.State != "running" {
			t.Fatalf("%s: stops %v, audit %v, row %s", tt.volumes, w.cl.stops, w.f.actions(), b.State)
		}
		w.f.tasks[b.Upid] = db.TaskHistory{Status: "failed"}
		pass(15 * time.Second)
		if b.State != "failed" || b.Failure != failTooLong {
			t.Errorf("%s: row %s/%s, want failed/%s", tt.volumes, b.State, b.Failure, failTooLong)
		}
	}
}

func TestCanSchedule(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, guest string
		snapshots   bool
		err         error
		want        string
	}{
		{"a VM", "qemu", false, nil, ""},
		{"a container that can be snapshotted", "lxc", true, nil, ""},
		{"a container that cannot, stopped now", "lxc", false, nil, CodeNoLiveBackups},
		{"unreadable", "lxc", true, errors.New("no"), CodeUnavailableNow},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.f.vm.Type, w.cl.stopped, w.cl.snapshots, w.cl.snapshotErr = tt.guest, true, tt.snapshots, tt.err
			if got := code(w.eng.CanSchedule(context.Background(), w.f.vm)); got != tt.want {
				t.Errorf("answer %q, want %q", got, tt.want)
			}
		})
	}
}

// A container's backup is a container's in the task list and the audit log.
func TestAContainersBackupIsRecordedAsOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.machineRow().GuestType, w.cl.snapshots = "lxc", true
	if _, err := w.eng.Start(context.Background(), StartRequest{MachineID: w.machine, Actor: Actor{System: true}}, w.eng.SystemTracker); err != nil {
		t.Fatal(err)
	}
	if got := w.f.taskRows[0].Description + ", " + w.f.audit[0].ResourceType; got != "Portal backup of CT 100, container" {
		t.Errorf("recorded as %q", got)
	}
}

func TestStartRecordsTheCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	got, err := w.start(StartRequest{})
	if err != nil || got.State != "running" {
		t.Fatalf("started %+v, %v", got, err)
	}
	p := w.cl.dumps[0]
	if w.cl.dumpNodes[0] != "pve-01" || p.VMID != "100" || p.PruneBackups != "keep-all=1" || p.NotificationMode != "none" {
		t.Errorf("call %s %+v", w.cl.dumpNodes[0], p)
	}
	row := w.row(got.ID)
	if row.State != "running" || !strings.Contains(row.Upid, ":vzdump:100:") || !row.CreatedBy.Valid || row.Scheduled {
		t.Errorf("row %+v", row)
	}
	if len(w.tracked) != 1 || w.tracked[0].Kind != TaskCreate || w.tracked[0].UPID != row.Upid || w.tracked[0].VMID != 100 || w.tracked[0].VMRowID != w.f.vm.ID {
		t.Errorf("tracked %+v", w.tracked)
	}
}

func TestStartAmbiguousKeepsTheClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cl.dumpErr = fmt.Errorf("trigger backup: %w", proxmox.ErrNoAnswerInTime)
	got, err := w.start(StartRequest{})
	if err != nil || got.State != "starting" || w.row(got.ID) == nil || w.row(got.ID).Upid != "" || len(w.tracked) != 0 {
		t.Fatalf("started %+v, %v, rows %d", got, err, len(w.f.backups))
	}
	// Settled by reconcile: lost after ten minutes.
	w.now = w.now.Add(11 * time.Minute)
	w.eng.RunReconcile(context.Background())
	if r := w.row(got.ID); r.State != "failed" || r.Failure != failDispatchLost || w.f.actions()[len(w.f.actions())-1] != "backup_created_failed" {
		t.Errorf("row %+v audit %v", r, w.f.actions())
	}
}

func TestStartRefusalIsAuditedAndCarriesNoProxmoxText(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cl.dumpErr = &proxmox.APIError{StatusCode: 500, Message: "text from proxmox"}
	_, err := w.start(StartRequest{})
	var ref *Refusal
	if !errors.As(err, &ref) || !ref.Audited || ref.Status != 409 || strings.Contains(ref.Error(), "text from proxmox") {
		t.Errorf("refusal %+v", ref)
	}
	if a := w.f.audit[0]; a.Action != "backup_created_failed" || a.ResourceType != "vm" || a.ResourceID != w.f.vm.ID.String() || !strings.Contains(string(a.Details), `"vmid":100`) || !strings.Contains(string(a.Details), `"via":"portal"`) {
		t.Errorf("audit %+v %s", a, a.Details)
	}
	if strings.Contains(string(w.f.audit[0].Details), "text from proxmox") {
		t.Errorf("Proxmox's text reached the audit row: %s", w.f.audit[0].Details)
	}
}

// ---- reconcile ----

// running adds a backup whose task finished 5 minutes after it began, and a backup in the inventory.
type backupOpts struct {
	status     string    // the task's status
	archive    bool      // an archive row for the backup
	notNoted   bool      // its notes are not the portal's (a provider's backup)
	factsUID   string    // the facts row's uid ("" for none read)
	at         time.Time // the backup's time
	storage    string
	factsState string
	// unreadSibling adds a second noted backup in the window whose facts are not read yet.
	unreadSibling bool
}

func (w *world) running(o backupOpts) *db.PortalBackup {
	w.t.Helper()
	upid := fmt.Sprintf("UPID:pve-01:00001234:0005678A:%08X:vzdump:100:alice@pve:", t0.Unix())
	b := &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, ClusterID: w.cluster, Vmid: 100, Node: "pve-01", Storage: "store01",
		State: "running", Upid: upid, CreatedBy: pgtype.UUID{Bytes: w.user, Valid: true}, CreatedAt: t0, UpdatedAt: t0}
	w.f.backups = append(w.f.backups, b)
	w.f.tasks[upid] = db.TaskHistory{Status: o.status, FinishedAt: pgtype.Timestamptz{Time: t0.Add(5 * time.Minute), Valid: true}}
	if o.at.IsZero() {
		o.at = t0.Add(2 * time.Minute)
	}
	if o.storage == "" {
		o.storage = "store01"
	}
	if o.archive {
		volid := fmt.Sprintf("%s:backup/vzdump-qemu-100-%d.vma.zst", o.storage, o.at.Unix())
		w.f.archives = append(w.f.archives, db.ListPortalBackupArchiveCandidatesRow{Vmid: 100, Storage: o.storage, Volid: volid,
			GuestType: "qemu", Size: 1 << 30, Ctime: o.at.Unix()})
		if !o.notNoted {
			w.f.noted = append(w.f.noted, db.ListPortalBackupNotedVolumesRow{Volid: volid})
		}
		if o.factsUID != "" {
			state := cmpOr(o.factsState, "ok")
			w.f.facts = append(w.f.facts, db.BackupFact{ClusterID: w.cluster, Storage: o.storage, Volid: volid, Ctime: o.at.Unix(),
				Size: 1 << 30, State: state, Uid: o.factsUID, GuestType: "qemu"})
		}
	}
	if o.unreadSibling {
		volid := "store01:backup/vzdump-qemu-100-sibling.vma.zst"
		w.f.archives = append(w.f.archives, db.ListPortalBackupArchiveCandidatesRow{Vmid: 100, Storage: "store01", Volid: volid,
			GuestType: "qemu", Size: 1 << 30, Ctime: o.at.Unix() + 1})
		w.f.noted = append(w.f.noted, db.ListPortalBackupNotedVolumesRow{Volid: volid})
	}
	w.now = t0.Add(6 * time.Minute)
	return b
}

func cmpOr(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

func TestReconcileRunning(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		o         backupOpts
		later     time.Duration // the clock moves on before the pass
		want      string        // the row's state after
		wantFail  string
		twoInView bool
	}{
		{"one backup matches", backupOpts{status: "completed", archive: true, factsUID: testUID}, 0, "present", "", false},
		{"two match: ambiguous", backupOpts{status: "completed", archive: true, factsUID: testUID}, 0, "failed", failAmbiguous, true},
		{"the provider's backup in the window: not ours", backupOpts{status: "completed", archive: true, factsUID: testUID, notNoted: true}, 0, "running", "", false},
		{"noted, but another noted one is unread: wait", backupOpts{status: "completed", archive: true, factsUID: testUID, unreadSibling: true}, 0, "running", "", false},
		{"facts not read yet: wait", backupOpts{status: "completed", archive: true}, 0, "running", "", false},
		{"facts of another guest", backupOpts{status: "completed", archive: true, factsUID: "bbbbbbbbbbbbbbbbbbbb"}, 0, "running", "", false},
		{"facts unreadable", backupOpts{status: "completed", archive: true, factsUID: testUID, factsState: "unreadable"}, 0, "running", "", false},
		{"too early for the task", backupOpts{status: "completed", archive: true, factsUID: testUID, at: t0.Add(-5 * time.Minute)}, 0, "running", "", false},
		{"too late for the task", backupOpts{status: "completed", archive: true, factsUID: testUID, at: t0.Add(30 * time.Minute)}, 0, "running", "", false},
		{"another storage", backupOpts{status: "completed", archive: true, factsUID: testUID, storage: "store02"}, 0, "running", "", false},
		{"no backup yet: wait", backupOpts{status: "completed"}, 0, "running", "", false},
		{"no backup two hours on: not found", backupOpts{status: "completed"}, 3 * time.Hour, "failed", failNotFound, false},
		{"task failed", backupOpts{status: "failed"}, 0, "failed", failTask, false},
		{"task still running", backupOpts{status: "running", archive: true, factsUID: testUID}, 0, "running", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			b := w.running(tc.o)
			if tc.twoInView {
				w.f.archives = append(w.f.archives, w.f.archives[0])
				w.f.archives[1].Volid += ".2"
				w.f.facts = append(w.f.facts, w.f.facts[0])
				w.f.facts[1].Volid += ".2"
				w.f.noted = append(w.f.noted, db.ListPortalBackupNotedVolumesRow{Volid: w.f.archives[1].Volid})
			}
			w.now = w.now.Add(tc.later)
			w.eng.RunReconcile(context.Background())
			if b.State != tc.want || b.Failure != tc.wantFail {
				t.Errorf("state %q failure %q, want %q %q", b.State, b.Failure, tc.want, tc.wantFail)
			}
			if len(w.f.audit) != 0 { // the task rows tell these stories; only a lost call is audited
				t.Errorf("audit rows %v", w.f.actions())
			}
			if tc.want == "present" && (b.Volid == "" || b.Ctime != t0.Add(2*time.Minute).Unix() || b.KeyNode != "") {
				t.Errorf("not matched to its volume: %+v", b)
			}
		})
	}
}

// A backup a present or deleting row names is never matched to a second row.
func TestReconcileSkipsAVolumeAnotherRowHolds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	b := w.running(backupOpts{status: "completed", archive: true, factsUID: testUID})
	w.present(t0.Add(2*time.Minute), func(p *db.PortalBackup) { p.Volid = w.f.archives[0].Volid; p.Ctime = w.f.archives[0].Ctime })
	w.eng.RunReconcile(context.Background())
	if b.State != "running" {
		t.Errorf("matched a held volume: %+v", b)
	}
}

func TestReconcileDeleting(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		upid   string
		task   string // "" for none recorded
		age    time.Duration
		want   string
		action string
	}{
		{"task done", "UPID:d1", "completed", time.Minute, "deleted", ""},
		{"task failed: back to present, no second failure row", "UPID:d1", "failed", time.Minute, "present", ""},
		{"task running", "UPID:d1", "running", time.Minute, "deleting", ""},
		{"no task, young", "", "", 5 * time.Minute, "deleting", ""},
		{"no task, stale: back to present", "", "", 11 * time.Minute, "present", ""},
		{"task never recorded, long ago", "UPID:d1", "", 3 * time.Hour, "present", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			b := w.present(t0.Add(-time.Hour), func(p *db.PortalBackup) {
				p.State, p.DeleteUpid, p.UpdatedAt = "deleting", tc.upid, t0
			})
			if tc.task != "" {
				w.f.tasks[tc.upid] = db.TaskHistory{Status: tc.task}
			}
			w.now = t0.Add(tc.age)
			w.eng.RunReconcile(context.Background())
			if b.State != tc.want {
				t.Errorf("state %q, want %q", b.State, tc.want)
			}
			if len(w.f.audit) != 0 {
				t.Errorf("a failed task has its own row, audit %v", w.f.actions())
			}
		})
	}
}

func TestReconcileGoneCheckIsWired(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	b := w.present(t0.Add(-time.Hour))
	w.f.gone = []uuid.UUID{b.ID}
	w.eng.RunReconcile(context.Background())
	if b.State != "deleted" || b.Failure != "gone" {
		t.Errorf("row %+v", b)
	}
}

// ---- rotation ----

func TestRotation(t *testing.T) {
	t.Parallel()
	hour := time.Hour
	tests := []struct {
		name      string
		limit     int32
		protect   []int // indexes (oldest first) the provider protected
		restore   bool
		wantGone  []int // indexes deleted
		rotated   bool
		retryOnce bool
	}{
		{"one over: the oldest goes", 3, nil, false, []int{0}, false, false},
		{"the oldest is protected: the next goes", 3, []int{0}, false, []int{1}, false, false},
		{"every older one protected: nothing is deleted, given up", 3, []int{0, 1, 2}, false, nil, true, false},
		{"limit zero rotates nothing", 0, nil, false, nil, true, false},
		{"limit two: two go", 2, nil, false, []int{0, 1}, false, false},
		{"within the limit", 4, nil, false, nil, true, false},
		{"restore open: tried again, nothing deleted", 3, nil, true, nil, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.machineRow().BackupLimit = tc.limit
			olds := make([]*db.PortalBackup, 0, 3)
			for i := range 3 {
				olds = append(olds, w.present(t0.Add(-time.Duration(3-i)*24*hour)))
			}
			for _, i := range tc.protect {
				w.cl.volumes[olds[i].Volid] = proxmox.StorageVolume{Protected: true}
			}
			w.f.openRestores[w.machine] = map[bool]int64{true: 1}[tc.restore]
			fresh := w.present(t0.Add(-time.Hour), func(p *db.PortalBackup) { p.Rotated = false })
			w.eng.RunReconcile(context.Background())

			for i, b := range olds {
				deleted := b.State == "deleting"
				if deleted != containsInt(tc.wantGone, i) {
					t.Errorf("backup %d state %q, deleted want %v", i, b.State, containsInt(tc.wantGone, i))
				}
			}
			if fresh.State != "present" {
				t.Errorf("the new backup is %q", fresh.State)
			}
			// The deleting rows count as leaving; the row is rotated once they have finished.
			if fresh.Rotated != tc.rotated {
				t.Errorf("rotated %v, want %v", fresh.Rotated, tc.rotated)
			}
			if tc.retryOnce {
				w.f.openRestores[w.machine] = 0
				w.now = w.now.Add(2 * time.Minute)
				w.eng.RunReconcile(context.Background())
				if olds[0].State != "deleting" {
					t.Errorf("not retried once the restore ended: %q", olds[0].State)
				}
			}
		})
	}
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestRotationFinishesAndGivesUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	old := w.present(t0.Add(-48 * time.Hour))
	w.present(t0.Add(-47 * time.Hour))
	w.present(t0.Add(-46 * time.Hour))
	fresh := w.present(t0.Add(-time.Hour), func(p *db.PortalBackup) { p.Rotated = false })
	w.eng.RunReconcile(context.Background())
	if old.State != "deleting" || fresh.Rotated {
		t.Fatalf("old %q rotated %v", old.State, fresh.Rotated)
	}
	if tk := w.f.taskRows; len(tk) != 1 || tk[0].TaskType != "imgdel" || tk[0].UserID != w.f.audit[0].UserID.Bytes {
		t.Errorf("the delete is recorded as the system: %+v / %+v", tk, w.f.audit)
	}
	// The delete's task ends; the next pass settles the row and then the rotation.
	w.f.tasks[old.DeleteUpid] = db.TaskHistory{Status: "completed"}
	w.now = w.now.Add(2 * time.Minute)
	w.eng.RunReconcile(context.Background())
	w.eng.RunReconcile(context.Background())
	if old.State != "deleted" || !fresh.Rotated {
		t.Errorf("old %q rotated %v", old.State, fresh.Rotated)
	}

	// A rotation that cannot finish for an hour is given up.
	stuck := w.present(t0.Add(-30*time.Minute), func(p *db.PortalBackup) {
		p.Rotated = false
		p.PresentAt = pgtype.Timestamptz{Time: w.now, Valid: true}
	})
	w.present(t0.Add(-31*time.Minute), func(p *db.PortalBackup) { p.CreatedBy = pgtype.UUID{} })
	w.f.openRestores[w.machine] = 1
	w.now = w.now.Add(2 * time.Minute)
	w.eng.RunReconcile(context.Background())
	if stuck.Rotated {
		t.Fatal("given up too soon")
	}
	w.now = w.now.Add(61 * time.Minute)
	w.eng.RunReconcile(context.Background())
	if !stuck.Rotated {
		t.Error("not given up after an hour")
	}
}

// ---- delete ----

func TestDelete(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		setup     func(w *world, b *db.PortalBackup)
		want      string
		wantState string
		deleted   bool // a delete call went out
	}{
		{"deleted", func(*world, *db.PortalBackup) {}, "", "deleting", true},
		{"protected by the provider", func(w *world, b *db.PortalBackup) { w.cl.volumes[b.Volid] = proxmox.StorageVolume{Protected: true} }, CodeBackupProtected, "present", false},
		{"the volume read fails with a does-not-exist sentence: only the inventory settles gone", func(w *world, b *db.PortalBackup) { delete(w.cl.volumes, b.Volid) }, CodeCheckFailed, "present", false},
		{"proxmox refuses", func(w *world, b *db.PortalBackup) { w.cl.deleteErr = &proxmox.APIError{StatusCode: 500, Message: "no"} }, CodeUnavailableNow, "present", false},
		{"ambiguous: stays deleting", func(w *world, b *db.PortalBackup) { w.cl.deleteErr = proxmox.ErrNoAnswerInTime }, "", "deleting", false},
		{"the read fails", func(w *world, b *db.PortalBackup) { w.cl.readErr = proxmox.ErrConnectionFailed }, CodeCheckFailed, "present", false},
		{"facts do not vouch", func(w *world, b *db.PortalBackup) { w.f.facts[0].Uid = "bbbbbbbbbbbbbbbbbbbb" }, CodeNotPortalBackup, "present", false},
		{"facts unread", func(w *world, b *db.PortalBackup) { w.f.facts = nil }, CodeNotPortalBackup, "present", false},
		{"a previous tenure's", func(w *world, b *db.PortalBackup) { w.machineRow().TenureStartedAt = t0 }, CodeNotPortalBackup, "present", false},
		{"already deleting", func(w *world, b *db.PortalBackup) { b.State = "deleting" }, CodeBackupDeleting, "deleting", false},
		{"not present any more", func(w *world, b *db.PortalBackup) { b.State = "deleted" }, CodeBackupNotFound, "deleted", false},
		{"a restore is open", func(w *world, b *db.PortalBackup) { w.f.openRestores[w.machine] = 1 }, CodeRestoreRunning, "present", false},
		{"a failed restore waits for staff, even a retryable one", func(w *world, b *db.PortalBackup) {
			w.machineRow().RestoreAttentionAt = pgtype.Timestamptz{Time: t0, Valid: true}
		}, CodeNeedsProvider, "present", false},
		{"its node is down: a shared storage goes through another", func(w *world, b *db.PortalBackup) {
			w.f.nodes[0].Status = "offline"
			n2 := db.Node{ID: uuid.New(), ClusterID: w.cluster, Name: "pve-02", Status: "online"}
			w.f.nodes = append(w.f.nodes, n2)
			w.f.pools = append(w.f.pools, db.StoragePool{ClusterID: w.cluster, NodeID: n2.ID, Storage: "store01", Active: true})
		}, "", "deleting", true},
		{"its node is down: a local storage has no way in", func(w *world, b *db.PortalBackup) {
			w.f.nodes[0].Status = "offline"
			b.KeyNode = "pve-01"
			w.f.facts[0].Node = "pve-01"
		}, CodeUnavailableNow, "present", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			b := w.present(t0.Add(-time.Hour))
			tc.setup(w, b)
			res, err := w.eng.Delete(context.Background(), DeleteRequest{MachineID: w.machine, BackupRowID: b.ID, Actor: Actor{UserID: w.user}}, w.track)
			if got := code(err); got != tc.want {
				t.Fatalf("answer %q, want %q", got, tc.want)
			}
			if b.State != tc.wantState {
				t.Errorf("state %q, want %q", b.State, tc.wantState)
			}
			if (len(w.cl.deletes) > 0) != tc.deleted {
				t.Errorf("delete calls %v, want called=%v", w.cl.deletes, tc.deleted)
			}
			if tc.deleted {
				if res.State != "deleting" || len(w.tracked) != 1 || w.tracked[0].Kind != TaskDelete || w.tracked[0].Volid != b.Volid || b.DeleteUpid == "" || !b.DeletedBy.Valid {
					t.Errorf("result %+v tracked %+v row %+v", res, w.tracked, b)
				}
			}
		})
	}
}

// ---- the scheduler ----

func TestRunSchedules(t *testing.T) {
	t.Parallel()
	due := t0.Add(-time.Hour)
	tests := []struct {
		name        string
		setup       func(w *world)
		due         time.Time
		schedule    string
		wantStarted bool
		wantMoved   bool // the slot moved on
		wantAction  string
	}{
		{"due: started, slot moves on", func(*world) {}, due, "daily", true, true, "backup_created"},
		{"missed by more than six hours: skipped, audited", func(*world) {}, t0.Add(-7 * time.Hour), "daily", false, true, "backup_skipped"},
		{"off: the slot clears", func(*world) {}, due, "", false, true, ""},
		{"backups off for the machine: moves on quietly", func(w *world) { w.machineRow().BackupLimit = 0 }, due, "daily", false, true, ""},
		{"making backups turned off by staff: moves on quietly", func(w *world) { w.machineRow().DeniedPermissions = []string{"backup.create"} }, due, "daily", false, true, ""},
		{"a restore is open: waits", func(w *world) { w.f.openRestores[w.machine] = 1 }, due, "daily", false, false, ""},
		{"a failed restore waits for staff: waits", func(w *world) { w.machineRow().RestoreAttentionAt = pgtype.Timestamptz{Time: t0, Valid: true} }, due, "daily", false, false, ""},
		{"the cluster is busy: waits", func(w *world) {
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: uuid.New(), ClusterID: w.cluster, State: "running"},
				&db.PortalBackup{ID: uuid.New(), MachineID: uuid.New(), ClusterID: w.cluster, State: "running"})
		}, due, "daily", false, false, ""},
		{"the last scheduled run was 10 hours ago: the slot counts as done", func(w *world) {
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, ClusterID: w.cluster, State: "failed", Scheduled: true,
				DueAt: pgtype.Timestamptz{Time: due.Add(-10 * time.Hour), Valid: true}, CreatedAt: t0.Add(-10 * time.Hour)})
		}, due, "daily", false, true, ""},
		{"the last scheduled run was the previous owner's: it does not count", func(w *world) {
			w.machineRow().TenureStartedAt = t0.Add(-5 * time.Hour)
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, ClusterID: w.cluster, State: "present", Scheduled: true,
				DueAt: pgtype.Timestamptz{Time: due.Add(-10 * time.Hour), Valid: true}, CreatedAt: t0.Add(-10 * time.Hour)})
		}, due, "daily", true, true, "backup_created"},
		{"the last run's slot was a day before, claimed 5 hours late: the next on-time slot runs", func(w *world) {
			prev := t0.Add(-24 * time.Hour)
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, ClusterID: w.cluster, State: "failed", Scheduled: true,
				DueAt: pgtype.Timestamptz{Time: prev, Valid: true}, CreatedAt: prev.Add(5 * time.Hour)})
		}, due, "daily", true, true, "backup_created"},
		{"the slot already ran: moves on, no second run", func(w *world) {
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, ClusterID: w.cluster, State: "failed", Scheduled: true,
				DueAt: pgtype.Timestamptz{Time: due, Valid: true}})
		}, due, "daily", false, true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			tc.setup(w)
			m := w.machineRow()
			m.BackupSchedule, m.BackupHour = tc.schedule, 3
			m.BackupNextAt = pgtype.Timestamptz{Time: tc.due, Valid: true}
			w.f.due = []db.ListDuePortalBackupMachinesRow{{ID: w.machine, ClusterID: w.cluster, Vmid: 100, BackupSchedule: tc.schedule,
				BackupHour: 3, BackupNextAt: m.BackupNextAt}}
			w.eng.RunSchedules(context.Background())

			if started := len(w.cl.dumps) > 0; started != tc.wantStarted {
				t.Errorf("started %v, want %v", started, tc.wantStarted)
			}
			if moved := len(w.f.advanced) > 0; moved != tc.wantMoved {
				t.Fatalf("slot moved %v, want %v", moved, tc.wantMoved)
			}
			if tc.wantMoved {
				next := w.f.advanced[0].NextAt
				switch {
				case tc.schedule == "":
					if next.Valid {
						t.Errorf("an off schedule keeps a next run %v", next)
					}
				case !next.Valid || !next.Time.After(w.now) || next.Time.Minute() != ScheduleMinute(w.machine) || next.Time.Hour() != 3:
					t.Errorf("next run %v", next)
				}
			}
			if tc.wantAction != "" && !contains(w.f.actions(), tc.wantAction) {
				t.Errorf("audit %v, want %s", w.f.actions(), tc.wantAction)
			}
			if tc.wantStarted {
				row := w.f.backups[0]
				if !row.Scheduled || !row.DueAt.Valid || row.CreatedBy.Valid || len(w.f.taskRows) != 1 || w.f.taskRows[0].UserID != auth.SystemUserID {
					t.Errorf("a scheduled run is the system's and holds its slot: %+v", row)
				}
			}
		})
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// ---- marks and summary ----

func TestMarksAndSummary(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	other := uuid.New()
	mine := w.present(t0.Add(-5 * time.Hour))
	theirs := w.present(t0.Add(-4*time.Hour), func(p *db.PortalBackup) { p.CreatedBy = pgtype.UUID{Bytes: other, Valid: true} })
	sched := w.present(t0.Add(-3*time.Hour), func(p *db.PortalBackup) { p.Scheduled, p.CreatedBy = true, pgtype.UUID{} })
	going := w.present(t0.Add(-2*time.Hour), func(p *db.PortalBackup) { p.State = "deleting" })
	unread := w.present(t0.Add(-time.Hour))
	w.f.facts[4].State = "unreadable" // the facts of the last one do not vouch for it
	// Deleted by the portal and still listed: being deleted, so Restore stays off it. Found gone: not the portal's.
	justDeleted := w.present(t0.Add(-30*time.Minute), func(p *db.PortalBackup) { p.State = "deleted" })
	goneAway := w.present(t0.Add(-20*time.Minute), func(p *db.PortalBackup) { p.State, p.Failure = "deleted", "gone" })
	key := func(b *db.PortalBackup) MarkKey { return MarkKey{b.Storage, b.KeyNode, b.Volid} }
	provider := MarkKey{"store01", "", "store01:backup/vzdump-qemu-100-provider.vma.zst"}

	got, err := w.eng.Marks(context.Background(), w.machine, w.user, []MarkKey{key(mine), key(theirs), key(sched), key(going), key(unread), provider, key(justDeleted), key(goneAway)})
	if err != nil {
		t.Fatal(err)
	}
	want := []Mark{{OriginYou, false}, {OriginMember, false}, {OriginSchedule, false}, {OriginYou, true}, {OriginProvider, false}, {OriginProvider, false}, {OriginYou, true}, {OriginProvider, false}}
	for i, k := range []MarkKey{key(mine), key(theirs), key(sched), key(going), key(unread), provider, key(justDeleted), key(goneAway)} {
		if got[k] != want[i] {
			t.Errorf("key %d: %+v, want %+v", i, got[k], want[i])
		}
	}

	// Three present rows are vouched for (the deleting one and the unread one are not counted); a scheduled
	// backup is running; the manual ones of the last day (four, plus the failed one) are over the day's cap.
	w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, State: "running", Scheduled: true, CreatedAt: t0.Add(-time.Minute)})
	w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, State: "failed", CreatedAt: t0.Add(-time.Hour)})
	sum, err := w.eng.Summarize(context.Background(), w.machine)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Count != 3 || sum.Limit != 3 || sum.LeftToday != 0 || sum.Running == nil || !sum.Running.Scheduled {
		t.Errorf("summary %+v", sum)
	}
}

// The listing's last_failure is the machine's newest row only: a later run or success clears it.
func TestSummaryLastFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		rows []string // states, oldest first
		want bool
	}{
		{"no backups", nil, false},
		{"failed", []string{"failed"}, true},
		{"failed after a success", []string{"present", "failed"}, true},
		{"a success since", []string{"failed", "present"}, false},
		{"running since", []string{"failed", "running"}, false},
		{"succeeded and deleted since", []string{"failed", "deleted"}, false},
	} {
		w := newWorld(t)
		for i, state := range tc.rows {
			w.f.backups = append(w.f.backups, &db.PortalBackup{ID: uuid.New(), MachineID: w.machine, State: state, Scheduled: true,
				CreatedAt: t0.Add(time.Duration(i-len(tc.rows)) * time.Hour)})
		}
		sum, err := w.eng.Summarize(context.Background(), w.machine)
		if err != nil {
			t.Fatal(err)
		}
		if got := sum.LastFailure != nil; got != tc.want {
			t.Errorf("%s: last failure %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A backup the machine's finished backup made is the portal's in the listing at once, not only
// after the reconcile's next pass marks it present.
func TestMarksShowABackupBeforeTheReconcile(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	b := w.running(backupOpts{status: "completed", archive: true, factsUID: testUID})
	k := MarkKey{"store01", "", w.f.archives[0].Volid}
	got, err := w.eng.Marks(context.Background(), w.machine, w.user, []MarkKey{k})
	if err != nil {
		t.Fatal(err)
	}
	if got[k] != (Mark{Origin: OriginYou}) || b.State != "running" {
		t.Errorf("mark %+v, row %q; want the caller's, the row left to the reconcile", got[k], b.State)
	}
	// A delete finds that row, still running, rather than no row (the provider's).
	if id, state, found, err := w.eng.FindRow(context.Background(), w.machine, k.Storage, k.Node, k.Volid); err != nil || !found || id != b.ID || state != "running" {
		t.Errorf("FindRow = %v %q %v %v, want the running row", id, state, found, err)
	}
}

// A retried older trigger never deletes the machine's newest backup, whatever the limit.
func TestRotationNeverDeletesTheNewest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.machineRow().BackupLimit = 1
	trigger := w.present(t0.Add(-72*time.Hour), func(p *db.PortalBackup) { p.Rotated = false })
	middle := w.present(t0.Add(-48 * time.Hour))
	newest := w.present(t0.Add(-24 * time.Hour))
	w.eng.RunReconcile(context.Background())
	if middle.State != "deleting" || newest.State != "present" || trigger.State != "present" {
		t.Errorf("trigger %q middle %q newest %q", trigger.State, middle.State, newest.State)
	}
}

// A rotation delete whose task fails is not sent again every pass: that trigger's rotation is given up.
func TestRotationDeleteTaskFailureGivesUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	old := w.present(t0.Add(-48 * time.Hour))
	w.present(t0.Add(-47 * time.Hour))
	w.present(t0.Add(-46 * time.Hour))
	fresh := w.present(t0.Add(-time.Hour), func(p *db.PortalBackup) { p.Rotated = false })
	w.eng.RunReconcile(context.Background())
	w.f.tasks[old.DeleteUpid] = db.TaskHistory{Status: "failed"}
	w.now = w.now.Add(2 * time.Minute)
	w.eng.RunReconcile(context.Background())
	w.now = w.now.Add(2 * time.Minute)
	w.eng.RunReconcile(context.Background())
	if len(w.cl.deletes) != 1 || old.State != "present" || !fresh.Rotated {
		t.Errorf("delete calls %v, old %q, rotated %v", w.cl.deletes, old.State, fresh.Rotated)
	}
}

// Proxmox's refusal of a rotation's delete is audited once, and the rotation is given up, not asked again.
func TestRotationDeleteRefusalGivesUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.cl.deleteErr = &proxmox.APIError{StatusCode: 500, Message: "no"}
	w.present(t0.Add(-48 * time.Hour))
	w.present(t0.Add(-47 * time.Hour))
	w.present(t0.Add(-46 * time.Hour))
	fresh := w.present(t0.Add(-time.Hour), func(p *db.PortalBackup) { p.Rotated = false })
	for range 3 {
		w.now = w.now.Add(2 * time.Minute)
		w.eng.RunReconcile(context.Background())
	}
	if n := len(w.f.audit); n != 1 || w.f.audit[0].Action != "backup_deleted_failed" || !fresh.Rotated {
		t.Errorf("audit rows %v, rotated %v", w.f.actions(), fresh.Rotated)
	}
}

// A skipped run's audit row says what kept it from starting.
func TestASkippedRunSaysWhy(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	due := pgtype.Timestamptz{Time: t0, Valid: true}
	w.machineRow().BackupSchedule, w.machineRow().BackupNextAt, w.f.openRestores[w.machine] = "daily", due, 1
	w.f.due = []db.ListDuePortalBackupMachinesRow{{ID: w.machine, ClusterID: w.cluster, Vmid: 100, BackupSchedule: "daily", BackupNextAt: due}}
	w.eng.RunSchedules(context.Background())
	w.now = w.now.Add(7 * time.Hour)
	w.eng.RunSchedules(context.Background())
	if len(w.f.audit) != 1 || w.f.audit[0].Action != "backup_skipped" || !strings.Contains(string(w.f.audit[0].Details), `"reason":"restore_open"`) {
		t.Errorf("audit %v", w.f.audit)
	}
}

// A scheduled run Proxmox refused for good (audited by the engine) moves the slot on: it is not tried every
// minute for six hours. The runs that wait on something else stay due.
func TestRunSchedulesDefiniteRefusalMovesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	due := t0.Add(-time.Hour)
	m := w.machineRow()
	m.BackupSchedule, m.BackupHour, m.BackupNextAt = "daily", 3, pgtype.Timestamptz{Time: due, Valid: true}
	w.f.due = []db.ListDuePortalBackupMachinesRow{{ID: w.machine, ClusterID: w.cluster, Vmid: 100, BackupSchedule: "daily", BackupHour: 3, BackupNextAt: m.BackupNextAt}}
	w.cl.dumpErr = &proxmox.APIError{StatusCode: 500, Message: "no"}
	w.eng.RunSchedules(context.Background())
	if len(w.cl.dumps) != 1 || len(w.f.advanced) != 1 || !contains(w.f.actions(), "backup_created_failed") || len(w.f.backups) != 0 {
		t.Errorf("calls %d, moved %d, audit %v, rows %d", len(w.cl.dumps), len(w.f.advanced), w.f.actions(), len(w.f.backups))
	}
}

// Rotation counts a backup found already on its way out toward the excess: a person's delete racing it
// does not cost a second good backup.
func TestRotationCountsABackupAlreadyDeleting(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	olds := make([]*db.PortalBackup, 0, 4)
	for i := range 4 {
		olds = append(olds, w.present(t0.Add(-time.Duration(5-i)*24*time.Hour)))
	}
	fresh := w.present(t0.Add(-time.Hour), func(p *db.PortalBackup) { p.Rotated = false })
	w.f.afterList = func() { olds[0].State = "deleting" } // a person's delete lands between the list and the walk
	w.eng.RunReconcile(context.Background())
	if olds[1].State != "deleting" || olds[2].State != "present" || fresh.State != "present" {
		t.Errorf("states %q %q %q", olds[0].State, olds[1].State, olds[2].State)
	}
}

// The "OK" reply (the guest is not on that node yet) is a refusal too, but the inventory catches up: the slot
// stays due and the next minute tries again.
func TestRunSchedulesOKReplyKeepsTheSlotDue(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	due := t0.Add(-time.Hour)
	m := w.machineRow()
	m.BackupSchedule, m.BackupHour, m.BackupNextAt = "daily", 3, pgtype.Timestamptz{Time: due, Valid: true}
	w.f.due = []db.ListDuePortalBackupMachinesRow{{ID: w.machine, ClusterID: w.cluster, Vmid: 100, BackupSchedule: "daily", BackupHour: 3, BackupNextAt: m.BackupNextAt}}
	w.cl.reply = "OK"
	w.eng.RunSchedules(context.Background())
	if len(w.cl.dumps) != 1 || len(w.f.advanced) != 0 || len(w.f.backups) != 0 {
		t.Errorf("calls %d, moved %d, rows %d: want one call, the slot still due", len(w.cl.dumps), len(w.f.advanced), len(w.f.backups))
	}
}
