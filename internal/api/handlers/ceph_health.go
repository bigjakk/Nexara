package handlers

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// CephNotInstalledCode is the error slug of a Ceph route whose answering node
// runs no Ceph, so the SPA can tell it from any other 409.
const CephNotInstalledCode = "ceph_not_installed"

// cephNotInstalledError is the answer for "binary not installed" of a route the
// API node alone answers: 409, since the cluster's state, not the request or the
// gateway, is what refuses it.
func cephNotInstalledError() error {
	return slugError{slug: CephNotInstalledCode, err: fiber.NewError(fiber.StatusConflict,
		"The cluster's API node has no Ceph, so there is nothing to read or change through it")}
}

// cephWalkNotInstalledError is the same 409 and slug for a /nodes walk
// (cephWalk): every member it could reach said "binary not installed".
func cephWalkNotInstalledError() error {
	return slugError{slug: CephNotInstalledCode, err: fiber.NewError(fiber.StatusConflict,
		"No reachable member of the cluster runs Ceph, so there is nothing to read or change through it")}
}

// cephClusterError maps an error of a /cluster/ceph route. Those routes are
// answered by the node behind the API address only, so one without Ceph says
// "binary not installed" though another member runs it. A /nodes walk, which
// asks the members in turn, ends in cephWalkNotInstalledError instead.
func cephClusterError(err error) error {
	if proxmox.IsCephNotInstalled(err) {
		return cephNotInstalledError()
	}
	return mapProxmoxError(err)
}

// SetHealthMute handles PUT /api/v1/clusters/:cluster_id/ceph/health-mute/:code.
// Proxmox answers it at once with no task, so it is audited with AuditLog.
func (h *CephHandler) SetHealthMute(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	code := p.String("code")
	mute := p.Bool("value")
	ttl, sticky := p.String("ttl"), p.Bool("sticky")

	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := px.SetCephHealthMute(c.Context(), code, mute, ttl, sticky); err != nil {
		return cephClusterError(err)
	}

	action, detail := "health_unmuted", map[string]any{}
	if mute {
		action = "health_muted"
		detail["ttl"], detail["sticky"] = ttl, sticky
	}
	details, _ := json.Marshal(detail)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ceph_health", code, action, details)
	return c.JSON(map[string]any{"status": "applied", "code": code, "muted": mute})
}

// cephFlagsResponse is GET /ceph/flags: the global flags the answering node
// lists, and for a caller who may see rolling updates whether one is running
// on the cluster, which holds noout itself.
type cephFlagsResponse struct {
	Flags                []proxmox.CephFlag `json:"flags"`
	RollingUpdateRunning *bool              `json:"rolling_update_running,omitempty"`
}

// GetFlags handles GET /api/v1/clusters/:cluster_id/ceph/flags.
func (h *CephHandler) GetFlags(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	flags, err := px.GetCephFlags(c.Context())
	if err != nil {
		return cephClusterError(err)
	}
	if flags == nil {
		flags = []proxmox.CephFlag{}
	}
	out := cephFlagsResponse{Flags: flags}
	// A job's existence is the rolling-update permission's to tell.
	if may, err := hasClusterPerm(c, "view", "rolling_update", clusterID); err != nil {
		return err
	} else if may {
		running, err := h.queries.HasRunningJobForCluster(c.Context(), clusterID)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to read rolling update state")
		}
		out.RollingUpdateRunning = &running
	}
	return c.JSON(out)
}

// SetFlags handles PUT /api/v1/clusters/:cluster_id/ceph/flags. Only the flags
// the body names are sent, so a flag the dialog never showed (a noout a rolling
// update set meanwhile) is left as it is.
func (h *CephHandler) SetFlags(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	flags := map[string]bool{}
	var set, unset []string
	for _, name := range proxmox.CephOSDFlagNames {
		if value, supplied := p.OptBool(name); supplied {
			flags[name] = value
			if value {
				set = append(set, name)
			} else {
				unset = append(unset, name)
			}
		}
	}
	if len(flags) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Name at least one flag to set or unset")
	}

	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := px.SetCephFlags(c.Context(), flags)
	if err != nil {
		return cephClusterError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         extractNodeFromUPID(upid),
		ResourceType: "ceph_osd",
		ResourceID:   "flags",
		ResourceName: "Ceph global flags",
		Action:       "osd_flags_set",
		UPID:         upid,
		Description:  "Set Ceph global OSD flags",
		Extra:        map[string]any{"set": set, "unset": unset},
	})
	return c.Status(fiber.StatusAccepted).JSON(map[string]any{"status": "dispatched", "upid": upid})
}
