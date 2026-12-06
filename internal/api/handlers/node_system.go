package handlers

import (
	"encoding/json"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetZFSPool handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs/:pool_name.
func (h *NodeHandler) GetZFSPool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	detail, err := pxClient.GetZFSPoolDetail(c.Context(), nodeName, p.String("pool_name"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(detail)
}

// nodeHostsChangedMessage is the 409 a hosts write gets when Proxmox's digest check refuses it.
const nodeHostsChangedMessage = "The hosts file changed since it was loaded. Reload it and apply your edit again."

// GetNodeHosts handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/hosts:
// the whole /etc/hosts and the digest the write must send back.
func (h *NodeHandler) GetNodeHosts(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	hosts, err := pxClient.GetNodeHosts(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(hosts)
}

// SetNodeHosts handles PUT /api/v1/clusters/:cluster_id/nodes/:node_name/hosts.
// The audit row counts lines and bytes and never carries the text.
func (h *NodeHandler) SetNodeHosts(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	text, digest := p.String("data"), p.String("digest")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// A line naming a cluster member decides where the cluster reaches it
	// (pmxcfs announces the address, Nexara stores it and follows it), so an
	// edit of one, or of a loopback line, is a cluster-level change. The file
	// is read pinned to the digest the edit was made from.
	current, err := pxClient.GetNodeHosts(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	if current.Digest != digest {
		return fiber.NewError(fiber.StatusConflict, nodeHostsChangedMessage)
	}
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list nodes")
	}
	members := make([]string, 0, len(nodes))
	for _, n := range nodes {
		members = append(members, n.Name)
	}
	// A node Proxmox lists that the collector has not stored yet is a member
	// too; a failed read refuses the write rather than guess.
	live, err := pxClient.GetNodes(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	for _, n := range live {
		members = append(members, n.Node)
	}
	if hostsTouchMembers(current.Data, text, members) {
		ok, err := hasClusterPerm(c, "manage", "cluster", clusterID)
		if err != nil {
			return err
		}
		if !ok {
			return fiber.NewError(fiber.StatusForbidden,
				"This edit changes a line that names a cluster node or a loopback address, which decides where the cluster reaches that node. It needs manage:cluster as well as manage:node.")
		}
	}
	if err := pxClient.SetNodeHosts(c.Context(), nodeName, text, digest); err != nil {
		if isProxmoxBodyTooLarge(err) {
			return fiber.NewError(fiber.StatusRequestEntityTooLarge, proxmoxRequestTooLargeMessage)
		}
		return mapProxmoxDieError(fiber.StatusConflict, nodeHostsChangedMessage, staleDigestPhrases, err)
	}
	details, _ := json.Marshal(map[string]int{
		"lines": strings.Count(text, "\n") + boolToInt(text != "" && !strings.HasSuffix(text, "\n")),
		"bytes": len(text),
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "hosts_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}
