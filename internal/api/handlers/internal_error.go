package handlers

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/requestid"

	"github.com/bigjakk/nexara/internal/logonce"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
)

// InternalError is the 500 of a request that failed on Nexara's side. The caller is told
// message alone; cause goes to the server log, on the line LogFailedRequest writes, so a
// handler that returns one does not log it too. attrs are slog's keys and values for what
// neither says, such as whose account it was. A nil cause is left out.
func InternalError(cause error, message string, attrs ...any) error {
	return withCause(cause, fiber.NewError(fiber.StatusInternalServerError, message), attrs...)
}

// withCause is answer with its cause, as an InternalError has one, for a request that failed
// elsewhere: a 502, 503 or 504, or the 403 of Proxmox refusing Nexara's token. A cause the
// caller must not see goes in; one the log must not have either, such as a webhook's address,
// does not.
func withCause(cause, answer error, attrs ...any) error {
	return &causedError{answer: answer, cause: cause, attrs: attrs}
}

// causedError unwraps to its answer and not to its cause: a cause can be what a caller asks
// errors.Is about (pgx.ErrNoRows), or a refusal with a status and a slug of its own, and
// neither may change what is answered.
type causedError struct {
	answer error
	cause  error
	attrs  []any
}

func (e *causedError) Error() string { return e.answer.Error() }
func (e *causedError) Unwrap() error { return e.answer }

// failedReads are the reads that failed elsewhere lately. An open page asks again every few
// seconds for as long as a node is down.
var failedReads = logonce.New(10*time.Minute, 1000)

// LogFailedRequest writes the line a failed request has in the server log: an error for a 500,
// which is Nexara's own failure, and a warning for one that failed elsewhere, for a read that
// keeps failing one now and then. A read told that the cluster has no Ceph has none. "error" is
// what the caller was told, and "cause" why, where the answer has one. Any other status is an
// answer, and has a line only when it was given a cause.
func LogFailedRequest(c fiber.Ctx, status int, err error) {
	write := slog.Warn
	switch status {
	case fiber.StatusInternalServerError:
		write = slog.Error
	case fiber.StatusBadGateway, fiber.StatusServiceUnavailable, fiber.StatusGatewayTimeout:
		// Proxmox answers so when nothing is wrong, and the page of every cluster asks.
		if c.Method() == fiber.MethodGet && (proxmox.IsCephNotInstalled(err) || proxmox.IsCephNotInitialized(err)) {
			return
		}
	default:
		if !errors.As(err, new(*causedError)) {
			return
		}
	}
	attrs := []any{"method", c.Method(), "path", c.Path(), "status", status, "request_id", requestid.FromContext(c), "error", err}
	var causes []string
	// A cause can be another handler's answer, with a cause of its own.
	for caused := (*causedError)(nil); errors.As(err, &caused); err = caused.cause {
		attrs = append(attrs, caused.attrs...)
		if caused.cause != nil {
			causes = append(causes, caused.cause.Error())
		}
	}
	// A failed call's text holds its whole URL, and a download's address can hold a password.
	cause := redact.URLs(strings.Join(causes, ": "))
	if cause != "" {
		attrs = append(attrs, "cause", cause)
	}
	if status != fiber.StatusInternalServerError && c.Method() == fiber.MethodGet &&
		!failedReads.Due(c.Path()+" "+strings.Map(noDigits, cause)) {
		return
	}
	write("a request failed", attrs...)
}

// noDigits drops what differs between two failures of one cause: a local port, a time.
func noDigits(r rune) rune {
	if r >= '0' && r <= '9' {
		return -1
	}
	return r
}
