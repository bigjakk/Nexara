package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerStoragePluginEndpoints declares the storage plugin metadata read that
// Add storage draws its third-party storage forms from. It carries no value of
// any storage: a sensitive property is named in the schema (sensitive: true) so
// the form asks for it as a password, and its value only ever travels in the
// create request, which never returns it.
func registerStoragePluginEndpoints(reg *Registry, h *handlers.StorageHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/plugins/storage",
		Description: "List the storage plugins the cluster's API node has, each {type, origin, display_name, content, " +
			"schema}: content is {supported, default}, and schema maps each setting to its type, bounds, default and " +
			"the flags optional, fixed, sensitive, advanced and hidden. Proxmox VE 9.2.29 or later; an older node " +
			"answers an empty list. Requires view:storage.",
		Group:       "Storage",
		Permissions: clusterCheck("view", "storage"),
		Parameters: clusterParams(apischema.Properties{
			"origin": {
				Type:        apischema.String,
				Optional:    true,
				Enum:        []string{"builtin", "custom"},
				Typetext:    "<builtin|custom>",
				Description: "Only the plugins of this origin: shipped with Proxmox VE, or installed separately.",
			},
		}),
		Handler: h.ListStoragePlugins,
	})
}
