package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// cephServiceKind is one of the three daemon types whose single daemons can be
// started, stopped and restarted from the Monitors and CephFS views. OSDs have
// their own routes (ceph_osd.go); whole-node and whole-type actions are not
// offered (Proxmox's GUI offers none; EB's restart-bulk is the guarded way).
type cephServiceKind struct {
	daemon string // the service type: "mon", "mgr", "mds"
	noun   string // for messages
	// asksCeph: stopping or restarting one asks Ceph's cmd-safety first, as
	// Proxmox's console does for a monitor or a metadata server (a manager has
	// no such question).
	asksCeph bool
	// standbyRule: stopping or restarting the active one needs a standby to
	// fail over to (Proxmox's is_safe_to_stop for a manager, Services.pm).
	standbyRule bool
}

var (
	cephMonKind = cephServiceKind{daemon: "mon", noun: "monitor", asksCeph: true}
	cephMgrKind = cephServiceKind{daemon: "mgr", noun: "manager", standbyRule: true}
	cephMDSKind = cephServiceKind{daemon: "mds", noun: "metadata server", asksCeph: true}
)

// cephDaemonRow is what a service action needs of a list row.
type cephDaemonRow struct{ name, host, state string }

type cephMgrResponse struct {
	Name             string `json:"name"`
	Addr             string `json:"addr"`
	Host             string `json:"host"`
	State            string `json:"state,omitempty"`
	CephVersion      string `json:"ceph_version,omitempty"`
	CephVersionShort string `json:"ceph_version_short,omitempty"`
	Service          bool   `json:"service"`
	DirExists        bool   `json:"direxists"`
}

type cephMDSResponse struct {
	cephMgrResponse
	Rank          *int   `json:"rank,omitempty"`
	StandbyReplay bool   `json:"standby_replay"`
	FSName        string `json:"fs_name,omitempty"`
}

type cephServiceActionResponse struct {
	Status  string `json:"status"`
	Service string `json:"service"`
	Action  string `json:"action"`
	Node    string `json:"node,omitempty"`
	UPID    string `json:"upid,omitempty"`
}

// ListManagers handles GET /api/v1/clusters/:cluster_id/ceph/managers
func (h *CephHandler) ListManagers(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	mgrs, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephManagers)
	if err != nil {
		return err
	}
	resp := make([]cephMgrResponse, len(mgrs))
	for i, m := range mgrs {
		resp[i] = cephMgrResponse{Name: m.Name, Addr: m.Addr, Host: m.Host, State: m.State,
			CephVersion: m.CephVersion, CephVersionShort: m.CephVersionShort,
			Service: bool(m.Service), DirExists: bool(m.DirExists)}
	}
	return RespondItems(c, resp)
}

// ListMDS handles GET /api/v1/clusters/:cluster_id/ceph/mds
func (h *CephHandler) ListMDS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	servers, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephMDS)
	if err != nil {
		return err
	}
	resp := make([]cephMDSResponse, len(servers))
	for i, m := range servers {
		resp[i] = cephMDSResponse{
			cephMgrResponse: cephMgrResponse{Name: m.Name, Addr: m.Addr, Host: m.Host, State: m.State,
				CephVersion: m.CephVersion, CephVersionShort: m.CephVersionShort,
				Service: bool(m.Service), DirExists: bool(m.DirExists)},
			Rank:          flexIntPtr(m.Rank),
			StandbyReplay: bool(m.StandbyReplay),
			FSName:        m.FSName,
		}
	}
	return RespondItems(c, resp)
}

// The nine per-daemon routes: POST /clusters/:cluster_id/ceph/{monitors|managers|mds}/:name/{start|stop|restart}.
// Only a monitor's and a metadata server's stop and restart declare (and read) override_ceph_safety.
// Each kind files its own audit rows in its own function, with the resource type
// written out, which is how the History guards read them.
func (h *CephHandler) StartMonitor(c fiber.Ctx, p *apischema.Params) error {
	return h.runMonitorAction(c, p, "start", false)
}
func (h *CephHandler) StopMonitor(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.runMonitorAction(c, p, "stop", override)
}
func (h *CephHandler) RestartMonitor(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.runMonitorAction(c, p, "restart", override)
}
func (h *CephHandler) StartManager(c fiber.Ctx, p *apischema.Params) error {
	return h.runManagerAction(c, p, "start", false)
}
func (h *CephHandler) StopManager(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.runManagerAction(c, p, "stop", override)
}
func (h *CephHandler) RestartManager(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.runManagerAction(c, p, "restart", override)
}
func (h *CephHandler) StartMDS(c fiber.Ctx, p *apischema.Params) error {
	return h.runMDSAction(c, p, "start", false)
}
func (h *CephHandler) StopMDS(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.runMDSAction(c, p, "stop", override)
}
func (h *CephHandler) RestartMDS(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.runMDSAction(c, p, "restart", override)
}

// cephDaemonList reads the daemons of one kind as plain rows, through the walk.
func (h *CephHandler) cephDaemonList(c fiber.Ctx, clusterID uuid.UUID, kind cephServiceKind) ([]cephDaemonRow, *proxmox.Client, error) {
	var op func(*proxmox.Client, context.Context, string) ([]cephDaemonRow, error)
	switch kind.daemon {
	case "mon":
		op = func(cl *proxmox.Client, ctx context.Context, node string) ([]cephDaemonRow, error) {
			rows, err := cl.GetCephMonitors(ctx, node)
			out := make([]cephDaemonRow, len(rows))
			for i, r := range rows {
				out[i] = cephDaemonRow{r.Name, r.Host, r.State}
			}
			return out, err
		}
	case "mgr":
		op = func(cl *proxmox.Client, ctx context.Context, node string) ([]cephDaemonRow, error) {
			rows, err := cl.GetCephManagers(ctx, node)
			out := make([]cephDaemonRow, len(rows))
			for i, r := range rows {
				out[i] = cephDaemonRow{r.Name, r.Host, r.State}
			}
			return out, err
		}
	default:
		op = func(cl *proxmox.Client, ctx context.Context, node string) ([]cephDaemonRow, error) {
			rows, err := cl.GetCephMDS(ctx, node)
			out := make([]cephDaemonRow, len(rows))
			for i, r := range rows {
				out[i] = cephDaemonRow{r.Name, r.Host, r.State}
			}
			return out, err
		}
	}
	rows, client, _, err := cephWalk(h, c, clusterID, false, op)
	return rows, client, err
}

// cephServicePlan is one daemon action resolved and cleared to send.
type cephServicePlan struct {
	clusterID uuid.UUID
	client    *proxmox.Client
	node      string
	name      string // the daemon's id
	service   string // type.id
	action    string
	extra     map[string]any // audit detail
}

// overridden reports whether the caller's override_ceph_safety was used.
func (pl *cephServicePlan) overridden() bool { return pl.extra["ceph_safety_override"] == true }

// failureDetails is the audit detail of a used override whose dispatch failed.
func (pl *cephServicePlan) failureDetails() json.RawMessage {
	pl.extra["failed"] = true
	details, _ := json.Marshal(pl.extra)
	return details
}

func (pl *cephServicePlan) respond(c fiber.Ctx, upid string) error {
	return c.JSON(cephServiceActionResponse{Status: "dispatched", Service: pl.service, Action: pl.action, Node: pl.node, UPID: upid})
}

func (pl *cephServicePlan) description() string {
	// As the collector words the same task: "Stop Ceph MON pve-01".
	return fmt.Sprintf("%s Ceph %s %s on %s", actionVerb(pl.action), strings.ToUpper(pl.service[:3]), pl.name, pl.node)
}

func (h *CephHandler) runMonitorAction(c fiber.Ctx, p *apischema.Params, action string, override bool) error {
	pl, err := h.planCephService(c, p, cephMonKind, action, override)
	if err != nil {
		return err
	}
	upid, err := pl.client.CephServiceAction(c.Context(), pl.node, pl.service, action)
	if err != nil {
		// A used override is never unrecorded, even when the dispatch failed,
		// and under its own action so it does not read as a stop that happened.
		if pl.overridden() {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(pl.clusterID), "ceph_mon", pl.name, "mon_"+action+"_failed", pl.failureDetails())
		}
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: pl.clusterID, Node: pl.node, ResourceType: "ceph_mon", ResourceID: pl.name, ResourceName: pl.service,
		Action: "mon_" + action, UPID: upid, Description: pl.description(), Extra: pl.extra,
	})
	return pl.respond(c, upid)
}

func (h *CephHandler) runManagerAction(c fiber.Ctx, p *apischema.Params, action string, override bool) error {
	pl, err := h.planCephService(c, p, cephMgrKind, action, override)
	if err != nil {
		return err
	}
	upid, err := pl.client.CephServiceAction(c.Context(), pl.node, pl.service, action)
	if err != nil {
		if pl.overridden() {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(pl.clusterID), "ceph_mgr", pl.name, "mgr_"+action+"_failed", pl.failureDetails())
		}
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: pl.clusterID, Node: pl.node, ResourceType: "ceph_mgr", ResourceID: pl.name, ResourceName: pl.service,
		Action: "mgr_" + action, UPID: upid, Description: pl.description(), Extra: pl.extra,
	})
	return pl.respond(c, upid)
}

func (h *CephHandler) runMDSAction(c fiber.Ctx, p *apischema.Params, action string, override bool) error {
	pl, err := h.planCephService(c, p, cephMDSKind, action, override)
	if err != nil {
		return err
	}
	upid, err := pl.client.CephServiceAction(c.Context(), pl.node, pl.service, action)
	if err != nil {
		if pl.overridden() {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(pl.clusterID), "ceph_mds", pl.name, "mds_"+action+"_failed", pl.failureDetails())
		}
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID: pl.clusterID, Node: pl.node, ResourceType: "ceph_mds", ResourceID: pl.name, ResourceName: pl.service,
		Action: "mds_" + action, UPID: upid, Description: pl.description(), Extra: pl.extra,
	})
	return pl.respond(c, upid)
}

// planCephService resolves one monitor, manager or metadata server action. The
// daemon is found in Ceph's own list first, so a name that is not one is a 404
// and its host is checked against the cluster's nodes before it reaches a path.
// A stop or restart of a monitor or metadata server asks Ceph whether that is
// safe (the last monitor, the last active metadata server); an answer of no, or
// no answer, needs override (the caller's override_ceph_safety), which the audit
// row records.
func (h *CephHandler) planCephService(c fiber.Ctx, p *apischema.Params, kind cephServiceKind, action string, override bool) (*cephServicePlan, error) {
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
	var report cephSafetyReport
	if action == "stop" || action == "restart" {
		switch {
		case kind.asksCeph:
			report = askDaemonSafety(c.Context(), client, node, kind.daemon, name, target.state == "stopped", action)
		case kind.standbyRule && target.state == "active" && !slices.ContainsFunc(rows, func(r cephDaemonRow) bool { return r.state == "standby" }):
			report = cephSafetyReport{Asked: true, Status: "no standby mgr available for failover, would cause mgr outage"}
		}
	}
	if report.Asked && (report.Error != "" || !report.Safe) {
		if !override {
			return nil, cephDaemonSafetyRefusal(service, action, report)
		}
		extra["ceph_safety_override"] = true
		extra["ceph_safe"] = report.Safe && report.Error == ""
		extra["ceph_status"] = auditSafe(report.Status)
		if report.Error != "" {
			extra["ceph_status"] = "Ceph could not be asked"
		}
	}
	return &cephServicePlan{clusterID: clusterID, client: client, node: node, name: name, service: service, action: action, extra: extra}, nil
}
