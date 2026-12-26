package collector

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/timings"
)

// pbsFakeClient answers the reads syncPBSServer makes: two datastores, each a
// root namespace of one snapshot unless namespaces says otherwise, and one job
// of each type, or the listing's error.
type pbsFakeClient struct {
	PBSProxmoxClient
	statusErr, datastoresErr, syncErr, verifyErr error
	status                                       []proxmox.PBSDatastoreStatus
	namespaces                                   []string               // datastore01's namespaces, as PBS lists them (the root first)
	namespacesErr                                bool                   // datastore01's namespaces cannot be listed
	snapshotsErrFor                              string                 // the datastore/ns whose snapshots cannot be listed
	hang                                         chan struct{}          // when set, a snapshot listing answers once it is closed, or fails when its context ends
	tasks                                        map[string]pbsFakeTask // GetTaskStatus's answer per UPID; a UPID not here is not found
	listed                                       []proxmox.PBSTask      // GetTasks's answer, in PBS's list shape
	listedTotal                                  int                    // and its total, when not len(listed)
	listErr                                      error                  // GetTasks fails with this
	version                                      string                 // GetVersion's answer: "4.2.14" when empty
	identity                                     string                 // GetIdentity's answer
	identityAsked                                int                    // how many times GetIdentity was called
	datastore02                                  proxmox.PBSDatastore   // datastore02's mount status and maintenance, as PBS lists them
}

// pbsFakeTask is what GetTaskStatus answers for one UPID, in PBS's shape: a
// running worker has no exitstatus or endtime (get_task_status, tasks.rs).
type pbsFakeTask struct {
	status *proxmox.PBSTaskStatus
	err    error
}

func (c *pbsFakeClient) GetTaskStatus(_ context.Context, upid string) (*proxmox.PBSTaskStatus, error) {
	t, ok := c.tasks[upid]
	if !ok {
		return nil, proxmox.ErrNotFound
	}
	return t.status, t.err
}

func (c *pbsFakeClient) GetTasks(context.Context, proxmox.PBSTaskQuery) ([]proxmox.PBSTask, int, error) {
	return c.listed, cmp.Or(c.listedTotal, len(c.listed)), c.listErr
}

func (c *pbsFakeClient) GetVersion(context.Context) (*proxmox.PBSVersion, error) {
	full := cmp.Or(c.version, "4.2.14")
	major, release, _ := strings.Cut(full, ".")
	minor, patch, _ := strings.Cut(release, ".")
	return &proxmox.PBSVersion{Version: major + "." + minor, Release: patch}, nil
}

func (c *pbsFakeClient) GetIdentity(context.Context) (string, error) {
	c.identityAsked++
	return c.identity, nil
}

func (c *pbsFakeClient) GetDatastoreStatus(context.Context) ([]proxmox.PBSDatastoreStatus, error) {
	return c.status, c.statusErr
}

func (c *pbsFakeClient) GetDatastores(context.Context) ([]proxmox.PBSDatastore, error) {
	ds02 := c.datastore02
	ds02.Name = "datastore02"
	return []proxmox.PBSDatastore{{Name: "datastore01"}, ds02}, c.datastoresErr
}

func (c *pbsFakeClient) ListNamespaces(_ context.Context, store, _ string, _ *int) ([]proxmox.PBSNamespace, error) {
	if store != "datastore01" || c.namespaces == nil {
		return []proxmox.PBSNamespace{{NS: ""}}, nil
	}
	if c.namespacesErr {
		return nil, errors.New("no answer")
	}
	var out []proxmox.PBSNamespace
	for _, ns := range c.namespaces {
		out = append(out, proxmox.PBSNamespace{NS: ns})
	}
	return out, nil
}

// GetSnapshots answers each namespace one snapshot, whose verification failed
// and whose archives are all encrypted.
func (c *pbsFakeClient) GetSnapshots(ctx context.Context, store, ns string) ([]proxmox.PBSSnapshot, error) {
	if c.hang != nil {
		select {
		case <-c.hang:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if path.Join(store, ns) == c.snapshotsErrFor {
		return nil, errors.New("no answer")
	}
	return []proxmox.PBSSnapshot{{BackupType: "vm", BackupID: "100", BackupTime: 1,
		Verification: &proxmox.PBSVerificationStatus{State: "failed"},
		Files: []proxmox.PBSSnapshotFile{{Filename: "index.json.blob", CryptMode: "none"},
			{Filename: "drive-scsi0.img.fidx", CryptMode: "encrypt"}}}}, nil
}

func (c *pbsFakeClient) GetSyncJobs(ctx context.Context) ([]proxmox.PBSSyncJob, error) {
	if err := ctx.Err(); err != nil { // as the real client fails a call on an ended context
		return nil, err
	}
	return []proxmox.PBSSyncJob{{ID: "s-01", Store: "datastore01", LastRunEndtime: 2, LastRunUpid: "UPID:s-01",
		Config: json.RawMessage(`{"id":"s-01","remove-vanished":true,"store":"datastore01"}`)}}, c.syncErr
}

func (c *pbsFakeClient) GetVerifyJobs(context.Context) ([]proxmox.PBSVerifyJob, error) {
	return []proxmox.PBSVerifyJob{{ID: "v-01", Store: "datastore01", LastRunEndtime: 2, LastRunUpid: "UPID:v-01",
		NextRun: 3, Config: json.RawMessage(`{"id":"v-01","ns":"ns01","store":"datastore01"}`)}}, c.verifyErr
}

// A PBS's jobs and snapshots are pruned only after a listing that succeeded,
// and only of what it lacked: a listing that failed refreshed no row, so
// pruning then deleted every row of a PBS unreachable for longer than the
// grace, and a row a listing showed but failed to write would be pruned while
// the PBS still has it. A namespace that did not answer is spared on its own,
// and a datastore whose namespaces could not be listed spares all but its root;
// the jobs are marked read whole only when every one was written.
func TestSyncPBSServerPrunesOnlyAfterAWholeListing(t *testing.T) {
	t.Parallel()
	failed := errors.New("no answer")
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	every := []string{"", "ns01", "ns01/ns02"}
	cases := []struct {
		name                              string
		datastoresErr, syncErr, verifyErr error
		namespaces                        []string
		namespacesErr                     bool
		snapshotsErrFor, snapshotNotFor   string
		datastore02                       proxmox.PBSDatastore // as PBS lists it
		upsertErr                         error
		wantSyncs, wantVerifys            int
		wantMarks                         string // the job types marked read whole (migrations/000126)
		wantWritten                       string // the namespaces whose snapshot was written, datastore/ns
		wantSnapshotPrunes                string // what each snapshot prune spared
		wantSyncKept                      string // the sync jobs the prune kept
	}{
		{name: "everything listed and written", wantSyncs: 1, wantVerifys: 1, wantMarks: "sync verify",
			wantWritten: "[datastore01 datastore02]", wantSnapshotPrunes: "[unlistable [] namespaces [] kept []]",
			wantSyncKept: "[]"},
		{name: "every listing failed", datastoresErr: failed, syncErr: failed, verifyErr: failed,
			wantWritten: "[]", wantSnapshotPrunes: "[]", wantSyncKept: "[]"},
		{name: "a sync job and a snapshot not written", upsertErr: failed, snapshotNotFor: "datastore02",
			wantSyncs: 1, wantVerifys: 1, wantMarks: "verify", wantSyncKept: "[s-01]", wantWritten: "[datastore01]",
			wantSnapshotPrunes: `[unlistable [] namespaces [] kept [{"datastore":"datastore02","ns":"","backup_type":"vm","backup_id":"100","backup_time":1}]]`},
		{name: "a datastore that did not answer", snapshotsErrFor: "datastore01", wantSyncs: 1, wantVerifys: 1,
			wantMarks: "sync verify", wantWritten: "[datastore02]", wantSyncKept: "[]",
			wantSnapshotPrunes: `[unlistable [{"datastore":"datastore01","ns":""}] namespaces [] kept []]`},
		{name: "an unmounted datastore is not read and its rows are spared",
			datastore02: proxmox.PBSDatastore{MountStatus: "notmounted"},
			wantSyncs:   1, wantVerifys: 1, wantMarks: "sync verify", wantWritten: "[datastore01]", wantSyncKept: "[]",
			wantSnapshotPrunes: "[unlistable [] namespaces [] kept [] unavailable [datastore02]]"},
		{name: "an offline datastore, as PBS stores the mode, is not read",
			datastore02: proxmox.PBSDatastore{Maintenance: `offline,message="unplugged"`},
			wantSyncs:   1, wantVerifys: 1, wantMarks: "sync verify", wantWritten: "[datastore01]", wantSyncKept: "[]",
			wantSnapshotPrunes: "[unlistable [] namespaces [] kept [] unavailable [datastore02]]"},
		{name: "maintenance unmount is not read", datastore02: proxmox.PBSDatastore{Maintenance: "unmount"},
			wantSyncs: 1, wantVerifys: 1, wantMarks: "sync verify", wantWritten: "[datastore01]", wantSyncKept: "[]",
			wantSnapshotPrunes: "[unlistable [] namespaces [] kept [] unavailable [datastore02]]"},
		{name: "a datastore in read-only maintenance is read", datastore02: proxmox.PBSDatastore{Maintenance: "read-only"},
			wantSyncs: 1, wantVerifys: 1, wantMarks: "sync verify", wantWritten: "[datastore01 datastore02]", wantSyncKept: "[]",
			wantSnapshotPrunes: "[unlistable [] namespaces [] kept []]"},
		{name: "every namespace", namespaces: every, wantSyncs: 1, wantVerifys: 1, wantMarks: "sync verify",
			wantWritten:        "[datastore01 datastore01/ns01 datastore01/ns01/ns02 datastore02]",
			wantSnapshotPrunes: "[unlistable [] namespaces [] kept []]", wantSyncKept: "[]"},
		{name: "a namespace that did not answer", namespaces: every, snapshotsErrFor: "datastore01/ns01",
			wantSyncs: 1, wantVerifys: 1, wantMarks: "sync verify", wantSyncKept: "[]",
			wantWritten:        "[datastore01 datastore01/ns01/ns02 datastore02]",
			wantSnapshotPrunes: `[unlistable [{"datastore":"datastore01","ns":"ns01"}] namespaces [] kept []]`},
		{name: "namespaces that could not be listed", namespaces: every, namespacesErr: true,
			wantSyncs: 1, wantVerifys: 1, wantMarks: "sync verify", wantSyncKept: "[]",
			wantWritten: "[datastore01 datastore02]", wantSnapshotPrunes: "[unlistable [] namespaces [datastore01] kept []]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mq := &mockQueries{pbsSyncJobUpsertErr: tc.upsertErr, pbsSnapshotUpsertErrFor: tc.snapshotNotFor}
			s := &Syncer{
				queries:       mq,
				encryptionKey: testEncryptionKey,
				pbsClientFactory: func(string, string, string, string) (PBSProxmoxClient, error) {
					return &pbsFakeClient{datastoresErr: tc.datastoresErr, syncErr: tc.syncErr, verifyErr: tc.verifyErr,
						namespaces: tc.namespaces, namespacesErr: tc.namespacesErr, snapshotsErrFor: tc.snapshotsErrFor,
						datastore02: tc.datastore02}, nil
				},
				logger: testLogger(),
			}
			server := db.PbsServer{ID: uuid.New(), ApiUrl: "https://192.0.2.20:8007", TokenSecretEncrypted: secret}
			if _, err := s.syncPBSServer(context.Background(), server); err != nil {
				t.Fatalf("sync: %v", err)
			}
			if mq.pbsSyncJobPrunes != tc.wantSyncs || mq.pbsVerifyJobPrunes != tc.wantVerifys {
				t.Fatalf("prunes: sync %d verify %d, want %d and %d",
					mq.pbsSyncJobPrunes, mq.pbsVerifyJobPrunes, tc.wantSyncs, tc.wantVerifys)
			}
			var marks []string
			for _, m := range mq.pbsJobBaselines {
				marks = append(marks, m.JobType)
			}
			if strings.Join(marks, " ") != tc.wantMarks {
				t.Fatalf("marked %v, want %q", marks, tc.wantMarks)
			}
			if got := fmt.Sprint(mq.pbsSnapshotPrunes); got != tc.wantSnapshotPrunes {
				t.Fatalf("snapshot prunes sparing %s, want %s", got, tc.wantSnapshotPrunes)
			}
			written := []string{}
			for _, w := range mq.pbsSnapshots {
				written = append(written, path.Join(w.Datastore, w.Ns))
				// PBS's failed verification and encrypted archives (13.11).
				if w.Verified || w.VerifyState != "failed" || w.CryptMode != "encrypt" {
					t.Errorf("%s written verified %v, state %q, crypt mode %q; want a failed, encrypted snapshot",
						path.Join(w.Datastore, w.Ns), w.Verified, w.VerifyState, w.CryptMode)
				}
			}
			if got := fmt.Sprint(written); got != tc.wantWritten {
				t.Fatalf("snapshots written in %s, want %s", got, tc.wantWritten)
			}
			if got := fmt.Sprint(mq.pbsSyncJobKept); got != tc.wantSyncKept {
				t.Fatalf("sync job prune kept %s, want %s", got, tc.wantSyncKept)
			}
		})
	}
}

// A job's whole configuration and its last run are stored: the History hears a
// change of any field through config (migrations/000165), and the job tables
// show the run's end and log.
func TestSyncPBSServerStoresAJobsConfiguration(t *testing.T) {
	t.Parallel()
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	mq := &mockQueries{}
	s := &Syncer{queries: mq, encryptionKey: testEncryptionKey, logger: testLogger(),
		pbsClientFactory: func(string, string, string, string) (PBSProxmoxClient, error) { return &pbsFakeClient{}, nil }}
	server := db.PbsServer{ID: uuid.New(), ApiUrl: "https://192.0.2.20:8007", TokenSecretEncrypted: secret}
	if _, err := s.syncPBSServer(context.Background(), server); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(mq.pbsSyncJobRows) != 1 || len(mq.pbsVerifyJobRows) != 1 {
		t.Fatalf("wrote %d sync and %d verify jobs, want one each", len(mq.pbsSyncJobRows), len(mq.pbsVerifyJobRows))
	}
	sj, vj := mq.pbsSyncJobRows[0], mq.pbsVerifyJobRows[0]
	if string(sj.Config) != `{"id":"s-01","remove-vanished":true,"store":"datastore01"}` ||
		sj.LastRunEndtime != 2 || sj.LastRunUpid != "UPID:s-01" {
		t.Errorf("sync job written %+v", sj)
	}
	if string(vj.Config) != `{"id":"v-01","ns":"ns01","store":"datastore01"}` ||
		vj.LastRunEndtime != 2 || vj.LastRunUpid != "UPID:v-01" || vj.NextRun != 3 {
		t.Errorf("verify job written %+v", vj)
	}
}

// The DB test of the global classification (internal/db pbs_job_config_db_test.go)
// runs the pinned copy of these rules, as it cannot import them: an edit of the
// rules is made in both, or this fails.
func TestObservedGlobalRulesArePinned(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/observed_global_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var pinned, rules any
	if err := json.Unmarshal(raw, &pinned); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(observedGlobalRulesJSON, &rules); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pinned, rules) {
		t.Errorf("observedGlobalRules are %s, the pinned copy %s", observedGlobalRulesJSON, raw)
	}
}

// A datastore PBS cannot size comes back without total/used/avail; recording it
// as zeros would read as an empty disk, so only a sized one is sampled.
func TestSyncPBSServerSkipsADatastorePBSCannotSize(t *testing.T) {
	t.Parallel()
	var status []proxmox.PBSDatastoreStatus
	if err := json.Unmarshal([]byte(`[
		{"store":"datastore01","total":100,"used":40,"avail":60},
		{"store":"datastore02","mount-status":"notmounted"},
		{"store":"datastore03","error":"unable to open datastore"}]`), &status); err != nil {
		t.Fatal(err)
	}
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	s := &Syncer{
		queries:       &mockQueries{},
		encryptionKey: testEncryptionKey,
		pbsClientFactory: func(string, string, string, string) (PBSProxmoxClient, error) {
			return &pbsFakeClient{status: status}, nil
		},
		logger: testLogger(),
	}
	server := db.PbsServer{ID: uuid.New(), ApiUrl: "https://192.0.2.20:8007", TokenSecretEncrypted: secret}
	res, err := s.syncPBSServer(context.Background(), server)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(res.DatastoreMetrics) != 1 || res.DatastoreMetrics[0].Datastore != "datastore01" || res.DatastoreMetrics[0].Total != 100 {
		t.Fatalf("sampled %+v, want only datastore01 at 100", res.DatastoreMetrics)
	}
}

// The PBS pass decides the global kinds' settled changes once it has run.
func TestSyncAllPBSClassifiesGlobalChanges(t *testing.T) {
	t.Parallel()
	mq := &mockQueries{}
	(&Syncer{queries: mq, logger: testLogger()}).SyncAllPBS(context.Background(), func(*PBSMetricResult) {})
	if mq.classifyGlobalObs != 1 {
		t.Fatalf("classified %d times, want once", mq.classifyGlobalObs)
	}
}

// A PBS server whose snapshot listing does not answer ends its turn at its
// deadline, and its jobs, read before the slow listings, are written. Without
// the deadline its turn, which the next passes skip it for, would last as long
// as its connection stays open.
func TestSyncAllPBSBoundsEachServersTurn(t *testing.T) {
	t.Parallel()
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	hung := db.PbsServer{ID: uuid.New(), ApiUrl: "https://192.0.2.20:8007", TokenSecretEncrypted: secret}
	mq := &mockQueries{pbsServers: []db.PbsServer{hung}}
	s := &Syncer{
		queries:          mq,
		encryptionKey:    testEncryptionKey,
		pbsServerTimeout: 50 * time.Millisecond,
		pbsClientFactory: func(string, string, string, string) (PBSProxmoxClient, error) {
			return &pbsFakeClient{hang: make(chan struct{})}, nil
		},
		logger: testLogger(),
	}
	done := make(chan struct{})
	go func() {
		s.SyncAllPBS(context.Background(), func(*PBSMetricResult) {})
		close(done)
	}()
	select {
	case <-done:
		if !slices.Contains(mq.pbsSyncJobsFor, hung.ID) {
			t.Errorf("sync jobs written for %v, want the hung server's", mq.pbsSyncJobsFor)
		}
	case <-time.After(30 * time.Second): // 600x the turn: only a pass with no deadline gets here
		t.Fatal("the pass never got past a server that did not answer")
	}
}

// A PBS server that does not answer holds back no other: each syncs on its own
// and hands its result over as it finishes, and a pass started while one is
// still in its last skips it. They synced in turn, so one that hung held every
// server after it, and their datastore metrics, for its whole deadline.
func TestSyncAllPBS_AHungServerHoldsBackNoOther(t *testing.T) {
	t.Parallel()
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	hung := db.PbsServer{ID: uuid.New(), Name: "hung", ApiUrl: "https://192.0.2.20:8007", TokenSecretEncrypted: secret}
	healthy := db.PbsServer{ID: uuid.New(), Name: "healthy", ApiUrl: "https://192.0.2.21:8007", TokenSecretEncrypted: secret}
	var log bytes.Buffer
	entered, release := make(chan struct{}), make(chan struct{})
	var hungPasses atomic.Int32
	s := &Syncer{
		queries:       &mockQueries{pbsServers: []db.PbsServer{hung, healthy}},
		encryptionKey: testEncryptionKey,
		pbsClientFactory: func(url, _, _, _ string) (PBSProxmoxClient, error) {
			if url == hung.ApiUrl && hungPasses.Add(1) == 1 {
				close(entered)
				return &pbsFakeClient{hang: release}, nil // only its first pass hangs
			}
			return &pbsFakeClient{}, nil
		},
		logger:  testLogger(),
		timings: timings.New(slog.New(slog.NewTextHandler(&log, nil)), nil),
	}
	emitted := make(chan uuid.UUID, 8)
	emit := func(r *PBSMetricResult) { emitted <- r.PBSServerID }

	firstDone := make(chan struct{})
	go func() {
		s.SyncAllPBS(context.Background(), emit)
		close(firstDone)
	}()
	select {
	case id := <-emitted:
		if id != healthy.ID {
			t.Fatalf("handed over %v, want the healthy server's result while the other hung", id)
		}
	case <-time.After(30 * time.Second): // only a result held back by the hung server waits this long
		t.Fatal("no result handed over while a server hung")
	}
	<-entered
	s.SyncAllPBS(context.Background(), emit)
	if got := hungPasses.Load(); got != 1 {
		t.Fatalf("a pass started while the hung server was in its last synced it %d times, want it skipped", got)
	}
	close(release)
	<-firstDone
	// A slot its finished pass kept would skip that server for good.
	s.SyncAllPBS(context.Background(), emit)
	if got := hungPasses.Load(); got != 2 {
		t.Errorf("after its pass ended the hung server was synced %d times, want 2", got)
	}
	s.timings.Log()
	for _, want := range []string{"name=hung skipped=1 count=2", "name=healthy skipped=0 count=3 failed=0"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the timings have no %q:\n%s", want, log.String())
		}
	}
}

// A server's turn is never shorter than pbsServerSyncTimeout, and a slow cadence
// stretches it to four intervals.
func TestPBSServerDeadline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		interval, want time.Duration
	}{
		{0, pbsServerSyncTimeout},
		{time.Hour, 4 * time.Hour},
	} {
		if got := pbsServerDeadline(tc.interval); got != tc.want {
			t.Errorf("pbsServerDeadline(%v) = %v, want %v", tc.interval, got, tc.want)
		}
	}
}

// The instance id is read from PBS 4.1.10 on and stored when it differs; an
// older server is never asked (its identity route would 404).
func TestSyncPBSServerStoresTheInstanceID(t *testing.T) {
	t.Parallel()
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, version, stored string
		wantAsked             int
		wantWritten           []string
	}{
		{name: "4.1.10 is asked and stored", version: "4.1.10", wantAsked: 1, wantWritten: []string{"id-01"}},
		{name: "4.1.9 is never asked", version: "4.1.9"},
		{name: "4.1.9 forgets an id stored for another server", version: "4.1.9", stored: "id-old", wantWritten: []string{""}},
		{name: "an unchanged id is not written", version: "4.2.14", stored: "id-01", wantAsked: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mq := &mockQueries{}
			fake := &pbsFakeClient{version: tc.version, identity: "id-01"}
			s := &Syncer{queries: mq, encryptionKey: testEncryptionKey, logger: testLogger(),
				pbsClientFactory: func(string, string, string, string) (PBSProxmoxClient, error) { return fake, nil }}
			server := db.PbsServer{ID: uuid.New(), ApiUrl: "https://192.0.2.20:8007",
				TokenSecretEncrypted: secret, InstanceID: tc.stored}
			if _, err := s.syncPBSServer(context.Background(), server); err != nil {
				t.Fatalf("sync: %v", err)
			}
			written := make([]string, 0, len(mq.pbsInstanceIDs))
			for _, w := range mq.pbsInstanceIDs {
				written = append(written, w.InstanceID)
			}
			if fake.identityAsked != tc.wantAsked || !slices.Equal(written, tc.wantWritten) && len(written)+len(tc.wantWritten) > 0 {
				t.Errorf("asked %d times, wrote %v; want %d and %v", fake.identityAsked, written, tc.wantAsked, tc.wantWritten)
			}
		})
	}
}
