// Package passwordreset sets a new password on a local account from the server's own
// command line, `nexara reset-password` (cmd/nexara): the UI and the API cannot set
// someone else's password, so this is how an administrator who forgot theirs gets back in.
package passwordreset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Options are the command's flags.
type Options struct {
	// Activate reactivates a deactivated account as part of the reset; without it a
	// deactivated account is refused, since someone deactivated it.
	Activate bool
	// Disable2FA also removes the account's second factor and its recovery codes.
	Disable2FA bool
	// RevokeAPIKeys also revokes every API key of the account. A key survives a
	// password change, and one signs in whenever its owner is active, so a reset
	// after a theft, or with Activate, would otherwise leave a stolen key working.
	RevokeAPIKeys bool
}

// Result is what a reset changed.
type Result struct {
	// User is the account as it was found, before the reset.
	User db.User
	// Revoked are the sessions the reset ended, for their Redis rows.
	Revoked []uuid.UUID
	// Activated: the account was deactivated and is active now.
	Activated bool
	// TwoFactorRemoved: the account had a second factor and has none now.
	TwoFactorRemoved bool
	// APIKeys is how many of the account's API keys could sign in (not revoked, not
	// expired); with RevokeAPIKeys, none can now.
	APIKeys int64
}

// The refusals, each wrapped with the address it is about.
var (
	ErrNoAccount        = errors.New("no account has this address")
	ErrSystemAccount    = errors.New("this is Nexara's internal account for background work, which never signs in")
	ErrDirectoryAccount = errors.New("this is an LDAP account: its password is reset in the directory, not in Nexara")
	ErrServiceUser      = errors.New("this is a service user: it has no password, only API keys")
	ErrSSOAccount       = errors.New("this is a single sign-on account: its password is reset at the identity provider, not in Nexara")
	ErrDeactivated      = errors.New("this account is deactivated: add --activate to reactivate it as part of the reset")
	ErrAccountChanged   = errors.New("the account changed while the command ran (a password change, another reset or a deactivation), " +
		"so nothing was changed: run the command again")
)

// txTimeout bounds the transaction, which holds the account's row lock: a sign-in of
// the account waits behind it.
const txTimeout = 30 * time.Second

// Reset sets a new password on the local account email names. It refuses an account
// that is not local, Nexara's own system account and, unless opts.Activate, a
// deactivated one, all before newPassword is asked for the password. The password must
// pass auth.ValidatePasswordStrength, the policy of sign-up and change-password.
//
// The new hash, the activation, the removal of the second factor and the revoke of the
// API keys that opts ask for, the end of every session of the account
// (auth.RevokeAllUserSessionsIn, which bumps its auth epoch) and the audit rows are ONE
// transaction. The rows are by the system actor (auth.SystemUserID, as every background
// writer's), with "via": "cli": password_reset_cli, and the rows the app writes for the
// same changes (user_updated, totp_admin_reset, api_keys_revoked_all) when they were
// made. pub, which may be nil, forwards them to syslog once the transaction has
// committed (audit.WriteDeferred), never before.
func Reset(ctx context.Context, pool *pgxpool.Pool, pub audit.Publisher, email string, opts Options,
	newPassword func(account string) (string, error)) (Result, error) {
	email = strings.TrimSpace(email)
	q := db.New(pool)
	user, err := q.GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, fmt.Errorf("%s: %w", email, ErrNoAccount)
	}
	if err != nil {
		return Result{}, fmt.Errorf("look up the account: %w", err)
	}
	if err := resettable(user, opts); err != nil {
		return Result{}, fmt.Errorf("%s: %w", user.Email, err)
	}

	password, err := newPassword(user.Email)
	if err != nil {
		return Result{}, err
	}
	if err := auth.ValidatePasswordStrength(password); err != nil {
		return Result{}, fmt.Errorf("the new password is refused: %w", err)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return Result{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, txTimeout)
	defer cancel()
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}) // named, not defaulted: see auth.RevokeAllUserSessionsIn
	if err != nil {
		return Result{}, fmt.Errorf("start the transaction: %w", err)
	}
	defer func() {
		// After a COMMIT this is ErrTxClosed and undoes nothing.
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer rcancel()
		_ = tx.Rollback(rctx)
	}()
	qx := q.WithTx(tx)

	rows, err := qx.ResetLocalPassword(ctx, db.ResetLocalPasswordParams{
		ID: user.ID, PasswordHash: hash, ExpectedHash: user.PasswordHash, WasActive: user.IsActive, Activate: opts.Activate,
	})
	if err != nil {
		return Result{}, fmt.Errorf("password not set: %w", err)
	}
	if rows == 0 {
		return Result{}, ErrAccountChanged
	}
	// Exact, since the statement held the account to the state read: an inactive one
	// matched only with activate, and is active now.
	res := Result{User: user, Activated: !user.IsActive}

	if opts.Disable2FA {
		// The queries of the app's own reset of a second factor (TOTPHandler.resetSecondFactor).
		row, err := qx.GetUserTOTPSecret(ctx, user.ID)
		if err != nil {
			return Result{}, fmt.Errorf("read the second factor: %w", err)
		}
		if row.TotpSecret.Valid {
			if err := qx.ClearTOTPSecret(ctx, user.ID); err != nil {
				return Result{}, fmt.Errorf("remove the second factor: %w", err)
			}
			if err := qx.DeleteAllRecoveryCodes(ctx, user.ID); err != nil {
				return Result{}, fmt.Errorf("delete the recovery codes: %w", err)
			}
			res.TwoFactorRemoved = true
		}
	}

	if res.APIKeys, err = qx.CountLiveAPIKeysByUser(ctx, user.ID); err != nil {
		return Result{}, fmt.Errorf("count the API keys: %w", err)
	}
	if opts.RevokeAPIKeys {
		// The query of the app's own revoke of all of a user's keys (APIKeyHandler.RevokeAll).
		if err := qx.RevokeAllUserAPIKeys(ctx, user.ID); err != nil {
			return Result{}, fmt.Errorf("revoke the API keys: %w", err)
		}
	}

	if res.Revoked, err = auth.RevokeAllUserSessionsIn(ctx, qx, user.ID); err != nil {
		return Result{}, fmt.Errorf("end the account's sessions: %w", err)
	}

	var announce []func()
	record := func(resourceType, action string, details map[string]any) error {
		details["via"] = "cli"
		raw, err := json.Marshal(details)
		if err != nil {
			return err
		}
		ann, err := audit.WriteDeferred(ctx, qx, pub, db.InsertAuditLogParams{
			UserID:       pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
			ResourceType: resourceType,
			ResourceID:   user.ID.String(),
			Action:       action,
			Details:      raw,
		})
		announce = append(announce, ann)
		return err
	}
	if res.Activated {
		if err := record("user", "user_updated", map[string]any{"email": user.Email, "is_active": true}); err != nil {
			return Result{}, fmt.Errorf("record the activation: %w", err)
		}
	}
	if res.TwoFactorRemoved {
		if err := record("auth", "totp_admin_reset", map[string]any{"target_user_id": user.ID.String()}); err != nil {
			return Result{}, fmt.Errorf("record the second factor's removal: %w", err)
		}
	}
	if opts.RevokeAPIKeys {
		if err := record("api_key", "api_keys_revoked_all", map[string]any{"revoked": res.APIKeys}); err != nil {
			return Result{}, fmt.Errorf("record the revoke of the API keys: %w", err)
		}
	}
	if err := record("user", "password_reset_cli", map[string]any{"email": user.Email, "sessions_ended": len(res.Revoked)}); err != nil {
		return Result{}, fmt.Errorf("record the reset: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("the reset could not be confirmed (%w): it may have been made or not, and repeating it is safe", err)
	}
	for _, a := range announce {
		a()
	}
	return res, nil
}

// resettable refuses an account this command may not set a password on.
func resettable(user db.User, opts Options) error {
	switch {
	case user.ID == auth.SystemUserID:
		return ErrSystemAccount
	case user.AuthSource == "ldap":
		return ErrDirectoryAccount
	case user.AuthSource == "oidc":
		return ErrSSOAccount
	case user.AuthSource == "service":
		return ErrServiceUser
	case user.AuthSource != "local":
		return fmt.Errorf("this account signs in through %q, not with a password Nexara keeps", user.AuthSource)
	case !user.IsActive && !opts.Activate:
		return ErrDeactivated
	}
	return nil
}
