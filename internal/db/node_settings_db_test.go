package db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// A pass writes a node's row every time and reads its settings only now and then, so the upsert must
// leave them alone, and UpdateNodeSettings must keep the ones it is not given (NULL: a read that
// failed) while it takes a blank one as read. Skipped without NEXARA_TEST_DB_URL.
func TestNodeSettings_KeptUntilReadAgain(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)

	cluster := uuid.MustParse("95000000-0000-4000-8000-000000000021")
	purge := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = env.Pool.Exec(ctx, `DELETE FROM clusters WHERE id = $1`, cluster) // the node goes with it
	}
	purge()
	defer purge()
	if _, err := env.Pool.Exec(env.Ctx, `INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'node-settings-fixture', 'https://pve.invalid:8006', 'root@pam!t', 'enc')`, cluster); err != nil {
		t.Fatalf("seed cluster: %v", err)
	}

	q := gen.New(env.Pool)
	pass := func() gen.Node {
		t.Helper()
		n, err := q.UpsertNode(env.Ctx, gen.UpsertNodeParams{ClusterID: cluster, Name: "pve-01", Status: "online"})
		if err != nil {
			t.Fatalf("UpsertNode: %v", err)
		}
		return n
	}
	pass()
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	for _, settings := range []gen.UpdateNodeSettingsParams{
		{DnsServers: text("192.0.2.53"), DnsSearch: text("example.com"), Timezone: text("UTC"),
			SubscriptionStatus: text("active"), SubscriptionLevel: text("c")},
		{DnsServers: text("192.0.2.54"), SubscriptionLevel: text("")},
	} {
		settings.ClusterID, settings.Name = cluster, "pve-01"
		if err := q.UpdateNodeSettings(env.Ctx, settings); err != nil {
			t.Fatalf("UpdateNodeSettings: %v", err)
		}
	}
	n := pass()
	got := [...]string{n.DnsServers, n.DnsSearch, n.Timezone, n.SubscriptionStatus, n.SubscriptionLevel}
	if want := [...]string{"192.0.2.54", "example.com", "UTC", "active", ""}; got != want {
		t.Errorf("after the next pass the node's settings are %q, want %q", got, want)
	}
}
