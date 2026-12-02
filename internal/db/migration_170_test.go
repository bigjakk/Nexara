package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

var (
	m170Server  = uuid.MustParse("17a00000-0000-4000-8000-000000000001")
	m170Cluster = uuid.MustParse("17a00000-0000-4000-8000-000000000002")
)

// TestMigration170_PBSTasksShareTaskHistory: a PBS task's row has a server and no cluster, a
// cluster row is unchanged, and exactly one of the two is allowed. The queries it adds read only
// that server's running rows, and the health grouping skips them. Down deletes the PBS rows and
// restores NOT NULL. Not parallel: shared schema. Skipped without NEXARA_TEST_DB_URL.
func TestMigration170_PBSTasksShareTaskHistory(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool, m := env.Ctx, env.Pool, env.Migrate
	migrateUp(t, m)
	before, version, _ := migrationByName(t, "task_history_pbs")

	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM task_history WHERE upid LIKE 'UPID:%:m170%'`)
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id = $1`, m170Server)
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, m170Cluster)
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open (see setupMigration).
	exec := func(what, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	count := func(where string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM task_history WHERE upid LIKE 'UPID:%:m170%' AND `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	upid := func(tail string) string { return "UPID:pve-01:00000001:00000001:00000001:m170" + tail + ":x:root@pam:" }

	if err := m.Migrate(before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec("cluster", `INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'tok', 'enc')`, m170Cluster)
	exec("old row", `INSERT INTO task_history (cluster_id, user_id, upid) VALUES ($1, $2, $3)`,
		m170Cluster, systemUserID, upid("old"))
	if err := m.Migrate(version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
	if got := count(`cluster_id IS NOT NULL AND pbs_server_id IS NULL`); got != 1 {
		t.Fatalf("the existing row reads %d cluster rows, want it unchanged", got)
	}

	exec("server", `INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'pbs01', 'https://192.0.2.20:8007', 'tok', 'enc')`, m170Server)
	q := gen.New(pool)
	server := pgtype.UUID{Bytes: m170Server, Valid: true}
	for _, tail := range []string{"a", "b"} {
		if err := q.InsertPBSTaskHistory(ctx, gen.InsertPBSTaskHistoryParams{PbsServerID: server, UserID: systemUserID,
			Upid: upid(tail), Node: "pbs-01", TaskType: "garbage_collection"}); err != nil {
			t.Fatalf("InsertPBSTaskHistory %s: %v", tail, err)
		}
	}
	// ON CONFLICT: a second insert of one UPID writes nothing and does not fail.
	if err := q.InsertPBSTaskHistory(ctx, gen.InsertPBSTaskHistoryParams{PbsServerID: server, UserID: systemUserID,
		Upid: upid("a")}); err != nil {
		t.Fatalf("a repeated UPID: %v", err)
	}
	exec("finish b", `UPDATE task_history SET status = 'failed', exit_status = 'boom' WHERE upid = $1`, upid("b"))
	if got := count(`pbs_server_id IS NOT NULL AND cluster_id IS NULL`); got != 2 {
		t.Fatalf("%d PBS rows, want 2", got)
	}

	running, err := q.ListRunningPBSTaskHistory(ctx, gen.ListRunningPBSTaskHistoryParams{PbsServerID: server, RowLimit: 50})
	if err != nil || len(running) != 1 || running[0].Upid != upid("a") || running[0].ClusterID != uuid.Nil {
		t.Fatalf("running PBS rows = %v (%v), want only a, with the zero cluster", running, err)
	}

	// The failed PBS row must not reach the health page's per-cluster grouping.
	exec("fail old", `UPDATE task_history SET status = 'failed' WHERE upid = $1`, upid("old"))
	failed, err := q.ListRecentFailedTasksByType(ctx)
	if err != nil {
		t.Fatalf("ListRecentFailedTasksByType: %v", err)
	}
	for _, f := range failed {
		if f.ClusterID == uuid.Nil {
			t.Errorf("a PBS task grouped under the zero cluster: %+v", f)
		}
	}

	for what, sql := range map[string]string{
		"neither": `INSERT INTO task_history (user_id, upid) VALUES ($1, $2)`,
		"both":    `INSERT INTO task_history (cluster_id, pbs_server_id, user_id, upid) VALUES ('` + m170Cluster.String() + `', '` + m170Server.String() + `', $1, $2)`,
	} {
		if _, err := pool.Exec(ctx, sql, systemUserID, upid("bad")); err == nil {
			t.Errorf("a row with %s of cluster and server was accepted", what)
		}
	}

	if err := m.Migrate(before); err != nil {
		t.Fatalf("down to %d: %v", before, err)
	}
	if got := count(`true`); got != 1 {
		t.Errorf("after the down step %d rows remain, want the cluster row only", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO task_history (user_id, upid) VALUES ($1, $2)`, systemUserID, upid("nil")); err == nil {
		t.Error("after the down step cluster_id accepts NULL")
	}
	migrateUp(t, m)
}
