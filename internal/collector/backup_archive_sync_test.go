package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// archiveStore holds pve_backup_archives and pve_backup_listings for one
// cluster as the queries would leave them, so a pass's effect is read back
// from what is stored, not from which calls were made.
type archiveStore struct {
	archives map[[2]string]map[string]db.PveBackupArchive // (storage, node) → volid → row
	listings map[[2]string]db.PveBackupListing
	upserts  int // UpsertPVEBackupArchives calls
}

func (m *mockQueries) store() *archiveStore {
	if m.archives == nil {
		m.archives = &archiveStore{archives: map[[2]string]map[string]db.PveBackupArchive{}, listings: map[[2]string]db.PveBackupListing{}}
	}
	return m.archives
}

func (m *mockQueries) ListPVEBackupListingsByCluster(_ context.Context, _ uuid.UUID) ([]db.PveBackupListing, error) {
	out := make([]db.PveBackupListing, 0, len(m.store().listings))
	for _, l := range m.store().listings {
		out = append(out, l)
	}
	return out, nil
}

func (m *mockQueries) ListPBSSnapshotDatastores(_ context.Context) ([]db.ListPBSSnapshotDatastoresRow, error) {
	return m.pbsSnapshotDatastores, nil
}

func (m *mockQueries) UpsertPVEBackupListing(_ context.Context, arg db.UpsertPVEBackupListingParams) error {
	key := [2]string{arg.Storage, arg.Node}
	old, seen := m.store().listings[key]
	l := db.PveBackupListing{ClusterID: arg.ClusterID, Storage: arg.Storage, Node: arg.Node, StorageType: arg.StorageType,
		State: arg.State, Visibility: arg.Visibility, ReadNode: arg.ReadNode, Error: arg.Error, CheckedAt: time.Now(), ListedAt: old.ListedAt}
	if seen && arg.KeepVisibility {
		l.Visibility = old.Visibility
	}
	if arg.State == listingListed {
		l.ListedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	}
	m.store().listings[key] = l
	return nil
}

func (m *mockQueries) ListPVEBackupArchivesForListing(_ context.Context, arg db.ListPVEBackupArchivesForListingParams) ([]db.PveBackupArchive, error) {
	rows := m.store().archives[[2]string{arg.Storage, arg.Node}]
	out := make([]db.PveBackupArchive, 0, len(rows))
	for _, a := range rows {
		out = append(out, a)
	}
	return out, nil
}

func (m *mockQueries) UpsertPVEBackupArchives(_ context.Context, arg db.UpsertPVEBackupArchivesParams) error {
	var rows []archiveRow
	if err := json.Unmarshal(arg.Archives, &rows); err != nil {
		return err
	}
	s := m.store()
	s.upserts++
	key := [2]string{arg.Storage, arg.Node}
	if s.archives[key] == nil {
		s.archives[key] = map[string]db.PveBackupArchive{}
	}
	for _, r := range rows {
		a := db.PveBackupArchive{ClusterID: arg.ClusterID, Storage: arg.Storage, Node: arg.Node, Volid: r.Volid,
			GuestType: r.GuestType, Format: r.Format, Size: r.Size, Ctime: r.Ctime, Notes: r.Notes,
			Protected: r.Protected, VerifyState: r.VerifyState, Encrypted: r.Encrypted}
		if r.Vmid != nil {
			a.Vmid = pgtype.Int4{Int32: *r.Vmid, Valid: true}
		}
		s.archives[key][r.Volid] = a
	}
	return nil
}

func (m *mockQueries) DeletePVEBackupArchivesNotInSet(_ context.Context, arg db.DeletePVEBackupArchivesNotInSetParams) (int64, error) {
	if arg.Volids == nil {
		return 0, nil // NULL: the real statement deletes nothing
	}
	var n int64
	for volid := range m.store().archives[[2]string{arg.Storage, arg.Node}] {
		if !slices.Contains(arg.Volids, volid) {
			delete(m.store().archives[[2]string{arg.Storage, arg.Node}], volid)
			n++
		}
	}
	return n, nil
}

func planKeys(raw json.RawMessage) (map[[2]string]bool, error) {
	var keys []struct{ Storage, Node string }
	if err := json.Unmarshal(raw, &keys); err != nil {
		return nil, err
	}
	out := map[[2]string]bool{}
	for _, k := range keys {
		out[[2]string{k.Storage, k.Node}] = true
	}
	return out, nil
}

func (m *mockQueries) DeletePVEBackupArchivesOutsidePlan(_ context.Context, arg db.DeletePVEBackupArchivesOutsidePlanParams) (int64, error) {
	keep, err := planKeys(arg.Keys)
	if err != nil {
		return 0, err
	}
	var n int64
	for key, rows := range m.store().archives {
		if !keep[key] {
			n += int64(len(rows))
			delete(m.store().archives, key)
		}
	}
	return n, nil
}

func (m *mockQueries) DeletePVEBackupListingsOutsidePlan(_ context.Context, arg db.DeletePVEBackupListingsOutsidePlanParams) (int64, error) {
	keep, err := planKeys(arg.Keys)
	if err != nil {
		return 0, err
	}
	var n int64
	for key := range m.store().listings {
		if !keep[key] {
			delete(m.store().listings, key)
			n++
		}
	}
	return n, nil
}

// The plan decides what is listed, through which node, and which stored
// archives belong to a storage that is gone, so a wrong row here either hides
// backups or lists one share once per node.
func TestPlanBackupListings(t *testing.T) {
	t.Parallel()
	pve01 := db.Node{ID: uuid.New(), Name: "pve-01", Status: "online"}
	pve02 := db.Node{ID: uuid.New(), Name: "pve-02", Status: "offline"}
	pve03 := db.Node{ID: uuid.New(), Name: "pve-03", Status: "online"}
	nodes := []db.Node{pve01, pve02, pve03}
	registered := db.PbsServer{ID: uuid.New(), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
	pool := func(storage string, n db.Node, shared, active bool) db.StoragePool {
		return db.StoragePool{Storage: storage, NodeID: n.ID, Shared: shared, Active: active}
	}
	tests := []struct {
		name  string
		cfg   proxmox.StorageConfig
		pools []db.StoragePool
		want  []plannedListing
	}{
		{"shared by its pool rows, read where it is active",
			proxmox.StorageConfig{Storage: "store01", Type: "dir", Content: "iso,backup"},
			[]db.StoragePool{pool("store01", pve01, true, false), pool("store01", pve03, true, true)},
			[]plannedListing{{Storage: "store01", Type: "dir", ReadNode: "pve-03"}}},
		{"shared by its type when no pool row says so",
			proxmox.StorageConfig{Storage: "store02", Type: "nfs", Content: "backup"}, nil,
			[]plannedListing{{Storage: "store02", Type: "nfs", ReadNode: "pve-01"}}},
		{"local, once per node, an offline node's kept as unreadable",
			proxmox.StorageConfig{Storage: "local", Type: "dir", Content: "backup,iso"}, nil,
			[]plannedListing{
				{Storage: "local", Node: "pve-01", Type: "dir", ReadNode: "pve-01"},
				{Storage: "local", Node: "pve-02", Type: "dir", Unreadable: "pve-02 is offline"},
				{Storage: "local", Node: "pve-03", Type: "dir", ReadNode: "pve-03"},
			}},
		{"local, limited to the nodes it names",
			proxmox.StorageConfig{Storage: "local", Type: "dir", Content: "backup", Nodes: "pve-03,pve-99"}, nil,
			[]plannedListing{{Storage: "local", Node: "pve-03", Type: "dir", ReadNode: "pve-03"}}},
		{"disabled, kept as unreadable",
			proxmox.StorageConfig{Storage: "store02", Type: "nfs", Content: "backup", Disable: 1}, nil,
			[]plannedListing{{Storage: "store02", Type: "nfs", Unreadable: "The storage is disabled in Proxmox"}}},
		{"no online node may read it",
			proxmox.StorageConfig{Storage: "store02", Type: "nfs", Content: "backup", Nodes: "pve-02"}, nil,
			[]plannedListing{{Storage: "store02", Type: "nfs", Unreadable: "No online node can read it"}}},
		// The storage's own name need not be its datastore's.
		{"PBS whose server Nexara reads, in the root namespace",
			proxmox.StorageConfig{Storage: "pbs-main", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore01"}, nil,
			[]plannedListing{{Storage: "pbs-main", Type: "pbs", Datastore: "datastore01", RegisteredPBS: true}}},
		{"PBS tied to a server Nexara holds no snapshots of that datastore from",
			proxmox.StorageConfig{Storage: "pbs-main", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore02"}, nil,
			[]plannedListing{{Storage: "pbs-main", Type: "pbs", Datastore: "datastore02", ReadNode: "pve-01"}}},
		{"PBS in a namespace Nexara's sync does not read",
			proxmox.StorageConfig{Storage: "pbs-main", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore01", Namespace: "tenant"}, nil,
			[]plannedListing{{Storage: "pbs-main", Type: "pbs", Datastore: "datastore01", ReadNode: "pve-01"}}},
		{"no backups in its content",
			proxmox.StorageConfig{Storage: "store03", Type: "nfs", Content: "iso,images"}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := planBackupListings(listingInput{Configs: []proxmox.StorageConfig{tt.cfg}, Nodes: nodes, Pools: tt.pools,
				PBSServers: []db.PbsServer{registered}, PBSDatastores: map[uuid.UUID]map[string]bool{registered.ID: {"datastore01": true}}})
			if !slices.Equal(got, tt.want) {
				t.Errorf("plan = %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// A token Proxmox shows no backups must read as "can't see", never as a
// storage without backups (check_volume_access in pve-storage).
func TestBackupVisibility(t *testing.T) {
	t.Parallel()
	type privs = map[string]proxmox.FlexBool
	tests := []struct {
		name  string
		perms proxmox.AccessPermissions
		want  string
	}{
		{"Datastore.Allocate on the storage", proxmox.AccessPermissions{"/storage/store01": privs{"Datastore.Allocate": false}}, visibilityAll},
		{"administrator at the root", proxmox.AccessPermissions{"/": privs{"Datastore.Allocate": true, "VM.Backup": true}}, visibilityAll},
		{"AllocateSpace and VM.Backup propagated from /vms",
			proxmox.AccessPermissions{"/storage": privs{"Datastore.AllocateSpace": true}, "/vms": privs{"VM.Backup": true}}, visibilityAll},
		{"VM.Backup on /vms that does not propagate",
			proxmox.AccessPermissions{"/storage": privs{"Datastore.AllocateSpace": true}, "/vms": privs{"VM.Backup": false}}, visibilityNone},
		{"VM.Backup on some guests only",
			proxmox.AccessPermissions{"/storage": privs{"Datastore.AllocateSpace": true}, "/vms/100": privs{"VM.Backup": false}}, visibilityPartial},
		{"a storage privilege that does not propagate to it",
			proxmox.AccessPermissions{"/storage": privs{"Datastore.Allocate": false}}, visibilityNone},
		{"PVEAuditor", proxmox.AccessPermissions{"/": privs{"Datastore.Audit": true, "VM.Audit": true}}, visibilityNone},
		{"permissions unread", nil, visibilityUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := backupVisibility(tt.perms, "store01"); got != tt.want {
				t.Errorf("backupVisibility = %q, want %q", got, tt.want)
			}
		})
	}
}

// What a failed listing is stored as, which whoever may view the cluster's
// backups reads: Proxmox's own refusal, else a fixed sentence, never the
// transport's text, which carries the cluster's API address.
func TestListingError(t *testing.T) {
	t.Parallel()
	transport := fmt.Errorf("%w: Get \"https://192.0.2.10:8006/api2/json/nodes\": context deadline exceeded", proxmox.ErrConnectionFailed)
	for _, tt := range []struct {
		name     string
		err      error
		timedOut bool
		want     string
	}{
		{"its own deadline", transport, true, "Proxmox did not answer within 30 s"},
		{"no answer", transport, false, "Nexara could not reach Proxmox to list it"},
		{"Proxmox refused it", &proxmox.APIError{StatusCode: 500, Message: "storage 'store01' is not online"}, false, "storage 'store01' is not online"},
		{"the token may not", fmt.Errorf("%w: permission check failed", proxmox.ErrForbidden), false, "Proxmox refused Nexara's API token the listing"},
	} {
		if got := listingError(tt.err, tt.timedOut); got != tt.want {
			t.Errorf("%s: listingError = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// archiveEnv is a one-node cluster whose storage configuration is one NFS
// share, store01, and whose listing of it answers listing().
type archiveEnv struct {
	*snapTestEnv
	configs []proxmox.StorageConfig
	listing func(w http.ResponseWriter)
}

func newArchiveEnv(t *testing.T) *archiveEnv {
	t.Helper()
	e := &archiveEnv{configs: []proxmox.StorageConfig{{Storage: "store01", Type: "nfs", Content: "backup"}}}
	e.snapTestEnv = newSnapTestEnv(t, map[string]http.HandlerFunc{
		"/api2/json/storage": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, e.configs) },
		"/api2/json/access/permissions": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, map[string]map[string]int{"/": {"Datastore.Allocate": 1}})
		},
		"/api2/json/nodes/pve1/storage/store01/content": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("content") != "backup" {
				t.Errorf("listed content %q, want backup", r.URL.Query().Get("content"))
			}
			e.listing(w)
		},
	})
	return e
}

func archive(volid string, vmid int, format string, size int64) map[string]any {
	return map[string]any{"volid": volid, "content": "backup", "vmid": vmid, "format": format, "size": size, "ctime": 1795482004}
}

func (e *archiveEnv) stored(storage, node string) map[string]db.PveBackupArchive {
	return e.m.store().archives[[2]string{storage, node}]
}

func TestSyncClusterBackupArchives_ListingIsTheInventory(t *testing.T) {
	t.Parallel()
	e := newArchiveEnv(t)
	ctx := context.Background()
	e.listing = func(w http.ResponseWriter) {
		jsonResponse(w, []map[string]any{
			archive("store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst", 107, "vma.zst", 7408779264),
			archive("store01:backup/vzdump-lxc-112-2026_11_24-01_04_10.tar.zst", 112, "tar.zst", 1181116006),
		})
	}
	if err := e.syncer.syncClusterBackupArchives(ctx, e.cluster); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	got := e.stored("store01", "")
	if len(got) != 2 || got["store01:backup/vzdump-lxc-112-2026_11_24-01_04_10.tar.zst"].GuestType != "lxc" {
		t.Fatalf("stored after the first pass = %+v", got)
	}
	if l := e.m.store().listings[[2]string{"store01", ""}]; l.State != listingListed || l.Visibility != visibilityAll || !l.ListedAt.Valid {
		t.Errorf("listing = %+v, want listed with visibility all", l)
	}
	if n := e.pub.countKind(events.KindBackupArchiveChange); n != 1 {
		t.Errorf("first pass published %d changes, want 1", n)
	}

	// One archive pruned, the other unchanged: one delete, no write, one event.
	e.listing = func(w http.ResponseWriter) {
		jsonResponse(w, []map[string]any{archive("store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst", 107, "vma.zst", 7408779264)})
	}
	upserts := e.m.store().upserts
	if err := e.syncer.syncClusterBackupArchives(ctx, e.cluster); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if got := e.stored("store01", ""); len(got) != 1 {
		t.Errorf("stored after the prune = %d archives, want 1", len(got))
	}
	if e.m.store().upserts != upserts {
		t.Error("an unchanged archive was written again")
	}
	if n := e.pub.countKind(events.KindBackupArchiveChange); n != 2 {
		t.Errorf("published %d changes after two passes that changed something, want 2", n)
	}

	// Nothing changed: nothing published.
	if err := e.syncer.syncClusterBackupArchives(ctx, e.cluster); err != nil {
		t.Fatalf("quiet pass: %v", err)
	}
	if n := e.pub.countKind(events.KindBackupArchiveChange); n != 2 {
		t.Errorf("a quiet pass published a change (%d events)", n)
	}
}

// A read that failed says nothing about what is on the storage: the archives
// of the last good listing stay, and the listing says it could not be read.
func TestSyncClusterBackupArchives_AFailedReadKeepsTheArchives(t *testing.T) {
	t.Parallel()
	const volid = "store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst"
	for _, tc := range []struct {
		name      string
		configs   []proxmox.StorageConfig // nil: as newArchiveEnv sets them
		wantState string                  // the listing's state after the pass
	}{
		{"the listing fails", nil, listingUnreadable},
		{"the storage configuration comes back empty", []proxmox.StorageConfig{}, listingListed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newArchiveEnv(t)
			e.listing = func(w http.ResponseWriter) { jsonResponse(w, []map[string]any{archive(volid, 107, "vma.zst", 1)}) }
			if err := e.syncer.syncClusterBackupArchives(context.Background(), e.cluster); err != nil {
				t.Fatalf("seeding pass: %v", err)
			}
			e.listing = func(w http.ResponseWriter) {
				http.Error(w, "storage 'store01' is not online", http.StatusInternalServerError)
			}
			if tc.configs != nil {
				e.configs = tc.configs
			}
			_ = e.syncer.syncClusterBackupArchives(context.Background(), e.cluster)
			if _, ok := e.stored("store01", "")[volid]; !ok {
				t.Fatal("the archive was dropped on a failed read")
			}
			l := e.m.store().listings[[2]string{"store01", ""}]
			if l.State != tc.wantState || !l.ListedAt.Valid {
				t.Errorf("listing = %+v, want state %q with the last listing time kept", l, tc.wantState)
			}
			if tc.wantState == listingUnreadable && l.Error == "" {
				t.Error("an unreadable listing gave no reason")
			}
		})
	}
}

// A storage removed from Proxmox takes its archives with it; one on a node
// that is merely down does not (the plan's unreadable rows cover that).
func TestSyncClusterBackupArchives_ARemovedStorageLosesItsArchives(t *testing.T) {
	t.Parallel()
	e := newArchiveEnv(t)
	e.m.store().archives[[2]string{"old-share", ""}] = map[string]db.PveBackupArchive{"old-share:backup/a.vma.zst": {}}
	e.m.store().listings[[2]string{"old-share", ""}] = db.PveBackupListing{Storage: "old-share", State: listingListed}
	e.listing = func(w http.ResponseWriter) { jsonResponse(w, []map[string]any{}) }
	if err := e.syncer.syncClusterBackupArchives(context.Background(), e.cluster); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.m.store().archives[[2]string{"old-share", ""}]; ok {
		t.Error("a removed storage kept its archives")
	}
	if _, ok := e.m.store().listings[[2]string{"old-share", ""}]; ok {
		t.Error("a removed storage kept its listing")
	}
}

// Finishing a task that can change a backup storage asks for an early pass;
// any other task does not.
func TestFinalizeTaskTriggersTheArchivePass(t *testing.T) {
	t.Parallel()
	for upid, want := range map[string]bool{
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:vzdump:107:alice@pve:":               true,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:imgdel:107@store01:alice@pve:":       true,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:prunebackups:107@store01:alice@pve:": true,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmstart:107:alice@pve:":              false,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:vzdump::alice@pve:":                  true, // a job of several guests
	} {
		s := newTestSyncer(newMockQueries())
		trigger := NewInventoryTrigger()
		s.SetBackupArchiveTrigger(trigger)
		s.finalizeTask(context.Background(), db.Cluster{ID: uuid.New()}, upid, "completed", "OK", time.Now())
		select {
		case <-trigger.C():
			if !want {
				t.Errorf("%s fired the archive pass", upid)
			}
		default:
			if want {
				t.Errorf("%s did not fire the archive pass", upid)
			}
		}
	}
}
