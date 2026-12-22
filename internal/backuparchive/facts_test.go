package backuparchive

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The facts tables live on fakeQueries: the same rows the real queries answer, so a pass is judged by what it leaves stored.

func (q *fakeQueries) ListChosenPortalBackupStorages(context.Context, uuid.UUID) ([]string, error) {
	return q.chosen, nil
}

func (q *fakeQueries) ListPortalBackupRecords(context.Context, uuid.UUID) ([]db.ListPortalBackupRecordsRow, error) {
	out := make([]db.ListPortalBackupRecordsRow, 0, len(q.vmids))
	for _, v := range q.vmids {
		out = append(out, db.ListPortalBackupRecordsRow{Vmid: v, GuestType: cmp.Or(q.kind, "qemu"), TenureStartedAt: q.tenure})
	}
	return out, nil
}

type scopeRow struct {
	VMID  int32 `json:"vmid"`
	Since int64 `json:"since"`
}

func (q *fakeQueries) ListPortalBackupArchiveCandidates(_ context.Context, a db.ListPortalBackupArchiveCandidatesParams) ([]db.ListPortalBackupArchiveCandidatesRow, error) {
	var scopes []scopeRow
	if err := json.Unmarshal(a.Scopes, &scopes); err != nil {
		return nil, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []db.ListPortalBackupArchiveCandidatesRow
	for key, rows := range q.archives {
		l := q.listings[key]
		for _, r := range rows {
			i := slices.IndexFunc(scopes, func(sc scopeRow) bool { return r.Vmid.Valid && sc.VMID == r.Vmid.Int32 })
			if l.State == listingListed && i >= 0 && r.Ctime >= scopes[i].Since && containsStr(a.Storages, r.Storage) {
				out = append(out, db.ListPortalBackupArchiveCandidatesRow{Vmid: r.Vmid.Int32, Storage: r.Storage, Node: r.Node,
					Volid: r.Volid, GuestType: r.GuestType, Size: r.Size, Ctime: r.Ctime, ListedThrough: l.ReadNode})
			}
		}
	}
	return out, nil
}

func (q *fakeQueries) ListPortalBackupPBSCandidates(context.Context, db.ListPortalBackupPBSCandidatesParams) ([]db.ListPortalBackupPBSCandidatesRow, error) {
	return q.pbs, nil
}

func (q *fakeQueries) ListBackupFactsByVolids(_ context.Context, a db.ListBackupFactsByVolidsParams) ([]db.BackupFact, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []db.BackupFact
	for _, v := range a.Volids {
		if f, ok := q.facts[v]; ok {
			out = append(out, f)
		}
	}
	return out, nil
}

func (q *fakeQueries) UpsertBackupFacts(_ context.Context, a db.UpsertBackupFactsParams) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	f, ok := q.facts[a.Volid]
	if !ok {
		f.ID = uuid.New()
	}
	q.facts[a.Volid] = db.BackupFact{ID: f.ID, ClusterID: a.ClusterID, Node: a.Node, Storage: a.Storage, Volid: a.Volid,
		Ctime: a.Ctime, Size: a.Size, StorageDigest: a.StorageDigest, State: a.State, Uid: a.Uid, GuestType: a.GuestType,
		Template: a.Template, Facts: a.Facts, Attempts: a.Attempts, NextTryAt: a.NextTryAt}
	return nil
}

func (q *fakeQueries) DeleteBackupFactsOfChangedStorage(_ context.Context, a db.DeleteBackupFactsOfChangedStorageParams) (int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var n int64
	for v, f := range q.facts {
		if f.Storage == a.Storage && f.StorageDigest != a.Digest {
			delete(q.facts, v)
			n++
		}
	}
	return n, nil
}

func (q *fakeQueries) ListBackupFactsIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	ids := make([]uuid.UUID, 0, len(q.facts))
	for _, f := range q.facts {
		ids = append(ids, f.ID)
	}
	return ids, nil
}

func (q *fakeQueries) ListBackupFactsInArchives(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var ids []uuid.UUID
	for _, f := range q.facts {
		if a, ok := q.archives[[2]string{f.Storage, f.Node}][f.Volid]; ok && a.Ctime == f.Ctime && a.Size == f.Size {
			ids = append(ids, f.ID)
		}
	}
	return ids, nil
}

func (q *fakeQueries) ListBackupFactsCandidatesInPBS(context.Context, uuid.UUID) ([]db.ListBackupFactsCandidatesInPBSRow, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []db.ListBackupFactsCandidatesInPBSRow
	for _, f := range q.facts {
		for _, s := range q.pbs {
			if f.Node == "" && f.Storage == s.Storage && f.Ctime == s.BackupTime && f.Size == s.Size {
				out = append(out, db.ListBackupFactsCandidatesInPBSRow{ID: f.ID, Volid: f.Volid,
					BackupType: portal.PBSBackupType(q.kind), BackupID: s.BackupID, BackupTime: s.BackupTime})
			}
		}
	}
	return out, nil
}

func (q *fakeQueries) DeleteBackupFactsByIDs(_ context.Context, a db.DeleteBackupFactsByIDsParams) (int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var n int64
	for v, f := range q.facts {
		if containsID(a.Ids, f.ID) {
			delete(q.facts, v)
			n++
		}
	}
	return n, nil
}

func containsStr(s []string, v string) bool      { return indexOf(s, v) }
func containsID(s []uuid.UUID, v uuid.UUID) bool { return indexOf(s, v) }
func indexOf[T comparable](s []T, v T) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// factsClient answers extractconfig from config, per volume, and records the reads.
type factsClient struct {
	*stubClient
	mu      sync.Mutex
	config  func(volume string) (string, error)
	reads   []string
	cfgRead int // ListStorageConfigs calls
}

func (c *factsClient) ListStorageConfigs(ctx context.Context) ([]proxmox.StorageConfig, error) {
	c.mu.Lock()
	c.cfgRead++
	c.mu.Unlock()
	return c.stubClient.ListStorageConfigs(ctx)
}

func (c *factsClient) ExtractBackupConfig(ctx context.Context, node, volume string) (string, error) {
	c.mu.Lock()
	c.reads = append(c.reads, node+" "+volume)
	c.mu.Unlock()
	return c.config(volume)
}

const (
	factsVolid  = "store01:backup/vzdump-qemu-100-2026_11_24-01_00_04.vma.zst"
	factsSecret = "s3cr3t-guest-password"
	factsUID    = "aaaaaaaaaaaaaaaaaaaa"
)

// a VM configuration with a plain-text cipassword, as extractconfig answers it.
var factsConfig = "boot: order=scsi0\nmeta: creation-qemu=9.0.0,ctime=1700000000,uid=" + factsUID + "\n" +
	"cipassword: " + factsSecret + "\nscsi0: store01:vm-100-disk-0,size=32G\n"

type factsWorld struct {
	q    *fakeQueries
	c    *factsClient
	inv  *Inventory
	logs *bytes.Buffer
	now  time.Time
	id   uuid.UUID
}

func newFactsWorld(t *testing.T) *factsWorld {
	t.Helper()
	q := newFakeQueries()
	q.chosen, q.vmids = []string{"store01"}, []int32{100}
	for _, st := range []string{"store01", "store02", "store03"} {
		q.pools = append(q.pools, db.StoragePool{NodeID: q.nodes[0].ID, Storage: st, Active: true})
	}
	w := &factsWorld{
		q:    q,
		logs: &bytes.Buffer{}, now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), id: uuid.New(),
	}
	w.c = &factsClient{stubClient: newStubClient(), config: func(string) (string, error) { return factsConfig, nil }}
	w.c.listing = func() ([]proxmox.StorageContent, error) {
		return []proxmox.StorageContent{archive(factsVolid, 100, "vma.zst", 1000), archive("store01:backup/vzdump-qemu-101-2026_11_24-01_00_04.vma.zst", 101, "vma.zst", 1000),
			archive("store01:backup/vzdump-lxc-100-2026_11_24-01_00_04.tar.zst", 100, "tar.zst", 1000)}, nil
	}
	w.inv = NewInventory(context.Background(), w.q, nil, slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	w.inv.now = func() time.Time { return w.now }
	return w
}

func (w *factsWorld) pass(t *testing.T) {
	t.Helper()
	if _, err := w.inv.SyncCluster(context.Background(), w.c, w.id); err != nil {
		t.Fatalf("pass: %v", err)
	}
	w.inv.ReadFacts(context.Background(), w.c, w.id)
}

func TestFactsPass(t *testing.T) {
	t.Parallel()
	t.Run("reads a chosen portal guest's backup, keeps hashes and never the text", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.pass(t)
		f := w.q.facts[factsVolid]
		if f.State != portal.FactsOK || f.Uid != factsUID || f.GuestType != "qemu" || f.Attempts != 0 {
			t.Fatalf("facts row = %+v", f)
		}
		if len(w.c.reads) != 1 || w.c.reads[0] != "pve-01 "+factsVolid {
			t.Errorf("reads = %v, want only the portal guest's backup, through pve-01", w.c.reads)
		}
		if strings.Contains(string(f.Facts), factsSecret) || strings.Contains(w.logs.String(), factsSecret) ||
			strings.Contains(w.logs.String(), "boot:") {
			t.Error("configuration text reached the stored facts or the log")
		}
		w.pass(t)
		if len(w.c.reads) != 1 {
			t.Errorf("an ok row was read again: %v", w.c.reads)
		}
	})

	t.Run("a container's record reads the container's backups only, and keeps none of its environment", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.q.kind = "lxc"
		w.c.config = func(string) (string, error) {
			return "hostname: linux02\nmeta: uid=" + factsUID + "\nrootfs: store01:subvol-100-disk-0,size=8G\nlxc.environment.runtime: TOKEN=" + factsSecret + "\n", nil
		}
		w.pass(t)
		const volid = "store01:backup/vzdump-lxc-100-2026_11_24-01_00_04.tar.zst"
		f := w.q.facts[volid]
		if len(w.c.reads) != 1 || f.State != portal.FactsOK || f.Uid != factsUID || f.GuestType != "lxc" {
			t.Fatalf("reads = %v, facts row = %+v", w.c.reads, f)
		}
		if !strings.Contains(string(f.Facts), `"raw_lxc":true`) || strings.Contains(string(f.Facts)+w.logs.String(), factsSecret) {
			t.Errorf("facts = %s, log = %s", f.Facts, w.logs)
		}
	})

	t.Run("nothing older than the tenure is read, and an unused feature asks Proxmox nothing", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.pass(t)
		w.c.cfgRead, w.c.reads = 0, nil
		w.q.facts = map[string]db.BackupFact{}
		w.q.tenure = time.Unix(1795482004, 0).Add(-time.Minute) // the backup is 1 min after the tenure began: inside the margin
		w.inv.ReadFacts(context.Background(), w.c, w.id)
		if len(w.c.reads) != 0 {
			t.Errorf("a backup inside the tenure's skew margin was read: %v", w.c.reads)
		}
		w.q.chosen, w.c.cfgRead = nil, 0
		w.inv.ReadFacts(context.Background(), w.c, w.id)
		if w.c.cfgRead != 0 {
			t.Errorf("ReadFacts read the storage configuration with no chosen storage")
		}
	})

	t.Run("after a timeout the storage's other backups wait for the next pass", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.c.listing = func() ([]proxmox.StorageContent, error) {
			return []proxmox.StorageContent{archive(factsVolid, 100, "vma.zst", 1000),
				archive("store01:backup/vzdump-qemu-100-2026_11_25-01_00_04.vma.zst", 100, "vma.zst", 1000)}, nil
		}
		w.inv.factsRead = time.Millisecond
		w.pass(t) // lists
		w.q.facts = map[string]db.BackupFact{}
		b := &blockingClient{factsClient: w.c}
		w.inv.ReadFacts(context.Background(), b, w.id)
		if n := len(w.q.facts); n != 1 {
			t.Errorf("%d backups were tried after the first timed out, want 1", n)
		}
	})

	scope := []struct {
		name   string
		edit   func(*factsWorld)
		wantRd int
	}{
		{"no chosen storage", func(w *factsWorld) { w.q.chosen = nil }, 0},
		{"the storage is not chosen", func(w *factsWorld) { w.q.chosen = []string{"store09"} }, 0},
		{"no record with a uid", func(w *factsWorld) { w.q.vmids = nil }, 0},
		{"only another guest has a record", func(w *factsWorld) { w.q.vmids = []int32{102} }, 0},
	}
	for _, tt := range scope {
		t.Run("reads nothing: "+tt.name, func(t *testing.T) {
			t.Parallel()
			w := newFactsWorld(t)
			tt.edit(w)
			w.pass(t)
			if len(w.c.reads) != tt.wantRd || len(w.q.facts) != 0 {
				t.Errorf("reads = %v, facts = %d", w.c.reads, len(w.q.facts))
			}
		})
	}

	t.Run("a failed read backs off, then is retried when its time has come", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.c.config = func(string) (string, error) { return "", errors.New("volume gone " + factsSecret) }
		w.pass(t)
		f := w.q.facts[factsVolid]
		if f.State != portal.FactsUnreadable || f.Attempts != 1 || !f.NextTryAt.Time.Equal(w.now.Add(time.Hour)) {
			t.Fatalf("after one failure = %+v", f)
		}
		w.pass(t)
		if len(w.c.reads) != 1 {
			t.Fatalf("read again before next_try_at: %v", w.c.reads)
		}
		w.now = w.now.Add(time.Hour)
		w.pass(t)
		if f = w.q.facts[factsVolid]; len(w.c.reads) != 2 || f.Attempts != 2 || !f.NextTryAt.Time.Equal(w.now.Add(2*time.Hour)) {
			t.Errorf("after two failures: reads %d, row %+v", len(w.c.reads), f)
		}
		if strings.Contains(w.logs.String(), factsSecret) {
			t.Error("a failure's text reached the log")
		}
	})

	t.Run("a read past its bound is timed_out", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.inv.factsRead = time.Millisecond
		w.pass(t) // lists the archives
		w.q.facts = map[string]db.BackupFact{}
		w.inv.ReadFacts(context.Background(), &blockingClient{factsClient: w.c}, w.id)
		if f := w.q.facts[factsVolid]; f.State != portal.FactsTimedOut || f.Attempts != 1 {
			t.Errorf("facts row = %+v", f)
		}
	})

	t.Run("a read cut off by the step's budget leaves no verdict", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.pass(t)
		w.q.facts = map[string]db.BackupFact{}
		w.inv.factsStep = time.Millisecond
		w.inv.ReadFacts(context.Background(), &blockingClient{factsClient: w.c}, w.id)
		if len(w.q.facts) != 0 {
			t.Errorf("a read the step cut off was recorded: %+v", w.q.facts)
		}
	})

	t.Run("a storage pointed elsewhere loses its facts, a vanished backup too", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.pass(t)
		if len(w.q.facts) != 1 {
			t.Fatal("no facts after the first pass")
		}
		reads := len(w.c.reads)
		w.c.configs[0].Server = "192.0.2.50" // what the share points at
		w.pass(t)
		if len(w.c.reads) != reads+1 {
			t.Errorf("facts read through the old target were kept: reads %d", len(w.c.reads))
		}
		w.c.listing = func() ([]proxmox.StorageContent, error) { return nil, nil }
		w.pass(t)
		if len(w.q.facts) != 0 {
			t.Errorf("facts of a backup that left the inventory remain: %d", len(w.q.facts))
		}
	})

	t.Run("with no storage chosen a vanished backup still loses its facts, with no Proxmox call", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		w.pass(t)
		w.c.listing = func() ([]proxmox.StorageContent, error) { return nil, nil }
		if _, err := w.inv.SyncCluster(context.Background(), w.c, w.id); err != nil {
			t.Fatal(err)
		}
		w.q.chosen, w.c.cfgRead = nil, 0
		w.inv.ReadFacts(context.Background(), w.c, w.id)
		if len(w.q.facts) != 0 || w.c.cfgRead != 0 {
			t.Errorf("facts left = %d, storage configs read = %d; want 0 and 0", len(w.q.facts), w.c.cfgRead)
		}
	})

	t.Run("a snapshot whose listing names another server's storage is not read", func(t *testing.T) {
		t.Parallel()
		w := newFactsWorld(t)
		a := db.PbsServer{ID: uuid.New(), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
		b := db.PbsServer{ID: uuid.New(), Name: "pbs02", ApiUrl: "https://pbs02.example.com:8007"}
		w.q.servers, w.q.chosen = []db.PbsServer{a, b}, []string{"store02", "store03"}
		w.c.configs = []proxmox.StorageConfig{
			{Storage: "store02", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore01"},
			{Storage: "store03", Type: "pbs", Content: "backup", Server: "pbs02.example.com", Datastore: "datastore01"},
		}
		// store03 reads pbs02, yet the snapshot belongs to pbs01.
		w.q.pbs = []db.ListPortalBackupPBSCandidatesRow{{Storage: "store03", Datastore: "datastore01", PbsServerID: a.ID, BackupID: "100", BackupTime: 1700000000, Size: 5}}
		w.pass(t)
		if len(w.c.reads) != 0 {
			t.Errorf("read through a storage tied to another server: %v", w.c.reads)
		}
	})

	for kind, volid := range map[string]string{
		"qemu": "store02:backup/vm/100/2023-11-14T22:13:20Z", "lxc": "store02:backup/ct/100/2023-11-14T22:13:20Z",
	} {
		t.Run("a PBS snapshot is read once, through the one storage tied to its server: "+kind, func(t *testing.T) {
			t.Parallel()
			w := newFactsWorld(t)
			w.q.kind = kind
			srv := db.PbsServer{ID: uuid.New(), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
			w.q.servers, w.q.chosen = []db.PbsServer{srv}, []string{"store02"}
			w.c.configs = []proxmox.StorageConfig{{Storage: "store02", Type: "pbs", Content: "backup", Server: "pbs01.example.com", Datastore: "datastore01"}}
			w.q.pbs = []db.ListPortalBackupPBSCandidatesRow{{Storage: "store02", Datastore: "datastore01", PbsServerID: srv.ID, BackupID: "100", BackupTime: 1700000000, Size: 5}}
			w.pass(t)
			w.pass(t) // the first pass's clean-up matched the facts to the snapshot, so nothing is read again
			if len(w.c.reads) != 1 || w.c.reads[0] != "pve-01 "+volid || w.q.facts[volid].State != portal.FactsOK {
				t.Errorf("reads = %v, facts = %+v", w.c.reads, w.q.facts)
			}
		})
	}
}

// blockingClient waits out the read's context, as a node that stopped answering does.
type blockingClient struct{ *factsClient }

func (c *blockingClient) ExtractBackupConfig(ctx context.Context, _, _ string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

// The listing and the pass share Candidates: PBS snapshots count only where exactly one chosen
// storage reads their datastore and namespace.
func TestCandidates_PBSNeedsExactlyOneStorage(t *testing.T) {
	t.Parallel()
	one := uuid.New()
	row := func(storage string) db.ListPortalBackupPBSCandidatesRow {
		return db.ListPortalBackupPBSCandidatesRow{Storage: storage, Datastore: "datastore01", Namespace: "ns01",
			PbsServerID: one, BackupID: "100", BackupTime: 1700000000, Size: 5, VerifyState: "failed"}
	}
	for _, tt := range []struct {
		name string
		rows []db.ListPortalBackupPBSCandidatesRow
		want int
	}{
		{"one storage", []db.ListPortalBackupPBSCandidatesRow{row("store02")}, 1},
		{"two storages read it", []db.ListPortalBackupPBSCandidatesRow{row("store02"), row("store03")}, 0},
		{"same-named datastores on two servers, one storage each", func() []db.ListPortalBackupPBSCandidatesRow {
			a, b := row("store02"), row("store03")
			a.PbsServerID, b.PbsServerID = uuid.New(), uuid.New()
			return []db.ListPortalBackupPBSCandidatesRow{a, b}
		}(), 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			q := newFakeQueries()
			q.pbs = tt.rows
			got, err := Candidates(context.Background(), q, uuid.New(), []Scope{{VMID: 100, GuestType: "qemu"}}, []string{"store02", "store03"})
			if err != nil || len(got) != tt.want {
				t.Fatalf("Candidates = %d, %v; want %d", len(got), err, tt.want)
			}
			if tt.want == 1 && (got[0].Key.Volid != "store02:backup/vm/100/2023-11-14T22:13:20Z" || !got[0].Shared || !got[0].VerifyFailed) {
				t.Errorf("candidate = %+v", got[0])
			}
		})
	}
}

func TestFactsBackoff(t *testing.T) {
	t.Parallel()
	for attempts, want := range map[int]time.Duration{1: time.Hour, 2: 2 * time.Hour, 5: 16 * time.Hour, 6: 24 * time.Hour, 40: 24 * time.Hour} {
		if got := factsBackoff(attempts); got != want {
			t.Errorf("factsBackoff(%d) = %v, want %v", attempts, got, want)
		}
	}
}
