package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// adoptPendingAccount gives a first directory or SSO sign-in (source "ldap" or "oidc")
// the account its address names when that is an invite's local account nobody has taken
// up yet (no password set, so never signed in): otherwise anyone who may invite could
// keep a staff member out of their first sign-in by inviting the address first. The
// account becomes one of source: an SSO one bound to the sign-in's identity in the same
// statement, a directory one unbound, which the sign-in links as it would any; its
// portal places stay; its set-password links end, since they set passwords on local
// accounts only, and are spent besides. It is audited under the account. ok is false
// when the address names no such account, or one an administrator gave a role: every
// other account keeps the refusal. The caller vouches for the address: the directory's
// entry, or an SSO address the provider says it verified. An SSO sign-in passes its
// identity (issuer, subject), bound in the same statement; a directory one passes none.
func adoptPendingAccount(c fiber.Ctx, q *db.Queries, pub *events.Publisher, email, source, issuer, subject string) (db.User, bool, error) {
	user, err := q.AdoptPendingLocalAccount(c.Context(), db.AdoptPendingLocalAccountParams{
		AuthSource: source, OidcIssuer: issuer, OidcSubject: subject, Email: email})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, false, nil
	}
	if err != nil {
		return db.User{}, false, fmt.Errorf("adopt the pending account: %w", err)
	}
	if err := q.SupersedePendingSetupTokens(c.Context(), user.ID); err != nil {
		slog.Warn("sign-in: could not spend the set-password links of an adopted account; they no longer work on it",
			"user_id", user.ID, "error", err)
	}
	details, _ := json.Marshal(map[string]string{"email": user.Email, "ip": c.IP(), "method": source})
	AuditLogAs(c, q, pub, user.ID, pgtype.UUID{}, "auth", user.ID.String(), "pending_account_adopted", details)
	return user, true, nil
}
