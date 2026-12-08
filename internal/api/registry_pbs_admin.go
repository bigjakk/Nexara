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
			"on /system/log. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it " +
			"is standalone: the journal can hold a secret, such as the error text of a failed notification test.",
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
			"PBS needs Sys.Audit on /system/log. Requires manage:pbs on the server's cluster, or the instance-wide " +
			"manage:pbs when it is standalone, as the journal does.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(syslogParams()),
		Handler:     h.GetPBSSyslog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/packages",
		Description: "List the apt updates pending on a PBS server, read live: PBS's Updates panel. Each entry " +
			"carries PBS's fields (Package, Title, Description, Origin, Priority, OldVersion, Version, Section, " +
			"Arch). PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide " +
			"view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSPackages,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/packages/refresh",
		Description: "Refresh a PBS server's package lists (apt-get update), PBS's Updates › Refresh: a task " +
			"(aptupdate), tracked. notify and quiet are sent only when set. PBS needs Sys.Modify on /. " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"notify": optFlag("Send PBS's notification about new packages."),
			"quiet":  optFlag("Log output only, without progress indicators."),
		}),
		Handler: h.RefreshPBSPackages,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/packages/versions",
		Description: "The installed versions of PBS's important packages on a server: PBS's Package versions. " +
			"Each entry carries OldVersion (the installed one, \"unknown\" when it is not) and ExtraInfo, which " +
			"names the running kernel on proxmox-backup and the running server on proxmox-backup-server. PBS " +
			"needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs " +
			"when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSPackageVersions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/packages/changelog",
		Description: "A package's changelog as the server prints it, as {changelog}. PBS downloads it from the " +
			"repositories, so it is gated like a refresh (Sys.Modify on / there). Requires manage:pbs on the " +
			"server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"name":    aptPackageNameParam,
			"version": optString(256, "<version>", "Package version; omitted, the candidate's."),
		}),
		Handler: h.GetPBSPackageChangelog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/packages/changelogs",
		Description: "The changelog entries of every pending update on a PBS server, grouped by source package: " +
			"PBS's All Changelogs (apt/update-changelogs), from PBS 4.2.15 (provisional). The answer is " +
			"{items, total, offered}; offered is false, with no items, when the server has no such call (it " +
			"answers 404 or 501). Each group has source, packages, entries, error and unlisted-version. Gated " +
			"like a package's changelog (Sys.Modify on / there). Requires manage:pbs on the server's cluster, " +
			"or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSPackageChangelogs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/apt/repositories",
		Description: "List a PBS server's APT repository files with each repository, the standard repositories PBS " +
			"offers it and whether each is configured, warnings about the configuration, and the digest to send " +
			"back with a change. PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the " +
			"instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSAptRepositories,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/apt/repositories",
		Description: "Add one of the standard repositories PBS offers, named by its handle (for example " +
			"no-subscription). A stale digest is a 409. PBS needs Sys.Modify on /. Requires manage:pbs on the " +
			"server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			// PBS's own pattern (proxmox-apt APTRepositoryHandle).
			"handle": {
				Type:        apischema.String,
				Pattern:     `^[a-z][a-z0-9]*(-[a-z0-9]+)*$`,
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<handle>",
				Description: "Standard repository handle, as the listing's standard repositories report it.",
			},
			"digest": pbsDigestParam,
		}),
		Handler: h.AddPBSAptRepository,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/apt/repositories",
		Description: "Enable or disable one repository entry, identified by the file it lives in and its index " +
			"within that file, as the listing reports them. A stale digest is a 409. PBS needs Sys.Modify on /. " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"path": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(256),
				Typetext:    "<path>",
				Description: "Repository file the entry lives in, as the listing reports it.",
			},
			"index": {
				Type:        apischema.Integer,
				Minimum:     apischema.Ptr(0.0),
				Maximum:     apischema.Ptr(2147483647.0),
				Typetext:    "<integer>",
				Description: "Zero-based index of the entry within that file, as the listing reports it.",
			},
			"enabled": optTristateBool("New state for the entry. Omitted, it is left as it is."),
			"digest":  pbsDigestParam,
		}),
		Handler: h.SetPBSAptRepository,
	})
}
