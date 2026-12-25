package db

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// What the support bundle reads of a real schema: the tasks the Tasks page calls Failed, by
// when they ended, each with its cluster's or PBS server's name; and the versions.
// Not parallel: it writes to the shared schema. Skipped without NEXARA_TEST_DB_URL.
func TestSupportBundleQueries(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)

	cluster, pbs := uuid.MustParse("5b0d0000-0000-4000-8000-000000000001"), uuid.MustParse("5b0d0000-0000-4000-8000-000000000002")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cluster)
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = $1`, pbs)
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open (see setupMigration).
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted) VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 't', 'e')`, cluster)
	exec(`INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted) VALUES ($1, 'pbs01', 'https://192.0.2.7:8007', 't', 'e')`, pbs)
	now := time.Now()
	task := func(name, column string, where uuid.UUID, status, exit string, started, ended time.Duration) {
		exec(`INSERT INTO task_history (`+column+`, user_id, upid, description, status, exit_status, node, task_type, started_at, finished_at)
			VALUES ($1, $2, $3, '', $4, $5, 'pve-01', 'vzdump', $6, $7)`,
			where, systemUserID, "UPID:"+name, status, exit, now.Add(-started), now.Add(-ended))
	}
	task("recent", "cluster_id", cluster, "failed", "boom", 10*time.Minute, 5*time.Minute)
	task("ran-for-hours", "cluster_id", cluster, "failed", "boom", 9*time.Hour, 20*time.Minute)
	task("on-pbs", "pbs_server_id", pbs, "failed", "boom", time.Hour, 30*time.Minute)
	task("too-old", "cluster_id", cluster, "failed", "boom", 9*time.Hour, 8*time.Hour)
	task("went-well", "cluster_id", cluster, "completed", "OK", 10*time.Minute, 5*time.Minute)
	task("outcome-unknown", "cluster_id", cluster, "failed", "unknown", 10*time.Minute, 5*time.Minute)

	rows, err := gen.New(pool).ListFailedTasksSince(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(rows))
	for i, r := range rows {
		got[i] = strings.TrimPrefix(r.Upid, "UPID:") + "@" + r.Location
	}
	if want := "recent@cluster01 ran-for-hours@cluster01 on-pbs@pbs01"; strings.Join(got, " ") != want {
		t.Errorf("failed tasks = %v, want %s", got, want)
	}

	latest, err := LatestMigrationVersion()
	if err != nil {
		t.Fatal(err)
	}
	v, err := ReadVersions(ctx, pool)
	if err != nil || v.Postgres == "" || v.TimescaleDB == "" || uint64(v.Schema) != latest || v.SchemaDirty {
		t.Errorf("versions = %+v, %v, want the server's, TimescaleDB's and schema %d", v, err, latest)
	}
}
