package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerCTPendingEndpoints declares the container's queued-changes read.
func registerCTPendingEndpoints(reg *Registry, h *handlers.ContainerHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   containerScope + "/:ct_id/pending",
		Description: "Read a container's configuration keys with their pending changes, as Proxmox's Resources, " +
			"Network and Options tabs show them: each key's current value, the value queued until the container " +
			"next starts (pending), and delete 1 (2 when forced) for a key queued for removal. The config read " +
			"carries the digest; this does not. A pending change is reverted through the config write's revert " +
			"key, which the write's fields object passes on. Without manage:container, env (and any " +
			"lxc.environment key) reads as ********** in its value and pending, and a queued removal of it reads " +
			"as a queued change.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.GetCTPending,
	})
}
