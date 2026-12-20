package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// The inventory pass fills a handed-over machine's blank name once, from the guest portal.Decide
// finds Available, never in review, never with a Proxmox default (portal.DefaultNamePattern, read by
// PostgreSQL here), and never over a stored name. Skipped without NEXARA_TEST_DB_URL.
func TestFillBlankPortalMachineNames(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	owner := uuid.MustParse("18600000-0000-4000-8000-000000000001")
	cluster := uuid.MustParse("18600000-0000-4000-8000-0000000000c1")
	node := uuid.MustParse("18600000-0000-4000-8000-0000000000d1")
	guest := uuid.MustParse("18600000-0000-4000-8000-0000000000b1")
	guest2 := uuid.MustParse("18600000-0000-4000-8000-0000000000b2")
	machine := uuid.MustParse("18600000-0000-4000-8000-0000000000a1")
	machine2 := uuid.MustParse("18600000-0000-4000-8000-0000000000a2")
	seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cluster)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = $1`, owner)
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
	}
	hand := func(id uuid.UUID, vmid int32, uid string, firstSeen time.Time) {
		t.Helper()
		if err := q.InsertPortalMachine(ctx, gen.InsertPortalMachineParams{
			ID: id, ClusterID: cluster, Vmid: vmid, GuestType: "qemu", PveUid: uid, GuestFirstSeen: firstSeen,
			OwnerID: pgtype.UUID{Bytes: owner, Valid: true}, SnapshotLimit: 3, PeopleLimit: 5,
		}); err != nil {
			t.Fatalf("InsertPortalMachine: %v", err)
		}
	}
	name := func(id uuid.UUID) string {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, `SELECT display_name FROM portal_machines WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	fill := func(step string, wantRows int64, id uuid.UUID, wantName string) {
		t.Helper()
		n, err := q.FillBlankPortalMachineNames(ctx, gen.FillBlankPortalMachineNamesParams{ClusterID: cluster, DefaultName: portal.DefaultNamePattern})
		if got := name(id); err != nil || n != wantRows || got != wantName {
			t.Fatalf("%s: %d rows (%v), name %q, want %d, %q", step, n, err, got, wantRows, wantName)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'portal-names@example.com', '')`, owner)
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
	      VALUES ($1, 'portal-names-test', 'https://invalid.local', 'tok', 'enc')`, cluster)
	exec(`INSERT INTO nodes (id, cluster_id, name) VALUES ($1, $2, 'pve-01')`, node, cluster)
	exec(`INSERT INTO vms (id, cluster_id, node_id, vmid, name, type, uid) VALUES ($1, $2, $3, 301, 'VM 301', 'qemu', 'u1')`,
		guest, cluster, node)
	hand(machine, 301, "u1", seen)

	fill("a Proxmox default name is not stored", 0, machine, "")
	exec(`UPDATE vms SET name = 'linux01', uid = 'u2' WHERE id = $1`, guest)
	fill("another guest on the VMID names nothing", 0, machine, "")
	exec(`UPDATE vms SET uid = 'u1' WHERE id = $1`, guest)
	exec(`UPDATE portal_machines SET review_needed_at = now() WHERE id = $1`, machine)
	fill("a record in review is left as it is", 0, machine, "")
	exec(`UPDATE portal_machines SET review_needed_at = NULL WHERE id = $1`, machine)
	fill("a blank name takes the guest's first real one", 1, machine, "linux01")
	exec(`UPDATE vms SET name = 'linux02' WHERE id = $1`, guest)
	fill("a stored name is never replaced: staff compare it in a review", 0, machine, "linux01")

	// A node without guest uids: the same age stands in for the uid, as in portal.Decide.
	exec(`INSERT INTO vms (id, cluster_id, node_id, vmid, name, type, uid, created_at)
	      VALUES ($1, $2, $3, 302, 'linux03', 'qemu', '', $4)`, guest2, cluster, node, seen)
	hand(machine2, 302, "", seen.Add(time.Second))
	fill("without a uid, a guest of another age names nothing", 0, machine2, "")
	exec(`UPDATE portal_machines SET guest_first_seen = $2 WHERE id = $1`, machine2, seen)
	fill("without a uid, the guest of the same age does", 1, machine2, "linux03")
}
