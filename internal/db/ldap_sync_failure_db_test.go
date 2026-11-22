package db

import (
	"context"
	"testing"
	"time"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestLastLDAPSyncFailure pins GetLastLDAPSyncFailure, which decides whether a scheduled
// LDAP sync's row reaches the Activity feed: the config's newest ldap_sync entry counts,
// whoever wrote it, and no other entry does. Not parallel: it seeds the shared database.
// Skipped unless NEXARA_TEST_DB_URL names a throwaway database.
func TestLastLDAPSyncFailure(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)

	const prefix = "ldap-failure-test-"
	purge := func() {
		pctx, pcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer pcancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_type = 'ldap' AND resource_id LIKE $1`, prefix+"%")
	}
	purge()
	defer purge() // A defer, not t.Cleanup: the pool must still be open.

	now := time.Now()
	for _, r := range []struct {
		config, action, details string
		ago                     time.Duration
	}{
		{"failing", "ldap_sync", `{"synced":1}`, 2 * time.Hour},
		{"failing", "ldap_sync", `{"outcome":"failed","reason":"connection_failed"}`, time.Hour},
		{"failing", "ldap_config_updated", `{}`, time.Minute},
		{"recovered", "ldap_sync", `{"outcome":"failed","reason":"connection_failed"}`, 2 * time.Hour},
		{"recovered", "ldap_sync", `{"synced":1}`, time.Hour},
		{"no-reason", "ldap_sync", `{"outcome":"failed"}`, time.Hour},
	} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO audit_log (resource_type, resource_id, action, details, created_at)
			 VALUES ('ldap', $1, $2, $3::jsonb, $4)`,
			prefix+r.config, r.action, r.details, now.Add(-r.ago)); err != nil {
			t.Fatalf("seed %s: %v", r.config, err)
		}
	}

	q := gen.New(pool)
	for config, want := range map[string]string{
		"failing": "connection_failed", "recovered": "", "no-reason": "other", "never-synced": "",
	} {
		if got, err := q.GetLastLDAPSyncFailure(ctx, prefix+config); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", config, got, err, want)
		}
	}
}
