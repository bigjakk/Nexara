package api

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

const portalBackupStoragesPath = clusterScope + "/portal/backup-storages"

// registerPortalBackupEndpoints declares the staff choice of the backup storages the portal offers
// for a cluster's handed-over machines.
func registerPortalBackupEndpoints(reg *Registry, h *handlers.PortalBackupStorageHandler) {
	const shape = "Each entry is {storage, type, shared, chosen, target, missing}: every storage of the cluster whose content " +
		"includes backup and that is enabled on a node, once, whether staff offer it to the portal, and whether it is the target the customers' own backups are made on (one at most, a chosen one); a chosen storage that is no longer a backup storage of the cluster is also listed, with missing true. Nothing shows to a portal user until a " +
		"storage is chosen."
	storageID := apischema.StdOption("storage-id")
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        portalBackupStoragesPath,
		Description: "The cluster's backup-capable storages and which of them staff offer to the portal; it also needs view:storage on the cluster. " + shape,
		Group:       portalStaffGroup,
		Permissions: Permissions{AllOf: []Check{
			{Action: "manage", Resource: "portal", Scope: ScopeCluster},
			{Action: "view", Resource: "storage", Scope: ScopeCluster}, // it shows the storages' names
		}},
		Parameters: clusterParams(nil),
		Handler:    h.List,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   portalBackupStoragesPath,
		Description: "Set the backup storages offered to the portal: the set becomes exactly the names sent, in one " +
			"transaction (an empty list offers none). target is the one chosen storage customers' own backups are made on: \"\" for none, else one of the names sent, otherwise 422 invalid_target; left out it stays as it is (and goes if its storage leaves the set); without a target no customer can make a backup on the cluster, and a target Proxmox restricts to some nodes serves only their machines. A name that is not a backup-capable storage of this cluster " +
			"answers 422 invalid_storages naming those names, and nothing changes; a chosen storage that is no longer a " +
			"backup storage of the cluster (missing in the list) can be kept or dropped, and kept as the target (customers " +
			"can't make backups until it is one again), but not made the target (422 invalid_target). A restore overwrites a machine, so " +
			"this also needs manage:backup, delete:vm and delete:container on the cluster. Audited as portal_backup_storages_update with " +
			"the names added and removed. " + shape,
		Group: portalStaffGroup,
		Permissions: Permissions{AllOf: []Check{
			{Action: "manage", Resource: "portal", Scope: ScopeCluster},
			{Action: "manage", Resource: "backup", Scope: ScopeCluster},
			{Action: "delete", Resource: "vm", Scope: ScopeCluster},
			{Action: "delete", Resource: "container", Scope: ScopeCluster},
		}},
		Parameters: clusterParams(apischema.Properties{
			"storages": {
				Type: apischema.Array, Typetext: "<storage>[,<storage>…]", MaxLength: apischema.Ptr(64),
				Items:       &storageID,
				Description: "The storage ids to offer; an empty list offers none.",
			},
			"target": {
				Type: apischema.String, Optional: true, Typetext: "<storage>", MaxLength: apischema.Ptr(64),
				Description: "The storage customers' own backups are made on: one of storages, or an empty string for none.",
			},
		}),
		Handler: h.Put,
	})
}

// registerPortalBackupListEndpoint declares the portal's list of a machine's own backups. It answers
// an opaque id, a time, a size and a status: nothing of where a backup lives.
func registerPortalBackupListEndpoint(reg *Registry, h *handlers.PortalBackupHandler, rateLimit fiber.Handler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id/backups",
		Description: "The machine's own backups that can be offered for a restore, newest first, at most 100: each " +
			"an opaque id, its time, its size in bytes and a status, available, unavailable (its last verification " +
			"failed) or deleting (a delete under way: it offers neither Restore nor Delete), and its origin: you, member, schedule or " +
			"provider (a backup is marked as made in the portal only while Nexara's record of it holds). Only backups on the storages staff offer, taken after this owner's tenure began and read as " +
			"this machine's own are listed; a backup not read yet is only counted in checking_count. restores_left_today is the " +
			"machine's restores left in the day (its limit less those that reached running in the last 24 hours) and restore the " +
			"open restore, else the latest, as {state, started_at, backup_time, outcome, attention, provider_told}, or null (attention is true while the machine waits for its provider: power, Check and Restore then answer 409 needs_provider; provider_told is true only once a notice of it reached staff). own_backups is " +
			"{available, held, count, limit, left_today, running}: whether Back up now and the schedule can be used, whether staff hold the " +
			"machine after a restore (backups and deletes then wait, even when the restore may be retried), the backups made in the portal, " +
			"the limit kept, the Back up now requests left today, the open backup as {started_at, scheduled} or null and last_failure, {at, scheduled} when the newest backup failed, else null. Made from what " +
			"Nexara already holds: no Proxmox call. A machine whose identity is not known answers no backups and unavailable \"ask_provider\". Limited per user (its own bucket). An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.read"},
		Parameters:  apischema.Properties{"machine_id": portalMachineIDParam},
		Handler:     h.List,
		RateLimiter: rateLimit,
	})
}

// portalRestoreLimiter is one per-user bucket of 10 a minute, shared by Check and Restore: each
// reads the guest several times, and a restore sends a task to a node. One instance serves both
// routes, so they spend the same budget.
func (s *Server) portalRestoreLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        10,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":portal-restore"
			}
			return c.IP() + ":portal-restore"
		},
	})
}

// registerPortalRestoreEndpoints declares the portal's Check and Restore of a machine's own backup.
// Both answer fixed codes: no storage, node, volume id, uid or Proxmox text, whatever refused. The
// precise reason goes to the staff audit row (portal_restore_refused).
func registerPortalRestoreEndpoints(reg *Registry, h *handlers.PortalRestoreHandler, rateLimit fiber.Handler) {
	backupID := apischema.Property{
		Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Typetext: "<uuid>",
		Description: "The backup's opaque id, as the list gives it.",
	}
	machine := apischema.Properties{"machine_id": portalMachineIDParam, "backup_id": backupID}
	const refusals = "404 backup_not_found (not one of this machine's listed backups now); 409 machine_running, " +
		"machine_busy (also while a backup of the machine is open), restore_running, backup_deleting (the chosen backup is being deleted), changed_since_backup (the provider changed the machine since the backup), " +
		"provider_snapshots, needs_provider (a case only the provider can restore, or restores are off for the " +
		"machine), unavailable_now, backup_unavailable, machine_suspended or machine_unavailable; 429 " +
		"too_many_restores (the machine's restores a day) or restores_busy (another restore of the owner's, or " +
		"the cluster's cap); 503 check_failed (something could not be read). An interactive session only: an API key gets 403."
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/backups/:backup_id/check",
		Description: "Check, without restoring, whether the backup can be restored over the machine now: the machine " +
			"must be stopped and not locked, and nothing may differ from the backup in its settings, disks (CD-ROM drives " +
			"apart), storages, snapshots or HA. A container must also have every volume in the backup, all of them on one storage, and no " +
			"unused volume, bind or device mount, or raw lxc line. Reads the machine live and the backup's facts Nexara holds. Answers 200 {ok: true, " +
			"snapshots} (snapshots is how many of the machine's own snapshots a restore deletes) or one of the " +
			"refusals: " + refusals,
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.restore"},
		Parameters:  machine,
		Handler:     h.Check,
		RateLimiter: rateLimit,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/backups/:backup_id/restore",
		Description: "Restore the backup over the machine, replacing everything on it: the checks of Check, fresh, " +
			"then the restore, which Nexara does not follow with a start. The body's confirm_name must be the " +
			"machine's name as the portal shows it (trimmed, case-sensitive), or the word restore for a machine with no name of its own: otherwise 422 confirm_mismatch. Answers " +
			"202 {restore: {id, state, backup_time}}; the machine shows the restore until it ends. Refusals: " + refusals,
		Group:       "Portal",
		Permissions: Permissions{Portal: "backup.restore"},
		Parameters: apischema.Properties{
			"machine_id": portalMachineIDParam, "backup_id": backupID,
			"confirm_name": {
				Type: apischema.String, Typetext: "<string>", MaxLength: apischema.Ptr(256),
				Description: "The machine's name as the portal shows it, or the word restore when it has none. Never empty.",
			},
		},
		Handler:     h.Restore,
		RateLimiter: rateLimit,
	})
}
