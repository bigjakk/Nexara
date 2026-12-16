package collector

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A finished destroy ends a handed-over VMID's record and a finished restore sends it to review,
// whoever ran the task; a failed task, another worker type and a VMID nobody handed over do nothing.
func TestPortalGuestTaskFinished(t *testing.T) {
	t.Parallel()
	end := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		task, status           string
		handedOver             bool
		wantDetach, wantReview int
		wantAction             string
	}{
		{"qmdestroy", "completed", true, 1, 0, "portal_machine_detached"},
		{"vzdestroy", "completed", true, 1, 0, "portal_machine_detached"},
		{"qmrestore", "completed", true, 0, 1, "portal_machine_review_needed"},
		{"vzrestore", "completed", true, 0, 1, "portal_machine_review_needed"},
		{"qmdestroy", "failed", true, 0, 0, ""},
		{"qmstart", "completed", true, 0, 0, ""},
		{"qmdestroy", "completed", false, 1, 0, ""},
	} {
		t.Run(tc.task+" "+tc.status, func(t *testing.T) {
			t.Parallel()
			q := newMockQueries()
			if tc.handedOver {
				q.portalRecord = uuid.New()
			}
			cluster := db.Cluster{ID: uuid.New()}
			upid := "UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:" + tc.task + ":107:alice@pve:"
			newTestSyncer(q).portalGuestTaskFinished(context.Background(), cluster, upid, tc.status, end, true)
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
			if len(rows) != 1 || rows[0].Action != tc.wantAction || !rows[0].ClusterID.Valid || rows[0].ClusterID.Bytes != cluster.ID {
				t.Errorf("audit = %+v, want one %s with the cluster", rows, tc.wantAction)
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
	s.portalGuestTaskFinished(context.Background(), db.Cluster{ID: uuid.New()}, restore, "completed", time.Unix(1, 0), false)
	if len(q.portalReviews) != 1 || q.portalReviews[0].FinishedAt.Before(before.Add(portalClockSkew)) {
		t.Errorf("reviews %+v, want one ending now plus the margin", q.portalReviews)
	}
	s.portalGuestTaskFinished(context.Background(), db.Cluster{ID: uuid.New()}, noStart, "completed", time.Now(), true)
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
