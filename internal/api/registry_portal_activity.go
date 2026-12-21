package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPortalActivityEndpoints declares a portal machine's Activity and password reset.
// Their answers carry no node, cluster, storage, VMID, UPID or staff name.
func registerPortalActivityEndpoints(reg *Registry, activity *handlers.PortalActivityHandler, password *handlers.PortalPasswordHandler, passwordLimiter fiber.Handler) {
	machine := apischema.Properties{"machine_id": portalMachineIDParam}
	if activity != nil {
		reg.Register(Endpoint{
			Method: fiber.MethodGet,
			Path:   pathPrefix + "portal/machines/:machine_id/activity",
			Description: "What was done to the machine, newest first: power actions, console opens, snapshots, password " +
				"resets and people changes, and a run-state change nothing recorded explains (actor system). Each item is " +
				"{time, action, outcome ok|failed|running, actor you|member|provider|system, actor_email (a member's), subject " +
				"(a snapshot name or a person's address)}. It starts at the later of the guest's creation and the " +
				"current owner's tenure, so a new owner never sees the previous owner's. next_before is the opaque cursor for the " +
				"next page, or null. Actor: you or member (an address) for what was done through the portal, provider for " +
				"everything staff or Proxmox did, system for a change nothing explains. An interactive session only: an API key gets 403.",
			Group:       "Portal",
			Permissions: Permissions{Portal: "activity.read"},
			Parameters: apischema.Properties{
				"machine_id": portalMachineIDParam,
				"before": {
					Type: apischema.String, Optional: true, Typetext: "<RFC 3339 time>", MaxLength: apischema.Ptr(64),
					Description: "Only items older than this: a previous answer's next_before, \"<RFC 3339 time>|<id>\" (a bare time works too).",
				},
				"limit": {
					Type: apischema.Integer, Optional: true, Default: 50, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(100.0),
					Typetext: "<integer>", Description: "Page size.",
				},
			},
			Handler: activity.List,
		})
	}
	if password == nil {
		return
	}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id/password",
		Description: "How a password reset would work now: agent (the machine is running and its guest agent answers) or none, " +
			"with reason not_running or no_agent; and os, windows, linux or other, from the OS the guest agent reported or else " +
			"the VM's Proxmox OS type (the form offers Administrator on windows, root otherwise). A VM only: 409 not_supported for a container. Pings the guest agent for up to 5 seconds; a ping that fails " +
			"in any other way (a timeout, a node error) is 503 unavailable, not none. Limited per user. An interactive " +
			"session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "settings.password"},
		Parameters:  machine,
		Handler:     password.Method,
		RateLimiter: passwordLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/password",
		Description: "Set a guest user's password. The password is write-only: it is never answered, audited or logged. " +
			"Answers 200 {\"method\": \"agent\"}. 422 invalid_username (1 to 32 of " +
			"letters, digits, dot, dash, underscore, not starting with a dash) or invalid_password (5 to 1024 characters, " +
			"no control characters, U+2028 and U+2029 included), or password_refused (the guest turned it down: an unknown user, " +
			"a password its rules reject, or another failure inside it); 409 not_supported (a container), not_running (the machine is not running) or " +
			"agent_unavailable (no guest agent answers); 503 unavailable (the agent could not be asked); 429 " +
			"too_many_resets (5 attempts an hour per machine, failed ones counted); 502 password_failed. An " +
			"interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "settings.password"},
		Parameters: apischema.Properties{
			"machine_id": portalMachineIDParam,
			"username": {
				Type: apischema.String, Typetext: "<user>", MaxLength: apischema.Ptr(256),
				Description: "The guest user to set the password for.",
			},
			"password": {
				Type: apischema.String, Typetext: "<password>", MaxLength: apischema.Ptr(4096),
				Description: "The new password. Write-only.",
			},
		},
		Handler:     password.Reset,
		RateLimiter: passwordLimiter,
	})
}
