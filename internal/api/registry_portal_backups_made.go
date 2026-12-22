package api

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// portalBackupLimiter is one per-user bucket of 10 a minute, shared by Back up now, delete and the
// schedule's change: each reads the machine and may send a task to a node.
func (s *Server) portalBackupLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        10,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":portal-backup"
			}
			return c.IP() + ":portal-backup"
		},
	})
}

// registerPortalBackupMadeEndpoints declares the portal's own backups: Back up now, the delete of a
// backup made in the portal, and the schedule. Every refusal answers a fixed code; the precise reason
// goes to the staff audit row (portal_backup_refused).
func registerPortalBackupMadeEndpoints(reg *Registry, h *handlers.PortalBackupMadeHandler, rateLimit, readLimit fiber.Handler) {
	machine := apischema.Properties{"machine_id": portalMachineIDParam}
	const refusals = "409 backups_off (the provider offers none for this machine), backup_running, restore_running, " +
		"machine_busy, needs_provider (a failed restore waits for the provider), stop_first (a running container Proxmox can't " +
		"snapshot), stopped_backup, backups_unavailable_now, machine_suspended or " +
		"machine_unavailable; 429 too_many_backups (the machine's Back up now requests of the day) or backups_busy (the " +
		"cluster's backups running at once); 503 check_failed. An interactive session only: an API key gets 403."
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/backups",
		Description: "Back up the machine now, to the storage the provider chose for it. A snapshot-mode backup: the machine " +
			"keeps running. A container that is off, when Proxmox can't snapshot it or that can't be read, is backed up in stop mode: " +
			"starting it before its backup has run shuts it down until the backup is done. So that is asked first: 409 stopped_backup, with " +
			"nothing begun, unless the body sends accept_stopped true. When the machine already holds its limit of backups made in the portal, the oldest one made " +
			"there is replaced once this one has finished; the provider's own backups are never touched. Answers 202 " +
			"{backup: {id, state, started_at}} (state running, or starting while Nexara confirms Proxmox took it). Refusals: " + refusals,
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.create"},
		Parameters: apischema.Properties{"machine_id": portalMachineIDParam,
			"accept_stopped": optTristateBool("Go ahead although starting the machine before its backup has run shuts it down until the backup is done (the stopped_backup refusal).")},
		Handler:     h.Create,
		RateLimiter: rateLimit,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pathPrefix + "portal/machines/:machine_id/backups/:backup_id",
		Description: "Delete a backup made in the portal: the backup the list shows under this id, only when it was made there " +
			"(otherwise 409 not_portal_backup) and the provider has not protected it (409 backup_protected). Answers 202 " +
			"{state: \"deleting\"}; the backup is marked deleting in the list until it is gone. Other refusals: 404 backup_not_found; " +
			"409 backup_deleting, backup_running (the backup was made a moment ago and is not settled yet), restore_running, " +
			"needs_provider, backups_unavailable_now; 503 check_failed. An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.delete"},
		Parameters: apischema.Properties{"machine_id": portalMachineIDParam, "backup_id": {
			Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Typetext: "<uuid>",
			Description: "The backup's opaque id, as the list gives it.",
		}},
		Handler:     h.Delete,
		RateLimiter: rateLimit,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id/backup-schedule",
		Description: "The machine's backup schedule: schedule (off, daily or weekly), weekday (0 is Sunday) and hour, both UTC, the " +
			"minute Nexara picked for this machine, and next_at (null when off). An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.read"},
		Parameters:  machine,
		Handler:     h.GetSchedule,
		RateLimiter: readLimit,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pathPrefix + "portal/machines/:machine_id/backup-schedule",
		Description: "Set the machine's backup schedule: off, daily at hour, or weekly on weekday at hour (UTC; the minute is Nexara's). " +
			"Answers the schedule as the GET does. A schedule turned on for a machine whose provider offers no backups, or whose " +
			"guest is on a node the target is not enabled on, answers 409 backups_off; one for a container Proxmox can't snapshot, running " +
			"or not, 409 no_live_backups, and 409 backups_unavailable_now when that can't be read. A run that cannot start (a backup or restore running, the cluster busy) waits, and one missed by more than " +
			"six hours is skipped. An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.create"},
		Parameters: apischema.Properties{
			"machine_id": portalMachineIDParam,
			"schedule": {
				Type: apischema.String, Typetext: "<off|daily|weekly>", Enum: []string{"off", "daily", "weekly"},
				Description: "off, daily or weekly.",
			},
			"weekday": {
				Type: apischema.Integer, Optional: true, Default: 0, Typetext: "<0-6>", Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(6.0),
				Description: "The day of the week for a weekly schedule, 0 (Sunday) to 6, in UTC.",
			},
			"hour": {
				Type: apischema.Integer, Optional: true, Default: 0, Typetext: "<0-23>", Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(23.0),
				Description: "The hour of the day, 0 to 23, in UTC.",
			},
		},
		Handler:     h.PutSchedule,
		RateLimiter: rateLimit,
	})
}
