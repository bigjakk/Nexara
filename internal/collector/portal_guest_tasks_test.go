package collector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A finished destroy or conversion to a template ends a handed-over VMID's record and a finished
// restore sends it to review, whoever ran the task; a failed task, another worker type and a VMID
// nobody handed over do nothing.
func TestPortalGuestTaskFinished(t *testing.T) {
	t.Parallel()
	end := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		task, status           string
		handedOver             bool
		wantDetach, wantReview int
		wantAction, wantReason string
	}{
		{"qmdestroy", "completed", true, 1, 0, "portal_machine_detached", "destroyed"},
		{"vzdestroy", "completed", true, 1, 0, "portal_machine_detached", "destroyed"},
		{"qmtemplate", "completed", true, 1, 0, "portal_machine_detached", "template"},
		{"vztemplate", "completed", true, 1, 0, "portal_machine_detached", "template"},
		{"qmrestore", "completed", true, 0, 1, "portal_machine_review_needed", "restored"},
		{"vzrestore", "completed", true, 0, 1, "portal_machine_review_needed", "restored"},
		{"qmdestroy", "failed", true, 0, 0, "", ""},
		{"qmstart", "completed", true, 0, 0, "", ""},
		{"qmdestroy", "completed", false, 1, 0, "", ""},
	} {
		t.Run(tc.task+" "+tc.status, func(t *testing.T) {
			t.Parallel()
			q := newMockQueries()
			if tc.handedOver {
				q.portalRecord = uuid.New()
			}
			cluster := db.Cluster{ID: uuid.New()}
			upid := "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:" + tc.task + ":107:alice@pve:"
			_, _ = newTestSyncer(q).portalGuestTaskFinished(context.Background(), q, cluster, upid, tc.status, end, true)
			if len(q.portalDetaches) != tc.wantDetach || len(q.portalReviews) != tc.wantReview {
				t.Fatalf("detaches %d, reviews %d; want %d and %d", len(q.portalDetaches), len(q.portalReviews), tc.wantDetach, tc.wantReview)
			}
			if tc.wantDetach+tc.wantReview > 0 {
				if tc.wantDetach == 1 {
					if got := q.portalDetaches[0]; got.ClusterID != cluster.ID || got.Vmid != 107 || !got.StartedAt.Equal(time.Unix(0x6742A1B0, 0).Add(portalClockSkew)) {
						t.Errorf("detach = %+v, want the cluster, VMID 107 and the UPID's start plus the skew margin", got)
					}
				}
			}
			rows := q.auditLogs
			if tc.wantAction == "" {
				if len(rows) != 0 {
					t.Errorf("audit rows %d, want none", len(rows))
				}
				return
			}
			if len(rows) != 1 || rows[0].Action != tc.wantAction || !rows[0].ClusterID.Valid || rows[0].ClusterID.Bytes != cluster.ID ||
				!strings.Contains(string(rows[0].Details), `"reason":"`+tc.wantReason+`"`) {
				t.Errorf("audit = %+v, want one %s with the cluster and reason %s", rows, tc.wantAction, tc.wantReason)
			}
		})
	}
}

// A restore of a portal restore row records its end there, whatever its status, and skips the
// review; a restore with no row of its own takes today's path.
func TestPortalGuestTaskFinishedPortalRestore(t *testing.T) {
	t.Parallel()
	end := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		task, status string
		onRow        bool
		outcome      string // the row's outcome: '' open, restored once the engine settled it
		wantReview   int
		wantAudit    int
	}{
		{"qmrestore", "completed", true, "", 0, 0},
		{"qmrestore", "failed", true, "", 0, 0},
		{"vzrestore", "completed", true, "", 0, 0},
		{"qmrestore", "completed", true, "restored", 0, 0},
		{"qmrestore", "completed", true, "finalize_failed", 1, 1},
		{"qmrestore", "completed", false, "", 1, 1},
		{"qmrestore", "failed", false, "", 0, 0},
	} {
		t.Run(tc.task+" "+tc.status+" "+tc.outcome+map[bool]string{true: " on a row", false: " on none"}[tc.onRow], func(t *testing.T) {
			t.Parallel()
			q := newMockQueries()
			q.portalRecord = uuid.New()
			if tc.onRow {
				q.portalRestore, q.portalOutcome = uuid.New(), tc.outcome
			}
			upid := "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:" + tc.task + ":107:alice@pve:"
			if _, err := newTestSyncer(q).portalGuestTaskFinished(context.Background(), q, db.Cluster{ID: uuid.New()}, upid, tc.status, end, true); err != nil {
				t.Fatal(err)
			}
			if len(q.portalEnds) != 1 || q.portalEnds[0].Upid != upid || q.portalEnds[0].TaskStatus != tc.status ||
				q.portalEnds[0].Vmid != 107 || !q.portalEnds[0].EndedAt.Equal(end) {
				t.Errorf("recorded ends = %+v, want one for the UPID, status %s, VMID 107 and the end time", q.portalEnds, tc.status)
			}
			if len(q.portalReviews) != tc.wantReview || len(q.auditLogs) != tc.wantAudit {
				t.Errorf("reviews %d, audit rows %d; want %d and %d", len(q.portalReviews), len(q.auditLogs), tc.wantReview, tc.wantAudit)
			}
		})
	}
}

// The hook fails closed: an unknown end counts as now, and a UPID with no start time still ends the
// handover of a destroyed guest; the clock-skew margin leans toward detach and review.
func TestPortalGuestTaskFinishedFailsClosed(t *testing.T) {
	t.Parallel()
	const restore = "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmrestore:107:alice@pve:"
	noStart := "UPID:pve-01:0000A1B2:00C3D4E5::qmdestroy:107:alice@pve:"
	q := newMockQueries()
	q.portalRecord = uuid.New()
	s := newTestSyncer(q)
	before := time.Now()
	_, _ = s.portalGuestTaskFinished(context.Background(), q, db.Cluster{ID: uuid.New()}, restore, "completed", time.Unix(1, 0), false)
	if len(q.portalReviews) != 1 || q.portalReviews[0].FinishedAt.Before(before.Add(portalClockSkew)) {
		t.Errorf("reviews %+v, want one ending now plus the margin", q.portalReviews)
	}
	_, _ = s.portalGuestTaskFinished(context.Background(), q, db.Cluster{ID: uuid.New()}, noStart, "completed", time.Now(), true)
	if len(q.portalDetaches) != 1 {
		t.Errorf("detaches = %d, want 1 for a destroy with no start time", len(q.portalDetaches))
	}
}

// A reconciled task reaches the hook: a Nexara-dispatched destroy that finished ends the record too.
func TestFinalizeTaskDetachesTheDestroyedGuestsRecord(t *testing.T) {
	t.Parallel()
	q := newMockQueries()
	q.portalRecord = uuid.New()
	newTestSyncer(q).finalizeTaskAt(context.Background(), db.Cluster{ID: uuid.New()},
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmdestroy:107:alice@pve:", "completed", "OK", time.Now(), true)
	if len(q.portalDetaches) != 1 {
		t.Errorf("detaches = %d, want 1", len(q.portalDetaches))
	}
}

// failingDetach makes the hook's write fail, as a transient database error would.
type failingDetach struct{ *mockQueries }

func (failingDetach) DetachPortalMachineOfDestroyedGuest(context.Context, db.DetachPortalMachineOfDestroyedGuestParams) (uuid.UUID, error) {
	return uuid.Nil, errors.New("connection reset")
}

// rollbackTx runs fn like a transaction on the mock: when fn fails, the task writes it made are undone.
func rollbackTx(q *mockQueries, wrap SyncQueries) func(context.Context, func(SyncQueries) error) error {
	return func(_ context.Context, fn func(SyncQueries) error) error {
		reconciles, externals := len(q.reconcileCalls), len(q.externalTaskCalls)
		err := fn(wrap)
		if err != nil {
			q.reconcileCalls, q.externalTaskCalls = q.reconcileCalls[:reconciles], q.externalTaskCalls[:externals]
		}
		return err
	}
}

// The hook runs in the task_history write's transaction: when it fails, that write is undone, so a
// task is never final with its detach lost; the write stays when the hook succeeds.
func TestPortalHookSharesTheTaskWritesTransaction(t *testing.T) {
	t.Parallel()
	const destroy = "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmdestroy:107:alice@pve:"
	for _, tc := range []struct {
		name          string
		failHook      bool
		wantReconcile int
	}{{"hook fails", true, 0}, {"hook succeeds", false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q := newMockQueries()
			q.portalRecord = uuid.New()
			var wrap SyncQueries = q
			if tc.failHook {
				wrap = failingDetach{q}
			}
			s := newTestSyncer(q)
			s.txRunner = rollbackTx(q, wrap)
			s.finalizeTaskAt(context.Background(), db.Cluster{ID: uuid.New()}, destroy, "completed", "OK", time.Now(), true)
			if len(q.reconcileCalls) != tc.wantReconcile {
				t.Errorf("task_history writes kept = %d, want %d", len(q.reconcileCalls), tc.wantReconcile)
			}
		})
	}
}

// A destroy already finished when first listed takes the same path: the insert is undone with the hook.
func TestIngestPortalHookSharesTheInsertsTransaction(t *testing.T) {
	t.Parallel()
	q := newMockQueries()
	q.portalRecord = uuid.New()
	s := newTestSyncer(q)
	s.txRunner = rollbackTx(q, failingDetach{q})
	task := proxmox.NodeTask{
		UPID: "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmdestroy:107:alice@pve:", Type: "qmdestroy", ID: "107",
		Status: "OK", StartTime: time.Now().Add(-time.Minute).Unix(), EndTime: time.Now().Unix(),
	}
	if _, err := s.ingestTask(context.Background(), db.Cluster{ID: uuid.New()}, "pve-01", task, nil, nil); err == nil {
		t.Error("ingestTask returned no error for a failed hook")
	}
	if len(q.externalTaskCalls) != 0 {
		t.Errorf("task_history inserts kept = %d, want 0", len(q.externalTaskCalls))
	}
}

// failOnceDetach fails the hook's first write, as one transient error would.
type failOnceDetach struct {
	*mockQueries
	failed bool
}

func (f *failOnceDetach) DetachPortalMachineOfDestroyedGuest(ctx context.Context, a db.DetachPortalMachineOfDestroyedGuestParams) (uuid.UUID, error) {
	if !f.failed {
		f.failed = true
		return uuid.Nil, errors.New("connection reset")
	}
	return f.mockQueries.DetachPortalMachineOfDestroyedGuest(ctx, a)
}

// A destroy whose hook failed once is listed again: the watermark stays, and the next pass records it and detaches.
func TestSyncTasksRetriesAFailedPortalHook(t *testing.T) {
	t.Parallel()
	now := time.Now()
	client := &ingestSyncFakeClient{
		nodes: []proxmox.NodeListEntry{{Node: "pve-01", Status: "online"}},
		tasks: map[string][]proxmox.NodeTask{"pve-01": {
			{UPID: "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmdestroy:107:alice@pve:", Type: "qmdestroy", ID: "107",
				Status: "OK", StartTime: now.Add(-2 * time.Minute).Unix(), EndTime: now.Add(-time.Minute).Unix()},
			{UPID: "UPID:pve-01:0000A1B3:00C3D4E6:6742A1B1:qmstart:108:alice@pve:", Type: "qmstart", ID: "108",
				Status: "OK", StartTime: now.Add(-30 * time.Second).Unix(), EndTime: now.Unix()},
		}},
	}
	q := newMockQueries()
	q.portalRecord = uuid.New()
	s := newTestSyncer(q)
	s.txRunner = rollbackTx(q, &failOnceDetach{mockQueries: q})
	cluster := db.Cluster{ID: uuid.New()}
	s.syncTasks(context.Background(), client, cluster)
	if len(q.upsertTaskSyncCalls) != 0 {
		t.Fatalf("the watermark advanced past a task whose hook failed: %+v", q.upsertTaskSyncCalls)
	}
	s.syncTasks(context.Background(), client, cluster)
	destroys := 0
	for _, c := range q.externalTaskCalls {
		if c.TaskType == "qmdestroy" {
			destroys++
		}
	}
	if destroys != 1 || len(q.upsertTaskSyncCalls) != 1 {
		t.Errorf("after the retry: destroy rows %d, watermark upserts %d; want 1 and 1", destroys, len(q.upsertTaskSyncCalls))
	}
}

type failingInsert struct{ *mockQueries }

func (failingInsert) InsertExternalTaskHistory(context.Context, db.InsertExternalTaskHistoryParams) error {
	return errors.New("db down")
}

// Any other ingest error keeps the old behaviour: logged, the watermark advances.
func TestSyncTasksGenericIngestErrorAdvancesTheWatermark(t *testing.T) {
	t.Parallel()
	client := &ingestSyncFakeClient{
		nodes: []proxmox.NodeListEntry{{Node: "pve-01", Status: "online"}},
		tasks: map[string][]proxmox.NodeTask{"pve-01": {
			{UPID: "UPID:pve-01:0000A1B3:00C3D4E6:6742A1B1:qmstart:108:alice@pve:", Type: "qmstart", ID: "108", StartTime: time.Now().Add(-time.Minute).Unix()},
		}},
	}
	q := newMockQueries()
	s := newTestSyncer(failingInsert{q})
	s.syncTasks(context.Background(), client, db.Cluster{ID: uuid.New()})
	if len(q.upsertTaskSyncCalls) != 1 {
		t.Errorf("watermark upserts = %d, want 1", len(q.upsertTaskSyncCalls))
	}
}

// A commit that fails once loses nothing: the destroy is listed again and detaches.
func TestSyncTasksRetriesAFailedCommit(t *testing.T) {
	t.Parallel()
	now := time.Now()
	client := &ingestSyncFakeClient{
		nodes: []proxmox.NodeListEntry{{Node: "pve-01", Status: "online"}},
		tasks: map[string][]proxmox.NodeTask{"pve-01": {
			{UPID: "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmdestroy:107:alice@pve:", Type: "qmdestroy", ID: "107",
				Status: "OK", StartTime: now.Add(-2 * time.Minute).Unix(), EndTime: now.Add(-time.Minute).Unix()},
		}},
	}
	q := newMockQueries()
	q.portalRecord = uuid.New()
	s := newTestSyncer(q)
	inner, failed := rollbackTx(q, q), false
	s.txRunner = func(ctx context.Context, fn func(SyncQueries) error) error {
		if err := inner(ctx, fn); err != nil || failed {
			return err
		}
		failed = true
		q.reconcileCalls, q.externalTaskCalls = nil, nil // the COMMIT failed: nothing was kept
		return errors.New("commit: connection reset")
	}
	cluster := db.Cluster{ID: uuid.New()}
	s.syncTasks(context.Background(), client, cluster)
	if len(q.upsertTaskSyncCalls) != 0 {
		t.Fatalf("the watermark advanced past a lost destroy: %+v", q.upsertTaskSyncCalls)
	}
	s.syncTasks(context.Background(), client, cluster)
	if len(q.externalTaskCalls) != 1 || len(q.upsertTaskSyncCalls) != 1 {
		t.Errorf("after the retry: rows %d, watermark upserts %d; want 1 and 1", len(q.externalTaskCalls), len(q.upsertTaskSyncCalls))
	}
}
