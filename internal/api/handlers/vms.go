package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/singleflight"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
	"github.com/bigjakk/nexara/internal/redact"
)

// VMHandler handles VM CRUD and lifecycle endpoints.
type VMHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
	// blockJobs shares one monitor read among the requests for a VM's block
	// jobs that arrive while it runs (see GetBlockJobs).
	blockJobs singleflight.Group
	// sendKeys keeps SendVMKey's audit to one row per user, guest and minute.
	sendKeys minuteGate
	// keyGate is the cross-replica form of sendKeys (SetSendKeyGate); nil keeps the
	// in-process gate alone.
	keyGate setNXer
}

// NewVMHandler creates a new VM handler.
func NewVMHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *VMHandler {
	return &VMHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

type vmResponse struct {
	ID           uuid.UUID `json:"id"`
	ClusterID    uuid.UUID `json:"cluster_id"`
	NodeID       uuid.UUID `json:"node_id"`
	Vmid         int32     `json:"vmid"`
	Name         string    `json:"name"`
	Type         string    `json:"type"`
	Status       string    `json:"status"`
	CPUCount     int32     `json:"cpu_count"`
	MemTotal     int64     `json:"mem_total"`
	DiskTotal    int64     `json:"disk_total"`
	Uptime       int64     `json:"uptime"`
	Template     bool      `json:"template"`
	Tags         string    `json:"tags"`
	HaState      string    `json:"ha_state"`
	Pool         string    `json:"pool"`
	OSType       string    `json:"ostype"`
	ConfigOSType string    `json:"config_ostype"`

	// RunState is QEMU's halted state for a VM whose status is "running"
	// (io-error, suspended (S3 sleep), watchdog, guest-panicked, shutdown,
	// internal-error, debug), "" otherwise.
	RunState string `json:"run_state"`

	// LockState is the guest config's Proxmox lock ("backup", "migrate", ...),
	// "" when none: "suspended" on a stopped VM is one hibernated to disk.
	LockState string `json:"lock_state"`

	// UID and RTime are Proxmox VE 9.3's guest identity: the uid Proxmox keeps
	// across restores and migrations, and when the guest got it in this
	// cluster (ms since the epoch); "" and 0 until reported.
	UID   string `json:"uid"`
	RTime int64  `json:"rtime"`

	LastSeenAt time.Time `json:"last_seen_at"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func toVMResponse(v db.Vm) vmResponse {
	return vmResponse{
		ID:           v.ID,
		ClusterID:    v.ClusterID,
		NodeID:       v.NodeID,
		Vmid:         v.Vmid,
		Name:         v.Name,
		Type:         v.Type,
		Status:       v.Status,
		RunState:     v.RunState,
		LockState:    v.LockState,
		CPUCount:     v.CpuCount,
		MemTotal:     v.MemTotal,
		DiskTotal:    v.DiskTotal,
		Uptime:       v.Uptime,
		Template:     v.Template,
		Tags:         v.Tags,
		HaState:      v.HaState,
		Pool:         v.Pool,
		OSType:       v.Ostype,
		ConfigOSType: v.ConfigOstype,
		UID:          v.Uid,
		RTime:        v.Rtime,
		LastSeenAt:   v.LastSeenAt,
		CreatedAt:    v.CreatedAt,
		UpdatedAt:    v.UpdatedAt,
	}
}

// VMStatusActions is the set of power actions POST .../vms/:vm_id/status
// accepts, in the order the API documentation lists them.
//
// It is exported so that the endpoint's declaration in
// internal/api/registry_vms.go can use it as the parameter's enum: the
// list that validates the request and the list the switch in
// PerformAction covers are then the same list, and a new action cannot be
// accepted by one and dropped by the other.
//
// "hibernate" is Proxmox's Hibernate: a suspend to disk (qemu-server's suspend
// with todisk), which saves the VM's state and stops it until a start resumes it.
var VMStatusActions = []string{"start", "stop", "shutdown", "reboot", "reset", "suspend", "hibernate", "resume"}

// powerOptionActions names each optional parameter of a guest power route and
// the actions Proxmox takes it on. One given with another action is refused.
type powerOptionActions []struct {
	Param   string
	Actions []string
}

// vmPowerOptionActions are qemu-server's status routes': its stop takes a
// timeout as well as its shutdown and reboot.
var vmPowerOptionActions = powerOptionActions{
	{"overrule_shutdown", []string{"stop"}},
	{"force_stop", []string{"shutdown"}},
	{"timeout", []string{"stop", "shutdown", "reboot"}},
	{"state_storage", []string{"hibernate"}},
}

// powerParams reads a power route's options for action: a 400 for one the
// action does not take, else what to send.
func powerParams(p *apischema.Params, action string, takes powerOptionActions) (proxmox.VMPowerParams, error) {
	for _, o := range takes {
		if p.Has(o.Param) && !slices.Contains(o.Actions, action) {
			return proxmox.VMPowerParams{}, fiber.NewError(fiber.StatusBadRequest,
				o.Param+" applies only to "+strings.Join(o.Actions, " and ")+", not to "+action)
		}
	}
	var power proxmox.VMPowerParams
	power.OverruleShutdown, _ = p.OptBool("overrule_shutdown")
	power.ForceStop, _ = p.OptBool("force_stop")
	if timeout, ok := p.OptInt("timeout"); ok {
		seconds := int(timeout)
		power.Timeout = &seconds
	}
	return power, nil
}

// vmPowerParams is powerParams for the VM power route, with hibernate's
// suspend to disk.
func vmPowerParams(p *apischema.Params, action string) (proxmox.VMPowerParams, error) {
	power, err := powerParams(p, action, vmPowerOptionActions)
	if err != nil {
		return power, err
	}
	if action == "hibernate" {
		power.ToDisk = true
		power.StateStorage, _ = p.OptString("state_storage")
	}
	return power, nil
}

// refuseOverruleOnOlderNode is the 400 for overrule_shutdown on a node known
// to run a pve-manager older than the one that brings it.
func refuseOverruleOnOlderNode(power proxmox.VMPowerParams, node db.Node) error {
	if !power.OverruleShutdown {
		return nil
	}
	return refuseOnOlderNode("overrule_shutdown", proxmox.CapNodeStopOverruleShutdown, node)
}

// refuseOnOlderNode is the 400 for a parameter sent to a node known to run a
// pve-manager older than minVer, which would refuse the whole request.
func refuseOnOlderNode(param, minVer string, node db.Node) error {
	if nodeKnownOlder(node.PveVersion, minVer) {
		return fiber.NewError(fiber.StatusBadRequest, param+" requires Proxmox VE "+minVer+" or newer on "+node.Name)
	}
	return nil
}

// vmCloneParams reads the body shared by a VM's clone and clone-to-template.
func vmCloneParams(p *apischema.Params) proxmox.CloneParams {
	clone := guestCloneParams(p)
	clone.SnapName, _ = p.OptString("snapname")
	clone.Format, _ = p.OptString("format")
	return clone
}

// guestCloneParams reads what both guest kinds' clone routes take, each
// optional one only when the caller sent it.
func guestCloneParams(p *apischema.Params) proxmox.CloneParams {
	clone := proxmox.CloneParams{
		NewID:   int(p.Int("new_id")),
		Name:    p.String("name"),
		Target:  p.String("target"),
		Full:    p.Bool("full"),
		Storage: p.String("storage"),
	}
	clone.Pool, _ = p.OptString("pool")
	clone.Description, _ = p.OptString("description")
	if bwlimit, ok := p.OptInt("bwlimit"); ok {
		kib := int(bwlimit)
		clone.BWLimit = &kib
	}
	return clone
}

type vmActionResponse struct {
	UPID   string `json:"upid"`
	Status string `json:"status"`
}

type taskStatusResponse struct {
	Status     string   `json:"status"`
	ExitStatus string   `json:"exit_status"`
	Type       string   `json:"type"`
	UPID       string   `json:"upid"`
	Node       string   `json:"node"`
	PID        int      `json:"pid"`
	StartTime  int64    `json:"start_time"`
	Progress   *float64 `json:"progress,omitempty"`
}

// Every handler in this file is a registry endpoint: it is declared in
// internal/api/registry_vms.go, which states its parameters and its
// permission, and it receives the validated parameters instead of
// re-parsing the request.
//
// Two things that used to be at the top of each of these functions are
// deliberately absent. The require*Perm call now runs as route
// middleware, attached from the declaration — a handler that forgets it
// can no longer ship. And the body bind is gone: apischema has already
// coerced, format-checked and default-filled every parameter, and
// rejected any the endpoint does not declare.

// ListByCluster handles GET /api/v1/clusters/:cluster_id/vms.
func (h *VMHandler) ListByCluster(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	vms, err := h.queries.ListVMsByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list VMs")
	}

	resp := make([]vmResponse, len(vms))
	for i, v := range vms {
		resp[i] = toVMResponse(v)
	}

	return RespondItems(c, resp)
}

// guestInCluster loads a guest row and refuses one that belongs to a
// different cluster than the path named.
//
// The permission gate authorizes the cluster in the PATH, and nothing
// about a guest uuid says which cluster it belongs to — so a caller
// holding a grant on cluster A can put A in the path and B's guest id in
// it and, without this, be served B's row. resolveVM has always made this
// check; the two handlers that look a guest up directly did not, which
// was invisible while the permission check sat inline above them.
func (h *VMHandler) guestInCluster(c fiber.Ctx, clusterID, vmID uuid.UUID) (db.Vm, error) {
	vm, err := h.queries.GetVM(c.Context(), vmID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.Vm{}, fiber.NewError(fiber.StatusNotFound, "VM not found")
		}
		return db.Vm{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get VM")
	}
	if vm.ClusterID != clusterID {
		// 404 rather than 403, matching resolveVM: whether a guest exists
		// in a cluster the caller has no grant on is not theirs to learn.
		return db.Vm{}, fiber.NewError(fiber.StatusNotFound, "VM not found in this cluster")
	}
	return vm, nil
}

// GetVM handles GET /api/v1/clusters/:cluster_id/vms/:vm_id.
func (h *VMHandler) GetVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, err := h.guestInCluster(c, clusterID, vmID)
	if err != nil {
		return err
	}

	return c.JSON(toVMResponse(vm))
}

// PerformAction handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/status.
func (h *VMHandler) PerformAction(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	// The schema's enum is VMStatusActions: each is a qemu-server status route,
	// hibernate a suspend to disk, so an unknown action never reaches here.
	action := p.String("action")
	power, err := vmPowerParams(p, action)
	if err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	// Proxmox refuses a parameter its node does not know; a node whose version
	// is not known yet is asked anyway.
	if err := refuseOverruleOnOlderNode(power, node); err != nil {
		return err
	}

	upid, err := performGuestPower(c, h.queries, h.eventPub, guestPowerCall{
		Client: pxClient, Guest: vm, Node: node, Cluster: cluster, Action: action, Power: power,
	})
	if err != nil {
		return mapProxmoxError(err)
	}

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// nodeKnownOlder reports whether a node's stored version is known and older
// than minVer. An empty or unreadable one is not known to be older.
func nodeKnownOlder(pveVersion, minVer string) bool {
	if _, _, _, ok := proxmox.ParseVersion(proxmox.NodeVersion(pveVersion)); !ok {
		return false
	}
	return !proxmox.NodeVersionAtLeast(pveVersion, minVer)
}

// requireGuestKindPerm re-checks the permission for what the guest
// ACTUALLY is, on the two routes that serve both kinds through one path.
//
// POST .../vms/:vm_id/convert-to-template and .../clone-to-template both
// branch on vm.Type and call the LXC client method for a container, so a
// route documented and gated as manage:vm can irreversibly convert a
// container — and manage:container is a separate permission row that a
// cluster-scoped or custom role can withhold. The path spells "vms"
// because Nexara's inventory keeps both kinds in one table, not because
// the object is a VM.
//
// This is why both routes declare Permissions.Deferred: the resource
// cannot be known until the guest row is loaded, and a gate that ran
// before the lookup would have to guess. The static half (manage:vm) is
// still checked first, in the handler, so the route is never reachable on
// container rights alone.
//
// It is NOT expressed as Alternatives: "manage:vm OR manage:container"
// would widen the route where it needs narrowing — the point is that a
// container conversion demands container rights, not that either will do.
func requireGuestKindPerm(c fiber.Ctx, action, guestType string, clusterID uuid.UUID) error {
	if guestType != "lxc" {
		return nil
	}
	return requireClusterPerm(c, action, "container", clusterID)
}

// guestActionDesc builds a concise task description for a guest (VM/CT) action,
// e.g. "clone linux11 (103)". Shared by the VM and container handlers.
func guestActionDesc(action string, vm db.Vm) string {
	if vm.Name != "" {
		return action + " " + vm.Name + " (" + strconv.Itoa(int(vm.Vmid)) + ")"
	}
	return action + " " + strconv.Itoa(int(vm.Vmid))
}

// CloneVM handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/clone.
func (h *VMHandler) CloneVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	clone := vmCloneParams(p)

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := requireBandwidthOverridePerm(c, pxClient, clusterID, "clone", "storage", clone.BWLimit); err != nil {
		return err
	}
	if err := refuseHeldVMID(c, h.queries, clusterID, clone.NewID); err != nil {
		return err
	}

	upid, err := pxClient.CloneVM(c.Context(), node.Name, int(vm.Vmid), clone)
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "clone",
		UPID:         upid,
		Description:  guestActionDesc("clone", vm),
		Extra:        map[string]any{"vmid": vm.Vmid, "new_id": clone.NewID},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindInventoryChange, "vm", vm.ID.String(), "clone")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// ConvertToTemplate handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/convert-to-template.
// This converts a stopped VM to a template. The operation is irreversible in Proxmox.
func (h *VMHandler) ConvertToTemplate(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	if err := requireClusterPerm(c, "manage", "vm", clusterID); err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveGuest(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := requireGuestKindPerm(c, "manage", vm.Type, clusterID); err != nil {
		return err
	}

	template, status := liveTemplateState(c.Context(), pxClient, node.Name, vm)
	if template {
		return fiber.NewError(fiber.StatusConflict, "Resource is already a template")
	}

	if status != "stopped" {
		return fiber.NewError(fiber.StatusConflict, "Resource must be stopped before converting to template")
	}

	var upid string
	if vm.Type == "lxc" {
		upid, err = pxClient.ConvertCTToTemplate(c.Context(), node.Name, int(vm.Vmid))
	} else {
		upid, err = pxClient.ConvertVMToTemplate(c.Context(), node.Name, int(vm.Vmid))
	}
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "convert-to-template",
		UPID:         upid,
		Description:  guestActionDesc("convert-to-template", vm),
		Extra:        map[string]any{"vmid": vm.Vmid},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindInventoryChange, "vm", vm.ID.String(), "convert-to-template")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// liveTemplateState is whether a guest is a template, and its status, as Proxmox
// reports them now: the row trails Proxmox by up to a poll (a guest stopped
// seconds ago, or a VMID reused since). A read that fails leaves the row's.
func liveTemplateState(ctx context.Context, px *proxmox.Client, node string, vm db.Vm) (template bool, status string) {
	state, err := px.GetGuestState(ctx, node, vm.Type == "lxc", int(vm.Vmid))
	if err != nil {
		slog.Warn("convert to template: could not read the guest's state; going by the inventory",
			"vmid", vm.Vmid, "node", node, "error", err)
		return vm.Template, vm.Status
	}
	return state.Template, state.Status
}

// CloneToTemplate handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/clone-to-template.
// This clones a VM/CT and then automatically converts the clone to a template.
func (h *VMHandler) CloneToTemplate(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	if err := requireClusterPerm(c, "manage", "vm", clusterID); err != nil {
		return err
	}
	clone := vmCloneParams(p)
	// The route's permission is Deferred, so the registry leaves this node to
	// the handler (Endpoint.NodesCheckedByHandler): checked here, after the
	// permission check, so a caller refused one learns nothing about nodes.
	if err := requireNodeInCluster(c, lookupOf(h.queries), clusterID, clone.Target); err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveGuest(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := requireGuestKindPerm(c, "manage", vm.Type, clusterID); err != nil {
		return err
	}
	if err := requireBandwidthOverridePerm(c, pxClient, clusterID, "clone", "storage", clone.BWLimit); err != nil {
		return err
	}
	if err := refuseHeldVMID(c, h.queries, clusterID, clone.NewID); err != nil {
		return err
	}

	// Step 1: Clone the VM/CT
	var cloneUpid string
	if vm.Type == "lxc" {
		cloneUpid, err = pxClient.CloneCT(c.Context(), node.Name, int(vm.Vmid), clone)
	} else {
		cloneUpid, err = pxClient.CloneVM(c.Context(), node.Name, int(vm.Vmid), clone)
	}
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "clone-to-template",
		UPID:         cloneUpid,
		Description:  guestActionDesc("clone-to-template", vm),
		Extra:        map[string]any{"vmid": vm.Vmid, "new_id": clone.NewID, "clone_to_template": true},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindInventoryChange, "vm", vm.ID.String(), "clone-to-template")

	// Step 2: Background goroutine polls clone task then converts clone to template
	targetNode := node.Name
	if clone.Target != "" {
		targetNode = clone.Target
	}
	go h.convertCloneToTemplate(pxClient, targetNode, clone.NewID, vm.Type, cluster.ID.String()) //nolint:gosec // G118: intentionally detached — clone→template conversion must outlive the request (Fiber recycles the request context)

	return c.JSON(vmActionResponse{
		UPID:   cloneUpid,
		Status: "dispatched",
	})
}

// convertCloneToTemplate polls a clone task and converts the result to a template.
func (h *VMHandler) convertCloneToTemplate(pxClient *proxmox.Client, node string, newVMID int, vmType string, clusterID string) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("clone-to-template watcher panicked",
				"vmid", newVMID, "cluster_id", clusterID, "panic", r)
		}
	}()

	// Use a detached context with a generous timeout for the background operation
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	// Wait for the clone to appear as a stopped VM on the node (Proxmox doesn't
	// return a UPID for template conversion if the VM doesn't exist yet)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Check if the clone VM exists and is stopped by trying to get its status
			var vms []proxmox.VirtualMachine
			var cts []proxmox.Container
			var err error

			if vmType == "lxc" {
				cts, err = pxClient.GetContainers(ctx, node)
				if err != nil {
					continue
				}
				found := false
				for _, ct := range cts {
					if ct.VMID == newVMID && ct.Status == "stopped" && ct.Template == 0 {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			} else {
				vms, err = pxClient.GetVMs(ctx, node)
				if err != nil {
					continue
				}
				found := false
				for _, vm := range vms {
					if vm.VMID == newVMID && vm.Status == "stopped" && vm.Template == 0 {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}

			// Clone exists and is stopped — convert to template
			if vmType == "lxc" {
				_, _ = pxClient.ConvertCTToTemplate(ctx, node, newVMID)
			} else {
				_, _ = pxClient.ConvertVMToTemplate(ctx, node, newVMID)
			}
			h.eventPub.ClusterEvent(ctx, clusterID, events.KindInventoryChange, "vm", "", "clone-to-template-complete")
			return
		}
	}
}

// DestroyVM handles DELETE /api/v1/clusters/:cluster_id/vms/:vm_id.
func (h *VMHandler) DestroyVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	// Read before the destroy: once it has run there is no config to read.
	extra := destroyAuditVolumes(c.Context(), func(ctx context.Context) (proxmox.VMConfig, error) {
		return pxClient.GetVMConfig(ctx, node.Name, int(vm.Vmid))
	}, vm.Vmid, false)
	extra["vmid"] = vm.Vmid
	flags := destroyParams(p)
	extra["purge"] = flags.Purge
	extra["destroy_unreferenced_disks"] = flags.DestroyUnreferencedDisks
	upid, err := pxClient.DestroyVM(c.Context(), node.Name, int(vm.Vmid), flags)
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "destroy",
		UPID:         upid,
		Description:  guestActionDesc("destroy", vm),
		Extra:        extra,
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindInventoryChange, "vm", vm.ID.String(), "destroy")
	detachPortalOnDestroy(c, h.queries, h.eventPub, cluster.ID, vm.Vmid)

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// taskUPID reads the :upid path parameter and the node it names, and refuses
// the request unless that node is one of the cluster's.
//
// The schema deliberately puts no pattern on it: the frontend
// percent-encodes the UPID's colons and Fiber decodes only unreserved
// escapes in a path (v3.6), so a pattern would have to guess which of the two forms
// arrived. What this adds is that a node name falls out of the decoded form.
// The traversal guard for the UPID as a whole is not here: the decoded UPID
// goes through the proxmox client's validateTaskUPID (client_tasks.go), and the
// node through its validateNodeName (client.go), which refuse a "/", a bare
// "." or "..", and control characters — the rest of a UPID can still carry a
// "../" segment, and those are what stop it.
//
// The node itself IS checked here, twice, and that is why this is the only way
// the task routes get their node. It is held to the node-name format, and then
// it must be one of the cluster's: the status and log calls are
// /nodes/{node}/tasks/…, which pveproxy forwards to the node by name, so a UPID
// naming a host that is not one of the cluster's would have the node resolve
// and dial it — the oracle RequireNodesInCluster (node_membership.go) closes,
// and the one the registry closes for a node in the URL itself.
func (h *VMHandler) taskUPID(c fiber.Ctx, p *apischema.Params) (upid, node string, err error) {
	raw := p.String("upid")
	upid, unescapeErr := url.PathUnescape(raw)
	if unescapeErr != nil {
		upid = raw // fall back to raw value
	}

	// UPID format: UPID:<node>:<pid_hex>:<pstart_hex>:<starttime_hex>:<type>:<id>:<user>@<realm>:
	node = extractNodeFromUPID(upid)
	if node == "" {
		return "", "", fiber.NewError(fiber.StatusBadRequest, "The UPID does not name a valid node")
	}
	// Held to the node-name format a URL's node is held to before it is looked
	// up. The UPID is percent-decoded above, so without this a NUL or a byte
	// that is not UTF-8 reaches the query, which Postgres refuses with an error
	// rather than "no row" — a 500 and an error log line per request, where
	// the caller sent nothing a real task could carry. Every node Proxmox
	// names a task after passes it.
	if checkNodeName, ok := apischema.LookupFormat("node-name"); !ok {
		return "", "", fiber.NewError(fiber.StatusInternalServerError, "Node name format is not registered")
	} else if _, err := checkNodeName(node); err != nil {
		return "", "", fiber.NewError(fiber.StatusBadRequest, "The UPID does not name a valid node")
	}
	if err := RequireNodesInCluster(c, lookupOf(h.queries), []string{node}); err != nil {
		return "", "", err
	}
	return upid, node, nil
}

// GetTaskStatus handles GET /api/v1/clusters/:cluster_id/tasks/:upid.
func (h *VMHandler) GetTaskStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	upid, nodeName, err := h.taskUPID(c, p)
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	status, err := pxClient.GetTaskStatus(c.Context(), nodeName, upid)
	if err != nil {
		return mapProxmoxError(err)
	}

	// The exit status, like each log line GetTaskLog returns, is Proxmox's text
	// passed to every view:task holder, Viewers included; a URL in it keeps no
	// userinfo, query or fragment, and no token or password stays (redact.Text).
	resp := taskStatusResponse{
		Status:     status.Status,
		ExitStatus: redact.Text(status.ExitStatus),
		Type:       status.Type,
		UPID:       status.UPID,
		Node:       status.Node,
		PID:        status.PID,
		StartTime:  status.StartTime,
	}

	// For a running task, how far it is, as the end of its log says (see
	// taskLogProgress).
	logKey := clusterID.String() + " " + upid
	if status.Status == "running" {
		if lines, logErr := taskLogTail(c.Context(), pxClient, logKey, nodeName, upid); logErr == nil {
			resp.Progress = taskLogProgress(status.Type, lines)
		}
	} else {
		taskLogEnds.forget(logKey)
	}

	return c.JSON(resp)
}

// GetTaskLog returns the log lines for a Proxmox task, each URL in them without
// its userinfo, query or fragment and no token or password in them (redact.Text):
// a download's log names its source on every line it prints ("downloading <url> to …", "download of '<url>' …").
func (h *VMHandler) GetTaskLog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	upid, nodeName, err := h.taskUPID(c, p)
	if err != nil {
		return err
	}
	// A realm sync's dry run lists the directory's users in its log and writes
	// them nowhere else, so the log needs what the sync does (manage:access,
	// the operator's decision), not view:task alone.
	if taskTypeFromUPID(upid) == "auth-realm-sync-test" {
		if err := requireGuestActionPerm(c, "manage", AccessResource, clusterID,
			"A realm sync's dry run lists the directory's users, so reading its log"); err != nil {
			return err
		}
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	entries, err := pxClient.GetTaskLog(c.Context(), nodeName, upid, int(p.Int("start")))
	if err != nil {
		return mapProxmoxError(err)
	}

	type logLine struct {
		N int    `json:"n"`
		T string `json:"t"`
	}
	result := make([]logLine, len(entries))
	for i, e := range entries {
		result[i] = logLine{N: e.N, T: redact.Text(e.T)}
	}

	return RespondItems(c, result)
}

// ListNodeTasks handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/tasks,
// a page of the node's own task archive with Proxmox's total for the filters.
func (h *VMHandler) ListNodeTasks(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	query := proxmox.NodeTaskQuery{
		Start:      int(p.Int("start")),
		Limit:      int(p.Int("limit")),
		TypeFilter: p.String("typefilter"),
		UserFilter: p.String("userfilter"),
		Errors:     p.Bool("errors"),
		Source:     p.String("source"),
	}
	for _, s := range strings.Split(p.String("statusfilter"), ",") {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if !slices.Contains([]string{"ok", "warning", "error", "unknown"}, s) {
			return fiber.NewError(fiber.StatusBadRequest, "statusfilter takes ok, warning, error and unknown")
		}
		query.StatusFilter = append(query.StatusFilter, s)
	}
	if v, ok := p.OptInt("vmid"); ok {
		vmid := int(v)
		query.VMID = &vmid
	}
	if v, ok := p.OptInt("since"); ok {
		query.Since = &v
	}
	if v, ok := p.OptInt("until"); ok {
		query.Until = &v
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	tasks, total, err := pxClient.ListNodeTasks(c.Context(), p.String("node_name"), query)
	if err != nil {
		return mapProxmoxError(err)
	}
	// Each status is a worker's exit text, readable at view:task.
	for i := range tasks {
		tasks[i].Status = redact.Text(tasks[i].Status)
	}
	return RespondList(c, tasks, int64(total))
}

// StopTask handles POST /api/v1/clusters/:cluster_id/tasks/:upid/stop, Proxmox's
// task viewer Stop. Proxmox lets a token stop its own tasks, and any other only
// with Sys.Modify on the node (pve-manager Tasks.pm stop_task), so a task Nexara
// did not start is refused there unless its token holds that.
func (h *VMHandler) StopTask(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	upid, nodeName, err := h.taskUPID(c, p)
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := pxClient.StopNodeTask(c.Context(), nodeName, upid); err != nil {
		if taskStopRefused(err, nodeName) {
			return fiber.NewError(fiber.StatusForbidden, "Proxmox refused to stop this task: Nexara's API token "+
				"can stop only the tasks it started, and any other needs Sys.Modify on /nodes/"+nodeName+".")
		}
		return mapProxmoxError(err)
	}

	details := map[string]any{"node": nodeName, "type": taskTypeFromUPID(upid)}
	if vmid := vmidFromUPID(upid); vmid != 0 {
		details["vmid"] = vmid
	}
	// Nexara's own words for a task it tracks; one it never saw has none.
	if row, rowErr := h.queries.GetTaskByUpid(c.Context(), upid); rowErr == nil &&
		row.ClusterID == clusterID && row.Description != "" {
		details["description"] = row.Description
	}
	raw, _ := json.Marshal(details)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "task", upid, "stop", raw)

	return c.JSON(vmActionResponse{UPID: upid, Status: "stopped"})
}

// taskStopRefused reports Proxmox's refusal of a stop of another user's task:
// the Sys.Modify check on the node, a 403 (Tasks.pm stop_task, raise_perm_exc's
// text). The client folds a 401 into the same error, so the text tells them apart.
func taskStopRefused(err error, node string) bool {
	return errors.Is(err, proxmox.ErrForbidden) &&
		strings.Contains(err.Error(), "Permission check failed (/nodes/"+node+", Sys.Modify)")
}

// ResizeDisk handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/resize.
func (h *VMHandler) ResizeDisk(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	resize := proxmox.DiskResizeParams{Disk: p.String("disk"), Size: p.String("size"), Digest: p.String("digest")}
	upid, err := pxClient.ResizeDisk(c.Context(), node.Name, int(vm.Vmid), resize)
	if err != nil {
		// Only a qemu-server older than 8.0.2 checks the digest before it answers.
		return mapProxmoxDieError(fiber.StatusConflict, vmConfigStaleMessage, vmConfigStalePhrases, err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "disk_resize",
		UPID:         upid,
		Description:  guestActionDesc("disk_resize", vm),
		Extra:        map[string]any{"vmid": vm.Vmid, "disk": resize.Disk, "size": resize.Size},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "disk_resize")

	return c.JSON(resizeAnswer(upid))
}

// resizeAnswer is a disk resize's answer: its task, or "completed" from a Proxmox
// that resized before it answered and gave no task (qemu-server before 8.0.2),
// whose audit row TrackTask then writes alone.
func resizeAnswer(upid string) vmActionResponse {
	if upid == "" {
		return vmActionResponse{Status: "completed"}
	}
	return vmActionResponse{UPID: upid, Status: "dispatched"}
}

// withVMID adds the guest's VMID to a disk-move detail map. The move spec is
// storage-level and VMID-agnostic; every recorded task wants it alongside.
func withVMID(extra map[string]any, vmid int32) map[string]any {
	extra["vmid"] = vmid
	return extra
}

// MoveDisk handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/move.
func (h *VMHandler) MoveDisk(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	spec := proxmox.DiskMoveSpec{
		Disk:          p.String("disk"),
		TargetStorage: p.String("storage"),
		Format:        p.String("format"),
		DeleteSource:  p.Bool("delete"),
		BWLimitKiB:    int(p.Int("bwlimit_kib")),
	}
	// Still validated here, not only in the schema: the format vocabulary
	// lives in proxmox.ValidImageFormat, and this is the choke point every
	// caller of MoveDisk goes through.
	if err := spec.Validate(); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	if err := requireMoveBandwidthPerm(c, pxClient, clusterID, spec.BWLimitKiB); err != nil {
		return err
	}
	// Where the disk is now, for the audit row. Read before the move, which
	// changes the answer; best effort, bounded at a few seconds and never a
	// reason to refuse the move.
	spec.FromStorage = pxClient.VMDiskStorage(c.Context(), node.Name, int(vm.Vmid), spec.Disk)

	upid, err := pxClient.MoveDisk(c.Context(), node.Name, int(vm.Vmid), spec.VMParams())
	if err != nil {
		return mapProxmoxError(err)
	}

	description := "Move disk " + spec.Summary()
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "disk_move",
		UPID:         upid,
		TaskType:     "qmmove",
		Description:  description,
		Extra:        withVMID(spec.AuditExtra(), vm.Vmid),
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "disk_move")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// --- Disk Attach/Detach ---

// AttachDisk handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/attach.
//
// The decisions live in planDiskAttach (vm_disk_attach.go), which is
// where the reasoning for each of them is written down; this function is
// the wiring. Note what it does NOT do: it never reads an index without
// also asking whether the caller supplied one. That single distinction is
// what separates "attach a disk" from "silently replace the boot disk",
// and it is expressible because the schema declares index Optional and
// OptInt reports whether it was supplied — a flag no declared default can
// set (apischema.Property.Default).
//
// It records an AuditLog rather than a TrackTask, and that is correct:
// AttachDisk writes the VM's config with a synchronous PUT and Proxmox
// returns no UPID, so there is no task to track. See the TrackTask rule
// in internal/api/CLAUDE.md, enforced by tracktask_guard_test.go.
func (h *VMHandler) AttachDisk(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	req, err := diskAttachRequestFrom(p)
	if err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	attach, err := planDiskAttach(c.Context(), pxClient, node.Name, int(vm.Vmid), req)
	if err != nil {
		return err
	}

	if err := pxClient.AttachDisk(c.Context(), node.Name, int(vm.Vmid), attach); err != nil {
		return mapProxmoxError(err)
	}

	// The slot, the storage and the size are recorded because the incident
	// that motivated this endpoint's rewrite left no record of WHICH slot
	// had been written — only that a disk_attach had happened. None of
	// these is a secret (view:audit is granted to every Viewer by default;
	// see the note on Params.Raw), and all three are what the next reader
	// needs.
	attachDetails, _ := json.Marshal(map[string]any{
		"disk":      attach.DiskKey(),
		"storage":   attach.Storage,
		"size_gib":  req.SizeGiB,
		"slot_auto": !req.HasIndex,
		"vmid":      vm.Vmid,
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), "disk_attach", attachDetails)
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "disk_attach")

	return c.JSON(fiber.Map{
		"upid":   "",
		"status": "completed",
		"disk":   attach.DiskKey(),
	})
}

// DetachDisk handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/detach.
func (h *VMHandler) DetachDisk(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	disk := p.String("disk")

	// Resolved BEFORE the detach, because afterwards the slot is gone. The
	// digest comes from the same read, so the delete is pinned to the config
	// the audit row describes — without it a racing caller could replace the
	// volume between the two calls and the row would name the wrong one.
	// Empty when the read failed, which writes unpinned rather than failing a
	// detach Proxmox would have accepted.
	volume, digest := detachedVolume(c.Context(), pxClient, node.Name, int(vm.Vmid), disk)

	if err := pxClient.DetachDisk(c.Context(), node.Name, int(vm.Vmid), disk, digest); err != nil {
		return mapProxmoxError(err)
	}

	detachDetails, _ := json.Marshal(map[string]any{
		"disk":           disk,
		"volume":         volume,
		"removes_volume": detachRemovesVolume(disk, volume),
		"vmid":           vm.Vmid,
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), "disk_detach", detachDetails)
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "disk_detach")

	return c.JSON(vmActionResponse{
		UPID:   "",
		Status: "completed",
	})
}

// resolveVM loads the VM, its node, the cluster, and creates a Proxmox client.
// A container's row is "VM not found": the vms table holds both kinds, and a
// /vms route is gated as a VM, so it must not send a container's VMID to
// Proxmox's qemu API under that permission. Only the two routes that serve both
// kinds on purpose (requireGuestKindPerm) use resolveGuest.
func (h *VMHandler) resolveVM(c fiber.Ctx, clusterID, vmID uuid.UUID) (db.Vm, db.Node, db.Cluster, *proxmox.Client, error) {
	vm, node, cluster, px, err := h.resolveGuest(c, clusterID, vmID)
	if err == nil && !vmRouteServes(vm.Type) {
		return db.Vm{}, db.Node{}, db.Cluster{}, nil, fiber.NewError(fiber.StatusNotFound, "VM not found")
	}
	return vm, node, cluster, px, err
}

// vmRouteServes is whether a /vms route may act on a guest row of this type.
func vmRouteServes(guestType string) bool { return guestType != "lxc" }

// resolveGuest is resolveVM for a row of either kind.
func (h *VMHandler) resolveGuest(c fiber.Ctx, clusterID, vmID uuid.UUID) (db.Vm, db.Node, db.Cluster, *proxmox.Client, error) {
	var zeroVM db.Vm
	var zeroNode db.Node
	var zeroCluster db.Cluster

	vm, err := h.queries.GetVM(c.Context(), vmID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return zeroVM, zeroNode, zeroCluster, nil, fiber.NewError(fiber.StatusNotFound, "VM not found")
		}
		return zeroVM, zeroNode, zeroCluster, nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to get VM")
	}

	if vm.ClusterID != clusterID {
		return zeroVM, zeroNode, zeroCluster, nil, fiber.NewError(fiber.StatusNotFound, "VM not found in this cluster")
	}

	node, err := h.queries.GetNode(c.Context(), vm.NodeID)
	if err != nil {
		return zeroVM, zeroNode, zeroCluster, nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for VM")
	}

	cluster, err := h.queries.GetCluster(c.Context(), clusterID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return zeroVM, zeroNode, zeroCluster, nil, fiber.NewError(fiber.StatusNotFound, "Cluster not found")
		}
		return zeroVM, zeroNode, zeroCluster, nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to get cluster")
	}

	pxClient, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return zeroVM, zeroNode, zeroCluster, nil, err
	}

	return vm, node, cluster, pxClient, nil
}

// createProxmoxClient creates a Proxmox client for the given cluster.
func (h *VMHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

// extractNodeFromUPID is the node a Proxmox UPID names (proxmox.TaskNode), or
// "" for a string that is not a UPID naming a node.
func extractNodeFromUPID(upid string) string {
	node, err := proxmox.TaskNode(upid)
	if err != nil {
		return ""
	}
	return node
}

// parseTransferredProgress extracts progress from Proxmox log lines like:
//
//	"migration active, transferred 5.2 GiB of 16.0 GiB VM-state, 833.4 MiB/s"
//
// These lines don't include a percentage — we compute transferred/total.
func parseTransferredProgress(line string) *float64 {
	idx := strings.Index(line, "transferred ")
	if idx == -1 {
		return nil
	}
	rest := line[idx+len("transferred "):]

	ofIdx := strings.Index(rest, " of ")
	if ofIdx == -1 {
		return nil
	}

	xferStr := rest[:ofIdx]
	afterOf := rest[ofIdx+len(" of "):]

	xfer := parseSizeToBytes(xferStr)
	total := parseSizeToBytes(afterOf)
	if xfer < 0 || total <= 0 {
		return nil
	}
	p := xfer / total
	if p > 1.0 {
		p = 1.0
	}
	return &p
}

// parseSizeToBytes parses a Proxmox size string like "5.2 GiB" or "736.3 MiB"
// into a byte count as float64. Returns -1 on failure.
func parseSizeToBytes(s string) float64 {
	s = strings.TrimSpace(s)
	// Split at first space or non-numeric/dot character to get "5.2" and "GiB ..."
	numEnd := 0
	for numEnd < len(s) && (s[numEnd] == '.' || (s[numEnd] >= '0' && s[numEnd] <= '9')) {
		numEnd++
	}
	if numEnd == 0 {
		return -1
	}
	val, err := strconv.ParseFloat(s[:numEnd], 64)
	if err != nil {
		return -1
	}

	unit := strings.TrimSpace(s[numEnd:])
	// Stop at first space or comma after the unit (e.g. "GiB VM-state," → "GiB")
	if spIdx := strings.IndexAny(unit, " ,"); spIdx != -1 {
		unit = unit[:spIdx]
	}

	switch strings.ToLower(unit) {
	case "b":
		return val
	case "kib":
		return val * 1024
	case "mib":
		return val * 1024 * 1024
	case "gib":
		return val * 1024 * 1024 * 1024
	case "tib":
		return val * 1024 * 1024 * 1024 * 1024
	default:
		return -1
	}
}

// --- Snapshot handlers ---

type snapshotResponse struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	SnapTime    int64  `json:"snap_time,omitempty"`
	VMState     int    `json:"vmstate,omitempty"`
	Parent      string `json:"parent,omitempty"`
}

// The snapshot-name rule itself lives in internal/proxmox, on the two
// Create*Snapshot methods — see the "Snapshot names" block in
// client_guests.go for the upstream citations and for why it sits at the
// client. The handlers are not its only caller: internal/scheduler and
// internal/guesttools both create snapshots without passing through here.
//
// What stays behind is the HTTP mapping below, which is this layer's job and
// nobody else's. These aliases keep the declarations (registry_vms.go,
// registry_containers.go) and this package reading the same names they always
// did; the type is an ALIAS rather than a definition so the two are one type
// and no conversion is needed at the call sites.
const SnapshotMaxNameLen = proxmox.SnapshotMaxNameLen

type snapshotGuestKind = proxmox.SnapshotGuestKind

const (
	qemuSnapshot = proxmox.QemuSnapshot
	lxcSnapshot  = proxmox.LXCSnapshot
)

// snapshotNameError is what the two create handlers call: it validates the
// name and returns the HTTP error to hand back, or nil.
func snapshotNameError(kind snapshotGuestKind, name string) error {
	if err := reservedSnapshotNameError(name); err != nil {
		return err
	}
	return snapshotRuleError(kind, proxmox.ValidateSnapshotName(kind, name))
}

// snapshotRuleError turns a snapshot-name rule's verdict into the HTTP error
// to hand back, or nil. Shared by snapshotNameError and the scheduled-snapshot
// prefix check (schedules.go), whose verdicts carry the same two failures.
//
// It exists to keep those two failures apart. Every rule in
// proxmox.ValidateSnapshotName is a caller mistake and earns a 400 naming
// the problem — except one. An unregistered guest kind is Nexara's own bug,
// and reporting it as "your snapshot name was bad" would blame the caller
// for something no request of theirs could fix, while echoing an internal
// enum value at them. It fails closed either way; this only decides who
// the failure is attributed to.
func snapshotRuleError(kind snapshotGuestKind, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, proxmox.ErrUnknownSnapshotGuestKind):
		// The kind has to be recorded SOMEWHERE. errorHandler renders the
		// envelope without logging (errors.go), so dropping err here would
		// leave a bare 500 whose cause exists nowhere — the same outcome
		// Endpoint.call goes out of its way to avoid by logging a panic
		// itself. Keeping it out of the response and in the log is the
		// whole point: the caller cannot act on it, the operator can.
		slog.Error("snapshot name validation has no reserved set for this guest kind",
			"guest_kind", kind, "error", err)
		return fiber.NewError(fiber.StatusInternalServerError,
			"snapshot name validation is not configured for this guest kind")
	default:
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
}

type snapshotCapabilityResponse struct {
	Supported       bool     `json:"supported"`
	BlockingVolumes []string `json:"blocking_volumes"`
}

// fileBackedStorageTypes are storage types where guest volumes live as plain
// files: only qcow2 images support snapshots there — raw (and vmdk) do not.
var fileBackedStorageTypes = map[string]bool{
	"dir":       true,
	"nfs":       true,
	"cifs":      true,
	"glusterfs": true,
}

// volumeKeyRE matches config keys referencing guest volumes relevant to the
// snapshot-capability hint (disks, EFI vars, TPM state, CT rootfs/mounts).
var volumeKeyRE = regexp.MustCompile(`^(scsi|ide|sata|virtio|mp)\d+$|^(efidisk0|tpmstate0|rootfs)$`)

// snapshotBlockingVolumes lists volumes that likely prevent snapshots:
// non-qcow2 images on file-backed storage and passthrough devices. It is a
// best-effort hint for the UI — Proxmox's feature check is the authority on
// whether the guest can snapshot at all.
func snapshotBlockingVolumes(config proxmox.VMConfig, storageTypes map[string]string) []string {
	blocking := []string{}
	for key, raw := range config {
		if !volumeKeyRE.MatchString(key) {
			continue
		}
		val, ok := raw.(string)
		if !ok || strings.Contains(val, "media=cdrom") {
			continue
		}
		volume, _, _ := strings.Cut(val, ",")
		if strings.HasPrefix(volume, "/") {
			blocking = append(blocking, key+" (passthrough device)")
			continue
		}
		storage, _, found := strings.Cut(volume, ":")
		if !found || !fileBackedStorageTypes[storageTypes[storage]] {
			continue
		}
		if strings.HasSuffix(volume, ".qcow2") {
			continue
		}
		blocking = append(blocking, key+" on "+storage)
	}
	sort.Strings(blocking)
	return blocking
}

// storageTypesByName maps a cluster's storage pool names to their types from
// the collector-synced inventory. Best-effort: empty on error, which just
// suppresses the blocking-volume hint.
func storageTypesByName(c fiber.Ctx, queries *db.Queries, clusterID uuid.UUID) map[string]string {
	types := map[string]string{}
	pools, err := queries.ListStoragePoolsByCluster(c.Context(), clusterID)
	if err != nil {
		return types
	}
	for _, p := range pools {
		types[p.Storage] = p.Type
	}
	return types
}

// GetSnapshotCapability handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/snapshot-capability.
func (h *VMHandler) GetSnapshotCapability(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	supported, err := pxClient.GetVMSnapshotFeature(c.Context(), node.Name, int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}

	resp := snapshotCapabilityResponse{Supported: supported, BlockingVolumes: []string{}}
	if !supported {
		if config, cfgErr := pxClient.GetVMConfig(c.Context(), node.Name, int(vm.Vmid)); cfgErr == nil {
			resp.BlockingVolumes = snapshotBlockingVolumes(config, storageTypesByName(c, h.queries, clusterID))
		}
	}
	return c.JSON(resp)
}

// GetFeature handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/feature.
func (h *VMHandler) GetFeature(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	return guestFeature(c, p, pxClient, "qemu", node.Name, vm.Vmid)
}

type guestFeatureResponse struct {
	HasFeature bool `json:"has_feature"`
	// Nodes is absent when Proxmox sent none, which filters no node.
	Nodes *[]string `json:"nodes,omitempty"`
}

// guestFeature answers both guest kinds' feature routes with Proxmox's answer.
func guestFeature(c fiber.Ctx, p *apischema.Params, pxClient *proxmox.Client, kind, node string, vmid int32) error {
	snapname, _ := p.OptString("snapname")
	check, err := pxClient.GuestFeature(c.Context(), kind, node, int(vmid), p.String("feature"), snapname)
	if err != nil {
		return mapProxmoxError(err)
	}
	resp := guestFeatureResponse{HasFeature: bool(check.HasFeature)}
	if check.Nodes != nil {
		resp.Nodes = &check.Nodes
	}
	return c.JSON(resp)
}

// ListSnapshots handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/snapshots.
func (h *VMHandler) ListSnapshots(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	snaps, err := pxClient.ListVMSnapshots(c.Context(), node.Name, int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}

	resp := make([]snapshotResponse, 0, len(snaps))
	for _, s := range snaps {
		if s.Name == "current" {
			continue
		}
		resp = append(resp, snapshotResponse{
			Name:        s.Name,
			Description: s.Description,
			SnapTime:    s.SnapTime,
			VMState:     s.VMState,
			Parent:      s.Parent,
		})
	}

	return RespondItems(c, resp)
}

// CreateSnapshot handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/snapshots.
func (h *VMHandler) CreateSnapshot(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	// The declaration states the whole rule — the "pve-configid" format for
	// the shape and MaxLength for SnapshotMaxNameLen — and the schema
	// enforces both before this runs. This re-checks them at the choke
	// point and adds what a declaration cannot express: the names Proxmox
	// reserves, which for a VM are "current" and "pending" and are not the
	// same set a container reserves. See the "Snapshot names" block in
	// internal/proxmox/client_guests.go for where each rule comes from
	// upstream, and for why the rule itself sits at the client.
	snapName := p.String("snap_name")
	if err := snapshotNameError(qemuSnapshot, snapName); err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	upid, err := pxClient.CreateVMSnapshot(c.Context(), node.Name, int(vm.Vmid), proxmox.SnapshotParams{
		SnapName:    snapName,
		Description: p.String("description"),
		VMState:     p.Bool("vmstate"),
	})
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "snapshot_create",
		UPID:         upid,
		Description:  guestActionDesc("snapshot_create", vm),
		Extra:        map[string]any{"vmid": vm.Vmid, "snap_name": snapName},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "snapshot_create")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// DeleteSnapshot handles DELETE /api/v1/clusters/:cluster_id/vms/:vm_id/snapshots/:snap_name.
func (h *VMHandler) DeleteSnapshot(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	snapName := p.String("snap_name")
	del := proxmox.SnapshotDeleteParams{Force: p.Bool("force")}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	upid, err := pxClient.DeleteVMSnapshot(c.Context(), node.Name, int(vm.Vmid), snapName, del)
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "snapshot_delete",
		UPID:         upid,
		Description:  guestActionDesc("snapshot_delete", vm),
		Extra:        map[string]any{"vmid": vm.Vmid, "snap_name": snapName, "force": del.Force},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "snapshot_delete")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// RollbackSnapshot handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/snapshots/:snap_name/rollback.
func (h *VMHandler) RollbackSnapshot(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	snapName := p.String("snap_name")
	rollback := proxmox.SnapshotRollbackParams{
		Start:            p.Bool("start"),
		SyncTimeOnResume: optBoolPtr(p.OptBool("sync_time_on_resume")),
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if rollback.SyncTimeOnResume != nil {
		if err := refuseOnOlderNode("sync_time_on_resume", proxmox.CapNodeRollbackSyncTime, node); err != nil {
			return err
		}
	}

	upid, err := pxClient.RollbackVMSnapshot(c.Context(), node.Name, int(vm.Vmid), snapName, rollback)
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "snapshot_rollback",
		UPID:         upid,
		Description:  guestActionDesc("snapshot_rollback", vm),
		Extra:        snapshotRollbackExtra(vm.Vmid, snapName, rollback),
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "snapshot_rollback")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// snapshotRollbackExtra is a rollback's audit detail, for both guest kinds:
// sync_time_on_resume only when it was sent.
func snapshotRollbackExtra(vmid int32, snapName string, rollback proxmox.SnapshotRollbackParams) map[string]any {
	extra := map[string]any{"vmid": vmid, "snap_name": snapName, "start": rollback.Start}
	if rollback.SyncTimeOnResume != nil {
		extra["sync_time_on_resume"] = *rollback.SyncTimeOnResume
	}
	return extra
}

// --- Create VM handler ---

// CreateVM handles POST /api/v1/clusters/:cluster_id/vms.
func (h *VMHandler) CreateVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// extra carries whatever Proxmox config keys the schema does not name
	// — further disks, CD-ROM slots — as a flat object.
	extra, err := stringMap("extra", p.Object("extra"))
	if err != nil {
		return err
	}
	if err := refuseExtraRestoreKeys(extra, false); err != nil {
		return err
	}
	if err := refuseExtraOtherRouteKeys(extra); err != nil {
		return err
	}
	if err := refuseImportFrom("extra.", extra); err != nil {
		return err
	}
	typedDrives := map[string]string{"scsi0": p.String("scsi0"), "ide2": p.String("ide2"),
		"cdrom": p.String("cdrom"), "efidisk0": p.String("efidisk0"), "tpmstate0": p.String("tpmstate0")}
	if err := refuseImportFrom("", typedDrives); err != nil {
		return err
	}
	if err := refuseForeignVolumes("", typedDrives, qemuVolumeKey, nil, false); err != nil {
		return err
	}
	if err := refuseForeignVolumes("extra.", extra, qemuVolumeKey, nil, false); err != nil {
		return err
	}

	vmid := int(p.Int("vmid"))
	node := p.String("node")
	name := p.String("name")
	// Proxmox starts the guest at the end of the create when asked to, which
	// takes what the power route takes.
	if p.Bool("start") {
		if err := requireGuestPowerPerm(c, "vm", clusterID, "Starting the VM once it is created"); err != nil {
			return err
		}
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	if err := refuseHeldVMID(c, h.queries, clusterID, vmid); err != nil {
		return err
	}
	upid, err := pxClient.CreateVM(c.Context(), node, proxmox.CreateVMParams{
		VMID:    vmid,
		Name:    name,
		Memory:  int(p.Int("memory")),
		Cores:   int(p.Int("cores")),
		Sockets: int(p.Int("sockets")),
		SCSI0:   p.String("scsi0"),
		IDE2:    p.String("ide2"),
		Net0:    p.String("net0"),
		OSType:  p.String("ostype"),
		Boot:    p.String("boot"),
		CDRom:   p.String("cdrom"),
		Start:   p.Bool("start"),
		// System
		BIOS:      p.String("bios"),
		Machine:   p.String("machine"),
		ScsiHW:    p.String("scsihw"),
		EFIDisk0:  p.String("efidisk0"),
		TPMState0: p.String("tpmstate0"),
		Agent:     p.String("agent"),
		// CPU. Numa, OnBoot and Tablet are *bool because "the caller did
		// not mention it" and "the caller said false" are different
		// instructions to Proxmox, and optBoolPtr keeps them apart.
		CPUType: p.String("cpu"),
		Numa:    optBoolPtr(p.OptBool("numa")),
		// Memory
		Balloon: optIntPtr(p.OptInt("balloon")),
		// Display
		VGA: p.String("vga"),
		// Boot / Options
		OnBoot:  optBoolPtr(p.OptBool("onboot")),
		Hotplug: p.String("hotplug"),
		Tablet:  optBoolPtr(p.OptBool("tablet")),
		// Cloud-Init
		CIUser:       p.String("ciuser"),
		CIPassword:   p.String("cipassword"),
		SSHKeys:      p.String("sshkeys"),
		IPConfig0:    p.String("ipconfig0"),
		CIType:       p.String("citype"),
		Nameserver:   p.String("nameserver"),
		Searchdomain: p.String("searchdomain"),
		// Meta
		Description: p.String("description"),
		Tags:        p.String("tags"),
		Pool:        p.String("pool"),
		// Extra (additional disks, CD-ROMs, etc.)
		Extra: extra,
	})
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         node,
		ResourceType: "vm",
		ResourceID:   strconv.Itoa(vmid),
		ResourceName: name,
		Action:       "create",
		UPID:         upid,
		Description:  "create VM " + strconv.Itoa(vmid),
		Extra:        map[string]any{"vmid": vmid},
	})
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindInventoryChange, "vm", strconv.Itoa(vmid), "create")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// --- VM Config handlers (Cloud-Init) ---

// GetVMConfig handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/config.
func (h *VMHandler) GetVMConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	config, err := pxClient.GetVMConfig(c.Context(), node.Name, int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}
	// The digest is the SHA1 of the whole config file, which holds a Windows
	// guest's cipassword in plain text (qemu-server keeps it so): beside the rest
	// of the config it would let a guess at it be checked offline. Only a caller
	// who may save the config, and so needs it, gets it.
	canWrite, err := hasClusterPerm(c, "manage", "vm", clusterID)
	if err != nil {
		return err
	}
	if !canWrite {
		delete(config, "digest")
	}

	return c.JSON(config)
}

// GetVMPending handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/pending: the
// VM's configuration keys with their pending changes, as Proxmox's Hardware tab
// reads them, without the digest row. The config read carries the digest.
func (h *VMHandler) GetVMPending(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	rows, err := pxClient.GetGuestPending(c.Context(), node.Name, "qemu", int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, rows)
}

// vmConfigStaleMessage is qemu-server's refusal of a config write whose digest
// is not the file's any more (update_vm_api's $load_and_check_config), which is
// answered 409: nothing was written. It keeps Proxmox's sentence, which the
// Hardware tab answers with "Reload and save again" (a 409 alone may be a lock).
const vmConfigStaleMessage = "checksum mismatch (file change by other user?)"

// vmConfigStalePhrases also hold the spelling qemu-server used before 8.2.5
// ("fix typos in user-visible strings", 2024-10-24), so on Proxmox VE 7 and
// 8.0 to 8.2. Either is answered in today's, which the Hardware tab matches.
var vmConfigStalePhrases = []string{vmConfigStaleMessage, "checksum missmatch (file change by other user?)"}

// SetVMConfig handles PUT /api/v1/clusters/:cluster_id/vms/:vm_id/config.
func (h *VMHandler) SetVMConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	fields, err := stringMap("fields", p.Object("fields"))
	if err != nil {
		return err
	}
	// The schema requires the parameter; it cannot require the object to
	// hold anything, and a config write with nothing in it would be a
	// no-op Proxmox round trip that still writes an audit row claiming a
	// change.
	if len(fields) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "fields map is required")
	}
	if err := refuseImportFrom("fields.", fields); err != nil {
		return err
	}

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	read := readBefore(c.Context(), pxClient)
	before := read(proxmox.ObserveGuestConfig(node.Name, "qemu", int(vm.Vmid)))
	if err := refuseForeignVolumes("fields.", fields, qemuVolumeKey, before, before == nil); err != nil {
		return err
	}
	if err := pxClient.SetVMConfig(c.Context(), node.Name, int(vm.Vmid), fields); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, vmConfigStaleMessage, vmConfigStalePhrases, err)
	}

	after := read(proxmox.ObserveGuestConfig(node.Name, "qemu", int(vm.Vmid)))
	configDetails, _ := json.Marshal(guestConfigDetails(fields, before, after, pvefield.QemuConfig))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), "config_update", configDetails)
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "config_update")

	return c.JSON(fiber.Map{"status": "ok"})
}

// --- Machine types ---

// machineTypeResponse is one row of Proxmox's list, which is newest first: a
// version, and a +pve revision's notable changes.
type machineTypeResponse struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Version string `json:"version"`
	Changes string `json:"changes,omitempty"`
}

// ListMachineTypes handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/machine-types.
func (h *VMHandler) ListMachineTypes(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node_name")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	types, err := pxClient.GetMachineTypes(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}

	result := make([]machineTypeResponse, 0, len(types))
	for _, t := range types {
		result = append(result, machineTypeResponse{
			ID:      t.ID,
			Type:    t.Type,
			Version: t.Version,
			Changes: t.Changes,
		})
	}

	return RespondItems(c, result)
}

// --- CPU models ---

// cpuModelResponse is one of Proxmox's models; abstract marks its own
// x86-64-vN profiles, and is false from a qemu-server older than 9.1.13.
type cpuModelResponse struct {
	Name     string `json:"name"`
	Vendor   string `json:"vendor"`
	Custom   bool   `json:"custom"`
	Abstract bool   `json:"abstract"`
}

type migrationCapabilitiesResponse struct {
	HasDBusVMState bool `json:"has_dbus_vmstate"`
}

// GetMigrationCapabilities handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/migration-capabilities.
func (h *VMHandler) GetMigrationCapabilities(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	caps, err := pxClient.GetQemuMigrationCaps(c.Context(), p.String("node_name"))
	if err != nil {
		// A node older than Proxmox VE 9.0 has no such endpoint: it supports nothing.
		var apiErr *proxmox.APIError
		if errors.As(err, &apiErr) && (apiErr.StatusCode == 501 || apiErr.StatusCode == 404) {
			return c.JSON(migrationCapabilitiesResponse{})
		}
		return mapProxmoxError(err)
	}
	return c.JSON(migrationCapabilitiesResponse{HasDBusVMState: bool(caps.HasDBusVMState)})
}

// ListCPUModels handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/cpu-models.
func (h *VMHandler) ListCPUModels(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node_name")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	models, err := pxClient.GetCPUModels(c.Context(), nodeName)
	if err != nil {
		// Graceful fallback: older Proxmox versions (< 8.1) don't implement
		// the capabilities/qemu/cpus endpoint. Return an empty list so the
		// frontend falls back to its built-in CPU model list.
		var apiErr *proxmox.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == 501 {
			return RespondItems(c, []cpuModelResponse{})
		}
		return mapProxmoxError(err)
	}

	result := make([]cpuModelResponse, 0, len(models))
	for _, m := range models {
		result = append(result, cpuModelResponse{
			Name:     m.Name,
			Vendor:   m.Vendor,
			Custom:   m.Custom != 0,
			Abstract: bool(m.Abstract),
		})
	}

	return RespondItems(c, result)
}

// --- CPU flags ---

type cpuFlagResponse struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Pointer so the three outcomes stay distinct: a node list, an empty list
	// (Proxmox checked and no node supports the flag), and null (Proxmox did
	// not report support at all). Collapsing the last two would let the UI
	// claim a flag is unsupported everywhere when it simply does not know.
	SupportedOn *[]string `json:"supported_on"`
}

// ListCPUFlags handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/cpu-flags.
func (h *VMHandler) ListCPUFlags(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node_name")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	flags, err := pxClient.GetCPUFlags(c.Context(), nodeName)
	if err != nil {
		// Graceful fallback, matching ListCPUModels: Proxmox versions without
		// the capabilities/qemu/cpu-flags endpoint answer 501. Return an empty
		// list so the frontend falls back to its built-in flag list.
		var apiErr *proxmox.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == 501 {
			return RespondItems(c, []cpuFlagResponse{})
		}
		return mapProxmoxError(err)
	}

	result := make([]cpuFlagResponse, 0, len(flags))
	for _, f := range flags {
		result = append(result, cpuFlagResponse{
			Name:        f.Name,
			Description: f.Description,
			SupportedOn: f.SupportedOn,
		})
	}

	return RespondItems(c, result)
}

// --- Resource pools ---

type resourcePoolResponse struct {
	PoolID  string `json:"poolid"`
	Comment string `json:"comment,omitempty"`
}

// ListResourcePools handles GET /api/v1/clusters/:cluster_id/pools.
func (h *VMHandler) ListResourcePools(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	pools, err := pxClient.GetResourcePools(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}

	result := make([]resourcePoolResponse, 0, len(pools))
	for _, p := range pools {
		result = append(result, resourcePoolResponse{
			PoolID:  p.PoolID,
			Comment: p.Comment,
		})
	}

	return RespondItems(c, result)
}

// GetNextVMID answers the VMID Proxmox would give a new guest, past one kept
// for a customer's container (nextFreeVMID). Proxmox applies the cluster's
// next-id range and, from 9.3, its "unique" setting, which never suggests a
// VMID that was used before; Nexara's inventory knows neither.
func (h *VMHandler) GetNextVMID(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	vmid, err := nextFreeVMID(c, h.queries, pxClient, clusterID)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"vmid": vmid})
}

// --- Network bridges ---

type networkBridgeResponse struct {
	Iface   string `json:"iface"`
	Active  bool   `json:"active"`
	Address string `json:"address,omitempty"`
	CIDR    string `json:"cidr,omitempty"`
}

// ListBridges handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/bridges:
// what a NIC can attach to, the Linux and OVS bridges and SDN VNets (any_bridge).
func (h *VMHandler) ListBridges(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node_name")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	ifaces, err := pxClient.GetNetworkBridges(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	isVNet := func(i proxmox.NetworkInterface) bool { return i.Type == "vnet" }
	if slices.ContainsFunc(ifaces, isVNet) {
		shown, err := mayListVNets(c, clusterID)
		if err != nil {
			return err
		}
		if !shown {
			ifaces = slices.DeleteFunc(ifaces, isVNet)
		}
	}

	var bridges []networkBridgeResponse
	for _, iface := range ifaces {
		bridges = append(bridges, networkBridgeResponse{
			Iface:   iface.Iface,
			Active:  iface.Active == 1,
			Address: iface.Address,
			CIDR:    iface.CIDR,
		})
	}

	return RespondItems(c, bridges)
}

// mayListVNets reports whether a NIC picker shows the caller the cluster's SDN VNets:
// to one who may see them on the SDN pages (view:network) or attach a NIC to one
// (manage:vm or manage:container), as Proxmox lists a VNet only to whoever may audit
// or use it (pve-network get_local_vnets: SDN.Audit or SDN.Use).
func mayListVNets(c fiber.Ctx, clusterID uuid.UUID) (bool, error) {
	for _, need := range [...][2]string{{"view", "network"}, {"manage", "vm"}, {"manage", "container"}} {
		if ok, err := hasClusterPerm(c, need[0], need[1], clusterID); err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// --- Guest Agent ---

type guestAgentResponse struct {
	Running bool                 `json:"running"`
	OSInfo  *proxmox.GuestOSInfo `json:"os_info,omitempty"`
	// Hostname is the agent's get-host-name answer; os_info.name is the OS.
	Hostname          string                          `json:"hostname,omitempty"`
	NetworkInterfaces []proxmox.GuestNetworkInterface `json:"network_interfaces,omitempty"`
}

// GetGuestAgentInfo handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/agent.
func (h *VMHandler) GetGuestAgentInfo(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	info, err := readGuestAgent(c.Context(), pxClient, node.Name, int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(info)
}

// readGuestAgent is what a VM's guest agent reports, or running=false when the
// agent is not answering.
func readGuestAgent(ctx context.Context, px *proxmox.Client, node string, vmid int) (guestAgentResponse, error) {
	osInfo, err := px.GetGuestAgentOSInfo(ctx, node, vmid)
	if proxmox.IsAgentRefused(err) {
		// An agent that refuses even get-osinfo (a frozen one does) is there but
		// says nothing the card can list: running, so the card can show why.
		return guestAgentResponse{Running: true}, nil
	}
	if err != nil || osInfo == nil {
		return guestAgentResponse{}, err
	}

	// Like the hostname, one row: a refusal loses the interfaces, not the card.
	ifaces, err := px.GetGuestAgentNetworkInterfaces(ctx, node, vmid)
	if err != nil && !proxmox.IsAgentRefused(err) {
		return guestAgentResponse{}, err
	}

	// The hostname is one row of the card, so an agent that refuses the
	// command (qemu-ga --block-rpcs) loses that row, not the whole card.
	hostname, err := px.GetGuestAgentHostName(ctx, node, vmid)
	if err != nil {
		slog.Debug("guest agent hostname unread", "node", node, "vmid", vmid, "error", err)
	}

	return guestAgentResponse{
		Running:           true,
		OSInfo:            osInfo,
		Hostname:          hostname,
		NetworkInterfaces: ifaces,
	}, nil
}

// --- Block Jobs ---

// blockJobsTimeout bounds the monitor read, above the 25 s PVE itself waits
// on QEMU: a stuck QEMU — on a hung storage backend, say — is then answered by
// PVE's own timeout, and Nexara never gives up on a pvedaemon worker that is
// still waiting and asks again, which with every worker tied up would stall
// the node's API.
const blockJobsTimeout = 30 * time.Second

// errBlockJobsUnanswered is a monitor read that outran blockJobsTimeout.
var errBlockJobsUnanswered = errors.New("block jobs read unanswered")

// blockJobsResponse is a VM's QEMU block jobs, or running=false when PVE says
// the VM is not running.
type blockJobsResponse struct {
	Running  bool               `json:"running"`
	Jobs     []proxmox.BlockJob `json:"jobs"`
	Unparsed []string           `json:"unparsed"`
}

// GetBlockJobs handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/block-jobs.
// It sends QEMU's monitor one fixed, read-only command (see
// proxmox.Client.GetBlockJobs); nothing the caller sends reaches it.
func (h *VMHandler) GetBlockJobs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}

	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	// Every viewer of the VM polls; while one read is out, the others wait for
	// it rather than each taking a pvedaemon worker of their own.
	v, err, _ := h.blockJobs.Do(clusterID.String()+"/"+strconv.Itoa(int(vm.Vmid)), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), blockJobsTimeout)
		defer cancel()
		jobs, err := pxClient.GetBlockJobs(ctx, node.Name, int(vm.Vmid))
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errBlockJobsUnanswered
		}
		return jobs, err
	})
	switch {
	case err == nil:
		jobs, _ := v.(proxmox.BlockJobs)
		return c.JSON(blockJobsResponse{Running: true, Jobs: jobs.Jobs, Unparsed: jobs.Unparsed})
	case proxmox.IsGuestNotRunningError(err):
		return c.JSON(blockJobsResponse{Jobs: []proxmox.BlockJob{}, Unparsed: []string{}})
	case errors.Is(err, errBlockJobsUnanswered):
		return fiber.NewError(fiber.StatusBadGateway,
			fmt.Sprintf("Proxmox did not answer within %s.", blockJobsTimeout))
	}
	return mapProxmoxError(err)
}

// --- ISO Listing ---

type isoResponse struct {
	Volid   string `json:"volid"`
	Storage string `json:"storage"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	CTime   int64  `json:"ctime"`
}

// ListNodeISOs aggregates ISO images from all ISO-capable storage pools on a node.
func (h *VMHandler) ListNodeISOs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node_name")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	pools, err := pxClient.GetStoragePools(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}

	var isos []isoResponse
	for _, pool := range pools {
		if !strings.Contains(pool.Content, "iso") {
			continue
		}
		items, err := pxClient.GetStorageContent(c.Context(), nodeName, pool.Storage)
		if err != nil {
			// Skip pools that error (e.g. offline storage)
			continue
		}
		for _, item := range items {
			if item.Content != "iso" {
				continue
			}
			isos = append(isos, isoResponse{
				Volid:   item.Volid,
				Storage: pool.Storage,
				Name:    proxmox.VolumeFilename(item.Volid),
				Size:    int64(item.Size),
				CTime:   int64(item.CTime),
			})
		}
	}

	if isos == nil {
		isos = []isoResponse{}
	}

	return RespondItems(c, isos)
}

// ChangeMedia mounts or ejects a CD-ROM ISO on a VM.
// It picks the CD-ROM drive with mediaTarget (never the cloud-init drive or a
// disk) from the VM config and writes the
// change synchronously, so the "ok" it answers with means the media really
// changed — and a hotplug rejection comes back as this request's 400 rather
// than as a 200 followed by a task nobody opened. A running guest sees the
// change without a reboot either way: hotplug is a property of the config
// update, not of the verb that asked for it.
func (h *VMHandler) ChangeMedia(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	volid := p.String("volid")         // an ISO or "none": the route's pattern
	device, _ := p.OptString("device") // optional drive key, the route's pattern

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	// Read current config to find existing CD-ROM device key.
	config, err := pxClient.GetVMConfig(c.Context(), node.Name, int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}

	cdromKey, value, err := mediaTarget(config, device, volid)
	if err != nil {
		return err
	}
	// Ejecting with no CD-ROM device: nothing to do.
	if cdromKey == "" {
		return c.JSON(fiber.Map{"status": "ok"})
	}

	// Synchronous: a media change is a config edit, not a long-running job, so
	// there is no task worth tracking and every failure mode belongs in this
	// response rather than in an audit row that already claimed success.
	if err := pxClient.SetVMConfig(c.Context(), node.Name, int(vm.Vmid), map[string]string{
		cdromKey: value,
	}); err != nil {
		return mapProxmoxError(err)
	}

	// Audit log.
	action := "media_mount"
	if volid == "none" {
		action = "media_eject"
	}
	mediaDetails, _ := json.Marshal(map[string]interface{}{
		"device": cdromKey,
		"volid":  volid,
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), action, mediaDetails)
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), action)

	return c.JSON(fiber.Map{"status": "ok", "device": cdromKey})
}

// MigrateVM handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/migrate.
func (h *VMHandler) MigrateVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	target := p.String("target")

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}

	params := proxmox.MigrateParams{Target: target, Online: p.Bool("online"), BWLimit: optIntPtr(p.OptInt("bwlimit"))}
	if err := requireBandwidthOverridePerm(c, pxClient, clusterID, "migration", "cluster", params.BWLimit); err != nil {
		return err
	}
	// Proxmox refuses a parameter its node does not know, so each is sent only to
	// a node whose version has it.
	if skip, _ := p.OptBool("skip_config_check"); skip {
		if !proxmox.NodeVersionAtLeast(node.PveVersion, proxmox.CapNodeMigrateSkipConfigCheck) {
			return fiber.NewError(fiber.StatusBadRequest,
				"skip_config_check requires Proxmox VE "+proxmox.CapNodeMigrateSkipConfigCheck+" or newer on "+node.Name)
		}
		params.SkipConfigCheck = true
	}
	if conntrack, _ := p.OptBool("with_conntrack_state"); conntrack {
		targetNode, lookErr := h.queries.GetNodeByClusterAndName(c.Context(), db.GetNodeByClusterAndNameParams{ClusterID: clusterID, Name: target})
		if !proxmox.NodeVersionAtLeast(node.PveVersion, proxmox.CapNodeMigrateConntrack) ||
			lookErr != nil || !proxmox.NodeVersionAtLeast(targetNode.PveVersion, proxmox.CapNodeMigrateConntrack) {
			return fiber.NewError(fiber.StatusBadRequest,
				"with_conntrack_state requires Proxmox VE "+proxmox.CapNodeMigrateConntrack+" or newer on both nodes")
		}
		params.WithConntrackState = true
	}
	// What Proxmox's Migrate window sends for a running VM with local disks; a
	// preconditions read that fails leaves the request as it was.
	if pre, preErr := pxClient.GetVMMigratePreconditions(c.Context(), node.Name, int(vm.Vmid)); preErr == nil && pre.LiveLocalDisks() {
		params.WithLocalDisks = true
		params.TargetStorage = p.String("target_storage")
	}

	upid, err := pxClient.MigrateVM(c.Context(), node.Name, int(vm.Vmid), params)
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "migrate",
		UPID:         upid,
		TaskType:     "qmigrate",
		Description:  "Migrate VM " + strconv.Itoa(int(vm.Vmid)) + " → " + target,
		Extra:        map[string]any{"vmid": vm.Vmid, "target": target},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindMigrationUpdate, "vm", vm.ID.String(), "migrate")

	return c.JSON(vmActionResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

type migrateLocalDiskResponse struct {
	VolID   string `json:"volid"`
	CDROM   bool   `json:"cdrom"`
	Unused  bool   `json:"unused"`
	VMState bool   `json:"vmstate"`
}

type migrateBlockingHAResponse struct {
	SID   string `json:"sid"`
	Cause string `json:"cause"`
}

type migrateIdentityResponse struct {
	Version         string `json:"version"`
	RequiredVersion string `json:"required_version"`
}

// migrateNodeRefusalResponse is why Proxmox refuses one node, each reason under
// Nexara's snake_case spelling of Proxmox's key.
type migrateNodeRefusalResponse struct {
	UnavailableStorages      []string                    `json:"unavailable_storages,omitempty"`
	UnavailableResources     []string                    `json:"unavailable_resources,omitempty"`
	BlockingHAResources      []migrateBlockingHAResponse `json:"blocking_ha_resources,omitempty"`
	GuestIdentityUnsupported *migrateIdentityResponse    `json:"guest_identity_unsupported,omitempty"`
}

type migratePreconditionsResponse struct {
	Running bool `json:"running"`
	// HasDBusVMState is whether the source node can carry the VM's conntrack state.
	HasDBusVMState bool                       `json:"has_dbus_vmstate"`
	LocalDisks     []migrateLocalDiskResponse `json:"local_disks"`
	// MovesLocalDisks is proxmox.MigratePreconditions.LiveLocalDisks: a migration
	// now copies local disks, so it is sent with-local-disks.
	MovesLocalDisks bool                                  `json:"moves_local_disks"`
	NotAllowedNodes map[string]migrateNodeRefusalResponse `json:"not_allowed_nodes"`
	// AllowedNodes is a VM's allowed_nodes (null for a container): what the
	// dialog offers a stopped VM, so a node refused for a reason this response
	// does not carry is still not offered.
	AllowedNodes *[]string `json:"allowed_nodes"`
}

// toMigratePreconditionsResponse is the answer of the VM and the container
// preconditions routes.
func toMigratePreconditionsResponse(pre *proxmox.MigratePreconditions) migratePreconditionsResponse {
	resp := migratePreconditionsResponse{
		Running:         bool(pre.Running),
		HasDBusVMState:  bool(pre.HasDBusVMState),
		LocalDisks:      make([]migrateLocalDiskResponse, 0, len(pre.LocalDisks)),
		MovesLocalDisks: pre.LiveLocalDisks(),
		NotAllowedNodes: make(map[string]migrateNodeRefusalResponse, len(pre.NotAllowedNodes)),
	}
	if pre.AllowedNodes.Known {
		resp.AllowedNodes = &pre.AllowedNodes.Nodes
	}
	for _, d := range pre.LocalDisks {
		resp.LocalDisks = append(resp.LocalDisks, migrateLocalDiskResponse{VolID: d.VolID, CDROM: bool(d.CDROM), Unused: bool(d.Unused), VMState: bool(d.VMState)})
	}
	for node, why := range pre.NotAllowedNodes {
		r := migrateNodeRefusalResponse{UnavailableStorages: why.UnavailableStorages, UnavailableResources: why.UnavailableResources}
		for _, ha := range why.BlockingHAResources {
			r.BlockingHAResources = append(r.BlockingHAResources, migrateBlockingHAResponse(ha))
		}
		if id := why.GuestIdentityUnsupported; id != nil {
			r.GuestIdentityUnsupported = &migrateIdentityResponse{Version: id.Version, RequiredVersion: id.RequiredVersion}
		}
		resp.NotAllowedNodes[node] = r
	}
	return resp
}

// GetVMMigratePreconditions handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/migrate.
func (h *VMHandler) GetVMMigratePreconditions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	vm, node, _, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	pre, err := pxClient.GetVMMigratePreconditions(c.Context(), node.Name, int(vm.Vmid))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(toMigratePreconditionsResponse(pre))
}

// ListNodeUSBDevices handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/hardware/usb.
func (h *VMHandler) ListNodeUSBDevices(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node_name")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	devices, err := pxClient.ListNodeUSBDevices(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, devices)
}

// ListNodePCIDevices handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/hardware/pci.
func (h *VMHandler) ListNodePCIDevices(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node_name")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	devices, err := pxClient.ListNodePCIDevices(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, devices)
}

// ListNodePCIMdevTypes handles GET
// /api/v1/clusters/:cluster_id/nodes/:node_name/hardware/pci/:id/mdev: the
// mediated device types of a PCI device or mapping on the node, for the PCI
// dialog's MDev Type. A PCI address arrives with its colons percent-encoded
// (the path keeps reserved escapes; see upidParam), so it is decoded first.
func (h *VMHandler) ListNodePCIMdevTypes(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	source, err := url.PathUnescape(p.String("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "id is not a PCI address or mapping id")
	}

	// A mapping's id (never with the "." a PCI address has) takes pve-manager
	// 8.2.9; a node whose version is not known is asked anyway.
	if !strings.Contains(source, ".") {
		node, err := h.queries.GetNodeByClusterAndName(c.Context(),
			db.GetNodeByClusterAndNameParams{ClusterID: clusterID, Name: p.String("node_name")})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to look up the node")
		}
		if err == nil {
			if err := refuseOnOlderNode("Listing a PCI mapping's mediated device types",
				proxmox.CapNodePCIMdevByMapping, node); err != nil {
				return err
			}
		}
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	types, err := pxClient.ListNodePCIMdevTypes(c.Context(), p.String("node_name"), source)
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, types)
}

// SetVMPool handles PUT /api/v1/clusters/:cluster_id/vms/:vm_id/pool.
// Moves a VM/CT into a pool (or removes from current pool if pool is empty).
func (h *VMHandler) SetVMPool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	// An EMPTY pool is the meaningful value here — it removes the guest
	// from whatever pool it is in — so the parameter carries no format;
	// every registered format rejects the empty string.
	newPool := strings.TrimSpace(p.String("pool"))

	// In this cluster, specifically. The VMID read off this row is sent to
	// the PATH cluster's Proxmox below, so a guest resolved from another
	// cluster would have its number applied to whatever guest happens to
	// carry it here.
	vm, err := h.guestInCluster(c, clusterID, vmID)
	if err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	vmidStr := strconv.Itoa(int(vm.Vmid))
	oldPool := vm.Pool

	// Before PVE 8.1 a move is two calls (leave, then join) and a nested pool id
	// does not fit; 8.1+ does it in one request.
	twoCalls := func() error {
		if oldPool != "" && oldPool != newPool {
			if err := pxClient.UpdateResourcePool(c.Context(), oldPool, proxmox.UpdatePoolParams{
				VMs:    vmidStr,
				Delete: "1",
			}, proxmox.PoolPathFormVersion); err != nil {
				return err
			}
		}
		if newPool != "" && newPool != oldPool {
			return pxClient.UpdateResourcePool(c.Context(), newPool, proxmox.UpdatePoolParams{VMs: vmidStr}, proxmox.PoolPathFormVersion)
		}
		return nil
	}
	// An unknown version tries the one request first; an older cluster's
	// pveproxy answers it 501 (no such method) and the two calls take over.
	atomicMove := true
	if cluster, cerr := h.queries.GetCluster(c.Context(), clusterID); cerr == nil {
		if _, _, _, known := proxmox.ParseVersion(cluster.PveVersion); known {
			atomicMove = proxmox.VersionAtLeast(cluster.PveVersion, proxmox.CapPoolMove)
		}
	}
	if atomicMove {
		err = pxClient.SetGuestPool(c.Context(), vm.Vmid, oldPool, newPool)
		var apiErr *proxmox.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented {
			err = twoCalls()
		}
	} else {
		err = twoCalls()
	}
	if err != nil {
		return mapProxmoxError(err)
	}

	// Update local DB immediately so the UI reflects the change.
	if err := h.queries.UpdateVMPool(c.Context(), db.UpdateVMPoolParams{
		ID:   vmID,
		Pool: newPool,
	}); err != nil {
		// Non-fatal: collector will sync eventually.
		_ = err
	}

	details, _ := json.Marshal(map[string]string{"old_pool": oldPool, "new_pool": newPool})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "vm", vmID.String(), "set_pool", details)
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindVMStateChange, "vm", vmID.String(), "set_pool")

	return c.JSON(fiber.Map{"pool": newPool})
}
