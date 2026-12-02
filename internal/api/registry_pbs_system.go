package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSSystemEndpoints declares the routes of a PBS server's system
// configuration (the Configuration tabs Notes, Network/Time and Other): node
// options and notes, DNS and time, and network interfaces. Each is a host route
// of the "PBS Server" group and gates through requirePBSHostPerm.
func registerPBSSystemEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/options",
		Description: "Read the server's node options (node.cfg) under PBS's own names, and the save token a change " +
			"sends back, answered as {\"config\", \"save_token\"}: email-from, http-proxy, default-lang, " +
			"consent-text, location (PBS 4.2.1), the two cipher lists and task-log-max-days. The notes and the " +
			"ACME keys are not in it. The HTTP proxy's credentials are masked unless the caller holds " +
			"manage:pbs. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is " +
			"standalone; PBS asks Nexara's token for Sys.Audit on /system.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSNodeOptions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/notes",
		Description: "Read the server's notes (node.cfg's description) and the save token a change sends back, " +
			"answered as {\"description\", \"save_token\"}. Notes may hold credentials, so reading them takes " +
			"the permission that changes them: manage:pbs on the server's cluster, or the instance-wide " +
			"manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /system.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSNodeNotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/node/options",
		Description: "Change the server's node options and notes, as PBS's Other tab and Notes do: only what the " +
			"body names is sent, an option sent empty is cleared, delete clears the options it names, and " +
			"save_token, the one the read answered, makes the change fail with 409 when node.cfg has changed " +
			"since. PBS refuses an option it does not know and changes nothing. Requires manage:pbs on the " +
			"server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token " +
			"for Sys.Modify on /system. Audited as pbs_node_options_updated, naming the keys it set or cleared, " +
			"never their values.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(pbsNodeOptionParams()),
		Handler:     h.UpdatePBSNodeOptions,
	})
}

// pbsNodeDeletable are the node options a change may clear: PBS's own
// (api2/node/config.rs DeletableProperty) less the ACME ones, which the
// certificates area owns.
var pbsNodeDeletable = []string{
	"http-proxy", "email-from", "ciphers-tls-1.3", "ciphers-tls-1.2", "default-lang", "description",
	"task-log-max-days", "consent-text", "location",
}

// pbsNodeLanguages are the GUI languages PBS's default-lang accepts
// (pbs-api-types Translation).
var pbsNodeLanguages = []string{
	"ar", "ca", "da", "de", "en", "es", "eu", "fa", "fr", "gl", "he", "hu", "it", "ja", "kr", "nb", "nl", "nn",
	"pl", "pt_BR", "ru", "sl", "sv", "tr", "zh_CN", "zh_TW",
}

// pbsCipherParam is a cipher list as PBS's schema takes it; empty clears it.
func pbsCipherParam(description string) apischema.Property {
	return apischema.Property{
		Type: apischema.String, Optional: true, Typetext: "<ciphers>", Description: description,
		Pattern: `^[0-9A-Za-z_:, +!\-@=.]*$`, MaxLength: apischema.Ptr(1024),
	}
}

// pbsNodeOptionParams are the node options and notes a change may set, under
// PBS's own names (pbs-api-types NodeConfigUpdater), so a value the read
// answered can be sent back as it was. PBS judges the rest itself.
func pbsNodeOptionParams() apischema.Properties {
	return apischema.Properties{
		"email-from": {
			Type: apischema.String, Optional: true, Typetext: "<address>", MaxLength: apischema.Ptr(64),
			Description: "The address the server's mail is sent from. Empty clears it.",
		},
		"http-proxy": {
			Type: apischema.String, Optional: true, Typetext: "[http://]<host>[:port]", MaxLength: apischema.Ptr(128),
			Description: "The HTTP proxy the server uses; may carry credentials. Empty clears it.",
		},
		"default-lang": {
			Type: apischema.String, Optional: true, Typetext: "<language>", Enum: slices.Clone(pbsNodeLanguages),
			Description: "The language the web interface opens in. Cleared with delete.",
		},
		"consent-text": {
			Type: apischema.String, Optional: true, Typetext: "<base64>", MaxLength: apischema.Ptr(65536),
			Description: "The consent banner shown before sign-in, base64 as PBS's own page sends it. Empty clears it.",
		},
		"location": {
			Type: apischema.String, Optional: true, Typetext: "<property string>", MaxLength: apischema.Ptr(512),
			Description: "Where the server is, a property string of name, latitude and longitude (PBS 4.2.1). Empty clears it.",
		},
		"ciphers-tls-1.2": pbsCipherParam("The OpenSSL cipher list for TLS 1.2 and below; the proxy needs a restart. Empty clears it."),
		"ciphers-tls-1.3": pbsCipherParam("The OpenSSL cipher suites for TLS 1.3; the proxy needs a restart. Empty clears it."),
		"task-log-max-days": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Typetext: "<days>",
			Description: "How many days task logs are kept.",
		},
		"description": {
			Type: apischema.String, Optional: true, Typetext: "<notes>", MaxLength: apischema.Ptr(65536),
			Pattern:     `^(?:[[:^cntrl:]]|[\t\n])*$`,
			Description: "The server's notes, Markdown, up to 64 KiB (Nexara's limit; PBS sets none). Empty clears them.",
		},
		"delete": {
			Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String, Enum: slices.Clone(pbsNodeDeletable)},
			Description: "The options to clear.",
		},
		"save_token": pbsSaveTokenParam,
	}
}
