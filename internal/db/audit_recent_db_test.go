package db

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

var (
	feedTestUser     = uuid.MustParse("5c09f000-0000-4000-8000-000000000001")
	feedTestClusterA = uuid.MustParse("5c09f000-0000-4000-8000-00000000000a")
	feedTestClusterB = uuid.MustParse("5c09f000-0000-4000-8000-00000000000b")
)

const (
	feedTestResourceType = "recent-feed-test"
	feedTestFiller       = "filler"
)

// TestRecentFeed_KeepsLongTasks protects the activity drawer: a task's entry is
// written when it starts, so a long one must survive 50 newer entries, and only
// for callers scoped to its cluster; a routine entry takes no place and is not
// shown, even for a running task, until ShowFailedRoutineTask. Not parallel: it
// seeds the shared database. Skipped unless NEXARA_TEST_DB_URL names a throwaway one.
func TestRecentFeed_KeepsLongTasks(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()

	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)

	purge := func() {
		pctx, pcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer pcancel()
		clusters := []uuid.UUID{feedTestClusterA, feedTestClusterB}
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_type = $1`, feedTestResourceType)
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = ANY($1)`, clusters)
		_, _ = pool.Exec(pctx, `DELETE FROM removed_clusters WHERE id = ANY($1)`, clusters)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, feedTestUser)
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open (see TestAuditScope_NullClusterRowsAreGlobal).

	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, password_hash, display_name)
		 VALUES ($1, 'recent-feed-test@example.invalid', 'x', 'Recent Feed Test')`, feedTestUser); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	for _, c := range []uuid.UUID{feedTestClusterA, feedTestClusterB} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
			 VALUES ($1, $2, 'https://cluster.invalid:8006', 'test@pam!t', 'x')`,
			c, "recent-feed-test-"+c.String()); err != nil {
			t.Fatalf("seed cluster: %v", err)
		}
	}

	const offlineNode = "offline-node"
	if _, err := pool.Exec(ctx,
		`INSERT INTO nodes (cluster_id, name, status) VALUES ($1, $2, 'offline')`,
		feedTestClusterA, offlineNode); err != nil {
		t.Fatalf("seed node: %v", err)
	}

	now := time.Now()
	for _, task := range []struct {
		key         string
		cluster     uuid.UUID
		status      string
		startedAgo  time.Duration
		finishedAgo time.Duration // Zero means it has not finished.
		node        string
	}{
		{"running", feedTestClusterA, "running", 2 * time.Hour, 0, ""},
		{"running-other-cluster", feedTestClusterB, "running", 2 * time.Hour, 0, ""},
		{"finished-recently", feedTestClusterA, "failed", 3 * time.Hour, 10 * time.Minute, ""},
		{"finished-recently-on-offline-node", feedTestClusterA, "failed", 3 * time.Hour, 10 * time.Minute, offlineNode},
		{"finished-long-ago", feedTestClusterA, "completed", 3 * time.Hour, 2 * time.Hour, ""},
		{"left-running-by-a-kill", feedTestClusterA, "running", 8 * 24 * time.Hour, 0, ""},
		{"running-on-offline-node", feedTestClusterA, "running", 2 * time.Hour, 0, offlineNode},
	} {
		started := now.Add(-task.startedAgo)
		var finished *time.Time
		if task.finishedAgo != 0 {
			at := now.Add(-task.finishedAgo)
			finished = &at
		}
		upid := "UPID:recent-feed-test:" + task.key
		if _, err := pool.Exec(ctx,
			`INSERT INTO task_history (cluster_id, user_id, upid, status, started_at, finished_at, node)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			task.cluster, feedTestUser, upid, task.status, started, finished, task.node); err != nil {
			t.Fatalf("seed task %s: %v", task.key, err)
		}
		details, err := json.Marshal(map[string]string{"upid": upid})
		if err != nil {
			t.Fatalf("marshal details: %v", err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action, details, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			task.cluster, feedTestUser, feedTestResourceType, task.key, task.key, details, started); err != nil {
			t.Fatalf("seed entry %s: %v", task.key, err)
		}
	}

	// 50 newer entries push every task above out of the newest 50.
	if _, err := pool.Exec(ctx,
		`INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action)
		 SELECT $1::uuid, $2::uuid, $3, $4, $4 FROM generate_series(1, 50)`,
		feedTestClusterA, feedTestUser, feedTestResourceType, feedTestFiller); err != nil {
		t.Fatalf("seed newer entries: %v", err)
	}

	// A task whose row the retention sweep archived: its entry, among the
	// newest, reads the archive's outcome rather than none.
	const archivedUPID = "UPID:recent-feed-test:archived"
	if _, err := pool.Exec(ctx,
		`INSERT INTO task_history_archive (upid, cluster_id, vmid, user_id, status, exit_status, started_at, finished_at)
		 VALUES ($1, $2, 101, $3, 'failed', 'command failed', $4, $4)`,
		archivedUPID, feedTestClusterA, feedTestUser, now.Add(-9*24*time.Hour)); err != nil {
		t.Fatalf("seed archived task: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action, details)
		 VALUES ($1, $2, $3, 'archived', 'archived', $4)`,
		feedTestClusterA, feedTestUser, feedTestResourceType, `{"upid":"`+archivedUPID+`","status":"RUNNING"}`); err != nil {
		t.Fatalf("seed archived entry: %v", err)
	}

	// 50 routine entries, newest of all (an hourly LDAP sync): left out before the
	// LIMIT, or they would show and push "archived", which only that arm finds, out.
	if _, err := pool.Exec(ctx,
		`INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action, routine)
		 SELECT $1::uuid, $2::uuid, $3, 'routine', 'routine', true FROM generate_series(1, 50)`,
		feedTestClusterA, feedTestUser, feedTestResourceType); err != nil {
		t.Fatalf("seed routine entries: %v", err)
	}

	queries := gen.New(pool)

	// A package-list refresh filed routine by the sourced insert, its task still
	// running: older than the 50 newest, so only the task arm could bring it in.
	const refreshUPID = "UPID:recent-feed-test:refresh"
	if _, err := pool.Exec(ctx,
		`INSERT INTO task_history (cluster_id, user_id, upid, status, started_at)
		 VALUES ($1, $2, $3, 'running', $4)`,
		feedTestClusterA, feedTestUser, refreshUPID, now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("seed refresh task: %v", err)
	}
	if err := queries.InsertAuditLogWithSource(ctx, gen.InsertAuditLogWithSourceParams{
		ClusterID:    pgtype.UUID{Bytes: feedTestClusterA, Valid: true},
		UserID:       pgtype.UUID{Bytes: feedTestUser, Valid: true},
		ResourceType: feedTestResourceType, ResourceID: "refresh", Action: "refresh",
		Details: []byte(`{"upid":"` + refreshUPID + `"}`), Source: "proxmox",
		CreatedAt: now.Add(-2 * time.Hour), Routine: true,
	}); err != nil {
		t.Fatalf("seed refresh entry: %v", err)
	}

	for _, tt := range []struct {
		name  string
		scope []uuid.UUID
		want  []string
	}{
		{"global caller", nil, []string{"archived", "finished-recently", "finished-recently-on-offline-node", "running", "running-other-cluster"}},
		{"caller scoped to the cluster", []uuid.UUID{feedTestClusterA}, []string{"archived", "finished-recently", "finished-recently-on-offline-node", "running"}},
		{"caller with no grants", []uuid.UUID{}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rows, err := queries.ListRecentAuditLogEnriched(ctx, tt.scope)
			if err != nil {
				t.Fatalf("ListRecentAuditLogEnriched: %v", err)
			}
			var got []string
			for _, r := range rows {
				if r.ResourceType != feedTestResourceType || r.Action == feedTestFiller {
					continue
				}
				got = append(got, r.Action)
				if r.Action == "running" && r.TaskStatus != "running" {
					t.Errorf("task_status = %q, want running: the row lost its task", r.TaskStatus)
				}
				if r.Action == "archived" && r.TaskStatus != "failed" {
					t.Errorf("archived task_status = %q, want failed from the archive", r.TaskStatus)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("feed holds %v, want %v", got, tt.want)
			}
		})
	}

	// The refresh failed: its entry is shown.
	if err := queries.ShowFailedRoutineTask(ctx, gen.ShowFailedRoutineTaskParams{ClusterID: feedTestClusterA, Upid: refreshUPID}); err != nil {
		t.Fatalf("ShowFailedRoutineTask: %v", err)
	}
	rows, err := queries.ListRecentAuditLogEnriched(ctx, nil)
	if err != nil {
		t.Fatalf("ListRecentAuditLogEnriched: %v", err)
	}
	if !slices.ContainsFunc(rows, func(r gen.ListRecentAuditLogEnrichedRow) bool {
		return r.ResourceType == feedTestResourceType && r.Action == "refresh"
	}) {
		t.Error("a failed refresh is not in the feed")
	}
	if slices.ContainsFunc(rows, func(r gen.ListRecentAuditLogEnrichedRow) bool {
		return r.ResourceType == feedTestResourceType && r.Action == "routine"
	}) {
		t.Error("showing the failed refresh showed other routine entries too")
	}

	// A filing names its task as recorded_upid: the feed reads that row's source,
	// which the collector took over here, so the entry stops reading "Filed by";
	// and the archive's, once the retention sweep has moved the row there.
	for _, filed := range []struct{ key, table string }{
		{"filed-live", "task_history"},
		{"filed-archived", "task_history_archive"},
	} {
		upid := "UPID:recent-feed-test:" + filed.key
		if _, err := pool.Exec(ctx,
			`INSERT INTO `+filed.table+` (cluster_id, user_id, upid, vmid, status, started_at, finished_at, source)
			 VALUES ($1, $2, $3, 101, 'completed', $4, $4, 'proxmox')`,
			feedTestClusterA, feedTestUser, upid, now); err != nil {
			t.Fatalf("seed %s task: %v", filed.key, err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action, details)
			 VALUES ($1, $2, $3, $4, 'task_recorded', $5)`,
			feedTestClusterA, feedTestUser, feedTestResourceType, filed.key, `{"recorded_upid":"`+upid+`"}`); err != nil {
			t.Fatalf("seed %s entry: %v", filed.key, err)
		}
	}
	if rows, err = queries.ListRecentAuditLogEnriched(ctx, nil); err != nil {
		t.Fatalf("ListRecentAuditLogEnriched: %v", err)
	}
	for _, key := range []string{"filed-live", "filed-archived"} {
		i := slices.IndexFunc(rows, func(r gen.ListRecentAuditLogEnrichedRow) bool {
			return r.ResourceType == feedTestResourceType && r.ResourceID == key
		})
		if i < 0 {
			t.Fatalf("the filing %s is not in the feed", key)
		}
		if got := rows[i].RecordedTaskSource; got != "proxmox" {
			t.Errorf("%s: recorded_task_source = %q, want proxmox, the source of the row that took the filing over", key, got)
		}
	}
}
