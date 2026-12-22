package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestMigration191_PeopleRowsGetTheirVMID: a machine's people rows filed without a VMID get the
// machine's, but not one the machine left behind on another cluster, nor another action's row;
// down takes them back, since the version below lists only those without. Not parallel: shared
// schema. Skipped without NEXARA_TEST_DB_URL.
func TestMigration191_PeopleRowsGetTheirVMID(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool, m := env.Ctx, env.Pool, env.Migrate
	migrateUp(t, m)
	before, version, _ := migrationByName(t, "portal_member_audit_vmid")

	cluster := uuid.MustParse("19100000-0000-4000-8000-0000000000c1")
	left := uuid.MustParse("19100000-0000-4000-8000-0000000000c2")
	machine := uuid.MustParse("19100000-0000-4000-8000-0000000000a1")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_id = $1`, machine.String())
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cluster)
		_, _ = pool.Exec(pctx, `DELETE FROM removed_clusters WHERE id = $1`, cluster)
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open (see setupMigration).
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
	}
	withVMID := func(want int, when string) {
		t.Helper()
		var got int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE resource_id = $1 AND vmid = 301
			AND cluster_id = $2 AND action = 'portal_member_add'`, machine.String(), cluster).Scan(&got); err != nil {
			t.Fatal(err)
		}
		var others int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE resource_id = $1 AND vmid IS NOT NULL
			AND NOT (cluster_id = $2 AND action = 'portal_member_add')`, machine.String(), cluster).Scan(&others); err != nil {
			t.Fatal(err)
		}
		if got != want || others != 0 {
			t.Errorf("%s: %d people rows with the VMID and %d others, want %d and 0", when, got, others, want)
		}
	}

	if err := m.Migrate(before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'tok', 'enc')`, cluster)
	exec(`INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, guest_first_seen, detached_at)
		VALUES ($1, $2, 301, 'qemu', now(), now())`, machine, cluster)
	for _, row := range []struct {
		cluster uuid.UUID
		action  string
	}{{cluster, "portal_member_add"}, {left, "portal_member_add"}, {cluster, "portal_machine_detached"}} {
		exec(`INSERT INTO audit_log (cluster_id, resource_type, resource_id, action, details)
			VALUES ($1, 'portal_machine', $2, $3, '{}')`, row.cluster, machine.String(), row.action)
	}
	if err := m.Migrate(version); err != nil {
		t.Fatalf("migrate to %d: %v", version, err)
	}
	withVMID(1, "up")
	if err := m.Migrate(before); err != nil {
		t.Fatalf("migrate back to %d: %v", before, err)
	}
	withVMID(0, "down")
	migrateUp(t, m)
}
