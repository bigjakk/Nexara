package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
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
	if isProxmoxBodyTooLarge(err) {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, proxmoxRequestTooLargeMessage)
	}
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented {
		// Webhook endpoints came with 8.3; the rest of the API with 8.1.
		if strings.Contains(apiErr.Message, "endpoints/webhook") {
			return fiber.NewError(fiber.StatusNotImplemented, "Proxmox VE webhook endpoints need 8.3.")
		}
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
			return fiber.NewError(fiber.StatusBadRequest, notifyExpressionRefusalMessage())
		}
	}
	return nil
}

// notifyConfigChangedMessage answers a write whose digest no longer matches.
const notifyConfigChangedMessage = "Proxmox's notification configuration changed since this was opened. Reload and save again."

// mapNotifyWriteError is mapNotifyError for a write: a stale digest is 409, never
// a gateway failure, and a create that names a taken name is 409 too. Proxmox's
// own refusals (a builtin it will not delete, a header that is not base64) keep
// its words.
func mapNotifyWriteError(err error, taken string) error {
	var apiErr *proxmox.APIError
	if isProxmoxBodyTooLarge(err) || (errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented) {
		return mapNotifyError(err)
	}
	// Proxmox refuses any write while a stored matcher holds an expression and a
	// node is older than 9.2.26 (Notifications.pm ensure_expression_supported_if_used).
	if errors.As(err, &apiErr) && strings.Contains(strings.ToLower(apiErr.Message), "does not support matcher expressions") {
		return fiber.NewError(fiber.StatusBadRequest, notifyExpressionRefusalMessage())
	}
	if taken != "" {
		if mapped := mapDuplicateNameError(taken, err); mapped != nil {
			var fe *fiber.Error
			if errors.As(mapped, &fe) && fe.Code == fiber.StatusConflict {
				return mapped
			}
		}
	}
	return mapProxmoxDieError(fiber.StatusConflict, notifyConfigChangedMessage, staleDigestPhrases, err)
}

// notifyNameTaken is the 409 on a create whose name is another endpoint's
// or matcher's: names are shared across both in proxmox-notify.
const notifyNameTaken = "A notification target or matcher with that name already exists"

func notifyCommonFromParams(p *apischema.Params) proxmox.NotifyEndpointCommon {
	return proxmox.NotifyEndpointCommon{
		Comment: p.String("comment"),
		Disable: optBoolPtr(p.OptBool("disable")),
	}
}

// notifyUpdateFields is what only an update carries: the settings it clears and
// the digest it is pinned to.
func notifyUpdateFields(p *apischema.Params) (cleared []string, digest string) {
	return p.Strings("delete"), p.String("digest")
}

// notifyDeleteConflict refuses a key that an update both sends and clears.
// proxmox-notify clears first and then applies the sent value, so the update
// would read as unchanged to anything judging the sent value alone.
func notifyDeleteConflict(form url.Values) error {
	for _, key := range form["delete"] {
		if form.Has(key) {
			return fiber.NewError(fiber.StatusBadRequest, key+" cannot be set and deleted in one request")
		}
	}
	return nil
}

// notifyPinned pins an update that sent no digest to the digest of the read its
// redirect gate judged from, so a change made in between is refused (409).
func notifyPinned(params proxmox.NotifyEndpointParams, digest string) proxmox.NotifyEndpointParams {
	if digest == "" {
		return params
	}
	switch p := params.(type) {
	case proxmox.SendmailParams:
		p.Digest = cmp.Or(p.Digest, digest)
		return p
	case proxmox.SMTPParams:
		p.Digest = cmp.Or(p.Digest, digest)
		return p
	case proxmox.GotifyParams:
		p.Digest = cmp.Or(p.Digest, digest)
		return p
	case proxmox.WebhookParams:
		p.Digest = cmp.Or(p.Digest, digest)
		return p
	}
	return params
}

// notifyWebhookTestFailure is what a failed Test of a webhook target answers:
// its templates can render a secret through url-encode or json, which Proxmox's
// exact-match mask of its error text does not catch, so the text is withheld.
const notifyWebhookTestFailure = "The test notification failed. The reason is in the server's system log."

// notifyUnreachedTestFailure is what a failed Test of an SMTP or Gotify target answers
// when its text holds no reply of the target's server: what proxmox-notify says instead
// tells a refused port, a silent one and another protocol apart. How long the Test took
// still tells a refused port from a silent one (the clients' own timeouts).
const notifyUnreachedTestFailure = "The test notification could not connect to the target's server. " +
	"The reason is in the server's system log."

// notifyTellableRe is what a failed send may say of an SMTP or Gotify target, as every
// proxmox-notify release words it: the server's own reply, an SMTP reply code (lettre's
// "permanent error (535)") or an HTTP status (ureq 3's "http status: 401", ureq 2's
// "status code 401"), or an error of its own before it connects (its error.rs: the
// configuration, the notification, a template).
var notifyTellableRe = regexp.MustCompile(`(?:permanent|transient) error \(\d{3}\)|http status: \d{3}|status code \d{3}|` +
	`invalid configuration: |notification is invalid: |could not (?:render|load) notification template`)

// notifyTestError words a failed Test: err as Proxmox answered it, mapped as Nexara
// maps it. A sendmail target keeps its words; an SMTP or Gotify target keeps them only
// when notifyTellableRe finds them tellable (notifyUnreachedTestFailure otherwise); a
// webhook's, any other kind's and an unlisted target's are withheld. A refusal, a
// missing route and a failure that is not Proxmox's answer keep their words.
func notifyTestError(ctx context.Context, client *proxmox.NotifyClient, name string, err, mapped error) error {
	var fe *fiber.Error
	var apiErr *proxmox.APIError
	if !errors.As(err, &apiErr) || !errors.As(mapped, &fe) ||
		(fe.Code != fiber.StatusBadGateway && fe.Code != fiber.StatusBadRequest) {
		return mapped
	}
	answer := func(msg string) error {
		if fe.Code == fiber.StatusBadGateway {
			return fiber.NewError(fiber.StatusBadGateway, msg)
		}
		return fiber.NewError(fiber.StatusBadRequest, msg)
	}
	targets, listErr := client.Targets(ctx)
	if listErr != nil {
		return answer(notifyWebhookTestFailure) // its kind is unknown
	}
	for _, t := range targets {
		if t.Name != name {
			continue
		}
		switch t.Type {
		case "sendmail":
			return mapped
		case "smtp", "gotify":
			if notifyTellableRe.MatchString(fe.Message) {
				return mapped
			}
			return answer(notifyUnreachedTestFailure)
		}
		return answer(notifyWebhookTestFailure) // a webhook, or a kind added later
	}
	return answer(notifyWebhookTestFailure) // not listed: its kind is unknown
}

func notifySecrets(values []string) []proxmox.NotifySecret {
	out := make([]proxmox.NotifySecret, len(values))
	for i, v := range values {
		out[i] = proxmox.NotifySecret(v)
	}
	return out
}

// sendmailParams, smtpParams, gotifyParams and webhookParams read a request
// into one kind's params. Every field is sent only when set; an update clears
// through delete.
func sendmailParams(p *apischema.Params) proxmox.SendmailParams {
	return proxmox.SendmailParams{
		NotifyEndpointCommon: notifyCommonFromParams(p),
		Mailto:               p.Strings("mailto"), MailtoUser: p.Strings("mailto-user"),
		FromAddress: p.String("from-address"), Author: p.String("author"),
	}
}

func smtpParams(p *apischema.Params) proxmox.SMTPParams {
	return proxmox.SMTPParams{
		NotifyEndpointCommon: notifyCommonFromParams(p),
		Server:               p.String("server"), Port: optIntPtr(p.OptInt("port")), Mode: p.String("mode"),
		Username: p.String("username"), Password: proxmox.NotifySecret(p.String("password")),
		Mailto: p.Strings("mailto"), MailtoUser: p.Strings("mailto-user"),
		FromAddress: p.String("from-address"), Author: p.String("author"),
	}
}

func gotifyParams(p *apischema.Params) proxmox.GotifyParams {
	return proxmox.GotifyParams{
		NotifyEndpointCommon: notifyCommonFromParams(p),
		Server:               p.String("server"), Token: proxmox.NotifySecret(p.String("token")),
	}
}

func webhookParams(p *apischema.Params) proxmox.WebhookParams {
	return proxmox.WebhookParams{
		NotifyEndpointCommon: notifyCommonFromParams(p),
		URL:                  p.String("url"), Method: p.String("method"),
		Header: notifySecrets(p.Strings("header")), Body: proxmox.NotifySecret(p.String("body")),
		Secret: notifySecrets(p.Strings("secret")),
	}
}

// CreateSendmail handles POST /clusters/:cluster_id/notifications/endpoints/sendmail.
func (h *NotifyHandler) CreateSendmail(c fiber.Ctx, p *apischema.Params) error {
	return h.createEndpoint(c, p, sendmailParams(p))
}

// CreateSMTP handles POST /clusters/:cluster_id/notifications/endpoints/smtp.
func (h *NotifyHandler) CreateSMTP(c fiber.Ctx, p *apischema.Params) error {
	return h.createEndpoint(c, p, smtpParams(p))
}

// CreateGotify handles POST /clusters/:cluster_id/notifications/endpoints/gotify.
func (h *NotifyHandler) CreateGotify(c fiber.Ctx, p *apischema.Params) error {
	return h.createEndpoint(c, p, gotifyParams(p))
}

// CreateWebhook handles POST /clusters/:cluster_id/notifications/endpoints/webhook.
func (h *NotifyHandler) CreateWebhook(c fiber.Ctx, p *apischema.Params) error {
	return h.createEndpoint(c, p, webhookParams(p))
}

// UpdateSendmail handles PUT /clusters/:cluster_id/notifications/endpoints/sendmail/:name.
func (h *NotifyHandler) UpdateSendmail(c fiber.Ctx, p *apischema.Params) error {
	params := sendmailParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updateEndpoint(c, p, params)
}

// UpdateSMTP handles PUT /clusters/:cluster_id/notifications/endpoints/smtp/:name.
func (h *NotifyHandler) UpdateSMTP(c fiber.Ctx, p *apischema.Params) error {
	params := smtpParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updateEndpoint(c, p, params)
}

// UpdateGotify handles PUT /clusters/:cluster_id/notifications/endpoints/gotify/:name.
func (h *NotifyHandler) UpdateGotify(c fiber.Ctx, p *apischema.Params) error {
	params := gotifyParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updateEndpoint(c, p, params)
}

// UpdateWebhook handles PUT /clusters/:cluster_id/notifications/endpoints/webhook/:name.
func (h *NotifyHandler) UpdateWebhook(c fiber.Ctx, p *apischema.Params) error {
	params := webhookParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	return h.updateEndpoint(c, p, params)
}

// createEndpoint creates the endpoint. The audit row names the fields sent and
// never a value: view:audit is a default Viewer grant, and a webhook's URL,
// headers and body can hold a credential inline.
func (h *NotifyHandler) createEndpoint(c fiber.Ctx, p *apischema.Params, params proxmox.NotifyEndpointParams) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	name := p.String("name")
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := client.CreateEndpoint(c.Context(), name, params); err != nil {
		return mapNotifyWriteError(err, notifyNameTaken)
	}
	details, _ := json.Marshal(map[string]any{
		"name": name, "type": params.EndpointType(), "fields": auditSentOf(params.Form(name, true)).names(),
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_target", name, "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// updateEndpoint changes the endpoint, after the redirect gate.
func (h *NotifyHandler) updateEndpoint(c fiber.Ctx, p *apischema.Params, params proxmox.NotifyEndpointParams) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	name := p.String("name")
	pxClient, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	client := pxClient.Notifications()
	if err := notifyDeleteConflict(params.Form(name, true)); err != nil {
		return err
	}
	params, err = h.notifyRedirectRefusal(c, clusterID, client, name, params)
	if err != nil {
		return err
	}
	typ := params.EndpointType()
	before := readBefore(c.Context(), pxClient)(proxmox.ObserveNotifyEndpoint(typ, name))
	if err := client.UpdateEndpoint(c.Context(), name, params); err != nil {
		return mapNotifyWriteError(err, "")
	}
	details, _ := json.Marshal(auditFields(map[string]any{"name": name, "type": typ},
		auditSentOf(params.Form(name, true)), before, pvefield.NotifyEndpoint))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_target", name, "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteEndpoint handles DELETE /clusters/:cluster_id/notifications/endpoints/:type/:name.
func (h *NotifyHandler) DeleteEndpoint(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	typ, name := p.String("type"), p.String("name")
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := client.DeleteEndpoint(c.Context(), typ, name); err != nil {
		return mapNotifyWriteError(err, "")
	}
	details, _ := json.Marshal(map[string]string{"name": name, "type": typ})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_target", name, "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// notifyRedirectRefusal is the credential-redirect gate for an endpoint update.
// Proxmox never returns an SMTP password, a Gotify token or a webhook's secret
// values, so one saved by somebody else is kept across an update that sends
// none; moving the address in that update would deliver it to a host the caller
// chose without their ever knowing it. Such an update is refused until the
// secret is entered again (credentialRedirected; stricter than Proxmox, which
// guards a target's write with Sys.AccessNetwork only). The comparison is of the
// whole URL or of server and effective port.
//
// The stored endpoint is read only when the update moves an address and does
// not replace the secret. The refusal is audited by field name alone: a
// webhook's URL can carry a credential, and view:audit is a default Viewer grant.
func (h *NotifyHandler) notifyRedirectRefusal(c fiber.Ctx, clusterID uuid.UUID, client *proxmox.NotifyClient,
	name string, params proxmox.NotifyEndpointParams) (proxmox.NotifyEndpointParams, error) {
	redirect, digest, err := notifyRedirectCheck(c.Context(), client, name, params)
	if err != nil {
		return params, mapNotifyError(err)
	}
	if redirect == nil {
		return notifyPinned(params, digest), nil
	}
	details, _ := json.Marshal(map[string]string{"name": name, "type": params.EndpointType(), "field": redirect.field})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_target", name,
		"credential_redirect_refused", details)
	return params, errCredentialRedirect(redirect.addressNoun, redirect.credentialNoun)
}

// notifyRedirect is an endpoint update that would deliver a kept secret to an
// address the caller chose: the field that moves it, and the nouns of its refusal.
type notifyRedirect struct{ field, addressNoun, credentialNoun string }

// notifyRedirectCheck is the test of the gate, shared by the cluster's and a PBS
// server's notifications: nil when the update moves nothing a kept secret
// reaches, and the client's own error when the stored endpoint could not be read.
// The second result is the digest of the read the gate judged from, "" when it
// read nothing: an update that sent none is pinned to it.
func notifyRedirectCheck(ctx context.Context, client *proxmox.NotifyClient,
	name string, params proxmox.NotifyEndpointParams) (*notifyRedirect, string, error) {
	var addressField, addressNoun, credentialNoun string
	switch p := params.(type) {
	case proxmox.GotifyParams:
		if p.Server == "" || p.Token != "" {
			return nil, "", nil
		}
		addressField, addressNoun, credentialNoun = "server", "server URL", "token"
	case proxmox.SMTPParams:
		// A password sent, or deleted, leaves nothing stored to deliver.
		moves := p.Server != "" || p.Port != nil || p.Mode != "" || slices.Contains(p.Delete, "port")
		if !moves || p.Password != "" || slices.Contains(p.Delete, "password") {
			return nil, "", nil
		}
		addressField, addressNoun, credentialNoun = "server", "server, port or mode", "password"
	case proxmox.WebhookParams:
		addressField, addressNoun, credentialNoun = webhookTouch(p)
		if addressField == "" || webhookReplacesAllSecrets(p) {
			return nil, "", nil
		}
	default:
		return nil, "", nil
	}
	stored, err := client.Endpoint(ctx, params.EndpointType(), name)
	if err != nil {
		return nil, "", err
	}
	var moved bool
	switch p := params.(type) {
	case proxmox.GotifyParams:
		// A Gotify endpoint always has a token: Proxmox requires one on create.
		moved = credentialRedirected(p.Server, stored.Server, "stored", string(p.Token))
	case proxmox.SMTPParams:
		// Proxmox never shows the password, and delete=username leaves it stored,
		// so one may be stored whatever the username: any move of the address
		// that neither sends nor deletes it is refused.
		moved = credentialRedirected(smtpAddress(stored, p), smtpAddress(stored, proxmox.SMTPParams{}), "stored", "")
	case proxmox.WebhookParams:
		// Kept secrets are substituted into the URL, headers and body, so they
		// must not be re-pointed or re-templated unseen.
		moved = webhookKeepsStoredSecrets(p, stored) &&
			((p.URL != "" && p.URL != stored.URL) || p.Body != "" || len(p.Header) > 0 ||
				slices.ContainsFunc(p.Secret, webhookEntryHasValue))
	}
	if !moved {
		return nil, stored.Digest, nil
	}
	return &notifyRedirect{addressField, addressNoun, credentialNoun}, stored.Digest, nil
}

// smtpAddress is the host and port an SMTP endpoint would send to once p is
// applied to stored: a server or port not sent stays, a port deleted or never
// set is the mode's own (Proxmox: 25 insecure, 587 starttls, 465 tls).
func smtpAddress(stored *proxmox.NotifyEndpoint, p proxmox.SMTPParams) string {
	server := stored.Server
	if p.Server != "" {
		server = p.Server
	}
	mode := stored.Mode
	if p.Mode != "" {
		mode = p.Mode
	}
	if mode == "" {
		mode = "tls"
	}
	port := int(stored.Port)
	if p.Port != nil {
		port = *p.Port
	}
	if slices.Contains(p.Delete, "port") {
		port = 0
	}
	if port == 0 {
		port = map[string]int{"insecure": 25, "starttls": 587, "tls": 465}[mode]
	}
	return mode + "://" + server + ":" + strconv.Itoa(port)
}

// webhookTouch names what a webhook update sends that a kept secret would reach:
// the URL, a body, headers, or a secret's value. "" when it sends none.
func webhookTouch(p proxmox.WebhookParams) (field, addressNoun, credentialNoun string) {
	switch {
	case p.URL != "":
		return "url", "URL", "secrets"
	case p.Body != "":
		return "body", "body", "secrets"
	case len(p.Header) > 0:
		return "header", "headers", "secrets"
	case slices.ContainsFunc(p.Secret, webhookEntryHasValue):
		return "secret", "secret values", "other secrets"
	}
	return "", "", ""
}

// webhookEntryHasValue is whether a header or secret entry, name=<n>,value=<b64>,
// carries a value; a secret entry without one names a stored secret to keep.
// An empty value is none: proxmox-schema reads it as unset and proxmox-notify
// keeps the stored secret, so it must not count as replacing it.
func webhookEntryHasValue(entry proxmox.NotifySecret) bool {
	for part := range strings.SplitSeq(string(entry), ",") {
		if value, ok := strings.CutPrefix(part, "value="); ok && strings.Trim(value, `"`) != "" {
			return true
		}
	}
	return false
}

// webhookReplacesAllSecrets is whether the update sends every secret it names
// with a value, so none kept from the stored ones travels with it.
func webhookReplacesAllSecrets(p proxmox.WebhookParams) bool {
	return len(p.Secret) > 0 && !slices.ContainsFunc(p.Secret, func(e proxmox.NotifySecret) bool { return !webhookEntryHasValue(e) })
}

// webhookKeepsStoredSecrets is whether the stored endpoint's secrets survive the
// update (proxmox-notify api/webhook.rs update_endpoint): kept when `secret` is
// left out and not deleted, and each secret sent by name alone is kept.
func webhookKeepsStoredSecrets(p proxmox.WebhookParams, stored *proxmox.NotifyEndpoint) bool {
	if len(stored.SecretNames) == 0 {
		return false
	}
	if len(p.Secret) == 0 {
		return !slices.Contains(p.Delete, "secret")
	}
	return !webhookReplacesAllSecrets(p)
}

// matcherParams reads a request into a matcher's params; an update adds what it
// clears and its digest.
func matcherParams(p *apischema.Params) proxmox.NotifyMatcherParams {
	return proxmox.NotifyMatcherParams{
		Comment: p.String("comment"), Disable: optBoolPtr(p.OptBool("disable")),
		InvertMatch: optBoolPtr(p.OptBool("invert-match")), Mode: p.String("mode"),
		MatchField: p.Strings("match-field"), MatchSeverity: p.Strings("match-severity"),
		MatchCalendar: p.Strings("match-calendar"), Target: p.Strings("target"),
		Expression: p.String("expression"),
	}
}

// matcherAuditFields is the names a matcher write sends, never a value: a
// match-field's value is whatever the operator typed.
func matcherAuditFields(params proxmox.NotifyMatcherParams) []string {
	return auditSentOf(params.Form("", true)).names()
}

// CreateMatcher handles POST /clusters/:cluster_id/notifications/matchers.
func (h *NotifyHandler) CreateMatcher(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	name, params := p.String("name"), matcherParams(p)
	if err := h.expressionRefusalFor(c, clusterID, params); err != nil {
		return err
	}
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := client.CreateMatcher(c.Context(), name, params); err != nil {
		return mapNotifyWriteError(err, notifyNameTaken)
	}
	details, _ := json.Marshal(map[string]any{"name": name, "fields": matcherAuditFields(params)})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_matcher", name, "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateMatcher handles PUT /clusters/:cluster_id/notifications/matchers/:name.
func (h *NotifyHandler) UpdateMatcher(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	name, params := p.String("name"), matcherParams(p)
	params.Delete, params.Digest = notifyUpdateFields(p)
	if err := notifyDeleteConflict(params.Form(name, true)); err != nil {
		return err
	}
	if err := h.expressionRefusalFor(c, clusterID, params); err != nil {
		return err
	}
	pxClient, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	before := readBefore(c.Context(), pxClient)(proxmox.ObserveNotifyMatcher(name))
	if err := pxClient.Notifications().UpdateMatcher(c.Context(), name, params); err != nil {
		return mapNotifyWriteError(err, "")
	}
	details, _ := json.Marshal(auditFields(map[string]any{"name": name},
		auditSentOf(params.Form(name, true)), before, pvefield.NotifyMatcher))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_matcher", name, "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteMatcher handles DELETE /clusters/:cluster_id/notifications/matchers/:name.
func (h *NotifyHandler) DeleteMatcher(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	name := p.String("name")
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := client.DeleteMatcher(c.Context(), name); err != nil {
		return mapNotifyWriteError(err, "")
	}
	details, _ := json.Marshal(map[string]string{"name": name})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_matcher", name, "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// TestTarget handles POST /clusters/:cluster_id/notifications/targets/:name/test:
// Proxmox sends a test notification through the target. It sends a message to
// whoever the target reaches, which is why it needs manage:cluster and is audited.
func (h *NotifyHandler) TestTarget(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	name := p.String("name")
	client, err := h.notifyClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := client.TestTarget(c.Context(), name); err != nil {
		return notifyTestError(c.Context(), client, name, err, mapNotifyError(err))
	}
	details, _ := json.Marshal(map[string]string{"name": name})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "notification_target", name, "tested", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// expressionRefusalFor refuses an expression, which Proxmox refuses while any
// node is below 9.2.26, before Proxmox is asked.
func (h *NotifyHandler) expressionRefusalFor(c fiber.Ctx, clusterID uuid.UUID, params proxmox.NotifyMatcherParams) error {
	if params.Expression == "" {
		return nil
	}
	return h.notifyExpressionRefusal(c, clusterID)
}

// notifyExpressionRefusalMessage is Proxmox's sentence for a cluster with a node
// below the expression floor.
func notifyExpressionRefusalMessage() string {
	return "At least one cluster node does not support matcher expressions. " +
		"Please upgrade pve-manager to at least " + notifyExpressionFloor + "."
}
