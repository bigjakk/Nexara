package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
)

// PasswordSetupHandler serves the public routes behind the emailed set-password and
// password-reset links, and the request for a reset link (password_reset.go). A link's
// token is read from the request body only: never from a query string, and never
// written to a log, an audit row or a response.
type PasswordSetupHandler struct {
	pool     txOptionsBeginner
	queries  *db.Queries
	eventPub *events.Publisher
	mailer   portal.Mailer // nil: no encryption key, so no reset link can be mailed
	// spawn runs a reset request's work after its answer (a goroutine; tests hold it), within
	// resetSlots requests at once; requestReset is that work (portal.RequestReset), and its link
	// is mailed within resetMailSlots mails at once.
	spawn          func(func())
	resetSlots     chan struct{}
	resetMailSlots chan struct{}
	requestReset   func(ctx context.Context, deps portal.ResetRequestDeps, email, ip string) (portal.ResetLink, bool, func())
	resetDropped   atomic.Int64
}

// NewPasswordSetupHandler creates the handler. mailer may be nil.
func NewPasswordSetupHandler(pool *pgxpool.Pool, queries *db.Queries, eventPub *events.Publisher, mailer portal.Mailer) *PasswordSetupHandler {
	h := &PasswordSetupHandler{queries: queries, eventPub: eventPub, mailer: mailer,
		spawn: func(fn func()) { go fn() }, resetSlots: make(chan struct{}, resetRequestsInFlight),
		resetMailSlots: make(chan struct{}, resetMailsInFlight), requestReset: portal.RequestReset}
	if pool != nil { // a nil *pgxpool.Pool in the interface would not compare equal to nil
		h.pool = pool
	}
	return h
}

// linkExpired is the one answer for a link that is unknown, used or expired: which
// of the three it is says nothing to someone holding a guess.
func linkExpired(c fiber.Ctx) error {
	return c.Status(fiber.StatusGone).JSON(fiber.Map{
		"error": "link_expired", "message": "This link has expired or was already used.",
	})
}

func setupLookupFailed(err error, attrs ...any) error {
	if isTransientDBError(err) {
		return withCause(err, fiber.NewError(fiber.StatusServiceUnavailable, "Could not check the link right now"), attrs...)
	}
	return InternalError(err, "Could not check the link", attrs...)
}

// setupCommitFailed is setupLookupFailed for a COMMIT of what (a setup or a reset), after
// which the password may be set or not: its 503 is logged too.
func setupCommitFailed(what string, userID uuid.UUID, err error) error {
	if isTransientDBError(err) {
		slog.Error(what+": commit failed", "user_id", userID, "error", err)
	}
	return setupLookupFailed(fmt.Errorf("%s: commit failed: %w", what, err), "user_id", userID)
}

// Check handles POST /api/v1/auth/password-setup/check: the address the link is for,
// without spending it, so a mail scanner that opens the page costs the person nothing.
func (h *PasswordSetupHandler) Check(c fiber.Ctx, p *apischema.Params) error {
	email, err := h.queries.CheckAccountSetupToken(c.Context(), auth.HashToken(p.String("token")))
	if errors.Is(err, pgx.ErrNoRows) {
		return linkExpired(c)
	}
	if err != nil {
		return setupLookupFailed(err)
	}
	return c.JSON(fiber.Map{"email": email})
}

// Setup handles POST /api/v1/auth/password-setup. One conditional statement spends the
// link (of two requests presenting it, one gets the row), and in the same transaction a
// compare-and-set on the empty hash sets the password, so a link is never spent without
// a password or a password set without its link. No session is issued.
func (h *PasswordSetupHandler) Setup(c fiber.Ctx, p *apischema.Params) error {
	password := p.String("password")
	// The policy first: a typo costs the person a retry, not their link.
	if err := auth.ValidatePasswordStrength(password); err != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": "weak_password", "message": err.Error()})
	}
	if h.pool == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Setting a password is unavailable")
	}
	hash := auth.HashToken(p.String("token"))

	// A cheap read ahead of the bcrypt, so a guessed link does not cost one.
	if _, err := h.queries.CheckAccountSetupToken(c.Context(), hash); errors.Is(err, pgx.ErrNoRows) {
		return linkExpired(c)
	} else if err != nil {
		return setupLookupFailed(err)
	}
	hashed, err := auth.HashPassword(password)
	if err != nil {
		return InternalError(err, "Failed to process password")
	}

	tx, err := h.pool.BeginTx(c.Context(), pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return setupLookupFailed(err)
	}
	defer func() { _ = tx.Rollback(c.Context()) }()
	q := h.queries.WithTx(tx)
	userID, err := q.SpendAccountSetupToken(c.Context(), hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return linkExpired(c)
	}
	if err != nil {
		return setupLookupFailed(err)
	}
	n, err := q.SetInvitedAccountPassword(c.Context(), db.SetInvitedAccountPasswordParams{ID: userID, PasswordHash: hashed})
	if err != nil {
		return setupLookupFailed(err)
	}
	if n == 0 {
		// The account has a password already, was deactivated or holds no place on a
		// machine any more: the link is not spent (the rollback undoes it) and the
		// answer is the same as for any bad link.
		return linkExpired(c)
	}
	if err := tx.Commit(c.Context()); err != nil {
		return setupCommitFailed("password setup", userID, err)
	}

	details, _ := json.Marshal(map[string]any{})
	AuditLogAs(c, h.queries, h.eventPub, userID, pgtype.UUID{}, "auth", userID.String(), "password_setup", details)
	return c.SendStatus(fiber.StatusNoContent)
}
