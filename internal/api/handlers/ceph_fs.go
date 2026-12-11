package handlers

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"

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
