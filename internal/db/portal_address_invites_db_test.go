package db

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// TestCountPortalAddressInvitesSince protects the per-address mail cap: the count follows the
// invitee's id in the audit rows, matches the address ignoring case in any script, spans every inviter,
// and leaves out older rows and other addresses. Not parallel: it seeds the shared database.
// Skipped unless NEXARA_TEST_DB_URL names a throwaway one.
func TestCountPortalAddressInvitesSince(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	ctx, pool := env.Ctx, env.Pool
	migrateUp(t, env.Migrate)

	const rt = "portal-address-test"
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_type = $1`, rt)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE email LIKE '%@portal-address.example.com'`)
	}
	purge()
	defer purge()

	var invitee, other, uml uuid.UUID
	for email, dst := range map[string]*uuid.UUID{"Alice@portal-address.example.com": &invitee, "bob@portal-address.example.com": &other, "Jürgen@portal-address.example.com": &uml} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, password_hash, display_name) VALUES ($1, '', $1) RETURNING id`, email).Scan(dst); err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	row := func(id uuid.UUID, age time.Duration) {
		if _, err := pool.Exec(ctx, `INSERT INTO audit_log (resource_type, resource_id, action, details, created_at)
			VALUES ($1, 'm', 'portal_invite', jsonb_build_object('invitee_id', $2::text), now() - $3::interval)`, rt, id.String(), fmt.Sprintf("%d seconds", int(age.Seconds()))); err != nil {
			t.Fatalf("seed audit: %v", err)
		}
	}
	row(invitee, time.Hour)
	row(invitee, 23*time.Hour)
	row(invitee, 25*time.Hour) // outside the window
	row(uml, time.Hour)
	row(other, time.Hour) // another address

	n, err := gen.New(pool).CountPortalAddressInvitesSince(ctx, gen.CountPortalAddressInvitesSinceParams{
		Email: "alice@PORTAL-ADDRESS.example.com", Since: time.Now().Add(-24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("count = %d, want 2", n)
	}
	// A non-ASCII address shares one count across spellings (a cap may over-match).
	n, err = gen.New(pool).CountPortalAddressInvitesSince(ctx, gen.CountPortalAddressInvitesSinceParams{
		Email: "jürgen@PORTAL-ADDRESS.example.com", Since: time.Now().Add(-24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("non-ASCII count = %d, want 1", n)
	}
}
