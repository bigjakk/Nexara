package handlers

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"
)

// InternalError is the 500 of a request that failed on Nexara's side. The caller is told
// message alone; cause goes to the server log, on the line LogFailedRequest writes, so a
// handler that returns one does not log it too. attrs are slog's keys and values for what
// neither says, such as whose account it was. A nil cause is left out.
func InternalError(cause error, message string, attrs ...any) error {
	return &causedError{answer: fiber.NewError(fiber.StatusInternalServerError, message), cause: cause, attrs: attrs}
}

// causedError unwraps to its answer and not to its cause: a cause can be what a caller asks
// errors.Is about (pgx.ErrNoRows), or a refusal with a status and a slug of its own, and
// neither may change what is answered.
type causedError struct {
	answer *fiber.Error
	cause  error
	attrs  []any
}

func (e *causedError) Error() string { return e.answer.Message }
func (e *causedError) Unwrap() error { return e.answer }

// LogFailedRequest writes the one line that a request answered with a 500 has in the server
// log: "error" is what the caller was told, and "cause" why, when err is an InternalError.
func LogFailedRequest(c fiber.Ctx, err error) {
	attrs := []any{"method", c.Method(), "path", c.Path(), "request_id", requestid.FromContext(c), "error", err}
	var causes []string
	// A cause can be another handler's InternalError, with a cause of its own.
	for caused := (*causedError)(nil); errors.As(err, &caused); err = caused.cause {
		attrs = append(attrs, caused.attrs...)
		if caused.cause != nil {
			causes = append(causes, caused.cause.Error())
		}
	}
	if len(causes) > 0 {
		attrs = append(attrs, "cause", strings.Join(causes, ": "))
	}
	slog.Error("a request failed", attrs...)
}
