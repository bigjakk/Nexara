package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerStorageMetaEndpoints declares the read-only reads about one storage
// pool that its page shows beside the content list.
func registerStorageMetaEndpoints(reg *Registry, h *handlers.StorageHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   storageScope + "/:storage_id/rrddata",
		Description: "Read a storage's history from Proxmox's own RRD history (the series its web interface charts " +
			"as Usage: total and used, in bytes), not from Nexara's collected metrics, read on the node the pool's row belongs to.",
		Group:       "Storage",
		Permissions: clusterCheck("view", "storage"),
		Parameters:  rrdParams(storageRowParams(nil)),
		Handler:     h.GetStorageRRD,
	})
}
