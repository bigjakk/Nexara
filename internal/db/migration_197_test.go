package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/auth"
	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestMigration197_DeletedUsersLeaveTheirRecords: deleting an account that made a report schedule used
// to be refused. Now the schedule stays without its user and can still record a run, down hands it to
// the system account, and no table added later may refuse the delete again. Not parallel: shared schema.
// Skipped without NEXARA_TEST_DB_URL.
func TestMigration197_DeletedUsersLeaveTheirRecords(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool, m, q := env.Ctx, env.Pool, env.Migrate, gen.New(env.Pool)
	migrateUp(t, m)
	before, version, _ := migrationByName(t, "deleted_users_leave_records")

	user := uuid.MustParse("19700000-0000-4000-8000-000000000001")
	cluster := uuid.MustParse("19700000-0000-4000-8000-0000000000c1")
	schedule := uuid.MustParse("19700000-0000-4000-8000-0000000000a1")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM report_runs WHERE cluster_id = $1`, cluster)
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cluster) // its schedule goes with it
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, user)
		_, _ = pool.Exec(pctx, `DELETE FROM removed_users WHERE id = $1`, user)
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open (see setupMigration).
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
	}
	heldBy := func(want pgtype.UUID, when string) {
		t.Helper()
		var createdBy, runAs pgtype.UUID
		if err := pool.QueryRow(ctx, `SELECT created_by, run_as FROM report_schedules WHERE id = $1`, schedule).Scan(&createdBy, &runAs); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if createdBy != want || runAs != want {
			t.Errorf("%s: created_by %v and run_as %v, want %v", when, createdBy, runAs, want)
		}
	}

	if err := m.Migrate(before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	defer func() { migrateUp(t, m) }()
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'migration-197@example.com', 'x')`, user)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'migration-197-test', 'https://invalid.local', 'tok', 'enc')`, cluster)
	exec(`INSERT INTO report_schedules (id, name, report_type, cluster_id, schedule, created_by, run_as)
	      VALUES ($1, 'weekly', 'patch_status', $2, '0 6 * * 1', $3, $3)`, schedule, cluster, user)
	if _, err := q.DeleteUser(ctx, user); err == nil {
		t.Fatal("below the migration the delete went through: the test seeds nothing that blocks it")
	}

	if err := m.Migrate(version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
	heldBy(pgtype.UUID{Bytes: user, Valid: true}, "after up")
	if n, err := q.DeleteUser(ctx, user); err != nil || n != 1 {
		t.Fatalf("DeleteUser = %d, %v, want 1", n, err)
	}
	heldBy(pgtype.UUID{}, "after the delete")
	if _, err := q.InsertReportRun(ctx, gen.InsertReportRunParams{ReportType: "patch_status", ClusterID: cluster, Status: "running",
		TimeRangeHours: 24, Parameters: []byte(`{}`)}); err != nil {
		t.Errorf("a run of a schedule without its creator: %v", err)
	}

	var refusing []string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(array_agg(conrelid::regclass || '.' || conname), '{}') FROM pg_constraint
		WHERE contype = 'f' AND confrelid = 'users'::regclass AND confdeltype IN ('a', 'r')`).Scan(&refusing); err != nil {
		t.Fatal(err)
	}
	if len(refusing) > 0 {
		t.Errorf("%v refuse the delete of a user they name: give them ON DELETE SET NULL or CASCADE", refusing)
	}

	if err := m.Migrate(before); err != nil {
		t.Fatalf("down to %d: %v", before, err)
	}
	heldBy(pgtype.UUID{Bytes: auth.SystemUserID, Valid: true}, "after down")
}
