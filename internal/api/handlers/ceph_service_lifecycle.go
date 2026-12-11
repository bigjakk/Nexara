package handlers

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// The six lifecycle routes: POST /clusters/:cluster_id/ceph/{monitors|managers|mds}
// create a daemon on a node, DELETE …/:name destroys one on its host. Like the
// start, stop and restart routes (ceph_services.go) each kind files its own
// audit rows with the resource type written out, under the identity the
// collector files the same Proxmox task under (task_mapping.go).

// monTaskWindow bounds how long a running monitor task row counts: a task whose
// node vanished stays "running" in task_history for a day, and must not block
// every later monitor create or destroy.
const monTaskWindow = 15 * time.Minute

// monTaskLocks holds one mutex per cluster, taken from the running-task check
// until TrackTask has recorded the new task, so two requests of this process
// cannot both pass the check. Replicas can still race, as Proxmox itself does.
var monTaskLocks sync.Map

// lockMonTasks answers 409 while another monitor create or destroy that Nexara
// tracked on the cluster started within monTaskWindow and still runs (two
// destroys can each pass Ceph's ok-to-rm against the same monitor map and so
// leave no quorum). On success the caller holds the cluster's lock and must
// call the returned unlock after TrackTask.
func (h *CephHandler) lockMonTasks(c fiber.Ctx, clusterID uuid.UUID) (unlock func(), err error) {
	m, _ := monTaskLocks.LoadOrStore(clusterID, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	running, err := h.queries.ListRunningTaskHistoryByCluster(c.Context(), clusterID)
	if err != nil {
		mu.Unlock()
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to check for a running monitor task")
	}
	for _, t := range running {
		if (t.TaskType == "cephcreatemon" || t.TaskType == "cephdestroymon") && time.Since(t.StartedAt) < monTaskWindow {
			mu.Unlock()
			return nil, fiber.NewError(fiber.StatusConflict,
				"Another monitor create or destroy is still running on this cluster. Wait for it to finish, then try again.")
		}
	}
	return mu.Unlock, nil
}

// cephCreateTarget is a create request read: the node it is for (the registry
// has already checked it is a node of the cluster) and the daemon's id, which
// Proxmox defaults to the node's name.
func cephCreateTarget(p *apischema.Params, kind cephServiceKind) (clusterID uuid.UUID, node, id string, err error) {
	cid, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return uuid.Nil, "", "", err
	}
	node = p.String("node")
	id = node
	if v, ok := p.OptString("name"); ok && v != "" {
		id = v
	}
	// MDS.pm createmds: checked before the worker is forked.
	if kind.daemon == "mds" && id[0] >= '0' && id[0] <= '9' {
		return uuid.Nil, "", "", fiber.NewError(fiber.StatusBadRequest, "ID of the MDS cannot start with a number")
	}
	return cid, node, id, nil
}

func (h *CephHandler) CreateMonitor(c fiber.Ctx, p *apischema.Params) error {
	clusterID, node, id, err := cephCreateTarget(p, cephMonKind)
	if err != nil {
		return err
	}
	unlock, err := h.lockMonTasks(c, clusterID)
	if err != nil {
		return err
	}
	defer unlock()
	client, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	address, _ := p.OptString("mon-address")
	upid, err := client.CreateCephService(c.Context(), node, "mon", id, address)
	if err != nil {
		return mapProxmoxError(err)
	}
	extra := map[string]any{"service": "mon." + id}
	if address != "" {
		extra["mon_address"] = address
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: clusterID, Node: node, ResourceType: "ceph_mon", ResourceID: id, ResourceName: "mon." + id,
		Action: "mon_create", UPID: upid, Description: fmt.Sprintf("Create Ceph MON %s on %s", id, node), Extra: extra,
	})
	return respondCephLifecycle(c, "mon."+id, "create", node, upid)
}

func (h *CephHandler) CreateManager(c fiber.Ctx, p *apischema.Params) error {
	clusterID, node, id, err := cephCreateTarget(p, cephMgrKind)
	if err != nil {
		return err
	}
	client, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := client.CreateCephService(c.Context(), node, "mgr", id, "")
	if err != nil {
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: clusterID, Node: node, ResourceType: "ceph_mgr", ResourceID: id, ResourceName: "mgr." + id,
		Action: "mgr_create", UPID: upid, Description: fmt.Sprintf("Create Ceph MGR %s on %s", id, node),
		Extra: map[string]any{"service": "mgr." + id},
	})
	return respondCephLifecycle(c, "mgr."+id, "create", node, upid)
}

func (h *CephHandler) CreateMDS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, node, id, err := cephCreateTarget(p, cephMDSKind)
	if err != nil {
		return err
	}
	client, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := client.CreateCephService(c.Context(), node, "mds", id, "")
	if err != nil {
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: clusterID, Node: node, ResourceType: "ceph_mds", ResourceID: id, ResourceName: "mds." + id,
		Action: "mds_create", UPID: upid, Description: fmt.Sprintf("Create Ceph MDS %s on %s", id, node),
		Extra: map[string]any{"service": "mds." + id},
	})
	return respondCephLifecycle(c, "mds."+id, "create", node, upid)
}

func (h *CephHandler) DestroyMonitor(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	pl, err := h.planCephDestroy(c, p, cephMonKind, override)
	if err != nil {
		return err
	}
	unlock, err := h.lockMonTasks(c, pl.clusterID)
	if err != nil {
		return err
	}
	defer unlock()
	upid, err := pl.client.DestroyCephService(c.Context(), pl.node, "mon", pl.name)
	if err != nil {
		if pl.overridden() {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(pl.clusterID), "ceph_mon", pl.name, "mon_destroy_failed", pl.failureDetails())
		}
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: pl.clusterID, Node: pl.node, ResourceType: "ceph_mon", ResourceID: pl.name, ResourceName: pl.service,
		Action: "mon_destroy", UPID: upid, Description: "Destroy Ceph MON " + pl.name + " on " + pl.node, Extra: pl.extra,
	})
	return respondCephLifecycle(c, pl.service, "destroy", pl.node, upid)
}

func (h *CephHandler) DestroyManager(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	pl, err := h.planCephDestroy(c, p, cephMgrKind, override)
	if err != nil {
		return err
	}
	upid, err := pl.client.DestroyCephService(c.Context(), pl.node, "mgr", pl.name)
	if err != nil {
		if pl.overridden() {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(pl.clusterID), "ceph_mgr", pl.name, "mgr_destroy_failed", pl.failureDetails())
		}
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: pl.clusterID, Node: pl.node, ResourceType: "ceph_mgr", ResourceID: pl.name, ResourceName: pl.service,
		Action: "mgr_destroy", UPID: upid, Description: "Destroy Ceph MGR " + pl.name + " on " + pl.node, Extra: pl.extra,
	})
	return respondCephLifecycle(c, pl.service, "destroy", pl.node, upid)
}

func (h *CephHandler) DestroyMDS(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	pl, err := h.planCephDestroy(c, p, cephMDSKind, override)
	if err != nil {
		return err
	}
	upid, err := pl.client.DestroyCephService(c.Context(), pl.node, "mds", pl.name)
	if err != nil {
		if pl.overridden() {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(pl.clusterID), "ceph_mds", pl.name, "mds_destroy_failed", pl.failureDetails())
		}
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: pl.clusterID, Node: pl.node, ResourceType: "ceph_mds", ResourceID: pl.name, ResourceName: pl.service,
		Action: "mds_destroy", UPID: upid, Description: "Destroy Ceph MDS " + pl.name + " on " + pl.node, Extra: pl.extra,
	})
	return respondCephLifecycle(c, pl.service, "destroy", pl.node, upid)
}

// 202, as a pool's create and destroy: Proxmox does the work in a task.
func respondCephLifecycle(c fiber.Ctx, service, action, node, upid string) error {
	return c.Status(fiber.StatusAccepted).JSON(cephServiceActionResponse{
		Status: "dispatched", Service: service, Action: action, Node: node, UPID: upid})
}

// planCephDestroy resolves one daemon to destroy as planCephService does for an
// action: found in Ceph's own list first (404), its host checked against the
// cluster's nodes. Destroying a monitor asks Ceph's cmd-safety with action
// destroy, as Proxmox's GUI does (ServiceList.js), and a "not safe" or an
// unanswered question needs override_ceph_safety, which the audit row records.
// Proxmox itself still refuses to remove the last monitor, whatever this says.
func (h *CephHandler) planCephDestroy(c fiber.Ctx, p *apischema.Params, kind cephServiceKind, override bool) (*cephServicePlan, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return nil, err
	}
	name := p.String("name")
	service := kind.daemon + "." + name
	rows, client, err := h.cephDaemonList(c, clusterID, kind)
	if err != nil {
		return nil, err
	}
	var target *cephDaemonRow
	for i := range rows {
		if rows[i].name == name {
			target = &rows[i]
			break
		}
	}
	if target == nil {
		return nil, fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("Ceph %s %s not found in this cluster", kind.noun, name))
	}
	node, err := h.cephDaemonHost(c, clusterID, service, target.host)
	if err != nil {
		return nil, err
	}
	extra := map[string]any{"service": service}
	// Proxmox's destroy_mds and destroy_mgr begin by stopping the daemon, so
	// each is asked what its Stop is asked; a monitor is asked about the destroy.
	var report cephSafetyReport
	switch kind.daemon {
	case "mon":
		report = askCmdSafety(c.Context(), client, node, "mon", name, "destroy")
	case "mds":
		report = askDaemonSafety(c.Context(), client, node, "mds", name, target.state == "stopped", "stop")
	case "mgr":
		if target.state == "active" && !slices.ContainsFunc(rows, func(r cephDaemonRow) bool { return r.state == "standby" }) {
			report = cephSafetyReport{Asked: true, Status: "no standby mgr available for failover, would cause mgr outage"}
		}
	}
	if report.Asked && (report.Error != "" || !report.Safe) {
		if !override {
			return nil, cephDaemonSafetyRefusal(service, "destroy", report)
		}
		extra["ceph_safety_override"] = true
		extra["ceph_safe"] = report.Safe && report.Error == ""
		extra["ceph_status"] = auditSafe(report.Status)
		if report.Error != "" {
			extra["ceph_status"] = "Ceph could not be asked"
		}
	}
	return &cephServicePlan{clusterID: clusterID, client: client, node: node, name: name, service: service, action: "destroy", extra: extra}, nil
}
