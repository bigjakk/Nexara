package api

import (
	"maps"
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// registerCephBulkEndpoints declares the two rolling restarts of Ceph daemons
// (pve-manager 9.2.5, Sys.Modify on /).
func registerCephBulkEndpoints(reg *Registry, h *handlers.CephHandler) {
	common := apischema.Properties{
		"timeout": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(30.0), Maximum: apischema.Ptr(1800.0),
			Typetext:    "<seconds>",
			Description: "Per-daemon timeout of the wait for it to come back up. Omitted: Proxmox's 600.",
		},
		"dry_run": {
			Type: apischema.Boolean, Typetext: "<boolean>",
			Description: "Required. true logs the plan, which daemons would be restarted and in what order, and restarts " +
				"nothing; false restarts. Sent to Proxmox as dry-run only when true. A dry run is audited as its own action.",
		},
		"force": optTristateBool("Proceed past a HEALTH_WARN with checks such as PG_DEGRADED, SLOW_OPS or MON_DOWN. " +
			"A HEALTH_ERR refuses whatever this says. The OSD map flags are judged only for an OSD restart, as warnings: " +
			"force steps past a non-benign flag (noup, nodown, pause, ...). Needs the same permission as the restart " +
			"itself; the audit entry records it."),
		"only_outdated": optTristateBool("OSDs only: restart only those running a version other than the ceph-osd " +
			"installed on their host, such as after a package upgrade without a reboot."),
	}
	const tail = " Proxmox runs it as a task, so the answer is 202 with the UPID; the task log holds the plan, the health " +
		"checks it stepped over and the sub-task UPIDs. The token needs Sys.Modify on /."

	cluster := maps.Clone(common)
	cluster["service_type"] = apischema.Property{
		Type: apischema.String, Enum: slices.Clone(proxmox.CephBulkRestartTypes), Typetext: "<mon|mgr|mds|osd>",
		Description: "The daemon type to restart, one daemon at a time, each after Ceph reports the previous one back " +
			"up and the next safe to stop. An OSD restart is handed node by node to the per-node form, with noout.",
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   cephScope + "/restart-bulk",
		Description: "Rolling restart of every Ceph daemon of one type across the cluster (Proxmox VE 9.2.5), answered by " +
			"the node behind the cluster's API address. Proxmox hands the calling token to its sub-requests to the other " +
			"members. only_outdated with a type other than osd is refused with 400." + tail,
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters:  clusterParams(cluster),
		Handler:     h.RestartBulkCluster,
	})

	node := maps.Clone(common)
	node["set_noout"] = optTristateBool("Set noout on each OSD of the run and clear it at the end. Omitted: Proxmox's true.")
	node["resume"] = optTristateBool("Resume an aborted run from its checkpoint; without it Proxmox refuses to start while " +
		"a checkpoint exists for the node. set_noout and only_outdated are ignored on a resume. A resume skips Proxmox's " +
		"entry health check, as force does for warnings, so a real run with resume needs force=true (else 400); the " +
		"audit entry records entry_health_check as skipped.")
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   cephScope + "/nodes/:node_name/restart-bulk",
		Description: "Rolling restart of the OSDs of one node (Proxmox VE 9.2.5), each after Ceph reports the previous one " +
			"back up and the next safe to stop. Aborting the task clears the noout it set." + tail,
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters:  nodeParams(node),
		Handler:     h.RestartBulkNode,
	})
}
