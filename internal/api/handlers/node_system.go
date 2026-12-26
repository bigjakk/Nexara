package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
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
		return InternalError(err, "Failed to list nodes")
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

// nodeSubscriptionTimeout bounds a subscription write: the node contacts the shop.
const nodeSubscriptionTimeout = 60 * time.Second

// SetNodeSubscriptionKey handles PUT …/nodes/:node_name/subscription. The key is
// write-only: it reaches Proxmox in this one body, is not logged and not in the
// audit row, and Proxmox's error text is scrubbed of it by the client.
func (h *NodeHandler) SetNodeSubscriptionKey(c fiber.Ctx, p *apischema.Params) error {
	key := strings.TrimSpace(p.String("key")) // Proxmox's pattern allows padding and it trims
	return h.changeNodeSubscription(c, p, "subscription_key_set", func(ctx context.Context, px *proxmox.Client, node string) error {
		return px.SetNodeSubscriptionKey(ctx, node, key)
	})
}

// CheckNodeSubscription handles POST …/nodes/:node_name/subscription.
func (h *NodeHandler) CheckNodeSubscription(c fiber.Ctx, p *apischema.Params) error {
	return h.changeNodeSubscription(c, p, "subscription_checked", func(ctx context.Context, px *proxmox.Client, node string) error {
		return px.CheckNodeSubscription(ctx, node)
	})
}

// DeleteNodeSubscription handles DELETE …/nodes/:node_name/subscription.
func (h *NodeHandler) DeleteNodeSubscription(c fiber.Ctx, p *apischema.Params) error {
	return h.changeNodeSubscription(c, p, "subscription_key_removed", func(ctx context.Context, px *proxmox.Client, node string) error {
		return px.DeleteNodeSubscription(ctx, node)
	})
}

// changeNodeSubscription runs one subscription write, audits it with no details
// (the key and Proxmox's reply are never recorded) and answers the GET's view
// of the subscription as it now stands, so the key is never in a response.
func (h *NodeHandler) changeNodeSubscription(c fiber.Ctx, p *apischema.Params, action string,
	call func(context.Context, *proxmox.Client, string) error) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), nodeSubscriptionTimeout)
	defer cancel()
	// Proxmox writes the key before the shop check (Subscription.pm set), so a
	// failed or timed-out set has already replaced the node's old key: it is
	// audited too, with its outcome and never the key.
	outcome := func(result string) json.RawMessage {
		if action != "subscription_key_set" {
			return nil
		}
		details, _ := json.Marshal(map[string]string{"outcome": result})
		return details
	}
	if err := call(ctx, pxClient, nodeName); err != nil {
		mapped := mapProxmoxError(err)
		if action == "subscription_key_set" {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, action, outcome("failed"))
		}
		return mapped
	}
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, action, outcome("ok"))
	sub, err := pxClient.GetNodeSubscription(ctx, nodeName)
	if err != nil {
		// The write went through; the page reads the subscription again.
		return c.JSON(nodeSubscriptionResponse{})
	}
	h.storeNodeSettings(c.Context(), db.UpdateNodeSettingsParams{
		ClusterID:          clusterID,
		Name:               nodeName,
		SubscriptionStatus: pgtype.Text{String: sub.Status, Valid: true},
		SubscriptionLevel:  pgtype.Text{String: sub.Level, Valid: true},
	})
	return c.JSON(nodeSubscriptionForRead(*sub))
}
