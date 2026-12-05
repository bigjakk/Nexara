package handlers

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// ListTFA handles GET /clusters/:cluster_id/access/tfa.
func (h *AccessHandler) ListTFA(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	users, err := pxClient.ListAccessTFA(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, users)
}

// ListUserTFA handles GET /clusters/:cluster_id/access/tfa/:userid.
func (h *AccessHandler) ListUserTFA(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	entries, err := pxClient.ListAccessUserTFA(c.Context(), userid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, entries)
}

// GetTFAEntry handles GET /clusters/:cluster_id/access/tfa/:userid/:id.
func (h *AccessHandler) GetTFAEntry(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	id, err := accessParam(p.String("id"), "id")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	entry, err := pxClient.GetAccessTFAEntry(c.Context(), userid, id)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(entry)
}

// GetUserTFATypes handles GET /clusters/:cluster_id/access/users/:userid/tfa.
func (h *AccessHandler) GetUserTFATypes(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	types, err := pxClient.GetAccessUserTFATypes(c.Context(), userid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(types)
}

// UnlockUserTFA handles PUT /clusters/:cluster_id/access/users/:userid/unlock-tfa.
func (h *AccessHandler) UnlockUserTFA(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	wasLocked, err := pxClient.UnlockAccessUserTFA(c.Context(), userid)
	if err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"userid": userid, "was_locked": wasLocked})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_user", userid, "tfa_unlocked", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_user", userid, "tfa_unlocked")
	return c.JSON(fiber.Map{"was_locked": wasLocked})
}
