package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The three rrddata reads answer Proxmox's own RRD history (the series its
// GUI charts), not Nexara's collected metrics. timeframe is required and cf
// is forwarded only when the caller sent it.

func rrdQuery(p *apischema.Params) (timeframe, cf string) {
	cf, _ = p.OptString("cf")
	return p.String("timeframe"), cf
}

// GetNodeRRD handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/rrddata.
func (h *NodeHandler) GetNodeRRD(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	timeframe, cf := rrdQuery(p)
	steps, err := pxClient.GetNodeRRD(c.Context(), nodeName, timeframe, cf)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, steps)
}

// vmRouteServesRRD is whether the VM route may answer a guest of this type: view:vm
// does not reach a container's history.
func vmRouteServesRRD(guestType string) bool { return guestType != "lxc" }

// GetVMRRD handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/rrddata.
func (h *VMHandler) GetVMRRD(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	// A container has its own route and permission: 404, as the snapshot
	// routes answer a guest of the other class.
	if !vmRouteServesRRD(vm.Type) {
		return fiber.NewError(fiber.StatusNotFound, "VM not found")
	}
	timeframe, cf := rrdQuery(p)
	steps, err := pxClient.GetGuestRRD(c.Context(), node.Name, "qemu", int(vm.Vmid), timeframe, cf)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems[proxmox.RRDStep](c, steps)
}

// GetContainerRRD handles GET /api/v1/clusters/:cluster_id/containers/:ct_id/rrddata.
func (h *ContainerHandler) GetContainerRRD(c fiber.Ctx, p *apischema.Params) error {
	clusterID, ctID, err := containerIDs(p)
	if err != nil {
		return err
	}
	ct, node, _, pxClient, err := h.resolveCT(c, clusterID, ctID)
	if err != nil {
		return err
	}
	timeframe, cf := rrdQuery(p)
	steps, err := pxClient.GetGuestRRD(c.Context(), node.Name, "lxc", int(ct.Vmid), timeframe, cf)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, steps)
}
