package api

import (
	"maps"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// portalSnapshotLimiter and portalSnapshotActionLimiter are per-user buckets: the polling of the
// list never spends the budget of a snapshot request.
func (s *Server) portalSnapshotLimiter() fiber.Handler {
	return s.portalUserLimiter("portal-snapshots")
}
func (s *Server) portalSnapshotActionLimiter() fiber.Handler {
	return s.portalUserLimiter("portal-snapshot-actions")
}

// registerPortalSnapshotEndpoints declares a portal machine's snapshot routes. They answer fixed
// words and the allowlisted list: no UPID, node, cluster, storage, task or Proxmox text.
func registerPortalSnapshotEndpoints(reg *Registry, h *handlers.PortalSnapshotHandler, readLimiter, actionLimiter fiber.Handler) {
	machine := apischema.Properties{"machine_id": portalMachineIDParam}
	name := snapshotNameParam // addresses what exists: the same rule as the admin routes
	name.Source, name.Description = apischema.SourcePath, "The snapshot's name, as the list gives it."
	withName := apischema.Properties{"machine_id": portalMachineIDParam, "name": name}
	withBody := func(base, extra apischema.Properties) apischema.Properties {
		out := maps.Clone(base)
		maps.Copy(out, extra)
		return out
	}
	const closing = " An interactive session only: an API key gets 403."
	const refusals = "409 machine_busy (a Proxmox lock is held or a snapshot task is running), machine_suspended or machine_unavailable; 429 too_many_requests (the machine's own budget of actions a minute); 502 " +
		"snapshot_failed when Proxmox does not take the request; 503 unavailable when the machine cannot be read. " +
		"Answers 202 {\"status\": \"requested\"}: the snapshot changes when Proxmox is done, so read the list again."

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id/snapshots",
		Description: "The machine's snapshots, newest first, read live: supported, the limit, how many of it the " +
			"portal's snapshots use (those present plus pending ones), whether a snapshot with memory is allowed, and " +
			"each snapshot's name, description, time, memory, source (portal or provider), who took it (you, an " +
			"address, or null), whether it is still pending and whether the caller may delete it or roll back to it. A snapshot " +
			"from before the owner's tenure began (or with no time) is shown as the provider's, cannot be acted on and does not count toward used. A machine that " +
			"cannot snapshot answers supported false and no items. Limited per user (its own bucket)." + closing,
		Group:       "Portal",
		Permissions: Permissions{Portal: "snapshot.read"},
		Parameters:  machine,
		Handler:     h.List,
		RateLimiter: readLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/snapshots",
		Description: "Take a snapshot. The name is generated and comes back. The refusals come in this order, all " +
			"409: snapshot_limit, memory_not_allowed (memory on a container, or where the machine does not allow it), " +
			"not_supported (the machine cannot snapshot), low_space (a disk's storage is below the free-space floor), " +
			"machine_busy. Also " + refusals + closing,
		Group:       "Portal",
		Permissions: Permissions{Portal: "snapshot.create"},
		Parameters: withBody(machine, apischema.Properties{
			"description": optString(2000, "<string>", "A note on the snapshot: control characters are removed and at most 200 characters are kept."),
			"memory":      optTristateBool("Include the machine's memory. A VM only, and only where the machine allows it. Default false."),
		}),
		Handler:     h.Create,
		RateLimiter: actionLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/snapshots/:name/rollback",
		Description: "Roll the machine back to a snapshot, whoever took it. 404 snapshot_not_found when the live list " +
			"has no such name; 403 previous_tenure for a snapshot from before the owner's tenure (also on delete); 409 not_newest where the storage can roll back to the newest snapshot only; 409 config_changed when the snapshot is from before the provider changed the machine's settings. Also " +
			refusals + closing,
		Group:       "Portal",
		Permissions: Permissions{Portal: "snapshot.rollback"},
		Parameters:  withName,
		Handler:     h.Rollback,
		RateLimiter: actionLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pathPrefix + "portal/machines/:machine_id/snapshots/:name",
		Description: "Delete a snapshot taken in the portal. 404 snapshot_not_found when the live list has no such " +
			"name; 403 provider_snapshot for one the provider took. Also " + refusals + closing,
		Group:       "Portal",
		Permissions: Permissions{Portal: "snapshot.delete"},
		Parameters:  withName,
		Handler:     h.Delete,
		RateLimiter: actionLimiter,
	})
}
