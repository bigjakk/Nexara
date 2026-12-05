package handlers

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// nodeFirewallOptionsStaleMessage is the 409 a node options write answers when
// the options changed since the digest it carried was read.
const nodeFirewallOptionsStaleMessage = "This node's firewall options changed since they were loaded, so " +
	"nothing was changed. Reload them and try again."

// GetNodeFirewallOptions handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/options.
func (h *NodeHandler) GetNodeFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetNodeFirewallOptions(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(opts)
}

// nodeFirewallOptionFloors are the options a node older than the release that
// brought them refuses outright (an unknown parameter fails the whole request).
var nodeFirewallOptionFloors = map[string]string{
	"nftables":          proxmox.CapNodeFirewallNftables,
	"log_level_forward": proxmox.CapNodeFirewallForward,
}

// SetNodeFirewallOptions handles PUT /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/options.
// Each option is sent only when the caller sent it, delete resets the ones it
// names, and the digest, when given, makes options changed since a 409.
func (h *NodeHandler) SetNodeFirewallOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	req := proxmox.NodeFirewallOptionsUpdate{Set: map[string]string{}, Delete: p.Strings("delete")}
	req.Digest, _ = p.OptString("digest")
	for _, key := range proxmox.NodeFirewallFlagKeys {
		if v, ok := p.OptInt(key); ok {
			req.Set[key] = strconv.FormatInt(v, 10)
		}
	}
	for _, key := range proxmox.NodeFirewallIntKeys {
		if v, ok := p.OptInt(key); ok {
			req.Set[key] = strconv.FormatInt(v, 10)
		}
	}
	// The helpers are an array of Proxmox's names, sent as its comma list.
	if helpers := p.Strings("nf_conntrack_helpers"); len(helpers) > 0 {
		req.Set["nf_conntrack_helpers"] = strings.Join(helpers, ",")
	}
	for _, key := range proxmox.NodeFirewallStringKeys {
		if key == "nf_conntrack_helpers" {
			continue
		}
		if v, ok := p.OptString(key); ok {
			req.Set[key] = v
		}
	}
	if err := refuseSentAndDeleted(req.Set, req.Delete); err != nil {
		return err
	}
	if err := h.refuseNodeFirewallOptionsOnOlderNode(c, clusterID, nodeName, req); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.SetNodeFirewallOptions(c.Context(), nodeName, req); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, nodeFirewallOptionsStaleMessage, staleDigestPhrases, err)
	}
	set := make([]string, 0, len(req.Set))
	for key := range req.Set {
		set = append(set, key)
	}
	slices.Sort(set)
	details := map[string]any{"node": nodeName, "set": set}
	if len(req.Delete) > 0 {
		cleared := slices.Clone(req.Delete)
		slices.Sort(cleared)
		details["cleared"] = cleared
	}
	raw, _ := json.Marshal(details)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "firewall_options", nodeFirewallScope(nodeName),
		"firewall_options_updated", raw)
	return c.JSON(fiber.Map{"status": "ok"})
}

// refuseSentAndDeleted is the 400 for an option both given a value and named in
// delete: Proxmox would apply one of the two, and which depends on its order.
func refuseSentAndDeleted(set map[string]string, deleted []string) error {
	var both []string
	for _, key := range deleted {
		if _, ok := set[key]; ok {
			both = append(both, key)
		}
	}
	if len(both) == 0 {
		return nil
	}
	slices.Sort(both)
	return fiber.NewError(fiber.StatusBadRequest, strings.Join(both, ", ")+
		" is both set and in delete; send one or the other")
}

// refuseNodeFirewallOptionsOnOlderNode refuses, before Proxmox is asked, an
// option the node is known to be too old for, set or reset. A node of no known
// version is asked, and judges for itself.
func (h *NodeHandler) refuseNodeFirewallOptionsOnOlderNode(c fiber.Ctx, clusterID uuid.UUID, nodeName string, req proxmox.NodeFirewallOptionsUpdate) error {
	var used []string
	for key := range nodeFirewallOptionFloors {
		if _, ok := req.Set[key]; ok || slices.Contains(req.Delete, key) {
			used = append(used, key)
		}
	}
	if len(used) == 0 {
		return nil
	}
	slices.Sort(used)
	node, err := h.queries.GetNodeByClusterAndName(c.Context(), db.GetNodeByClusterAndNameParams{ClusterID: clusterID, Name: nodeName})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to look up the node")
	}
	for _, key := range used {
		if err := refuseOnOlderNode(key, nodeFirewallOptionFloors[key], node); err != nil {
			return err
		}
	}
	return nil
}
