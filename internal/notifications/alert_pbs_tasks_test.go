package notifications

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The alert counts a PBS task's failure only where PBS or Nexara says it failed: an
// unknown outcome or a lost read is not one (the query skips these exit texts).
func TestPBSTaskNotFailureExits(t *testing.T) {
	t.Parallel()
	for exit, skipped := range map[string]bool{
		"unknown":                           true,
		"outcome unknown, check the server": true,
		"vanished":                          true,
		"TASK ERROR: datastore is offline":  false,
		"WARNINGS: 2":                       false,
	} {
		if got := slices.Contains(pbsTaskNotFailureExits, exit); got != skipped {
			t.Errorf("exit %q: skipped = %v, want %v", exit, got, skipped)
		}
	}
}

func TestPBSTaskFailureVerdict(t *testing.T) {
	t.Parallel()
	a, b := uuid.New(), uuid.New()
	servers := []db.PbsServer{{ID: a, Name: "pbs01"}, {ID: b, Name: "pbs02"}}
	now := time.Now()
	row := func(id uuid.UUID, n int64, at time.Time) db.GetPBSFailedTaskStatsRow {
		return db.GetPBSFailedTaskStatsRow{PbsServerID: pgtype.UUID{Bytes: id, Valid: true}, FailedCount: n,
			LatestAt: at, LatestType: "verify", LatestExit: "TASK ERROR: datastore is offline"}
	}
	for _, tt := range []struct {
		name      string
		rows      []db.GetPBSFailedTaskStatsRow
		wantCount float64
		wantLabel string
	}{
		{"none", nil, 0, "No PBS task failed in the last 24h"},
		{"one task", []db.GetPBSFailedTaskStatsRow{row(a, 1, now)}, 1,
			"1 PBS task failed on pbs01 in the last 24h: verify — TASK ERROR: datastore is offline"},
		{"two servers name the latest", []db.GetPBSFailedTaskStatsRow{row(a, 2, now.Add(-time.Hour)), row(b, 1, now)}, 3,
			"3 PBS tasks failed on 2 servers, the latest on pbs02 in the last 24h: verify — TASK ERROR: datastore is offline"},
	} {
		count, label := pbsTaskFailureVerdict(tt.rows, servers, 24*time.Hour)
		if count != tt.wantCount || label != tt.wantLabel {
			t.Errorf("%s: got %v %q, want %v %q", tt.name, count, label, tt.wantCount, tt.wantLabel)
		}
	}
}
