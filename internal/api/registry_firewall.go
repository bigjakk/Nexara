package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The shared declaration vocabulary lives in registry_vms.go; the four-file
// split of NetworkHandler's 66 routes is explained in registry_networks.go.

// firewallScope is the cluster-wide firewall collection, and
// guestFirewallScope is the per-guest one — a guest being a VM or a
// container, both addressed by their Proxmox VMID. :cluster_id is the FIRST path
// parameter of both, which namesACluster (permissions.go) requires of a
// cluster-scoped Check.
const (
	firewallScope      = clusterScope + "/firewall"
	guestFirewallScope = clusterScope + "/vms/:vm_id/firewall"
)

// firewallVMIDParam is the guest whose rule set a route acts on, and it is
// NOT the identifier the rest of /clusters/:cluster_id/vms/:vm_id takes.
//
// Every other /vms/:vm_id route in this API spells :vm_id as Nexara's own
// row uuid (apischema's "vm-id" standard option, which says so in as many
// words). These four spell it as the PROXMOX VMID: the handlers have always
// read it with strconv.Atoi and looked the guest up with
// GetVMByClusterAndVmid. That is a genuine inconsistency in the route table
// rather than something this declaration introduces — the declaration's job
// is to state which of the two a caller must send, since until now the only
// way to find out was to send the wrong one and read the message.
//
// The lookup it feeds is cluster-scoped (GetVMByClusterAndVmid takes the
// cluster from the path), so a VMID that exists on another cluster is a 404
// here rather than a cross-cluster read.
//
// The range matches the one the VM clone body already uses for a new VMID.
// It is well inside int32, which is what safeconv.Int32 narrows it to.
var firewallVMIDParam = apischema.Property{
	Type:     apischema.Integer,
	Minimum:  apischema.Ptr(1.0),
	Maximum:  apischema.Ptr(999999999.0),
	Typetext: "<integer>",
	Description: "Proxmox VMID of the guest (a VM or a container), e.g. 101 — NOT the Nexara uuid " +
		"that the other /vms/{vm_id} routes take.",
}

// firewallRulePosParam is a rule's position in the ruleset it belongs to, as
// a PATH parameter. Shared by the node, cluster, guest and security-group
// rule routes, which all count from 0 at the top of their own list.
//
// Declared as an integer rather than a string so the schema rejects "abc"
// and "-1" before the handler reaches strconv — which is what the
// hand-rolled parse used to do for the first, and never did for the second.
// The ceiling is the int32 range the value is narrowed into rather than a
// policy: Proxmox's own rule lists are far shorter.
var firewallRulePosParam = apischema.Property{
	Type:        apischema.Integer,
	Minimum:     apischema.Ptr(0.0),
	Maximum:     apischema.Ptr(2147483647.0),
	Typetext:    "<integer>",
	Description: "Rule position, counted from 0 at the top of the ruleset.",
}

// firewallRuleDigestParam is the rule list's digest, as every rule listing
// returns it on each item (proxmox.FirewallRule.Digest). Declared on the
// update and delete of all four rule sets — node, cluster, guest and security
// group — and forwarded to Proxmox, which refuses the write when the list has
// changed since it was read; that refusal is a plain PVE die, answered here as
// 409 (handlers.mapFirewallRuleError).
// Rules are addressed by position, so without it a write aimed at a changed
// list lands on whatever rule now sits at that position.
//
// Transcribed from PVE rather than invented: pve-firewall's update_rule and
// delete_rule (src/PVE/API2/Firewall/Rules.pm) declare it as pve-common's
// 'pve-config-digest' standard option (src/PVE/JSONSchema.pm) — an optional
// string with maxLength 64 and no pattern or format, the length allowing a
// sha256 while the firewall's own copy_list_with_digest sends a 40-character
// sha1. Nothing stricter is declared here: a pattern would be Nexara's own and
// would refuse a digest PVE accepts.
//
// Optional, because the routes have always worked without one and an external
// script sending none keeps the unconditional write it always had —
// PVE::Tools::assert_if_modified compares only when both digests are
// non-empty, so an absent or empty digest is no check at all. Nexara's own UI
// always sends it. It is not on the creates: PVE's create_rule accepts one
// and never compares it, because a create prepends and names no position.
var firewallRuleDigestParam = optString(64, "<digest>",
	"Digest of the rule list this write is based on, exactly as the rule listing returns it on "+
		"each rule. Sent, the write is refused with 409 when the list has changed since, "+
		"instead of changing whichever rule now sits at that position. Omitted or empty, the write "+
		"is unconditional.")

// firewallRuleBody is the Proxmox rule shape that FOUR route pairs take —
// the node, cluster, guest and security-group rule sets. Declared once so
// they cannot drift apart.
//
// A fifth surface stores the same shape and is NOT covered by it: the rules
// inside a Nexara firewall template. Those two routes are the ones this
// phase left legacy (see registerFirewallTemplateEndpoints), so they carry
// no schema at all and this helper's guarantee does not reach them.
//
// optional makes type and action optional, which is the update spelling:
// the create handlers refused an empty either, and the update handlers
// refused neither, because an empty type or action is not sent and Proxmox
// then keeps the rule's current value. Making
// them required on update as well would look tidier and would reject a
// request that has always worked.
//
// The create spelling needs MinLength as well as !Optional to say what the
// handlers said. apischema's required check refuses only an ABSENT key —
// present() counts "" as supplied — while the create handlers refused an
// EMPTY type or action too (`req.Type == "" || req.Action == ""`). Without
// the length floor {"type":"in","action":""} was still refused, but by
// Proxmox rather than here: firewallRuleToForm drops the empty action,
// pve-firewall makes action and type mandatory on create, and
// mapProxmoxError passes its "action: property is missing and it is not
// optional" back as a 400.
// What the floor restores is the refusal happening before the round trip —
// and, on the guest route, before resolveGuest's database lookup.
//
// The SECURITY-GROUP create is on the optional side too, and that is not an
// oversight: CreateSecurityGroupRule never checked either field, unlike its
// cluster and node counterparts. The required set is pinned to what each
// handler actually enforced, not to what would be consistent.
//
// Nothing here carries an Enum. The rule vocabulary — macros especially —
// is Proxmox's, it grows with every release, and a copy in this schema would
// reject a macro the cluster in front of the operator accepts. The values
// are relayed as form fields, never as path segments, so what the schema
// owes them is a length bound and a closed parameter SET: a typo'd key now
// comes back as "unknown parameter" instead of silently creating a rule that
// ignores half the request.
func firewallRuleBody(optional bool) apischema.Properties {
	var nonEmpty *int
	if !optional {
		nonEmpty = apischema.Ptr(1)
	}
	return apischema.Properties{
		"type": {
			Type:        apischema.String,
			Optional:    optional,
			MinLength:   nonEmpty,
			MaxLength:   apischema.Ptr(32),
			Typetext:    "<in|out|forward|group>",
			Description: "Direction the rule matches (forward from Proxmox VE 8.3), or group to include a security group.",
		},
		"action": {
			Type:      apischema.String,
			Optional:  optional,
			MinLength: nonEmpty,
			MaxLength: apischema.Ptr(64),
			Typetext:  "<ACCEPT|DROP|REJECT|group name>",
			Description: "What to do with a matching packet, or the security group to include when " +
				"type is group.",
		},
		"source":  optString(512, "<address>", "Source address, CIDR, alias or IP set. Empty matches any."),
		"dest":    optString(512, "<address>", "Destination address, CIDR, alias or IP set. Empty matches any."),
		"sport":   optString(128, "<port|range|list>", "Source port, range or comma-separated list. Empty matches any."),
		"dport":   optString(128, "<port|range|list>", "Destination port, range or comma-separated list. Empty matches any."),
		"proto":   optString(64, "<protocol>", "IP protocol name or number. Empty matches any."),
		"macro":   optString(128, "<macro>", "Proxmox firewall macro to expand into this rule, e.g. SSH."),
		"comment": optString(512, "<string>", "Free-text note stored with the rule."),
		"log":     optString(32, "<nolog|emerg|alert|crit|err|warning|notice|info|debug>", "Log level for matching packets."),
		"iface":   optString(64, "<interface>", "Network interface the rule applies to. Empty applies it to all."),
		"icmp-type": optString(64, "<icmp-type>",
			"ICMP type by name (e.g. echo-request), when proto is icmp, icmpv6 or ipv6-icmp. Not with dport."),
		"enable": {
			Type:     apischema.Integer,
			Optional: true,
			// An INTEGER rather than a boolean, because that is what the wire
			// shape has always been and what the rule list returns: Proxmox
			// treats the field as a counter, where 0 disables and anything
			// higher enables. Declaring it as a boolean would reject the value
			// the listing hands back, which is what an edit form sends
			// straight back in.
			Default:  0,
			Minimum:  apischema.Ptr(0.0),
			Maximum:  apischema.Ptr(2147483647.0),
			Typetext: "<integer>",
			Description: "0 disables the rule; any higher value enables it. Always sent; " +
				"omitted creates the rule disabled.",
		},
	}
}

// firewallRuleUpdateBody is firewallRuleBody for the five rule UPDATE routes,
// which read it through firewallRuleUpdateFromParams: a field left out is not
// sent and keeps its value, and a clearable one sent as "" is cleared (PVE's
// update_rule `delete`). So enable carries NO Default — an update that omitted
// it used to write 0 and disable the rule — and the descriptions say so.
func firewallRuleUpdateBody() apischema.Properties {
	body := firewallRuleBody(true)
	for _, key := range []string{"source", "dest", "sport", "dport", "proto", "macro", "comment", "log", "iface", "icmp-type"} {
		prop := body[key]
		prop.Description += " Omitted keeps the current value; an empty string clears it."
		body[key] = prop
	}
	for _, key := range []string{"type", "action"} {
		prop := body[key]
		prop.Description += " Omitted keeps the current value."
		body[key] = prop
	}
	enable := body["enable"]
	enable.Default = nil
	enable.Description = "0 disables the rule; any higher value enables it. Omitted keeps the current state."
	body["enable"] = enable
	// pve-firewall's update_rule moves the rule and ignores the other fields
	// (Rules.pm), so a move sends moveto alone; no default, as Proxmox has none.
	body["moveto"] = apischema.Property{
		Type:     apischema.Integer,
		Optional: true,
		Minimum:  apischema.Ptr(0.0),
		Maximum:  apischema.Ptr(2147483647.0),
		Typetext: "<integer>",
		Description: "Move the rule in front of the rule at this position (past the last, to the end). " +
			"Every other field of the request is then ignored, as Proxmox ignores it, unless it equals the rule's own position: that is no move, and the other fields apply.",
	}
	return body
}

// firewallOptionsParams is the PUT body for the cluster firewall options,
// transcribed from pve-firewall's set_options (API2/Firewall/Cluster.pm over
// Firewall.pm $cluster_option_properties): the log levels are host and guest
// options, which Proxmox refuses here with the whole PUT, so they are not
// declared.
//
// Every field is optional, which is what the handler did (it checked none)
// AND what the options card relies on: it sends `{"policy_in": "DROP"}` on
// its own, and `{"enable": 0}` on its own. A required field here would break
// both.
func firewallOptionsParams() apischema.Properties {
	return apischema.Properties{
		"enable": {
			Type:     apischema.Integer,
			Optional: true,
			// NO Default: proxmox.ClusterFirewallOptionsUpdate carries *int and
			// firewallOptionsToForm sends the key only when it is non-nil, so
			// "the caller never mentioned enable" and "the caller sent 0" are
			// different requests — one that leaves the firewall as it is, and
			// one that turns it off. The handler's p.OptInt read keeps them
			// apart with or without a default (apischema.Property.Default); a
			// Default of 0 would document every policy-only save as turning
			// the firewall off.
			Minimum:     apischema.Ptr(0.0),
			Maximum:     apischema.Ptr(1.0),
			Typetext:    "<integer>",
			Description: "1 turns the cluster firewall on, 0 off. Omitted leaves it as it is.",
		},
		"ebtables": {
			Type: apischema.Integer, Optional: true,
			Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(1.0), Typetext: "<0|1>",
			Description: "1 applies the ebtables rules cluster-wide (Proxmox's default), 0 does not. Omitted leaves it as it is.",
		},
		"policy_in":  optString(32, "<ACCEPT|REJECT|DROP>", "Default policy for inbound traffic. Empty or omitted leaves it as it is."),
		"policy_out": optString(32, "<ACCEPT|REJECT|DROP>", "Default policy for outbound traffic. Empty or omitted leaves it as it is."),
		"policy_forward": {
			Type: apischema.String, Optional: true, Enum: []string{"ACCEPT", "DROP"}, Typetext: "<ACCEPT|DROP>",
			Description: "Default policy for forwarded traffic (Proxmox VE 8.3 and later). Omitted leaves it as it is.",
		},
		"log_ratelimit": optString(256, "[enable=]<1|0> [,burst=<integer>] [,rate=<rate>]",
			"Log rate limit, as Proxmox's property string: rate is N/second, minute, hour or day, burst 0 to "+
				"10000. Proxmox refuses a limit iptables cannot apply. Empty or omitted leaves it as it is; "+
				"delete resets it."),
		"delete": {
			Type:     apischema.Array,
			Optional: true,
			Items:    &apischema.Property{Type: apischema.String, Enum: slices.Clone(proxmox.ClusterFirewallOptionKeys)},
			// One entry per option; a longer list can only repeat itself.
			MaxLength:   apischema.Ptr(len(proxmox.ClusterFirewallOptionKeys)),
			Typetext:    "<option>[]",
			Description: "Options to reset to Proxmox's default: " + strings.Join(proxmox.ClusterFirewallOptionKeys, ", ") + ".",
		},
		"digest": optString(64, "<digest>",
			"Digest of the options as read; the write is refused with 409 if the options changed since. "+
				"Omitted or empty, the write is unconditional."),
	}
}

// guestFirewallOptionsParams is the PUT body of a guest's firewall options,
// transcribed from pve-firewall's API2/Firewall/VM.pm: each optional, sent
// only when given (update_options merges), with Proxmox's own enums.
func guestFirewallOptionsParams() apischema.Properties {
	flag := func(description string) apischema.Property {
		return apischema.Property{
			Type: apischema.Integer, Optional: true,
			Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(1.0),
			Typetext: "<0|1>", Description: description,
		}
	}
	choice := func(values []string, description string) apischema.Property {
		return apischema.Property{
			Type: apischema.String, Optional: true, Enum: slices.Clone(values),
			Typetext: "<" + strings.Join(values, "|") + ">", Description: description,
		}
	}
	policies := []string{"ACCEPT", "REJECT", "DROP"}
	levels := []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug", "nolog"}
	return apischema.Properties{
		"enable":        flag("1 turns the guest's firewall on: its rules and options apply only then. 0 turns it off."),
		"dhcp":          flag("1 allows DHCP, 0 blocks it."),
		"ndp":           flag("1 allows NDP (IPv6 neighbour discovery), 0 blocks it."),
		"radv":          flag("1 lets the guest send router advertisements, 0 does not."),
		"macfilter":     flag("1 drops traffic whose source MAC is not the network device's, 0 does not."),
		"ipfilter":      flag("1 lets each network device use only the addresses in its ipfilter-net<N> IP set, 0 does not."),
		"policy_in":     choice(policies, "What happens to inbound traffic no rule matches."),
		"policy_out":    choice(policies, "What happens to outbound traffic no rule matches."),
		"log_level_in":  choice(levels, "Log level for inbound traffic the policy handles."),
		"log_level_out": choice(levels, "Log level for outbound traffic the policy handles."),
		"delete": {
			Type:     apischema.Array,
			Optional: true,
			Items:    &apischema.Property{Type: apischema.String, Enum: slices.Clone(proxmox.GuestFirewallOptionKeys)},
			// One entry per option; a longer list can only repeat itself.
			MaxLength:   apischema.Ptr(len(proxmox.GuestFirewallOptionKeys)),
			Typetext:    "<option>[]",
			Description: "Options to reset to Proxmox's own value: " + strings.Join(proxmox.GuestFirewallOptionKeys, ", ") + ".",
		},
		"digest": optString(64, "<digest>",
			"Digest of the options as read; the write is refused with 409 if the options changed since. "+
				"Omitted or empty, the write is unconditional."),
	}
}

// firewallRefTypeParam is the refs filter, with pve-firewall's own enum
// (API2/Firewall/Cluster.pm and VM.pm get_refs): omitted lists both kinds.
var firewallRefTypeParam = apischema.Property{
	Type:        apischema.String,
	Optional:    true,
	Enum:        []string{"alias", "ipset"},
	Typetext:    "<alias|ipset>",
	Description: "Only list references of this type. Omitted lists both.",
}

// firewallIPSetEntryCIDRParam is an IP set entry's address, as a PATH
// parameter.
//
// It carries a PATTERN rather than the cidr format, and the reason is what
// actually arrives: Fiber runs with UnescapePath at its default of false, so
// c.Params decodes only the escapes of unreserved characters (v3.6) — the
// client percent-encodes the slash, which stays encoded, and the handler sees
// "192.0.2.0%2F24" rather than "192.0.2.0/24".
// The cidr format would reject that outright and turn a call that reaches
// Proxmox today into a 400.
//
// (That double encoding WAS a real defect on this route and is now fixed:
// the handler decodes the raw segment before the client sees it, so an
// entry id of "192.0.2.0/24" reaches Proxmox as itself rather than carrying
// a literal "%2F". Every CIDR entry delete was broken until then — only
// bare addresses worked.)
//
// The leading character class excludes "." so that a bare "." or ".." is
// refused as it ARRIVES — but that is all the pattern can see. A bare "%2E" or
// "%2E%2E" no longer arrives at all (Fiber v3.6 decodes it and resolves the dot
// segment before routing), but the handler decodes the segment after the schema
// has run, so "%2E%2E%2F%2E%2E" arrives as "..%2F.." — it matches the pattern
// and decodes to "../..". What refuses that is proxmox.DeleteFirewallIPSetEntry's guard,
// validatePathSegmentAllowingSlash — the slash-tolerant member of the family,
// because a decoded CIDR entry id legitimately contains one. It matters behind
// a normalising proxy in front of pveproxy (pveproxy itself would read the dot
// as a cidr and refuse it; see proxmox.validatePathSegment): there cidr="."
// addresses the IP SET itself, where a DELETE removes the whole set if it is
// empty (Proxmox's delete_ipset refuses one that still has entries, and an
// entry DELETE never sends force) while the audit row still reads as a single-entry
// change; ".." lands on the IP-set collection, which has no DELETE. Do not
// loosen the client guard on the strength of this pattern.
var firewallIPSetEntryCIDRParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     `^[0-9A-Za-z:%][0-9A-Za-z.:%_-]*$`,
	MaxLength:   apischema.Ptr(64),
	Typetext:    "<ip|cidr>",
	Description: "Entry to remove, exactly as the entry listing reports it. Percent-encode the slash of a CIDR.",
}

// registerFirewallEndpoints declares the 36 firewall routes served by
// NetworkHandler.
//
// Every one of them is the uniform shape: resolve the cluster from the path,
// then one static requireClusterPerm. So all 36 declare a plain
// cluster-scoped Check — nothing here is Deferred, Advisory, Public,
// SelfService or global.
//
// Two things about the permissions are worth naming because neither is the
// obvious one, and both are preserved rather than chosen:
//
//   - The resource is :network throughout, and as of the repoint in
//     registry_nodes.go so are the five node firewall routes, which asked
//     for a :firewall resource the permission catalogue never seeded and
//     so answered 403 to everyone for six months. There is no longer a
//     split: every firewall route in the API gates on :network, which is
//     what the catalogue entry describes ("View networks, firewall, SDN").
//     The tally below still records each route's permission so a future
//     divergence is a decision rather than a drift.
//   - every delete is delete:network, as the catalogue describes it ("Delete
//     networks, firewall rules, SDN resources"). Until 2026-11-19 only removing
//     a cluster rule and a guest rule were; deleting an alias, an IP set, an
//     entry, a security group or a group rule took manage:network, the shape
//     the handlers had.
func registerFirewallEndpoints(reg *Registry, h *handlers.NetworkHandler) {
	// ── Cluster firewall rules ────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        firewallScope + "/rules",
		Description: "List the cluster-wide firewall rules in evaluation order.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListClusterFirewallRules,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        firewallScope + "/rules",
		Description: "Add a cluster-wide firewall rule, at the top of the list.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  clusterParams(firewallRuleBody(false)),
		Handler:     h.CreateClusterFirewallRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   firewallScope + "/rules/:pos",
		Description: "Change one cluster-wide firewall rule, or move it with moveto. A field left out keeps its " +
			"current value (enable included); a field sent as an empty string is cleared.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(withParams(firewallRuleUpdateBody(), apischema.Properties{
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		})),
		Handler: h.UpdateClusterFirewallRule,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        firewallScope + "/rules/:pos",
		Description: "Delete one cluster-wide firewall rule by position. Every rule below it moves up.",
		Group:       "Firewall",
		Permissions: clusterCheck("delete", "network"),
		Parameters: clusterParams(apischema.Properties{
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		}),
		Handler: h.DeleteClusterFirewallRule,
	})

	// ── Cluster firewall options ──────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   firewallScope + "/options",
		Description: "Read the cluster firewall's options — its master switch (enable), ebtables, the inbound, outbound " +
			"and forward policies (policy_in, policy_out and, from Proxmox VE 8.3, policy_forward) and the log rate " +
			"limit (log_ratelimit) — with their digest. enable is a count, not a " +
			"flag: above 1 it is the anti-lockout timestamp Proxmox keeps for 60 seconds. ebtables is a boolean.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetFirewallOptions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   firewallScope + "/options",
		Description: "Change the cluster firewall's options. Every field is optional and a field left " +
			"out is not sent, so a body carrying one key changes only that setting; delete resets the " +
			"options it names, and a stale digest is a 409. log_level_in and log_level_out are node and " +
			"guest options and are refused here.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  clusterParams(firewallOptionsParams()),
		Handler:     h.SetFirewallOptions,
	})

	// ── What a rule editor offers ─────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   firewallScope + "/refs",
		Description: "List the aliases and IP sets a cluster, node or security-group rule may name as its " +
			"source or destination, with their scope.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"type": firewallRefTypeParam}),
		Handler:     h.ListFirewallRefs,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        firewallScope + "/macros",
		Description: "List the rule macros Proxmox knows, with a description of each.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListFirewallMacros,
	})

	// ── Per-guest firewall rules ──────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   guestFirewallScope + "/rules",
		Description: "List one guest's (VM or container) firewall rules in evaluation order. vm_id is " +
			"the Proxmox VMID here, not the Nexara uuid the other /vms routes take.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"vm_id": firewallVMIDParam}),
		Handler:     h.ListVMFirewallRules,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        guestFirewallScope + "/rules",
		Description: "Add a firewall rule to one guest (VM or container), at the top of its list.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(withParams(firewallRuleBody(false),
			apischema.Properties{"vm_id": firewallVMIDParam})),
		Handler: h.CreateVMFirewallRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   guestFirewallScope + "/rules/:pos",
		Description: "Change one of a guest's (VM or container) firewall rules, or move it with moveto. A field " +
			"left out keeps its current value (enable included); a field sent as an empty string is cleared.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(withParams(firewallRuleUpdateBody(), apischema.Properties{
			"vm_id":  firewallVMIDParam,
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		})),
		Handler: h.UpdateVMFirewallRule,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        guestFirewallScope + "/rules/:pos",
		Description: "Delete one of a guest's (VM or container) firewall rules by position. Every rule below it moves up.",
		Group:       "Firewall",
		Permissions: clusterCheck("delete", "network"),
		Parameters: clusterParams(apischema.Properties{
			"vm_id":  firewallVMIDParam,
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		}),
		Handler: h.DeleteVMFirewallRule,
	})

	// ── Per-guest firewall options and refs ───────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   guestFirewallScope + "/options",
		Description: "Read one guest's (VM or container) firewall options, with the digest of those " +
			"options. vm_id is the Proxmox VMID. The flags (enable, dhcp, ndp, radv, macfilter, ipfilter) " +
			"come back as booleans, beside policy_in, policy_out, log_level_in and log_level_out.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"vm_id": firewallVMIDParam}),
		Handler:     h.GetGuestFirewallOptions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   guestFirewallScope + "/options",
		Description: "Change one guest's (VM or container) firewall options. A field left out is not sent, " +
			"and delete resets the options it names.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(withParams(guestFirewallOptionsParams(),
			apischema.Properties{"vm_id": firewallVMIDParam})),
		Handler: h.SetGuestFirewallOptions,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        guestFirewallScope + "/refs",
		Description: "List the aliases and IP sets one guest's (VM or container) rules may name: the cluster's and the guest's own.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters: clusterParams(apischema.Properties{
			"vm_id": firewallVMIDParam,
			"type":  firewallRefTypeParam,
		}),
		Handler: h.ListGuestFirewallRefs,
	})

	// ── Aliases ───────────────────────────────────────────────────────
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodGet,
		Path:        firewallScope + "/aliases",
		Description: "List the cluster's firewall aliases — named addresses a rule can refer to.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListFirewallAliases,
	}, h.ListGuestFirewallAliases)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodPost,
		Path:        firewallScope + "/aliases",
		Description: "Create a firewall alias. A name already in use comes back as a conflict, not a gateway error.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name": pveObjectNameParam("Name for the alias, as a rule will refer to it."),
			"cidr": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(64),
				Typetext:  "<ip|cidr>",
				// No cidr FORMAT: Proxmox accepts a bare address here as well
				// as a prefixed one, and netip.ParsePrefix refuses the first.
				Description: "Address or network the alias stands for.",
			},
			"comment": optString(512, "<string>", "Free-text note stored with the alias."),
			// `rename` is deliberately NOT declared on create. It is a field
			// of proxmox.FirewallAliasParams, so c.Bind().Body accepted it
			// before this migration — and CreateFirewallAlias never read it,
			// so sending it did nothing at all. Declaring it would document a
			// parameter with no effect; leaving it out turns the same request
			// into a 400 that says so.
		}),
		Handler: h.CreateFirewallAlias,
	}, h.CreateGuestFirewallAlias)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodPut,
		Path:        firewallScope + "/aliases/:name",
		Description: "Change a firewall alias, or rename it. A field left out keeps its current value.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name":    pveObjectNameParam("Alias to change."),
			"cidr":    optString(64, "<ip|cidr>", "New address or network. Omitted keeps the current one (read first, so this holds on every Proxmox version)."),
			"comment": optString(512, "<string>", "Free-text note. Omitted keeps the current one (read first, as for cidr); an empty string clears it."),
			"digest":  optString(64, "<digest>", "Digest of the alias list as you read it; the update is refused with 409 if it changed since. Omitted uses the digest of the alias list read just before the write."),
			// Empty-or-name rather than pveObjectNameParam's bare rule, which
			// refuses "": proxmox.UpdateFirewallAlias sends rename only
			// `if params.Rename != ""`, so "" has always meant "keep the
			// name" — the empty-means-unset rule registry_networks.go states
			// for this domain.
			"rename": pveObjectNameOrEmptyParam("New name for the alias. Empty or omitted keeps the current one."),
			// `name` is NOT declared as a body field even though
			// proxmox.FirewallAliasParams carries one: the handler reads the
			// alias from the PATH and ignores the body's copy, so a body name
			// that disagreed with the path used to be silently dropped.
		}),
		Handler: h.UpdateFirewallAlias,
	}, h.UpdateGuestFirewallAlias)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodDelete,
		Path:        firewallScope + "/aliases/:name",
		Description: "Delete a firewall alias. Requires delete:network, as every firewall delete does.",
		Group:       "Firewall",
		Permissions: clusterCheck("delete", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name": pveObjectNameParam("Alias to delete."),
			"digest": optString(64, "<digest>",
				"Digest of the alias list as you read it; the delete is refused with 409 if it changed since. "+
					"Omitted or empty, the delete is unconditional."),
		}),
		Handler: h.DeleteFirewallAlias,
	}, h.DeleteGuestFirewallAlias)

	// ── IP sets ───────────────────────────────────────────────────────
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodGet,
		Path:        firewallScope + "/ipset",
		Description: "List the cluster's firewall IP sets.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListFirewallIPSets,
	}, h.ListGuestFirewallIPSets)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodPost,
		Path:        firewallScope + "/ipset",
		Description: "Create an empty firewall IP set. A name already in use comes back as a conflict.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name":    pveObjectNameParam("Name for the IP set, as a rule will refer to it."),
			"comment": optString(512, "<string>", "Free-text note stored with the IP set."),
		}),
		Handler: h.CreateFirewallIPSet,
	}, h.CreateGuestFirewallIPSet)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method: fiber.MethodPut,
		Path:   firewallScope + "/ipset/:name",
		Description: "Rename a firewall IP set or change its comment, as Proxmox's IP set edit does. Rules " +
			"that name the old set are not updated.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name":    pveObjectNameParam("IP set to change."),
			"rename":  pveObjectNameOrEmptyParam("New name for the IP set. Empty or omitted keeps the current one."),
			"comment": optString(512, "<string>", "New comment; an empty string clears it."),
			"digest": optString(64, "<digest>",
				"Digest of the IP set list as you read it; the change is refused with 409 if it changed since. "+
					"Omitted or empty, the change is unconditional."),
		}),
		Handler: h.UpdateFirewallIPSet,
	}, h.UpdateGuestFirewallIPSet)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method: fiber.MethodDelete,
		Path:   firewallScope + "/ipset/:name",
		Description: "Delete a firewall IP set. Proxmox refuses one that still has entries unless force is " +
			"sent, which deletes the entries too. Requires delete:network.",
		Group:       "Firewall",
		Permissions: clusterCheck("delete", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name": pveObjectNameParam("IP set to delete."),
			"force": {
				Type: apischema.Boolean, Optional: true, Typetext: "<boolean>",
				Description: "Delete the set's entries with it (Proxmox's force). Omitted, a set that still has " +
					"entries is refused.",
			},
		}),
		Handler: h.DeleteFirewallIPSet,
	}, h.DeleteGuestFirewallIPSet)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodGet,
		Path:        firewallScope + "/ipset/:name/entries",
		Description: "List the addresses in one firewall IP set.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"name": pveObjectNameParam("IP set to read.")}),
		Handler:     h.ListFirewallIPSetEntries,
	}, h.ListGuestFirewallIPSetEntries)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodPost,
		Path:        firewallScope + "/ipset/:name/entries",
		Description: "Add an address to a firewall IP set.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name": pveObjectNameParam("IP set to add to."),
			"cidr": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(64),
				Typetext:  "<ip|cidr>",
				// No cidr FORMAT, for the reason the alias body gives: a bare
				// address is legal here and netip.ParsePrefix refuses one.
				Description: "Address or network to add.",
			},
			"nomatch": {
				Type:     apischema.Integer,
				Optional: true,
				// NO Default, as for the firewall options enable:
				// proxmox.FirewallIPSetEntryParams carries *int and the key is
				// sent only when the caller chose, so "omitted" (Proxmox's
				// default) and "0" are different requests, and a declared
				// default would document the one as the other.
				Minimum:     apischema.Ptr(0.0),
				Maximum:     apischema.Ptr(1.0),
				Typetext:    "<integer>",
				Description: "1 makes the entry an EXCLUSION from the set. Omitted leaves Proxmox's default.",
			},
			"comment": optString(512, "<string>", "Free-text note stored with the entry."),
		}),
		Handler: h.AddFirewallIPSetEntry,
	}, h.AddGuestFirewallIPSetEntry)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method: fiber.MethodPut,
		Path:   firewallScope + "/ipset/:name/entries/:cidr",
		Description: "Change one IP set entry's nomatch and comment. Proxmox replaces both, so a field left " +
			"out is sent as the entry has it now (read first).",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name": pveObjectNameParam("IP set the entry is in."),
			"cidr": firewallIPSetEntryCIDRParam,
			"nomatch": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Maximum:     apischema.Ptr(1.0),
				Typetext:    "<integer>",
				Description: "1 makes the entry an EXCLUSION from the set, 0 a match. Omitted keeps the current one.",
			},
			"comment": optString(512, "<string>", "Free-text note. Omitted keeps the current one; an empty string clears it."),
			"digest": optString(64, "<digest>",
				"Digest of the IP set as you read it; the change is refused with 409 if it changed since. "+
					"Omitted uses the digest of the set read just before the write."),
		}),
		Handler: h.UpdateFirewallIPSetEntry,
	}, h.UpdateGuestFirewallIPSetEntry)
	registerFirewallSetEndpoint(reg, Endpoint{
		Method:      fiber.MethodDelete,
		Path:        firewallScope + "/ipset/:name/entries/:cidr",
		Description: "Remove one address from a firewall IP set. Requires delete:network.",
		Group:       "Firewall",
		Permissions: clusterCheck("delete", "network"),
		Parameters: clusterParams(apischema.Properties{
			"name": pveObjectNameParam("IP set to remove from."),
			"cidr": firewallIPSetEntryCIDRParam,
			"digest": optString(64, "<digest>",
				"Digest of the set's entries as you read them; the delete is refused with 409 if they changed "+
					"since. Omitted or empty, the delete is unconditional."),
		}),
		Handler: h.DeleteFirewallIPSetEntry,
	}, h.DeleteGuestFirewallIPSetEntry)

	// ── Security groups ───────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        firewallScope + "/groups",
		Description: "List the cluster's firewall security groups — named rule bundles a rule can include.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListSecurityGroups,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        firewallScope + "/groups",
		Description: "Create an empty security group. A name already in use comes back as a conflict.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"group":   pveObjectNameParam("Name for the security group, as a rule will refer to it."),
			"comment": optString(512, "<string>", "Free-text note stored with the group."),
		}),
		Handler: h.CreateSecurityGroup,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   firewallScope + "/groups/:group",
		Description: "Rename a security group or change its comment, as Proxmox's security group edit does. " +
			"Proxmox renames the group in every rule that uses it: the cluster's, each node's and each guest's.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(apischema.Properties{
			"group":   pveObjectNameParam("Security group to change."),
			"rename":  pveObjectNameOrEmptyParam("New name for the group. Empty or omitted keeps the current one."),
			"comment": optString(512, "<string>", "New comment; an empty string clears it. Omitted keeps the current one."),
			"digest": optString(64, "<digest>",
				"Digest of the security group list as you read it; the change is refused with 409 if it changed "+
					"since. Omitted or empty, the change is unconditional."),
		}),
		Handler: h.UpdateSecurityGroup,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        firewallScope + "/groups/:group",
		Description: "Delete an empty security group: Proxmox refuses one that still has rules. Requires delete:network.",
		Group:       "Firewall",
		Permissions: clusterCheck("delete", "network"),
		Parameters:  clusterParams(apischema.Properties{"group": pveObjectNameParam("Security group to delete.")}),
		Handler:     h.DeleteSecurityGroup,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        firewallScope + "/groups/:group/rules",
		Description: "List the rules inside one security group, in evaluation order.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters:  clusterParams(apischema.Properties{"group": pveObjectNameParam("Security group to read.")}),
		Handler:     h.ListSecurityGroupRules,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   firewallScope + "/groups/:group/rules",
		Description: "Add a rule to a security group. type and action are OPTIONAL here, unlike the " +
			"cluster and node rule creates: this handler never required them and Proxmox answers for " +
			"what it gets.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(withParams(firewallRuleBody(true), apischema.Properties{
			"group": pveObjectNameParam("Security group to add to."),
		})),
		Handler: h.CreateSecurityGroupRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   firewallScope + "/groups/:group/rules/:pos",
		Description: "Change one rule inside a security group, or move it with moveto. A field left out keeps its " +
			"current value (enable included); a field sent as an empty string is cleared.",
		Group:       "Firewall",
		Permissions: clusterCheck("manage", "network"),
		Parameters: clusterParams(withParams(firewallRuleUpdateBody(), apischema.Properties{
			"group":  pveObjectNameParam("Security group the rule lives in."),
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		})),
		Handler: h.UpdateSecurityGroupRule,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        firewallScope + "/groups/:group/rules/:pos",
		Description: "Delete one rule from a security group. Requires delete:network, as deleting a cluster or guest rule does.",
		Group:       "Firewall",
		Permissions: clusterCheck("delete", "network"),
		Parameters: clusterParams(apischema.Properties{
			"group":  pveObjectNameParam("Security group the rule lives in."),
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		}),
		Handler: h.DeleteSecurityGroupRule,
	})

	// ── Log ───────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   firewallScope + "/log",
		Description: "Read a page of one node's firewall log, with total, the lines it holds. The firewall " +
			"is cluster-wide but the log is not, so node says which host's to read and is required.",
		Group:       "Firewall",
		Permissions: clusterCheck("view", "network"),
		Parameters: clusterParams(withParams(firewallLogWindowParams(), apischema.Properties{
			// Required, which is what the handler enforced — it answered 400
			// for an absent ?node=. The node-name format additionally rejects
			// the empty string, which c.Query could not tell from absent.
			"node": apischema.StdOption("node-name"),
			"limit": {
				Type:     apischema.Integer,
				Optional: true,
				Default:  500,
				// The floor is 0 rather than 1 because 0 was always
				// REACHABLE: c.Query("limit", "500") substituted its default
				// for an absent or EMPTY value only, so ?limit=0 has been a
				// working request. It does not mean "no limit" —
				// proxmox.GetNodeFirewallLog writes the key only when it is
				// positive, so 0 omits it and Proxmox applies its own default.
				// A NEGATIVE limit is refused now, deliberately, where it was
				// a 200 that meant nothing: strconv.Atoi passed one straight
				// through and the same positive-only check dropped it, so it
				// read exactly like 0. So is an EMPTY ?limit=, which used to
				// take the default of 500 lines: the declaration refuses what
				// it cannot parse instead of substituting, as
				// TestDRSHistoryLimitIsBounded pins for DRS.
				Minimum: apischema.Ptr(0.0),
				// No Maximum, and that DIFFERS from the node firewall log
				// route on purpose: that handler clamped at 5000, so its
				// declaration states the clamp as a bound. This one never
				// clamped, and inventing a ceiling here would 400 a caller
				// who has been reading bigger pages happily.
				Typetext:    "<integer>",
				Description: "Maximum entries to return. Omitted, 500; 0 leaves Proxmox's own default.",
			},
			"start": {
				Type:     apischema.Integer,
				Optional: true,
				Default:  0,
				Minimum:  apischema.Ptr(0.0),
				// No Maximum, for the reason the node syslog offset gives:
				// paging depth was never bounded and a ceiling would break a
				// working caller.
				Typetext:    "<integer>",
				Description: "Line offset into the log.",
			},
		})),
		Handler: h.GetFirewallLog,
	})

	registerGuestFirewallLogEndpoint(reg, h)
}

// firewallLogWindowParams are a firewall log read's since and until, as
// pve-firewall's log method declares them (API2/Firewall/Host.pm): epoch
// seconds, 0 or more, each sent only when given. Shared by the cluster and the
// node firewall log routes, which both read Proxmox's node log.
func firewallLogWindowParams() apischema.Properties {
	bound := func(description string) apischema.Property {
		return apischema.Property{
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0),
			Typetext: "<integer>", Description: description,
		}
	}
	return apischema.Properties{
		"since": bound("Only lines logged at or after this Unix time. With since or until, Proxmox reads " +
			"the rotated logs as well as the current one."),
		"until": bound("Only lines logged at or before this Unix time."),
	}
}
