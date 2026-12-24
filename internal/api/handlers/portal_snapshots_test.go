package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
	"github.com/bigjakk/nexara/internal/proxmox"
)

var snapNow = time.Date(2026, 12, 16, 4, 12, 0, 0, time.UTC)

type fakeSnapStore struct {
	rows    []db.ListPortalSnapshotsRow
	pools   []db.StoragePool
	minFree int
	running bool               // a snapshot task of the guest is running
	forced  *portalReservation // what Reserve answers whatever the rows say
	limits  []int              // the limit each Reserve was given
	marked  []string
	removed []string
}

func (f *fakeSnapStore) MinFreePct(context.Context) (int, error) { return f.minFree, nil }
func (f *fakeSnapStore) Pools(context.Context, uuid.UUID) ([]db.StoragePool, error) {
	return f.pools, nil
}
func (f *fakeSnapStore) Rows(context.Context, uuid.UUID) ([]db.ListPortalSnapshotsRow, error) {
	return slices.Clone(f.rows), nil
}
func (f *fakeSnapStore) MarkPresent(_ context.Context, _ uuid.UUID, n string) error {
	f.marked = append(f.marked, n)
	return nil
}
func (f *fakeSnapStore) Remove(_ context.Context, _ uuid.UUID, n string) error {
	f.removed = append(f.removed, n)
	f.rows = slices.DeleteFunc(f.rows, func(r db.ListPortalSnapshotsRow) bool { return r.Name == n })
	return nil
}
func (f *fakeSnapStore) InFlight(context.Context, db.Vm) (bool, error) { return f.running, nil }
func (f *fakeSnapStore) Reserve(_ context.Context, _, user uuid.UUID, name string, limit int) (portalReservation, error) {
	f.limits = append(f.limits, limit)
	switch {
	case f.forced != nil:
		return *f.forced, nil
	case len(f.rows) >= limit:
		return portalAtLimit, nil
	}
	f.rows = append(f.rows, db.ListPortalSnapshotsRow{Name: name, State: "pending", CreatedAt: snapNow, CreatedBy: pgtype.UUID{Bytes: user, Valid: true}})
	return portalReserved, nil
}

type fakeSnapBackend struct {
	listed   []proxmox.Snapshot
	cfg      proxmox.VMConfig
	snapCfg  proxmox.VMConfig   // what every snapshot holds; the current one when nil
	pending  proxmox.VMConfig   // the pending view of the configuration; the current one when nil
	onlyNow  []proxmox.Snapshot // snapshots only a fresh listing shows
	cantSnap bool
	failWith error
	created  []proxmox.SnapshotParams
	rolled   []string
	keeps    []portalRollbackKeep // what each rollback was told to put back
	deleted  []string
}

func (f *fakeSnapBackend) Snapshots(_ fiber.Ctx, _ uuid.UUID, _ db.Vm, fresh bool) ([]proxmox.Snapshot, error) {
	if fresh {
		return append(slices.Clone(f.listed), f.onlyNow...), nil
	}
	return f.listed, nil
}
func (f *fakeSnapBackend) PendingConfig(fiber.Ctx, db.Vm) (proxmox.VMConfig, error) {
	if f.pending != nil {
		return f.pending, nil
	}
	return f.cfg, nil
}
func (f *fakeSnapBackend) Config(fiber.Ctx, db.Vm) (proxmox.VMConfig, error) { return f.cfg, nil }
func (f *fakeSnapBackend) SnapshotConfig(fiber.Ctx, db.Vm, string) (proxmox.VMConfig, error) {
	if f.snapCfg != nil {
		return f.snapCfg, nil
	}
	return f.cfg, nil
}
func (f *fakeSnapBackend) CanSnapshot(fiber.Ctx, db.Vm) (bool, error) { return !f.cantSnap, nil }
func (f *fakeSnapBackend) Create(_ fiber.Ctx, _ db.Vm, p proxmox.SnapshotParams) error {
	if f.failWith == nil {
		f.created = append(f.created, p)
	}
	return f.failWith
}
func (f *fakeSnapBackend) Rollback(_ fiber.Ctx, _ db.Vm, n string, keep portalRollbackKeep) error {
	if f.failWith == nil {
		f.rolled, f.keeps = append(f.rolled, n), append(f.keeps, keep)
	}
	return f.failWith
}
func (f *fakeSnapBackend) Delete(_ fiber.Ctx, _ db.Vm, n string) error {
	if f.failWith == nil {
		f.deleted = append(f.deleted, n)
	}
	return f.failWith
}

// snapWorld is one machine with the fakes behind its snapshot routes.
type snapWorld struct {
	dir    *portaltest.Directory
	id     uuid.UUID
	m      *portaltest.Machine
	store  *fakeSnapStore
	back   *fakeSnapBackend
	caller uuid.UUID
	app    *fiber.App
}

func newSnapWorld(t *testing.T) *snapWorld {
	t.Helper()
	w := &snapWorld{dir: &portaltest.Directory{On: true}, caller: uuid.New()}
	w.id, w.m = w.dir.Add()
	w.m.VM.HaState, w.m.VM.NodeID = "", portaltest.NodeID
	w.store = &fakeSnapStore{minFree: 15, pools: []db.StoragePool{
		{Storage: "store01", Type: "lvmthin", Active: true, Total: 1000, Avail: 500, Content: "vm-vol,rootdir"},
		{Storage: "store02", Type: "nfs", Active: true, Total: 1000, Avail: 500, Content: "images,vm-state", Shared: true},
	}}
	w.back = &fakeSnapBackend{cfg: proxmox.VMConfig{"scsi0": "store01:vm-100-disk-0,size=32G"}}
	h := &PortalSnapshotHandler{store: w.store, backend: w.back, now: func() time.Time { return snapNow }}

	app := fiber.New(fiber.Config{ErrorHandler: portalErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals(LocalsAuthMethod, AuthMethodSession)
		c.Locals("user_id", w.caller)
		c.Locals(LocalsPortalLoader, PortalDirectory(w.dir))
		return c.Next()
	})
	props := apischema.Properties{
		"machine_id":  {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"name":        {Type: apischema.String, Source: apischema.SourcePath, Optional: true},
		"description": {Type: apischema.String, Optional: true},
		"memory":      {Type: apischema.Boolean, Optional: true},
	}
	mount := func(method, suffix string, perm portal.Permission, fn func(fiber.Ctx, *apischema.Params) error) {
		app.Add([]string{method}, "/portal/machines/:machine_id"+suffix, RequirePortalPermission(perm),
			withRequestParams(t, props, []string{"machine_id", "name"}, fn))
	}
	mount("GET", "/snapshots", portal.SnapshotRead, h.List)
	mount("POST", "/snapshots", portal.SnapshotCreate, h.Create)
	mount("POST", "/snapshots/:name/rollback", portal.SnapshotRollback, h.Rollback)
	mount("DELETE", "/snapshots/:name", portal.SnapshotDelete, h.Delete)
	w.app = app
	return w
}

func (w *snapWorld) asContainer() { w.m.VM.Type, w.m.Row.GuestType = "lxc", "lxc" }

// do sends a request to the machine and returns the status, the decoded body and the raw body.
func (w *snapWorld) do(t *testing.T, method, suffix, body string) (int, map[string]any, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/portal/machines/"+w.id.String()+suffix, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.app.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, suffix, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out, string(raw)
}

func portalSnapRow(name, state string, age time.Duration, by uuid.UUID, email string) db.ListPortalSnapshotsRow {
	r := db.ListPortalSnapshotsRow{Name: name, State: state, CreatedAt: snapNow.Add(-age)}
	if by != uuid.Nil {
		r.CreatedBy = pgtype.UUID{Bytes: by, Valid: true}
	}
	r.CreatedByEmail = email
	return r
}

func portalSnapAt(name string, ago time.Duration, vmstate int) proxmox.Snapshot {
	return proxmox.Snapshot{Name: name, Description: "d-" + name, SnapTime: snapNow.Add(-ago).Unix(), VMState: vmstate}
}

// The rules that need no I/O.
func TestPortalSnapshotRules(t *testing.T) {
	t.Parallel()
	t.Run("reconcile", func(t *testing.T) {
		t.Parallel()
		rows := []db.ListPortalSnapshotsRow{
			portalSnapRow("listed-pending", "pending", time.Minute, uuid.Nil, ""),
			portalSnapRow("young-pending", "pending", time.Minute, uuid.Nil, ""),
			portalSnapRow("old-pending", "pending", portalSnapshotPendingTTL+time.Second, uuid.Nil, ""),
			portalSnapRow("listed-present", "present", time.Hour, uuid.Nil, ""),
			portalSnapRow("gone-present", "present", time.Hour, uuid.Nil, ""),
			portalSnapRow("just-changed", "present", time.Hour, uuid.Nil, ""), // another replica's listing may be older
		}
		rows[len(rows)-1].Settling = true
		live := map[string]bool{"listed-pending": true, "listed-present": true}
		keep, mark, drop, owned := portalSnapshotReconcile(rows, live, snapNow)
		names := func(rs []db.ListPortalSnapshotsRow) []string {
			out := make([]string, 0, len(rs))
			for _, r := range rs {
				out = append(out, r.Name)
			}
			return out
		}
		if got, want := names(keep), []string{"listed-pending", "young-pending", "listed-present", "just-changed"}; !slices.Equal(got, want) {
			t.Errorf("keep = %v, want %v", got, want)
		}
		if !slices.Equal(mark, []string{"listed-pending"}) || !slices.Equal(drop, []string{"old-pending", "gone-present"}) {
			t.Errorf("mark = %v, drop = %v", mark, drop)
		}
		if len(owned) != 2 || !owned["listed-pending"] {
			t.Errorf("owned = %v", owned)
		}
	})
	t.Run("space", func(t *testing.T) {
		t.Parallel()
		pool := func(name string, active bool, total, avail int64) db.StoragePool {
			return db.StoragePool{Storage: name, Active: active, Total: total, Avail: avail}
		}
		cfg := proxmox.VMConfig{"scsi0": "a:vm-1-disk-0", "scsi1": "b:vm-1-disk-1", "ide2": "c:iso/x.iso,media=cdrom", "hostpci0": "0000:00:01.0"}
		tests := []struct {
			name  string
			pools []db.StoragePool
			min   int
			mem   bool
			want  portalSpace
		}{
			{"both above the floor", []db.StoragePool{pool("a", true, 100, 15), pool("b", true, 100, 90)}, 15, false, portalSpaceOK},
			{"one below", []db.StoragePool{pool("a", true, 100, 14), pool("b", true, 100, 90)}, 15, false, portalSpaceLow},
			{"a floor of zero", []db.StoragePool{pool("a", true, 100, 0), pool("b", true, 100, 0)}, 0, false, portalSpaceOK},
			{"a storage with no row", []db.StoragePool{pool("a", true, 100, 90)}, 15, false, portalSpaceUnknown},
			{"an inactive storage", []db.StoragePool{pool("a", false, 100, 90), pool("b", true, 100, 90)}, 15, false, portalSpaceUnknown},
			{"a storage of no size", []db.StoragePool{pool("a", true, 0, 0), pool("b", true, 100, 90)}, 15, false, portalSpaceUnknown},
			{"a shortage beats an unknown", []db.StoragePool{pool("a", true, 100, 1)}, 15, false, portalSpaceLow},
			{"memory: the state goes to a disk's storage", []db.StoragePool{pool("a", true, 100, 90), pool("b", true, 100, 90)}, 15, true, portalSpaceOK},
		}
		for _, tc := range tests {
			if got := portalSnapshotSpace(cfg, tc.pools, tc.min, tc.mem); got != tc.want {
				t.Errorf("%s: = %v, want %v", tc.name, got, tc.want)
			}
		}
		// With memory the state's storage is judged too: the configured one, short or unknown.
		withState := proxmox.VMConfig{"scsi0": "a:vm-1-disk-0", "vmstatestorage": "s"}
		for _, tc := range []struct {
			pools []db.StoragePool
			want  portalSpace
		}{
			{[]db.StoragePool{pool("a", true, 100, 90), pool("s", true, 100, 1)}, portalSpaceLow},
			{[]db.StoragePool{pool("a", true, 100, 90)}, portalSpaceUnknown},
		} {
			if got := portalSnapshotSpace(withState, tc.pools, 15, true); got != tc.want {
				t.Errorf("vmstatestorage: = %v, want %v", got, tc.want)
			}
		}
	})
	t.Run("vmstate storage", func(t *testing.T) {
		t.Parallel()
		pool := func(name, typ, content string, shared bool) db.StoragePool {
			return db.StoragePool{Storage: name, Type: typ, Content: content, Shared: shared}
		}
		disks := proxmox.VMConfig{"scsi0": "store03:vm-1-disk-0", "scsi1": "store04:1/vm-1-disk-1.qcow2", "scsi2": "store05:vm-1-disk-2"}
		pools := []db.StoragePool{
			pool("store03", "lvmthin", "vm-vol,rootdir", false), pool("store04", "nfs", "images,vm-state", true),
			pool("store05", "rbd", "images,rootdir", true), pool("store06", "lvmthin", "images,rootdir", false),
		}
		for name, tc := range map[string]struct {
			cfg  proxmox.VMConfig
			want string
		}{
			"the configured one":                             {proxmox.VMConfig{"vmstatestorage": "elsewhere", "scsi0": "store03:x"}, "elsewhere"},
			"shared, file-based over another shared":         {disks, "store04"},
			"images content takes the state too":             {proxmox.VMConfig{"scsi0": "store06:x"}, "store06"},
			"local when the only disk's storage excludes it": {proxmox.VMConfig{"scsi0": "store03:x"}, "local"},
			"local for a VM with no disk":                    {proxmox.VMConfig{}, "local"},
		} {
			if got := portalVMStateStorage(tc.cfg, pools); got != tc.want {
				t.Errorf("%s: = %q, want %q", name, got, tc.want)
			}
		}
	})
	t.Run("config comparison", func(t *testing.T) {
		t.Parallel()
		vm := proxmox.VMConfig{
			"memory": "2048", "net0": "virtio=02:00:00:00:00:01,bridge=vmbr0", "cores": 2, "snaptime": 1, "parent": "a",
			"scsi0": "store01:vm-1-disk-0,size=32G,iops_rd=100", "digest": "x", "description": "mine",
		}
		ct := proxmox.VMConfig{"memory": 512, "cmode": "tty", "rootfs": "store01:subvol-1-disk-0,size=8G", "mp0": "/srv,mp=/mnt", "lxc.cap.drop": "x"}
		with := func(base proxmox.VMConfig, k string, v any) proxmox.VMConfig {
			out := maps.Clone(base)
			if v == nil {
				delete(out, k)
			} else {
				out[k] = v
			}
			return out
		}
		tests := []struct {
			name    string
			snap    proxmox.VMConfig
			view    proxmox.VMConfig
			changed bool
		}{
			{"the same, metadata apart", vm, with(with(with(vm, "snaptime", 2), "digest", "y"), "description", "yours"), false},
			{"a VLAN tag on net0", vm, with(vm, "net0", "virtio=02:00:00:00:00:01,bridge=vmbr0,tag=20"), true},
			{"a memory cut", vm, with(vm, "memory", "1024"), true},
			{"a serial port added", vm, with(vm, "serial0", "socket"), true},
			{"a disk's iops limit", vm, with(vm, "scsi0", "store01:vm-1-disk-0,size=32G,iops_rd=10"), true},
			{"a disk's volume and size only", vm, with(vm, "scsi0", "store09:vm-9-disk-3,size=64G,iops_rd=100"), false},
			{"an unused volume on the current side only", vm, with(vm, "unused0", "store01:vm-1-disk-9"), false},
			{"a disk added since", vm, with(vm, "scsi1", "store01:vm-1-disk-1"), true},
			{"a CD-ROM drive removed, and from the boot order", with(with(vm, "ide3", "store01:iso/a.iso,media=cdrom"), "boot", "order=scsi0;ide3"), with(vm, "boot", "order=scsi0"), false},
			{"a hot-unplugged SCSI CD-ROM drive still in the boot order", with(with(vm, "scsi3", "none,media=cdrom"), "boot", "order=scsi0;scsi3"), with(vm, "boot", "order=scsi0;scsi3"), false},
			{"the host's own drive attached", vm, with(vm, "ide2", "cdrom,media=cdrom"), true},
			{"the host's own drive removed", with(vm, "ide2", "/dev/sr0,media=cdrom"), vm, true},
			{"a cloud-init drive removed", with(vm, "ide0", "store01:vm-1-cloudinit,media=cdrom"), vm, true},
			{"a container's console mode", ct, with(ct, "cmode", "shell"), true},
			{"a container's raw lxc key removed", ct, with(ct, "lxc.cap.drop", nil), true},
			{"a bind mount's host path", ct, with(ct, "mp0", "/etc,mp=/mnt"), true},
			{"a container's rootfs size only", ct, with(ct, "rootfs", "store01:subvol-1-disk-0,size=16G"), false},
		}
		for _, tc := range tests {
			if got := portal.ConfigChanged(tc.snap, tc.view); got != tc.changed {
				t.Errorf("%s: = %v, want %v", tc.name, got, tc.changed)
			}
		}
	})
	t.Run("description", func(t *testing.T) {
		t.Parallel()
		long := strings.Repeat("é", 250)
		for in, want := range map[string]string{
			"  before upgrade\n\t": "before upgrade", "a\x00b\r\nc": "abc", "": "", long: strings.Repeat("é", 200),
		} {
			if got := portalSnapshotDescription(in); got != want {
				t.Errorf("%q = %q, want %q", in, got, want)
			}
		}
	})
}

// The list: what each snapshot is marked as, in what order, and what the reconcile does to the rows.
func TestPortalSnapshotList(t *testing.T) {
	t.Parallel()
	other := uuid.New()
	w := newSnapWorld(t)
	w.back.listed = []proxmox.Snapshot{
		portalSnapAt("staff-one", 3*time.Hour, 0),
		portalSnapAt("portal-mine", time.Hour, 1),
		portalSnapAt("portal-theirs", 2*time.Hour, 0),
		portalSnapAt("portal-gone-account", 4*time.Hour, 0),
		{Name: "current", Parent: "portal-mine"},
	}
	w.store.rows = []db.ListPortalSnapshotsRow{
		portalSnapRow("portal-mine", "pending", time.Hour, w.caller, "me@example.com"),
		portalSnapRow("portal-theirs", "present", 2*time.Hour, other, "alice@example.com"),
		portalSnapRow("portal-gone-account", "present", 4*time.Hour, uuid.Nil, ""),
		portalSnapRow("portal-new", "pending", time.Minute, w.caller, "me@example.com"),
		portalSnapRow("portal-lost", "present", 5*time.Hour, w.caller, "me@example.com"),
	}
	status, body, raw := w.do(t, "GET", "/snapshots", "")
	if status != 200 || body["supported"] != true || body["limit"] != float64(3) || body["used"] != float64(4) || body["memory_allowed"] != true {
		t.Fatalf("status %d: %s", status, raw)
	}
	type item struct {
		name, source, by  string
		pending, del, mem bool
	}
	listed := body["items"].([]any)
	got := make([]item, 0, len(listed))
	for _, it := range listed {
		m := it.(map[string]any)
		by, _ := m["taken_by"].(string)
		got = append(got, item{m["name"].(string), m["source"].(string), by, m["pending"] == true, m["can_delete"] == true, m["memory"] == true})
	}
	want := []item{
		{"portal-new", "portal", "you", true, false, false}, // pending: newest, not deletable yet
		{"portal-mine", "portal", "you", false, true, true},
		{"portal-theirs", "portal", "alice@example.com", false, true, false},
		{"staff-one", "provider", "", false, false, false},
		{"portal-gone-account", "portal", "", false, true, false}, // taken_by null
	}
	if !slices.Equal(got, want) {
		t.Errorf("items = %+v\nwant   %+v", got, want)
	}
	if !slices.Equal(w.store.marked, []string{"portal-mine"}) || !slices.Equal(w.store.removed, []string{"portal-lost"}) {
		t.Errorf("marked %v removed %v, want the listed pending row marked and the lost row dropped", w.store.marked, w.store.removed)
	}
	if strings.Contains(raw, "d-staff-one") || !strings.Contains(raw, "d-portal-theirs") {
		t.Errorf("descriptions: a provider's is sent empty, the portal's own are kept: %s", raw)
	}
	for _, leak := range []string{"UPID", "current", "pve-01", "storage", "store01", "987654321", "pool-sentinel"} {
		if strings.Contains(raw, leak) {
			t.Errorf("body carries %q: %s", leak, raw)
		}
	}
}

// One wiring table for the gate's answers and the capability branch of the list.
func TestPortalSnapshotListGate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		setup  func(w *snapWorld)
		status int
		slug   string
		body   []string // fragments of the answer
	}{
		{"a suspended machine still reads", func(w *snapWorld) {
			w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
		}, 200, "", []string{`"supported":true`}},
		{"no guest", func(w *snapWorld) { w.m.VM = nil }, 409, "machine_unavailable", nil},
		{"a member without snapshot.read", func(w *snapWorld) {
			w.m.Row.IsOwner, w.m.Row.MemberPermissions = false, []string{string(portal.ControlStart)}
		}, 403, "", nil},
		{"a raw disk on file storage", func(w *snapWorld) {
			w.back.cfg = proxmox.VMConfig{"scsi0": "store02:100/vm-100-disk-0.raw"}
			w.store.rows = []db.ListPortalSnapshotsRow{portalSnapRow("portal-x", "present", time.Hour, uuid.Nil, "")}
			w.back.listed = []proxmox.Snapshot{portalSnapAt("portal-x", time.Hour, 0)}
		}, 200, "", []string{`"supported":false`, `"used":1`, `"items":[]`}},
		{"a container does not allow memory", func(w *snapWorld) {
			w.asContainer()
		}, 200, "", []string{`"memory_allowed":false`}},
		{"a container the feature check refuses", func(w *snapWorld) {
			w.asContainer()
			w.back.cantSnap = true
		}, 200, "", []string{`"supported":false`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newSnapWorld(t)
			tc.setup(w)
			status, _, raw := w.do(t, "GET", "/snapshots", "")
			if status != tc.status || !strings.Contains(raw, `"slug":"`+tc.slug+`"`) && tc.slug != "" {
				t.Errorf("status %d: %s, want %d slug %q", status, raw, tc.status, tc.slug)
			}
			for _, frag := range tc.body {
				if !strings.Contains(raw, frag) {
					t.Errorf("body %s lacks %s", raw, frag)
				}
			}
		})
	}
}

// Create: every refusal in the order the plan gives, then the dispatch and what it does to the row.
func TestPortalSnapshotCreate(t *testing.T) {
	t.Parallel()
	reserve := func(r portalReservation) *portalReservation { return &r }
	tests := []struct {
		name    string
		body    string
		setup   func(w *snapWorld)
		status  int
		slug    string
		sent    int  // snapshots sent to Proxmox
		reserve bool // a slot was taken
		keeps   bool // the pending row is still there at the end
	}{
		{"takes one", `{"description": " before the upgrade\n", "memory": true}`, func(w *snapWorld) { w.back.cfg["vmstatestorage"] = "store02" }, 202, "", 1, true, false},
		{"the limit comes first", `{"memory": true}`, func(w *snapWorld) {
			w.m.Row.SnapshotLimit = 1
			w.asContainer()
			w.store.rows = []db.ListPortalSnapshotsRow{portalSnapRow("portal-a", "pending", time.Minute, w.caller, "")}
		}, 409, "snapshot_limit", 0, false, false},
		{"memory on a container", `{"memory": true}`, func(w *snapWorld) { w.asContainer() }, 409, "memory_not_allowed", 0, false, false},
		{"memory the machine does not allow", `{"memory": true}`, func(w *snapWorld) { w.m.Row.MemorySnapshots = false }, 409, "memory_not_allowed", 0, false, false},
		{"a raw disk on file storage", `{}`, func(w *snapWorld) {
			w.back.cfg = proxmox.VMConfig{"scsi0": "store02:100/vm-100-disk-0.raw"}
		}, 409, "not_supported", 0, false, false},
		{"below the floor", `{}`, func(w *snapWorld) { w.store.pools[0].Avail = 100 }, 409, "low_space", 0, false, false},
		{"a storage nobody reports on", `{}`, func(w *snapWorld) { w.store.pools = nil }, 503, "unavailable", 0, false, false},
		{"a held lock", `{}`, func(w *snapWorld) { w.m.VM.LockState = "backup" }, 409, "machine_busy", 0, false, false},
		{"the last slot taken in between", `{}`, func(w *snapWorld) { w.store.forced = reserve(portalAtLimit) }, 409, "snapshot_limit", 0, true, false},
		{"the same name twice in a second", `{}`, func(w *snapWorld) { w.store.forced = reserve(portalNameTaken) }, 409, "machine_busy", 0, true, false},
		{"proxmox refuses", `{}`, func(w *snapWorld) {
			w.back.failWith = errors.New("500 on pve-01 192.0.2.5: UPID:pve-01:0000A1B2 token secret")
		}, 502, "snapshot_failed", 0, true, false},
		{"proxmox says the guest is locked", `{}`, func(w *snapWorld) { w.back.failWith = errors.New("VM is locked (backup)") }, 409, "machine_busy", 0, true, false},
		{"memory with no storage that takes the state", `{"memory": true}`, nil, 503, "unavailable", 0, false, false},
		{"a snapshot task is running", `{}`, func(w *snapWorld) { w.store.running = true }, 409, "machine_busy", 0, false, false},
		{"the generated name is already listed", `{}`, func(w *snapWorld) {
			w.back.onlyNow = []proxmox.Snapshot{{Name: "portal-20261216-041200"}} // a cached listing would not show it
		}, 409, "machine_busy", 0, false, false},
		{"a timeout may have reached proxmox", `{}`, func(w *snapWorld) {
			w.back.failWith = fmt.Errorf("%w: connection reset", proxmox.ErrConnectionFailed)
		}, 502, "snapshot_failed", 0, true, true},
		{"suspended", `{}`, func(w *snapWorld) {
			w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
		}, 409, "machine_suspended", 0, false, false},
		{"a member without snapshot.create", `{}`, func(w *snapWorld) {
			w.m.Row.IsOwner, w.m.Row.MemberPermissions = false, []string{string(portal.SnapshotRead)}
		}, 403, "", 0, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newSnapWorld(t)
			if tc.setup != nil {
				tc.setup(w)
			}
			status, _, raw := w.do(t, "POST", "/snapshots", tc.body)
			if status != tc.status || !strings.Contains(raw, `"slug":"`+tc.slug+`"`) && tc.slug != "" {
				t.Fatalf("status %d: %s, want %d slug %q", status, raw, tc.status, tc.slug)
			}
			if len(w.back.created) != tc.sent || (len(w.store.limits) > 0) != tc.reserve {
				t.Errorf("sent %d, reserved %v, want %d and %v", len(w.back.created), w.store.limits, tc.sent, tc.reserve)
			}
			if status == 202 {
				name := "portal-20261216-041200"
				if raw != `{"name":"`+name+`","status":"requested"}` && raw != `{"status":"requested","name":"`+name+`"}` {
					t.Errorf("body = %s", raw)
				}
				if p := w.back.created[0]; p.SnapName != name || p.Description != "before the upgrade" || !p.VMState {
					t.Errorf("sent %+v", p)
				}
				if w.store.limits[0] != 3 {
					t.Errorf("reserved against limit %d, want the machine's 3", w.store.limits[0])
				}
			}
			// A dispatch that failed gives the slot back.
			if tc.keeps && len(w.store.rows) != 1 {
				t.Errorf("rows %v, want the pending row kept: the request may have been sent", w.store.rows)
			}
			if !tc.keeps && (status == 502 || tc.slug == "machine_busy" && tc.reserve && tc.name != "the same name twice in a second") {
				if len(w.store.rows) != 0 || len(w.store.removed) != 1 {
					t.Errorf("rows %v removed %v, want the pending row removed", w.store.rows, w.store.removed)
				}
			}
			for _, leak := range []string{"UPID", "pve-01", "192.0.2.5", "secret", "upid"} {
				if strings.Contains(raw, leak) {
					t.Errorf("body %s carries %q", raw, leak)
				}
			}
		})
	}
}

// Rollback and delete: the live list decides what exists, the record what the portal may delete.
func TestPortalSnapshotRollbackAndDelete(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		method string
		path   string
		setup  func(w *snapWorld)
		status int
		slug   string
		rolled []string
		gone   []string
	}{
		{"rollback to a provider snapshot", "POST", "/snapshots/staff-one/rollback", nil, 202, "", []string{"staff-one"}, nil},
		{"rollback to a snapshot that is not listed", "POST", "/snapshots/portal-ghost/rollback", nil, 404, "snapshot_not_found", nil, nil},
		{"rollback over a change the provider made", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) {
			w.back.snapCfg = proxmox.VMConfig{"scsi0": "store01:vm-100-disk-0,size=32G", "memory": "1024"}
			w.back.cfg["memory"] = "4096"
		}, 409, "config_changed", nil, nil},
		{"rollback over a pending cut a running guest has not applied", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) {
			w.back.cfg["memory"] = "2048"
			w.back.snapCfg = proxmox.VMConfig{"scsi0": "store01:vm-100-disk-0,size=32G", "memory": "2048"}
			w.back.pending = proxmox.VMConfig{"scsi0": "store01:vm-100-disk-0,size=32G", "memory": "1024"}
		}, 409, "config_changed", nil, nil},
		{"rollback while a snapshot task runs", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) { w.store.running = true }, 409, "machine_busy", nil, nil},
		{"delete while a snapshot task runs", "DELETE", "/snapshots/portal-mine", func(w *snapWorld) { w.store.running = true }, 409, "machine_busy", nil, nil},
		{"rollback while locked", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) { w.m.VM.LockState = "backup" }, 409, "machine_busy", nil, nil},
		{"rollback to an older snapshot on ZFS", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) {
			w.store.pools[0].Type = "zfspool"
		}, 409, "not_newest", nil, nil},
		{"rollback to the newest on ZFS", "POST", "/snapshots/portal-mine/rollback", func(w *snapWorld) {
			w.store.pools[0].Type = "zfspool"
		}, 202, "", []string{"portal-mine"}, nil},
		{"rollback the task would refuse", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) {
			w.back.failWith = errors.New("can't rollback, 'x' is not most recent snapshot on 'pve-01:vm-1'")
		}, 409, "not_newest", nil, nil},
		{"rollback proxmox refuses", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) {
			w.back.failWith = errors.New("500 on pve-01 192.0.2.5 UPID:x")
		}, 502, "snapshot_failed", nil, nil},
		{"delete a portal snapshot", "DELETE", "/snapshots/portal-mine", nil, 202, "", nil, []string{"portal-mine"}},
		{"delete a provider snapshot", "DELETE", "/snapshots/staff-one", nil, 403, "provider_snapshot", nil, nil},
		{"delete one that is not listed", "DELETE", "/snapshots/portal-ghost", nil, 404, "snapshot_not_found", nil, nil},
		{"delete while locked", "DELETE", "/snapshots/portal-mine", func(w *snapWorld) { w.m.VM.LockState = "backup" }, 409, "machine_busy", nil, nil},
		{"delete as a member without snapshot.delete", "DELETE", "/snapshots/portal-mine", func(w *snapWorld) {
			w.m.Row.IsOwner, w.m.Row.MemberPermissions = false, []string{string(portal.SnapshotRead), string(portal.SnapshotRollback)}
		}, 403, "", nil, nil},
		{"rollback on a suspended machine", "POST", "/snapshots/staff-one/rollback", func(w *snapWorld) {
			w.m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
		}, 409, "machine_suspended", nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newSnapWorld(t)
			w.back.listed = []proxmox.Snapshot{portalSnapAt("staff-one", 3*time.Hour, 0), portalSnapAt("portal-mine", time.Hour, 0), {Name: "current", Parent: "portal-mine"}}
			w.store.rows = []db.ListPortalSnapshotsRow{portalSnapRow("portal-mine", "present", time.Hour, w.caller, "")}
			if tc.setup != nil {
				tc.setup(w)
			}
			status, _, raw := w.do(t, tc.method, tc.path, "")
			if status != tc.status || !strings.Contains(raw, `"slug":"`+tc.slug+`"`) && tc.slug != "" {
				t.Fatalf("status %d: %s, want %d slug %q", status, raw, tc.status, tc.slug)
			}
			if !slices.Equal(w.back.rolled, tc.rolled) || !slices.Equal(w.back.deleted, tc.gone) {
				t.Errorf("rolled %v deleted %v, want %v and %v", w.back.rolled, w.back.deleted, tc.rolled, tc.gone)
			}
			if status == 202 && raw != `{"status":"requested"}` {
				t.Errorf("body = %s, want only the status", raw)
			}
			for _, leak := range []string{"UPID", "pve-01", "192.0.2.5", "upid"} {
				if strings.Contains(raw, leak) {
					t.Errorf("body %s carries %q", raw, leak)
				}
			}
		})
	}
}

// One machine takes a few snapshot actions a minute, whoever asks.
func TestPortalSnapshotMachineBudget(t *testing.T) {
	t.Parallel()
	w := newSnapWorld(t)
	var last int
	for range portalSnapshotMachineBudget + 1 {
		last, _, _ = w.do(t, "DELETE", "/snapshots/portal-ghost", "")
	}
	if last != 429 {
		t.Errorf("action %d = %d, want 429", portalSnapshotMachineBudget+1, last)
	}
}

// The portal keeps its snapshot-name prefix: an admin create and a schedule prefix may not use it.
func TestPortalSnapshotPrefixIsReserved(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"portal-20261216-041200", "Portal-x"} {
		if err := snapshotNameError(qemuSnapshot, name); err == nil {
			t.Errorf("an admin create named %q is allowed", name)
		}
		if err := snapshotNameError(lxcSnapshot, name); err == nil {
			t.Errorf("an admin container create named %q is allowed", name)
		}
	}
	for name, want := range map[string]bool{"before-upgrade": false, "portalx": false} {
		if err := snapshotNameError(qemuSnapshot, name); (err != nil) != want {
			t.Errorf("%q: %v", name, err)
		}
	}
	if err := validateSnapshotScheduleParams("snapshot", "vm", json.RawMessage(`{"snap_name":"portal"}`)); err == nil {
		t.Error("a schedule prefix of portal is allowed")
	}
}

// A snapshot from before the owner's tenure (or with no time) is the provider's: it never counts,
// and cannot be rolled back to or deleted; one from the tenure works as before.
func TestPortalSnapshotTenure(t *testing.T) {
	t.Parallel()
	w := newSnapWorld(t)
	w.m.Row.TenureStartedAt = snapNow.Add(-90 * time.Minute)
	w.back.listed = []proxmox.Snapshot{
		portalSnapAt("portal-old", 2*time.Hour, 1),
		portalSnapAt("staff-old", 3*time.Hour, 0),
		{Name: "no-time"},
		portalSnapAt("portal-new", time.Hour, 0),
		portalSnapAt("staff-ahead", 90*time.Minute-90*time.Second, 0), // a node running 90 s ahead: still the previous tenant's
		portalSnapAt("staff-later", 90*time.Minute-5*time.Minute, 0),  // clearly of this tenure
		portalSnapAt("portal-lag", 90*time.Minute+30*time.Second, 0),  // a node running behind: its record settles it
		{Name: "current", Parent: "portal-new"},
	}
	w.store.rows = []db.ListPortalSnapshotsRow{
		portalSnapRow("portal-old", "present", 3*time.Hour, w.caller, "me@example.com"),
		portalSnapRow("no-time", "present", 3*time.Hour, w.caller, "me@example.com"),
		portalSnapRow("portal-new", "present", time.Hour, w.caller, "me@example.com"),
		portalSnapRow("portal-lag", "present", 90*time.Minute-10*time.Second, w.caller, "me@example.com"),
	}
	status, body, raw := w.do(t, "GET", "/snapshots", "")
	if status != 200 || body["used"] != float64(2) {
		t.Fatalf("status %d, want used 2 (this tenure's only): %s", status, raw)
	}
	type item struct {
		source, by string
		del, roll  bool
	}
	got := map[string]item{}
	for _, it := range body["items"].([]any) {
		m := it.(map[string]any)
		by, _ := m["taken_by"].(string)
		got[m["name"].(string)] = item{m["source"].(string), by, m["can_delete"] == true, m["can_rollback"] == true}
	}
	want := map[string]item{
		"portal-old": {"provider", "", false, false}, "staff-old": {"provider", "", false, false},
		"no-time": {"provider", "", false, false}, "portal-new": {"portal", "you", true, true},
		"staff-ahead": {"provider", "", false, false}, "staff-later": {"provider", "", false, true}, "portal-lag": {"portal", "you", true, true},
	}
	if !maps.Equal(got, want) {
		t.Errorf("items = %+v\nwant   %+v", got, want)
	}
	for _, tc := range []struct {
		method, path string
		status       int
		slug         string
	}{
		{"POST", "/snapshots/portal-old/rollback", 403, "previous_tenure"},
		{"POST", "/snapshots/staff-old/rollback", 403, "previous_tenure"},
		{"POST", "/snapshots/staff-ahead/rollback", 403, "previous_tenure"},
		{"DELETE", "/snapshots/portal-old", 403, "previous_tenure"},
		{"POST", "/snapshots/portal-new/rollback", 202, ""},
		{"DELETE", "/snapshots/portal-new", 202, ""},
	} {
		status, _, raw := w.do(t, tc.method, tc.path, "")
		if status != tc.status || !strings.Contains(raw, `"slug":"`+tc.slug+`"`) && tc.slug != "" {
			t.Errorf("%s %s = %d %s, want %d %q", tc.method, tc.path, status, raw, tc.status, tc.slug)
		}
	}
	if !slices.Equal(w.back.rolled, []string{"portal-new"}) || !slices.Equal(w.back.deleted, []string{"portal-new"}) {
		t.Errorf("sent rollbacks %v deletes %v, want only the tenure's snapshot", w.back.rolled, w.back.deleted)
	}
}

// tagsClient answers a task's reads from statuses in turn and records the configuration writes.
type tagsClient struct {
	statuses []proxmox.TaskStatus
	cfg      proxmox.VMConfig
	later    proxmox.VMConfig // laid over cfg by a write, taken or refused
	wrote    []map[string]string
	refusals []error // what the first writes are answered
	ct       bool    // the container calls were used
}

func (f *tagsClient) write(fields map[string]string) error {
	f.wrote = append(f.wrote, fields)
	maps.Copy(f.cfg, f.later)
	if len(f.refusals) == 0 {
		return nil
	}
	err := f.refusals[0]
	f.refusals = f.refusals[1:]
	return err
}

func (f *tagsClient) GetTaskStatus(context.Context, string, string) (*proxmox.TaskStatus, error) {
	st := f.statuses[0]
	if len(f.statuses) > 1 {
		f.statuses = f.statuses[1:]
	}
	return &st, nil
}
func (f *tagsClient) GetVMConfig(context.Context, string, int) (proxmox.VMConfig, error) {
	return f.cfg, nil
}
func (f *tagsClient) GetCTConfig(context.Context, string, int) (proxmox.VMConfig, error) {
	f.ct = true
	return f.cfg, nil
}
func (f *tagsClient) SetVMConfig(_ context.Context, _ string, _ int, fields map[string]string) error {
	return f.write(fields)
}
func (f *tagsClient) SetContainerConfig(_ context.Context, _ string, _ int, fields map[string]string) error {
	f.ct = true
	return f.write(fields)
}

// A rollback takes the snapshot's tags and CD-ROM drives: the provider's go back once it ended, guarded by
// the digest. One that failed starting the VM has the snapshot's too, one that failed before has not. A
// refused write is tried again, but never over an edit made meanwhile.
func TestPutBackAfterRollback(t *testing.T) {
	t.Parallel()
	running, ok := proxmox.TaskStatus{Status: "running"}, proxmox.TaskStatus{Status: "stopped", ExitStatus: "OK"}
	broken := proxmox.TaskStatus{Status: "stopped", ExitStatus: "volume 'store01:iso/a.iso' does not exist"}
	locked := errors.New("VM is locked (backup)")
	tag, disc := map[string]string{"tags": "tag01", "digest": "d1"}, map[string]string{"ide2": "none,media=cdrom", "digest": "d1"}
	const none, isoA, isoB = "none,media=cdrom", "store01:iso/a.iso,media=cdrom", "store01:iso/b.iso,media=cdrom"
	type cfg = proxmox.VMConfig
	for name, tc := range map[string]struct {
		task            proxmox.TaskStatus
		kind            string
		keep, snap, now cfg // now is what a read answers
		later           cfg // what one answers after the first write
		refusals        []error
		want            []map[string]string // the writes
		err             error
	}{
		"the provider's tags go back":            {task: ok, kind: "qemu", keep: cfg{"tags": "tag01"}, snap: cfg{"tags": "tag02"}, now: cfg{"tags": "tag02"}, want: []map[string]string{tag}},
		"a container's, through its own config":  {task: ok, kind: "lxc", keep: cfg{"tags": "tag01"}, want: []map[string]string{tag}},
		"none before: the snapshot's go":         {task: ok, kind: "qemu", snap: cfg{"tags": "tag01"}, now: cfg{"tags": "tag01"}, want: []map[string]string{{"delete": "tags", "digest": "d1"}}},
		"unchanged: no write":                    {task: ok, kind: "qemu", keep: cfg{"tags": "tag01", "ide2": isoA}, snap: cfg{"tags": "tag01", "ide2": isoA}, now: cfg{"tags": "tag01", "ide2": isoA}},
		"a CD-ROM drive as the provider left it": {task: ok, kind: "qemu", keep: cfg{"ide2": none}, snap: cfg{"ide2": isoA}, now: cfg{"ide2": isoA}, later: cfg{"ide2": none}, want: []map[string]string{disc}},
		"a rollback that failed starting the VM": {task: broken, kind: "qemu", keep: cfg{"ide2": none}, snap: cfg{"ide2": isoA}, now: cfg{"ide2": isoA}, later: cfg{"ide2": none}, want: []map[string]string{disc}},
		"one that failed before: no write":       {task: broken, kind: "qemu", keep: cfg{"tags": "tag01", "ide2": none}, snap: cfg{"tags": "tag02", "ide2": isoA}, now: cfg{"tags": "tag01", "ide2": none}},
		"a locked guest is tried again":          {task: ok, kind: "qemu", keep: cfg{"ide2": none}, snap: cfg{"ide2": isoA}, now: cfg{"ide2": isoA}, refusals: []error{locked}, want: []map[string]string{disc, disc}},
		"staff's edit between two tries stays":   {task: ok, kind: "qemu", keep: cfg{"ide2": none}, snap: cfg{"ide2": isoA}, now: cfg{"ide2": isoA}, later: cfg{"ide2": isoB}, refusals: []error{locked}, want: []map[string]string{disc}, err: portal.ErrEditedMeanwhile},
		"staff's tags between two tries stay":    {task: ok, kind: "qemu", keep: cfg{"tags": "tag01"}, snap: cfg{"tags": "tag02"}, now: cfg{"tags": "tag02"}, later: cfg{"tags": "tag03"}, refusals: []error{locked}, want: []map[string]string{tag}, err: portal.ErrEditedMeanwhile},
		"staff's tags stay, the drive goes back": {task: ok, kind: "qemu", keep: cfg{"tags": "tag01", "ide2": none}, snap: cfg{"tags": "tag02", "ide2": isoA}, now: cfg{"tags": "tag03", "ide2": isoA}, later: cfg{"ide2": none}, want: []map[string]string{disc}, err: portal.ErrEditedMeanwhile},
		"one that stays locked is given up":      {task: ok, kind: "qemu", keep: cfg{"ide2": none}, snap: cfg{"ide2": isoA}, now: cfg{"ide2": isoA}, refusals: slices.Repeat([]error{locked}, rollbackKeepTries), want: slices.Repeat([]map[string]string{disc}, rollbackKeepTries), err: locked},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			px := &tagsClient{statuses: []proxmox.TaskStatus{running, tc.task}, refusals: tc.refusals, cfg: cfg{"digest": "d1"}, later: tc.later}
			maps.Copy(px.cfg, tc.now)
			err := putBackAfterRollback(context.Background(), px, tc.kind, "pve-01", "UPID:pve-01:00000001:00000001:00000001:qmrollback:100:root@pam:", 100, portalRollbackKeepOf(tc.kind, tc.keep, tc.snap), 0)
			if !errors.Is(err, tc.err) || !slices.EqualFunc(px.wrote, tc.want, maps.Equal[map[string]string]) || px.ct != (tc.kind == "lxc") {
				t.Errorf("%v, wrote %v (container calls %v), want %v, %v", err, px.wrote, px.ct, tc.err, tc.want)
			}
		})
	}
}

// A rollback is handed the provider's tags and CD-ROM drives as the handler read them, to put back once it
// has ended; a drive removed from a running VM is gone only in the pending view.
func TestPortalRollbackHandsOnWhatToPutBack(t *testing.T) {
	t.Parallel()
	w := newSnapWorld(t)
	w.back.listed = []proxmox.Snapshot{portalSnapAt("staff-one", 3*time.Hour, 0), portalSnapAt("portal-mine", time.Hour, 0), {Name: "current", Parent: "portal-mine"}}
	w.store.rows = []db.ListPortalSnapshotsRow{portalSnapRow("portal-mine", "present", time.Hour, w.caller, "")}
	w.back.cfg["tags"] = "tag01"
	w.back.snapCfg = maps.Clone(w.back.cfg)
	w.back.snapCfg["tags"] = "tag02" // the snapshot's, which the rollback would leave
	w.back.pending = maps.Clone(w.back.cfg)
	w.back.cfg["ide3"] = "store01:iso/a.iso,media=cdrom"
	status, _, raw := w.do(t, "POST", "/snapshots/staff-one/rollback", "")
	if status != 202 || len(w.back.keeps) != 1 {
		t.Fatalf("status %d %s, %d rollbacks sent", status, raw, len(w.back.keeps))
	}
	if keep := w.back.keeps[0]; keep.Tags != "tag01" || keep.SnapshotTags != "tag02" || keep.CDROMs == nil || len(keep.CDROMs.Drives) != 0 {
		t.Errorf("keep %+v, want the provider's tags and no CD-ROM drive", keep)
	}
}
