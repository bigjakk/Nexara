package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/handlers"
	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// The snapshot limit under the machine's row lock: the real Reserve, at limit-1 with another request
// holding the lock, waits for its commit, then counts its row and refuses. Also that a
// snapshot's taker is named only while still a member. Skipped without NEXARA_TEST_DB_URL.
func TestPortalSnapshotLimitUnderRowLock(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	owner := uuid.MustParse("17900000-0000-4000-8000-000000000001")
	member := uuid.MustParse("17900000-0000-4000-8000-000000000002")
	clusterID := uuid.MustParse("17900000-0000-4000-8000-0000000000c1")
	machine := uuid.MustParse("17900000-0000-4000-8000-0000000000a1")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, clusterID)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{owner, member})
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-snap-a@example.com', ''), ($2, 'portal-snap-b@example.com', '')`, owner, member)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'portal-snapshots-test', 'https://invalid.local', 'tok', 'enc')`, clusterID)
	exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, guest_first_seen, owner_id, snapshot_limit)
	      VALUES ($1, $2, 101, 'qemu', now(), $3, 2)`, machine, clusterID, owner)
	exec(`INSERT INTO portal_snapshots (machine_id, name, created_by, state) VALUES ($1, 'portal-first', $2, 'present')`, machine, owner)

	// The first request holds the machine's row lock, as Reserve does inside its transaction,
	// until it has inserted; the second goes through the real Reserve and must wait for it.
	tx1, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx1.Rollback(context.WithoutCancel(ctx)) }()
	q1 := gen.New(tx1)
	if _, err := q1.LockPortalMachineForSnapshot(ctx, machine); err != nil {
		t.Fatal(err)
	}
	if n, err := q1.CountPortalSnapshots(ctx, machine); err != nil || n != 1 {
		t.Fatalf("count = %d, %v, want the one row at limit-1", n, err)
	}
	if _, err := q1.InsertPendingPortalSnapshot(ctx, gen.InsertPendingPortalSnapshotParams{MachineID: machine, Name: "portal-second", CreatedBy: owner}); err != nil {
		t.Fatal(err)
	}

	type result struct {
		ok  bool
		err error
	}
	second := make(chan result, 1)
	go func() {
		ok, err := handlers.ReservePortalSnapshot(ctx, pool, q, machine, owner, "portal-third", 2)
		second <- result{ok, err}
	}()
	// Wait until the second request is parked on the row lock; it must not have answered.
	deadline := time.Now().Add(10 * time.Second)
	for waiting := false; !waiting; {
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE wait_event_type = 'Lock' AND query LIKE '%FOR UPDATE%' AND query LIKE '%portal_machines%')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		select {
		case r := <-second:
			t.Fatalf("the second request answered %v, %v before the first committed", r.ok, r.err)
		default:
		}
		if !waiting && time.Now().After(deadline) {
			t.Fatal("the second request never waited on the machine's row lock")
		}
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-second; r.err != nil || r.ok {
		t.Fatalf("the second request = %v, %v, want refused at the limit after counting the first's row", r.ok, r.err)
	}

	// A taker is named only while still the owner or a person of the machine.
	exec(`INSERT INTO portal_snapshots (machine_id, name, created_by, state) VALUES ($1, 'portal-by-member', $2, 'present')`, machine, member)
	emailOf := func() string {
		rows, err := q.ListPortalSnapshots(ctx, machine)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Name == "portal-by-member" {
				return r.CreatedByEmail
			}
		}
		t.Fatal("row missing")
		return ""
	}
	if got := emailOf(); got != "" {
		t.Errorf("a creator who is not a member is named %q", got)
	}
	exec(`INSERT INTO portal_machine_users (machine_id, user_id, permissions) VALUES ($1, $2, '{snapshot.read}')`, machine, member)
	if got := emailOf(); got != "portal-snap-b@example.com" {
		t.Errorf("a member creator = %q, want the address", got)
	}
}
