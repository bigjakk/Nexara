package db

import (
	"context"
	"fmt"
	"testing"
	"time"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestCountPortalMachineInvitesSince protects the per-machine invite caps: they count the
// machine's people's invites (via portal), never staff's. Not parallel: it seeds the shared
// database. Skipped unless NEXARA_TEST_DB_URL names a throwaway one.
func TestCountPortalMachineInvitesSince(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)

	const machine = "18370000-0000-4000-8000-000000000001"
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_type = 'portal_machine' AND resource_id LIKE '18370000-%'`)
	}
	purge()
	defer purge()

	row := func(machineID, details string, age time.Duration) {
		if _, err := pool.Exec(ctx, `INSERT INTO audit_log (resource_type, resource_id, action, details, created_at)
			VALUES ('portal_machine', $1, 'portal_invite', $2::jsonb, now() - $3::interval)`, machineID, details, fmt.Sprintf("%d seconds", int(age.Seconds()))); err != nil {
			t.Fatalf("seed audit: %v", err)
		}
	}
	row(machine, `{"via":"portal"}`, time.Hour)
	row(machine, `{"via":"portal"}`, 23*time.Hour)
	row(machine, `{}`, time.Hour) // staff's

	n, err := gen.New(pool).CountPortalMachineInvitesSince(ctx, gen.CountPortalMachineInvitesSinceParams{
		MachineID: machine, Since: time.Now().Add(-24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("count = %d, want 2", n)
	}
}
