package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPortalConsoleEndpoints declares the portal's socket token routes: a machine's
// console, and the live socket of the caller's own machines. Each mint has its own
// per-person limiter.
func registerPortalConsoleEndpoints(reg *Registry, h *handlers.PortalConsoleHandler, perUser, socketPerUser fiber.Handler) {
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
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/ws-token",
		Description: "Mint a 60-second token for the portal's live socket: /ws/portal, with the token as the " +
			"nexara.token.<jwt> subprotocol (never in the URL). The socket's channels are portal:<user-id>:machines " +
			"and portal:<user-id>:machine:<machine-id>, named with the caller's own id; each is authorized when it is " +
			"subscribed, as the matching GET is, and its frames are that GET's answer (for the list, its items array). It closes with 3000 when the " +
			"session ends. 404 while the portal is off. Only an interactive session may mint one.",
		Group:       "Portal",
		Permissions: Permissions{SelfService: "mints a portal socket token for the caller; each channel names the caller's own id and is authorized at subscribe time in internal/ws"},
		Parameters:  apischema.Properties{},
		RateLimiter: socketPerUser,
		Handler:     h.MintSocketToken,

		InteractiveOnly: "opens a live stream of the caller's machines: a leaked key must not be able to follow them",
	})
}
