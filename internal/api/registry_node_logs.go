package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// Proxmox's pattern for a cursor (pve-manager PVE/API2/AccessLog.pm), and for
// a package name in the history (PVE/API2/APT.pm).
const (
	accessLogCursorPattern = `^[A-Za-z0-9._-]+$`
	aptHistoryPackageRule  = `^[a-z0-9][-+.a-z0-9]+$`
)

func accessLogText(maxLen int, description string) apischema.Property {
	return optString(maxLen, "<string>", description)
}

func accessLogCursor(description string) apischema.Property {
	p := optString(128, "<cursor>", description)
	p.Pattern = accessLogCursorPattern
	return p
}

func accessLogInt(minimum, maximum float64, description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Integer,
		Optional:    true,
		Minimum:     apischema.Ptr(minimum),
		Maximum:     apischema.Ptr(maximum),
		Typetext:    "<integer>",
		Description: description,
	}
}

// accessLogFilterParams are the filters of the access log and of its
// statistics, under snake_case names; Proxmox's own are hyphenated.
func accessLogFilterParams() apischema.Properties {
	const maxUnix = 253402300799
	return apischema.Properties{
		"auth_id": accessLogText(1024, "Only requests whose user or API token contains this text, ignoring case, "+
			"so a user also matches its own API tokens."),
		"auth_id_exact": optTristateBool("Whether auth_id only matches itself as a whole, so a user does not match " +
			"its API tokens, and - matches requests without any."),
		"client": {
			Type:        apischema.String,
			Optional:    true,
			Format:      "ip",
			Typetext:    "<ip>",
			Description: "Only requests from this client address.",
		},
		"method":     accessLogText(32, "Only requests with this HTTP method."),
		"path":       accessLogText(1024, "Only requests whose path contains this text."),
		"path_group": accessLogText(1024, "Only requests whose path falls into this group, as the statistics list them."),
		"search":     accessLogText(1024, "Only requests whose client address, user or path contains this text, ignoring case."),
		"min_status": accessLogInt(100, 999, "Only responses with a known HTTP status code of at least this value."),
		"max_status": accessLogInt(100, 999, "Only responses with a known HTTP status code of at most this value."),
		"since":      accessLogInt(0, maxUnix, "Only requests logged at or after this unix time."),
		"until":      accessLogInt(0, maxUnix, "Only requests logged at or before this unix time."),
	}
}

// aptTransactionParams name an apt transaction, as the history lists it:
// start-time with start-index.
func aptTransactionParams() apischema.Properties {
	return apischema.Properties{
		"start_time": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(0.0),
			Typetext:    "<integer>",
			Description: "Start time of the transaction, as the history lists it.",
		},
		"start_index": accessLogInt(0, 4294967295, "Start index of the transaction, as the history lists it; omitted, 0."),
	}
}

// registerNodeLogEndpoints declares the node reads pve-manager 9.2.31 brought: the
// access log and the apt history. A node before 9.2.31 answers 501, which the
// handlers word as "needs Proxmox VE 9.2.31".
func registerNodeLogEndpoints(reg *Registry, h *handlers.NodeHandler) {
	logParams := accessLogFilterParams()
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/access-log",
		Description: "Read a page of a node's API access log, newest request first, as Proxmox's Access Log " +
			"panel does (Proxmox VE 9.2.31; an older node answers 501). Page back with cursor, the next-cursor of " +
			"the previous page; follow the log with after, the head-cursor of an earlier page, which cannot be " +
			"combined with cursor. The answer is Proxmox's: entries (time, utc-offset, auth-id, client, method, " +
			"uri, status, size), gaps, invalid-lines, next-cursor, head-cursor and whether the page is complete. " +
			"Proxmox redacts query values for every caller but root@pam, so a token reads them redacted. " +
			"Proxmox asks Sys.Syslog on the node, so Nexara asks manage:node: pveproxy logs every request, " +
			"which includes the keys a console sent.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(withParams(logParams, apischema.Properties{
			"after":  accessLogCursor("Only the requests logged after this position, the head-cursor of an earlier page."),
			"cursor": accessLogCursor("Continue with the requests logged before this position, the next-cursor of the previous page."),
			"limit":  accessLogInt(1, 1000, "The most requests to return; Proxmox's default is 500."),
		})),
		Handler: h.GetNodeAccessLog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/access-log/stats",
		Description: "Statistics of a node's API access log over the same filters: the totals, a histogram, and " +
			"the clients, users, path groups and statuses with the most requests (Proxmox VE 9.2.31; an older " +
			"node answers 501). bucket is the histogram's bucket length in seconds, top how many values each " +
			"table lists (Proxmox's default is 10). Proxmox asks Sys.Syslog on the node, so Nexara asks manage:node.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(withParams(logParams, apischema.Properties{
			"bucket": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(1.0),
				Typetext:    "<integer>",
				Description: "The length of a histogram bucket in seconds; Proxmox picks at most 300 buckets when it is not set.",
			},
			"top": accessLogInt(1, 100, "How many values with the most requests each table lists."),
		})),
		Handler: h.GetNodeAccessLogStats,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/apt/history",
		Description: "List the apt transactions on a node, as Proxmox's Updates > History does (Proxmox VE 9.2.31; an " +
			"older node answers 501): command-line, comment, start-time, start-index, end-time, error, running, " +
			"requested-by and the packages each changed. Proxmox asks Sys.Audit on the node.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters: nodeParams(apischema.Properties{
			"limit": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(1.0),
				Typetext:    "<integer>",
				Description: "List at most this many transactions.",
			},
			"package": {
				Type:        apischema.String,
				Optional:    true,
				Pattern:     aptHistoryPackageRule,
				MaxLength:   apischema.Ptr(128),
				Typetext:    "<package>",
				Description: "Only transactions that changed this package.",
			},
			"since": accessLogInt(0, 253402300799, "Only transactions that started at or after this unix time."),
			"until": accessLogInt(0, 253402300799, "Only transactions that started at or before this unix time."),
		}),
		Handler: h.GetNodeAptHistory,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/apt/transaction-changelogs",
		Description: "The changelog entries of one apt transaction, grouped by source package like All Changelogs " +
			"(Proxmox VE 9.2.31; an older node answers 501). Name the transaction by start_time and start_index " +
			"from the history. Proxmox asks Sys.Audit on the node.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(aptTransactionParams()),
		Handler:     h.GetNodeAptTransactionChangelogs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/apt/termlog",
		Description: "The terminal output of one apt transaction, answered as {\"text\"} with bold, dim and the basic " +
			"colours kept as SGR escape sequences (Proxmox VE 9.2.31; an older node answers 501). Name the " +
			"transaction by start_time and start_index from the history. Proxmox asks Sys.Syslog on the node, so Nexara asks manage:node.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(aptTransactionParams()),
		Handler:     h.GetNodeAptTermlog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/apt/installed-changelog",
		Description: "The changelog entries of an installed package, newest first, optionally only those later than " +
			"since_version and up to to_version (Proxmox VE 9.2.31; an older node answers 501). Proxmox asks " +
			"Sys.Audit on the node.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters: nodeParams(apischema.Properties{
			"name": {
				Type:        apischema.String,
				Pattern:     aptHistoryPackageRule,
				MaxLength:   apischema.Ptr(128),
				Typetext:    "<package>",
				Description: "Name of the installed package.",
			},
			"since_version": optString(128, "<version>", "Only the entries of versions later than this one."),
			"to_version":    optString(128, "<version>", "Only the entries of versions up to and including this one."),
		}),
		Handler: h.GetNodeAptInstalledChangelog,
	})
}
