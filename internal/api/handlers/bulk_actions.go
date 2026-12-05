package handlers

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// wakeRefusals are the two answers of Proxmox's wakeonlan that are the
// caller's to fix, not a failure of the cluster: Nodes.pm dies with them (a
// plain 500) when the node is the one receiving the call and when no MAC is
// stored for the target.
var wakeRefusals = []string{"cannot wake my self", "No wake on LAN MAC address defined"}

// WakeNode handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/wakeonlan.
// The node that receives the call sends the packet, with the target's stored
// MAC; Proxmox refuses the receiving node and a node without one.
func (h *NodeHandler) WakeNode(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	mac, err := pxClient.WakeNode(c.Context(), nodeName)
	if err != nil {
		// mapProxmoxError hands over Proxmox's own sentence; a refusal that is
		// the caller's to fix keeps it, as a 400.
		mapped := mapProxmoxError(err)
		var fe *fiber.Error
		if errors.As(mapped, &fe) {
			for _, refusal := range wakeRefusals {
				if strings.Contains(fe.Message, refusal) {
					return fiber.NewError(fiber.StatusBadRequest, strings.TrimSpace(fe.Message))
				}
			}
		}
		return mapNamedOpError("wake node", err)
	}
	// The MAC identifies a machine and the audit log is readable by Viewers, so
	// it is answered to the caller and not recorded.
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "wakeonlan", nil)
	return c.JSON(fiber.Map{"status": "ok", "mac": mac})
}

// StartAllGuests, StopAllGuests, SuspendAllGuests and MigrateAllGuests handle
// POST .../nodes/:node_name/{startall,stopall,suspendall,migrateall}. Each
// reads only the parameters its own route declares.
func (h *NodeHandler) StartAllGuests(c fiber.Ctx, p *apischema.Params) error {
	return h.nodeBulk(c, p, "startall", func(bp *proxmox.NodeBulkParams) {
		if v, ok := p.OptBool("force"); ok {
			bp.Force = &v
		}
	})
}

func (h *NodeHandler) StopAllGuests(c fiber.Ctx, p *apischema.Params) error {
	return h.nodeBulk(c, p, "stopall", func(bp *proxmox.NodeBulkParams) {
		if v, ok := p.OptBool("force_stop"); ok {
			bp.ForceStop = &v
		}
		bp.Timeout = optIntPtr(p.OptInt("timeout"))
	})
}

func (h *NodeHandler) SuspendAllGuests(c fiber.Ctx, p *apischema.Params) error {
	return h.nodeBulk(c, p, "suspendall", func(*proxmox.NodeBulkParams) {})
}

func (h *NodeHandler) MigrateAllGuests(c fiber.Ctx, p *apischema.Params) error {
	return h.nodeBulk(c, p, "migrateall", func(bp *proxmox.NodeBulkParams) {
		bp.Target = p.String("target")
		if v, ok := p.OptBool("with_local_disks"); ok {
			bp.WithLocalDisks = &v
		}
	})
}

// nodeBulkAudit is the audit action and the task description of each call, in
// the words the collector files a task Nexara did not dispatch under.
var nodeBulkAudit = map[string]struct{ action, verb string }{
	"startall":   {"start_all", "Start all guests on"},
	"stopall":    {"stop_all", "Shut down all guests on"},
	"suspendall": {"suspend_all", "Suspend all guests on"},
	"migrateall": {"migrate_all", "Migrate all guests off"},
}

// nodeBulk is the four calls: manage:node (the route's gate), execute on the
// kind of every guest the call can reach, then the one Proxmox task.
func (h *NodeHandler) nodeBulk(c fiber.Ctx, p *apischema.Params, action string, own func(*proxmox.NodeBulkParams)) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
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
	if err := h.requireBulkPower(c, pxClient, clusterID, nodeName, vmids); err != nil {
		return err
	}
	// A node whose version is not known gets the parameters of the oldest
	// release that has them: the client sends max-workers only on a known 9.1.2.
	version := ""
	if node, nodeErr := h.queries.GetNodeByClusterAndName(c.Context(),
		db.GetNodeByClusterAndNameParams{ClusterID: clusterID, Name: nodeName}); nodeErr == nil {
		version = node.PveVersion
	} else if !errors.Is(nodeErr, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to read the node")
	}
	if action == "suspendall" && nodeKnownOlder(version, proxmox.CapNodeSuspendAll) {
		return fiber.NewError(fiber.StatusBadRequest,
			"Suspend all needs Proxmox VE "+proxmox.CapNodeSuspendAll+" or newer on "+nodeName)
	}

	params := proxmox.NodeBulkParams{VMs: vmids, NodeVersion: version}
	if n, ok := p.OptInt("max_workers"); ok {
		params.MaxWorkers = int(n)
	}
	own(&params)

	upid, err := pxClient.NodeBulkAction(c.Context(), nodeName, action, params)
	if err != nil {
		return mapNamedOpError(nodeBulkAudit[action].verb+" "+nodeName, err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       nodeBulkAudit[action].action,
		UPID:         upid,
		Description:  nodeBulkAudit[action].verb + " " + nodeName,
		Extra:        bulkAuditExtra(params),
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// bulkAuditExtra records what the call was sent with: the guests, sorted and
// without repeats ("all" when vms was left out), and every flag that was sent.
func bulkAuditExtra(bp proxmox.NodeBulkParams) map[string]any {
	extra := map[string]any{"guests": "all"}
	if len(bp.VMs) > 0 {
		ids := slices.Clone(bp.VMs)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		extra["guests"] = len(ids)
		extra["vmids"] = ids
	}
	if bp.MaxWorkers > 0 {
		extra["max_workers"] = bp.MaxWorkers
	}
	if bp.Force != nil {
		extra["force"] = *bp.Force
	}
	if bp.ForceStop != nil {
		extra["force_stop"] = *bp.ForceStop
	}
	if bp.Timeout != nil {
		extra["timeout"] = *bp.Timeout
	}
	if bp.WithLocalDisks != nil {
		extra["with_local_disks"] = *bp.WithLocalDisks
	}
	if bp.Target != "" {
		extra["target"] = bp.Target
	}
	return extra
}

// bulkVMIDs reads the vms array a bulk call takes; none means every guest.
func bulkVMIDs(p *apischema.Params) ([]int, error) {
	var ids []int
	for _, raw := range p.Strings("vms") {
		id, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fiber.NewError(fiber.StatusBadRequest, "vms must hold guest ids")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// requireBulkPower holds the caller to execute on the kind of each guest the
// call reaches. Proxmox asks VM.PowerMgmt on / or on each guest of vms; the
// token Nexara holds has it everywhere, so without this manage:node alone would
// power every guest. The kinds are read live from /cluster/resources, not from
// the inventory: a guest destroyed and recreated as the other kind under the
// same VMID is not yet in the inventory as what it now is. A read that fails
// refuses the request. Without vms, or with an id this node does not list, both
// kinds are reached. An empty nodeName reads the whole cluster (the datacenter's
// bulk actions).
func (h *NodeHandler) requireBulkPower(c fiber.Ctx, pxClient *proxmox.Client, clusterID uuid.UUID, nodeName string, vmids []int) error {
	needVM, needCT := len(vmids) == 0, len(vmids) == 0
	if len(vmids) > 0 {
		resources, err := pxClient.GetClusterResources(c.Context(), "vm")
		if err != nil {
			return mapNamedOpError("read the guests", err)
		}
		kinds := make(map[int]string, len(resources))
		for _, r := range resources {
			if nodeName == "" || r.Node == nodeName {
				if prev, seen := kinds[r.VMID]; seen && prev != r.Type {
					kinds[r.VMID] = "both" // a conflict reaches both kinds
				} else {
					kinds[r.VMID] = r.Type
				}
			}
		}
		for _, id := range vmids {
			switch kinds[id] {
			case "qemu":
				needVM = true
			case "lxc":
				needCT = true
			default:
				needVM, needCT = true, true
			}
		}
	}
	if needVM {
		if err := requireGuestPowerPerm(c, "vm", clusterID, "Acting on VMs"); err != nil {
			return err
		}
	}
	if needCT {
		if err := requireGuestPowerPerm(c, "container", clusterID, "Acting on containers"); err != nil {
			return err
		}
	}
	return nil
}
