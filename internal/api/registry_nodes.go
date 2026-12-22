package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The shared declaration vocabulary — clusterScope, clusterCheck,
// clusterParams, nodeParams, withParams, optFlag, optString and the
// emptyOrNodeName sentinel — lives in registry_vms.go, where the first
// migrated domain defined it.

// nodeScope is the collection every node route hangs off. :cluster_id is
// the FIRST path parameter on every one of them, which namesACluster
// (permissions.go) requires of a cluster-scoped Check.
const nodeScope = clusterScope + "/nodes"

// nodeRowParams is the pair the three routes carry that take Nexara's own
// node ROW id rather than the Proxmox node name.
//
// The two identifiers are genuinely different and the paths spell them
// differently on purpose: :node_id is a uuid this collector assigned,
// :node_name is what Proxmox calls the host. Confusing them has bitten
// this codebase before (see the vm-id standard option), so the docs say
// which one a route takes rather than leaving a caller to try both.
func nodeRowParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"node_id": {
			Type:        apischema.String,
			Format:      "uuid",
			Typetext:    "<uuid>",
			Description: "Nexara node identifier, as GET /clusters/{cluster_id}/nodes returns it — not the Proxmox node name.",
		},
	}, extra)
}

// devicePathBody is the /dev/… body both the single-device pattern and the
// comma-separated list pattern are built from, so the two cannot drift.
//
// Anchored at /dev/ because that is the only shape PVE accepts: its own
// `disk` parameter carries the pattern ^/dev/[a-zA-Z0-9/]+$, so a bare
// "sda" has never been a working request. The character class is slightly
// wider than PVE's — dots, dashes, underscores and pluses, for the
// /dev/disk/by-id/… spellings a future PVE might take — and PVE still
// applies its own.
//
// Every SEGMENT must begin with an alphanumeric, not just the first one.
// That is what keeps a "." or ".." segment out of the middle of the path
// as well as off the front: a first-character-only anchor refuses
// /dev/../etc/passwd and accepts /dev/sda/../../etc/passwd, which is the
// shape the anchor is here to exclude. RE2 cannot express it as a negative
// lookahead, so it is expressed as a repeated segment instead.
const devicePathBody = `/dev/[A-Za-z0-9][A-Za-z0-9._+-]*(?:/[A-Za-z0-9][A-Za-z0-9._+-]*)*`

// devicePathParam is a block device as Proxmox names it.
//
// These values go out as FORM or QUERY parameters, never as a path
// segment, so nothing downstream resolves the ".." that devicePathBody
// refuses — the anchor is here so that a value the UI never sends cannot
// reach a node as a device name at all.
func devicePathParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Pattern:     `^` + devicePathBody + `$`,
		MaxLength:   apischema.Ptr(256),
		Typetext:    "</dev/...>",
		Description: description,
	}
}

// storageObjectNameParam is a ZFS pool, LVM volume group or LVM-thin pool
// name, in a PATH segment or in the body that creates one.
//
// The same Property serves both ends deliberately: proxmox.DeleteNodeZFSPool
// and its two siblings run validatePathSegment on the value, and a create
// rule looser than the delete rule would produce an object this API could
// not remove. Requiring a leading alphanumeric is what keeps "." and ".."
// out — the traversal segments validatePathSegment exists for — which RE2
// cannot express as a negative lookahead.
//
// The character class is the union of what ZFS and LVM each allow: ZFS
// wants a leading letter and accepts [A-Za-z0-9_.:-], LVM accepts
// [A-Za-z0-9+_.-] and refuses a leading hyphen. Anything narrower would
// make an existing object created outside Nexara undeletable through it.
func storageObjectNameParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Pattern:     `^[A-Za-z0-9][A-Za-z0-9._:+-]*$`,
		MaxLength:   apischema.Ptr(128),
		Typetext:    "<name>",
		Description: description,
	}
}

// cleanupParams are the two flags the four disk-destroying DELETEs share.
//
// Both were read with fiber.Query[bool], which answers false for anything
// it cannot parse — so ?cleanup-disks=yes silently left the disks alone.
// Declared as booleans they are coerced (true/1/yes/on all work) and a
// value that means neither is a 400 that names the field.
func cleanupParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"cleanup-disks": optFlag(
			"Also wipe the partition table of every disk the object occupied."),
		"cleanup-config": optFlag(
			"Also remove the Proxmox storage entry that was created alongside it, for which Proxmox also " +
				"asks the token for Datastore.Allocate on /storage."),
	}, extra)
}

// syslogTimeParam is one end of the syslog or journal window.
//
// It carries NO format and no pattern, and that is the whole point: three
// spellings are accepted — a Proxmox wall clock, a relative offset
// ("-1h", "30m ago") and a unix timestamp — and which one a value is
// decides how it is rendered against the node's own clock. That resolution
// lives in normalizeSyslogTime / parseJournalTime, which own the rule and
// answer with messages of their own; a per-parameter pattern here could
// only re-state one of the three.
//
// The EMPTY STRING also has to survive: an empty `since` means "use the
// default window", which every registered format would reject.
func syslogTimeParam(description string) apischema.Property {
	return optString(64, "<YYYY-MM-DD[ HH:MM[:SS]]|-1h|30m ago|unix seconds>", description)
}

// syslogParams are the query parameters of a syslog read, a node's and a PBS
// server's alike: both take Proxmox's syslog schema.
func syslogParams() apischema.Properties {
	return apischema.Properties{
		"start": {
			Type:     apischema.Integer,
			Optional: true,
			// -1 is Proxmox's "give me the newest entries" and is what the
			// handler substituted for a missing ?start=. Stated as the
			// Default so the docs answer what omitting it does.
			Default: -1,
			Minimum: apischema.Ptr(-1.0),
			// No Maximum: paging depth was never bounded here, and inventing
			// a ceiling would 400 a caller who has been paging happily. The
			// lower bound is what closes the real hole — strconv.Atoi mapped
			// a non-numeric value to 0, silently answering from the top.
			Typetext:    "<integer>",
			Description: "Line offset into the matched entries. -1, the default, returns the newest page.",
		},
		"limit": {
			Type:     apischema.Integer,
			Optional: true,
			Default:  handlers.DefaultSyslogLimit,
			Minimum:  apischema.Ptr(1.0),
			// The ceiling the handler CLAMPED to, read from the handler's
			// own constant. Declared as a bound instead, so ?limit=50000 is
			// a 400 rather than a silently substituted page size a caller
			// cannot tell from their own.
			Maximum:     apischema.Ptr(float64(handlers.MaxSyslogEntries)),
			Typetext:    "<integer>",
			Description: "Maximum entries to return.",
		},
		"since": syslogTimeParam("Start of the window. Omitted or empty reads the last 24 hours. " +
			"Cannot reach further back than 90 days."),
		"until": syslogTimeParam("End of the window. Omitted or empty reads up to now."),
		"service": optString(128, "<unit>",
			"Return only entries from this systemd unit. Empty or omitted returns every unit's."),
	}
}

// journalParams are the query parameters of a journal read, a node's and a PBS
// server's alike. The filters (priority, service, unit, kernel, structured,
// identifiers, units) need Proxmox VE 9.2.4 or PBS 4.2.3.
func journalParams() apischema.Properties {
	return apischema.Properties{
		"since": syslogTimeParam("Start of the window. Cannot reach further back than 90 days."),
		"until": syslogTimeParam("End of the window."),
		"lastentries": {
			Type:     apischema.Integer,
			Optional: true,
			// NO Default: the handler falls back to 500 lines only when
			// NOTHING else bounds the read — no window, no cursor and no line
			// count — which is a cross-field rule no per-parameter default
			// can express. The handler reads this with p.OptInt, which a
			// default cannot fool (apischema.Property.Default), so one would
			// not add a line count to a cursor-paged request; it would
			// document one that no such request carries.
			Minimum: apischema.Ptr(1.0),
			// The ceiling the handler clamped to with min(), read from its
			// own constant; declared as a bound so an over-large ask is a
			// 400 rather than a quiet substitution.
			Maximum:  apischema.Ptr(float64(handlers.MaxJournalEntries)),
			Typetext: "<integer>",
			Description: "Return the newest N lines, those before until when it is given. Conflicts with since and " +
				"startcursor. Omitted with no window and no cursor reads the last 500.",
		},
		"startcursor": optString(1024, "<cursor>",
			"Read the entries after this journald cursor, as the last cursor of a previous read reports "+
				"it (a structured read's last_cursor). Conflicts with since."),
		"endcursor": optString(1024, "<cursor>",
			"Read the entries before this journald cursor, as the first cursor of a previous read "+
				"reports it (a structured read's first_cursor). Conflicts with until."),
		// Proxmox's own patterns (pve-manager PVE/API2/Nodes.pm, journal).
		"priority": {
			Type:     apischema.String,
			Optional: true,
			Pattern:  `^([0-7](\.\.[0-7])?)?$`,
			Typetext: "<N|LOW..HIGH>",
			Description: "Only entries of this syslog priority: a level from 0 (emerg) to 7 (debug), with " +
				"every more severe one, or a LOW..HIGH range. Empty means no priority filter.",
		},
		"service": {
			Type:        apischema.String,
			Optional:    true,
			Pattern:     `^[A-Za-z0-9_.@:*?!\[\]\/-]+$`,
			MaxLength:   apischema.Ptr(128),
			Typetext:    "<glob>",
			Description: "Only entries whose syslog identifier matches this glob, e.g. pve* or postfix/*.",
		},
		"unit": {
			Type:        apischema.String,
			Optional:    true,
			Pattern:     `^[A-Za-z0-9_.@:-]+$`,
			MaxLength:   apischema.Ptr(256),
			Typetext:    "<unit>",
			Description: "Only entries of this systemd unit; the .service suffix is implied.",
		},
		"kernel":     optFlag("Only kernel messages."),
		"structured": optFlag("Answer one record per entry instead of text lines."),
		"identifiers": optFlag("With structured, also list the syslog identifiers present, for a filter's " +
			"choices."),
		"units": optFlag("With structured, also list the systemd units present, for a filter's choices. The journal " +
			"holds one for every SSH login (session-N.scope), and on a host with tens of thousands the read times " +
			"out; the host's service list is the quick source."),
	}
}

// nodeServiceParam is the :service of a node's service action.
var nodeServiceParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     apischema.Rule("service-id"),
	MaxLength:   apischema.Ptr(64),
	Typetext:    "<service>",
	Description: "Service name as the service listing reports it, e.g. pveproxy.",
}

// registerNodeEndpoints declares the 44 node routes served by NodeHandler.
//
// Every one of them is the uniform shape: resolve the cluster from the
// path, then one static requireClusterPerm. So all 44 declare a plain
// cluster-scoped Check and every hand-placed call is gone from the handler
// bodies — nothing here is Deferred, Advisory, Public or SelfService, and
// nothing is global: a node belongs to exactly one cluster, and that
// cluster is the first placeholder in every path.
//
// 38 of the 44 were migrated from hand-placed checks. The other six, the node
// options and notes routes, the two memory-module routes and the directory
// destroy, were born declared: there is no handler check of theirs to compare
// against, so registry_nodes_test.go records them apart from that historical
// table (nodeAddedPermissions).
//
// Two permission choices are worth naming because they are not the
// obvious one:
//
//   - the support bundle is manage:node, not view:node. It is a full
//     disclosure of the host — storage backing paths, network layout, the
//     package inventory and every guest's config — so it sits with the
//     operator actions rather than with the telemetry. See GetNodeReport.
//   - the five firewall routes are view/manage/delete:NETWORK, not :node. The
//     node's ruleset is a firewall object, and every other firewall route
//     in the API — all 28 of them in registry_firewall.go — gates on
//     :network, as does the catalogue entry itself
//     ("View networks, firewall, SDN", migrations/000016_rbac.up.sql).
//     These five asked for :firewall instead, a resource the catalogue has
//     never contained, so from the day they shipped (c129078, 2026-03-23)
//     they answered 403 to every caller including Admin — HasPermission
//     can only match a row that exists. Repointing them widens nothing in
//     practice: a Viewer already holds view:network and an Operator
//     manage:network, and those already carry the cluster-wide and
//     per-guest firewall rules, which are strictly broader than one node's.
//     TestGuard_DeclaredPermissionsExistInTheCatalogue now fails on any
//     declaration naming a resource the migrations do not seed.
//
// The node hardware listings the VM dialogs use (/bridges, /hardware/*,
// /machine-types, /cpu-models, /cpu-flags, /isos) are NOT here: they are
// VMHandler methods and are declared in registry_vms.go.
func registerNodeEndpoints(reg *Registry, h *handlers.NodeHandler) {
	// ── Inventory ─────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope,
		Description: "List every node Nexara has collected for this cluster, with its sizing, versions and last-seen time.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListByCluster,
	})
	for _, r := range []struct {
		suffix      string
		description string
		handler     Handler
	}{
		{"/disks", "List the physical disks collected for one node, by its Nexara node id, each with its model, size, health and wearout.", h.ListNodeDisks},
		{"/network-interfaces", "List the network interfaces collected for one node, by its Nexara node id.", h.ListNodeNetworkInterfaces},
		{"/pci-devices", "List the PCI devices collected for one node, by its Nexara node id.", h.ListNodePCIDevices},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        nodeScope + "/:node_id" + r.suffix,
			Description: r.description,
			Group:       "Nodes",
			Permissions: clusterCheck("view", "node"),
			Parameters:  nodeRowParams(nil),
			Handler:     r.handler,
		})
	}

	// ── DNS, time and power ───────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/dns",
		Description: "Read a node's live DNS resolver configuration.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeDNS,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPut,
		Path:        nodeScope + "/:node_name/dns",
		Description: "Write a node's DNS resolver configuration. Every field is replaced, so send the servers you want kept.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"search": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(255),
				Typetext:    "<domain>",
				Description: "Search domain. Required: Proxmox refuses a DNS write without one.",
			},
			// Optional and format-free because the dialog sends all three
			// unconditionally and leaves the unused ones EMPTY, which is how
			// Proxmox is told to clear that resolver. Every registered format
			// rejects "", so borrowing the ip format would 400 a request that
			// has always worked.
			"dns1": optString(64, "<ip>", "First resolver. Empty clears it."),
			"dns2": optString(64, "<ip>", "Second resolver. Empty clears it."),
			"dns3": optString(64, "<ip>", "Third resolver. Empty clears it."),
		}),
		Handler: h.SetNodeDNS,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/time",
		Description: "Read a node's timezone and its clock, as both UTC and node-local epoch seconds.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeTime,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPut,
		Path:        nodeScope + "/:node_name/time",
		Description: "Set a node's timezone.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"timezone": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(64),
				Typetext:  "<Area/Location>",
				Description: "IANA timezone name, e.g. Etc/UTC. Proxmox owns the vocabulary and rejects " +
					"a name its tzdata does not carry.",
			},
		}),
		Handler: h.SetNodeTimezone,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/status",
		Description: "Read a node's status live from Proxmox, as its Summary does: uptime, idle, cpu, wait, " +
			"cpuinfo (cores counts the physical cores of every socket together, cpus the logical CPUs; " +
			"Proxmox sends no thread count), memory (with available from Proxmox VE 9.0), swap, ksm (shared), " +
			"rootfs, loadavg, kversion, current-kernel and boot-info (mode efi or legacy-bios, and " +
			"secureboot). boot-info and current-kernel are absent from a node older than Proxmox VE 8.1. " +
			"Proxmox answers only a token with Sys.Audit on the node.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/subscription",
		Description: "Read a node's subscription live from Proxmox: status, level, message, productname, sockets, " +
			"checktime, nextduedate, regdate and url. The subscription key, server ID and signature are never " +
			"returned: the key and server ID are the enterprise repository's login. Proxmox itself shows them " +
			"only to a token holding Sys.Audit on the node.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeSubscription,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        nodeScope + "/:node_name/shutdown",
		Description: "Power a node off. Guests on it are not migrated first.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.ShutdownNode,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        nodeScope + "/:node_name/reboot",
		Description: "Reboot a node. Guests on it are not migrated first.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.RebootNode,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/maintenance",
		Description: "Enter or leave HA node maintenance. On Proxmox VE 9.2.33 it goes through Proxmox's API, " +
			"which needs Sys.Modify on / for the token; an older cluster, or a token Proxmox refuses, runs " +
			"ha-manager over SSH with the cluster's stored credentials. A cluster with neither can use evacuate instead. " +
			"Entering maintenance has HA migrate the guests away, so it also needs execute:vm and execute:container " +
			"for the kinds running on the node, as evacuate does; a guest list that cannot be read refuses it. " +
			"Leaving it lets HA move guests back onto the node, so it needs execute:vm and execute:container.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"enable": {
				Type:     apischema.Boolean,
				Typetext: "<boolean>",
				Description: "true enters maintenance and drains the node's HA guests; false leaves it. " +
					"Required, because neither direction is a safe default to assume.",
			},
		}),
		Handler: h.SetNodeMaintenance,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/evacuate",
		Description: "Migrate every running guest off a node. Nexara picks each target with the same " +
			"HA and DRS constraints the rolling orchestrator uses, unless target_node names one. As in Proxmox's " +
			"bulk migrate, a target node older than Proxmox VE 9.2.33 is refused for the guests of a source at " +
			"9.2.33 or later: a target_node so refused answers 400, and message names the nodes left out. " +
			"It migrates each guest, so besides manage:node it needs execute:vm for a VM and execute:container " +
			"for a container on the node; a guest the caller may not execute answers 403 naming it, before anything is sent.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"target_node": {
				Type:     apischema.String,
				Optional: true,
				// Empty is the "let Nexara choose" spelling the dialog sends, so
				// this cannot borrow the node-name format — every registered
				// format rejects "". The handler branches on exactly that value
				// and skips the constraint load when it is set.
				Pattern:   emptyOrNodeName,
				MaxLength: apischema.Ptr(63),
				Typetext:  "<name>",
				Description: "Send every guest to this one node. Empty or omitted lets Nexara score a " +
					"target per guest against the cluster's HA and DRS rules.",
			},
			"with_local_disks": {
				Type: apischema.Boolean, Optional: true, Default: true, Typetext: "<boolean>",
				Description: "Let a running VM's local disks move with it (with-local-disks), as Proxmox's bulk " +
					"migrate does. False leaves a running VM with local disks where it is, its result saying why.",
			},
		}),
		Handler: h.EvacuateNode,
	})

	// ── Node options and notes ────────────────────────────────────────
	// The node's own settings and its notes. They live in the same file as the
	// node's ACME settings (/etc/pve/nodes/<node>/config), which
	// registry_acme.go declares under .../acme-config: the routes share one
	// compare-and-swap, so each one's sees the others' writes, and the delete
	// allow-lists of the two writers are kept disjoint in the client
	// (deletableNodeOptionKeys, deletableNodeACMEKeys), which is where every
	// refusal below is made.
	//
	// What the reads return as `digest`, and the writes take, is a save token and
	// not Proxmox's digest of the file (handlers/node_config_token.go). Proxmox's
	// is the unsalted SHA1 of the whole file, notes included, which it writes
	// deterministically, so a caller shown it could test guesses at the notes
	// against it; the token is an HMAC of it under a key only Nexara has, bound to
	// the cluster and the node, and the save re-reads the digest to check it.
	//
	// The notes are read on their own route and under their own permission.
	// Old notes sometimes hold credentials, and view:node — which the settings
	// are read under — is held by every built-in Viewer, an SSO user
	// provisioned on first login included. Both reads are the one client call;
	// what each route sends is decided by its own response type
	// (nodeOptionsResponse, nodeNotesResponse in the handler), so the settings
	// never carry the notes along.
	//
	// Not acmeView()/acmeManage() and not the :node spelling: those tie a route
	// to the certificate permissions and to the ACME tally in
	// registry_acme_test.go, and these are node settings.
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/options",
		Description: "Read one node's own settings — the delay before it starts its on-boot guests, the " +
			"auto-ballooning target, Wake-on-LAN and location — with `digest`, a save token for the node " +
			"config file they live in. The notes are not in this answer: they are read through .../notes, " +
			"which needs manage:node. Only the settings the node has are returned: an absent one is unset " +
			"and Proxmox's default applies. `digest` is an opaque token and not Proxmox's own digest of the " +
			"file, which Nexara never returns: that one hashes the whole file, the notes included, and would " +
			"let a caller test guesses at them. Send the token back on the PUT, exactly as it was returned, " +
			"to make the write a compare-and-swap. It is returned only to a caller who holds manage:node, " +
			"who is the one who can use it, and is absent while the node has no config file, which includes " +
			"a file that has been emptied: Proxmox reads that as none. The node's ACME settings live in the " +
			"same file and are read through .../acme-config instead. The node must be online, and the " +
			"cluster's Proxmox API token must hold Sys.Audit on /.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeOptions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/notes",
		Description: "Read one node's notes, with `digest`, a save token for the node config file they live " +
			"in. This needs manage:node and not view:node: the notes are free text that sometimes holds " +
			"credentials, and every built-in Viewer holds view:node. A node with no notes answers without " +
			"a description, and `digest` is absent while the node has no config file, or an emptied one. " +
			"`digest` is an opaque token and not Proxmox's own digest of the file, which Nexara never " +
			"returns; send it back on the PUT, exactly as it was returned, to make the write a " +
			"compare-and-swap. The answer is marked no-store. The settings are read through .../options. " +
			"The node must be online, and the cluster's Proxmox API token must hold Sys.Audit on /.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeNotes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   nodeScope + "/:node_name/options",
		Description: "Change one node's own settings and notes. An omitted or EMPTY field leaves the stored " +
			"value alone, and 0 is written like any other value; clearing a setting means naming it in " +
			"`delete`. A request that sets nothing and clears nothing is refused, because Proxmox would " +
			"rewrite the whole config file for it. Naming a key in both is refused rather than silently " +
			"resolved as a delete, which is what Proxmox would do. Sending `digest` makes the write a " +
			"compare-and-swap: it is the save token a read returned, sent back unchanged — not Proxmox's own " +
			"digest, which no read returns and which is always answered 409 — and Nexara checks it against " +
			"the node config as it is now, answering 409, with nothing written, when the config changed " +
			"since the token was read (an ACME settings change counts, as they share the file) or the token " +
			"is not one a read returned. Omitting it writes unconditionally. A Proxmox VE too old to know a " +
			"setting refuses it with 400 naming it, and a request body over Proxmox's limit is answered " +
			"413. The notes are written here, as `description`, and read back through .../notes, which " +
			"needs manage:node. The node must be online, and the cluster's Proxmox API token must hold " +
			"Sys.Modify on /, which Proxmox's Administrator role has and PVEAdmin does not.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nodeOptionsParams()),
		Handler:     h.SetNodeOptions,
	})

	// ── Disks, ZFS, LVM and directories ───────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/disks/list",
		Description: "List a node's physical disks live from Proxmox, including what each one is currently used for. " +
			"Each entry also carries used (what uses it, empty for nothing), gpt, mounted, osdid (-1 off a Ceph OSD), " +
			"osdid_list, journals, db and wal (the Ceph journals, DBs and WALs on it), parent (a partition's disk), " +
			"transport (Proxmox VE 9.3), by_id_link, rpm, vendor, wwn, and wearout, the endurance left as Proxmox reports it.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		// Proxmox's own filters (pve-storage API2/Disks.pm list), the same on
		// every release Nexara supports.
		Parameters: nodeParams(apischema.Properties{
			"include-partitions": optFlag("Also list each disk's partitions, each naming its disk in parent."),
			"skipsmart":          optFlag("Skip the S.M.A.R.T. reads, which give each disk's health and wearout."),
			"type": {
				Type:     apischema.String,
				Optional: true,
				Enum:     []string{"unused", "journal_disks"},
				Typetext: "<unused|journal_disks>",
				Description: "List only the unused disks, or the journal_disks: those not an OSD that are unused, " +
					"GPT-partitioned or LVM, which a Ceph OSD's DB or WAL can go on.",
			},
		}),
		Handler: h.ListLiveDisks,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/disks/smart",
		Description: "Read one disk's SMART attributes.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters: nodeParams(apischema.Properties{
			"disk":       devicePathParam("Block device to read, as the disk listing reports it, e.g. /dev/sda."),
			"healthonly": optFlag("Answer only the health verdict, without the attributes."),
		}),
		Handler: h.GetDiskSMART,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/disks/zfs",
		Description: "List a node's ZFS pools with their health and capacity.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.ListZFSPools,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        nodeScope + "/:node_name/disks/zfs",
		Description: "Create a ZFS pool from one or more of a node's unused disks. Proxmox does the work in a background task.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"name": storageObjectNameParam("Name for the new pool."),
			"raidlevel": {
				Type: apischema.String,
				// Proxmox's own enum (pve-storage Disks/ZFS.pm), the same on every
				// release Nexara supports: dRAID and RAID10 predate PVE 8.
				Enum:        []string{"single", "mirror", "raid10", "raidz", "raidz2", "raidz3", "draid", "draid2", "draid3"},
				Typetext:    "<single|mirror|raid10|raidz|raidz2|raidz3|draid|draid2|draid3>",
				Description: "ZFS layout for the pool.",
			},
			"devices": {
				Type: apischema.String,
				// The list form, built from the same body as devicePathParam
				// so the two cannot disagree about what a device path is.
				Pattern:     `^` + devicePathBody + `(?:,` + devicePathBody + `)*$`,
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "</dev/...>[,/dev/...]",
				Description: "Comma-separated block devices to build the pool from. Everything on them is destroyed.",
			},
			"compression": optString(32, "<on|off|lz4|zstd|gzip|lzjb|zle>",
				"Compression algorithm. Empty or omitted leaves Proxmox's default, which is on (LZ4)."),
			"ashift": {
				Type:     apischema.Integer,
				Optional: true,
				// 0 is the "not chosen" spelling the client already reads: it
				// only sends ashift when the value is positive, and Proxmox
				// then creates the pool with ashift=12 (ZFS.pm). Stated as the
				// Default so the docs answer what omitting it does.
				Default: 0,
				Minimum: apischema.Ptr(0.0),
				// ZFS's own ceiling: ashift is a power-of-two exponent, and 16
				// is 64 KiB. Proxmox's own minimum is 9.
				Maximum:     apischema.Ptr(16.0),
				Typetext:    "<integer>",
				Description: "Sector-size exponent, 9 (512 B) to 16 (64 KiB). Omitted or 0 uses Proxmox's default, 12.",
			},
			"draid-config": optString(64, "data=<integer>,spares=<integer>",
				"dRAID layout: data devices per redundancy group and distributed spares. Proxmox takes it "+
					"only with a dRAID level."),
			"add_storage": optFlag("Also add the pool as a Proxmox storage (zfspool, for disk images and " +
				"container volumes) on this node. Proxmox then also needs Datastore.Allocate on /storage."),
		}),
		Handler: h.CreateZFSPool,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        nodeScope + "/:node_name/disks/zfs/:pool_name",
		Description: "Destroy a ZFS pool and everything stored in it. Irreversible.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(cleanupParams(apischema.Properties{
			"pool_name": storageObjectNameParam("ZFS pool to destroy."),
		})),
		Handler: h.DeleteZFSPool,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/disks/lvm",
		Description: "List a node's LVM volume groups with their size and free space, each with pvs, its physical volumes (name, size and free, in bytes).",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.ListLVM,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        nodeScope + "/:node_name/disks/lvm",
		Description: "Create an LVM volume group on one of a node's unused disks.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"name":        storageObjectNameParam("Name for the new volume group."),
			"device":      devicePathParam("Block device to build the volume group on. Everything on it is destroyed."),
			"add_storage": optFlag("Also add a Proxmox storage entry pointing at the new volume group."),
		}),
		Handler: h.CreateLVM,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        nodeScope + "/:node_name/disks/lvm/:vg_name",
		Description: "Destroy an LVM volume group and every volume in it. Irreversible.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(cleanupParams(apischema.Properties{
			"vg_name": storageObjectNameParam("Volume group to destroy."),
		})),
		Handler: h.DeleteLVM,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/disks/lvmthin",
		Description: "List a node's LVM-thin pools.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.ListLVMThin,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        nodeScope + "/:node_name/disks/lvmthin",
		Description: "Create an LVM-thin pool on one of a node's unused disks.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"name":        storageObjectNameParam("Name for the new thin pool."),
			"device":      devicePathParam("Block device to build the thin pool on. Everything on it is destroyed."),
			"add_storage": optFlag("Also add a Proxmox storage entry pointing at the new thin pool."),
		}),
		Handler: h.CreateLVMThin,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        nodeScope + "/:node_name/disks/lvmthin/:pool_name",
		Description: "Destroy an LVM-thin pool and every volume in it. Irreversible.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(cleanupParams(apischema.Properties{
			"pool_name": storageObjectNameParam("Thin pool to destroy."),
			// Required, and it always was: the handler answered 400 for a
			// missing one, because a thin pool name only identifies a pool
			// within its volume group.
			"volume-group": storageObjectNameParam("Volume group the thin pool lives in."),
		})),
		Handler: h.DeleteLVMThin,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/disks/directory",
		Description: "List the directory-backed storages a node mounts, with the device and filesystem behind each.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.ListDirectories,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        nodeScope + "/:node_name/disks/directory",
		Description: "Format one of a node's unused disks, mount it under /mnt and optionally add it as a storage.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"name":   storageObjectNameParam("Mount name for the new directory, which becomes /mnt/pve/<name>."),
			"device": devicePathParam("Block device to format. Everything on it is destroyed."),
			"filesystem": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(32),
				Typetext:  "<ext4|xfs>",
				// No Enum, for the reason raidlevel gives above: the filesystem
				// vocabulary is Proxmox's and it versions it.
				Description: "Filesystem to create on the device.",
			},
			"add_storage": optFlag("Also add a Proxmox storage entry pointing at the new directory."),
		}),
		Handler: h.CreateDirectory,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   nodeScope + "/:node_name/disks/directory/:name",
		Description: "Destroy a directory storage: unmount it from /mnt/pve/<name> and remove its mount unit. " +
			"Proxmox does the work in a background task (dirremove).",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(cleanupParams(apischema.Properties{
			// The create's own rule, so whatever POST .../disks/directory made
			// can be removed here.
			"name": storageObjectNameParam("Directory to destroy: its mount name, the part of its path after /mnt/pve/."),
		})),
		Handler: h.DeleteDirectory,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/disks/initgpt",
		Description: "Write a fresh GPT partition table to one of a node's disks, which is what makes an unrecognised disk usable. " +
			"Proxmox refuses a partition, and a disk already in use.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"disk": devicePathParam("Block device to initialize."),
			// Proxmox's rule (pve-storage API2/Disks.pm initgpt); its patterns
			// are anchored.
			"uuid": {
				Type:        apischema.String,
				Optional:    true,
				Pattern:     `^[a-fA-F0-9-]+$`,
				MaxLength:   apischema.Ptr(36),
				Typetext:    "<uuid>",
				Description: "GUID for the new GPT. Omitted, Proxmox has sgdisk make a random one.",
			},
		}),
		Handler: h.InitializeGPT,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPut,
		Path:        nodeScope + "/:node_name/disks/wipe",
		Description: "Wipe a node's disk, destroying every partition and signature on it. Irreversible. Proxmox allows this only for root@pam, so a Nexara API token always gets 403.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			"disk": devicePathParam("Block device to wipe."),
		}),
		Handler: h.WipeDisk,
	})

	// ── Services ──────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/services",
		Description: "List the Proxmox services on a node with each one's running state, unit-state (systemd's " +
			"unit file state: enabled, masked, …, or not-found for a service that is not installed) and active-state.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.ListNodeServices,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/services/:service/:action",
		Description: "Start, stop, restart or reload one of a node's services. restart is Proxmox's hard restart; " +
			"reload reloads the service, or restarts it when it cannot reload, which is what Proxmox's own " +
			"Restart button sends.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters: nodeParams(apischema.Properties{
			// :service becomes a segment of the Proxmox request path, and
			// proxmox.ServiceAction does NOT run validatePathSegment on it the
			// way its siblings do for a pool name. Requiring a leading
			// alphanumeric is what keeps "." and ".." out of that segment —
			// the dot segments a normalising proxy in front of pveproxy would
			// resolve, and since the action follows the service in the path,
			// "." there would make the action the service name and ".." would
			// put the action directly under the node (pveproxy itself takes
			// the segment literally; see proxmox.validatePathSegment) — and
			// the class excludes both separators.
			"service": nodeServiceParam,
			"action": {
				Type: apischema.String,
				// Cloned rather than aliased, for the reason the VM status
				// route's enum gives: Property.Enum is only deep-copied on the
				// StdOption path, so sharing the package-level slice would give
				// every Server's schema the same backing array.
				Enum:        slices.Clone(handlers.NodeServiceActions),
				Typetext:    "<start|stop|restart|reload>",
				Description: "What to do to the service.",
			},
		}),
		Handler: h.ServiceAction,
	})

	// ── Logs ──────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/syslog",
		Description: "Read a node's syslog over a time window. since and until accept a Proxmox wall clock, " +
			"a relative offset such as \"-1h\", or a unix timestamp, and the latter two are rendered against " +
			"the node's own clock. Requires manage:node, as the journal does: Proxmox gates both at Sys.Syslog, " +
			"and the log can hold a secret, such as the error text of a failed notification test.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(syslogParams()),
		Handler:     h.GetNodeSyslog,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/journal",
		Description: "Read a node's systemd journal by line count or cursor. The counterpart to syslog for " +
			"\"just show me the last N lines\"; its since and until go out as unix timestamps, so unlike " +
			"syslog they do not depend on the node's timezone. The filters, structured, identifiers and " +
			"units need Proxmox VE " + proxmox.CapNodeJournalFilters + " on the node, and are refused with a 400 " +
			"on a node known to be older. With structured the answer is an object: first_cursor, " +
			"last_cursor, host, identifiers, units and entries (time_us, identifier, pid, message, " +
			"priority, or reboot); without it, the journal's text lines. Requires manage:node: Proxmox gates " +
			"it at Sys.Syslog, and the journal can hold a secret, such as the error text of a failed " +
			"notification test.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(journalParams()),
		Handler:     h.GetNodeJournal,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/report",
		Description: "Download a node's pvereport support bundle as plain text — the artefact to attach when " +
			"asking for help with a cluster. Requires manage:node rather than view:node, and is audited: " +
			"the bundle discloses storage paths, network layout, the package inventory and every guest's config.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeReport,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/sensors",
		Description: "Read a node's hardware temperatures from its hwmon tree over SSH, since Proxmox exposes " +
			"no sensor API. Answers available=false with a reason rather than failing when the node cannot be read, " +
			"still 200. The answer is the usual items and total plus available, and is cached for 60 seconds.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeSensors,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/memory-modules",
		Description: "Read a node's last memory DIMM inventory: each slot with its module's size, type, speed and part number, " +
			"the installed total, the firmware's maximum and ECC, and the memory the node's kernel reports (node_mem_total; a table listing " +
			"less is incomplete). Never dials the node: reads happen in the background pass " +
			"(NODE_MEMORY_READ_INTERVAL) and on the refresh route. status is never, ok, unavailable or error, with a reason; " +
			"a failed read keeps the last good one.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.GetNodeMemoryModules,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   nodeScope + "/:node_name/memory-modules/refresh",
		Description: "Read a node's memory DIMM layout now with dmidecode over the cluster's SSH credentials (it needs root), " +
			"store it and return it as the GET does. manage:node, and audited, because it opens a root SSH session on the node. " +
			"A failed read still answers 200, with status unavailable or error and a reason. Within a minute of the node's " +
			"last read that dialed it, 429 with Retry-After: each read is a root login, and repeated rejected ones get Nexara banned by fail2ban.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "node"),
		Parameters:  nodeParams(nil),
		Handler:     h.RefreshNodeMemoryModules,
	})

	// ── Firewall ──────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        nodeScope + "/:node_name/firewall/rules",
		Description: "List a node's firewall rules in evaluation order. Requires view:network, not view:node — see the resource note above.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "network"),
		Parameters:  nodeParams(nil),
		Handler:     h.ListNodeFirewallRules,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        nodeScope + "/:node_name/firewall/rules",
		Description: "Add a firewall rule to a node, at the top of its list. Requires manage:network, not manage:node — see the resource note above.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  nodeParams(createNodeFirewallRuleParams()),
		Handler:     h.CreateNodeFirewallRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   nodeScope + "/:node_name/firewall/rules/:pos",
		Description: "Change one of a node's firewall rules. A field left out keeps its current value " +
			"(enable included); a field sent as an empty string is cleared. Requires manage:network, not manage:node — see the resource note above.",
		Group:       "Nodes",
		Permissions: clusterCheck("manage", "network"),
		Parameters:  nodeParams(updateNodeFirewallRuleParams()),
		Handler:     h.UpdateNodeFirewallRule,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        nodeScope + "/:node_name/firewall/rules/:pos",
		Description: "Delete one of a node's firewall rules by position. Requires delete:network, as every firewall delete does, not manage:node — see the resource note above.",
		Group:       "Nodes",
		Permissions: clusterCheck("delete", "network"),
		Parameters: nodeParams(apischema.Properties{
			"pos":    firewallRulePosParam,
			"digest": firewallRuleDigestParam,
		}),
		Handler: h.DeleteNodeFirewallRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   nodeScope + "/:node_name/firewall/log",
		Description: "Read a page of a node's firewall log, with total, the lines it holds. Requires " +
			"view:network, not view:node — see the resource note above.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "network"),
		Parameters: nodeParams(withParams(firewallLogWindowParams(), apischema.Properties{
			"limit": {
				Type:     apischema.Integer,
				Optional: true,
				Default:  500,
				// The floor is 0 rather than 1 because 0 was always reachable:
				// the hand-rolled default was substituted for an absent or EMPTY
				// value only. It does NOT mean "no limit" —
				// proxmox.GetNodeFirewallLog writes the key only when it is
				// positive, so 0 omits it and Proxmox applies its own default.
				// A NEGATIVE limit is a 400 now, deliberately, where it was a
				// 200 that meant nothing: strconv.Atoi passed one through and
				// the same positive-only check dropped it, so it read exactly
				// like 0. So is an EMPTY ?limit=, rather than the default —
				// see the cluster firewall log's limit in registry_firewall.go.
				Minimum: apischema.Ptr(0.0),
				// The ceiling the handler clamped to; see the syslog limit for
				// why a bound is better than a silent substitution.
				Maximum:     apischema.Ptr(5000.0),
				Typetext:    "<integer>",
				Description: "Maximum entries to return. Omitted, 500; 0 leaves Proxmox's own default.",
			},
			"start": {
				Type:     apischema.Integer,
				Optional: true,
				Default:  0,
				Minimum:  apischema.Ptr(0.0),
				// No Maximum, for the reason the syslog start gives.
				Typetext:    "<integer>",
				Description: "Line offset into the log.",
			},
		})),
		Handler: h.GetNodeFirewallLog,
	})
}

// createNodeFirewallRuleParams and updateNodeFirewallRuleParams are the two
// bodies of the node firewall rule routes. They differ in a few ways,
// and each is what the handlers already enforced rather than
// anything introduced here: the create route requires type and action, and
// the update route additionally carries :pos — and the list digest, which
// only a positional write has any use for (firewallRuleDigestParam).
//
// The rule body itself is firewallRuleBody in registry_firewall.go — the
// same twelve fields the cluster, guest and security-group rule routes take,
// declared once so the five rule surfaces cannot drift apart.
func createNodeFirewallRuleParams() apischema.Properties {
	return firewallRuleBody(false)
}

func updateNodeFirewallRuleParams() apischema.Properties {
	p := firewallRuleUpdateBody()
	p["pos"] = firewallRulePosParam
	p["digest"] = firewallRuleDigestParam
	return p
}

// nodeOptionsParams is the body of PUT .../nodes/:node_name/options.
//
// The keys and their bounds are `$confdesc` in pve-manager's PVE/NodeConfig.pm,
// read 2026-10-01: startall-onboot-delay is an integer 0-300, ballooning-target
// an integer 0-100, description a string of at most 64*1024 characters,
// wakeonlan a property string with a required mac and optional bind-interface
// and broadcast-address, location the pve-node-location format. Every one is
// optional there.
//
// No parameter carries a Default, for the reason nodeACMEConfigParams gives and
// one more: the handler reads the two integers with p.OptInt, which a Default
// cannot fool (apischema.Property.Default), so a declared one would only
// document a second copy of Proxmox's own — and 0 is a value here, so a
// "default of 0" on the delay would read as a request to write it.
//
// wakeonlan and location are free of any Format or Pattern on purpose. Both are
// property strings Proxmox owns and versions — bind-interface and
// broadcast-address arrived in 8.1.9, location in 9.1.13 — and validates with
// its own messages, so a pattern here could only restate (and date) a rule the
// cluster in front of the operator applies for itself. The cap is a bound on the
// request, not a restatement of the format; see clusterOptionString. The one
// refusal that is Nexara's own, and not Proxmox's — no line break or other
// control character in either — is the client's, with the others
// (hasLineBreakOrControl in internal/proxmox), and is only described here.
func nodeOptionsParams() apischema.Properties {
	return apischema.Properties{
		"startall-onboot-delay": optCount(300,
			"Seconds the node waits, once booted, before it starts the guests marked to start on boot. "+
				"0 is written like any other value; omitted leaves the stored delay alone. "+
				"Unset, Proxmox waits 0 seconds."),
		"ballooning-target": optCount(100,
			"RAM usage, in percent of the node's memory, that automatic ballooning aims for. "+
				"0 is written like any other value; omitted leaves the stored target alone. "+
				"Unset, Proxmox aims for 80. Needs pve-manager 8.3.6 or later."),
		"wakeonlan": optString(256, "[mac=]<MAC>[,bind-interface=<iface>][,broadcast-address=<IPv4>]",
			"Wake-on-LAN settings, as a Proxmox property string. mac is the MAC address this node is woken "+
				"by, and is required — it is the default key, so a bare MAC is enough. bind-interface and "+
				"broadcast-address (both need pve-manager 8.1.9) are what this node uses when it SENDS a wake "+
				"packet to another node: Proxmox reads mac from the node being woken and those two from the "+
				"node that sends, so setting them on a node also means entering that node's own MAC. "+
				"Proxmox validates it. No line breaks or other control characters. Empty or omitted leaves "+
				"it alone; naming it in delete removes it."),
		"location": optString(512, "latitude=<number>,longitude=<number>[,name=<name>]",
			"The node's location, as a Proxmox property string: latitude, longitude and an optional name "+
				"of up to 128 characters. Needs pve-manager 9.1.13 or later. Proxmox validates it. No line "+
				"breaks or other control characters. Empty or omitted leaves it alone; naming it in delete "+
				"removes it."),
		"description": optString(65536, "<string>",
			"Free-text notes, as Proxmox's node Notes panel shows them; line breaks are kept. Up to 65536 "+
				"characters, but Proxmox refuses a request body over 64 KiB (512 KiB from Proxmox VE 8.4) "+
				"counted after encoding, where a line break or a non-ASCII character takes several bytes, "+
				"and that is answered 413. Empty or omitted leaves the notes alone; naming description in "+
				"delete removes them. Read back through .../notes, which needs manage:node."),
		"delete": {
			Type:     apischema.Array,
			Optional: true,
			// A bound on the list, not a restatement of what may be in it:
			// proxmox.SetNodeOptions owns the membership rule
			// (deletableNodeOptionKeys), the refusal of an ACME key and the
			// refusal of a key that is being SET in the same request — a
			// cross-field rule apischema cannot state, and one that matters
			// because PVE applies `delete` after the assignments and would
			// silently drop the value. No Enum for the same reason as
			// nodeACMEConfigParams' delete: the client is the choke point.
			MaxLength: apischema.Ptr(16),
			Items: &apischema.Property{
				Type:      apischema.String,
				MaxLength: apischema.Ptr(32),
				Typetext:  "<key>",
			},
			Typetext: "<key>[,<key>…]",
			Description: "Settings to clear. Only startall-onboot-delay, ballooning-target, wakeonlan, " +
				"location and description may be named; anything else is refused, because PVE applies " +
				"delete to the WHOLE node config and the ACME settings live in the same file — clear " +
				"those through .../acme-config.",
		},
		"digest": optString(128, "<token>",
			"The save token a read of this node's config returned as `digest`, sent back unchanged. It is "+
				"opaque, and not Proxmox's own digest of the file, which Nexara never returns and which would "+
				"let a caller test guesses at the file's content, notes included. Sending it makes the write "+
				"a compare-and-swap, answered 409 if the config changed since the token was read or the "+
				"token is not one a read returned; omitting it overwrites unconditionally."),
	}
}
