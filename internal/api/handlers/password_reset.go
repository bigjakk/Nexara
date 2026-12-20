package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

const (
	// resetRequestsInFlight bounds the reset requests whose database work runs at once after their
	// answer (a connection each): past it one is dropped, its answer the same. The work is a few
	// statements for any address; the mail is sent after it, so it never holds a slot.
	resetRequestsInFlight = 2
	// resetMailsInFlight bounds the reset mails sent at once. A mail waits for its turn and is
	// never dropped: whether one is sent must not show in which other requests are.
	resetMailsInFlight = 2
	// resetRequestBudget bounds one request's work: the lookup, the link and its mail.
	resetRequestBudget = time.Minute
	// resetRequested is the one answer to a request for a reset link.
	resetRequested = "If the address belongs to a portal account, a link to choose a new password is on its way."
)

// RequestReset handles POST /api/v1/auth/password-reset/request: a person's own request for a
// reset link. It answers 202 and the same text for every address, before anything is looked up,
// and works on the request after it (portal.RequestReset), so neither the answer nor its timing
// says whether the address has an account or was mailed.
func (h *PasswordSetupHandler) RequestReset(c fiber.Ctx, p *apischema.Params) error {
	email, ip := strings.Clone(p.String("email")), strings.Clone(c.IP())
	work := h.requestReset
	if work == nil {
		work = portal.RequestReset
	}
	if h.pool != nil && h.mailer != nil {
		select {
		case h.resetSlots <- struct{}{}:
			h.spawn(func() {
				// No request's recover covers this goroutine: a panic here would end the process.
				defer func() {
					if r := recover(); r != nil {
						slog.Error("password reset request: panic", "panic", r)
					}
				}()
				ctx, cancel := context.WithTimeout(context.Background(), resetRequestBudget)
				defer cancel()
				link, issued, announce := func() (portal.ResetLink, bool, func()) {
					defer func() { <-h.resetSlots }()
					return work(ctx, h.resetDeps(), email, ip)
				}()
				if announce != nil {
					announce()
				}
				if issued {
					h.mailReset(ctx, link)
				}
			})
		default:
			if n := h.resetDropped.Add(1); n == 1 || n%100 == 0 {
				slog.Warn("password reset requests dropped: too many are being worked on", "dropped", n)
			}
		}
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"message": resetRequested})
}

// mailReset sends an issued link once a mail slot is free, waiting for one within the request's
// budget.
func (h *PasswordSetupHandler) mailReset(ctx context.Context, link portal.ResetLink) {
	select {
	case h.resetMailSlots <- struct{}{}:
		defer func() { <-h.resetMailSlots }()
		portal.MailReset(ctx, h.queries, h.mailer, link)
	case <-ctx.Done():
		slog.Warn("password reset email not sent: no mail could go out in time", "user_id", link.UserID)
	}
}

// resetDeps wires portal.RequestReset to the database, in one transaction of its own.
func (h *PasswordSetupHandler) resetDeps() portal.ResetRequestDeps {
	var pub audit.Publisher
	if h.eventPub != nil { // a nil *events.Publisher in the interface would not compare equal to nil
		pub = h.eventPub
	}
	return portal.ResetRequestDeps{Config: h.queries, Events: pub,
		Begin: func(ctx context.Context, fn func(portal.ResetRequestTx) error) error {
			tx, err := h.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
			if err != nil {
				return fmt.Errorf("begin reset request: %w", err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			if err := fn(h.queries.WithTx(tx)); err != nil {
				return err
			}
			return tx.Commit(ctx)
		}}
}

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
