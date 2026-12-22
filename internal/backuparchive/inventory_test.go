package backuparchive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// fakeQueries holds pve_backup_archives and pve_backup_listings for one
// cluster as the queries would leave them, so a pass's effect is read back
// from what is stored, not from which calls were made.
type fakeQueries struct {
	mu       sync.Mutex
	nodes    []db.Node
	archives map[[2]string]map[string]db.PveBackupArchive // (storage, node) → volid → row
	listings map[[2]string]db.PveBackupListing
	upserts  int // UpsertPVEBackupArchives calls

	// What the facts tests set (facts_test.go).
	pools   []db.StoragePool
	servers []db.PbsServer
	chosen  []string
	vmids   []int32
	tenure  time.Time                             // when every record's tenure began
	kind    string                                // the portal guests' type; empty for qemu
	pbs     []db.ListPortalBackupPBSCandidatesRow // answered as is: the SQL that derives them is not under test
	facts   map[string]db.BackupFact              // by volid
}

func newFakeQueries() *fakeQueries {
	return &fakeQueries{
		nodes:    []db.Node{{ID: uuid.New(), Name: "pve-01", Status: "online"}},
		archives: map[[2]string]map[string]db.PveBackupArchive{},
		listings: map[[2]string]db.PveBackupListing{},
		facts:    map[string]db.BackupFact{},
	}
}

func (q *fakeQueries) ListNodesByCluster(context.Context, uuid.UUID) ([]db.Node, error) {
	return q.nodes, nil
}

func (q *fakeQueries) ListStoragePoolsByCluster(context.Context, uuid.UUID) ([]db.StoragePool, error) {
	return q.pools, nil
}

func (q *fakeQueries) ListActivePBSServers(context.Context) ([]db.PbsServer, error) {
	return q.servers, nil
}

func (q *fakeQueries) ListPBSSnapshotDatastores(context.Context) ([]db.ListPBSSnapshotDatastoresRow, error) {
	return nil, nil
}

func (q *fakeQueries) ListPVEBackupListingsByCluster(context.Context, uuid.UUID) ([]db.PveBackupListing, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]db.PveBackupListing, 0, len(q.listings))
	for _, l := range q.listings {
		out = append(out, l)
	}
	return out, nil
}

func (q *fakeQueries) UpsertPVEBackupListing(_ context.Context, arg db.UpsertPVEBackupListingParams) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	key := [2]string{arg.Storage, arg.Node}
	old, seen := q.listings[key]
	l := db.PveBackupListing{ClusterID: arg.ClusterID, Storage: arg.Storage, Node: arg.Node, StorageType: arg.StorageType,
		Datastore: arg.Datastore, Namespace: arg.Namespace, State: arg.State, Visibility: arg.Visibility,
		ReadNode: arg.ReadNode, Error: arg.Error, CheckedAt: time.Now(), ListedAt: old.ListedAt}
	if seen && arg.KeepVisibility {
		l.Visibility = old.Visibility
	}
	if arg.State == listingListed {
		l.ListedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	}
	q.listings[key] = l
	return nil
}

func (q *fakeQueries) ListPVEBackupArchivesForListing(_ context.Context, arg db.ListPVEBackupArchivesForListingParams) ([]db.PveBackupArchive, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	rows := q.archives[[2]string{arg.Storage, arg.Node}]
	out := make([]db.PveBackupArchive, 0, len(rows))
	for _, a := range rows {
		out = append(out, a)
	}
	return out, nil
}

func (q *fakeQueries) UpsertPVEBackupArchives(_ context.Context, arg db.UpsertPVEBackupArchivesParams) error {
	var rows []archiveRow
	if err := json.Unmarshal(arg.Archives, &rows); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.upserts++
	key := [2]string{arg.Storage, arg.Node}
	if q.archives[key] == nil {
		q.archives[key] = map[string]db.PveBackupArchive{}
	}
	for _, r := range rows {
		a := db.PveBackupArchive{ClusterID: arg.ClusterID, Storage: arg.Storage, Node: arg.Node, Volid: r.Volid,
			GuestType: r.GuestType, Format: r.Format, Size: r.Size, Ctime: r.Ctime, Notes: r.Notes,
			Protected: r.Protected, VerifyState: r.VerifyState, Encrypted: r.Encrypted}
		if r.Vmid != nil {
			a.Vmid = pgtype.Int4{Int32: *r.Vmid, Valid: true}
		}
		q.archives[key][r.Volid] = a
	}
	return nil
}

func (q *fakeQueries) DeletePVEBackupArchivesNotInSet(_ context.Context, arg db.DeletePVEBackupArchivesNotInSetParams) (int64, error) {
	if arg.Volids == nil {
		return 0, nil // NULL: the real statement deletes nothing
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var n int64
	for volid := range q.archives[[2]string{arg.Storage, arg.Node}] {
		if !slices.Contains(arg.Volids, volid) {
			delete(q.archives[[2]string{arg.Storage, arg.Node}], volid)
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

func (q *fakeQueries) DeletePVEBackupArchivesOutsidePlan(_ context.Context, arg db.DeletePVEBackupArchivesOutsidePlanParams) (int64, error) {
	keep, err := planKeys(arg.Keys)
	if err != nil {
		return 0, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var n int64
	for key, rows := range q.archives {
		if !keep[key] {
			n += int64(len(rows))
			delete(q.archives, key)
		}
	}
	return n, nil
}

func (q *fakeQueries) DeletePVEBackupListingsOutsidePlan(_ context.Context, arg db.DeletePVEBackupListingsOutsidePlanParams) (int64, error) {
	keep, err := planKeys(arg.Keys)
	if err != nil {
		return 0, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var n int64
	for key := range q.listings {
		if !keep[key] {
			delete(q.listings, key)
			n++
		}
	}
	return n, nil
}

// stubClient is a one-share cluster: its storage configuration is configs
// (one NFS share, store01, unless a test changes it), the token may see every
// backup, and a listing of store01 answers listing().
type stubClient struct {
	configs  []proxmox.StorageConfig
	listing  func() ([]proxmox.StorageContent, error)
	listings atomic.Int32
	// entered hears each listing start, and a listing waits for gate when
	// it is set (a closed gate lets every one through). cutShort counts the
	// listings whose context had ended by the time the gate let them go.
	entered  chan struct{}
	gate     chan struct{}
	cutShort atomic.Int32
}

func newStubClient() *stubClient {
	return &stubClient{
		configs: []proxmox.StorageConfig{{Storage: "store01", Type: "nfs", Content: "backup"}},
		listing: func() ([]proxmox.StorageContent, error) { return nil, nil },
		entered: make(chan struct{}, 8),
	}
}

func (c *stubClient) ListStorageConfigs(context.Context) ([]proxmox.StorageConfig, error) {
	return c.configs, nil
}

// ExtractBackupConfig is overridden by the facts tests; the listing tests never read a config.
func (c *stubClient) ExtractBackupConfig(context.Context, string, string) (string, error) {
	return "", errors.New("not read in this test")
}

func (c *stubClient) GetEffectivePermissions(context.Context) (proxmox.AccessPermissions, error) {
	return proxmox.AccessPermissions{"/": {"Datastore.Allocate": true}}, nil
}

func (c *stubClient) GetStorageContentByType(ctx context.Context, node, storage, content string) ([]proxmox.StorageContent, error) {
	if node != "pve-01" || storage != "store01" || content != "backup" {
		return nil, fmt.Errorf("listed %s on %s for %q", storage, node, content)
	}
	c.listings.Add(1)
	c.entered <- struct{}{}
	if c.gate != nil {
		<-c.gate
	}
	if ctx.Err() != nil {
		c.cutShort.Add(1)
	}
	return c.listing()
}

// recordingPublisher counts what a pass publishes.
type recordingPublisher struct{ changes atomic.Int32 }

func (p *recordingPublisher) ClusterEvent(_ context.Context, _, kind, _, _, _ string) {
	if kind == events.KindBackupArchiveChange {
		p.changes.Add(1)
	}
}

func archive(volid string, vmid int, format string, size int64) proxmox.StorageContent {
	return proxmox.StorageContent{Volid: volid, Content: "backup", VMID: proxmox.FlexInt(vmid), Format: format,
		Size: proxmox.FlexInt(size), CTime: 1795482004}
}

func newInventory(q *fakeQueries, pub Publisher) *Inventory {
	return NewInventory(context.Background(), q, pub, slog.New(slog.DiscardHandler))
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
			[]plannedListing{{Storage: "pbs-main", Type: "pbs", Datastore: "datastore01", RegisteredPBS: true, PBSServerID: registered.ID}}},
		{"PBS tied to a server Nexara holds no snapshots of that datastore from",
			proxmox.StorageConfig{Storage: "pbs-main", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore02"}, nil,
			[]plannedListing{{Storage: "pbs-main", Type: "pbs", Datastore: "datastore02", ReadNode: "pve-01"}}},
		// A pbs storage reads exactly its own namespace.
		{"PBS in a namespace Nexara holds snapshots of",
			proxmox.StorageConfig{Storage: "pbs-main", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore01", Namespace: "ns01"}, nil,
			[]plannedListing{{Storage: "pbs-main", Type: "pbs", Datastore: "datastore01", Namespace: "ns01", RegisteredPBS: true, PBSServerID: registered.ID}}},
		{"PBS in a namespace Nexara holds no snapshots of",
			proxmox.StorageConfig{Storage: "pbs-main", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore01", Namespace: "tenant"}, nil,
			[]plannedListing{{Storage: "pbs-main", Type: "pbs", Datastore: "datastore01", Namespace: "tenant", ReadNode: "pve-01"}}},
		{"no backups in its content",
			proxmox.StorageConfig{Storage: "store03", Type: "nfs", Content: "iso,images"}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := planBackupListings(listingInput{Configs: []proxmox.StorageConfig{tt.cfg}, Nodes: nodes, Pools: tt.pools,
				PBSServers: []db.PbsServer{registered}, PBSDatastores: map[uuid.UUID]map[pbsPlace]bool{
					registered.ID: {{"datastore01", ""}: true, {"datastore01", "ns01"}: true}}})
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

func TestSyncCluster_ListingIsTheInventory(t *testing.T) {
	t.Parallel()
	q, c, pub := newFakeQueries(), newStubClient(), &recordingPublisher{}
	inv, cluster, ctx := newInventory(q, pub), uuid.New(), context.Background()
	c.listing = func() ([]proxmox.StorageContent, error) {
		return []proxmox.StorageContent{
			archive("store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst", 107, "vma.zst", 7408779264),
			archive("store01:backup/vzdump-lxc-112-2026_11_24-01_04_10.tar.zst", 112, "tar.zst", 1181116006),
		}, nil
	}
	if _, err := inv.SyncCluster(ctx, c, cluster); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	got := q.archives[[2]string{"store01", ""}]
	if len(got) != 2 || got["store01:backup/vzdump-lxc-112-2026_11_24-01_04_10.tar.zst"].GuestType != "lxc" {
		t.Fatalf("stored after the first pass = %+v", got)
	}
	if l := q.listings[[2]string{"store01", ""}]; l.State != listingListed || l.Visibility != visibilityAll || !l.ListedAt.Valid {
		t.Errorf("listing = %+v, want listed with visibility all", l)
	}
	if n := pub.changes.Load(); n != 1 {
		t.Errorf("first pass published %d changes, want 1", n)
	}

	// One archive pruned, the other unchanged: one delete, no write, one event.
	c.listing = func() ([]proxmox.StorageContent, error) {
		return []proxmox.StorageContent{archive("store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst", 107, "vma.zst", 7408779264)}, nil
	}
	upserts := q.upserts
	if _, err := inv.SyncCluster(ctx, c, cluster); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if got := q.archives[[2]string{"store01", ""}]; len(got) != 1 {
		t.Errorf("stored after the prune = %d archives, want 1", len(got))
	}
	if q.upserts != upserts {
		t.Error("an unchanged archive was written again")
	}
	if n := pub.changes.Load(); n != 2 {
		t.Errorf("published %d changes after two passes that changed something, want 2", n)
	}

	// Nothing changed: nothing published.
	if _, err := inv.SyncCluster(ctx, c, cluster); err != nil {
		t.Fatalf("quiet pass: %v", err)
	}
	if n := pub.changes.Load(); n != 2 {
		t.Errorf("a quiet pass published a change (%d events)", n)
	}
}

// A pbs storage's listing records the datastore and the namespace it reads,
// which backup coverage matches its server's snapshots by.
func TestSyncCluster_APBSListingRecordsItsNamespace(t *testing.T) {
	t.Parallel()
	q, c := newFakeQueries(), newStubClient()
	c.configs = []proxmox.StorageConfig{{Storage: "store01", Type: "pbs", Content: "backup",
		Datastore: "datastore01", Namespace: "ns01"}}
	if _, err := newInventory(q, &recordingPublisher{}).SyncCluster(context.Background(), c, uuid.New()); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if l := q.listings[[2]string{"store01", ""}]; l.Datastore != "datastore01" || l.Namespace != "ns01" {
		t.Errorf("listing = %+v, want datastore01 in ns01", l)
	}
}

// A read that failed says nothing about what is on the storage: the archives
// of the last good listing stay, and the listing says it could not be read.
func TestSyncCluster_AFailedReadKeepsTheArchives(t *testing.T) {
	t.Parallel()
	const volid = "store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst"
	for _, tc := range []struct {
		name      string
		configs   []proxmox.StorageConfig // nil: as newStubClient sets them
		wantState string                  // the listing's state after the pass
	}{
		{"the listing fails", nil, listingUnreadable},
		{"the storage configuration comes back empty", []proxmox.StorageConfig{}, listingListed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q, c := newFakeQueries(), newStubClient()
			inv, cluster := newInventory(q, nil), uuid.New()
			c.listing = func() ([]proxmox.StorageContent, error) {
				return []proxmox.StorageContent{archive(volid, 107, "vma.zst", 1)}, nil
			}
			if _, err := inv.SyncCluster(context.Background(), c, cluster); err != nil {
				t.Fatalf("seeding pass: %v", err)
			}
			c.listing = func() ([]proxmox.StorageContent, error) {
				return nil, &proxmox.APIError{StatusCode: 500, Message: "storage 'store01' is not online"}
			}
			if tc.configs != nil {
				c.configs = tc.configs
			}
			_, _ = inv.SyncCluster(context.Background(), c, cluster)
			if _, ok := q.archives[[2]string{"store01", ""}][volid]; !ok {
				t.Fatal("the archive was dropped on a failed read")
			}
			l := q.listings[[2]string{"store01", ""}]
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
func TestSyncCluster_ARemovedStorageLosesItsArchives(t *testing.T) {
	t.Parallel()
	q, c := newFakeQueries(), newStubClient()
	q.archives[[2]string{"old-share", ""}] = map[string]db.PveBackupArchive{"old-share:backup/a.vma.zst": {}}
	q.listings[[2]string{"old-share", ""}] = db.PveBackupListing{Storage: "old-share", State: listingListed}
	if _, err := newInventory(q, nil).SyncCluster(context.Background(), c, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.archives[[2]string{"old-share", ""}]; ok {
		t.Error("a removed storage kept its archives")
	}
	if _, ok := q.listings[[2]string{"old-share", ""}]; ok {
		t.Error("a removed storage kept its listing")
	}
}

// Callers that ask while a pass runs are answered by one pass after it, never
// by the running one: its listing may predate what they asked about (a delete
// that just finished), and writing it later would bring the archive back. The
// caller that started a pass may leave; the pass is not its to cut short.
func TestSyncCluster_CallersWaitingOnAPassShareTheNextOne(t *testing.T) {
	t.Parallel()
	q, c := newFakeQueries(), newStubClient()
	c.gate = make(chan struct{})
	inv, cluster, ctx := newInventory(q, nil), uuid.New(), context.Background()
	waiting := make(chan struct{}, 3)
	inv.onWait = func() { waiting <- struct{}{} }

	startCtx, leave := context.WithCancel(ctx)
	first := make(chan error, 1)
	go func() { _, err := inv.SyncCluster(startCtx, c, cluster); first <- err }()
	<-c.entered // the first pass is listing
	var callers sync.WaitGroup
	for range 3 {
		callers.Add(1)
		go func() {
			defer callers.Done()
			if _, err := inv.SyncCluster(ctx, c, cluster); err != nil {
				t.Error(err)
			}
		}()
	}
	for seen := 0; seen < 3; {
		select {
		case <-waiting:
			seen++
		case <-c.entered:
			close(c.gate)
			t.Fatal("a second pass started while one was running")
		}
	}
	leave()
	close(c.gate)
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("the caller that left got %v, want its own context's end", err)
	}
	callers.Wait()
	if n := c.listings.Load(); n != 2 {
		t.Errorf("listings = %d, want 2: the running pass and one shared after it", n)
	}
	if n := c.cutShort.Load(); n != 0 {
		t.Errorf("%d listings ran on a context a caller had ended", n)
	}
}

// An action on a local archive can go only through its own node; one on a
// shared archive goes through the node it was listed through while that one is
// up, else another online node where the storage is active.
func TestReadNode(t *testing.T) {
	t.Parallel()
	pve01 := db.Node{ID: uuid.New(), Name: "pve-01", Status: "offline"}
	pve02 := db.Node{ID: uuid.New(), Name: "pve-02", Status: "online"}
	pve03 := db.Node{ID: uuid.New(), Name: "pve-03", Status: "online"}
	nodes := []db.Node{pve01, pve02, pve03}
	pools := []db.StoragePool{
		{Storage: "store01", NodeID: pve01.ID, Active: true},
		{Storage: "store01", NodeID: pve02.ID, Active: false},
		{Storage: "store01", NodeID: pve03.ID, Active: true},
		{Storage: "store02", NodeID: pve01.ID, Active: true},
	}
	for _, tc := range []struct {
		name, storage, archiveNode, listed, want string
	}{
		{"local, on its online node", "store01", "pve-02", "pve-02", "pve-02"},
		{"local, its node down", "store01", "pve-01", "pve-01", ""},
		{"shared, through the node it was listed through", "store01", "", "pve-03", "pve-03"},
		{"shared, that node down: an online node where it is active", "store01", "", "pve-01", "pve-03"},
		{"shared, no longer active where it was listed", "store01", "", "pve-02", "pve-03"},
		{"shared, active on no online node", "store02", "", "pve-01", ""},
	} {
		if got := ReadNode(tc.storage, tc.archiveNode, tc.listed, nodes, pools); got != tc.want {
			t.Errorf("%s: ReadNode = %q, want %q", tc.name, got, tc.want)
		}
	}
}
