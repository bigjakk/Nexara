package handlers

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A PBS server's metric servers (InfluxDB over HTTP and UDP) and traffic control
// rules, the Configuration tabs Metric Server and Traffic Control. metricserver.cfg
// holds the InfluxDB HTTP tokens, so a read answers a save token in place of PBS's
// digest, and the token is write-only: a request field, never an answer, an audit
// detail or an error text. traffic-control.cfg holds no secret, so its raw digest
// goes back and forth.

// pbsMetricWriteTimeout bounds a metric server write: PBS tests the connection
// of an enabled server before it saves it, which can take a while.
const pbsMetricWriteTimeout = 30 * time.Second

// pbsMetricTimeoutMessage is the answer to a write PBS did not answer in time.
const pbsMetricTimeoutMessage = "PBS did not answer in time; it may still have saved the server. Reload."

// pbsMetricSecretKeys are the form fields of a metric server write that are
// credentials. They are named in no audit row.
var pbsMetricSecretKeys = []string{"token"}

// mapPBSMetricWriteError answers a failed metric server write: a request that
// reached PBS and got no answer in time (proxmox.ErrNoAnswerInTime, from the
// transport's timeout, never from the error text) is 504, since the write may
// have gone through; anything else, a dial timeout included, is mapPBSWriteError's.
func mapPBSMetricWriteError(err error) error {
	if errors.Is(err, proxmox.ErrNoAnswerInTime) {
		return fiber.NewError(fiber.StatusGatewayTimeout, pbsMetricTimeoutMessage)
	}
	return mapPBSWriteError(err, "metrics-write")
}

// pbsMetricAuditFields are the names of the fields a write sent, the credential
// ones and the digest left out.
func pbsMetricAuditFields(form url.Values) []string {
	names := auditFieldNames(form)
	names = slices.DeleteFunc(names, func(name string) bool {
		return slices.Contains(pbsMetricSecretKeys, name) || name == "name"
	})
	if names == nil {
		return []string{}
	}
	return names
}

// pbsMetricKind is the type segment of a metric server route, which the route's
// own path fixes.
type pbsMetricKind = string

// pbsMetricForm is the form a metric server create or change sends PBS: each
// setting the caller named, under PBS's names.
func pbsMetricForm(p *apischema.Params, kind pbsMetricKind) url.Values {
	form := url.Values{}
	text := []string{"comment"}
	bools := []string{"enable"}
	ints := []string{}
	switch kind {
	case proxmox.PBSMetricInfluxHTTP:
		text = append(text, "url", "organization", "bucket", "token")
		bools = append(bools, "verify-tls")
		ints = append(ints, "max-body-size")
	default:
		text = append(text, "host")
		ints = append(ints, "mtu")
	}
	for _, key := range text {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range bools {
		if v, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(v))
		}
	}
	for _, key := range ints {
		if v, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(v, 10))
		}
	}
	return form
}

// pbsMetricView is a metric server as a read answers it, with the save token of
// metricserver.cfg.
type pbsMetricView[T any] struct {
	Server    T      `json:"server"`
	SaveToken string `json:"save_token"`
}

// ListPBSMetricServers handles GET /api/v1/pbs-servers/:pbs_id/metric-servers.
func (h *BackupHandler) ListPBSMetricServers(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	servers, err := client.ListPBSMetricServers(ctx)
	if err != nil {
		return mapPBSHostError(err, "metrics")
	}
	return RespondItems(c, servers)
}

// GetPBSInfluxHTTP handles GET …/metric-servers/influxdb-http/:name.
func (h *BackupHandler) GetPBSInfluxHTTP(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsMetricReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	server, digest, err := client.GetPBSInfluxHTTP(ctx, p.String("name"))
	if err != nil {
		return mapPBSHostError(err, "metrics")
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgMetrics, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsMetricView[*proxmox.PBSInfluxHTTP]{Server: server, SaveToken: token})
}

// GetPBSInfluxUDP handles GET …/metric-servers/influxdb-udp/:name.
func (h *BackupHandler) GetPBSInfluxUDP(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsMetricReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	server, digest, err := client.GetPBSInfluxUDP(ctx, p.String("name"))
	if err != nil {
		return mapPBSHostError(err, "metrics")
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgMetrics, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsMetricView[*proxmox.PBSInfluxUDP]{Server: server, SaveToken: token})
}

// pbsMetricReader is the gate and client of a metric server read: view:pbs.
func (h *BackupHandler) pbsMetricReader(c fiber.Ctx, p *apischema.Params) (uuid.UUID, *proxmox.PBSClient, error) {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return uuid.Nil, nil, err
	}
	client, err := h.createPBSClient(c, pbsID)
	return pbsID, client, err
}

// CreatePBSInfluxHTTP handles POST …/metric-servers/influxdb-http.
func (h *BackupHandler) CreatePBSInfluxHTTP(c fiber.Ctx, p *apischema.Params) error {
	return h.createPBSMetricServer(c, p, proxmox.PBSMetricInfluxHTTP)
}

// CreatePBSInfluxUDP handles POST …/metric-servers/influxdb-udp.
func (h *BackupHandler) CreatePBSInfluxUDP(c fiber.Ctx, p *apischema.Params) error {
	return h.createPBSMetricServer(c, p, proxmox.PBSMetricInfluxUDP)
}

// createPBSMetricServer adds a server. enable is always sent, so that what PBS
// tests or skips is what the caller chose and not PBS's default.
func (h *BackupHandler) createPBSMetricServer(c fiber.Ctx, p *apischema.Params, kind pbsMetricKind) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	form := pbsMetricForm(p, kind)
	form.Set("name", name)
	if !form.Has("enable") {
		form.Set("enable", "true")
	}
	ctx, cancel := context.WithTimeout(c.Context(), pbsMetricWriteTimeout)
	defer cancel()
	if err := client.CreatePBSMetricServer(ctx, kind, form); err != nil {
		return mapPBSMetricWriteError(err)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_metric_server_created", map[string]any{
		"resource_name": name, "type": kind, "fields": pbsMetricAuditFields(form), "token_set": form.Has("token")})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_metric_server_created")
	return c.JSON(fiber.Map{"status": "created", "name": name})
}

// UpdatePBSInfluxHTTP handles PUT …/metric-servers/influxdb-http/:name.
func (h *BackupHandler) UpdatePBSInfluxHTTP(c fiber.Ctx, p *apischema.Params) error {
	return h.updatePBSMetricServer(c, p, proxmox.PBSMetricInfluxHTTP)
}

// UpdatePBSInfluxUDP handles PUT …/metric-servers/influxdb-udp/:name.
func (h *BackupHandler) UpdatePBSInfluxUDP(c fiber.Ctx, p *apischema.Params) error {
	return h.updatePBSMetricServer(c, p, proxmox.PBSMetricInfluxUDP)
}

// pbsMetricReadDigest is the digest read of metricserver.cfg through the server
// the write names, which the save token is checked against.
func pbsMetricReadDigest(client *proxmox.PBSClient, kind pbsMetricKind, name string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		var digest string
		var err error
		if kind == proxmox.PBSMetricInfluxHTTP {
			_, digest, err = client.GetPBSInfluxHTTP(ctx, name)
		} else {
			_, digest, err = client.GetPBSInfluxUDP(ctx, name)
		}
		return digest, err
	}
}

// updatePBSMetricServer changes a server. The save token stands for the file the
// form was read from, in place of its digest; a token clears with delete=token.
func (h *BackupHandler) updatePBSMetricServer(c fiber.Ctx, p *apischema.Params, kind pbsMetricKind) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	ctx, cancel := context.WithTimeout(c.Context(), pbsMetricWriteTimeout)
	defer cancel()
	saveToken, _ := p.OptString("save_token")
	form := pbsMetricForm(p, kind)
	for _, key := range p.Strings("delete") {
		form.Add("delete", key)
	}
	var digest string
	if pbsMetricMayRedirect(kind, form) {
		digest, err = h.pbsMetricRedirectGate(ctx, c, client, scope, pbsID, name, saveToken, form)
	} else {
		digest, err = pbsConfigSaveDigest(ctx, h.encryptionKey, pbsID, pbsCfgMetrics, saveToken,
			pbsMetricReadDigest(client, kind, name))
	}
	if err != nil {
		return err
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := client.UpdatePBSMetricServer(ctx, kind, name, form); err != nil {
		return mapPBSMetricWriteError(err)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_metric_server_updated", map[string]any{
		"resource_name": name, "type": kind, "fields": pbsMetricAuditFields(form),
		"token_changed": form.Has("token") || slices.Contains(form["delete"], "token")})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_metric_server_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// pbsMetricMayRedirect reports whether an InfluxDB HTTP update could deliver the
// stored token somewhere new: it names a url or turns verify-tls off, and neither
// sends a new token nor clears it. PBS never returns the token, so one stored by
// somebody else cannot be seen, only kept.
func pbsMetricMayRedirect(kind pbsMetricKind, form url.Values) bool {
	if kind != proxmox.PBSMetricInfluxHTTP || form.Get("token") != "" || slices.Contains(form["delete"], "token") {
		return false
	}
	return form.Has("url") || form.Get("verify-tls") == "false"
}

// pbsMetricRedirectGate is the credential-redirect gate of an InfluxDB HTTP
// update (credential_redirect.go): the stored token is only ever sent to the URL,
// and over the certificate check, it was saved for, so moving the URL or turning
// verification off takes the token entered again. The full URL string is
// compared with a fresh read, unnormalised. The read's digest is the one the write
// is pinned to (and the save token, when given, must stand for it: 409 otherwise),
// so the file cannot change between the check and the write. The refusal is audited
// by field name alone: a URL can carry a credential and Viewers read the audit log.
func (h *BackupHandler) pbsMetricRedirectGate(ctx context.Context, c fiber.Ctx, client *proxmox.PBSClient,
	scope pgtype.UUID, pbsID uuid.UUID, name, saveToken string, form url.Values) (string, error) {
	stored, fresh, err := client.GetPBSInfluxHTTP(ctx, name)
	if err != nil {
		return "", mapPBSHostError(err, "metrics")
	}
	if saveToken != "" {
		ok, err := pbsConfigTokenMatches(h.encryptionKey, pbsID, pbsCfgMetrics, fresh, saveToken)
		if err != nil {
			return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to check the save token")
		}
		if !ok {
			return "", fiber.NewError(fiber.StatusConflict, pbsConfigChangedMessage)
		}
	}
	field := ""
	switch {
	case form.Has("url") && credentialRedirected(form.Get("url"), stored.URL, "stored", ""):
		field = "url"
	case form.Get("verify-tls") == "false" && (stored.VerifyTLS == nil || *stored.VerifyTLS):
		field = "verify-tls"
	}
	if field == "" {
		return fresh, nil
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_metric_credential_redirect_refused", map[string]any{
		"resource_name": name, "field": field})
	return "", errCredentialRedirect("URL or certificate check", "token")
}

// DeletePBSInfluxHTTP handles DELETE …/metric-servers/influxdb-http/:name.
func (h *BackupHandler) DeletePBSInfluxHTTP(c fiber.Ctx, p *apischema.Params) error {
	return h.deletePBSMetricServer(c, p, proxmox.PBSMetricInfluxHTTP)
}

// DeletePBSInfluxUDP handles DELETE …/metric-servers/influxdb-udp/:name.
func (h *BackupHandler) DeletePBSInfluxUDP(c fiber.Ctx, p *apischema.Params) error {
	return h.deletePBSMetricServer(c, p, proxmox.PBSMetricInfluxUDP)
}

func (h *BackupHandler) deletePBSMetricServer(c fiber.Ctx, p *apischema.Params, kind pbsMetricKind) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	ctx, cancel := context.WithTimeout(c.Context(), pbsMetricWriteTimeout)
	defer cancel()
	saveToken, _ := p.OptString("save_token")
	digest, err := pbsConfigSaveDigest(ctx, h.encryptionKey, pbsID, pbsCfgMetrics, saveToken,
		pbsMetricReadDigest(client, kind, name))
	if err != nil {
		return err
	}
	if err := client.DeletePBSMetricServer(ctx, kind, name, digest); err != nil {
		return mapPBSMetricWriteError(err)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_metric_server_deleted", map[string]any{
		"resource_name": name, "type": kind})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_metric_server_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// pbsTrafficForm is the form a traffic rule create or change sends PBS: each
// setting the caller named under PBS's names, the lists as repeated keys.
func pbsTrafficForm(p *apischema.Params) url.Values {
	form := url.Values{}
	for _, key := range []string{"comment", "rate-in", "burst-in", "rate-out", "burst-out"} {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range []string{"network", "timeframe", "users"} {
		for _, v := range p.Strings(key) {
			form.Add(key, v)
		}
	}
	return form
}

// pbsTrafficList is GET …/traffic-control: the rules with their current rates
// and the digest of traffic-control.cfg, which holds no secret and goes back
// with a change.
type pbsTrafficList struct {
	Items  []proxmox.PBSTrafficRule `json:"items"`
	Total  int                      `json:"total"`
	Digest string                   `json:"digest"`
}

// pbsTrafficRuleView is one rule with the digest of the file.
type pbsTrafficRuleView struct {
	proxmox.PBSTrafficRule
	Digest string `json:"digest"`
}

// ListPBSTrafficRules handles GET /api/v1/pbs-servers/:pbs_id/traffic-control.
// It reads through PBS's /admin/traffic-control, which asks Sys.Audit.
func (h *BackupHandler) ListPBSTrafficRules(c fiber.Ctx, p *apischema.Params) error {
	_, client, err := h.pbsMetricReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	rules, digest, err := client.ListPBSTrafficRules(ctx)
	if err != nil {
		return mapPBSHostError(err, "traffic")
	}
	if rules == nil {
		rules = []proxmox.PBSTrafficRule{}
	}
	return c.JSON(pbsTrafficList{Items: rules, Total: len(rules), Digest: digest})
}

// GetPBSTrafficRule handles GET …/traffic-control/:name.
func (h *BackupHandler) GetPBSTrafficRule(c fiber.Ctx, p *apischema.Params) error {
	_, client, err := h.pbsMetricReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	rule, digest, err := client.GetPBSTrafficRule(ctx, p.String("name"))
	if err != nil {
		return mapPBSHostError(err, "traffic")
	}
	return c.JSON(pbsTrafficRuleView{PBSTrafficRule: *rule, Digest: digest})
}

// CreatePBSTrafficRule handles POST …/traffic-control.
func (h *BackupHandler) CreatePBSTrafficRule(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	form := pbsTrafficForm(p)
	form.Set("name", name)
	if err := client.CreatePBSTrafficRule(c.Context(), form); err != nil {
		return mapPBSHostError(err, "traffic-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_traffic_rule_created", map[string]any{
		"resource_name": name, "fields": pbsFormFields(form)})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_traffic_rule_created")
	return c.JSON(fiber.Map{"status": "created", "name": name})
}

// UpdatePBSTrafficRule handles PUT …/traffic-control/:name.
func (h *BackupHandler) UpdatePBSTrafficRule(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	form := pbsTrafficForm(p)
	for _, key := range p.Strings("delete") {
		form.Add("delete", key)
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	if err := client.UpdatePBSTrafficRule(c.Context(), name, form); err != nil {
		return mapPBSWriteError(err, "traffic-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_traffic_rule_updated", map[string]any{
		"resource_name": name, "fields": auditFieldNames(form)})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_traffic_rule_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeletePBSTrafficRule handles DELETE …/traffic-control/:name.
func (h *BackupHandler) DeletePBSTrafficRule(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	digest, _ := p.OptString("digest")
	if err := client.DeletePBSTrafficRule(c.Context(), name, digest); err != nil {
		return mapPBSWriteError(err, "traffic-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_traffic_rule_deleted", map[string]any{"resource_name": name})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_traffic_rule_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}
