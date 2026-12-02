package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSStatusEndpoints declares the routes of a PBS server's status
// area: its RRD charts, task summary, power commands, subscription and system
// report. Every one is under /pbs-servers/:pbs_id.
func registerPBSStatusEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/rrd",
		Description: "Read a PBS server's own RRD series (CPU, load, memory, swap, network and the root " +
			"disk's usage, transfer rate, IOPS and io ticks), as PBS's Server Status charts do. Both " +
			"parameters are required, as in PBS. PBS needs Sys.Audit on /system/status for it. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"timeframe": {
				Type:        apischema.String,
				Enum:        []string{"hour", "day", "week", "month", "year", "decade"},
				Typetext:    "<hour|day|week|month|year|decade>",
				Description: "RRD window to read.",
			},
			"cf": {
				Type:        apischema.String,
				Enum:        []string{"MAX", "AVERAGE"},
				Typetext:    "<MAX|AVERAGE>",
				Description: "RRD consolidation function.",
			},
		}),
		Handler: h.GetPBSNodeRRD,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/task-summary",
		Description: "Count a PBS server's tasks of the last days days by type (backup, prune, " +
			"garbage_collection, sync, verify, tape-backup, tape-restore) and result (ok, warning, error), " +
			"and list the ten longest, as PBS's Dashboard does. It reads the server's tasks in up to twenty " +
			"pages of 5,000 and answers truncated when more fell in the window. A token sees only its own " +
			"tasks unless it holds Sys.Audit on /system/tasks. Requires view:backup on the server's cluster, " +
			"or the instance-wide view:backup when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"days": {
				Type:        apischema.Integer,
				Optional:    true,
				Default:     30,
				Minimum:     apischema.Ptr(1.0),
				Maximum:     apischema.Ptr(60.0),
				Typetext:    "<integer> (1 - 60)",
				Description: "How many days back to count, as PBS's Days to show.",
			},
		}),
		Handler: h.GetPBSTaskSummary,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/reboot",
		Description: "Reboot a PBS server. Tasks running on it are aborted, and backups and restores through " +
			"it fail until it is back. PBS needs Sys.PowerManagement on /system/status for it. Requires " +
			"manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.RebootPBSServer,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/shutdown",
		Description: "Shut a PBS server down. As a reboot, and Nexara cannot start it again. PBS needs " +
			"Sys.PowerManagement on /system/status for it. Requires manage:pbs on the server's cluster, or " +
			"the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ShutdownPBSServer,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/subscription",
		Description: "Read a PBS server's subscription live: status, level, message, productname, sockets, " +
			"checktime, nextduedate, regdate and url, and signed (the key is an offline-signed one). The " +
			"subscription key, server ID and signature are never returned: the key and server ID are the " +
			"enterprise repository's login. Requires view:pbs on the server's cluster, or the " +
			"instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSSubscription,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/subscription",
		Description: "Set a PBS server's subscription key, which PBS checks with the shop. The key is " +
			"write-only: it is never returned, logged or audited. PBS needs Sys.Modify on /system for it. " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"key": {
				Type:      apischema.String,
				Pattern:   `^pbs[cbsp]-(arm-)?[0-9a-f]{10}$`,
				MaxLength: apischema.Ptr(32),
				Typetext:  "<pbs?-xxxxxxxxxx>",
				Description: "The subscription key, as PBS's key pattern (pbsc, pbsb, pbss or pbsp, an optional " +
					"arm- marker, then ten hexadecimal digits).",
			},
		}),
		Handler: h.SetPBSSubscriptionKey,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/subscription/check",
		Description: "Have a PBS server check its subscription again, even one checked lately (force), as " +
			"PBS's Check does. PBS needs Sys.Modify on /system for it. Requires manage:pbs on the server's " +
			"cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.CheckPBSSubscription,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/subscription",
		Description: "Remove a PBS server's subscription key. PBS needs Sys.Modify on /system for it. " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.DeletePBSSubscription,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/report",
		Description: "Download a PBS server's system report as a text file (nexara-pbs-report-<server>-<UTC " +
			"time>.txt). PBS builds it on the spot, which can take a minute; it holds the server's " +
			"configuration, so it is audited without its text. PBS needs Sys.Audit on /system/status for " +
			"it. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is " +
			"standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSReport,
	})
}
