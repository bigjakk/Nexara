package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerCephFSEndpoints declares the creation and destruction of a CephFS
// (2 routes, Sys.Modify on / at Proxmox). Both are tasks: 202 with the upid.
// The file system name is Proxmox's `^[^:/\s]+$`, the same as a pool's, so the
// pool's declaration serves; the parameter names are Proxmox's own.
func registerCephFSEndpoints(reg *Registry, h *handlers.CephHandler) {
	name := createCephPoolParams()["name"]
	name.Optional = true
	name.Typetext = "<name>"
	name.Description = "Name for the new file system. Omitted: cephfs, as Proxmox does. Proxmox makes the pools " +
		"<name>_data and <name>_metadata for it."
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   cephScope + "/fs",
		Description: "Create a CephFS. Proxmox refuses unless a metadata server is running and one of them is on " +
			"standby (create another first), and when the name or either pool exists. The work is a task, so the " +
			"answer is 202 with its upid.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters: clusterParams(apischema.Properties{
			"name": name,
			"pg_num": {
				Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(8.0), Maximum: apischema.Ptr(32768.0),
				Typetext:    "<integer>",
				Description: "Placement groups of the data pool; the metadata pool gets a quarter, at least 8. Omitted: Proxmox's 128.",
			},
			"add-storage": optTristateBool("Also add the file system as a CephFS storage of the same name. The name " +
				"must then be an unused storage ID."),
		}),
		Handler: h.CreateFS,
	})

	destroyName := cephPoolNameParam
	destroyName.Description = "The file system's name, percent-encoded where it is not path-safe."
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   cephScope + "/fs/:name",
		Description: "Destroy a CephFS (Proxmox VE 9.1.18; an older node answers with its own refusal). Irreversible; " +
			"Nexara refuses with 409 while an enabled cephfs storage uses it (its fs-name is this file system, or it has none) " +
			"unless remove-storages is also set, which Proxmox then checks itself; with remove-pools the metadata and " +
			"data pools and everything in them go too. Not offered in Proxmox's GUI. The answer is 202 with the " +
			"task's upid.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters: clusterParams(apischema.Properties{
			"name": destroyName,
			"remove-storages": optTristateBool("Also remove the storages Proxmox manages for this file system, as the " +
				"pool destroy does; an external one (with monitor hosts) is kept. Each must be disabled first."),
			"remove-pools": optTristateBool("Also destroy the metadata and data pools of the file system."),
		}),
		Handler: h.DestroyFS,
	})
}
