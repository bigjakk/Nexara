package handlers

import (
	"context"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

func heldVMIDs(ctx context.Context, q portal.HeldVMIDQuerier, clusterID uuid.UUID) (portal.HeldVMIDs, error) {
	held, err := portal.LoadHeldVMIDs(ctx, q, clusterID)
	if err != nil {
		slog.Error("held VMIDs: reading them failed", "cluster_id", clusterID, "error", err)
		return nil, fiber.NewError(fiber.StatusServiceUnavailable, "The VMIDs kept for portal customers could not be read. Try again.")
	}
	return held, nil
}

// refuseHeldVMID refuses a new guest on a VMID kept for a customer's container (portal.HeldVMIDs).
// Every route that has Nexara make a guest asks it right before the call, the restore of a VM's
// backup among them; the restore of a container's does not.
func refuseHeldVMID(c fiber.Ctx, q portal.HeldVMIDQuerier, clusterID uuid.UUID, vmid int) error {
	held, err := heldVMIDs(c.Context(), q, clusterID)
	if err != nil {
		return err
	}
	if _, taken := held[vmid]; !taken {
		return nil
	}
	// As the staff list of handed-over containers is gated.
	seesPortal, err := hasClusterPerm(c, "manage", "portal", clusterID)
	if err != nil {
		return err
	}
	seesContainers, err := hasClusterPerm(c, "view", "container", clusterID)
	if err != nil {
		return err
	}
	return fiber.NewError(fiber.StatusConflict, held.Refusal(vmid, seesPortal && seesContainers))
}

// nextFreeVMID is the VMID Proxmox suggests for a new guest, or the next free one after it that is
// not held: Proxmox answers the lowest free VMID and cannot be told to leave one out.
func nextFreeVMID(c fiber.Ctx, q portal.HeldVMIDQuerier, px *proxmox.Client, clusterID uuid.UUID) (int, error) {
	held, err := heldVMIDs(c.Context(), q, clusterID)
	if err != nil {
		return 0, err
	}
	vmid, err := px.GetNextVMID(c.Context())
	if err != nil {
		return 0, mapProxmoxError(err)
	}
	if _, taken := held[vmid]; !taken {
		return vmid, nil
	}
	guests, err := px.GetClusterResources(c.Context(), "vm")
	if err != nil {
		return 0, mapProxmoxError(err)
	}
	used := make(map[int]bool, len(guests)+len(held))
	for _, g := range guests {
		used[g.VMID] = true
	}
	for id := range held {
		used[id] = true
	}
	for used[vmid] {
		vmid++
	}
	return vmid, nil
}
