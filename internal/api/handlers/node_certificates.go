package handlers

import (
	"encoding/json"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A node's custom certificate. This file joins identitySecretFiles: the private
// key passes through the handler and goes to Proxmox and nowhere else. It is
// never put in an audit row, a log line, an event or an answer, and Proxmox's
// refusal text is scrubbed of it by the client (extraSecretFormKeys).

// nodeCertificateAnswer is what an upload or a delete answers: the installed
// certificate's info (an upload only) and what the change does to the pins.
//
// AffectsPin is about the cluster's pinned fingerprint (api_url): "yes" when
// the node is the one api_url names, "no" only when api_url is positively
// another member's direct address on :8006, and "may" otherwise (a host name, a
// VIP or proxy, an address not yet learned, a lookup that failed). For a cluster
// with no pin the first and the last are "ca": live calls go on if a trusted CA
// issued the new certificate, and stop if not. AffectsFailover
// is true when the node has an address and a recorded fingerprint, which is what
// endpoint failover trusts from the collector's next reading, with no operator
// in the loop. Nothing here re-pins.
type nodeCertificateAnswer struct {
	Certificate     *proxmox.NodeCertificate `json:"certificate,omitempty"`
	AffectsPin      string                   `json:"affects_pin"`
	AffectsFailover bool                     `json:"affects_failover"`
	Restarted       bool                     `json:"restarted"`
}

const (
	pinYes = "yes"
	pinMay = "may"
	pinNo  = "no"
	pinCA  = "ca"
)

// nodePinImpact classifies a change of node's certificate; see nodeCertificateAnswer.
// members are the cluster's nodes that have an address (ListNodeEndpoints).
func nodePinImpact(apiURL, node string, members []db.ListNodeEndpointsRow) (pin string, failover bool) {
	pin = pinMay
	host := proxmox.APIURLHost(apiURL)
	direct := proxmox.APIURLIsDirectToPVEProxy(apiURL)
	for _, m := range members {
		if m.Name != node {
			continue
		}
		failover = m.SslFingerprint != ""
	}
	if !direct || host == "" {
		return pin, failover
	}
	for _, m := range members {
		if !strings.EqualFold(m.Address, host) {
			continue
		}
		if m.Name == node {
			return pinYes, failover
		}
		return pinNo, failover
	}
	return pin, failover
}

// pinImpact reads what nodePinImpact needs. A failed read is "may", never "no".
func (h *ACMEHandler) pinImpact(c fiber.Ctx, clusterID uuid.UUID, node string) (string, bool) {
	cluster, err := h.queries.GetCluster(c.Context(), clusterID)
	if err != nil {
		return pinMay, false
	}
	members, err := h.queries.ListNodeEndpoints(c.Context(), clusterID)
	if err != nil {
		return pinMay, false
	}
	pin, failover := nodePinImpact(cluster.ApiUrl, node, members)
	if pin != pinNo && cluster.TlsFingerprint == "" {
		pin = pinCA
	}
	return pin, failover
}

// UploadNodeCustomCertificate handles POST /clusters/:cluster_id/nodes/:node/certificates/custom.
func (h *ACMEHandler) UploadNodeCustomCertificate(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	node := p.String("node")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	req := proxmox.UploadNodeCertificateParams{
		Certificates: p.String("certificates"),
		Key:          p.String("key"),
		Force:        p.Bool("force"),
		Restart:      p.Bool("restart"),
	}
	info, err := pxClient.UploadNodeCertificate(c.Context(), node, req)
	if err != nil {
		return mapProxmoxError(err)
	}
	// What the row says is the new certificate's fingerprint and the two flags —
	// never the chain or the key.
	details, _ := json.Marshal(map[string]any{
		"node": node, "fingerprint": info.Fingerprint, "key_supplied": req.Key != "",
		"force": req.Force, "restart": req.Restart,
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "certificate", node, "custom_uploaded", details)
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindACMEChange, "certificate", node, "custom_uploaded")
	pin, failover := h.pinImpact(c, clusterID, node)
	return c.JSON(nodeCertificateAnswer{
		Certificate: info, AffectsPin: pin, AffectsFailover: failover, Restarted: req.Restart,
	})
}

// DeleteNodeCustomCertificate handles DELETE /clusters/:cluster_id/nodes/:node/certificates/custom.
func (h *ACMEHandler) DeleteNodeCustomCertificate(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	node := p.String("node")
	restart := p.Bool("restart")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteNodeCertificate(c.Context(), node, restart); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"node": node, "restart": restart})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "certificate", node, "custom_deleted", details)
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindACMEChange, "certificate", node, "custom_deleted")
	pin, failover := h.pinImpact(c, clusterID, node)
	return c.JSON(nodeCertificateAnswer{AffectsPin: pin, AffectsFailover: failover, Restarted: restart})
}
