package db

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// A service user is never an account someone signs in to: the database refuses it a credential
// of a person's and a session, and an older version gets it deactivated. Skipped without
// NEXARA_TEST_DB_URL.
func TestServiceUsers(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)
	const name = "service-users-test"
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE email = $1`, name)
	}
	purge()
	defer purge()

	u, err := q.CreateServiceUser(ctx, gen.CreateServiceUserParams{Name: name, DisplayName: name})
	if err != nil || u.AuthSource != "service" || !u.IsActive || u.PasswordHash != "" {
		t.Fatalf("CreateServiceUser = %+v, %v", u, err)
	}
	for _, set := range []string{`password_hash = 'x'`, `totp_secret = 'x'`, `email = 'bot@example.com'`} {
		_, err := pool.Exec(ctx, `UPDATE users SET `+set+` WHERE id = $1`, u.ID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != pgerrcode.CheckViolation || pgErr.ConstraintName != "users_service_no_sign_in" {
			t.Errorf("SET %s = %v, want users_service_no_sign_in to refuse it", set, err)
		}
	}
	if _, err := q.CreateSessionAtEpoch(ctx, gen.CreateSessionAtEpochParams{
		TokenHash: name, ExpiresAt: time.Now().Add(time.Hour), UserRole: "user", UserID: u.ID, Epoch: u.AuthEpoch,
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a session for it = %v, want none", err)
	}

	// An LDAP sync keeps the last account that can manage users: a service user is not one.
	if _, err := q.AssignUserRole(ctx, gen.AssignUserRoleParams{
		UserID: u.ID, RoleID: uuid.MustParse("a0000000-0000-0000-0000-000000000001"), ScopeType: "global",
	}); err != nil {
		t.Fatal(err)
	}
	holders, err := q.ListActiveGlobalPermissionHolders(ctx, gen.ListActiveGlobalPermissionHoldersParams{Action: "manage", Resource: "user"})
	if err != nil || slices.Contains(holders, u.ID) {
		t.Errorf("who can manage users = %v, %v; want no service user", holders, err)
	}

	use := func() gen.ListServiceUserKeyUseRow {
		t.Helper()
		rows, err := q.ListServiceUserKeyUse(ctx)
		if err != nil {
			t.Fatalf("ListServiceUserKeyUse: %v", err)
		}
		for _, r := range rows {
			if r.UserID == u.ID {
				return r
			}
		}
		t.Fatal("the list leaves the service user out")
		return gen.ListServiceUserKeyUseRow{}
	}
	if got := use(); got.LiveKeys != 0 || got.LastUsedAt.Valid {
		t.Errorf("without a key: %+v", got)
	}
	// Live, revoked and expired; the last use counts whichever key it was.
	if _, err := pool.Exec(ctx, `INSERT INTO api_keys (user_id, name, key_prefix, key_hash, is_revoked, expires_at, last_used_at) VALUES
		($1, 'a', 'nxra_', 'svc-test-a', false, NULL, NULL),
		($1, 'b', 'nxra_', 'svc-test-b', true, NULL, '2026-01-02T00:00:00Z'),
		($1, 'c', 'nxra_', 'svc-test-c', false, now() - interval '1 hour', '2026-01-01T00:00:00Z')`, u.ID); err != nil {
		t.Fatal(err)
	}
	if got := use(); got.LiveKeys != 1 || !got.LastUsedAt.Time.Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("with keys: %+v, want 1 live, last used 2026-01-02", got)
	}

	if err := env.Migrate.Migrate(192); err != nil {
		t.Fatalf("migrate down to 192: %v", err)
	}
	var source string
	var active bool
	if err := pool.QueryRow(ctx, `SELECT auth_source, is_active FROM users WHERE id = $1`, u.ID).Scan(&source, &active); err != nil || source != "local" || active {
		t.Errorf("after the downgrade: %q active=%t %v, want a deactivated local account", source, active, err)
	}
	migrateUp(t, env.Migrate)
}
