package api

import (
	"slices"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The shared declaration vocabulary — clusterScope, clusterCheck,
// clusterParams, withParams, optString and optCount — lives in
// registry_vms.go, where the first migrated domain defined it. It is
// reused here rather than copied.

// cephScope is the path prefix every Ceph route hangs off.
const cephScope = clusterScope + "/ceph"

// osdParams is the two path parameters every per-OSD route carries.
//
// :cluster_id is FIRST, which namesACluster (permissions.go) requires of
// a cluster-scoped Check: clusterIDFromParam resolves the gate's cluster
// out of the first placeholder, so a path that led with :osd_id would
// authorize the wrong object.
//
// osd_id is Ceph's own numeric OSD id, declared as an integer rather than
// a string so the schema rejects "osd.3" and "-1" before the handler
// reaches strconv — which is exactly what the hand-rolled osdIDFromParam
// used to do, minus the 400 it had to write itself.
func osdParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"osd_id": {
			Type:    apischema.Integer,
			Minimum: apischema.Ptr(0.0),
			// Ceph stores an OSD id as a 32-bit signed int, so nothing
			// above this can name a real OSD. The bound is here so that a
			// value the handler would narrow to `int` cannot arrive
			// arbitrarily large.
			Maximum:     apischema.Ptr(2147483647.0),
			Typetext:    "<integer>",
			Description: "Ceph OSD id, the number in \"osd.3\".",
		},
	}, extra)
}

// cephSafetyDescription is the stop and restart routes' text. The question goes to
// the OSD's host, as Proxmox's console does before a stop.
func cephSafetyDescription(verb string) string {
	return verb + " an OSD's daemon on its own host. For an OSD that is up, Ceph is asked first " +
		"(GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a \"not safe\" answer is refused with 409 " +
		"ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, " +
		"and override_ceph_safety=true proceeds anyway. A down OSD is not asked."
}

// cephPoolNameParam is a Ceph pool name as a PATH parameter.
//
// The rule is the catalogue's ceph-pool-name, shared with the create body
// below: PVE's own `^[^:/\s]+$`, minus a name made only of dots and minus
// the backslash. It is deliberately wide — "rbd+meta", "pool!1", ".mgr"
// and "-pool" are all pool names Ceph and PVE accept, and a pool this API
// cannot name is a pool this API cannot delete.
//
// The two exclusions are both about keeping create and delete in
// agreement, and the catalogue entry gives the full reasoning. In short:
// DeleteCephPool's validatePathSegment refuses "." and ".." — behind a
// normalising proxy ".." pops the pool collection and lands DELETE on
// /nodes/{node}/ceph, though pveproxy itself would take it as the pool's
// name — and a backslash passes CreateCephPool (the name travels in the form
// body, unchecked) but is refused by DeleteCephPool's validatePathSegment,
// so admitting either would let this API mint a pool it could never remove.
//
// proxmox.DeleteCephPool also runs validatePathSegment on the value and
// then url.PathEscape. Note that PathEscape does NOT escape everything
// this rule admits — "$", "&", "+", "=", "@" and "~" pass through
// unchanged. They are harmless because they are legal in a path segment,
// not because they are encoded; the characters that would matter, "/" and
// "\", are excluded by the rule itself. The rule here is the same refusal
// validatePathSegment makes, but earlier, and with a message that names
// the parameter.
//
// The length cap is NOT the create body's 128, and that is what keeps the two
// in agreement rather than a departure from it. This value is validated as it
// ARRIVES — Fiber hands over the raw, still percent-encoded segment, and
// DeletePool decodes only after the schema has run — while the create body's
// name is the literal JSON string. Percent-encoding spends three characters
// per byte, and a rune is at most four bytes, so a 128-rune name the create
// route accepts can reach this route as 128 × 12 = 1536 characters. Capping
// it at 128 made a pool of 50 "#"s, or of 15 CJK characters, one Nexara could
// create and not delete.
var cephPoolNameParam = apischema.Property{
	Type:      apischema.String,
	Pattern:   apischema.Rule("ceph-pool-name"),
	MaxLength: apischema.Ptr(cephPoolNameMaxRunes * maxPercentEncodedRuneLen),
	Typetext:  "<pool>",
	// Percent-encode a name that is not path-safe. The handler decodes the
	// raw path segment, so a name containing "%", "#", "?" or a space must
	// arrive encoded: a raw "100%" is a 400, and "100%25" addresses the pool
	// named "100%". The IP-set entry parameter says the same for the same
	// reason.
	Description: "Ceph pool name, percent-encoded where the name is not path-safe. The length limit " +
		"applies to the encoded segment; a pool is created with a name of at most " +
		strconv.Itoa(cephPoolNameMaxRunes) + " characters.",
}

// cephPoolNameMaxRunes is the longest pool name the create route accepts, in
// runes — the unit apischema's MaxLength counts.
const cephPoolNameMaxRunes = 128

// maxPercentEncodedRuneLen is how long one rune can become once percent-
// encoded: four UTF-8 bytes, each written as "%XX".
const maxPercentEncodedRuneLen = 12

// registerCephEndpoints declares the 20 Ceph routes served by CephHandler.
//
// All 20 declare a plain Check, and none is Deferred or Advisory. Two of
// them are worth saying out loud, because the hand-placed check they
// replace did not live in the handler the route names: the five OSD
// lifecycle routes funnel through osdMembershipAction and osdDaemonAction
// (handlers/ceph_osd.go), which each performed ONE requireClusterPerm on
// the handler's behalf. Both took the action as an argument, so the
// question was whether the permission they checked varied with it — it
// did not: every one of the five is manage:ceph regardless, so the check
// is statically known and hoists into middleware like the rest. A helper
// that picked its action or resource off its argument would have had to
// stay Deferred.
//
// No route here filters a listing through accessibleClusters, so none is
// Advisory: every one gates on the cluster in its path.
func registerCephEndpoints(reg *Registry, h *handlers.CephHandler) {
	// ── Live Proxmox reads ────────────────────────────────────────────
	for _, r := range []struct {
		suffix      string
		description string
		handler     Handler
	}{
		{"/status", "Read the cluster's live Ceph health, PG count and PG states with their counts, " +
			"OSD and monitor counters. pgmap.pgs_by_state lists each PG state with its count (state_name, count), in Ceph's own state " +
			"strings and order; every PG is clean when every state holds both active and clean. A check Ceph has " +
			"muted carries muted true and comes after the live ones; Ceph leaves it out of health.status, and the " +
			"dashboard's health issues leave it out too. From pve-manager 9.2.12 each check also carries blocks_restart, " +
			"per daemon type (osd, mon, mgr, mds) whether it refuses that type's restart. health.mutes lists " +
			"Ceph's mutes (code, summary, ttl when the mute ends, sticky). pgmap adds, while Ceph reports them, " +
			"degraded_objects, misplaced_objects and unfound_objects with their _total, " +
			"recovering_bytes_per_sec and recovering_objects_per_sec. osdmap full and nearfull are also set by " +
			"an unmuted OSD_FULL or OSD_NEARFULL check, since current Ceph reports fullness only that way. Read " +
			"from Proxmox's node-free /cluster/ceph/status.", h.GetStatus},
		{"/osds", "List the cluster's OSDs, flattened out of the CRUSH tree with each one's host. Each carries id, " +
			"name, host, status, up, in and crush_weight and, when Proxmox reports them, device_class, osdtype " +
			"(bluestore or filestore), blfsdev, dbdev, waldev, reweight, pgs, total_space and bytes_used (bytes), " +
			"percent_used (0-100), apply_latency_ms, commit_latency_ms, ceph_version, ceph_version_short and " +
			"host_version (the Ceph version installed on the OSD's host).", h.ListOSDs},
		{"/pools", "List the cluster's Ceph pools with their size and min_size, PG count (pg_num), type, CRUSH rule, " +
			"autoscaler mode (pg_autoscale_mode) and targets, and the applications Ceph has enabled on each. The rule comes as " +
			"crush_rule (its id) and crush_rule_name, and type is replicated, erasure or unknown. When Proxmox " +
			"reports them, pg_num_min, pg_num_final (the autoscaler's optimal count), target_size (bytes), " +
			"target_size_ratio and application_metadata (Ceph's applications, {\"rbd\": {}}) are included.", h.ListPools},
		{"/monitors", "List the cluster's Ceph monitors, each with name, host, addr, rank, quorum, ceph_version and " +
			"ceph_version_short. state is running (in the quorum), stopped (its unit enabled but out of the quorum) " +
			"or unknown; service says whether its systemd unit is enabled and direxists whether its data " +
			"directory exists on the host.", h.ListMonitors},
		{"/fs", "List the cluster's CephFS filesystems and the pools backing them: name, metadata_pool and " +
			"data_pool (the first) and, from Proxmox VE 9.2, metadata_pool_id, data_pools (every data pool) and " +
			"data_pool_ids.", h.ListFS},
		{"/rules", "List the cluster's CRUSH rules.", h.ListCrushRules},
		{"/pool-defaults", "Read the cluster's default pool size and min_size (osd_pool_default_size and " +
			"osd_pool_default_min_size), null where none is set, as Proxmox's pool Create window does. The token " +
			"needs Sys.Audit on /; Proxmox VE 8.0 has no such read.", h.GetPoolDefaults},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        cephScope + r.suffix,
			Description: r.description,
			Group:       "Ceph",
			Permissions: clusterCheck("view", "ceph"),
			Parameters:  clusterParams(nil),
			Handler:     r.handler,
		})
	}

	// ── Pools ─────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   cephScope + "/pools",
		Description: "Create a Ceph pool. Proxmox does the work in a background task, so the answer is 202 " +
			"with the task's UPID rather than the finished pool.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters:  clusterParams(createCephPoolParams()),
		Handler:     h.CreatePool,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   cephScope + "/pools/:pool_name",
		Description: "Destroy a Ceph pool and everything stored in it. Irreversible. Proxmox does the work in a " +
			"background task, which fails while a storage that uses the pool holds disks. The response is 202 with " +
			"the task upid.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters: clusterParams(apischema.Properties{
			"pool_name": cephPoolNameParam,
			"remove_storages": optTristateBool("Also remove the storages Proxmox manages for this pool, as " +
				"Proxmox's own Destroy always does; an external one (with monitor hosts) is kept. The token " +
				"needs Datastore.Allocate on /storage."),
		}),
		Handler: h.DeletePool,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   cephScope + "/pools/:pool_name",
		Description: "Change a Ceph pool's settings, only the keys sent. Proxmox sets size first and skips a value " +
			"the pool already has, and an erasure-coded pool takes no size or CRUSH rule. Proxmox does the work in " +
			"a background task (cephsetpool), so the answer is 202 with the task's UPID.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters: clusterParams(withParams(apischema.Properties{"pool_name": cephPoolNameParam},
			updateCephPoolParams())),
		Handler: h.UpdatePool,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/pools/:pool_name/status",
		Description: "Read one pool's settings as Proxmox's pool Edit window loads them: size, min_size, pg_num, " +
			"pg_num_min, pgp_num, the CRUSH rule by name (crush_rule_name), the autoscaler mode (pg_autoscale_mode) and the two targets " +
			"(target_size in bytes and target_size_ratio), the last three when set.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters:  clusterParams(apischema.Properties{"pool_name": cephPoolNameParam}),
		Handler:     h.GetPoolStatus,
	})

	// ── OSDs ──────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/osds/:osd_id/preflight",
		Description: "Assess what a lifecycle action would cost this OSD's cluster in redundancy, weighing what " +
			"would still serve data against the pools' size and min_size. " +
			"The redundancy verdict is advisory and never refuses an action, and a failure to read the pools' " +
			"configuration does not block it: the gap is flagged instead. For stop and restart the answer " +
			"also carries ceph_safety: Ceph's own cmd-safety verdict on stopping an OSD that is up, which the " +
			"stop and restart endpoints ask themselves and refuse on until override_ceph_safety is sent. It is " +
			"asked of the OSD's host (the token needs Sys.Audit on /) and has asked, safe, status and error; " +
			"asked is false for an OSD that is already down.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters: osdParams(apischema.Properties{
			"action": {
				Type: apischema.String,
				// Cloned rather than aliased, for the reason the VM status
				// route's enum gives: Property.Enum is only deep-copied on
				// the StdOption path, so sharing the package-level slice
				// would give every Server's schema the same backing array.
				Enum:     slices.Clone(handlers.CephOSDActions),
				Optional: true,
				// The default the handler has always applied to a missing
				// ?action=, stated here so the docs answer "what happens
				// if I leave this out".
				Default:     "out",
				Typetext:    "<in|out|start|stop|restart>",
				Description: "Action to assess. Defaults to out, the one operators reach for first.",
			},
		}),
		Handler: h.GetOSDPreflight,
	})
	for _, r := range []struct {
		suffix      string
		description string
		handler     Handler
	}{
		{"/in", "Mark an OSD in, returning it to the CRUSH map. Applied immediately; no task is spawned.", h.SetOSDIn},
		{"/out", "Mark an OSD out, draining its data onto the rest of the cluster. Applied immediately; no task is spawned.", h.SetOSDOut},
		{"/start", "Start an OSD's daemon on its own host.", h.StartOSD},
		{"/stop", cephSafetyDescription("Stop"), h.StopOSD},
		{"/restart", cephSafetyDescription("Restart"), h.RestartOSD},
	} {
		var extra apischema.Properties
		if r.suffix == "/stop" || r.suffix == "/restart" {
			extra = apischema.Properties{"override_ceph_safety": {
				Type:     apischema.Boolean,
				Optional: true,
				Typetext: "<boolean>",
				Description: "Proceed although Ceph says it is not safe, or could not be asked. " +
					"Recorded in the audit entry with Ceph's verdict.",
			}}
		}
		reg.Register(Endpoint{
			Method:      fiber.MethodPost,
			Path:        cephScope + "/osds/:osd_id" + r.suffix,
			Description: r.description,
			Group:       "Ceph",
			Permissions: clusterCheck("manage", "ceph"),
			Parameters:  osdParams(extra),
			Handler:     r.handler,
		})
	}

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/osds/:osd_id/metadata",
		Description: "Read one OSD's details from its own host, as Proxmox's OSD details window does: the osd " +
			"(hostname, id, mem_usage, osd_data, osd_objectstore, version, the four addresses, and pid while the unit " +
			"runs and encrypted on newer Proxmox) and its devices (block, db, wal).",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters:  osdParams(nil),
		Handler:     h.GetOSDMetadata,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/osds/:osd_id/lv-info",
		Description: "Read the logical volume behind one of an OSD's devices from its own host: creation_time, " +
			"lv_name, lv_path, lv_size, lv_uuid and vg_name. type defaults to block on Proxmox.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters: osdParams(apischema.Properties{"type": {
			Type:        apischema.String,
			Enum:        slices.Clone(handlers.CephOSDDeviceTypes),
			Optional:    true,
			Typetext:    "<block|db|wal>",
			Description: "The OSD device.",
		}}),
		Handler: h.GetOSDLVInfo,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   cephScope + "/osds/:osd_id/scrub",
		Description: "Ask Ceph to scrub one OSD, a deep scrub with deep. Sent to the OSD's own host. Proxmox runs a " +
			"monitor command and answers at once, so no task is spawned; the scrub itself runs in the background and " +
			"can slow the cluster while it does.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters: osdParams(apischema.Properties{"deep": {
			Type:        apischema.Boolean,
			Optional:    true,
			Typetext:    "<boolean>",
			Description: "Deep scrub instead of a normal one.",
		}}),
		Handler: h.ScrubOSD,
	})

	registerCephServiceEndpoints(reg, h)
	registerCephMetadataEndpoints(reg, h)

	// ── Collected metrics ─────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        cephScope + "/metrics",
		Description: "Read the collected Ceph cluster metrics over a window, downsampled to a fixed bucket width.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters: clusterParams(apischema.Properties{
			"timeframe": {
				Type:     apischema.String,
				Enum:     slices.Clone(handlers.CephMetricsTimeframes),
				Optional: true,
				Default:  handlers.CephMetricsDefaultTimeframe,
				Typetext: "<1h|6h|24h|7d>",
				Description: "History window. Each one carries its own bucket width, chosen so the response " +
					"stays a couple of hundred points however long the window is.",
			},
		}),
		Handler: h.GetHistorical,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/osds/metrics",
		Description: "Read the latest sample the collector stored for each of the cluster's OSDs: its name, host, " +
			"up and in state and CRUSH weight, as osd_id, osd_name, host, status_up, status_in and crush_weight, " +
			"with its time.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetOSDMetrics,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/pools/metrics",
		Description: "Read the latest sample the collector stored for each of the cluster's pools: size, min_size, " +
			"PG count, bytes used and percent_used (a fraction of 1), as pool_id, pool_name, size, min_size, " +
			"pg_num, bytes_used and percent_used, with its time. read_ops_sec, write_ops_sec, read_bytes_sec and " +
			"write_bytes_sec are always 0: Proxmox reports no per-pool client I/O.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetPoolMetrics,
	})

	registerCephHealthEndpoints(reg, h)
	registerCephBulkEndpoints(reg, h)
	registerCephConfigEndpoints(reg, h)
	registerCephFSEndpoints(reg, h)
}

// createCephPoolParams is the body of POST /clusters/:cluster_id/ceph/pools.
//
// Three parameters are required, matching what the handler and the client
// have always enforced: name, size and pg_num. The bounds are Proxmox's
// (pve-manager PVE/API2/Ceph/Pool.pm): size 1-7, pg_num 1-32768. The rest are
// optional, and the client sends one only when it is set; min_size and the
// strings keep their old meaning, where 0 or "" is the same as absent.
//
// crush_rule_name is Nexara's own wire name and is NOT PVE's, which is
// crush_rule; the client translates, and the comment on that translation
// explains why sending PVE's own spelling was the bug. Renaming it here
// to "align" would break every existing caller for no gain.
func createCephPoolParams() apischema.Properties {
	update := updateCephPoolParams()
	return apischema.Properties{
		"name": {
			Type: apischema.String,
			// Same rule as the path parameter, and from the same catalogue
			// entry so that it stays the same one: a pool created here has
			// to stay deletable through cephPoolNameParam, and a create
			// rule looser than the delete rule would produce a pool this
			// API could not remove.
			Pattern:     apischema.Rule("ceph-pool-name"),
			MaxLength:   apischema.Ptr(cephPoolNameMaxRunes),
			Typetext:    "<pool>",
			Description: "Name for the new pool.",
		},
		"size": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(7.0),
			Typetext:    "<integer>",
			Description: "Replica count. Ceph keeps this many copies of every object.",
		},
		"pg_num": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(32768.0),
			Typetext:    "<integer>",
			Description: "Placement group count for the pool.",
		},

		"min_size": optCount(7,
			"Minimum replicas that must be available for I/O to continue. Omitted or 0 leaves Proxmox's 2."),
		"application": optString(64, "<rbd|cephfs|rgw>",
			"Application tag for the pool. Omitted lets Proxmox choose, which is rbd for a Proxmox storage pool."),
		"crush_rule_name": optString(128, "<rule>",
			"CRUSH rule to place the pool's data with. Omitted uses the cluster's default rule."),
		"pg_autoscale_mode": optString(16, "<on|off|warn>",
			"PG autoscaler mode for the pool. Omitted leaves Proxmox's warn; Proxmox's own dialog sends on."),
		"add_storages": optTristateBool("Also add the pool as an RBD storage of the same name, for disk images " +
			"and container volumes, as Proxmox's Add as Storage does. The name must then be a storage ID, and " +
			"the token needs Datastore.Allocate on /storage."),
		"pg_num_min":        update["pg_num_min"],
		"target_size":       update["target_size"],
		"target_size_ratio": update["target_size_ratio"],
		"erasure-coding": optString(256, "k=<integer>,m=<integer>[,failure-domain=<domain>][,device-class=<class>][,profile=<profile>]",
			"Make an erasure-coded pool for RBD: Proxmox creates <name>-data (erasure) and <name>-metadata "+
				"(replicated). pg_num applies to the data pool and the metadata pool gets 32 PGs; size, min_size and "+
				"the CRUSH rule apply to the metadata pool. k is at least 2 "+
				"and m at least 1; failure-domain defaults to host; a profile names an existing erasure code "+
				"profile, and without one Proxmox creates it. add_storages then defaults on."),
	}
}

// updateCephPoolParams is the body of PUT /clusters/:cluster_id/ceph/pools/:pool_name:
// Proxmox's setpool keys (pve-manager PVE/API2/Ceph/Pool.pm), within its bounds,
// each optional and sent only when supplied. crush_rule_name is Nexara's name
// for Proxmox's crush_rule, as on create.
func updateCephPoolParams() apischema.Properties {
	return apischema.Properties{
		"size":     cephPoolCount(7, "Replica count."),
		"min_size": cephPoolCount(7, "Minimum replicas for I/O to continue. Ceph refuses one above the size."),
		"pg_num":   cephPoolCount(32768, "Placement group count. With the autoscaler on, it may change it again."),
		"pg_num_min": {
			Type:        apischema.Integer,
			Optional:    true,
			Maximum:     apischema.Ptr(32768.0),
			Typetext:    "<integer>",
			Description: "Minimum placement group count the autoscaler may choose.",
		},
		"pg_autoscale_mode": {
			Type:        apischema.String,
			Optional:    true,
			Enum:        []string{"on", "off", "warn"},
			Typetext:    "<on|off|warn>",
			Description: "PG autoscaler mode.",
		},
		"crush_rule_name": optString(128, "<rule>", "CRUSH rule by name, sent to Proxmox as crush_rule."),
		"application": {
			Type:        apischema.String,
			Optional:    true,
			Enum:        []string{"rbd", "cephfs", "rgw"},
			Typetext:    "<rbd|cephfs|rgw>",
			Description: "Enable this application on the pool.",
		},
		"target_size": {
			Type:     apischema.String,
			Optional: true,
			// Proxmox's own pattern; it converts the size to bytes (parse_size).
			Pattern:     `^(\d+(\.\d+)?)([KMGT])?$`,
			Typetext:    "<size>[K|M|G|T]",
			Description: "Estimated target size for the PG autoscaler, in bytes or with a unit. 0 clears it.",
		},
		"target_size_ratio": {
			Type:        apischema.Number,
			Optional:    true,
			Typetext:    "<number>",
			Description: "Estimated target ratio for the PG autoscaler; it takes precedence over target_size. 0 clears it.",
		},
	}
}

// cephPoolCount is an optional pool count from 1 to max, Proxmox's bounds.
func cephPoolCount(maxValue float64, description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Integer,
		Optional:    true,
		Minimum:     apischema.Ptr(1.0),
		Maximum:     apischema.Ptr(maxValue),
		Typetext:    "<integer>",
		Description: description,
	}
}
