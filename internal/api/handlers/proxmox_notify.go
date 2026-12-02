package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// NotifyHandler serves Proxmox's own notification system (targets, endpoints and
// matchers, /cluster/notifications), declared in
// internal/api/registry_proxmox_notify.go with the permission each route needs. It is
// not Nexara's alert notification channels (AlertHandler): the two share
// nothing but a word.
//
// An endpoint's single read carries a webhook's URL, headers and body, which
// can hold a credential inline, so it is declared manage:cluster and answers
// as Proxmox does; the secrets themselves (an SMTP password, a Gotify token, a
// webhook's secret values) are write-only and never come back.
type NotifyHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewNotifyHandler creates a new NotifyHandler.
func NewNotifyHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *NotifyHandler {
	return &NotifyHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

// notifyNeedsVersionMessage is the answer on a cluster that has no notification
// API: Proxmox's own 501 for a path it does not know.
const notifyNeedsVersionMessage = "Proxmox VE notifications need 8.1."

// mapNotifyError is mapProxmoxError, with a cluster before 8.1 answered in
// words: Proxmox's 501 on /cluster/notifications is its dispatcher not finding
// the path.
func mapNotifyError(err error) error {
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented {
		return fiber.NewError(fiber.StatusNotImplemented, notifyNeedsVersionMessage)
	}
	return mapProxmoxError(err)
}

// notifyClient is the cluster's notification API.
func (h *NotifyHandler) notifyClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.NotifyClient, error) {
	pxClient, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return nil, err
	}
	return pxClient.Notifications(), nil
}

// ListTargets handles GET /clusters/:cluster_id/notifications/targets.
func (h *NotifyHandler) ListTargets(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	targets, err := client.Targets(c.Context())
	if err != nil {
		return mapNotifyError(err)
	}
	return RespondItems(c, targets)
}

// ListMatchers handles GET /clusters/:cluster_id/notifications/matchers.
func (h *NotifyHandler) ListMatchers(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	matchers, err := client.Matchers(c.Context())
	if err != nil {
		return mapNotifyError(err)
	}
	return RespondItems(c, matchers)
}

// ListMatcherFields handles GET /clusters/:cluster_id/notifications/matcher-fields.
func (h *NotifyHandler) ListMatcherFields(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	fields, err := client.MatcherFields(c.Context())
	if err != nil {
		return mapNotifyError(err)
	}
	return RespondItems(c, fields)
}

// ListMatcherFieldValues handles GET /clusters/:cluster_id/notifications/matcher-field-values.
func (h *NotifyHandler) ListMatcherFieldValues(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	values, err := client.MatcherFieldValues(c.Context())
	if err != nil {
		return mapNotifyError(err)
	}
	return RespondItems(c, values)
}

// GetMatcher handles GET /clusters/:cluster_id/notifications/matchers/:name.
func (h *NotifyHandler) GetMatcher(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	// Read through OptBool: only a true is sent, because a Proxmox before
	// 9.2.26 refuses the parameter, whatever its value.
	migrate, _ := p.OptBool("migrate_to_expression")
	if migrate {
		if err := h.notifyExpressionRefusal(c, clusterID); err != nil {
			return err
		}
	}
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	matcher, err := client.Matcher(c.Context(), p.String("name"), migrate)
	if err != nil {
		return mapNotifyError(err)
	}
	return c.JSON(matcher)
}

// GetEndpoint handles GET /clusters/:cluster_id/notifications/endpoints/:type/:name.
func (h *NotifyHandler) GetEndpoint(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	endpoint, err := client.Endpoint(c.Context(), p.String("type"), p.String("name"))
	if err != nil {
		return mapNotifyError(err)
	}
	return c.JSON(endpoint)
}

// notifyExpressionFloor is the release whose every node must be at least this
// for Proxmox to accept a matcher expression (Notifications.pm
// $matcher_expressions_version); proxmox.CapNodeNotifyMatchExpression.
const notifyExpressionFloor = proxmox.CapNodeNotifyMatchExpression

// notifyExpressionRefusal refuses, before Proxmox is asked, what a cluster with
// a node below 9.2.26 would refuse: a matcher expression, or migrate-to-expression,
// which an older node does not know. A node of no known version is not judged,
// as Proxmox does not judge one that has not published its version.
func (h *NotifyHandler) notifyExpressionRefusal(c fiber.Ctx, clusterID uuid.UUID) error {
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to look up the cluster's nodes")
	}
	versions := make([]string, 0, len(nodes))
	for _, n := range nodes {
		versions = append(versions, n.PveVersion)
	}
	return notifyExpressionFloorRefusal(versions)
}

// notifyExpressionFloorRefusal is the refusal for these stored node versions,
// in Proxmox's sentence (Notifications.pm ensure_expression_supported_if_used).
func notifyExpressionFloorRefusal(nodeVersions []string) error {
	for _, v := range nodeVersions {
		if nodeKnownOlder(v, notifyExpressionFloor) {
			return fiber.NewError(fiber.StatusBadRequest,
				"At least one cluster node does not support matcher expressions. "+
					"Please upgrade pve-manager to at least "+notifyExpressionFloor+".")
		}
	}
	return nil
}
