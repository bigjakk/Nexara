package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// dirMappingIDParam is a directory mapping id as a PATH parameter, on the
// routes that act on a mapping that already exists: usbMappingIDParam's shape
// and reasons.
var dirMappingIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     apischema.Rule("pve-configid-existing"),
	MaxLength:   apischema.Ptr(128),
	Typetext:    "<mapping id>",
	Description: "The mapping's id, as a VM's virtiofs device names it in dirid=<mapping_id>.",
}

// dirMappingDigestParam is the listing's digest on the update and the delete,
// as the USB routes declare it; optional on the delete only, by the caller.
func dirMappingDigestParam(optional bool, description string) apischema.Property {
	p := apischema.Property{
		Type:        apischema.String,
		Optional:    optional,
		MinLength:   apischema.Ptr(1),
		MaxLength:   apischema.Ptr(64),
		Typetext:    "<digest>",
		Description: description,
	}
	return p
}

// registerDirMappingEndpoints declares the directory mappings /cluster/mapping/dir
// that a VM's virtiofs device shares by id. Writes are gated on manage:cluster
// as USB's and PCI's are (registry_mappings.go says why that is looser than
// Proxmox's own Mapping.Modify split); a path is also held to the host-path
// rule, which is stricter than Proxmox's.
func registerDirMappingEndpoints(reg *Registry, h *handlers.VMHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/nodes/:node_name/dir-mappings",
		Description: "List the cluster's directory mappings, each checked against this node: a mapping's checks " +
			"say why it would not work here — a warning when it has no entry for the node, an error when its " +
			"entry's path is not a directory there. Proxmox lists only the mappings the cluster's token holds " +
			"a Mapping privilege on.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.ListNodeDirMappings,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/dir-mappings",
		Description: "List the cluster's directory mappings, each checked on every node one of its entries names: " +
			"node_checks holds what Proxmox reported running the check on that node — an empty list is a clean " +
			"check — and unchecked says why a node was not checked (offline, not answering, not a node of this " +
			"cluster, the checks' 20 seconds ran out, or the node list could not be read). digest is the whole " +
			"directory.cfg's: an update sends it back, so it conflicts when any directory mapping changed since. " +
			"Proxmox lists only the mappings the cluster's token holds a Mapping privilege on.",
		Group:       "Clusters",
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListClusterDirMappings,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/dir-mappings",
		Description: "Create a directory mapping with one node entry, so a VM's virtiofs device can share that " +
			"node's directory as dirid=<mapping_id>. The path must be absolute and clean, not / and not in or " +
			"under a system directory (/etc, /usr, /bin, /sbin, /lib, /lib64, /root, /boot, /proc, /sys, /dev, " +
			"/run, /var, /home), because the guest is given the whole directory; it cannot hold any of ; , = ( ). " +
			"Proxmox checks that it exists only on the node it answers from. Needs the token to hold " +
			"Mapping.Modify; Nexara gates it on manage:cluster.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			// "mapping_id", not "id": see the USB create.
			"mapping_id": {
				Type:        apischema.String,
				Format:      "pve-configid",
				Typetext:    "<mapping id>",
				Description: "Name for the new mapping, which a VM's virtiofs device names as dirid=<mapping_id>: 2-128 characters, starting with a letter.",
			},
			"node": requiredNode("Node the entry is for. Proxmox uses one entry per node."),
			"path": {
				Type:        apischema.String,
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "<absolute path>",
				Description: "Absolute directory path on the node to share with guests, e.g. /mnt/share; at most 4096 characters.",
			},
			"description": optString(4096, "<string>",
				"Description Proxmox shows for the mapping. A single line: Proxmox refuses a line break."),
		}),
		Handler: h.CreateDirMapping,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/dir-mappings/:mapping_id",
		Description: "Replace a directory mapping's node entries, and optionally its description. map is the WHOLE " +
			"list — Proxmox replaces the mapping's entries with it — with at most one entry per node; each is " +
			"node=<node>,path=<absolute path>. A node must belong to the cluster, and a path is held to the " +
			"create's rules unless the mapping already holds that very entry. To remove the last entry, delete " +
			"the mapping. digest is the listing's: the update is refused with 409 when any directory mapping " +
			"changed since, and with 404 only when the digest is current and no mapping has that id. Needs the " +
			"token to hold Mapping.Modify; Nexara gates it on manage:cluster.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"mapping_id": dirMappingIDParam,
			"map": {
				Type:      apischema.Array,
				MinLength: apischema.Ptr(1),
				Typetext:  "<entry>[]",
				Items: &apischema.Property{
					Type:        apischema.String,
					Typetext:    "node=<node>,path=<absolute path>",
					Description: "One node's entry, as the listing returns it; its keys may come in any order.",
				},
				Description: "Every node entry the mapping is to have, at least one and at most one per node.",
			},
			"description": optString(4096, "<string>",
				"The mapping's new description. An empty string removes it; omitted, it is left as it is. A "+
					"single line: Proxmox refuses a line break."),
			"digest": dirMappingDigestParam(false, "digest of the listing this update is based on, exactly as the listing returns it."),
		}),
		Handler: h.UpdateDirMapping,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   clusterScope + "/dir-mappings/:mapping_id",
		Description: "Delete a directory mapping. Like Proxmox's own delete it succeeds whether or not the mapping " +
			"exists, and it does not check the VMs that use it: such a VM will not start until a mapping of that " +
			"name exists again. With digest — the listing's — it is refused with 409 when any directory mapping " +
			"changed since; Proxmox's delete takes no digest, so Nexara compares it against its own read just " +
			"before the delete. The audit entry keeps the mapping's entries. Needs the token to hold " +
			"Mapping.Modify; Nexara gates it on manage:cluster.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"mapping_id": dirMappingIDParam,
			"digest": dirMappingDigestParam(true, "digest of the listing the delete is based on. Sent, the delete is refused with 409 when "+
				"any directory mapping changed since, instead of deleting a mapping that changed meanwhile."),
		}),
		Handler: h.DeleteDirMapping,
	})
}
