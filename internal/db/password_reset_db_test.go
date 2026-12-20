package db

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/bigjakk/nexara/internal/audit/audittest"
	"github.com/bigjakk/nexara/internal/auth"
	gen "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/passwordreset"
)

// `nexara reset-password` (internal/passwordreset) against Postgres: what its one
// transaction changes and forwards to syslog, and that a refusal changes nothing.
// Skipped without NEXARA_TEST_DB_URL.

// Fixed ids so a run that aborts before its purge leaves rows the next run's purge finds.
var (
	resetLocalUser = uuid.MustParse("a5000000-0000-4000-8000-000000000001")
	resetLDAPUser  = uuid.MustParse("a5000000-0000-4000-8000-000000000002")
	resetOffUser   = uuid.MustParse("a5000000-0000-4000-8000-000000000003")
)

const resetNewPassword = "Another-passw0rd"

// resetState is what a reset may change on one account, but its audit rows.
type resetState struct {
	hash              string
	epoch             int64
	active, twoFactor bool
	codes, live, keys int // recovery codes, live sessions, API keys that sign in
}

// readResetState reads the account, and the audit actions the system actor filed on it via the CLI.
func readResetState(t *testing.T, env *migrationTestEnv, id uuid.UUID) (resetState, []string) {
	t.Helper()
	var s resetState
	if err := env.Pool.QueryRow(env.Ctx, `SELECT password_hash, auth_epoch, is_active, totp_secret IS NOT NULL,
		    (SELECT count(*) FROM totp_recovery_codes WHERE user_id = u.id),
		    (SELECT count(*) FROM sessions WHERE user_id = u.id AND NOT is_revoked),
		    (SELECT count(*) FROM api_keys WHERE user_id = u.id AND NOT is_revoked AND (expires_at IS NULL OR expires_at > now()))
		FROM users u WHERE id = $1`, id).Scan(&s.hash, &s.epoch, &s.active, &s.twoFactor, &s.codes, &s.live, &s.keys); err != nil {
		t.Fatalf("read the account: %v", err)
	}
	rows, err := env.Pool.Query(env.Ctx, `SELECT action FROM audit_log
		WHERE resource_id = $1 AND user_id = $2 AND details->>'via' = 'cli' ORDER BY action`, id.String(), auth.SystemUserID)
	if err != nil {
		t.Fatalf("read the audit rows: %v", err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			t.Fatalf("scan an audit row: %v", err)
		}
		actions = append(actions, action)
	}
	return s, actions
}

var syslogAction = regexp.MustCompile(` action="([^"]*)"`)

func TestPasswordReset_AgainstPostgres(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	defer auth.SetBcryptCostForTesting(bcrypt.MinCost)()
	pub, nextRecord := audittest.Collector(t)

	purge := func() {
		pctx, pcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer pcancel()
		_, _ = env.Pool.Exec(pctx, `DELETE FROM audit_log WHERE resource_id = ANY($1::text[])`,
			[]string{resetLocalUser.String(), resetLDAPUser.String(), resetOffUser.String()})
		_, _ = env.Pool.Exec(pctx, `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{resetLocalUser, resetLDAPUser, resetOffUser})
	}
	defer purge()
	// A local account with a second factor, two recovery codes, two live sessions and two
	// live API keys (and an expired one), an LDAP account, and a deactivated local account.
	seed := func(t *testing.T) {
		t.Helper()
		purge()
		for _, stmt := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO users (id, email, password_hash, auth_source, totp_secret, is_active) VALUES
			    ($1, 'reset-local@example.com', 'old-hash', 'local', 'sealed-secret', true),
			    ($2, 'reset-ldap@example.com', '', 'ldap', NULL, true),
			    ($3, 'reset-off@example.com', 'old-hash', 'local', NULL, false)`, []any{resetLocalUser, resetLDAPUser, resetOffUser}},
			{`INSERT INTO totp_recovery_codes (user_id, code_hash) VALUES ($1, 'code-1'), ($1, 'code-2')`, []any{resetLocalUser}},
			{`INSERT INTO sessions (user_id, token_hash, expires_at) VALUES
			    ($1, 'token-1', now() + interval '1 hour'), ($1, 'token-2', now() + interval '1 hour')`, []any{resetLocalUser}},
			{`INSERT INTO api_keys (user_id, name, key_prefix, key_hash, expires_at) VALUES
			    ($1, 'key-1', 'nxra_k1', 'reset-key-hash-1', NULL), ($1, 'key-2', 'nxra_k2', 'reset-key-hash-2', now() + interval '1 day'),
			    ($1, 'key-3', 'nxra_k3', 'reset-key-hash-3', now() - interval '1 day')`, []any{resetLocalUser}},
		} {
			if _, err := env.Pool.Exec(env.Ctx, stmt.sql, stmt.args...); err != nil {
				t.Fatalf("seed: %v", err)
			}
		}
	}
	changeMeanwhile := func(sql string) func(t *testing.T) {
		return func(t *testing.T) {
			if _, err := env.Pool.Exec(env.Ctx, sql, resetLocalUser); err != nil {
				t.Fatalf("change the account meanwhile: %v", err)
			}
		}
	}

	tests := []struct {
		name      string
		email     string
		password  string
		opts      passwordreset.Options
		meanwhile func(t *testing.T) // run once the account passed its checks, as the password is asked for
		account   uuid.UUID          // the account read back
		asked     bool               // the password was asked for
		wantErr   error              // a refusal, which leaves the account as it was
		want      resetState
		wantKeys  int64 // Result.APIKeys
		wantAudit []string
	}{
		{name: "a local account: a new hash and every session ended, 2FA and API keys kept",
			email: "Reset-Local@example.com", password: resetNewPassword, account: resetLocalUser, asked: true,
			want: resetState{epoch: 1, active: true, twoFactor: true, codes: 2, keys: 2}, wantKeys: 2, wantAudit: []string{"password_reset_cli"}},
		{name: "--disable-2fa also removes the second factor and its recovery codes",
			email: "reset-local@example.com", password: resetNewPassword, opts: passwordreset.Options{Disable2FA: true}, account: resetLocalUser, asked: true,
			want: resetState{epoch: 1, active: true, keys: 2}, wantKeys: 2, wantAudit: []string{"password_reset_cli", "totp_admin_reset"}},
		{name: "--revoke-api-keys also revokes every API key",
			email: "reset-local@example.com", password: resetNewPassword, opts: passwordreset.Options{RevokeAPIKeys: true}, account: resetLocalUser, asked: true,
			want: resetState{epoch: 1, active: true, twoFactor: true, codes: 2}, wantKeys: 2, wantAudit: []string{"api_keys_revoked_all", "password_reset_cli"}},
		{name: "--activate reactivates a deactivated account",
			email: "reset-off@example.com", password: resetNewPassword, opts: passwordreset.Options{Activate: true}, account: resetOffUser, asked: true,
			want: resetState{epoch: 1, active: true}, wantAudit: []string{"password_reset_cli", "user_updated"}},
		{name: "a password the policy refuses",
			email: "reset-local@example.com", password: "Sh0rt!", account: resetLocalUser, asked: true, wantErr: auth.ErrPasswordTooShort},
		{name: "the password changed after the check",
			email: "reset-local@example.com", password: resetNewPassword, account: resetLocalUser, asked: true,
			meanwhile: changeMeanwhile(`UPDATE users SET password_hash = 'changed-meanwhile' WHERE id = $1`), wantErr: passwordreset.ErrAccountChanged},
		{name: "deactivated after the check, which --activate does not undo",
			email: "reset-local@example.com", password: resetNewPassword, opts: passwordreset.Options{Activate: true}, account: resetLocalUser, asked: true,
			meanwhile: changeMeanwhile(`UPDATE users SET is_active = false WHERE id = $1`), wantErr: passwordreset.ErrAccountChanged},
		{name: "an LDAP account, refused before the password is asked for",
			email: "reset-ldap@example.com", password: resetNewPassword, account: resetLDAPUser, wantErr: passwordreset.ErrDirectoryAccount},
		{name: "an address no account has",
			email: "nobody@example.com", password: resetNewPassword, account: resetLocalUser, wantErr: passwordreset.ErrNoAccount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seed(t)
			before, beforeAudit := readResetState(t, env, tt.account)
			asked := false
			res, err := passwordreset.Reset(env.Ctx, env.Pool, pub, tt.email, tt.opts, func(string) (string, error) {
				asked = true
				if tt.meanwhile != nil {
					tt.meanwhile(t)
					before, beforeAudit = readResetState(t, env, tt.account)
				}
				return tt.password, nil
			})
			after, audit := readResetState(t, env, tt.account)
			if asked != tt.asked {
				t.Errorf("the password was asked for: %t, want %t", asked, tt.asked)
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Reset error = %v, want %v", err, tt.wantErr)
				}
				if after != before || !slices.Equal(audit, beforeAudit) {
					t.Errorf("a refused reset changed the account: %+v %v, was %+v %v", after, audit, before, beforeAudit)
				}
				return
			}
			if err != nil {
				t.Fatalf("Reset: %v", err)
			}
			if auth.CheckPassword(after.hash, resetNewPassword) != nil {
				t.Error("the stored hash does not verify the new password")
			}
			if len(res.Revoked) != before.live || res.APIKeys != tt.wantKeys {
				t.Errorf("Revoked %d sessions and counted %d API keys, want %d and %d", len(res.Revoked), res.APIKeys, before.live, tt.wantKeys)
			}
			after.hash = ""
			if after != tt.want || !slices.Equal(audit, tt.wantAudit) {
				t.Errorf("after the reset: %+v %v, want %+v %v", after, audit, tt.want, tt.wantAudit)
			}
			var forwarded []string
			for range tt.wantAudit {
				if m := syslogAction.FindStringSubmatch(nextRecord(5 * time.Second)); m != nil {
					forwarded = append(forwarded, m[1])
				}
			}
			slices.Sort(forwarded)
			if !slices.Equal(forwarded, tt.wantAudit) {
				t.Errorf("forwarded to syslog %v, want %v", forwarded, tt.wantAudit)
			}
		})
	}

	// The statement's own backstop: never the system actor, whatever the caller checked.
	t.Run("the statement never sets the system actor's password", func(t *testing.T) {
		tx, err := env.Pool.Begin(env.Ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }() // whatever the statement did
		var hash string
		var active bool
		if err := tx.QueryRow(env.Ctx, `SELECT password_hash, is_active FROM users WHERE id = $1`, auth.SystemUserID).Scan(&hash, &active); err != nil {
			t.Fatalf("read the system actor: %v", err)
		}
		rows, err := gen.New(tx).ResetLocalPassword(env.Ctx, gen.ResetLocalPasswordParams{
			ID: auth.SystemUserID, PasswordHash: "new-hash", ExpectedHash: hash, WasActive: active, Activate: true,
		})
		if err != nil || rows != 0 {
			t.Errorf("ResetLocalPassword on the system actor: %d rows, %v; want 0", rows, err)
		}
	})
}
