package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Deleting an account used to leave its audit entries unnamed and to delete the tasks it had
// started. The migration keeps both under its id, and its name in removed_users. Of the accounts
// deleted before, it names again only what they alone can have written: an entry about them that
// somebody else made must not name them as its maker.
func TestMigrationAuditRemovedUsers_EntriesAndTasksOutliveTheirAccount(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool, m := env.Ctx, env.Pool, env.Migrate
	before, version, _ := migrationByName(t, "audit_log_removed_users")

	id := func(n int) uuid.UUID { return uuid.MustParse(fmt.Sprintf("19400000-0000-4000-8000-%012d", n)) }
	earlier, later, cluster := id(1), id(2), id(3)
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, sql := range []string{
			`DELETE FROM audit_log WHERE id::text LIKE '19400000-%'`,
			`DELETE FROM task_history WHERE upid LIKE 'UPID:pve-01:%:194@pam:'`,
			`DELETE FROM task_history_archive WHERE upid LIKE 'UPID:pve-01:%:194@pam:'`,
			`DELETE FROM users WHERE id::text LIKE '19400000-%'`,
			`DELETE FROM removed_users WHERE id::text LIKE '19400000-%'`, // absent below the migration
			`DELETE FROM clusters WHERE id::text LIKE '19400000-%'`,
			`DELETE FROM removed_clusters WHERE id::text LIKE '19400000-%'`,
		} {
			_, _ = pool.Exec(pctx, sql)
		}
	}
	purge()
	defer purge()
	defer func() {
		if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			t.Errorf("restore to head: %v", err)
		}
	}()
	to := func(v uint) {
		t.Helper()
		if err := m.Migrate(v); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			t.Fatalf("migrate to %d: %v", v, err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	addUser := func(user uuid.UUID, name string) {
		exec(`INSERT INTO users (id, email, password_hash, display_name) VALUES ($1, $2, 'x', $3)`, user, name+"@example.invalid", name)
	}
	entry := func(n int, user any, resource string, about uuid.UUID, action, details string) {
		exec(`INSERT INTO audit_log (id, user_id, resource_type, resource_id, action, details) VALUES ($1, $2, $3, $4, $5, $6)`,
			id(n), user, resource, about.String(), action, details)
	}
	// madeBy is who an entry says made it, "" for nobody.
	madeBy := func(n int) string {
		t.Helper()
		var user pgtype.UUID
		if err := pool.QueryRow(ctx, `SELECT user_id FROM audit_log WHERE id = $1`, id(n)).Scan(&user); err != nil {
			t.Fatalf("read entry %d: %v", n, err)
		}
		if !user.Valid {
			return ""
		}
		return uuid.UUID(user.Bytes).String()
	}
	upid := func(n int) string { return fmt.Sprintf("UPID:pve-01:%08d:00000001:00000001:qmstart:194:194@pam:", n) }
	addTask := func(n int, status string) {
		exec(`INSERT INTO task_history (cluster_id, user_id, upid, description, status, node, task_type, vmid, started_at, finished_at)
			VALUES ($1, $2, $3, 'start', $4, 'pve-01', 'qmstart', 194, now() - interval '2 days', now() - interval '2 days')`, cluster, later, upid(n), status)
	}

	to(before)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted) VALUES ($1, 'cluster01', 'https://cluster.invalid:8006', 't', 'x')`, cluster)
	addUser(earlier, "earlier")
	entry(10, earlier, "auth", earlier, "request_refused", `{}`)
	entry(11, earlier, "vm", id(99), "start", `{}`)
	entry(12, earlier, "auth", earlier, "register", `{}`) // an account's creation, which another account made
	exec(`DELETE FROM users WHERE id = $1`, earlier)
	entry(13, nil, "user", earlier, "user_deleted", `{"email":"earlier@example.invalid"}`)
	if got := madeBy(10); got != "" {
		t.Fatalf("before the migration a deleted account's entry still names %s: the fixture proves nothing", got)
	}

	to(version)
	for n, want := range map[int]string{10: earlier.String(), 11: "", 12: ""} {
		if got := madeBy(n); got != want {
			t.Errorf("after the upgrade entry %d says %q made it, want %q", n, got, want)
		}
	}
	// An invite nobody accepted, as the hourly cleanup deletes it: its address is not kept.
	exec(`INSERT INTO users (id, email, password_hash, display_name) VALUES ($1, 'invited@example.invalid', '', '')`, id(4))
	exec(`DELETE FROM users WHERE id = $1`, id(4))
	addUser(later, "later")
	entry(20, later, "vm", id(99), "start", `{}`)
	addTask(1, "running")
	addTask(2, "completed")
	exec(`DELETE FROM users WHERE id = $1`, later)
	q := db.New(pool)
	rows, err := q.ListAuditLogAdvanced(ctx, db.ListAuditLogAdvancedParams{Limit: 10, UserID: pgtype.UUID{Bytes: later, Valid: true}})
	if err != nil || len(rows) != 1 || rows[0].UserEmail != "later@example.invalid" || rows[0].UserDisplayName != "later" || !rows[0].UserRemoved {
		t.Errorf("a deleted account's entries read %+v (%v), want the one it made, naming it as deleted", rows, err)
	}
	if kept, err := q.ListUserNames(ctx, []uuid.UUID{later, id(4)}); err != nil || len(kept) != 1 || kept[0].ID != later {
		t.Errorf("the names kept are %+v (%v), want the deleted account's and not the unanswered invite's", kept, err)
	}
	names, err := q.ListDistinctAuditUsers(ctx)
	seen := map[uuid.UUID]bool{}
	for _, u := range names {
		seen[u.ID] = u.Removed
	}
	if err != nil || !seen[earlier] || !seen[later] {
		t.Errorf("the accounts to filter by are %v (%v), want both deleted ones, as removed", names, err)
	}
	// The retention sweep copies the account of each task it archives.
	if err := q.DeleteCompletedTasks(ctx, time.Now().Add(-24*time.Hour)); err != nil {
		t.Errorf("archiving a deleted account's task: %v", err)
	}
	var running, archived int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM task_history WHERE upid = $1), (SELECT count(*) FROM task_history_archive WHERE upid = $2 AND user_id = $3)`,
		upid(1), upid(2), later).Scan(&running, &archived); err != nil || running != 1 || archived != 1 {
		t.Errorf("after its account was deleted %d running and %d archived tasks are left (%v), want 1 and 1", running, archived, err)
	}

	to(before)
	if got := madeBy(20); got != "" {
		t.Errorf("after the down an entry of a deleted account says %s made it, want nobody: the key is back", got)
	}
	var keys int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE confrelid = 'users'::regclass AND conname IN ('audit_log_user_id_fkey',
		'task_history_user_id_fkey', 'task_history_archive_user_id_fkey', 'guest_backups_user_id_fkey')`).Scan(&keys); err != nil || keys != 4 {
		t.Errorf("after the down %d of the four foreign keys are back (%v)", keys, err)
	}
}
