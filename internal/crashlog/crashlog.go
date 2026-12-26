// Package crashlog adds to a logged panic the stack it was raised on. A recover() is
// handed what was raised, not where; the stack says where, and is gone once the deferred
// function that caught it returns.
package crashlog

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
)

// WithStacks is h with a "stack" on every line that holds a "panic", or a "panic_type"
// where the value itself is kept out of the log. Every recover() logs what it caught as
// one of the two, in the deferred function that caught it (TestGuard_EveryRecoverLogsItsPanic).
func WithStacks(h slog.Handler) slog.Handler { return handler{h} }

type handler struct{ slog.Handler }

func (h handler) Handle(ctx context.Context, r slog.Record) error {
	caught := false
	r.Attrs(func(a slog.Attr) bool {
		caught = a.Key == "panic" || a.Key == "panic_type"
		return !caught
	})
	if caught {
		r = r.Clone()
		r.AddAttrs(slog.String("stack", raisedOn()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(attrs)}
}

func (h handler) WithGroup(name string) slog.Handler { return handler{h.Handler.WithGroup(name)} }

// raisedOn is the stack from the panic down. What stands above it is the deferred function
// and the logging.
func raisedOn() string {
	stack := string(debug.Stack())
	if i := strings.Index(stack, "\npanic("); i >= 0 {
		return stack[i+1:]
	}
	return stack
}
