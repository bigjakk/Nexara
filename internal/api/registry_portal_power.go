package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPortalPowerEndpoints declares a portal machine's power and address
// routes. They answer fixed words: no UPID, node, cluster, task or Proxmox text.
//
// powerLimiter and addressLimiter are per-user buckets, one each: reading addresses never
// spends the budget of a power request.
func registerPortalPowerEndpoints(reg *Registry, h *handlers.PortalPowerHandler, powerLimiter, addressLimiter fiber.Handler) {
	machine := apischema.Properties{"machine_id": portalMachineIDParam}
	with := func(extra apischema.Properties) apischema.Properties {
		out := apischema.Properties{"machine_id": portalMachineIDParam}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	const refusals = "Refused before any action is sent (a refusal on the machine's state is first checked against " +
		"its node, so a request right after another is not refused on a stale state): 409 machine_busy (a Proxmox lock is held, a power task of the " +
		"machine is still running, or the machine is between states), machine_paused (it is paused: start it, or " +
		"switch it off), not_supported (a template), machine_suspended or machine_unavailable; 502 power_failed when " +
		"Proxmox does not take the request. Answers 202 {\"status\": \"requested\"} and nothing else: the state " +
		"changes when the machine does, so read the machine again. An interactive session only: an API key gets 403."

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id/addresses",
		Description: "The machine's addresses, per interface (ipv4 and ipv6, loopback and link-local left out): a VM's " +
			"from its guest agent, a container's from its own interfaces, read within 5 seconds. Answers available " +
			"false with the reason agent_not_running (a running VM whose agent does not answer) or unavailable " +
			"(the machine is not running, or the read failed). One guest-agent call, shared and kept 20 seconds " +
			"per machine, and its answer is capped. Limited per user (its own bucket). An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "machine.read"},
		Parameters:  machine,
		Handler:     h.Addresses,
		RateLimiter: addressLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/power/start",
		Description: "Start the machine; a paused machine resumes, and so does a suspended container unless " +
			"fresh is true. 409 already_running when it runs. " + refusals,
		Group:       "Portal",
		Permissions: Permissions{Portal: "control.start"},
		Parameters: with(apischema.Properties{"fresh": optTristateBool("Boot a suspended container afresh instead of " +
			"resuming it: the state it was suspended in is lost. 409 not_supported for a VM. Default false.")}),
		Handler:     h.Start,
		RateLimiter: powerLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/power/stop",
		Description: "Shut the machine down, or switch it off when force is true. 409 already_stopped when it is " +
			"stopped. " + refusals,
		Group:       "Portal",
		Permissions: Permissions{Portal: "control.stop"},
		Parameters:  with(apischema.Properties{"force": optTristateBool("Switch the machine off without shutting it down. Default false.")}),
		Handler:     h.Stop,
		RateLimiter: powerLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/power/restart",
		Description: "Reboot the machine, or reset it when hard is true (a VM only: 409 not_supported for a " +
			"container). 409 already_stopped when it is stopped. " + refusals,
		Group:       "Portal",
		Permissions: Permissions{Portal: "control.restart"},
		Parameters:  with(apischema.Properties{"hard": optTristateBool("Reset the machine instead of rebooting it. A VM only. Default false.")}),
		Handler:     h.Restart,
		RateLimiter: powerLimiter,
	})
}
