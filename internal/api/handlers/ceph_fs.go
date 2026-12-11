package handlers

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// cephFSDefaultName is createfs's default for an omitted name (FS.pm); the
// task's audit identity is filed under it.
const cephFSDefaultName = "cephfs"

// CreateFS handles POST /api/v1/clusters/:cluster_id/ceph/fs. Proxmox makes the
// <name>_data and <name>_metadata pools in a task and refuses, before it forks
// one, a cluster with no standby metadata server.
func (h *CephHandler) CreateFS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	name, _ := p.OptString("name")
	params := proxmox.CephFSCreateParams{
		Name:       name,
		PGNum:      optIntPtr(p.OptInt("pg_num")),
		AddStorage: optBoolPtr(p.OptBool("add-storage")),
	}
	if name == "" {
		name = cephFSDefaultName
	}
	upid, node, err := cephWrite(h, c, clusterID, func(px *proxmox.Client, ctx context.Context, node string) (string, error) {
		return px.CreateCephFS(ctx, node, params)
	})
	if err != nil {
		return err
	}
	extra := map[string]any{}
	if params.PGNum != nil {
		extra["pg_num"] = *params.PGNum
	}
	if params.AddStorage != nil {
		extra["add_storage"] = *params.AddStorage
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: clusterID, Node: node, ResourceType: "ceph_fs", ResourceID: name, ResourceName: name,
		Action: "fs_create", UPID: upid, Description: fmt.Sprintf("Create CephFS %s on %s", name, node), Extra: extra,
	})
	return c.Status(fiber.StatusAccepted).JSON(cephFSActionResponse{Status: "dispatched", Name: name, Node: node, UPID: upid})
}

// DestroyFS handles DELETE /api/v1/clusters/:cluster_id/ceph/fs/:name. It is
// API-only, as in Proxmox's GUI (pve-manager 9.1.18 has the route).
func (h *CephHandler) DestroyFS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	// Decoded as DeletePool's pool name is: the segment arrives percent-encoded.
	name, err := accessParam(p.String("name"), "file system name")
	if err != nil {
		return err
	}
	params := proxmox.CephFSDestroyParams{
		RemoveStorages: optBoolPtr(p.OptBool("remove-storages")),
		RemovePools:    optBoolPtr(p.OptBool("remove-pools")),
	}
	// Proxmox looks for an enabled cephfs storage only when remove-storages is
	// set; without it remove-pools would take the pools from under one.
	if params.RemoveStorages == nil || !*params.RemoveStorages {
		if err := h.refuseWhileStorageUsesFS(c, clusterID, name); err != nil {
			return err
		}
	}
	upid, node, err := cephWrite(h, c, clusterID, func(px *proxmox.Client, ctx context.Context, node string) (string, error) {
		return px.DestroyCephFS(ctx, node, name, params)
	})
	if err != nil {
		return err
	}
	extra := map[string]any{}
	if params.RemoveStorages != nil {
		extra["remove_storages"] = *params.RemoveStorages
	}
	if params.RemovePools != nil {
		extra["remove_pools"] = *params.RemovePools
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: clusterID, Node: node, ResourceType: "ceph_fs", ResourceID: name, ResourceName: name,
		Action: "fs_destroy", UPID: upid, Description: fmt.Sprintf("Destroy CephFS %s on %s", name, node), Extra: extra,
	})
	return c.Status(fiber.StatusAccepted).JSON(cephFSActionResponse{Status: "dispatched", Name: name, Node: node, UPID: upid})
}

type cephFSActionResponse struct {
	Status string `json:"status"`
	Name   string `json:"name"`
	Node   string `json:"node"`
	UPID   string `json:"upid"`
}

// refuseWhileStorageUsesFS answers 409 while an enabled cephfs storage uses the
// file system: one whose fs-name is it, or with none, which mounts the default
// file system (not told apart from this one, so counted).
func (h *CephHandler) refuseWhileStorageUsesFS(c fiber.Ctx, clusterID uuid.UUID, name string) error {
	cfgs, err := cephRead(h, c, clusterID, func(px *proxmox.Client, ctx context.Context, _ string) ([]proxmox.StorageConfig, error) {
		return px.ListStorageConfigs(ctx)
	})
	if err != nil {
		return err
	}
	for _, cfg := range cfgs {
		if cfg.Type == "cephfs" && cfg.Disable == 0 && (cfg.FSName == name || cfg.FSName == "") {
			return fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
				"The enabled storage %q uses this CephFS. Disable and unmount it first, or also set remove-storages. Nothing was done.", cfg.Storage))
		}
	}
	return nil
}
