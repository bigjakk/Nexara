package app

import (
	"log/slog"

	"github.com/bigjakk/nexara/internal/events"
	proxsyslog "github.com/bigjakk/nexara/internal/syslog"
)

// NewCLIPublisher is the event publisher of a command run beside the server, such as
// nexara reset-password: without Redis nothing is announced to browsers, and the audit
// rows it writes reach the syslog forwarder fwd as the server's do. It is built here,
// with every other publisher (guard_test.go).
func NewCLIPublisher(logger *slog.Logger, fwd *proxsyslog.Forwarder) *events.Publisher {
	pub := events.NewPublisher(nil, logger)
	pub.SetSyslogForwarder(fwd)
	return pub
}
