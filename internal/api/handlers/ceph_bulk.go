package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// cephBulkPlan is a bulk restart resolved and ready to send.
type cephBulkPlan struct {
	clusterID uuid.UUID
	req       proxmox.CephBulkRestart
	node      string // the node of the node form; empty for the cluster form
}

// readCephBulk reads the parameters both forms declare.
func readCephBulk(p *apischema.Params) (cephBulkPlan, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return cephBulkPlan{}, err
	}
	req := proxmox.CephBulkRestart{ServiceType: "osd"}
	if v, supplied := p.OptInt("timeout"); supplied {
		req.Timeout = int(v)
	}
	req.DryRun = p.Bool("dry_run")
	req.Force, _ = p.OptBool("force")
	req.OnlyOutdated, _ = p.OptBool("only_outdated")
	return cephBulkPlan{clusterID: clusterID, req: req}, nil
}

// RestartBulkCluster handles POST /api/v1/clusters/:cluster_id/ceph/restart-bulk.
// Proxmox answers it on the node behind the cluster's API address only, as it
// does the other /cluster/ceph routes.
func (h *CephHandler) RestartBulkCluster(c fiber.Ctx, p *apischema.Params) error {
	pl, err := readCephBulk(p)
	if err != nil {
		return err
	}
	pl.req.ServiceType = p.String("service_type")
	return h.restartBulk(c, pl)
}

// RestartBulkNode handles POST /api/v1/clusters/:cluster_id/ceph/nodes/:node_name/restart-bulk.
func (h *CephHandler) RestartBulkNode(c fiber.Ctx, p *apischema.Params) error {
	pl, err := readCephBulk(p)
	if err != nil {
		return err
	}
	pl.node = p.String("node_name")
	if v, supplied := p.OptBool("set_noout"); supplied {
		pl.req.SetNoout = &v
	}
	pl.req.Resume, _ = p.OptBool("resume")
	if pl.req.Resume && !pl.req.DryRun && !pl.req.Force {
		return fiber.NewError(fiber.StatusBadRequest, "resume skips Proxmox's entry health check, as force does for warnings: send force=true with it")
	}
	return h.restartBulk(c, pl)
}

// restartBulk sends the plan to Proxmox's cluster form, or its node form when
// the plan names a node, and files the task.
func (h *CephHandler) restartBulk(c fiber.Ctx, pl cephBulkPlan) error {
	nodeForm := pl.node != ""
	if pl.req.OnlyOutdated && pl.req.ServiceType != "osd" {
		return fiber.NewError(fiber.StatusBadRequest, "only_outdated is supported with service_type osd only")
	}
	px, err := h.createProxmoxClient(c, pl.clusterID)
	if err != nil {
		return err
	}
	extra := map[string]any{"dry_run": pl.req.DryRun, "force": pl.req.Force}
	if pl.req.OnlyOutdated {
		extra["only_outdated"] = true
	}
	if pl.req.Timeout != 0 {
		extra["timeout"] = pl.req.Timeout
	}
	if nodeForm {
		extra["resume"] = pl.req.Resume
		if pl.req.SetNoout != nil {
			extra["set_noout"] = *pl.req.SetNoout
		}
	}
	if !pl.req.DryRun {
		// A dry run and a resume skip Proxmox's entry health check: what it would
		// have judged is on the record, with the checks no force steps past.
		extra["health_at_dispatch"] = healthAtDispatch(c.Context(), px)
		if pl.req.Resume {
			extra["entry_health_check"] = "skipped (resume)"
		}
	}
	var upid string
	id := "cluster"
	if nodeForm {
		id = pl.node
		upid, err = px.CephRestartBulkNode(c.Context(), pl.node, pl.req)
		if err != nil {
			err = mapProxmoxError(err)
		}
	} else {
		upid, err = px.CephRestartBulkCluster(c.Context(), pl.req)
		if err != nil {
			err = cephClusterError(err)
		}
	}
	cid := pl.clusterID
	if err != nil {
		// A forced run that Proxmox refused is still on the record, under its own action.
		if pl.req.Force && !pl.req.DryRun {
			extra["failed"] = true
			details, _ := json.Marshal(extra)
			failed := pl.req.ServiceType + "_bulk_restart_failed"
			switch pl.req.ServiceType {
			case "mon":
				AuditLog(c, h.queries, h.eventPub, ClusterUUID(cid), "ceph_mon", id, failed, details)
			case "mgr":
				AuditLog(c, h.queries, h.eventPub, ClusterUUID(cid), "ceph_mgr", id, failed, details)
			case "mds":
				AuditLog(c, h.queries, h.eventPub, ClusterUUID(cid), "ceph_mds", id, failed, details)
			default:
				AuditLog(c, h.queries, h.eventPub, ClusterUUID(cid), "ceph_osd", id, failed, details)
			}
		}
		return err
	}
	node := pl.node
	if !nodeForm {
		node = extractNodeFromUPID(upid)
	}

	name := "Ceph " + pl.req.ServiceType + " bulk restart"
	action := pl.req.ServiceType + "_bulk_restart"
	if pl.req.DryRun {
		action += "_dry_run"
	}
	desc := fmt.Sprintf("Rolling restart of Ceph %s daemons (%s)", pl.req.ServiceType, id)
	if pl.req.DryRun {
		desc += ", dry run"
	}
	switch pl.req.ServiceType {
	case "mon":
		TrackTask(c, h.queries, h.eventPub, TrackTaskParams{ClusterID: cid, Node: node, ResourceType: "ceph_mon", ResourceID: id,
			ResourceName: name, Action: action, UPID: upid, Description: desc, Extra: extra})
	case "mgr":
		TrackTask(c, h.queries, h.eventPub, TrackTaskParams{ClusterID: cid, Node: node, ResourceType: "ceph_mgr", ResourceID: id,
			ResourceName: name, Action: action, UPID: upid, Description: desc, Extra: extra})
	case "mds":
		TrackTask(c, h.queries, h.eventPub, TrackTaskParams{ClusterID: cid, Node: node, ResourceType: "ceph_mds", ResourceID: id,
			ResourceName: name, Action: action, UPID: upid, Description: desc, Extra: extra})
	default:
		TrackTask(c, h.queries, h.eventPub, TrackTaskParams{ClusterID: cid, Node: node, ResourceType: "ceph_osd", ResourceID: id,
			ResourceName: name, Action: action, UPID: upid, Description: desc, Extra: extra})
	}
	return c.Status(fiber.StatusAccepted).JSON(map[string]any{
		"status": "dispatched", "service_type": pl.req.ServiceType, "dry_run": pl.req.DryRun, "upid": upid,
	})
}

// healthAtDispatch is the HEALTH_ERR checks Ceph reports as a rolling restart
// is sent, muted ones marked: the entry check judges the same, and no force
// steps past them. "unreadable" when the status could not be read.
func healthAtDispatch(ctx context.Context, px *proxmox.Client) any {
	status, err := px.GetClusterCephStatus(ctx)
	if err != nil || status == nil {
		return "unreadable"
	}
	errs := []string{}
	for code, check := range status.Health.Checks {
		if check.Severity != "HEALTH_ERR" {
			continue
		}
		if bool(check.Muted) {
			code += " (muted)"
		}
		errs = append(errs, code)
	}
	sort.Strings(errs)
	return errs
}
