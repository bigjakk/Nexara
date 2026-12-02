package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Proxmox's own notification system, /cluster/notifications on the cluster: the
// endpoints that send, and the matchers that route to them. NOT Nexara's
// alert notification channels (registry_alerts.go), which share only the word.
// The shared vocabulary (clusterScope, clusterCheck, clusterParams, withParams,
// optString) lives in registry_vms.go.

// notifyScope is the collection the routes hang off.
const notifyScope = clusterScope + "/notifications"

// notifyGroup is the registry Group of these routes.
const notifyGroup = "Proxmox Notifications"

// notifyNameParam is an endpoint's, a matcher's or a target's name.
//
// Looser than pve-configid for the reason metricServerIDParam gives: the object
// may have been made in Proxmox, and an id this API refuses would leave it
// un-gettable, un-editable and un-deletable.
func notifyNameParam(source apischema.Source, description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Source:      source,
		Pattern:     apischema.Rule("pve-object-id"),
		MaxLength:   apischema.Ptr(128),
		Typetext:    "<name>",
		Description: description,
	}
}

// notifyEndpointTypeParam is the kind in an endpoint's path.
func notifyEndpointTypeParam() apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Source:      apischema.SourcePath,
		Enum:        proxmox.NotifyEndpointTypes,
		Typetext:    "<sendmail|smtp|gotify|webhook>",
		Description: "The endpoint's kind.",
	}
}

// registerNotifyEndpoints declares NotifyHandler's routes. All are cluster-scoped:
// view:cluster for the lists, which hold names, kinds, comments and recipients
// never a secret; manage:cluster for an endpoint's detail, which holds a webhook's
// URL, headers and body, and for every write.
func registerNotifyEndpoints(reg *Registry, h *handlers.NotifyHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/targets",
		Description: "List Proxmox's notification targets, the endpoints that send, of any kind. " +
			"Proxmox VE 8.1 or later.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListTargets,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/matchers",
		Description: "List Proxmox's notification matchers, which route notifications to targets. " +
			"The list carries no digest; a single matcher's read does.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListMatchers,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        notifyScope + "/matcher-fields",
		Description: "List the metadata fields a matcher can match on, as Proxmox names them.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListMatcherFields,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        notifyScope + "/matcher-field-values",
		Description: "List the values Proxmox knows for those fields: the notification types, the backup and replication job ids and the node names.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListMatcherFieldValues,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/matchers/:name",
		Description: "Get one matcher, with the digest a write sends back. migrate_to_expression asks Proxmox " +
			"to answer a matcher built of match-* options as the equivalent expression; it is sent only when " +
			"true, and needs every node on pve-manager 9.2.26 or later.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"name": notifyNameParam(apischema.SourcePath, "Matcher name, as the list reports it."),
			"migrate_to_expression": {
				Type:     apischema.Boolean,
				Optional: true,
				Source:   apischema.SourceQuery,
				Typetext: "<boolean>",
				Description: "Answer the matcher's match-*, mode and invert-match options as the equivalent " +
					"expression.",
			},
		}),
		Handler: h.GetMatcher,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/endpoints/:type/:name",
		Description: "Get one endpoint, with the digest a write sends back. Needs manage:cluster rather than " +
			"view:cluster, because a webhook's URL, headers and body can hold a credential inline. The SMTP " +
			"password, the Gotify token and a webhook's secret values are write-only: Proxmox never returns " +
			"them, and a webhook's secrets are listed by name.",
		Group:       notifyGroup,
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"type": notifyEndpointTypeParam(),
			"name": notifyNameParam(apischema.SourcePath, "Endpoint name, as the targets list reports it."),
		}),
		Handler: h.GetEndpoint,
	})
}
