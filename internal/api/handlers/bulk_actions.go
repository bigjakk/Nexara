package handlers

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// wakeRefusals are the two answers of Proxmox's wakeonlan that are the
// caller's to fix, not a failure of the cluster: Nodes.pm dies with them (a
// plain 500) when the node is the one receiving the call and when no MAC is
// stored for the target.
var wakeRefusals = []string{"cannot wake my self", "No wake on LAN MAC address defined"}

// WakeNode handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/wakeonlan.
// The node that receives the call sends the packet, with the target's stored
// MAC; Proxmox refuses the receiving node and a node without one.
func (h *NodeHandler) WakeNode(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	mac, err := pxClient.WakeNode(c.Context(), nodeName)
	if err != nil {
		// mapProxmoxError hands over Proxmox's own sentence; a refusal that is
		// the caller's to fix keeps it, as a 400.
		mapped := mapProxmoxError(err)
		var fe *fiber.Error
		if errors.As(mapped, &fe) {
			for _, refusal := range wakeRefusals {
				if strings.Contains(fe.Message, refusal) {
					return fiber.NewError(fiber.StatusBadRequest, strings.TrimSpace(fe.Message))
				}
			}
		}
		return mapNamedOpError("wake node", err)
	}
	// The MAC identifies a machine and the audit log is readable by Viewers, so
	// it is answered to the caller and not recorded.
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "wakeonlan", nil)
	return c.JSON(fiber.Map{"status": "ok", "mac": mac})
}
