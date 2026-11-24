package backupcoverage

import (
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A guest's last run is its newest whatever the rows' order, and its failures
// in a row stop at the newest run that worked; another cluster's guest under
// the same VMID is not this one.
func TestApplyRuns(t *testing.T) {
	t.Parallel()
	cluster, other := uuid.New(), uuid.New()
	at := func(day int) time.Time { return time.Date(2026, 11, day, 1, 0, 0, 0, time.UTC) }
	run := func(c uuid.UUID, vmid int32, status string, day int) db.ListGuestBackupRunsRow {
		return db.ListGuestBackupRunsRow{ClusterID: c, Vmid: vmid, Status: status, FinishedAt: at(day)}
	}
	for _, tc := range []struct {
		name     string
		runs     []db.ListGuestBackupRunsRow
		last     string // "" for no last run
		lastDay  int
		failures int
	}{
		{"no run", nil, "", 0, 0},
		{"the newest worked", []db.ListGuestBackupRunsRow{run(cluster, 101, "failed", 20), run(cluster, 101, "completed", 22)},
			"completed", 22, 0},
		{"two failed since one worked", []db.ListGuestBackupRunsRow{run(cluster, 101, "failed", 23),
			run(cluster, 101, "completed", 21), run(cluster, 101, "failed", 22)}, "failed", 23, 2},
		{"every run failed", []db.ListGuestBackupRunsRow{run(cluster, 101, "failed", 22), run(cluster, 101, "failed", 23)},
			"failed", 23, 2},
		{"another cluster's guest", []db.ListGuestBackupRunsRow{run(other, 101, "failed", 23)}, "", 0, 0},
	} {
		entries := []Entry{{ClusterID: cluster.String(), VMID: 101}}
		ApplyRuns(entries, tc.runs)
		got := entries[0]
		switch {
		case tc.last == "" && got.LastRun != nil:
			t.Errorf("%s: last run %+v, want none", tc.name, got.LastRun)
		case tc.last != "" && (got.LastRun == nil || got.LastRun.Status != tc.last || !got.LastRun.FinishedAt.Equal(at(tc.lastDay))):
			t.Errorf("%s: last run %+v, want %s on day %d", tc.name, got.LastRun, tc.last, tc.lastDay)
		}
		if got.FailedRuns != tc.failures {
			t.Errorf("%s: %d failures in a row, want %d", tc.name, got.FailedRuns, tc.failures)
		}
	}
}
