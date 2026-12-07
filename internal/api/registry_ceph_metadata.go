package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerCephMetadataEndpoints declares the Ceph metadata read behind
// Proxmox's Services panel and its Ceph version.
func registerCephMetadataEndpoints(reg *Registry, h *handlers.CephHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/metadata",
		Description: "Read Ceph's metadata: the monitors, managers and metadata servers (id as name@host, host, address, " +
			"ceph_version, ceph_version_short, service), the OSDs (id, host, versions, objectstore) and the Ceph version " +
			"installed on each node (nodes: version, parts, buildcommit). It is answered by the node behind the cluster's " +
			"API address, which must run Ceph unless scope is versions. The token needs Sys.Audit or Datastore.Audit on /.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters: clusterParams(apischema.Properties{
			"scope": {
				Type:     apischema.String,
				Enum:     slices.Clone(handlers.CephMetadataScopes),
				Optional: true,
				Typetext: "<all|versions>",
				Description: "all (the default) is the daemons, OSDs and node versions; versions is the node versions " +
					"only, which a node without Ceph also answers.",
			},
		}),
		Handler: h.GetMetadata,
	})
}
