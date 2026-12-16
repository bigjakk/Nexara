package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// The portal's usage reads against real rows: per-guest handover bound, newest first, the
// 12-row cap, the history buckets, and the running power-task count. Skipped without NEXARA_TEST_DB_URL.
func TestPortalUsageQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	clusterID := uuid.MustParse("17800000-0000-4000-8000-0000000000c1")
	nodeID := uuid.MustParse("17800000-0000-4000-8000-0000000000d1")
	userID := uuid.MustParse("17800000-0000-4000-8000-000000000001")
	guestA := uuid.MustParse("17800000-0000-4000-8000-0000000000a1")
	guestB := uuid.MustParse("17800000-0000-4000-8000-0000000000a2")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM vm_metrics WHERE vm_id = ANY($1)`, []uuid.UUID{guestA, guestB})
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, clusterID)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, userID)
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-usage@example.com', '')`, userID)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'user@pam!test', 'x')`, clusterID)
	exec(`INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $2, 'pve-01')`, nodeID, clusterID)
	for i, id := range []uuid.UUID{guestA, guestB} {
		exec(`INSERT INTO vms (id, cluster_id, node_id, vmid, type) VALUES ($1, $2, $3, $4, 'qemu')`, id, clusterID, nodeID, 9201+i)
	}

	now := time.Now().UTC().Truncate(time.Second)
	// Guest A: 20 samples, 10 s apart, the newest 10 s ago. Guest B: the same, but handed over 55 s ago.
	for i := range 20 {
		at := now.Add(-time.Duration(10*(i+1)) * time.Second)
		for _, id := range []uuid.UUID{guestA, guestB} {
			exec(`INSERT INTO vm_metrics (time, vm_id, cpu_usage, disk_read, disk_unreported) VALUES ($1, $2, 0.5, $3, $4)`,
				at, id, 1000-i, i == 0)
		}
	}
	since := now.Add(-5 * time.Minute)
	rows, err := q.ListPortalVMLatestSamples(ctx, gen.ListPortalVMLatestSamplesParams{
		VmIds: []uuid.UUID{guestA, guestB}, Since: since, NotBefore: []time.Time{since, now.Add(-55 * time.Second)},
	})
	if err != nil {
		t.Fatal(err)
	}
	count := map[uuid.UUID]int{}
	for _, r := range rows {
		count[r.VmID]++
	}
	if count[guestA] != 12 || count[guestB] != 5 {
		t.Errorf("rows per guest = %v, want 12 for the capped one and 5 inside the handover", count)
	}
	if len(rows) == 0 || rows[0].VmID != guestA || !rows[0].SampleTime.Equal(now.Add(-10*time.Second)) || !rows[0].DiskUnreported {
		t.Errorf("first row = %+v, want guest A's newest sample, flagged", rows[0])
	}

	hist, err := q.GetPortalVMHistory(ctx, gen.GetPortalVMHistoryParams{VmID: guestB, Since: now.Add(-time.Hour), NotBefore: now.Add(-55 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) == 0 || len(hist) > 3 || hist[0].BucketTime.Before(now.Add(-85*time.Second)) {
		t.Errorf("history = %+v, want a few 30 s buckets none older than the handover's bucket, newest first", hist)
	}

	upid := "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:qmstart:9201:root@pam:"
	exec(`INSERT INTO task_history (cluster_id, user_id, upid, status, node, task_type, vmid) VALUES ($1, $2, $3, 'running', 'pve-01', 'qmstart', 9201)`,
		clusterID, userID, upid)
	running := func(vmid int32) int64 {
		n, err := q.CountRunningGuestPowerTasks(ctx, gen.CountRunningGuestPowerTasksParams{
			ClusterID: clusterID, Vmid: pgtype.Int4{Int32: vmid, Valid: true}, Since: now.Add(-5 * time.Minute),
			TaskTypes: []string{"qmstart", "qmstop"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if running(9201) != 1 || running(9202) != 0 {
		t.Errorf("running power tasks = %d for the guest and %d for another, want 1 and 0", running(9201), running(9202))
	}
}
