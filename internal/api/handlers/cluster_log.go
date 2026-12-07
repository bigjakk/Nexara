package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// GetClusterLog handles GET /api/v1/clusters/:cluster_id/log, Proxmox's cluster
// log. Proxmox decides how much of it the token may read.
func (h *VMHandler) GetClusterLog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	maxEntries, _ := p.OptInt("max")
	entries, err := pxClient.GetClusterLog(c.Context(), int(maxEntries))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, entries)
}

// GetClusterTotem handles GET /api/v1/clusters/:cluster_id/config/totem.
func (h *VMHandler) GetClusterTotem(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	totem, err := pxClient.GetClusterTotem(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(totem)
}

// qdeviceResponse is the QDevice's status under Nexara's key spelling. Every
// field is empty, and left out, where Proxmox answers {} for no QDevice.
type qdeviceResponse struct {
	State        string `json:"state,omitempty"`
	QNetdHost    string `json:"qnetd_host,omitempty"`
	Algorithm    string `json:"algorithm,omitempty"`
	TieBreaker   string `json:"tie_breaker,omitempty"`
	Model        string `json:"model,omitempty"`
	EchoReply    string `json:"echo_reply,omitempty"`
	LastPollCall string `json:"last_poll_call,omitempty"`
}

// GetQDeviceStatus handles GET /api/v1/clusters/:cluster_id/config/qdevice.
func (h *VMHandler) GetQDeviceStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	status, err := pxClient.GetQDeviceStatus(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(qdeviceResponse(*status))
}
