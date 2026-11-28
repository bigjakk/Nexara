package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// GetNodeStatus handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/status:
// the node's status read live, as Proxmox's Summary reads it. The collector
// stores only the part the node list carries; boot mode, kernel and KSM are not
// stored.
func (h *NodeHandler) GetNodeStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	status, err := pxClient.GetNodeStatus(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(status)
}

// nodeSubscriptionResponse is what GET …/subscription answers: Proxmox's
// subscription read without its key, server ID and signature. The key and
// server ID are the enterprise repository's login and the signature signs an
// offline key; Proxmox shows them to Sys.Audit, but every built-in Viewer holds
// view:node, so they are returned to nobody. It is filled field by field, so a
// field added to proxmox.NodeSubscription reaches nobody until it is added here.
type nodeSubscriptionResponse struct {
	Status      string `json:"status"`
	Level       string `json:"level,omitempty"`
	Message     string `json:"message,omitempty"`
	ProductName string `json:"productname,omitempty"`
	Sockets     int    `json:"sockets,omitempty"`
	CheckTime   int64  `json:"checktime,omitempty"`
	NextDueDate string `json:"nextduedate,omitempty"`
	RegDate     string `json:"regdate,omitempty"`
	URL         string `json:"url,omitempty"`
}

// nodeSubscriptionForRead shapes a subscription read for the response.
func nodeSubscriptionForRead(sub proxmox.NodeSubscription) nodeSubscriptionResponse {
	return nodeSubscriptionResponse{
		Status:      sub.Status,
		Level:       sub.Level,
		Message:     sub.Message,
		ProductName: sub.ProductName,
		Sockets:     int(sub.Sockets),
		CheckTime:   int64(sub.CheckTime),
		NextDueDate: sub.NextDue,
		RegDate:     sub.RegDate,
		URL:         sub.URL,
	}
}

// GetNodeSubscription handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/subscription:
// the node's subscription read live, as Proxmox's Subscription panel reads it.
func (h *NodeHandler) GetNodeSubscription(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	sub, err := pxClient.GetNodeSubscription(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(nodeSubscriptionForRead(*sub))
}
