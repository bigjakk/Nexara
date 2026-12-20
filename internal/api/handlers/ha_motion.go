package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// haMotionResource is the RBAC resource of the guest kind an HA sid names, or
// "" for a kind Proxmox's migrate endpoint refuses ("Unknown service type").
func haMotionResource(sid string) string {
	switch {
	case strings.HasPrefix(sid, "vm:"):
		return "vm"
	case strings.HasPrefix(sid, "ct:"):
		return "container"
	}
	return ""
}

// haMoveAlong is the set of sids that move with sid: every resource in an
// enabled positive resource-affinity rule with it, transitively (the HA manager
// moves them to the same node). sid itself is not in the result.
func haMoveAlong(rules []proxmox.HARuleEntry, sid string) []string {
	seen := map[string]bool{sid: true}
	queue := []string{sid}
	var along []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for i := range rules {
			r := &rules[i]
			if r.Type != "resource-affinity" || r.Affinity != "positive" || r.Disable != 0 {
				continue
			}
			members := strings.Split(r.Resources, ",")
			for j := range members {
				members[j] = strings.TrimSpace(members[j])
			}
			hit := false
			for _, m := range members {
				hit = hit || m == cur
			}
			if !hit {
				continue
			}
			for _, m := range members {
				if m != "" && !seen[m] {
					seen[m] = true
					along = append(along, m)
					queue = append(queue, m)
				}
			}
		}
	}
	return along
}

// requireHAMotion holds the caller to the guest's own power permission, which
// the route's manage:ha does not carry, and returns the typed sid.
//
// HA migrate and relocate move a guest, and relocate stops it first. Proxmox
// asks Sys.Console on / for both, a permission with no guest in it, so manage:ha
// alone would let a caller move guests it may not move through their own
// routes. execute:<kind> on the cluster is what those routes ask, and it is
// asked of the sid's kind AND of every guest that goes along with it (an
// enabled positive resource-affinity rule moves its members together).
//
// A caller holding neither execute:vm nor execute:container is refused first,
// before any inventory or Proxmox lookup, so the route reveals neither that a
// VMID exists nor its kind. A bare VMID is typed from the inventory, then from
// Proxmox; an unknown kind is refused rather than guessed, and so are rules
// that cannot be read (before PVE 9 there are none, and nothing moves along).
func (h *HAHandler) requireHAMotion(c fiber.Ctx, pxClient *proxmox.Client, clusterID uuid.UUID, sid, what string) (string, error) {
	canVM, err := hasClusterPerm(c, "execute", "vm", clusterID)
	if err != nil {
		return "", err
	}
	canCT, err := hasClusterPerm(c, "execute", "container", clusterID)
	if err != nil {
		return "", err
	}
	if !canVM && !canCT {
		return "", fiber.NewError(fiber.StatusForbidden, what+" requires execute:vm or execute:container on this cluster")
	}
	can := map[string]bool{"vm": canVM, "container": canCT}

	typed := h.sidKey(c.Context(), clusterID, sid, haReportedSID(pxClient, sid))
	resource := haMotionResource(typed)
	if resource == "" {
		return "", fiber.NewError(fiber.StatusBadRequest,
			"Only a VM (vm:<vmid>) or a container (ct:<vmid>) can be moved through HA")
	}
	if !can[resource] {
		return "", fiber.NewError(fiber.StatusForbidden, what+" requires execute:"+resource+" on this cluster")
	}

	rules, err := pxClient.GetHARules(c.Context())
	switch {
	case err == nil:
	case proxmox.IsHARulesUnsupportedError(err):
		return typed, nil
	default:
		return "", mapProxmoxError(err)
	}
	for _, other := range haMoveAlong(rules, typed) {
		if kind := haMotionResource(other); kind != "" && !can[kind] {
			return "", fiber.NewError(fiber.StatusForbidden,
				what+" also moves "+other+", which requires execute:"+kind+" on this cluster")
		}
	}
	return typed, nil
}

// requireHAStatePower holds a write that sets a resource's requested state to
// the guest's own execute permission, as requireHAMotion does for a move: HA
// starts, stops or moves the guest to reach the state, which Proxmox asks
// Sys.Console on / for, a permission with no guest in it. "ignored" asks for no
// action and is the caller's to skip. Refused before any lookup when the caller
// holds neither execute permission. A sid whose kind cannot be told (a bare
// VMID neither the inventory nor Proxmox knows) needs both.
//
// It returns the typed sid (vm:N or ct:N) the kind was decided on, for the
// caller to send: a bare VMID sent on would be typed again by Proxmox, which
// could name another kind than the inventory did.
func (h *HAHandler) requireHAStatePower(c fiber.Ctx, clusterID uuid.UUID, sid string, reported func(context.Context) (string, error)) (string, error) {
	canVM, err := hasClusterPerm(c, "execute", "vm", clusterID)
	if err != nil {
		return "", err
	}
	canCT, err := hasClusterPerm(c, "execute", "container", clusterID)
	if err != nil {
		return "", err
	}
	if !canVM && !canCT {
		return "", fiber.NewError(fiber.StatusForbidden, "Setting an HA resource's requested state requires execute:vm or execute:container on this cluster")
	}
	typed := h.sidKey(c.Context(), clusterID, sid, reported)
	switch haMotionResource(typed) {
	case "vm":
		canCT = canVM
	case "container":
		canVM = canCT
	}
	if !canVM || !canCT {
		return "", fiber.NewError(fiber.StatusForbidden, "Setting this HA resource's requested state requires execute on its guest kind on this cluster")
	}
	return typed, nil
}

// requireHAMigrateOptionsEverywhere refuses skip_config_check and
// with_conntrack_state unless EVERY node knows them. The CRM that takes the
// command may run on any node; Proxmox sends the options only when all of them
// are 9.2.31 or newer and otherwise drops them with a log line, answering as if
// it had queued them. An unknown version counts as old. The floor is
// CapNodeHAMigrateOptions (9.2.31).
func (h *HAHandler) requireHAMigrateOptionsEverywhere(c fiber.Ctx, clusterID uuid.UUID, option string) error {
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to read the cluster's nodes")
	}
	for i := range nodes {
		if !proxmox.NodeVersionAtLeast(nodes[i].PveVersion, proxmox.CapNodeHAMigrateOptions) {
			return fiber.NewError(fiber.StatusBadRequest,
				option+" requires Proxmox VE "+proxmox.CapNodeHAMigrateOptions+" or newer on every node; "+nodes[i].Name+" is older or unknown")
		}
	}
	return nil
}

// MigrateResource handles POST /clusters/:cluster_id/ha/resources/:sid/migrate.
// The answer says the request was queued, never that the guest moved: the HA
// manager acts on it on a later round (see HAMigrationRequestStart). The target
// node is checked against the cluster by the declaration (node-name).
func (h *HAHandler) MigrateResource(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	node := p.String("node")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	sid, err := h.requireHAMotion(c, pxClient, clusterID, decodeParamValue(p.String("sid")), "Migrating an HA resource")
	if err != nil {
		return err
	}
	req := proxmox.HAMigrateParams{Node: node}
	// Both options are for a VM, bar skip_config_check, which a container has too.
	if skip, _ := p.OptBool("skip_config_check"); skip {
		if err := h.requireHAMigrateOptionsEverywhere(c, clusterID, "skip_config_check"); err != nil {
			return err
		}
		req.SkipConfigCheck = true
	}
	if conntrack, _ := p.OptBool("with_conntrack_state"); conntrack {
		if !strings.HasPrefix(sid, "vm:") {
			return fiber.NewError(fiber.StatusBadRequest, "with_conntrack_state is only for a VM")
		}
		if err := h.requireHAMigrateOptionsEverywhere(c, clusterID, "with_conntrack_state"); err != nil {
			return err
		}
		req.WithConntrackState = true
	}
	ans, err := pxClient.MigrateHAResource(c.Context(), sid, req)
	if err != nil {
		return mapProxmoxError(err)
	}
	return h.answerHAMotion(c, clusterID, sid, node, "migrate", ans, req.SkipConfigCheck, req.WithConntrackState)
}

// RelocateResource handles POST /clusters/:cluster_id/ha/resources/:sid/relocate.
func (h *HAHandler) RelocateResource(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	node := p.String("node")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	sid, err := h.requireHAMotion(c, pxClient, clusterID, decodeParamValue(p.String("sid")), "Relocating an HA resource, which stops its guest,")
	if err != nil {
		return err
	}
	ans, err := pxClient.RelocateHAResource(c.Context(), sid, node)
	if err != nil {
		return mapProxmoxError(err)
	}
	return h.answerHAMotion(c, clusterID, sid, node, "relocate", ans, false, false)
}

// answerHAMotion audits and answers what Proxmox said. With blockers Proxmox
// queues nothing (pve-ha-manager Manager.pm queue_resource_motion), so the
// answer is "blocked" and the audit row <verb>_blocked; otherwise it is
// "requested", with one row per guest that goes along. PVE 8 answers null, so
// the node asked for stands in for requested-node.
func (h *HAHandler) answerHAMotion(c fiber.Ctx, clusterID uuid.UUID, sid, node, verb string, ans *proxmox.HAMotionAnswer, skip, conntrack bool) error {
	if ans.SID == "" {
		ans.SID = sid
	}
	if ans.RequestedNode == "" {
		ans.RequestedNode = node
	}
	blocking := ans.BlockingResources
	if blocking == nil {
		blocking = []proxmox.HAMotionBlocker{}
	}
	along := ans.ComigratedResource
	if along == nil {
		along = []string{}
	}
	status, action := "requested", verb+"_requested"
	if len(blocking) > 0 {
		status, action = "blocked", verb+"_blocked"
	}
	detailMap := map[string]any{"sid": sid, "node": ans.RequestedNode}
	if name := resolveSIDName(c.Context(), h.queries, clusterID, sid); name != "" {
		detailMap["name"] = name
	}
	if len(along) > 0 {
		detailMap["comigrated"] = along
	}
	if len(blocking) > 0 {
		detailMap["blocking"] = blocking
	}
	if skip {
		detailMap["skip_config_check"] = 1
	}
	if conntrack {
		detailMap["with_conntrack_state"] = 1
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_resource", sid, action, details)
	if status == "requested" {
		for _, other := range along {
			row, _ := json.Marshal(map[string]any{"sid": other, "node": ans.RequestedNode, "requested_with": sid})
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_resource", other, action, row)
		}
	}
	h.publishHA(c, clusterID, sid, action)
	return c.JSON(fiber.Map{
		"status":               status,
		"sid":                  ans.SID,
		"requested_node":       ans.RequestedNode,
		"comigrated_resources": along,
		"blocking_resources":   blocking,
	})
}
