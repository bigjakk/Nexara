package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The password-reset link of a portal customer: a token of its own purpose (reset) in
// account_setup_tokens, read from the request body only and never written to a log, an
// audit row or a response, like the set-password link's. The answers for a bad link are
// that link's (linkExpired).

// CheckReset handles POST /api/v1/auth/password-reset/check: the address a reset link is
// for, without spending it.
func (h *PasswordSetupHandler) CheckReset(c fiber.Ctx, p *apischema.Params) error {
	email, err := h.queries.CheckPasswordResetToken(c.Context(), auth.HashToken(p.String("token")))
	if errors.Is(err, pgx.ErrNoRows) {
		return linkExpired(c)
	}
	if err != nil {
		return setupLookupFailed(err)
	}
	return c.JSON(fiber.Map{"email": email})
}

// Reset handles POST /api/v1/auth/password-reset. One transaction spends the link, sets the
// password on the customer account it was sent to and ends every session of that account
// (RevokeAllUserSessionsIn moves its auth epoch, as a password change does, which also ends
// any other reset link of the account); the link stops working when the account is no
// longer a customer account or its epoch moved (SetPasswordFromResetLink). No session is
// issued. The sessions' Redis rows are left to expire: nothing reads them.
func (h *PasswordSetupHandler) Reset(c fiber.Ctx, p *apischema.Params) error {
	password := p.String("password")
	if err := auth.ValidatePasswordStrength(password); err != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": "weak_password", "message": err.Error()})
	}
	if h.pool == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Resetting a password is unavailable")
	}
	hash := auth.HashToken(p.String("token"))
	// A cheap read ahead of the bcrypt, so a guessed link does not cost one.
	if _, err := h.queries.CheckPasswordResetToken(c.Context(), hash); errors.Is(err, pgx.ErrNoRows) {
		return linkExpired(c)
	} else if err != nil {
		return setupLookupFailed(err)
	}
	hashed, err := auth.HashPassword(password)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to process password")
	}

	// Named, not defaulted: see auth.RevokeAllUserSessionsIn.
	tx, err := h.pool.BeginTx(c.Context(), pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return setupLookupFailed(err)
	}
	defer func() { _ = tx.Rollback(c.Context()) }()
	q := h.queries.WithTx(tx)
	spent, err := q.SpendPasswordResetToken(c.Context(), hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return linkExpired(c)
	}
	if err != nil {
		return setupLookupFailed(err)
	}
	userID := spent.UserID
	n, err := q.SetPasswordFromResetLink(c.Context(), db.SetPasswordFromResetLinkParams{
		ID: userID, PasswordHash: hashed, AuthEpoch: spent.AuthEpoch,
	})
	if err != nil {
		return setupLookupFailed(err)
	}
	if n == 0 {
		// No longer a customer account, or its epoch moved: the rollback leaves the link
		// unspent, and the answer is the one for any bad link.
		return linkExpired(c)
	}
	if _, err := auth.RevokeAllUserSessionsIn(c.Context(), q, userID); err != nil {
		return setupLookupFailed(err)
	}
	if err := tx.Commit(c.Context()); err != nil {
		slog.Error("password reset: commit failed", "user_id", userID, "error", err)
		return setupLookupFailed(err)
	}
	// Where the link was used from: the trace of a link read out of someone else's mailbox.
	details, _ := json.Marshal(map[string]string{"ip": c.IP()})
	AuditLogAs(c, h.queries, h.eventPub, userID, pgtype.UUID{}, "auth", userID.String(), "password_reset", details)
	return c.SendStatus(fiber.StatusNoContent)
}
