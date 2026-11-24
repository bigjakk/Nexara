package db

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

var (
	gbrCluster = uuid.MustParse("9d000000-0000-4000-8000-000000000001")
	gbrUser    = uuid.MustParse("9d000000-0000-4000-8000-000000000002")
)

// TestListGuestBackupRuns locks what counts as a guest's backup run: its own
// vzdump task, live or archived, and its part of a job; never a filed claim, a
// task that vanished, another kind of task, a job's own row, or one older than
// the window. And at most the newest ten a guest, newest first. Skipped
// without NEXARA_TEST_DB_URL.
func TestListGuestBackupRuns(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool

	purge := func() {
		pctx, pcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer pcancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, gbrCluster)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, gbrUser)
	}
	purge()
	defer purge()

	migrateUp(t, env.Migrate)

	if _, err := pool.Exec(ctx,
		`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		 VALUES ($1, 'backup-runs-test', 'https://cluster.invalid:8006', 'test@pam!t', 'x')`, gbrCluster); err != nil {
		t.Fatalf("seed cluster: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name)
		VALUES ($1, 'backup-runs@example.invalid', 'x', 'Backup runs')`, gbrUser); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	day := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }
	upid := func(kind, vmid string, n int) string {
		return fmt.Sprintf("UPID:pve-01:%08X:00ABCDEF:6740A000:%s:%s:root@pam:", n, kind, vmid)
	}
	task := func(table, kind, vmid string, n int, status, exit, source string, finished time.Time) {
		t.Helper()
		var v any
		if vmid != "" {
			v = vmid
		}
		if _, err := pool.Exec(ctx, `INSERT INTO `+table+` (cluster_id, user_id, upid, status, exit_status, node,
			task_type, source, vmid, started_at, finished_at) VALUES ($1, $2, $3, $4, $5, 'pve-01', $6, $7, $8::int, $9, $9)`,
			gbrCluster, gbrUser, upid(kind, vmid, n), status, exit, kind, source, v, finished); err != nil {
			t.Fatalf("seed %s %d: %v", table, n, err)
		}
	}
	part := func(vmid int32, n int, status string, finished time.Time) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO guest_backups (cluster_id, upid, vmid, node, source, status,
			started_at, finished_at, log_start, log_end) VALUES ($1, $2, $3, 'pve-01', 'proxmox', $4, $5, $5, 1, 2)`,
			gbrCluster, upid("vzdump", "", n), vmid, status, finished); err != nil {
			t.Fatalf("seed guest_backups %d: %v", n, err)
		}
	}

	task("task_history", "vzdump", "101", 1, "completed", "OK", "nexara", day(3))
	task("task_history", "vzdump", "101", 2, "failed", "job errors", "proxmox", day(2))
	task("task_history_archive", "vzdump", "101", 3, "completed", "OK", "proxmox", day(4))
	task("task_history", "vzdump", "101", 4, "failed", "", "filed", day(1))
	task("task_history", "vzdump", "101", 5, "failed", "vanished", "proxmox", day(1))
	task("task_history", "qmstart", "101", 6, "failed", "start failed", "proxmox", day(1))
	task("task_history", "vzdump", "", 7, "completed", "OK", "proxmox", day(1))
	task("task_history", "vzdump", "101", 8, "failed", "job errors", "proxmox", day(200))
	part(101, 9, "failed", day(1))
	part(102, 10, "completed", day(1))
	for i := range 12 {
		part(103, 20+i, "completed", day(5+i))
	}

	q := gen.New(pool)
	read := func(vmid pgtype.Int4) map[int32][]string {
		t.Helper()
		rows, err := q.ListGuestBackupRuns(ctx, gen.ListGuestBackupRunsParams{
			ClusterIds: []uuid.UUID{gbrCluster}, Since: now.Add(-100 * 24 * time.Hour), Vmid: vmid})
		if err != nil {
			t.Fatalf("ListGuestBackupRuns: %v", err)
		}
		out := map[int32][]string{}
		for _, r := range rows {
			out[r.Vmid] = append(out[r.Vmid], fmt.Sprintf("%s@%d", r.Status, int(now.Sub(r.FinishedAt).Hours()/24)))
		}
		return out
	}

	all := read(pgtype.Int4{})
	if want := []string{"failed@1", "failed@2", "completed@3", "completed@4"}; !slices.Equal(all[101], want) {
		t.Errorf("VMID 101 runs = %v, want %v", all[101], want)
	}
	if len(all[103]) != 10 || all[103][0] != "completed@5" || all[103][9] != "completed@14" {
		t.Errorf("VMID 103 runs = %v, want its newest ten, newest first", all[103])
	}
	if one := read(pgtype.Int4{Int32: 102, Valid: true}); len(one) != 1 || !slices.Equal(one[102], []string{"completed@1"}) {
		t.Errorf("runs of VMID 102 alone = %v, want its one run", one)
	}
}
