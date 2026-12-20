package handlers

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// StartGuestsInCluster, ShutDownGuestsInCluster, SuspendGuestsInCluster and
// MigrateGuestsInCluster handle POST .../clusters/:cluster_id/bulk-action/guest/
// {start,shutdown,suspend,migrate}: Proxmox's datacenter Bulk actions, one
// worker that handles the guests one after another. Each reads only the
// parameters its own route declares.
func (h *NodeHandler) StartGuestsInCluster(c fiber.Ctx, p *apischema.Params) error {
	return h.clusterBulk(c, p, "start", func(bp *proxmox.ClusterBulkParams) {
		bp.Timeout = optIntPtr(p.OptInt("timeout"))
	})
}

func (h *NodeHandler) ShutDownGuestsInCluster(c fiber.Ctx, p *apischema.Params) error {
	return h.clusterBulk(c, p, "shutdown", func(bp *proxmox.ClusterBulkParams) {
		if v, ok := p.OptBool("force_stop"); ok {
			bp.ForceStop = &v
		}
		bp.Timeout = optIntPtr(p.OptInt("timeout"))
	})
}

func (h *NodeHandler) SuspendGuestsInCluster(c fiber.Ctx, p *apischema.Params) error {
	if p.Has("statestorage") && !p.Bool("to_disk") {
		return fiber.NewError(fiber.StatusBadRequest, "statestorage needs to_disk, as Proxmox requires")
	}
	return h.clusterBulk(c, p, "suspend", func(bp *proxmox.ClusterBulkParams) {
		if v, ok := p.OptBool("to_disk"); ok {
			bp.ToDisk = &v
		}
		bp.StateStorage, _ = p.OptString("statestorage")
	})
}

func (h *NodeHandler) MigrateGuestsInCluster(c fiber.Ctx, p *apischema.Params) error {
	return h.clusterBulk(c, p, "migrate", func(bp *proxmox.ClusterBulkParams) {
		bp.Target = p.String("target")
		if v, ok := p.OptBool("online"); ok {
			bp.Online = &v
		}
		if v, ok := p.OptBool("with_local_disks"); ok {
			bp.WithLocalDisks = &v
		}
	})
}

// clusterBulkAudit is the audit action and the task description of each call,
// in the words the collector files a task Nexara did not dispatch under.
var clusterBulkAudit = map[string]struct{ action, verb string }{
	"start":    {"bulk_start", "Bulk start of guests"},
	"shutdown": {"bulk_shutdown", "Bulk shutdown of guests"},
	"suspend":  {"bulk_suspend", "Bulk suspend of guests"},
	"migrate":  {"bulk_migrate", "Bulk migration of guests"},
}

// clusterBulk is the four calls. The route's gate is either execute permission;
// the caller needs execute on the kind of every guest the call can reach, which
// only the request tells, then the one Proxmox worker.
func (h *NodeHandler) clusterBulk(c fiber.Ctx, p *apischema.Params, action string, own func(*proxmox.ClusterBulkParams)) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	vmids, err := bulkVMIDs(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if len(vmids) == 0 {
		// Every guest of every node: the node routes' own gate, as stopall asks it.
		if err := requireGuestActionPerm(c, "manage", "node", clusterID, "Acting on every guest of the cluster"); err != nil {
			return err
		}
	}
	if err := h.requireBulkPower(c, pxClient, clusterID, "", vmids); err != nil {
		return err
	}
	// The oldest node decides: any of them may receive the call or run a guest's
	// part of it. A version that is not known is not known to be too old, but
	// gets the oldest spelling of max_workers.
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list nodes")
	}
	oldest, known, aliasIgnored := "", true, ""
	for _, n := range nodes {
		if nodeKnownOlder(n.PveVersion, proxmox.CapClusterBulkActions) {
			return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf(
				"Bulk actions need Proxmox VE %s or newer on every node; %s is older",
				proxmox.CapClusterBulkActions, n.Name))
		}
		v := proxmox.NodeVersion(n.PveVersion)
		if _, _, _, ok := proxmox.ParseVersion(v); !ok {
			known = false
		} else if oldest == "" || !proxmox.VersionAtLeast(v, oldest) {
			oldest = v
		}
		if proxmox.VersionAtLeast(v, proxmox.CapNodeBulkMaxWorkers) && !proxmox.VersionAtLeast(v, proxmox.CapNodeBulkWorkersAlias) {
			aliasIgnored = n.Name
		}
	}
	if !known {
		oldest = ""
	}
	// Below CapNodeBulkMaxWorkers the alias maxworkers is sent, which a node on
	// 9.1.2 ignores here, and any node may receive the call: refused, not dropped.
	if _, sent := p.OptInt("max_workers"); sent && aliasIgnored != "" &&
		!proxmox.VersionAtLeast(oldest, proxmox.CapNodeBulkMaxWorkers) {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("max_workers would be ignored: %s runs Proxmox VE "+
			"%s, which drops the spelling the older nodes need. Leave it out, or upgrade %s to %s first.",
			aliasIgnored, proxmox.CapNodeBulkMaxWorkers, aliasIgnored, proxmox.CapNodeBulkWorkersAlias))
	}

	params := proxmox.ClusterBulkParams{NodeBulkParams: proxmox.NodeBulkParams{VMs: vmids, NodeVersion: oldest}}
	if n, ok := p.OptInt("max_workers"); ok {
		params.MaxWorkers = int(n)
	}
	own(&params)

	upid, err := pxClient.ClusterBulkAction(c.Context(), action, params)
	if err != nil {
		return mapNamedOpError(strings.ToLower(clusterBulkAudit[action].verb), err)
	}
	extra := bulkAuditExtra(params.NodeBulkParams)
	if params.Online != nil {
		extra["online"] = *params.Online
	}
	if params.ToDisk != nil {
		extra["to_disk"] = *params.ToDisk
	}
	if params.StateStorage != "" {
		extra["statestorage"] = params.StateStorage
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         extractNodeFromUPID(upid),
		ResourceType: "cluster",
		ResourceID:   "cluster",
		Action:       clusterBulkAudit[action].action,
		UPID:         upid,
		Description:  clusterBulkAudit[action].verb,
		Extra:        extra,
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}
