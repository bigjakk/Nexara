package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The shared declaration vocabulary — clusterScope, clusterCheck,
// clusterParams, withParams, optString and optCount — lives in
// registry_vms.go, where the first migrated domain defined it.

// userTagAccessTypetext is Proxmox's format for user-tag-access (a bare mode is refused).
const userTagAccessTypetext = "user-allow=<none|list|existing|free>[,user-allow-list=<tag>[;<tag>…]]"

// clusterOptionString is the shape almost every datacenter option has: an
// optional string the handler forwards as a *string, so that OMITTING the
// key means "do not send this property" and an EMPTY value means "send it
// empty".
//
// None of them carries a format, and that is a compatibility decision
// rather than an oversight. Proxmox owns these vocabularies — the console
// kind, the keyboard layout, the migration and HA and CRS property strings
// — versions them, and rejects a bad one with a message of its own; a
// second copy here would date on the next PVE release. The empty string is
// separately load-bearing: apischema treats "" as a value the caller
// supplied and every registered format rejects it, so a format would 400 a
// caller that clears a field by sending it empty. (Nexara's own options tab
// clears a field through PVE's `delete` parameter instead, which is what
// PVE requires — it 500s on an empty form value — but the endpoint has
// always forwarded an empty one.)
func clusterOptionString(maxLen int, typetext, description string) apischema.Property {
	return optString(maxLen, typetext, description)
}

// registerClusterOptionsEndpoints declares the 9 datacenter option, tag and
// corosync routes served by ClusterOptionsHandler.
//
// All 9 declare a plain Check: every handler resolved the cluster from the
// path and then made exactly one static requireClusterPerm call, then six on
// view:cluster and three on manage:cluster; the notes read has since moved to
// manage:cluster, so five and four. None is Deferred — nothing here
// picks its action or resource at request time — and none is Advisory:
// every read gates on the cluster in its path rather than filtering a
// listing through accessibleClusters.
//
// The resource is "cluster" rather than a dedicated one because that is
// what the handlers checked. These are datacenter-wide settings, so the
// permission that opens them is the permission that opens the cluster.
func registerClusterOptionsEndpoints(reg *Registry, h *handlers.ClusterOptionsHandler) {
	// ── Datacenter options ────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/options",
		Description: "Read the cluster's datacenter options as Proxmox stores them; without manage:cluster, http_proxy has " +
			"its credentials masked (the userinfo before its last @ becomes (set)@, keeping the scheme) and the notes " +
			"(description) are left out. replication, u2f, webauthn and token-policy are objects of text values (a flag " +
			"as \"1\" or \"0\"), consent-text (base64) and location are text as Proxmox stores them, and allowed-tags " +
			"lists the tags the cluster's token may set.",
		Group:       "Clusters",
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetOptions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/options",
		Description: "Change the cluster's datacenter options. Every parameter is optional; the ones " +
			"omitted are left as they are, and a property is cleared by naming it in delete rather than " +
			"by sending it empty. migration_type, which Proxmox does not have, is refused with 400 before anything is " +
			"sent. The audit row names the options set and cleared, never their values.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  clusterParams(updateClusterOptionsParams()),
		Handler:     h.UpdateOptions,
	})

	// ── Description and tags ──────────────────────────────────────────
	//
	// Both are narrow views onto /cluster/options — the same Proxmox call,
	// reading or writing one field group — kept as their own routes because
	// that is what the UI addresses.
	//
	// The description is the datacenter's notes: free text that often holds
	// credentials, so it is read under manage:cluster, as a node's notes are
	// under manage:node. view:cluster is every Viewer.
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/description",
		Description: "Read the cluster's free-text description (the datacenter's notes). Needs manage:cluster: notes often hold credentials.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetDescription,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPut,
		Path:        clusterScope + "/description",
		Description: "Change the cluster's free-text description.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"description": {
				Type:     apischema.String,
				Optional: true,
				// The handler bound this into a plain string and forwarded
				// its ADDRESS unconditionally, so a body that omitted the key
				// cleared the description. Declaring it required would 400 a
				// request that used to work; the Default states what the zero
				// value already meant, so the docs answer "what happens if I
				// leave this out".
				Default:   "",
				MaxLength: apischema.Ptr(65536),
				Typetext:  "<string>",
				Description: "New description. An empty value — or omitting the key entirely, which is " +
					"the same thing here — clears it.",
			},
		}),
		Handler: h.UpdateDescription,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/tags",
		Description: "Read the cluster's registered tags, tag access policy and tag style.",
		Group:       "Clusters",
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetTags,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/tags",
		Description: "Change the cluster's tag settings. Every parameter is optional; the ones omitted " +
			"are left as they are.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			// These three are the UNDERSCORED spellings this endpoint has
			// always taken, which are NOT the hyphenated ones PVE uses and
			// the options endpoint above forwards. The client translates;
			// renaming them here would break every existing caller for no
			// gain.
			"registered_tags": clusterOptionString(4096, "<tag>[;<tag>…]",
				"Semicolon-separated tags the cluster knows about."),
			"user_tag_access": clusterOptionString(4096, userTagAccessTypetext,
				"Which tags a non-privileged user may set on a guest, as a Proxmox property string."),
			"tag_style": clusterOptionString(1024, "<property string>",
				"Tag rendering options, as a Proxmox property string."),
			"delete": clusterOptionString(1024, "<key>[,<key>…]",
				"Comma-separated Proxmox names to clear: registered-tags, user-tag-access, tag-style."),
		}),
		Handler: h.UpdateTags,
	})

	// ── Corosync configuration ────────────────────────────────────────
	for _, r := range []struct {
		suffix      string
		description string
		handler     Handler
	}{
		{"/config", "Read the cluster's corosync configuration.", h.GetClusterConfig},
		{"/config/join", "Read what a node needs to join this cluster, including its fingerprints: nodelist (each node with pve_addr, pve_fp and its link addresses ring0_addr to ring7_addr), preferred_node (the node a new one joins through), totem, config_digest and, from Proxmox VE 9.3, pve-version, the newest pve-manager of the nodes. There is no cluster-wide fingerprint.", h.GetJoinInfo},
		{"/config/nodes", "List the cluster's corosync nodes with their node ID, vote weights, PVE address and ring addresses (ring0_addr to ring7_addr).", h.ListCorosyncNodes},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        clusterScope + r.suffix,
			Description: r.description,
			Group:       "Clusters",
			Permissions: clusterCheck("view", "cluster"),
			Parameters:  clusterParams(nil),
			Handler:     r.handler,
		})
	}
}

// updateClusterOptionsParams is the body of
// PUT /clusters/:cluster_id/options.
//
// It declares all twenty-four fields of proxmox.UpdateClusterOptionsParams,
// including the ones Proxmox spells with hyphens. That is the whole gain
// here: the handler bound an ad-hoc struct, so a misspelled key was
// silently dropped and the caller got a 200 for a save that changed
// nothing. migration_type is not among them: Proxmox's schema has no such
// option (DataCenterConfig.pm) and refused the whole save for it, so it is
// refused here instead, before anything is sent.
func updateClusterOptionsParams() apischema.Properties {
	return apischema.Properties{
		"console":    clusterOptionString(64, "<applet|vv|html5|xtermjs>", "Default console viewer for the whole datacenter."),
		"keyboard":   clusterOptionString(32, "<layout>", "Default keyboard layout for consoles, e.g. en-us."),
		"language":   clusterOptionString(32, "<language>", "Default web UI language."),
		"email_from": clusterOptionString(256, "<email>", "From address Proxmox sends cluster notifications with."),
		"http_proxy": clusterOptionString(512, "<url>", "HTTP proxy Proxmox fetches updates and appliances through."),
		"mac_prefix": clusterOptionString(32, "<prefix>", "MAC address prefix new guest NICs are generated under."),

		"migration": clusterOptionString(512, "<property string>", "Migration settings, e.g. \"type=secure,network=192.0.2.0/24\"."),
		"replication": clusterOptionString(512, "[type=]<secure|insecure>[,network=<CIDR>]",
			"Replication settings, e.g. \"type=secure,network=192.0.2.0/24\". Omitted, left as it is; cleared through delete."),
		"bwlimit": clusterOptionString(512, "<property string>", "Per-operation bandwidth caps in KiB/s, e.g. \"migration=100000,restore=50000\"."),
		"next-id": clusterOptionString(128, "<property string>", "Bounds the VMID the \"next free id\" button suggests, e.g. \"lower=100,upper=1000\"."),
		"ha":      clusterOptionString(256, "<property string>", "Cluster-wide HA settings, e.g. \"shutdown_policy=migrate\"."),
		"fencing": clusterOptionString(64, "<watchdog|hardware|both>", "How the HA stack fences a failed node."),
		"crs":     clusterOptionString(512, "<property string>", "Proxmox's own cluster resource scheduler settings, e.g. \"ha=basic\"."),

		// Proxmox's own sign-in and token settings, as Proxmox property strings
		// it checks itself; a version that lacks one refuses it.
		"u2f": clusterOptionString(1024, "[appid=<APPID>][,origin=<URL>]",
			"U2F settings of Proxmox's own sign-in. Omitted, left as it is; cleared through delete."),
		"webauthn": clusterOptionString(1024, "[rp=<name>][,origin=<URL>][,id=<domain>][,allow-subdomains=<1|0>]",
			"WebAuthn settings of Proxmox's own sign-in. Omitted, left as it is; cleared through delete."),
		"token-policy": clusterOptionString(512,
			"[require-expiry=<1|0>][,max-lifetime=<seconds>][,default-to-max-lifetime=<1|0>]"+
				"[,disallow-expiry-extension=<1|0>][,allow-extension-on-regenerate=<1|0>][,require-privilege-separation=<1|0>]",
			"The policy Proxmox applies to the API tokens it creates or changes (Proxmox VE 9.2.31). Omitted, left as it is; cleared through delete."),
		"consent-text": clusterOptionString(65536, "<base64>",
			"The text Proxmox's sign-in page shows first, base64-encoded. Omitted, left as it is; cleared through delete."),
		"location": clusterOptionString(512, "latitude=<n>,longitude=<n>[,name=<text>]",
			"The cluster's location, which every node without its own takes. Omitted, left as it is; cleared through delete."),

		// Proxmox's schema has minimum 1 and no maximum; 0 is a 400 that fails the whole
		// save. A field is cleared through delete. The ceiling is only what survives the *int.
		"max_workers": {
			Type:     apischema.Integer,
			Optional: true,
			Minimum:  apischema.Ptr(1.0),
			Maximum:  apischema.Ptr(2147483647.0),
			Typetext: "<integer>",
			Description: "Parallel workers a bulk action may run per node, at least 1. To go back to " +
				"Proxmox's default, name max_workers in delete.",
		},

		"description": clusterOptionString(65536, "<string>", "Free-text description, the same value PUT /description writes."),

		// The hyphenated tag spellings PVE itself uses. The /tags route
		// above takes the underscored ones; both reach the same three
		// Proxmox properties.
		"registered-tags": clusterOptionString(4096, "<tag>[;<tag>…]", "Semicolon-separated tags the cluster knows about."),
		"user-tag-access": clusterOptionString(4096, userTagAccessTypetext, "Which tags a non-privileged user may set on a guest, as a Proxmox property string."),
		"tag-style":       clusterOptionString(1024, "<property string>", "Tag rendering options, as a Proxmox property string."),

		"delete": clusterOptionString(1024, "<key>[,<key>…]",
			"Comma-separated option names to clear. This is how a datacenter option is unset: Proxmox "+
				"rejects an empty form value for most of them, so the options tab sends the names here "+
				"instead."),
	}
}
