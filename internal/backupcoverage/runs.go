package backupcoverage

import (
	"slices"
	"time"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// RunHistoryWindow is how far back a guest's backup runs are read for its last
// run and its failures in a row: past the third run of a monthly job.
const RunHistoryWindow = 100 * 24 * time.Hour

// Run is one backup run of a guest that ended: Status is completed or failed.
type Run struct {
	Status     string    `json:"status"`
	FinishedAt time.Time `json:"finished_at"`
}

// ApplyRuns sets each entry's LastRun and FailedRuns from the runs
// ListGuestBackupRuns read. An entry with no run keeps nil and 0.
func ApplyRuns(entries []Entry, runs []db.ListGuestBackupRunsRow) {
	type guest struct {
		cluster string
		vmid    int32
	}
	byGuest := map[guest][]db.ListGuestBackupRunsRow{}
	for _, r := range runs {
		k := guest{r.ClusterID.String(), r.Vmid}
		byGuest[k] = append(byGuest[k], r)
	}
	for i := range entries {
		e := &entries[i]
		rs := byGuest[guest{e.ClusterID, e.VMID}]
		if len(rs) == 0 {
			continue
		}
		slices.SortStableFunc(rs, func(a, b db.ListGuestBackupRunsRow) int {
			return b.FinishedAt.Compare(a.FinishedAt)
		})
		newest := rs[0]
		e.LastRun = &Run{Status: newest.Status, FinishedAt: newest.FinishedAt}
		for _, r := range rs {
			if r.Status != "failed" {
				break
			}
			e.FailedRuns++
		}
	}
}
