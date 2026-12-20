package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The shared declaration vocabulary — clusterScope, clusterCheck,
// clusterParams, withParams, cloneParams, optFlag, optString, optCount,
// diskKeyParam, requiredNode, requiredStorage, snapshotNameParam and the
// emptyOr* patterns — lives in registry_vms.go, where the first migrated
// domain defined it. It is reused here rather than copied: a second
// definition of "what a node name looks like" is the drift this registry
// exists to remove.

// containerScope is the path prefix every container route hangs off.
const containerScope = clusterScope + "/containers"

// ctParams is the two path parameters every per-container route carries.
//
// :cluster_id is FIRST, and that is load-bearing rather than cosmetic:
// namesACluster (permissions.go) refuses a cluster-scoped Check on a path
// whose first placeholder is not the cluster, because clusterIDFromParam
// would otherwise resolve the wrong object. Every route below was checked
// against the real paths in router.go rather than assumed.
//
// ct_id is Nexara's own row id for the guest, not the Proxmox VMID — the
// collector deletes and re-inserts guest rows, so the two are different
// identifiers.
func ctParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"ct_id":      apischema.StdOption("ct-id"),
	}, extra)
}

// registerContainerEndpoints declares the 18 LXC routes served by
// ContainerHandler.
//
// Every one of them is the uniform shape the legacy handlers had — resolve
// the cluster from the path, then one static requireClusterPerm — so all
// 18 declare a plain Check and the hand-placed call is gone from the
// handler body. None is Deferred, and that is a finding rather than an
// omission: the VM domain needed two Deferred routes because
// convert-to-template and clone-to-template reach BOTH guest kinds through
// a /vms/ path and pick the client method off the loaded row's Type. The
// converse cannot happen here. Every route below loads its guest through
// queries.GetContainer, whose SQL is `WHERE id = $1 AND type = 'lxc'`, so
// a qemu guest's uuid on a /containers/ path is a 404 and no container
// route can ever act on a VM. The permission is therefore knowable before
// the lookup, which is what makes a middleware gate correct.
//
// None is Advisory either: none of these filters a listing through
// accessibleClusters instead of gating it — ListByCluster is gated on the
// cluster in the path like the rest.
func registerContainerEndpoints(reg *Registry, h *handlers.ContainerHandler) {
	registerContainerSnapshotConfigEndpoints(reg, h)
	registerCTPendingEndpoints(reg, h)
	// ── Containers ────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        containerScope,
		Description: "List every LXC container Nexara has collected for this cluster.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListByCluster,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   containerScope,
		Description: "Create an LXC container on a named node from an OS template. An extra bwlimit, the limit " +
			"Proxmox extracts the template under, of 0 or above the lowest restore limit configured on the " +
			"cluster also needs manage:storage.",
		Group:       "Containers",
		Permissions: clusterCheck("manage", "container"),
		Parameters:  clusterParams(createCTParams()),
		Handler:     h.CreateContainer,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        containerScope + "/:ct_id",
		Description: "Get one container's collected inventory row, with uid and rtime as a VM has them.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.GetContainer,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   containerScope + "/:ct_id",
		Description: "Destroy a container and its volumes. Irreversible. The audit row records the flags and lists " +
			"in volumes the storage volumes its configuration held that it owned (volumes_unknown is true when the " +
			"configuration could not be read).",
		Group:       "Containers",
		Permissions: clusterCheck("delete", "container"),
		Parameters:  ctParams(destroyFlagParams()),
		Handler:     h.DestroyContainer,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        containerScope + "/:ct_id/status",
		Description: "Change a container's power state. An option sent with an action it does not apply to answers 400.",
		Group:       "Containers",
		Permissions: clusterCheck("execute", "container"),
		Parameters: ctParams(apischema.Properties{
			"action": {
				Type: apischema.String,
				// Cloned rather than aliased, for the reason the VM status
				// route's enum gives: Property.Enum is only deep-copied on
				// the StdOption path, so sharing the package-level slice
				// would give every Server's schema the same backing array.
				Enum:     slices.Clone(handlers.ContainerStatusActions),
				Typetext: "<start|stop|shutdown|reboot|suspend|resume>",
				Description: "Power action to dispatch. There is no reset: LXC has no equivalent of a " +
					"hardware reset button, so the VM route's seventh action is absent here.",
			},
			// pve-container's options, as the VM route's: each for the actions
			// handlers' ctPowerOptionActions names; given with another, refused.
			"overrule_shutdown": optTristateBool("Stop only: abort the container's running shutdown tasks " +
				"first. Needs Proxmox VE " + proxmox.CapNodeStopOverruleShutdown + " or newer on the container's " +
				"node; 400 otherwise. Proxmox refuses it for an HA-managed container."),
			"force_stop": optTristateBool("Shutdown only: stop the container if it has not shut down when " +
				"the timeout ends."),
			"timeout": {
				Type:     apischema.Integer,
				Optional: true,
				Minimum:  apischema.Ptr(0.0),
				Typetext: "<integer> (seconds)",
				Description: "Shutdown and reboot only: how long Proxmox waits for the container to shut " +
					"down. Without it Proxmox's shutdown waits 60 seconds.",
			},
			"debug": optTristateBool("Start only: true prints LXC's debug log into the start task's log, " +
				"false keeps it out even where the container's configuration turns it on. true needs " +
				"manage:container as well, as that log may show the container's environment. An HA-managed " +
				"container ignores it."),
		}),
		Handler: h.PerformAction,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   containerScope + "/:ct_id/clone",
		Description: "Clone a container, full or linked. A bwlimit of 0, or one above the lowest clone limit " +
			"configured on the cluster, also needs manage:storage.",
		Group:       "Containers",
		Permissions: clusterCheck("manage", "container"),
		Parameters:  ctParams(withParams(cloneParams(), apischema.Properties{"snapname": cloneSnapshotParam()})),
		Handler:     h.CloneContainer,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        containerScope + "/:ct_id/convert-to-template",
		Description: "Convert a stopped container into a template. Irreversible in Proxmox.",
		Group:       "Containers",
		Permissions: clusterCheck("manage", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.ConvertToTemplate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   containerScope + "/:ct_id/clone-to-template",
		Description: "Clone a container and convert the clone into a template once it settles. A bwlimit of 0, " +
			"or one above the lowest clone limit configured on the cluster, also needs manage:storage.",
		Group:       "Containers",
		Permissions: clusterCheck("manage", "container"),
		Parameters:  ctParams(withParams(cloneParams(), apischema.Properties{"snapname": cloneSnapshotParam()})),
		Handler:     h.CloneToTemplate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   containerScope + "/:ct_id/migrate",
		Description: "Migrate a container to another node in the same cluster. A bwlimit of 0, or one above the " +
			"lowest migration limit the cluster configures (on the datacenter or a storage), also needs manage:cluster.",
		Group:       "Containers",
		Permissions: clusterCheck("execute", "container"),
		Parameters: ctParams(apischema.Properties{
			"target": requiredNode("Node to migrate onto."),
			"online": optFlag("Restart migration: Proxmox shuts the container down, moves it and starts it on " +
				"the target. A running container needs it; LXC has no live migration."),
			"bwlimit": migrateBWLimitParam(),
			"target_storage": {
				Type:      apischema.String,
				Optional:  true,
				Pattern:   emptyOrStorageID,
				MaxLength: apischema.Ptr(100),
				Typetext:  "<storage>",
				Description: "Storage on the target node for the container's volumes on local storage; empty or " +
					"omitted keeps each on a storage of the same name. An HA-managed container's migration drops it.",
			},
			"timeout": {
				Type:     apischema.Integer,
				Optional: true,
				Minimum:  apischema.Ptr(0.0),
				Typetext: "<integer> (seconds)",
				Description: "Restart migration: how long Proxmox waits for the running container to shut down. " +
					"Without it Proxmox waits 180 seconds. An HA-managed container's migration drops it.",
			},
			"skip_config_check": optFlag("Skip Proxmox's check that the target node can parse the container's " +
				"config; an outdated target may then drop settings it cannot parse. Needs Proxmox VE " +
				proxmox.CapNodeMigrateSkipConfigCheck + " or later on the source node; 400 otherwise. The one " +
				"option an HA-managed container's migration passes on."),
		}),
		Handler: h.MigrateContainer,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   containerScope + "/:ct_id/migrate",
		Description: "Read what a migration of the container would meet, from Proxmox's migration " +
			"preconditions: whether it runs and why each node Proxmox refuses is refused. Answers running and " +
			"not_allowed_nodes, per node blocking_ha_resources and guest_identity_unsupported. Proxmox VE 9.0 " +
			"or later: an older node has no such route, and this answers 502 with Proxmox's message.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.GetCTMigratePreconditions,
	})

	// ── Configuration ─────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   containerScope + "/:ct_id/config",
		Description: "Read a container's live Proxmox configuration. Its env (an OCI application container's " +
			"environment) reads as ********** without manage:container, as Proxmox withholds it without " +
			"VM.Config.Options, and so do its raw lxc.environment and lxc.environment.hooks lines. Without it, and with " +
			"an env set, the digest, which a guess at the env could be tested against, is left out.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.GetContainerConfig,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   containerScope + "/:ct_id/config",
		Description: "Write Proxmox configuration keys on a container. A rootfs or mpN naming a volume the " +
			"container does not have (another guest's) is refused with 400, and 502 answers when its " +
			"configuration cannot be read first. A digest in fields that the configuration no longer has answers 409 " +
			"and writes nothing.",
		Group:       "Containers",
		Permissions: clusterCheck("manage", "container"),
		Parameters: ctParams(apischema.Properties{
			"fields": {
				Type:        apischema.Object,
				Typetext:    "<object>",
				Description: "Proxmox config keys to set, as a flat object of string values.",
			},
		}),
		Handler: h.SetContainerConfig,
	})

	// ── Snapshots ─────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   containerScope + "/:ct_id/snapshot-capability",
		Description: "Report whether this container's volumes support snapshots (supported), and which ones block it " +
			"if not (blocking_volumes).",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.GetSnapshotCapability,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   containerScope + "/:ct_id/feature",
		Description: "Ask Proxmox whether the container has a feature, in its current state or a snapshot, as " +
			"its Clone window does: has_feature, and for clone and copy nodes, those that keep its identity " +
			"(pve-container 6.1.25 or later on its node; absent otherwise and for snapshot).",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(guestFeatureParams()),
		Handler:     h.GetFeature,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        containerScope + "/:ct_id/snapshots",
		Description: "List a container's snapshots, excluding the synthetic \"current\" row.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.ListSnapshots,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        containerScope + "/:ct_id/snapshots",
		Description: "Take a snapshot of a container.",
		Group:       "Containers",
		Permissions: clusterCheck("execute", "container"),
		Parameters: ctParams(apischema.Properties{
			// The 40 is Proxmox's cap on a snapshot name, not pve-configid's
			// — see handlers.SnapshotMaxNameLen for the upstream citation,
			// and the same declaration in registry_vms.go for why MaxLength
			// states it here rather than leaving it to the handler.
			//
			// The reserved names differ from the VM route's on purpose:
			// Proxmox reserves "vzdump" for containers and "pending" for
			// VMs, and neither reserves the other's. proxmox.SnapshotGuestKind
			// documents why.
			"snap_name": {
				Type:        apischema.String,
				Format:      "pve-configid",
				MaxLength:   apischema.Ptr(handlers.SnapshotMaxNameLen),
				Typetext:    "<name>",
				Description: `Snapshot name: 2-40 characters, starting with a letter. "current" and "vzdump" are reserved by Proxmox.`,
			},
			"description": {
				Type:        apischema.String,
				Optional:    true,
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "<string>",
				Description: "Free-text note stored with the snapshot.",
			},
			// No vmstate, deliberately. The VM route takes one because
			// QEMU can save the guest's RAM into the snapshot; LXC has no
			// equivalent and Proxmox's CT snapshot endpoint takes no such
			// parameter, so the legacy body struct carried a vmstate field
			// that was bound and then never read. Declaring it here would
			// document a parameter that does nothing; leaving it out means
			// a caller who sends it is told so instead of being silently
			// ignored.
		}),
		Handler: h.CreateSnapshot,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        containerScope + "/:ct_id/snapshots/:snap_name",
		Description: "Delete one of a container's snapshots.",
		Group:       "Containers",
		Permissions: clusterCheck("delete", "container"),
		Parameters:  ctParams(snapshotDeleteParams()),
		Handler:     h.DeleteSnapshot,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        containerScope + "/:ct_id/snapshots/:snap_name/rollback",
		Description: "Roll a container back to one of its snapshots, discarding everything written since.",
		Group:       "Containers",
		Permissions: clusterCheck("execute", "container"),
		Parameters:  ctParams(snapshotRollbackParams("Start the container once it is rolled back.")),
		Handler:     h.RollbackSnapshot,
	})

	// ── Volumes ───────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   containerScope + "/:ct_id/disks/resize",
		Description: "Grow one of a container's volumes. Proxmox cannot shrink one. Answers the resize task's upid, " +
			"filed as a task with an audit row naming disk and size.",
		Group:       "Containers",
		Permissions: clusterCheck("manage", "container"),
		Parameters: ctParams(apischema.Properties{
			"disk": diskKeyParam("Config key of the volume to resize, e.g. rootfs or mp0."),
			"size": {
				Type: apischema.String,
				// Proxmox's resize rule, the VM route's own — the two were
				// the same regex written out twice and now share the
				// catalogue's disk-resize. Deliberately NOT the disk-size
				// format: a leading "+" means "grow by", and its absence
				// means "grow to", so normalizing to a bare GiB count
				// would turn a delta into an absolute size.
				Pattern:     apischema.Rule("disk-resize"),
				Typetext:    "<+size|size><K|M|G|T>",
				Description: `New size, or a "+" delta to grow by, e.g. "+8G" or "64G".`,
			},
			"digest": optString(40, "<digest>", "The digest of the container configuration read the resize "+
				"was decided on: when the configuration has changed since, the resize answers 409 and nothing "+
				"is resized."),
		}),
		Handler: h.ResizeDisk,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   containerScope + "/:ct_id/volumes/move",
		Description: "Move one of a container's volumes onto another storage. A bwlimit_kib above the lowest " +
			"move limit configured on the cluster also needs manage:storage.",
		Group:       "Containers",
		Permissions: clusterCheck("execute", "container"),
		Parameters: ctParams(apischema.Properties{
			// Named "volume" rather than "disk", which is the name the
			// endpoint has always taken and the one the frontend sends.
			"volume":  diskKeyParam("Config key of the volume to move, e.g. rootfs or mp0."),
			"storage": requiredStorage("Storage to move the volume onto."),
			// No format parameter: the shared DiskMoveSpec carries one for
			// the VM path, and CTParams drops it because LXC has no image
			// format to convert between.
			"delete": optFlag("Delete the source volume once the copy completes."),
			"bwlimit_kib": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<integer> (KiB/s)",
				Description: "Cap the copy's bandwidth in KiB/s. 0 sends none, so the cluster's move limit applies.",
			},
		}),
		Handler: h.MoveVolume,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   containerScope + "/:ct_id/volumes/reassign",
		Description: "Move one of a container's mount points or unused volumes to another container of the cluster on " +
			"the same node (Proxmox's Reassign Volume). rootfs cannot be moved; neither container may be a template.",
		Group: "Containers",
		// manage, not execute like the move to another storage: it writes the
		// target's configuration too.
		Permissions: clusterCheck("manage", "container"),
		Parameters: ctParams(reassignParams(proxmox.ReassignCTVolumeKeyPattern, "volume", "target_volume", "container",
			"Config key of the volume to move, e.g. mp0 or unused0.", "Config key the volume takes on the target container, e.g. mp1. Leave unset to keep the source's key.")),
		Handler: h.ReassignVolume,
	})

	// ── Network ───────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   containerScope + "/:ct_id/interfaces",
		Description: "Read the live addresses of a running container's interfaces (DHCP and SLAAC ones " +
			"included), as Proxmox reads them inside it: name, hardware-address and ip-addresses (ip-address, " +
			"ip-address-type ipv4 or ipv6, prefix); an empty list for a stopped one. Proxmox VE " +
			"8.1 or later: an older node has no such route, and this answers 502 with Proxmox's message. " +
			"Before pve-container 5.2.0 (Proxmox VE 8.1 and early 8.2) Proxmox answers it on the node " +
			"Nexara connects to, so a container on another node lists none.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(nil),
		Handler:     h.GetContainerInterfaces,
	})
}

// createCTParams is the body of POST /clusters/:cluster_id/containers.
//
// Only three parameters are required, matching what the handler and the
// Proxmox client have always enforced: vmid, node and ostemplate. Every
// other key is dropped by CreateCT when it is empty (see client_guests.go),
// so "" and "absent" mean the same thing to Proxmox — which is why the two
// values the create dialog can legitimately send empty, storage and the
// root filesystem spec, carry no format. Borrowing storage-id for the
// former would 400 a dialog that has always worked, the same trap the
// clone body's emptyOrStorageID documents.
//
// Most of the rest is a plain optional string for the reason createVMParams
// gives at length: these are Proxmox's own configuration vocabulary, which
// Proxmox owns, versions and rejects with a message of its own. What the
// schema IS doing here is closing the parameter SET, so a misspelled key
// comes back as "unknown parameter" rather than being silently dropped.
func createCTParams() apischema.Properties {
	return apischema.Properties{
		"vmid": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(999999999.0),
			Typetext:    "<integer>",
			Description: "VMID for the new container.",
		},
		"node": requiredNode("Node to create the container on."),
		"ostemplate": {
			Type:        apischema.String,
			MinLength:   apischema.Ptr(1),
			MaxLength:   apischema.Ptr(512),
			Typetext:    "<volume id>",
			Description: `Volume id of the OS template, e.g. "store01:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst".`,
		},

		"hostname": optString(255, "<string>", "Hostname for the container. Proxmox picks one when omitted."),
		"storage": {
			Type:      apischema.String,
			Optional:  true,
			Pattern:   emptyOrStorageID,
			MaxLength: apischema.Ptr(100),
			Typetext:  "<storage>",
			Description: "Storage to allocate the root filesystem on. Empty or omitted lets Proxmox " +
				"choose, and the create dialog sends it empty when no storage was picked.",
		},
		"rootfs": optString(512, "<volume>", `Root filesystem spec, e.g. "store01:8" for an 8 GiB volume.`),

		// Hardware. memory and cores are forwarded only when positive, so 0
		// is the same as omitting them. swap is forwarded whenever it is
		// supplied, 0 included: left out, Proxmox gives the container 512 MiB.
		"memory": optCount(4194304, "RAM in MiB. Omitted or 0 leaves Proxmox's default."),
		"swap":   optCount(4194304, "Swap in MiB. 0 means no swap; omitted leaves Proxmox's default (512 MiB)."),
		"cores":  optCount(1024, "CPU cores. Omitted or 0 leaves Proxmox's default."),
		"net0":   optString(512, "<name>=<value>[,<name>=<value>]", "First network device, as a Proxmox LXC net string."),

		// Credentials. Both are sent by the create dialog whether or not
		// they were filled in, so neither may carry a format.
		"password": optString(1024, "<password>", "Root password to set inside the container."),
		"ssh_keys": optString(32768, "<keys>", "SSH public keys to authorize for root, one per line."),

		// Creating a privileged container needs only manage:container here, by
		// the project owner's decision of 2026-11-23; Proxmox's own Sys.Modify
		// check applies to the API token.
		"unprivileged": optTristateBool("Whether the container is unprivileged, mapping root inside it to an " +
			"unprivileged uid on the host. Omitted leaves Proxmox's default (unprivileged). false creates a " +
			"privileged container (root is host uid 0): Proxmox requires Sys.Modify on / for the API token, and " +
			"Nexara requires only manage:container."),
		"start": optFlag("Start the container once it is created. Requires execute:container as well."),

		// Metadata.
		"description":  optString(8192, "<string>", "Free-text note stored on the container."),
		"tags":         optString(1024, "<tags>", "Semicolon-separated Proxmox tags."),
		"pool":         optPoolID("Resource pool to place the container in."),
		"nameserver":   optString(512, "<addresses>", "DNS servers for the container."),
		"searchdomain": optString(512, "<domains>", "DNS search domains for the container."),

		"extra": {
			Type:     apischema.Object,
			Optional: true,
			Typetext: "<object>",
			Description: "Additional Proxmox LXC config keys as a flat object of string values — " +
				"features, cpulimit, cpuunits, arch, onboot, protection, startup, cmode and anything " +
				"else this schema does not name. A key a typed parameter of this route sets (start, vmid, " +
				"hostname, ostemplate, password, pool, …) is refused with 400: use the typed parameter. Restore " +
				"options (restore, force, unique) are refused with 400 too: a restore goes through " +
				"POST /api/v1/clusters/:cluster_id/restore. So is ha-managed: add the guest to HA through " +
				"POST /api/v1/clusters/:cluster_id/ha/resources. A rootfs or mpN naming an existing volume, here or " +
				"in rootfs, is refused with 400 too: a create allocates new volumes.",
		},
	}
}

// cloneSnapshotParam is the optional snapshot a container clone starts from:
// the existing-snapshot address shape, as the snapshot routes' path parameter.
func cloneSnapshotParam() apischema.Property {
	p := snapshotNameParam
	p.Optional = true
	p.Description = "Clone from this snapshot instead of the current state. Proxmox allows a full clone of a running container only from a snapshot."
	return p
}
