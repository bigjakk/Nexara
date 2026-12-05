package handlers

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
)

// GetVMCloudInit handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/cloudinit:
// each cloud-init key as the VM's config drive has it, with the value the
// configuration holds now (pending) and delete for a key removed since.
func (h *VMHandler) GetVMCloudInit(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	rows, err := pxClient.GetVMCloudInit(c.Context(), node.Name, int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, rows)
}

// RegenerateVMCloudInit handles PUT /api/v1/clusters/:cluster_id/vms/:vm_id/cloudinit:
// rebuild the VM's cloud-init drive from its configuration.
func (h *VMHandler) RegenerateVMCloudInit(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := pxClient.RegenerateVMCloudInit(c.Context(), node.Name, int(vm.Vmid)); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"vmid": vm.Vmid, "node": node.Name})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), "cloudinit_regenerated", details)
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "cloudinit_regenerated")
	return c.JSON(fiber.Map{"status": "ok"})
}
