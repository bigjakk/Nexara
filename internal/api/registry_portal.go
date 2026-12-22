package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

var portalMachineIDParam = apischema.Property{
	Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Typetext: "<uuid>",
	Description: "The portal machine's identifier.",
}

// registerPortalEndpoints declares the self-service portal's routes. They are
// the only routes under /api/v1/portal/, and a Portal declaration is valid
// nowhere else (validatePortal). Nothing here answers with a backend field.
func registerPortalEndpoints(reg *Registry, h *handlers.PortalHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/me",
		Description: "The caller's own portal status: whether the portal is on, whether the account holds any " +
			"staff permission, and how many machines it owns or was added to (0 while the portal is off). " +
			"Answers while the portal is off. An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{SelfService: "reports the caller's own portal status; the subject is the session's user and no parameter names another"},
		Handler:     h.Me,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines",
		Description: "The machines the caller owns or was added to, with their name, kind, state, whether it is suspended and the caller's " +
			"permissions, and each available machine's latest usage (cpu, memory and disk and network rates, null when " +
			"there is no reading from the last 5 minutes). gone is the failed restore that removed the machine, " +
			"{state, started_at, backup_time, outcome, attention, provider_told}, until the provider has dealt with it, else null. 404 while the portal is off. Never names a node, cluster, VMID or storage. An interactive " +
			"session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{SelfService: "lists the machines the caller owns or was added to; the subject comes from the session and no parameter names another user"},
		Handler:     h.ListMachines,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id",
		Description: "One machine the caller owns or was added to: its status, the caller's permissions, the " +
			"snapshot limit, its size and uptime while the machine is available, its latest usage (null when there is no " +
			"reading from the last 5 minutes) and the last hour of cpu and memory history, oldest first, at most 120 " +
			"points (empty while the machine is not available). A caller with no part in the " +
			"machine, a detached record and a portal that is off all answer the same 404. An interactive session only: " +
			"an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "machine.read"},
		Parameters:  apischema.Properties{"machine_id": portalMachineIDParam},
		Handler:     h.GetMachine,
	})
}
