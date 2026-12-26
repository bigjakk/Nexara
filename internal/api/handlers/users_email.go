package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// A change of a local account's address, the sign-in name and where password links go:
// whoever receives them controls the account, so the gates are as wide as what the
// account holds.

// userEmailChangedAction is the audit action of a change of address, with the old and the new.
const userEmailChangedAction = "user_email_changed"

// emailRefusal is a refusal of a change of address, which the edit dialog shows on the field.
type emailRefusal struct {
	status        int
	code, message string
}

func (e *emailRefusal) Error() string { return e.message }

var (
	errEmailInvalid   = &emailRefusal{fiber.StatusUnprocessableEntity, "invalid_email", "Enter a plain email address."}
	errEmailNotLocal  = &emailRefusal{fiber.StatusUnprocessableEntity, "not_local", "This account signs in through a directory or single sign-on, so its email address is changed there."}
	errServiceUser    = &emailRefusal{fiber.StatusUnprocessableEntity, "service_user", "A service user has no email address, and its name cannot be changed."}
	errEmailTaken     = &emailRefusal{fiber.StatusConflict, "email_taken", "Another account has this email address."}
	errAccountChanged = &emailRefusal{fiber.StatusConflict, "account_changed", "The account changed while you were editing it. Nothing was saved; try again."}
)

// renderEmailError answers err: a refusal as {error, message}, anything else as it is.
func renderEmailError(c fiber.Ctx, err error) error {
	var r *emailRefusal
	if errors.As(err, &r) {
		return c.Status(r.status).JSON(fiber.Map{"error": r.code, "message": r.message})
	}
	return err
}

const (
	emailNotDoneMessage     = "Failed to update the user; nothing was changed."
	emailUnconfirmedMessage = "The change could not be confirmed: it may or may not have been saved. " +
		"Check the account; repeating the request is safe."
	// One text for both conditional rules, which does not say which one refused.
	emailForbiddenMessage = "Changing this account's email address needs more than user management. " +
		"An account with a role also needs manage:role; one with portal machines also needs manage:portal " +
		"and the rights a handover needs on their clusters."
)

// dbFailure answers a database failure and has it logged once, as what: 503 when the
// database was away, logged here, else a 500, which LogFailedRequest logs.
func dbFailure(err error, message, what string, attrs ...any) error {
	if isTransientDBError(err) {
		slog.Warn(what, append(attrs, "error", err)...)
		return fiber.NewError(fiber.StatusServiceUnavailable, message)
	}
	return InternalError(fmt.Errorf("%s: %w", what, err), message, attrs...)
}

// emailFacts is what an account holds that decides who may change its address.
type emailFacts struct {
	privileged bool // any role assignment at any scope, or the legacy admin tier
	pending    bool // a portal invite's account with no password yet
	places     []db.ListPortalPlacesOfRow
}

func (f emailFacts) portalAccount() bool { return f.pending || len(f.places) > 0 }

func (f emailFacts) equal(g emailFacts) bool {
	return f.privileged == g.privileged && f.pending == g.pending && slices.Equal(f.places, g.places)
}

func emailFactsOf(ctx context.Context, q *db.Queries, user db.User) (emailFacts, error) {
	roles, err := q.CountUserRoleAssignments(ctx, user.ID)
	if err != nil {
		return emailFacts{}, err
	}
	places, err := q.ListPortalPlacesOf(ctx, user.ID)
	if err != nil {
		return emailFacts{}, err
	}
	return emailFacts{privileged: roles > 0 || user.Role == "admin", pending: pendingAccount(user), places: places}, nil
}

// requireEmailChange is what a caller must hold beyond manage:user to give another
// account a new address. For a portal account it is what giving each of its machines to
// someone takes (requireHandoverPerms), since the new address receives its links: more
// than the reset-link route asks, which only mails the address already there.
func requireEmailChange(c fiber.Ctx, f emailFacts) error {
	err := emailChangePerms(c, f)
	var fe *fiber.Error
	if errors.As(err, &fe) && fe.Code == fiber.StatusForbidden {
		return fiber.NewError(fiber.StatusForbidden, emailForbiddenMessage)
	}
	return err
}

func emailChangePerms(c fiber.Ctx, f emailFacts) error {
	if f.privileged {
		if err := requirePerm(c, "manage", "role"); err != nil {
			return err
		}
	}
	if !f.portalAccount() {
		return nil
	}
	if err := requirePerm(c, "manage", "portal"); err != nil {
		return err
	}
	for _, p := range f.places {
		if err := requireHandoverPerms(c, p.ClusterID, guestKind(p.GuestType), handoverNeeds...); err != nil {
			return err
		}
	}
	return nil
}

// emailChange is a change of address that has passed every check that needs no transaction.
type emailChange struct {
	old, new string
	facts    emailFacts
}

// prepareEmailChange checks a new, trimmed address for the account. An unchanged one is
// no change (nil). The caller's own account needs nothing beyond the route's manage:user
// (they control it already) but an interactive session: a key's authority is what its
// owner may do, not where their sign-in and password links go.
func (h *UserHandler) prepareEmailChange(c fiber.Ctx, user db.User, email string) (*emailChange, error) {
	if email == user.Email {
		return nil, nil
	}
	if user.AuthSource == authSourceService {
		return nil, errServiceUser
	}
	// The invite's rule, as account creation's: plain ASCII, since a look-alike of another
	// address shares its sign-in lockout (loginSubjectUnder). Asked before anything about
	// the account, so a malformed address tells nothing of it.
	email, err := portal.ParseInviteAddress(email)
	if err != nil {
		return nil, errEmailInvalid
	}
	if user.AuthSource != "local" {
		return nil, errEmailNotLocal
	}
	facts, err := emailFactsOf(c.Context(), h.queries, user)
	if err != nil {
		return nil, InternalError(err, "Failed to check the account")
	}
	if callerID, _ := c.Locals("user_id").(uuid.UUID); callerID != user.ID {
		if err := requireEmailChange(c, facts); err != nil {
			return nil, err
		}
	} else if !AuthenticatedWithSession(c) {
		return nil, fiber.NewError(fiber.StatusForbidden, "Changing your own email address takes a sign-in, not an API key.")
	}
	return &emailChange{old: user.Email, new: email, facts: facts}, nil
}

// changeEmail writes the change, any profile fields sent with it, the spending of the
// account's links and the end of its sessions in ONE transaction (see deactivate for the
// bound, the isolation level and the three outcomes).
func (h *UserHandler) changeEmail(c fiber.Ctx, profile db.UpdateUserProfileParams, ch *emailChange) (user db.User, revoked []uuid.UUID, unconfirmed bool, err error) {
	if h.pool == nil {
		return db.User{}, nil, false, fiber.NewError(fiber.StatusInternalServerError, emailNotDoneMessage)
	}
	d := h.dbTimeout
	if d <= 0 {
		d = authDBTimeout
	}
	ctx, cancel := context.WithTimeout(c.Context(), d)
	defer cancel()

	notDone := func(step string, err error) (db.User, []uuid.UUID, bool, error) {
		return db.User{}, nil, false, dbFailure(err, emailNotDoneMessage, "change email: could not "+step+"; nothing was changed", "user_id", profile.ID)
	}
	tx, err := h.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return notDone("start the transaction", err)
	}
	defer releaseTx(tx, "change email")()
	qx := h.queries.WithTx(tx)

	// Register's lock first: an account it is creating is seen, or sees this change.
	if err := qx.LockAccountCreation(ctx, firstUserAdvisoryLockKey); err != nil {
		return notDone("take the registration lock", err)
	}
	if err := auth.LockEmailChange(ctx, qx, profile.ID, ch.new); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.User{}, nil, false, fiber.NewError(fiber.StatusNotFound, userNotFoundMessage)
		}
		return notDone("lock the account", err)
	}
	// The permissions were checked on what the account held before the lock.
	current, err := qx.GetUserByID(ctx, profile.ID)
	if err != nil {
		return notDone("read the account", err)
	}
	facts, err := emailFactsOf(ctx, qx, current)
	if err != nil {
		return notDone("check the account", err)
	}
	if current.AuthSource != "local" || current.Email != ch.old || !facts.equal(ch.facts) {
		return db.User{}, nil, false, errAccountChanged
	}
	if profile.DisplayName.Valid || profile.IsActive.Valid || profile.Role.Valid {
		if _, err := qx.UpdateUserProfile(ctx, profile); err != nil {
			return notDone("update the account", err)
		}
	}
	revoked, err = auth.ApplyEmailChange(ctx, qx, profile.ID, ch.new)
	if errors.Is(err, auth.ErrEmailTaken) {
		return db.User{}, nil, false, errEmailTaken
	}
	if err != nil {
		return notDone("change the address", err)
	}
	if user, err = qx.GetUserByID(ctx, profile.ID); err != nil {
		return notDone("read the account", err)
	}
	if err := tx.Commit(ctx); err != nil {
		if !commitOutcomeUnknown(err) {
			return notDone("commit", err)
		}
		if isTransientDBError(err) {
			slog.Error("change email: the commit's outcome is UNCONFIRMED", "user_id", profile.ID, "error", err)
			return db.User{}, nil, true, fiber.NewError(fiber.StatusServiceUnavailable, emailUnconfirmedMessage)
		}
		return db.User{}, nil, true, InternalError(fmt.Errorf("the commit's outcome is UNCONFIRMED: %w", err), emailUnconfirmedMessage, "user_id", profile.ID)
	}
	return user, revoked, false, nil
}

// auditEmailChange records the change, and user_updated beside it when other fields went
// with it.
func (h *UserHandler) auditEmailChange(c fiber.Ctx, profile db.UpdateUserProfileParams, ch *emailChange, unconfirmed bool) {
	row := func(action string, details map[string]string) {
		if unconfirmed {
			details["outcome"] = "unconfirmed"
		}
		raw, _ := json.Marshal(details)
		h.withFollowUp(c, func() {
			AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, "user", profile.ID.String(), action, raw)
		})
	}
	row(userEmailChangedAction, map[string]string{"email": ch.new, "previous_email": ch.old})
	if profile.DisplayName.Valid || profile.IsActive.Valid || profile.Role.Valid {
		row("user_updated", map[string]string{"email": ch.new})
	}
}
