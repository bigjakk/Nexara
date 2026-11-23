package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsFakeClient answers the reads syncPBSServer makes: two datastores of one
// snapshot each and one job of each type, or the listing's error.
type pbsFakeClient struct {
	PBSProxmoxClient
	statusErr, datastoresErr, syncErr, verifyErr error
	status                                       []proxmox.PBSDatastoreStatus
	snapshotsErrFor                              string        // the datastore whose snapshots cannot be listed
	hang                                         chan struct{} // when set, a snapshot listing answers once it is closed, or fails when its context ends
}

func (c *pbsFakeClient) GetDatastoreStatus(context.Context) ([]proxmox.PBSDatastoreStatus, error) {
	return c.status, c.statusErr
}

func (c *pbsFakeClient) GetDatastores(context.Context) ([]proxmox.PBSDatastore, error) {
	return []proxmox.PBSDatastore{{Name: "datastore01"}, {Name: "datastore02"}}, c.datastoresErr
}

func (c *pbsFakeClient) GetSnapshots(ctx context.Context, store string) ([]proxmox.PBSSnapshot, error) {
	if c.hang != nil {
		select {
		case <-c.hang:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if store == c.snapshotsErrFor {
		return nil, errors.New("no answer")
	}
	return []proxmox.PBSSnapshot{{BackupType: "vm", BackupID: "100", BackupTime: 1}}, nil
}

func (c *pbsFakeClient) GetSyncJobs(ctx context.Context) ([]proxmox.PBSSyncJob, error) {
	if err := ctx.Err(); err != nil { // as the real client fails a call on an ended context
		return nil, err
	}
	return []proxmox.PBSSyncJob{{ID: "s-01", Store: "datastore01"}}, c.syncErr
}

func (c *pbsFakeClient) GetVerifyJobs(context.Context) ([]proxmox.PBSVerifyJob, error) {
	return []proxmox.PBSVerifyJob{{ID: "v-01", Store: "datastore01"}}, c.verifyErr
}

// A PBS's jobs and snapshots are pruned only after a listing that succeeded,
// and only of what it lacked: a listing that failed refreshed no row, so
// pruning then deleted every row of a PBS unreachable for longer than the
// grace, and a row a listing showed but failed to write would be pruned while
// the PBS still has it. A datastore that did not answer is spared on its own;
// the jobs are marked read whole only when every one was written.
func TestSyncPBSServerPrunesOnlyAfterAWholeListing(t *testing.T) {
	t.Parallel()
	failed := errors.New("no answer")
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name                              string
		datastoresErr, syncErr, verifyErr error
		snapshotsErrFor, snapshotNotFor   string
		upsertErr                         error
		wantSyncs, wantVerifys            int
		wantMarks                         string // the job types marked read whole (migrations/000126)
		wantSnapshotPrunes                string // what each snapshot prune spared
		wantSyncKept                      string // the sync jobs the prune kept
	}{
		{name: "everything listed and written", wantSyncs: 1, wantVerifys: 1, wantMarks: "sync verify",
			wantSnapshotPrunes: "[unlistable [] kept []]", wantSyncKept: "[]"},
		{name: "every listing failed", datastoresErr: failed, syncErr: failed, verifyErr: failed,
			wantSnapshotPrunes: "[]", wantSyncKept: "[]"},
		{name: "a sync job and a snapshot not written", upsertErr: failed, snapshotNotFor: "datastore02",
			wantSyncs: 1, wantVerifys: 1, wantMarks: "verify", wantSyncKept: "[s-01]",
			wantSnapshotPrunes: `[unlistable [] kept [{"datastore":"datastore02","backup_type":"vm","backup_id":"100","backup_time":1}]]`},
		{name: "a datastore that did not answer", snapshotsErrFor: "datastore01", wantSyncs: 1, wantVerifys: 1,
			wantMarks: "sync verify", wantSnapshotPrunes: "[unlistable [datastore01] kept []]", wantSyncKept: "[]"},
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
						snapshotsErrFor: tc.snapshotsErrFor}, nil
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
			if got := fmt.Sprint(mq.pbsSyncJobKept); got != tc.wantSyncKept {
				t.Fatalf("sync job prune kept %s, want %s", got, tc.wantSyncKept)
			}
		})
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
	hung := db.PbsServer{ID: uuid.New(), ApiUrl: "https://192.0.2.20:8007", TokenSecretEncrypted: secret}
	healthy := db.PbsServer{ID: uuid.New(), ApiUrl: "https://192.0.2.21:8007", TokenSecretEncrypted: secret}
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
		logger: testLogger(),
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
