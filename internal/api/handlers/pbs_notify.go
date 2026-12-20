package handlers

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A Proxmox Backup Server's notifications are the cluster's (NotifyHandler) on
// another base: the same builders, the same redirect gate, the same digest
// rule. They differ in what the server is called, in how a server without a
// route answers (a 404 naming the path, which is worded as 501), in the version
// that refuses an expression, and in the audit, which PBS's History keeps
// under pbs_server. An endpoint's detail read can hold a webhook's URL,
// headers and body, so it needs manage:pbs; the secrets are write-only.

const (
	pbsNotifyNeedsMessage        = "Proxmox Backup Server notifications need 3.2 or newer."
	pbsNotifyWebhookNeedsMessage = "Proxmox Backup Server webhook endpoints need 3.2.13 or newer."
	pbsNotifyExpressionMessage   = "Proxmox Backup Server matcher expressions need " + proxmox.CapPBSNotifyMatchExpression + " or newer."
)

// mapPBSNotifyError answers a failed read or Test. offered, when set, is the
// sentence for a server that lacks the route: PBS's 404, which says nothing of
// the path, so only a route that names no object (a list, a create) can take
// it; a 404 on a named object stays a 404. Otherwise PBS's refusal with the
// privilege it asks (needID), or the shared mapping.
func mapPBSNotifyError(err error, needID, offered string) error {
	if offered != "" && errors.Is(err, proxmox.ErrNotFound) {
		return fiber.NewError(fiber.StatusNotImplemented, offered)
	}
	return mapPBSHostError(err, needID)
}

// mapPBSNotifyWriteError is mapPBSNotifyError for a write: a stale digest is 409,
// and so is a create that names a taken name (shared by endpoints and matchers).
func mapPBSNotifyWriteError(err error, taken, offered string) error {
	if errors.Is(err, proxmox.ErrForbidden) || (offered != "" && errors.Is(err, proxmox.ErrNotFound)) {
		return mapPBSNotifyError(err, "notifications-write", offered)
	}
	if taken != "" {
		if mapped := mapDuplicateNameError(taken, err); mapped != nil {
			var fe *fiber.Error
			if errors.As(mapped, &fe) && fe.Code == fiber.StatusConflict {
				return mapped
			}
		}
	}
	return mapPBSConfigError(err)
}

// pbsNotifyOffered is the sentence for a server without the route a create
// posts to: a webhook's own floor is later than the rest.
func pbsNotifyOffered(params proxmox.NotifyEndpointParams) string {
	if params.EndpointType() == "webhook" {
		return pbsNotifyWebhookNeedsMessage
	}
	return pbsNotifyNeedsMessage
}

// pbsNotifyRequest is what a notification route starts from.
type pbsNotifyRequest struct {
	pbsID  uuid.UUID
	scope  pgtype.UUID
	pbs    *proxmox.PBSClient
	notify *proxmox.NotifyClient
}

// pbsNotifyView gates a read (view:pbs) and builds the server's clients. The
// action is a literal here, as TestGuard_PBSServerRoutesGateThroughRequirePBSPerm
// reads it against the route's Description.
func (h *BackupHandler) pbsNotifyView(c fiber.Ctx, p *apischema.Params) (*pbsNotifyRequest, error) {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return nil, err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "view")
	if err != nil {
		return nil, err
	}
	return h.pbsNotifyOpen(c, pbsID, scope)
}

// pbsNotifyManage gates what writes, and an endpoint's detail read (manage:pbs).
func (h *BackupHandler) pbsNotifyManage(c fiber.Ctx, p *apischema.Params) (*pbsNotifyRequest, error) {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return nil, err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return nil, err
	}
	return h.pbsNotifyOpen(c, pbsID, scope)
}

func (h *BackupHandler) pbsNotifyOpen(c fiber.Ctx, pbsID uuid.UUID, scope pgtype.UUID) (*pbsNotifyRequest, error) {
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return nil, err
	}
	return &pbsNotifyRequest{pbsID: pbsID, scope: scope, pbs: client, notify: client.Notifications()}, nil
}

// pbsNotifyExpressionRefusal refuses, before PBS is asked, an expression (or
// migrate-to-expression) that a server known to be older than 4.2.10 would
// refuse as an unknown parameter. A server whose version is not read is not judged.
func pbsNotifyExpressionRefusal(ctx context.Context, client *proxmox.PBSClient) error {
	ver, err := client.GetVersion(ctx)
	if err != nil {
		return nil //nolint:nilerr // not judged: PBS answers the write itself
	}
	if nodeKnownOlder(ver.Full(), proxmox.CapPBSNotifyMatchExpression) {
		return fiber.NewError(fiber.StatusBadRequest, pbsNotifyExpressionMessage)
	}
	return nil
}

// ListPBSNotifyTargets handles GET /api/v1/pbs-servers/:pbs_id/notifications/targets.
func (h *BackupHandler) ListPBSNotifyTargets(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyView(c, p)
	if err != nil {
		return err
	}
	targets, err := r.notify.Targets(c.Context())
	if err != nil {
		return mapPBSNotifyError(err, "notifications", pbsNotifyNeedsMessage)
	}
	return RespondItems(c, targets)
}

// ListPBSNotifyMatchers handles GET …/notifications/matchers.
func (h *BackupHandler) ListPBSNotifyMatchers(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyView(c, p)
	if err != nil {
		return err
	}
	matchers, err := r.notify.Matchers(c.Context())
	if err != nil {
		return mapPBSNotifyError(err, "notifications", pbsNotifyNeedsMessage)
	}
	return RespondItems(c, matchers)
}

// ListPBSNotifyMatcherFields handles GET …/notifications/matcher-fields.
func (h *BackupHandler) ListPBSNotifyMatcherFields(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyView(c, p)
	if err != nil {
		return err
	}
	fields, err := r.notify.MatcherFields(c.Context())
	if err != nil {
		return mapPBSNotifyError(err, "notifications", pbsNotifyNeedsMessage)
	}
	return RespondItems(c, fields)
}

// ListPBSNotifyMatcherFieldValues handles GET …/notifications/matcher-field-values.
func (h *BackupHandler) ListPBSNotifyMatcherFieldValues(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyView(c, p)
	if err != nil {
		return err
	}
	values, err := r.notify.MatcherFieldValues(c.Context())
	if err != nil {
		return mapPBSNotifyError(err, "notifications", pbsNotifyNeedsMessage)
	}
	return RespondItems(c, values)
}

// GetPBSNotifyMatcher handles GET …/notifications/matchers/:name. migrate is
// read through OptBool: only a true is sent, because a server before 4.2.10
// refuses the parameter whatever its value.
func (h *BackupHandler) GetPBSNotifyMatcher(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyView(c, p)
	if err != nil {
		return err
	}
	migrate, _ := p.OptBool("migrate_to_expression")
	if migrate {
		if err := pbsNotifyExpressionRefusal(c.Context(), r.pbs); err != nil {
			return err
		}
	}
	matcher, err := r.notify.Matcher(c.Context(), p.String("name"), migrate)
	if err != nil {
		return mapPBSNotifyError(err, "notifications", "")
	}
	return c.JSON(matcher)
}

// GetPBSNotifyEndpoint handles GET …/notifications/endpoints/:type/:name: manage:pbs,
// because a webhook's URL, headers and body can hold a credential inline.
func (h *BackupHandler) GetPBSNotifyEndpoint(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	endpoint, err := r.notify.Endpoint(c.Context(), p.String("type"), p.String("name"))
	if err != nil {
		return mapPBSNotifyError(err, "notifications", "")
	}
	return c.JSON(endpoint)
}

// auditPBSNotify files a notification write on the server's History: the name and the
// names of the fields sent, never a value (a webhook's URL can carry a credential,
// and view:audit is a default Viewer grant).
func (h *BackupHandler) auditPBSNotify(c fiber.Ctx, r *pbsNotifyRequest, action, name string, extra map[string]any) {
	details := map[string]any{"name": name, "resource_name": name}
	for k, v := range extra {
		details[k] = v
	}
	h.auditPBS(c, r.scope, r.pbsID, "", action, details)
}

func (h *BackupHandler) createPBSNotifyEndpoint(c fiber.Ctx, p *apischema.Params, params proxmox.NotifyEndpointParams) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	name := p.String("name")
	if err := r.notify.CreateEndpoint(c.Context(), name, params); err != nil {
		return mapPBSNotifyWriteError(err, notifyNameTaken, pbsNotifyOffered(params))
	}
	h.auditPBSNotify(c, r, "pbs_notification_target_created", name, map[string]any{
		"type": params.EndpointType(), "fields": auditSentOf(params.Form(name, true)).names(),
	})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

func (h *BackupHandler) updatePBSNotifyEndpoint(c fiber.Ctx, p *apischema.Params, params proxmox.NotifyEndpointParams) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	name := p.String("name")
	if err := notifyDeleteConflict(params.Form(name, true)); err != nil {
		return err
	}
	redirect, digest, err := notifyRedirectCheck(c.Context(), r.notify, name, params)
	if err != nil {
		return mapPBSNotifyError(err, "notifications", "")
	}
	if redirect != nil {
		h.auditPBSNotify(c, r, "pbs_notification_credential_redirect_refused", name,
			map[string]any{"type": params.EndpointType(), "field": redirect.field})
		return errCredentialRedirect(redirect.addressNoun, redirect.credentialNoun)
	}
	params = notifyPinned(params, digest)
	if err := r.notify.UpdateEndpoint(c.Context(), name, params); err != nil {
		return mapPBSNotifyWriteError(err, "", "")
	}
	h.auditPBSNotify(c, r, "pbs_notification_target_updated", name, map[string]any{
		"type": params.EndpointType(), "fields": auditSentOf(params.Form(name, true)).names(),
	})
	return c.JSON(fiber.Map{"status": "ok"})
}

// CreatePBSNotifySendmail handles POST …/notifications/endpoints/sendmail.
func (h *BackupHandler) CreatePBSNotifySendmail(c fiber.Ctx, p *apischema.Params) error {
	return h.createPBSNotifyEndpoint(c, p, sendmailParams(p))
}

// CreatePBSNotifySMTP handles POST …/notifications/endpoints/smtp.
func (h *BackupHandler) CreatePBSNotifySMTP(c fiber.Ctx, p *apischema.Params) error {
	return h.createPBSNotifyEndpoint(c, p, smtpParams(p))
}

// CreatePBSNotifyGotify handles POST …/notifications/endpoints/gotify.
func (h *BackupHandler) CreatePBSNotifyGotify(c fiber.Ctx, p *apischema.Params) error {
	return h.createPBSNotifyEndpoint(c, p, gotifyParams(p))
}

// CreatePBSNotifyWebhook handles POST …/notifications/endpoints/webhook.
func (h *BackupHandler) CreatePBSNotifyWebhook(c fiber.Ctx, p *apischema.Params) error {
	return h.createPBSNotifyEndpoint(c, p, webhookParams(p))
}

// UpdatePBSNotifySendmail handles PUT …/notifications/endpoints/sendmail/:name.
func (h *BackupHandler) UpdatePBSNotifySendmail(c fiber.Ctx, p *apischema.Params) error {
	params := sendmailParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updatePBSNotifyEndpoint(c, p, params)
}

// UpdatePBSNotifySMTP handles PUT …/notifications/endpoints/smtp/:name.
func (h *BackupHandler) UpdatePBSNotifySMTP(c fiber.Ctx, p *apischema.Params) error {
	params := smtpParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updatePBSNotifyEndpoint(c, p, params)
}

// UpdatePBSNotifyGotify handles PUT …/notifications/endpoints/gotify/:name.
func (h *BackupHandler) UpdatePBSNotifyGotify(c fiber.Ctx, p *apischema.Params) error {
	params := gotifyParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updatePBSNotifyEndpoint(c, p, params)
}

// UpdatePBSNotifyWebhook handles PUT …/notifications/endpoints/webhook/:name.
func (h *BackupHandler) UpdatePBSNotifyWebhook(c fiber.Ctx, p *apischema.Params) error {
	params := webhookParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updatePBSNotifyEndpoint(c, p, params)
}

// DeletePBSNotifyEndpoint handles DELETE …/notifications/endpoints/:type/:name.
func (h *BackupHandler) DeletePBSNotifyEndpoint(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	typ, name := p.String("type"), p.String("name")
	if err := r.notify.DeleteEndpoint(c.Context(), typ, name); err != nil {
		return mapPBSNotifyWriteError(err, "", "")
	}
	h.auditPBSNotify(c, r, "pbs_notification_target_deleted", name, map[string]any{"type": typ})
	return c.JSON(fiber.Map{"status": "ok"})
}

// CreatePBSNotifyMatcher handles POST …/notifications/matchers.
func (h *BackupHandler) CreatePBSNotifyMatcher(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	name, params := p.String("name"), matcherParams(p)
	if params.Expression != "" {
		if err := pbsNotifyExpressionRefusal(c.Context(), r.pbs); err != nil {
			return err
		}
	}
	if err := r.notify.CreateMatcher(c.Context(), name, params); err != nil {
		return mapPBSNotifyWriteError(err, notifyNameTaken, "")
	}
	h.auditPBSNotify(c, r, "pbs_notification_matcher_created", name, map[string]any{"fields": matcherAuditFields(params)})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdatePBSNotifyMatcher handles PUT …/notifications/matchers/:name.
func (h *BackupHandler) UpdatePBSNotifyMatcher(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	name, params := p.String("name"), matcherParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	if err := notifyDeleteConflict(params.Form(name, true)); err != nil {
		return err
	}
	if params.Expression != "" {
		if err := pbsNotifyExpressionRefusal(c.Context(), r.pbs); err != nil {
			return err
		}
	}
	if err := r.notify.UpdateMatcher(c.Context(), name, params); err != nil {
		return mapPBSNotifyWriteError(err, "", "")
	}
	h.auditPBSNotify(c, r, "pbs_notification_matcher_updated", name, map[string]any{"fields": matcherAuditFields(params)})
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeletePBSNotifyMatcher handles DELETE …/notifications/matchers/:name.
func (h *BackupHandler) DeletePBSNotifyMatcher(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	name := p.String("name")
	if err := r.notify.DeleteMatcher(c.Context(), name); err != nil {
		return mapPBSNotifyWriteError(err, "", "")
	}
	h.auditPBSNotify(c, r, "pbs_notification_matcher_deleted", name, nil)
	return c.JSON(fiber.Map{"status": "ok"})
}

// TestPBSNotifyTarget handles POST …/notifications/targets/:name/test: PBS sends
// a test notification through the target, to whoever it reaches.
func (h *BackupHandler) TestPBSNotifyTarget(c fiber.Ctx, p *apischema.Params) error {
	r, err := h.pbsNotifyManage(c, p)
	if err != nil {
		return err
	}
	name := p.String("name")
	if err := r.notify.TestTarget(c.Context(), name); err != nil {
		return notifyTestError(c.Context(), r.notify, name, err, mapPBSNotifyError(err, "notifications-write", ""))
	}
	h.auditPBSNotify(c, r, "pbs_notification_target_tested", name, nil)
	return c.JSON(fiber.Map{"status": "ok"})
}
