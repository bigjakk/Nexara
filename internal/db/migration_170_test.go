package db

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

var (
	m170Server  = uuid.MustParse("17a00000-0000-4000-8000-000000000001")
	m170Cluster = uuid.MustParse("17a00000-0000-4000-8000-000000000002")

	m170ClusterB   = uuid.MustParse("17a00000-0000-4000-8000-000000000003")
	m170Standalone = uuid.MustParse("17a00000-0000-4000-8000-000000000004")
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

// TestPBSTasks_ScopeFeedAndFailureStats: a PBS task is read by the cluster its server is attached
// to (a standalone server's only by the global scope), the Activity feed shows its entry running and
// then settled, and the alert's count leaves out the outcomes that are not failures. Not parallel:
// shared schema. Skipped without NEXARA_TEST_DB_URL.
func TestPBSTasks_ScopeFeedAndFailureStats(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)

	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_type = 'pbs_server' AND resource_id IN ($1, $2)`,
			m170Server.String(), m170Standalone.String())
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_type = 'm170-filler'`)
		_, _ = pool.Exec(pctx, `DELETE FROM task_history WHERE upid LIKE 'UPID:%:m170s%'`)
		_, _ = pool.Exec(pctx, `DELETE FROM pbs_servers WHERE id IN ($1, $2)`, m170Server, m170Standalone)
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id IN ($1, $2)`, m170Cluster, m170ClusterB)
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open (see setupMigration).
	exec := func(what, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	for i, id := range []uuid.UUID{m170Cluster, m170ClusterB} {
		exec("cluster", `INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
			VALUES ($1, $2, 'https://192.0.2.10:8006', 'tok', 'enc')`, id, "cluster0"+string(rune('1'+i)))
	}
	exec("attached server", `INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted, cluster_id)
		VALUES ($1, 'pbs01', 'https://192.0.2.20:8007', 'tok', 'enc', $2)`, m170Server, m170Cluster)
	exec("standalone server", `INSERT INTO pbs_servers (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'pbs02', 'https://192.0.2.21:8007', 'tok', 'enc')`, m170Standalone)

	q := gen.New(pool)
	upid := func(tail string) string {
		return "UPID:pbs-01:00000001:00000001:00000001:m170s" + tail + ":x:root@pam:"
	}
	attached := pgtype.UUID{Bytes: m170Server, Valid: true}
	standalone := pgtype.UUID{Bytes: m170Standalone, Valid: true}
	for _, in := range []struct {
		server pgtype.UUID
		tail   string
	}{{attached, "att"}, {standalone, "sta"}} {
		if err := q.InsertPBSTaskHistory(ctx, gen.InsertPBSTaskHistoryParams{PbsServerID: in.server, UserID: systemUserID,
			Upid: upid(in.tail), Node: "pbs-01", TaskType: "verify"}); err != nil {
			t.Fatalf("InsertPBSTaskHistory %s: %v", in.tail, err)
		}
	}

	// List and Count under each scope: nil is global, and a standalone server's task is in no cluster's.
	listed := func(scope []uuid.UUID) (tails []string, count int64) {
		t.Helper()
		rows, err := q.ListTaskHistoryFiltered(ctx, gen.ListTaskHistoryFilteredParams{
			Limit: 500, SortBy: "started", SortDir: "desc", AccessibleClusterIds: scope})
		if err != nil {
			t.Fatalf("ListTaskHistoryFiltered: %v", err)
		}
		for _, r := range rows {
			switch r.Upid {
			case upid("att"):
				tails = append(tails, "att")
			case upid("sta"):
				tails = append(tails, "sta")
			}
		}
		count, err = q.CountTaskHistoryFiltered(ctx, gen.CountTaskHistoryFilteredParams{AccessibleClusterIds: scope})
		if err != nil {
			t.Fatalf("CountTaskHistoryFiltered: %v", err)
		}
		return tails, count
	}
	for _, tt := range []struct {
		name      string
		scope     []uuid.UUID
		want      []string
		wantCount int64 // -1: the scope is global, which counts every row of the table
	}{
		{"global", nil, []string{"att", "sta"}, -1},
		{"the attached cluster", []uuid.UUID{m170Cluster}, []string{"att"}, 1},
		{"another cluster", []uuid.UUID{m170ClusterB}, nil, 0},
	} {
		tails, count := listed(tt.scope)
		slices.Sort(tails)
		if !slices.Equal(tails, tt.want) {
			t.Errorf("%s: list shows %v, want %v", tt.name, tails, tt.want)
		}
		if tt.wantCount >= 0 && count != tt.wantCount {
			t.Errorf("%s: count = %d, want %d", tt.name, count, tt.wantCount)
		}
		if tt.wantCount < 0 && count < 2 {
			t.Errorf("%s: count = %d, want at least the two PBS rows", tt.name, count)
		}
	}
	// A status filter: Failed leaves out a task whose outcome is unknown, Unknown has only those.
	exec("unknown", `UPDATE task_history SET status = 'failed', exit_status = 'unknown' WHERE upid = $1`, upid("sta"))
	for status, want := range map[string]int64{"failed": 0, "unknown": 1} {
		n, err := q.CountTaskHistoryFiltered(ctx, gen.CountTaskHistoryFilteredParams{
			Status: pgtype.Text{String: status, Valid: true}, AccessibleClusterIds: nil,
			ClusterID: pgtype.UUID{}})
		if err != nil {
			t.Fatal(err)
		}
		var others int64
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM task_history WHERE upid NOT LIKE 'UPID:%:m170s%'
			AND status = 'failed' AND (btrim(exit_status) IN ('unknown', 'outcome unknown, check the server')) = ($1 = 'unknown')`,
			status).Scan(&others); err != nil {
			t.Fatal(err)
		}
		if n-others != want {
			t.Errorf("status %q: %d of this test's rows, want %d", status, n-others, want)
		}
	}
	exec("restore", `UPDATE task_history SET status = 'running', exit_status = '' WHERE upid = $1`, upid("sta"))

	// The feed: the entry of a PBS task shows running, then settled once reconciled.
	for _, srv := range []uuid.UUID{m170Server, m170Standalone} {
		tail, cluster := "att", pgtype.UUID{Bytes: m170Cluster, Valid: true}
		if srv == m170Standalone {
			tail, cluster = "sta", pgtype.UUID{}
		}
		exec("audit", `INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action, details)
			VALUES ($1, $2, 'pbs_server', $3, 'verify_triggered', jsonb_build_object('pbs_upid', $4::text))`,
			cluster, systemUserID, srv.String(), upid(tail))
	}
	// 50 newer entries in the attached cluster leave both out of the newest 50: only the feed's PBS arm finds them.
	exec("newer entries", `INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action)
		SELECT $1::uuid, $2::uuid, 'm170-filler', 'filler', 'filler' FROM generate_series(1, 50)`, m170Cluster, systemUserID)
	feed := func(scope []uuid.UUID) map[string]string {
		t.Helper()
		rows, err := q.ListRecentAuditLogEnriched(ctx, scope)
		if err != nil {
			t.Fatalf("ListRecentAuditLogEnriched: %v", err)
		}
		got := map[string]string{}
		for _, r := range rows {
			if r.ResourceType == "pbs_server" && (r.ResourceID == m170Server.String() || r.ResourceID == m170Standalone.String()) {
				got[r.ResourceID] = r.TaskStatus
			}
		}
		return got
	}
	if got := feed(nil); got[m170Server.String()] != "running" || got[m170Standalone.String()] != "running" {
		t.Errorf("global feed = %v, want both entries running", got)
	}
	if got := feed([]uuid.UUID{m170Cluster}); len(got) != 1 || got[m170Server.String()] != "running" {
		t.Errorf("the attached cluster's feed = %v, want its server's entry only", got)
	}
	if got := feed([]uuid.UUID{m170ClusterB}); len(got) != 0 {
		t.Errorf("another cluster's feed = %v, want nothing", got)
	}
	if n, err := q.ReconcileTaskHistory(ctx, gen.ReconcileTaskHistoryParams{Upid: upid("att"), Status: "completed",
		ExitStatus: "OK", FinishedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil || n != 1 {
		t.Fatalf("reconcile: %d rows, %v", n, err)
	}
	if got := feed(nil); got[m170Server.String()] != "completed" {
		t.Errorf("after the reconcile the entry reads %q, want completed", got[m170Server.String()])
	}
	// A cluster that no longer exists is not a scope's: its entry leaves a scoped feed, as arm 1 does.
	exec("remove cluster", `DELETE FROM clusters WHERE id = $1`, m170Cluster)
	if got := feed([]uuid.UUID{m170Cluster}); len(got) != 0 {
		t.Errorf("a removed cluster's scoped feed = %v, want nothing", got)
	}

	// The alert's count: only a task that failed counts.
	exec("restore cluster", `INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'tok', 'enc')`, m170Cluster)
	for i, exit := range []string{"unknown", "outcome unknown, check the server", "vanished", "TASK ERROR: datastore is offline"} {
		u := upid("f" + string(rune('a'+i)))
		if err := q.InsertPBSTaskHistory(ctx, gen.InsertPBSTaskHistoryParams{PbsServerID: attached, UserID: systemUserID,
			Upid: u, Node: "pbs-01", TaskType: "verify"}); err != nil {
			t.Fatal(err)
		}
		if n, err := q.ReconcileTaskHistory(ctx, gen.ReconcileTaskHistoryParams{Upid: u, Status: "failed", ExitStatus: exit,
			FinishedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil || n != 1 {
			t.Fatalf("settle %q: %d rows, %v", exit, n, err)
		}
	}
	stats, err := q.GetPBSFailedTaskStats(ctx, gen.GetPBSFailedTaskStatsParams{PbsServerIds: []uuid.UUID{m170Server},
		ExcludedExits: []string{"vanished", "unknown", "outcome unknown, check the server"}, Since: time.Now().Add(-time.Hour)})
	if err != nil || len(stats) != 1 || stats[0].FailedCount != 1 || stats[0].LatestExit != "TASK ERROR: datastore is offline" {
		t.Errorf("failure stats = %+v (%v), want one failure, the offline datastore", stats, err)
	}
}
