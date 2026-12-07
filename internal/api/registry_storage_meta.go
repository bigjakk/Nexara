package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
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
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   storageScope + "/:storage_id/oci-tags",
		Description: "List the tags of an OCI repository, as strings, for the OCI pull's tag picker. The pool's " +
			"node runs skopeo against the registry the reference names, so it needs skopeo and Proxmox VE 9.1 or " +
			"newer; requires manage:storage, as the pull does.",
		Group:       "Storage",
		Permissions: clusterCheck("manage", "storage"),
		Parameters: storageRowParams(apischema.Properties{
			"reference": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(512),
				Typetext:  "<registry/repo>",
				Description: "The repository, without a tag, e.g. docker.io/library/alpine. " +
					"The Proxmox client owns the pattern.",
			},
		}),
		Handler: h.GetOCITags,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   storageScope + "/:storage_id/identity",
		Description: "Read a storage's identity from Proxmox: {id, type}. For a PBS storage the id is the server's " +
			"instance id, and pbs_server_id names the registered PBS server with that instance id when the caller " +
			"may view it. Needs Proxmox VE 9.2 and, for the instance id, Proxmox Backup Server 4.1.10; answers 501 where Proxmox VE lacks it.",
		Group:       "Storage",
		Permissions: clusterCheck("view", "storage"),
		Parameters:  storageRowParams(nil),
		Handler:     h.GetIdentity,
	})
}
