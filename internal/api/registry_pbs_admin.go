package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsServiceParam is a PBS service id as a PATH parameter, SERVICE_ID_SCHEMA
// (src/api2/node/services.rs): the leading alphanumeric keeps "." and ".." out of
// the segment, as the node route's does.
var pbsServiceParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     apischema.Rule("service-id"),
	MaxLength:   apischema.Ptr(256),
	Typetext:    "<service>",
	Description: "Service id, as the service list reports it, e.g. proxmox-backup-proxy.",
}

// registerPBSAdminEndpoints declares the routes of the server page's
// Administration group: services, logs, updates, changelogs and repositories.
// Each is a host route (resource pbs), Deferred through requirePBSHostPerm.
func registerPBSAdminEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/services",
		Description: "List a PBS server's services (the proxmox-backup daemons, sshd, chrony and the like) " +
			"with each one's state and unit state. PBS needs Sys.Audit on /system/services for it. " +
			"Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSServices,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/services/:service/:action",
		Description: "Start, stop, restart or reload one of a PBS server's services: a task (srvstart, srvstop, " +
			"srvrestart or srvreload), tracked. PBS reloads proxmox-backup-proxy for a restart, so running " +
			"tasks are not cut off, and refuses to stop proxmox-backup. PBS needs Sys.Modify on " +
			"/system/services/{service}. Requires manage:pbs on the server's cluster, or the " +
			"instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"service": pbsServiceParam,
			"action": {
				Type:        apischema.String,
				Enum:        slices.Clone(proxmox.PBSServiceCommands),
				Typetext:    "<start|stop|restart|reload>",
				Description: "What to do to the service.",
			},
		}),
		Handler: h.RunPBSService,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/journal",
		Description: "Read a PBS server's systemd journal by line count or cursor, as its Syslog tab does. since " +
			"and until go out as unix timestamps, and relative offsets are accepted. The filters, structured, " +
			"identifiers and units need PBS " + proxmox.CapPBSJournalFilters + " and are refused with a 400 on a " +
			"server known to be older. With structured the answer is an object: first_cursor, last_cursor, " +
			"host, identifiers, units and entries; without it, the journal's text lines. PBS needs Sys.Audit " +
			"on /system/log. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(journalParams()),
		Handler:     h.GetPBSJournal,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/syslog",
		Description: "Read a PBS server's syslog over a time window, as a service's log does on a server older " +
			"than " + proxmox.CapPBSJournalFilters + ". since and until accept a wall clock, a relative offset " +
			"such as \"-1h\", or a unix timestamp, and the latter two are rendered against the server's own clock. " +
			"PBS needs Sys.Audit on /system/log. Requires view:pbs on the server's cluster, or the instance-wide " +
			"view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(syslogParams()),
		Handler:     h.GetPBSSyslog,
	})
}
