package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/audit"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// upstreamRefusal is a 403 that is not Nexara refusing the caller: Proxmox or PBS
// refused Nexara's own token, and the answer says so. RecordRefusals leaves it out,
// so nobody is recorded as refused for a privilege the token lacks.
type upstreamRefusal struct{ err *fiber.Error }

func (e upstreamRefusal) Error() string { return e.err.Message }
func (e upstreamRefusal) Unwrap() error { return e.err }

// upstreamForbidden is the 403 for a call Proxmox or PBS refused Nexara. cause, what they said,
// goes to the server log: the access log's 403 alone reads as Nexara refusing the caller.
func upstreamForbidden(cause error, message string) error {
	return withCause(cause, upstreamRefusal{err: fiber.NewError(fiber.StatusForbidden, message)})
}

// reworded is mapped with another message. It stays an upstream refusal when it is one, and
// keeps its cause.
func reworded(mapped error, code int, message string) error {
	var answer error = fiber.NewError(code, message)
	if upstream := (upstreamRefusal{}); errors.As(mapped, &upstream) {
		answer = upstreamRefusal{err: fiber.NewError(fiber.StatusForbidden, message)}
	}
	if caused := (*causedError)(nil); errors.As(mapped, &caused) {
		return withCause(caused.cause, answer, caused.attrs...)
	}
	return answer
}

// RecordRefusals writes a request_refused audit row when a signed-in account's
// request is answered 403, whichever check refused it: a permission, a portal
// machine's rules, a route no API key may use, a socket. It asks the answer rather
// than each check, so a check added later is covered. One row an hour per account
// (or API key), method and route (audit.RequestRefusal). A refused read is routine
// (audit log only): a page may ask for what its viewer cannot see. A refused change
// shows in the Activity feed as well.
//
// It sits inside the access logger and outside the routes, so it sees the error a
// handler returned before the logger turns it into the answer.
func RecordRefusals(queries *db.Queries, rdb *redis.Client, eventPub *events.Publisher) fiber.Handler {
	return func(c fiber.Ctx) error {
		err := c.Next()
		userID, _ := c.Locals("user_id").(uuid.UUID)
		if userID == uuid.Nil || !refusedCaller(c, err) || c.Locals(audit.LocalRefusalAudited) != nil {
			return err
		}
		apiKeyID, _ := c.Locals(LocalsAPIKeyID).(uuid.UUID)
		method := c.Method()
		if details, write := audit.RequestRefusal(c.Context(), rdb, userID, apiKeyID, method, c.Route().Path); write {
			routine := method == fiber.MethodGet || method == fiber.MethodHead
			writeAudit(c, queries, eventPub, userID, pgtype.UUID{}, audit.ConsoleRefusalResource, userID.String(),
				audit.RequestRefused, details, routine)
		}
		return err
	}
}

// refusedCaller reports whether the answer is Nexara's own 403.
func refusedCaller(c fiber.Ctx, err error) bool {
	if err == nil {
		return c.Response().StatusCode() == fiber.StatusForbidden
	}
	var upstream upstreamRefusal
	var fe *fiber.Error
	return !errors.As(err, &upstream) && errors.As(err, &fe) && fe.Code == fiber.StatusForbidden
}
