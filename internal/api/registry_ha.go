package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The shared declaration vocabulary — clusterScope, clusterCheck,
// clusterParams, withParams, optString and optCount — lives in
// registry_vms.go, where the first migrated domain defined it.

// haScope is the path prefix every HA route hangs off.
const haScope = clusterScope + "/ha"

// haSIDParam is a Proxmox HA resource id — "vm:109" — as a PATH parameter.
//
// The pattern accepts BOTH spellings of the separator, and that is
// load-bearing rather than defensive. Fiber (v3.6) decodes only the escapes
// of unreserved characters in a path and resolves its dot segments before
// routing; a ":" stays encoded, and the frontend percent-encodes the SID, so
// what arrives here is "vm%3A109"; the handler runs url.PathUnescape on it before
// handing it to the client, which needs the literal colon because Proxmox
// rejects a percent-encoded one in an HA SID path. A pattern written
// against either spelling alone would reject every real request from one
// of the two directions.
//
// It is the same vocabulary proxmox.validateHAResourceID enforces
// (haResourceIDPattern in client_ha.go): an optional lowercase type
// prefix and a VMID. Stating it here is what keeps a traversal segment out
// of a path the client builds by concatenation — GetHAResource appends the
// SID raw, precisely because Proxmox will not take it escaped.
var haSIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     `^(?:[a-z]{1,16}(?::|%3[aA]))?\d{1,12}$`,
	MaxLength:   apischema.Ptr(32),
	Typetext:    "<type:vmid>",
	Description: `HA resource id, e.g. "vm:109". The colon may be percent-encoded.`,
}

// haConfigIDParam is an HA group or rule name as a PATH parameter.
//
// It is deliberately looser than the pve-configid format the CREATE
// bodies use, for the reason snapshotNameParam gives: Proxmox's own
// configid requires two characters and this does not, so a group or rule
// made outside Nexara cannot become unaddressable through our own stricter
// create rule. What it does enforce is the shape — a leading letter, then
// letters, digits, underscore and dash — which keeps "..", "%2e%2e" and a
// slash out of the raw path segment. The handlers decode that segment
// (decodeParamValue) and the decoded id is re-checked by the client, whose
// methods run validateHAConfigID (internal/proxmox/client_ha.go) before they
// escape an id into a Proxmox path.
//
// The rule is the catalogue's pve-configid-existing, shared with
// snapshotNameParam (registry_vms.go), which is looser than pve-configid by
// the same one character and for the same reason.
func haConfigIDParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Pattern:     apischema.Rule("pve-configid-existing"),
		MaxLength:   apischema.Ptr(128),
		Typetext:    "<name>",
		Description: description,
	}
}

// haFlag is an optional 0/1 integer, which is how Proxmox spells a boolean
// in the HA API and how every one of these endpoints has always taken one.
//
// It carries NO Default. Not because a default would be sent where the key was
// omitted: the ones the handlers forward as a *int are read with p.OptInt,
// which reports a default as not supplied (see apischema.Property.Default), so
// optIntPtr still yields nil and nothing reaches Proxmox. What a Default would
// change is the plain reads — CreateGroup reads restricted and nofailback, and
// CreateRule strict, with p.Int, and the client sends any non-zero value, so a
// Default of 1 would be written on every create that omitted the flag — and
// the documentation, which would advertise a value no route applies: an
// omitted flag is left as it is on a PUT, and gets Proxmox's own default on a
// POST (failback 1, restricted, nofailback and strict 0 — pve-ha-manager
// Resources.pm, Groups.pm, Rules/NodeAffinity.pm).
func haFlag(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Integer,
		Optional:    true,
		Minimum:     apischema.Ptr(0.0),
		Maximum:     apischema.Ptr(1.0),
		Typetext:    "<0|1>",
		Description: description,
	}
}

// haFailbackVersionNote ends both resource failback descriptions, because the
// property does not exist everywhere this API reaches. A resource's own
// failback arrived with HA affinity rules in Proxmox VE 9 (pve-ha-manager
// 5.0.2), taking over from a group's nofailback. PVE 8's resource schema has
// none (pve-ha-manager 4.0.x, e.g. 4.0.7 at 53d8e48, src/PVE/HA/Resources.pm
// and the per-type options), and its create and update schemas carry
// additionalProperties 0 (pve-common stable-bookworm, SectionConfig
// createSchema and updateSchema), so the key is a 400 from Proxmox there. The
// SPA never sends it to PVE 8: haResourceHasFailback in
// features/ha/api/ha-queries.ts gates the resource editor and the rule
// editor's inline add alike.
const haFailbackVersionNote = "Proxmox VE 9 and newer only: on 8 a resource has no failback of its own — " +
	"its HA group's nofailback decides — and Proxmox refuses the key."

// haAutoRebalanceVersionNote ends both auto-rebalance descriptions: the property
// arrived with pve-ha-manager 5.2.2 (Proxmox VE 9.2), and an older Proxmox
// refuses it, as it refuses failback on PVE 8.
const haAutoRebalanceVersionNote = "Proxmox VE 9.2 and newer only; an older Proxmox refuses the key."

// haRetryCount is max_restart or max_relocate: a count Proxmox bounds below
// and not above. pve-ha-manager declares both `type => 'integer', minimum =>
// 0` with no maximum (src/PVE/HA/Resources.pm), so a policy ceiling here would
// 400 a value Proxmox accepts — one an operator set through ha-manager or
// pvesh, say, that a script reads back and resubmits. They were
// optCount(64, …), a bound with no recorded source. Nexara's own editor never
// came near it: its inputs stop at 10, as PVE's own ResourceEdit.js does.
//
// The ceiling that remains is int32's, not a policy — the one
// max_workers (registry_cluster_options.go) carries for the same reason: both
// handlers narrow the value to an int, and a value past int32 would not
// survive that on every platform the binary could be built for.
func haRetryCount(description string) apischema.Property {
	return optCount(2147483647, description)
}

// haComment is the free-text note every HA object carries.
//
// It has NO format and NO pattern, and the empty string is the point: the
// group and rule editors send comment on every save, and the resource editor
// whenever the operator changed it, so a box left or made blank arrives as ""
// and means "clear the note". Proxmox takes it as exactly that for all three
// objects: none declares a format on comment, the update stores the "", and
// SectionConfig's write_config writes a comment only when it is non-empty
// (pve-common src/PVE/SectionConfig.pm), so the key is gone from the file.
// apischema treats "" as a value the caller SUPPLIED (see present() in
// validate.go) and every registered format rejects it, so a format here would
// 400 every save whose comment box is empty.
func haComment(what string) apischema.Property {
	return optString(4096, "<string>",
		"Free-text note stored on the "+what+". An empty value clears it.")
}

// haDigest is Proxmox's optimistic-concurrency token.
//
// Nexara's own UI does not send one, but the endpoint has always accepted
// and forwarded it — the bound parameter struct carries a Digest field and
// the client sets it when non-empty. Leaving it undeclared would turn a
// working external caller's compare-and-swap into "unknown parameter",
// which is the one way this migration could silently remove a safety
// feature rather than add one.
var haDigest = optString(128, "<sha1>",
	"Configuration digest from a previous read. Proxmox refuses the write if the object changed since.")

// registerHAEndpoints declares the 17 HA routes served by HAHandler.
//
// All 17 declare a plain Check: every handler resolved the cluster from
// the path and then made exactly one static requireClusterPerm call, six
// on view:ha and eleven on manage:ha. None is Deferred — nothing here
// picks its action or resource at request time — and none is Advisory:
// every listing gates on the cluster in its path rather than filtering
// through accessibleClusters.
//
// Arm and Disarm additionally call requireArmDisarmSupport, which refuses
// the pair on a cluster below PVE 9.2. That is a capability check, not an
// authorization one — it answers 400, not 403, and it is the same answer
// for every caller — so it stays in the handler and does not make the
// route Deferred.
func registerHAEndpoints(reg *Registry, h *handlers.HAHandler) {
	// ── Resources ─────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   haScope + "/resources",
		Description: "List the guests the cluster's HA manager is managing. Each carries digest, the resource " +
			"configuration's, and errors ({option: [message]}) when Proxmox reports one, as for a group that no " +
			"longer exists.",
		Group:       "High Availability",
		Permissions: clusterCheck("view", "ha"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListResources,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   haScope + "/resources",
		Description: "Put a guest under HA management. Needs execute:vm (execute:container for a container) as well " +
			"as manage:ha unless state is ignored: the default state, started, starts the guest.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"sid": {
				Type: apischema.String,
				// The body spelling, so no percent-encoded separator: a
				// JSON string has no reason to escape a colon, and the
				// create dialog sends "vm:109" literally.
				Pattern:     `^(?:[a-z]{1,16}:)?\d{1,12}$`,
				MaxLength:   apischema.Ptr(32),
				Typetext:    "<type:vmid>",
				Description: `HA resource id for the guest, e.g. "vm:109".`,
			},
			// Optional, like the PUT's. The handler only ever required
			// `sid`, and CreateHAResource drops an empty state rather than
			// forwarding it (client_ha.go), so omitting it has always been
			// a supported shape that lets Proxmox apply its own default.
			// Declaring it required would 400 a caller that never sent it —
			// not Nexara's own dialogs, which always do, but any script.
			"state": haStateParam().AsOptional(),
			"group": optString(128, "<name>",
				"HA group to place the resource in. Omitted or empty leaves it ungrouped."),
			"max_restart": haRetryCount("Times the HA manager may restart the guest on its own node before relocating it. " +
				"Omitted leaves Proxmox's default of 1; send 0 for none."),
			"max_relocate": haRetryCount("Times the HA manager may relocate the guest before giving up. " +
				"Omitted leaves Proxmox's default of 1; send 0 for none."),
			"comment": haComment("resource"),
			"failback": haFlag("Move the guest back to its highest-priority node once that node returns. " +
				"Omitted leaves Proxmox's default, which is on. " + haFailbackVersionNote),
			"auto-rebalance": haFlag("Let the HA manager's automatic rebalancing migrate the guest. Omitted or 1 " +
				"leaves Proxmox's default, which is on, and sends nothing; 0 opts the guest out. " +
				haAutoRebalanceVersionNote),
		}),
		Handler: h.CreateResource,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   haScope + "/resources/:sid",
		Description: "Read one HA resource's configuration, with its digest: the resource editor reads it as it opens, " +
			"and its save sends that digest.",
		Group:       "High Availability",
		Permissions: clusterCheck("view", "ha"),
		Parameters:  clusterParams(apischema.Properties{"sid": haSIDParam}),
		Handler:     h.GetResource,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   haScope + "/resources/:sid",
		Description: "Change an HA resource's configuration. Every parameter is optional; " +
			"the ones omitted are left as they are. 409 when digest no longer matches, the configuration having " +
			"changed since it was read. An auto-rebalance of 1 and an emptied group go to Proxmox in one delete. " +
			"Setting a state other than ignored needs execute:vm (execute:container for a container) as well as manage:ha, " +
			"because HA starts, stops or moves the guest to reach it.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"sid":   haSIDParam,
			"state": haStateParam().AsOptional(),
			// An empty group goes to Proxmox as delete=group, because Proxmox
			// refuses group= outright — see UpdateHAResource in client_ha.go.
			"group": optString(128, "<name>",
				"HA group to move the resource into. An EMPTY value removes it from its group, which is "+
					"what the editor sends when \"none\" is chosen; Nexara asks Proxmox to delete the "+
					"property, since Proxmox refuses an empty group."),
			"max_restart":  haRetryCount("Times the HA manager may restart the guest on its own node before relocating it."),
			"max_relocate": haRetryCount("Times the HA manager may relocate the guest before giving up."),
			"comment":      haComment("resource"),
			"failback":     haFlag("Move the guest back to its highest-priority node once that node returns. " + haFailbackVersionNote),
			// 1 goes to Proxmox as delete=auto-rebalance, its default — see
			// UpdateHAResource in client_ha.go.
			"auto-rebalance": haFlag("Let the HA manager's automatic rebalancing migrate the guest. 1 asks Proxmox " +
				"to delete the property, which is its default; 0 opts the guest out. " + haAutoRebalanceVersionNote),
			"digest": haDigest,
		}),
		Handler: h.UpdateResource,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        haScope + "/resources/:sid",
		Description: "Take a guest out of HA management. The guest itself is untouched.",
		Group:       "High Availability",
		// purge stays under manage:ha, like the delete: Nexara has no
		// delete:ha, and Proxmox's default already purges.
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"sid": haSIDParam,
			"purge": haFlag("0 keeps the guest in the HA rules that name it. Omitted or 1 sends nothing, and " +
				"Proxmox's default takes it out of them, deleting a rule left with no other resource " +
				"(pve-ha-manager 5.0.7, Proxmox VE 9.0.13; an older one refuses 0 and leaves the rules alone)."),
		}),
		Handler: h.DeleteResource,
	})

	// ── Groups ────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   haScope + "/groups",
		Description: "List the cluster's HA groups, each with the group configuration's digest. Answers with an " +
			"empty list on Proxmox VE 9, which migrated groups to HA rules and soft-disables the groups API.",
		Group:       "High Availability",
		Permissions: clusterCheck("view", "ha"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListGroups,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        haScope + "/groups",
		Description: "Create an HA group over a set of nodes. Refused on Proxmox VE 9, which uses HA rules instead.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"group": {
				Type: apischema.String,
				// The CREATE rule is Proxmox's own configid, which is
				// stricter than haConfigIDParam on purpose — see that
				// property's comment for why the path parameter is not.
				Format:      "pve-configid",
				Typetext:    "<name>",
				Description: "Name for the new group: 2-128 characters, starting with a letter.",
			},
			"nodes":      haNodesParam(),
			"restricted": haFlag("Confine the group's guests to these nodes, rather than preferring them."),
			"nofailback": haFlag("Leave a guest where it is once a higher-priority node returns."),
			"comment":    haComment("group"),
		}),
		Handler: h.CreateGroup,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   haScope + "/groups/:group",
		Description: "Change an HA group. Every parameter is optional; the ones omitted are left as they are. " +
			"409 when digest no longer matches.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"group":      haConfigIDParam("HA group name."),
			"nodes":      haNodesParam().AsOptional(),
			"restricted": haFlag("Confine the group's guests to these nodes, rather than preferring them."),
			"nofailback": haFlag("Leave a guest where it is once a higher-priority node returns."),
			"comment":    haComment("group"),
			"digest":     haDigest,
		}),
		Handler: h.UpdateGroup,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        haScope + "/groups/:group",
		Description: "Delete an HA group. Guests in it are left unmanaged by any group.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters:  clusterParams(apischema.Properties{"group": haConfigIDParam("HA group name.")}),
		Handler:     h.DeleteGroup,
	})

	// ── Status ────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   haScope + "/status",
		Description: "Read the HA manager's current view of every managed resource and node: Proxmox's status " +
			"entries. The quorum entry carries quorate. A node's (lrm) entry carries maintenance-requested and " +
			"maintenance-request-queued (a request the HA manager has not taken yet), each only when true. The " +
			"fencing entry carries armed-state (armed, standby, disarming, disarmed) and, while disarming or " +
			"disarmed, resource_mode. A service entry carries the resource's group, max_restart, max_relocate, failback, " +
			"auto-rebalance and comment, with Proxmox's defaults filled in.",
		Group:       "High Availability",
		Permissions: clusterCheck("view", "ha"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetStatus,
	})

	// ── Rules (PVE 9.0+) ──────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   haScope + "/rules",
		Description: "List the cluster's HA rules, each with digest, order and, when Proxmox finds the rule " +
			"infeasible, errors ({option: [message]}). Proxmox's HA stack drops a rule with errors, so DRS and the " +
			"rolling-update pre-flight do not apply it either. Answers with an empty list on a Proxmox version " +
			"without the rules API.",
		Group:       "High Availability",
		Permissions: clusterCheck("view", "ha"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListRules,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   haScope + "/rules",
		Description: "Create an HA rule pinning guests to nodes, or keeping them together or apart. 400 on a " +
			"cluster older than Proxmox VE 9.0, which has no HA rules. On a node-affinity rule, affinity " +
			"negative avoids its nodes, which then take no priorities.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"rule": {
				Type:        apischema.String,
				Format:      "pve-configid",
				Typetext:    "<name>",
				Description: "Name for the new rule: 2-128 characters, starting with a letter.",
			},
			"type":      haRuleTypeParam(),
			"resources": haResourcesParam(),
			"nodes": optString(1024, "<node>[:<priority>][,<node>…]",
				"Nodes a node-affinity rule pins its resources to, each optionally with a priority."),
			"strict":   haFlag("Make a node-affinity rule a hard constraint rather than a preference."),
			"affinity": haAffinityParam(),
			"comment":  haComment("rule"),
			// Only 1 is sent: Proxmox's create_rule drops a false disable.
			"disable": haFlag("Create the rule disabled, so it is kept but applied to nothing. Omitted or 0 " +
				"creates it enabled."),
		}),
		Handler: h.CreateRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   haScope + "/rules/:rule",
		Description: "Change an HA rule. Only type is required — Proxmox needs it on every write — " +
			"and the parameters omitted are left as they are. 409 when digest no longer matches.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"rule":      haConfigIDParam("HA rule name."),
			"type":      haRuleTypeParam(),
			"resources": haResourcesParam().AsOptional(),
			"nodes": optString(1024, "<node>[:<priority>][,<node>…]",
				"Nodes a node-affinity rule pins its resources to, each optionally with a priority."),
			"strict":   haFlag("Make a node-affinity rule a hard constraint rather than a preference."),
			"affinity": haAffinityParam(),
			"comment":  haComment("rule"),
			// 0 goes to Proxmox as delete=disable, because Proxmox discards a
			// falsy disable — see UpdateHARule in client_ha.go.
			"disable": haFlag("Suspend the rule without deleting it. Sending 0 re-enables it: Nexara asks " +
				"Proxmox to delete the property, since Proxmox ignores disable=0."),
			"digest": haDigest,
		}),
		Handler: h.UpdateRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   haScope + "/rules/:rule",
		Description: "Delete an HA rule. Deliberately idempotent, matching Proxmox: deleting a rule that " +
			"is already gone succeeds, and is audited as the no-op it was.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters:  clusterParams(apischema.Properties{"rule": haConfigIDParam("HA rule name.")}),
		Handler:     h.DeleteRule,
	})

	// ── Manager ───────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        haScope + "/manager-status",
		Description: "Read the HA manager's own status, including which node holds the manager lock.",
		Group:       "High Availability",
		Permissions: clusterCheck("view", "ha"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetManagerStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   haScope + "/arm",
		Description: "Re-arm the HA stack cluster-wide after a maintenance window. " +
			"Requires Proxmox VE 9.2 or newer.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters:  clusterParams(nil),
		Handler:     h.ArmHA,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   haScope + "/disarm",
		Description: "Disarm the HA stack cluster-wide for planned maintenance, so fencing and recovery " +
			"stand down. Requires Proxmox VE 9.2 or newer.",
		Group:       "High Availability",
		Permissions: clusterCheck("manage", "ha"),
		Parameters: clusterParams(apischema.Properties{
			"resource_mode": {
				Type: apischema.String,
				// An enum rather than a plain string, because unlike the
				// Proxmox vocabularies elsewhere in this file the handler
				// ALREADY refused anything but these two by name. The
				// declaration states the same rule one layer earlier, and
				// the docs gain the two values.
				Enum:     []string{"freeze", "ignore"},
				Typetext: "<freeze|ignore>",
				Description: "What to do with managed resources while HA is disarmed: freeze their state, " +
					"or ignore them entirely.",
			},
		}),
		Handler: h.DisarmHA,
	})
}

// haStateParam is the requested state of an HA resource.
//
// No Enum, for the reason optString's doc comment gives at length: this is
// Proxmox's own vocabulary, which Proxmox owns and versions, and an Enum
// copied here would date on the next release and reject a value the
// cluster in front of the operator accepts. The Typetext carries the
// values a reader needs without the schema claiming to be their authority.
func haStateParam() apischema.Property {
	return apischema.Property{
		Type:      apischema.String,
		MinLength: apischema.Ptr(1),
		MaxLength: apischema.Ptr(32),
		Typetext:  "<started|stopped|disabled|ignored>",
		Description: "Requested state for the resource. started is what the create dialog sends, and is " +
			"what puts the guest under active HA management.",
	}
}

// haNodesParam is a comma-separated node list, optionally with per-node
// priorities ("pve-01:100,pve-02"). It carries no pattern: the priority
// suffix, the separator and the ordering are all Proxmox's, and a regex
// here would be a second, drifting copy of a rule PVE already enforces
// with a message of its own.
func haNodesParam() apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		MinLength:   apischema.Ptr(1),
		MaxLength:   apischema.Ptr(1024),
		Typetext:    "<node>[:<priority>][,<node>…]",
		Description: "Nodes in the group, each optionally with a priority — higher wins.",
	}
}

// haRuleTypeParam is the rule kind Proxmox's HA rules API takes.
//
// Deliberately NOT an enum. PVE 9.0 shipped node-affinity and
// resource-affinity (pve-ha-manager 5.0.2 and 5.0.3) and later releases may
// add more, and haRuleToResponse in
// handlers/drs.go already has a default branch for a type it does not
// recognise — so the code is written to pass an unknown type through, and
// an enum here would be the one place that refused to.
func haRuleTypeParam() apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		MinLength:   apischema.Ptr(1),
		MaxLength:   apischema.Ptr(64),
		Typetext:    "<node-affinity|resource-affinity>",
		Description: "Rule kind. Proxmox requires it on every write, including an update that changes nothing else.",
	}
}

// haResourcesParam is the comma-separated SID list a rule applies to.
func haResourcesParam() apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		MinLength:   apischema.Ptr(1),
		MaxLength:   apischema.Ptr(4096),
		Typetext:    "<type:vmid>[,<type:vmid>…]",
		Description: `Guests the rule applies to, as HA resource ids: "vm:100,ct:101".`,
	}
}

// haAffinityParam is the direction of a rule.
//
// No enum, matching haRuleTypeParam: positive and negative are Proxmox's
// vocabulary, and handlers/drs.go reads the value back with an if rather
// than a closed switch.
func haAffinityParam() apischema.Property {
	return optString(32, "<positive|negative>",
		"For a resource-affinity rule: positive keeps the guests together, negative keeps them apart. "+
			"For a node-affinity rule (Proxmox VE 9.2.6): positive prefers its nodes, its default, which "+
			"is not sent on a create and is unset on an update; negative avoids them.")
}
