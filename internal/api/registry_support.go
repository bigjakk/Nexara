package api

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// uiCrashLimiter caps the web UI crashes one account may have logged at 20 an hour. A browser
// sends five for each page load at most, and what is logged is kept.
func (s *Server) uiCrashLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        20,
		Expiration: time.Hour,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":ui-crash"
			}
			return c.IP() + ":ui-crash"
		},
	})
}

// registerSupportEndpoints declares Admin > Logs, and where the web UI tells of its crashes.
// mints says that there is a ticket service, which needs Redis; without one the page downloads
// the bundle with GET.
func registerSupportEndpoints(reg *Registry, h *handlers.SupportHandler, mints bool, uiCrashes fiber.Handler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "support/ui-crashes",
		Description: "Note a crash of the web UI in the server log, with the caller's account and browser: only the " +
			"browser knows of it. The web UI calls this for whoever is signed in. The line stays in this Nexara's log; " +
			"nothing is sent on. At most 20 an hour per account.",
		Group:       "Support",
		Permissions: Permissions{SelfService: "adds a line to the server log in the caller's own name, and reads and changes nothing"},
		Parameters: apischema.Properties{
			"error": {
				Type: apischema.String, Source: apischema.SourceBody, MaxLength: apischema.Ptr(1000), Typetext: "<string>",
				Description: "What was raised: its name and message.",
			},
			"page": {
				Type: apischema.String, Source: apischema.SourceBody, MaxLength: apischema.Ptr(300), Typetext: "<path>",
				Description: "The path of the page it was raised on, without the query.",
			},
			"stack": {
				Type: apischema.String, Source: apischema.SourceBody, Optional: true, MaxLength: apischema.Ptr(8000), Typetext: "<string>",
				Description: "The script's stack where it was raised.",
			},
			"component_stack": {
				Type: apischema.String, Source: apischema.SourceBody, Optional: true, MaxLength: apischema.Ptr(8000), Typetext: "<string>",
				Description: "The components it was raised in, for an error raised while drawing.",
			},
		},
		RateLimiter: uiCrashes,
		Handler:     h.ReportUICrash,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "support/logs",
		Description: "Report what Nexara keeps of its own logs in files on its data volume, for the server log and the " +
			"access log each: size_bytes, since (when the oldest file was begun, null when there is none) and " +
			"problem (why it is not being written, empty while it is). retention_seconds is LOG_RETENTION, 0 when every " +
			"line is kept; kept is false when it says to keep no files; nearly_full says that the volume is, so the " +
			"oldest files are removed. level is LOG_LEVEL, and verbose_until when verbose logging ends, null while it is off.",
		Group:       "Support",
		Permissions: globalCheck("manage", "settings"),
		Parameters:  apischema.Properties{},
		Handler:     h.GetLogs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pathPrefix + "support/verbose-logging",
		Description: "Turn on verbose logging for a while, without a restart: Nexara logs as with LOG_LEVEL=debug until " +
			"verbose_until, which it answers, and then as before. Turning it on again sets a new end. Every replica " +
			"follows within a minute. Audited.",
		Group:       "Support",
		Permissions: globalCheck("manage", "settings"),
		Parameters: apischema.Properties{
			"duration": {
				Type: apischema.String, Source: apischema.SourceBody, Enum: handlers.VerboseDurationKeys(),
				Typetext:    "<" + strings.Join(handlers.VerboseDurationKeys(), "|") + ">",
				Description: "How long it stays on.",
			},
		},
		Handler: h.TurnOnVerbose,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        pathPrefix + "support/verbose-logging",
		Description: "Turn off verbose logging before its time. Every replica follows within a minute. Audited.",
		Group:       "Support",
		Permissions: globalCheck("manage", "settings"),
		Parameters:  apischema.Properties{},
		Handler:     h.TurnOffVerbose,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   handlers.SupportBundlePath,
		Description: "Download a zip for a support request: about.txt (the version, and what is in the zip), nexara.log " +
			"(the server log), access.log when asked for, failed-tasks.json, connections.json (each cluster, PBS " +
			"server and Redis checked on the spot, within 8 seconds, and what Nexara last saw of the rest) and " +
			"settings.json. Passwords, tokens and keys are masked; names, email and IP addresses, and URLs are not. It holds what " +
			"these permissions show in the rest of Nexara, so it needs all of them, install-wide. Audited.",
		Group:       "Support",
		Permissions: supportBundlePermissions(),
		Parameters:  supportBundleParams(apischema.SourceQuery),
		Handler:     h.GetBundle,
	})
	if !mints {
		return
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   handlers.SupportBundlePath,
		Description: "Start the download of a support bundle, as GET builds it, in a browser: answered as {ticket, " +
			"expires_in} for GET /downloads/{ticket}, which streams it to disk however large it is. Needs Redis.",
		Group:       "Support",
		Permissions: supportBundlePermissions(),
		Parameters:  supportBundleParams(apischema.SourceBody),
		Handler:     h.MintBundle,
	})
}

func supportBundlePermissions() Permissions {
	all := make([]Check, len(handlers.SupportBundleNeeds))
	for i, need := range handlers.SupportBundleNeeds {
		all[i] = Check{Action: need.Action, Resource: need.Resource, Scope: ScopeGlobal}
	}
	return Permissions{AllOf: all}
}

func supportBundleParams(source apischema.Source) apischema.Properties {
	return apischema.Properties{
		"range": {
			Type: apischema.String, Source: source, Optional: true, Default: "24h",
			Enum:        handlers.SupportRangeKeys(),
			Typetext:    "<" + strings.Join(handlers.SupportRangeKeys(), "|") + ">",
			Description: "How far back the logs and the failed tasks go; all is everything Nexara has.",
		},
		"access_log": {
			Type: apischema.Boolean, Source: source, Optional: true, Default: false,
			Typetext:    "<boolean>",
			Description: "Include the access log: one line for each request, with the client's address and account id.",
		},
	}
}
