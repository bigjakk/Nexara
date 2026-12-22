package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/auth"
	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// A change of address is one transaction: unique ignoring case (the database decides,
// also between two changes at once), links spent and sessions ended, or nothing.
// Skipped without NEXARA_TEST_DB_URL.
func TestEmailChange(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	ctx, pool, q := env.Ctx, env.Pool, gen.New(env.Pool)

	u1 := uuid.MustParse("19100000-0000-4000-8000-000000000001")
	u2 := uuid.MustParse("19100000-0000-4000-8000-000000000002")
	cl := uuid.MustParse("19100000-0000-4000-8000-0000000000c1")
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(pctx, `DELETE FROM clusters WHERE id = $1`, cl)
		_, _ = pool.Exec(pctx, `DELETE FROM removed_clusters WHERE id = $1`, cl)
		_, _ = pool.Exec(pctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{u1, u2})
	}
	purge()
	defer purge()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
	}
	exec(`INSERT INTO users (id, email, password_hash) VALUES ($1, 'mail-a@example.com', 'x'), ($2, 'mail-b@example.com', 'x')`, u1, u2)
	exec(`INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1, 'mail-session', now() + interval '1 hour')`, u1)
	exec(`INSERT INTO account_setup_tokens (user_id, token_hash, purpose, expires_at)
		VALUES ($1, 'mail-invite', 'invite', now() + interval '1 hour'), ($1, 'mail-reset', 'reset', now() + interval '1 hour')`, u1)

	// The places that gate a change: owned and joined, not detached.
	exec(`INSERT INTO clusters (id, name, api_url, token_id, token_secret_encrypted)
		VALUES ($1, 'cluster01', 'https://192.0.2.10:8006', 'user@pam!test', 'x')`, cl)
	exec(`INSERT INTO portal_machines (cluster_id, vmid, guest_type, guest_first_seen, owner_id, detached_at)
		VALUES ($1, 401, 'qemu', now(), $2, NULL), ($1, 402, 'lxc', now(), $3, NULL), ($1, 403, 'qemu', now(), $3, now())`, cl, u1, u2)
	exec(`INSERT INTO portal_machine_users (machine_id, user_id)
		SELECT id, $2 FROM portal_machines WHERE cluster_id = $1 AND vmid = 402`, cl, u1)
	places, err := q.ListPortalPlacesOf(ctx, u1)
	if err != nil || len(places) != 2 || places[0].GuestType != "lxc" || places[1].GuestType != "qemu" {
		t.Errorf("places = %+v, %v; want the joined container and the owned VM", places, err)
	}

	type state struct {
		email                  string
		epoch, sessions, links int64
	}
	read := func() (s state) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT email, auth_epoch,
			(SELECT count(*) FROM sessions WHERE user_id = $1 AND NOT is_revoked),
			(SELECT count(*) FROM account_setup_tokens WHERE user_id = $1 AND used_at IS NULL)
			FROM users WHERE id = $1`, u1).Scan(&s.email, &s.epoch, &s.sessions, &s.links); err != nil {
			t.Fatal(err)
		}
		return s
	}
	begin := func() (pgx.Tx, *gen.Queries) {
		t.Helper()
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		return tx, q.WithTx(tx)
	}
	change := func(qx *gen.Queries, id uuid.UUID, email string) error {
		if err := auth.LockEmailChange(ctx, qx, id, email); err != nil {
			return err
		}
		_, err := auth.ApplyEmailChange(ctx, qx, id, email)
		return err
	}
	before := read()

	// Spending a link waits for its account's lock before it takes the link's row: the
	// other way round, a change of the account and the spend deadlock.
	for name, spend := range map[string]func(*gen.Queries) error{
		"set-password": func(qx *gen.Queries) error { _, err := qx.SpendAccountSetupToken(ctx, "mail-invite"); return err },
		"reset":        func(qx *gen.Queries) error { _, err := qx.SpendPasswordResetToken(ctx, "mail-reset"); return err },
	} {
		tx, qx := begin()
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := qx.LockUserForDelete(ctx, u1); err != nil {
			t.Fatal(err)
		}
		tx2, q2 := begin()
		defer func() { _ = tx2.Rollback(context.Background()) }()
		done := make(chan error, 1)
		go func() { done <- spend(q2) }()
		for waiting := 0; waiting == 0; {
			select {
			case err := <-done:
				t.Fatalf("%s: spent without the account's lock: %v", name, err)
			default:
			}
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
		}
		if err := qx.SupersedePendingSetupTokens(ctx, u1); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: a link superseded meanwhile: %v, want no row", name, err)
		}
		_ = tx2.Rollback(ctx)
		exec(`UPDATE account_setup_tokens SET used_at = NULL WHERE user_id = $1`, u1)
	}

	for _, taken := range []string{"mail-b@example.com", "MAIL-B@Example.com"} {
		tx, qx := begin()
		if err := change(qx, u1, taken); !errors.Is(err, auth.ErrEmailTaken) {
			t.Errorf("%s: err = %v, want taken", taken, err)
		}
		_ = tx.Rollback(ctx)
	}
	tx, qx := begin()
	if err := change(qx, u1, "mail-new@example.com"); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)
	if got := read(); got != before {
		t.Errorf("after rollbacks: %+v, want %+v", got, before)
	}

	// The account's own address in other capitals, committed while another account asks
	// for a third spelling of it: that one waits, then is refused.
	tx, qx = begin()
	defer func() { _ = tx.Rollback(context.Background()) }() // or a failure below hangs the pool's close
	if err := change(qx, u1, "Mail-A@example.com"); err != nil {
		t.Fatal(err)
	}
	other := make(chan error, 1)
	tx2, q2 := begin()
	defer func() { _ = tx2.Rollback(context.Background()) }()
	go func() { other <- change(q2, u2, "mail-a@EXAMPLE.com") }()
	for waiting := 0; waiting == 0; {
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted`).Scan(&waiting); err != nil {
			t.Fatal(err) // ctx bounds the wait
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-other; !errors.Is(err, auth.ErrEmailTaken) {
		t.Errorf("the concurrent change: err = %v, want taken", err)
	}
	want := state{email: "Mail-A@example.com", epoch: before.epoch + 1}
	if got := read(); got != want {
		t.Errorf("after the change: %+v, want %+v", got, want)
	}
}
