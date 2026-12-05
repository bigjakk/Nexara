package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsAccessLogCursor is a cursor as the Proxmox Backup Server takes it: 1 to 128
// characters and no pattern (Proxmox VE's is limited to word characters).
func pbsAccessLogCursor(description string) apischema.Property {
	p := optString(128, "<cursor>", description)
	p.MinLength = apischema.Ptr(1)
	return p
}

// pbsAccessLogFilterParams are the node route's filters (accessLogFilterParams)
// and the user agent the Proxmox Backup Server's log adds.
func pbsAccessLogFilterParams() apischema.Properties {
	return withParams(accessLogFilterParams(), apischema.Properties{
		"user_agent": accessLogText(128, "Only requests whose user agent contains this text, ignoring case."),
	})
}

// registerPBSLogEndpoints declares the reads proxmox-backup 4.2.15 brought: the
// access log and the apt history. A server before it answers 404, which the
// handlers word as "needs Proxmox Backup Server 4.2.15 or newer" (501). Each is
// a host route (resource pbs), Deferred through requirePBSHostPerm.
func registerPBSLogEndpoints(reg *Registry, h *handlers.BackupHandler) {
	const requires = " Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone."
	logParams := pbsAccessLogFilterParams()
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access-log",
		Description: "Read a page of a PBS server's API access log, newest request first, as its Access Log tab " +
			"does (PBS 4.2.15, provisional; an older server answers 501). Page back with cursor, the next-cursor of " +
			"the previous page; follow the log with after, the head-cursor of an earlier page, which cannot be " +
			"combined with cursor. The answer is PBS's: entries (time, utc-offset, auth-id, client, method, uri, " +
			"status, size, user-agent), gaps, invalid-lines, next-cursor, head-cursor and whether the page is " +
			"complete. PBS redacts query values for every caller but root@pam. PBS needs Sys.Audit on /system/log." + requires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(withParams(logParams, apischema.Properties{
			"after":  pbsAccessLogCursor("Only the requests logged after this position, the head-cursor of an earlier page."),
			"cursor": pbsAccessLogCursor("Continue with the requests logged before this position, the next-cursor of the previous page."),
			"limit":  accessLogInt(1, 1000, "The most requests to return; PBS's default is 500."),
		})),
		Handler: h.GetPBSAccessLog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access-log/stats",
		Description: "Statistics of a PBS server's API access log over the same filters: the totals, a histogram, " +
			"and the clients, users, path groups, user agents and statuses with the most requests (PBS 4.2.15, " +
			"provisional; an older server answers 501). bucket is the histogram's bucket length in seconds, top " +
			"how many values each table lists (PBS's default is 10). PBS needs Sys.Audit on /system/log." + requires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(withParams(logParams, apischema.Properties{
			"bucket": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(1.0),
				Typetext:    "<integer>",
				Description: "The length of a histogram bucket in seconds; PBS picks at most 300 buckets when it is not set.",
			},
			"top": accessLogInt(1, 100, "How many values with the most requests each table lists."),
		})),
		Handler: h.GetPBSAccessLogStats,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/apt/history",
		Description: "List the apt transactions on a PBS server, newest first, as its Update History tab does " +
			"(PBS 4.2.15, provisional; an older server answers 501): command-line, comment, start-time, " +
			"start-index, end-time, error, running, requested-by and the packages each changed. PBS needs " +
			"Sys.Audit on /." + requires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"limit": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(1.0),
				Typetext:    "<integer>",
				Description: "List at most this many transactions.",
			},
			"package": optString(128, "<package>", "Only transactions that changed this package."),
			"since":   accessLogInt(0, 253402300799, "Only transactions that started at or after this unix time."),
			"until":   accessLogInt(0, 253402300799, "Only transactions that started at or before this unix time."),
		}),
		Handler: h.GetPBSAptHistory,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/apt/transaction-changelogs",
		Description: "The changelog entries of one apt transaction on a PBS server, grouped by source package " +
			"(PBS 4.2.15, provisional; an older server answers 501). Name the transaction by start_time and " +
			"start_index from the history. PBS needs Sys.Audit on /." + requires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(aptTransactionParams()),
		Handler:     h.GetPBSAptTransactionChangelogs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/apt/termlog",
		Description: "The terminal output of one apt transaction on a PBS server, answered as {\"text\"} with bold, " +
			"dim and the basic colours kept as SGR escape sequences (PBS 4.2.15, provisional; an older server " +
			"answers 501). Name the transaction by start_time and start_index from the history. PBS needs " +
			"Sys.Audit on /system/log, not on /." + requires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(aptTransactionParams()),
		Handler:     h.GetPBSAptTermlog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/apt/installed-changelog",
		Description: "The changelog entries of an installed package on a PBS server, newest first, optionally only " +
			"those later than since_version and up to to_version (PBS 4.2.15, provisional; an older server " +
			"answers 501). PBS needs Sys.Audit on /." + requires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"name": {
				Type:        apischema.String,
				MaxLength:   apischema.Ptr(128),
				Typetext:    "<package>",
				Description: "Name of the installed package.",
			},
			"since_version": optString(128, "<version>", "Only the entries of versions later than this one."),
			"to_version":    optString(128, "<version>", "Only the entries of versions up to and including this one."),
		}),
		Handler: h.GetPBSAptInstalledChangelog,
	})
}
