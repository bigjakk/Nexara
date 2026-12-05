package handlers

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// The routes are declared in internal/api/registry_snapshot_config.go. Reading a
// snapshot's section and changing its description are Proxmox's Snapshots → Edit
// window; the name is refused when it is "current", which is no snapshot.

// snapshotAddressError refuses "current" only: these routes address an existing
// snapshot, so the create-time rules (reserved names, length) do not apply.
func snapshotAddressError(name string) error {
	if name == "current" {
		return fiber.NewError(fiber.StatusBadRequest, "snap_name \"current\" is no snapshot")
	}
	return nil
}

// GetSnapshotConfig handles GET …/vms/:vm_id/snapshots/:snap_name/config.
func (h *VMHandler) GetSnapshotConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	snapName := p.String("snap_name")
	if err := snapshotAddressError(snapName); err != nil {
		return err
	}
	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	config, err := pxClient.GetGuestSnapshotConfig(c.Context(), node.Name, qemuSnapshot, int(vm.Vmid), snapName)
	if err != nil {
		return mapProxmoxError(err)
	}
	// Only qemu-server 9.2.11 and later masks this itself.
	if _, ok := config["cipassword"]; ok {
		config["cipassword"] = maskedConfigValue
	}
	return c.JSON(config)
}

// SetSnapshotDescription handles PUT …/vms/:vm_id/snapshots/:snap_name/config.
func (h *VMHandler) SetSnapshotDescription(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	snapName := p.String("snap_name")
	if err := snapshotAddressError(snapName); err != nil {
		return err
	}
	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := pxClient.SetGuestSnapshotDescription(c.Context(), node.Name, qemuSnapshot, int(vm.Vmid), snapName, p.String("description")); err != nil {
		return mapProxmoxError(err)
	}
	auditSnapshotUpdated(c, h.queries, h.eventPub, cluster.ID, "vm", vm.ID, snapName)
	return c.JSON(fiber.Map{"status": "updated"})
}

// GetSnapshotConfig handles GET …/containers/:ct_id/snapshots/:snap_name/config. The
// snapshot's env is masked, as the container's own config read masks it, for a caller
// who may not change the container's configuration.
func (h *ContainerHandler) GetSnapshotConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, ctID, err := containerIDs(p)
	if err != nil {
		return err
	}
	snapName := p.String("snap_name")
	if err := snapshotAddressError(snapName); err != nil {
		return err
	}
	ct, node, _, pxClient, err := h.resolveCT(c, clusterID, ctID)
	if err != nil {
		return err
	}
	config, err := pxClient.GetGuestSnapshotConfig(c.Context(), node.Name, lxcSnapshot, int(ct.Vmid), snapName)
	if err != nil {
		return mapProxmoxError(err)
	}
	var present []string
	for _, key := range containerEnvKeys {
		if _, ok := config[key]; ok {
			present = append(present, key)
		}
	}
	if len(present) > 0 || len(rawEnvLines(config)) > 0 {
		canEnv, err := mayReadContainerEnv(c, clusterID)
		if err != nil {
			return err
		}
		if !canEnv {
			for _, key := range present {
				config[key] = maskedConfigValue
			}
			for _, line := range rawEnvLines(config) {
				line[1] = maskedConfigValue
			}
		}
	}
	return c.JSON(config)
}

// SetSnapshotDescription handles PUT …/containers/:ct_id/snapshots/:snap_name/config.
func (h *ContainerHandler) SetSnapshotDescription(c fiber.Ctx, p *apischema.Params) error {
	clusterID, ctID, err := containerIDs(p)
	if err != nil {
		return err
	}
	snapName := p.String("snap_name")
	if err := snapshotAddressError(snapName); err != nil {
		return err
	}
	ct, node, cluster, pxClient, err := h.resolveCT(c, clusterID, ctID)
	if err != nil {
		return err
	}
	if err := pxClient.SetGuestSnapshotDescription(c.Context(), node.Name, lxcSnapshot, int(ct.Vmid), snapName, p.String("description")); err != nil {
		return mapProxmoxError(err)
	}
	auditSnapshotUpdated(c, h.queries, h.eventPub, cluster.ID, "container", ct.ID, snapName)
	return c.JSON(fiber.Map{"status": "updated"})
}

// auditSnapshotUpdated files the description change. The description is free text
// Viewers can read in the audit log, so the row names the snapshot only.
func auditSnapshotUpdated(c fiber.Ctx, queries *db.Queries, eventPub *events.Publisher, clusterID uuid.UUID, resourceType string, guestID uuid.UUID, snapName string) {
	details, _ := json.Marshal(map[string]any{"snap_name": snapName})
	AuditLog(c, queries, eventPub, ClusterUUID(clusterID), resourceType, guestID.String(), "snapshot_updated", details)
}
