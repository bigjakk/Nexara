package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPortalConsoleEndpoints declares the portal's console route.
func registerPortalConsoleEndpoints(reg *Registry, h *handlers.PortalConsoleHandler, perUser fiber.Handler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/console-token",
		Description: "Mint a 60-second token for the machine's graphical console, and the ws_path to open it on: " +
			"/ws/vnc?portal_machine_id=<id>, with the token as the nexara.token.<jwt> subprotocol. The token names the " +
			"machine and its console type only, never a cluster, node or VMID; the server resolves the guest when the " +
			"console opens. The console closes with 3003 when the person's access to the machine ends and with 3000 when " +
			"the session does. 409 machine_suspended or machine_unavailable for a machine that is. Only an " +
			"interactive session may mint one.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "control.console"},
		Parameters:  apischema.Properties{"machine_id": portalMachineIDParam},
		RateLimiter: perUser,
		Handler:     h.MintToken,

		InteractiveOnly: "opens a screen on a customer's machine: a leaked key must not be able to type into it",
	})
}
