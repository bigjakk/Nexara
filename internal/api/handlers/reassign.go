package handlers

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// reassignKind is what differs between the VM and the container route.
type reassignKind struct {
	label       string // "VM" or "CT", Proxmox's spelling in "could not find target VM 101"
	guestType   string // vms.type
	sameNodeMsg string // Proxmox's "Both ... need to be on the same node (%s != %s)"
	templateMsg string
}

var (
	reassignVM = reassignKind{"VM", "qemu", "Both VMs need to be on the same node (%s != %s)",
		"Can't move disks from or to template VMs"}
	reassignCT = reassignKind{"CT", "lxc", "Both containers need to be on the same node (%s != %s)",
		"Can't move volumes from or to template CT"}
)

var ctUnusedKeyRe = regexp.MustCompile(`^unused\d+$`)

// reassignTarget resolves the guest a disk or volume goes to and refuses it
// the way Proxmox does, in Proxmox's sentences, before any call is made: the
// guest itself, a guest of the other kind, another node, a template (qemu-server
// load_and_check_reassign_configs, pve-container's, and the GUI's own filter in
// GuestDiskReassign.js). The permission is the route's: both guests are in the
// cluster of the path, so one cluster-scope check covers the source and the target.
func reassignTarget(c fiber.Ctx, q *db.Queries, clusterID uuid.UUID, k reassignKind, source db.Vm, sourceNode db.Node, targetVMID int32) (db.Vm, error) {
	if targetVMID == source.Vmid {
		return db.Vm{}, fiber.NewError(fiber.StatusBadRequest, "target_vmid: must be different than source VMID to reassign disk")
	}
	target, err := q.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{ClusterID: clusterID, Vmid: targetVMID})
	if err != nil || target.Type != k.guestType {
		if err == nil || errors.Is(err, pgx.ErrNoRows) {
			return db.Vm{}, fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("could not find target %s %d", k.label, targetVMID))
		}
		return db.Vm{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get the target guest")
	}
	if target.NodeID != source.NodeID {
		targetNode, err := q.GetNode(c.Context(), target.NodeID)
		if err != nil {
			return db.Vm{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get the target guest's node")
		}
		return db.Vm{}, fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf(k.sameNodeMsg, sourceNode.Name, targetNode.Name))
	}
	if source.Template || target.Template {
		return db.Vm{}, fiber.NewError(fiber.StatusBadRequest, k.templateMsg)
	}
	return target, nil
}

func reassignParams(p *apischema.Params, sourceKey string, targetVMID int32, targetKey string) proxmox.ReassignParams {
	return proxmox.ReassignParams{
		Source:       p.String(sourceKey),
		TargetVMID:   int(targetVMID),
		Target:       p.String(targetKey),
		Digest:       p.String("digest"),
		TargetDigest: p.String("target_digest"),
	}
}

// reassignExtra names both guests in the audit row: the source by vmid (the
// key the row is filed under) and the target by vmid and name. Digests are not
// recorded.
func reassignExtra(source db.Vm, target db.Vm, key, targetKey string) map[string]any {
	if targetKey == "" {
		targetKey = key
	}
	return map[string]any{
		"vmid": source.Vmid, "disk": key,
		"target_vmid": target.Vmid, "target_name": target.Name, "target_disk": targetKey,
	}
}

func reassignDesc(what, key string, target db.Vm) string {
	return "Reassign " + what + " " + key + " to " + guestLabel(target)
}

func guestLabel(g db.Vm) string {
	if g.Name != "" {
		return g.Name + " (" + strconv.Itoa(int(g.Vmid)) + ")"
	}
	return strconv.Itoa(int(g.Vmid))
}

// ReassignDisk handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/reassign.
func (h *VMHandler) ReassignDisk(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	targetVMID := int32(p.Int("target_vmid")) //nolint:gosec // G115: the declaration bounds it to 100..999999999
	rp := reassignParams(p, "disk", targetVMID, "target_disk")

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	// resolveVM takes any guest; a container's id is not a VM to move a disk from.
	if vm.Type != reassignVM.guestType {
		return fiber.NewError(fiber.StatusNotFound, "VM not found")
	}
	target, err := reassignTarget(c, h.queries, clusterID, reassignVM, vm, node, targetVMID)
	if err != nil {
		return err
	}

	upid, err := pxClient.ReassignVMDisk(c.Context(), node.Name, int(vm.Vmid), rp)
	if err != nil {
		// Both digests are checked before the task starts (assert_if_modified).
		return mapProxmoxDieError(fiber.StatusConflict, ctConfigStaleMessage, staleDigestPhrases, err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "disk_reassign",
		UPID:         upid,
		TaskType:     "qmmove",
		Description:  reassignDesc("disk", rp.Source, target),
		Extra:        reassignExtra(vm, target, rp.Source, rp.Target),
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "disk_reassign")
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", target.ID.String(), "disk_reassign")

	return c.JSON(vmActionResponse{UPID: upid, Status: "dispatched"})
}

// ReassignVolume handles POST /api/v1/clusters/:cluster_id/containers/:ct_id/volumes/reassign.
func (h *ContainerHandler) ReassignVolume(c fiber.Ctx, p *apischema.Params) error {
	clusterID, ctID, err := containerIDs(p)
	if err != nil {
		return err
	}
	targetVMID := int32(p.Int("target_vmid")) //nolint:gosec // G115: the declaration bounds it to 100..999999999
	rp := reassignParams(p, "volume", targetVMID, "target_volume")
	// pve-container's refusals of a key, before it loads a config.
	if rp.Source == "rootfs" || rp.Target == "rootfs" {
		return fiber.NewError(fiber.StatusBadRequest, "Cannot move to/from 'rootfs'")
	}
	if ctUnusedKeyRe.MatchString(rp.Source) && rp.Target != "" && !ctUnusedKeyRe.MatchString(rp.Target) {
		return fiber.NewError(fiber.StatusBadRequest, "Moving an unused volume to a used one is not possible")
	}

	ct, node, cluster, pxClient, err := h.resolveCT(c, clusterID, ctID)
	if err != nil {
		return err
	}
	target, err := reassignTarget(c, h.queries, clusterID, reassignCT, ct, node, targetVMID)
	if err != nil {
		return err
	}

	upid, err := pxClient.ReassignCTVolume(c.Context(), node.Name, int(ct.Vmid), rp)
	if err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, ctConfigStaleMessage, staleDigestPhrases, err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "container",
		ResourceID:   ct.ID.String(),
		ResourceName: ct.Name,
		Action:       "volume_reassign",
		UPID:         upid,
		TaskType:     "move_volume",
		Description:  reassignDesc("volume", rp.Source, target),
		Extra:        reassignExtra(ct, target, rp.Source, rp.Target),
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "container", ct.ID.String(), "volume_reassign")
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "container", target.ID.String(), "volume_reassign")

	return c.JSON(vmActionResponse{UPID: upid, Status: "dispatched"})
}
