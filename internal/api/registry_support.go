package api

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerSupportEndpoints declares Admin > Logs. mints says that there is a ticket service,
// which needs Redis; without one the page downloads the bundle with GET.
func registerSupportEndpoints(reg *Registry, h *handlers.SupportHandler, mints bool) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "support/logs",
		Description: "Report what Nexara keeps of its own logs in files on its data volume, for the server log and the " +
			"access log each: size_bytes, since (when the oldest file was begun, null when there is none) and " +
			"problem (why it is not being written, empty while it is). retention_seconds is LOG_RETENTION, 0 when every " +
			"line is kept; kept is false when it says to keep no files; nearly_full says that the volume is, so the " +
			"oldest files are removed.",
		Group:       "Support",
		Permissions: globalCheck("manage", "settings"),
		Parameters:  apischema.Properties{},
		Handler:     h.GetLogs,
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
