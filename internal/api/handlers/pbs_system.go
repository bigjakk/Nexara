package handlers

import (
	"context"
	"net/url"
	"slices"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
)

// A PBS server's own system configuration: node options and Notes, DNS and
// time, and network interfaces. Nothing here puts a value of node.cfg in an
// audit row: node.cfg holds the HTTP proxy, which can carry credentials, and the
// notes, which can hold anything, so a row names the keys a change touched.

// pbsNodeTextOptions are the node.cfg keys a change sets from text, under PBS's
// own names. A supplied empty value clears the key, as PBS's GUI does.
var pbsNodeTextOptions = []string{
	"email-from", "http-proxy", "default-lang", "consent-text", "location",
	"ciphers-tls-1.2", "ciphers-tls-1.3", "description",
}

// hasPBSScopePerm is requirePBSScopePerm's non-erroring twin, for a handler
// that branches on a permission it did not gate on.
func hasPBSScopePerm(c fiber.Ctx, scope pgtype.UUID, action, resource string) (bool, error) {
	if scope.Valid {
		return hasClusterPerm(c, action, resource, uuid.UUID(scope.Bytes))
	}
	return hasGlobalPerm(c, action, resource)
}

// nodeConfigSaveToken is the save token node.cfg's read answers.
func (h *BackupHandler) nodeConfigSaveToken(pbsID uuid.UUID, digest string) (string, error) {
	return readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgNode, digest)
}

// GetPBSNodeOptions handles GET /api/v1/pbs-servers/:pbs_id/node/options: the
// server's node.cfg without its notes and ACME keys, and the save token a change
// sends back. The HTTP proxy's credentials are masked unless the caller may
// change the options.
func (h *BackupHandler) GetPBSNodeOptions(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "view")
	if err != nil {
		return err
	}
	canManage, err := hasPBSScopePerm(c, scope, "manage", "pbs")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	cfg, digest, err := client.GetNodeConfig(ctx)
	if err != nil {
		return mapPBSHostError(err, "node-config")
	}
	token, err := h.nodeConfigSaveToken(pbsID, digest)
	if err != nil {
		return err
	}
	cfg.Description = ""
	if !canManage {
		cfg.HTTPProxy = maskProxyCredentials(cfg.HTTPProxy)
	}
	return c.JSON(fiber.Map{"config": cfg, "save_token": token})
}

// GetPBSNodeNotes handles GET /api/v1/pbs-servers/:pbs_id/node/notes: the
// server's notes and the save token. Notes may hold credentials, so reading
// them takes the permission that writes them.
func (h *BackupHandler) GetPBSNodeNotes(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "manage"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	cfg, digest, err := client.GetNodeConfig(ctx)
	if err != nil {
		return mapPBSHostError(err, "node-config")
	}
	token, err := h.nodeConfigSaveToken(pbsID, digest)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"description": cfg.Description, "save_token": token})
}

// UpdatePBSNodeOptions handles PUT /api/v1/pbs-servers/:pbs_id/node/options.
// PBS is sent only what the caller named. With a save token the file is read
// first and the change refused (409) when it no longer matches the read the
// token came from; PBS's own digest check then covers the rest of the window.
func (h *BackupHandler) UpdatePBSNodeOptions(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	form := url.Values{}
	for _, key := range pbsNodeTextOptions {
		v, ok := p.OptString(key)
		switch {
		case !ok:
		case v == "":
			form.Add("delete", key)
		default:
			form.Set(key, v)
		}
	}
	if days, ok := p.OptInt("task-log-max-days"); ok {
		form.Set("task-log-max-days", strconv.FormatInt(days, 10))
	}
	for _, key := range p.Strings("delete") {
		if !slices.Contains(form["delete"], key) {
			form.Add("delete", key)
		}
	}
	if len(form) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Nothing to change")
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	digest, err := pbsConfigSaveDigest(c.Context(), h.encryptionKey, pbsID, pbsCfgNode, p.String("save_token"),
		func(ctx context.Context) (string, error) {
			rctx, cancel := h.readContext(c)
			defer cancel()
			_, d, err := client.GetNodeConfig(rctx)
			return d, err
		})
	if err != nil {
		return err
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := client.UpdateNodeConfig(c.Context(), form); err != nil {
		return mapPBSWriteError(err, "node-config-write")
	}

	h.auditPBS(c, scope, pbsID, "", "pbs_node_options_updated", map[string]any{
		"resource_name": "node options",
		"fields":        pbsFormFieldNames(form),
	})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_node_options_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// pbsFormFieldNames are the keys a PBS write sets or clears, sorted, never their
// values: the digest is neither, and a cleared key is named once.
func pbsFormFieldNames(form url.Values) []string {
	names := make([]string, 0, len(form))
	for key := range form {
		if key != "digest" && key != "delete" {
			names = append(names, key)
		}
	}
	for _, key := range form["delete"] {
		if !slices.Contains(names, key) {
			names = append(names, key)
		}
	}
	slices.Sort(names)
	return names
}

// GetPBSDNS handles GET /api/v1/pbs-servers/:pbs_id/node/dns: the resolvers and
// the digest of /etc/resolv.conf, which holds no secret.
func (h *BackupHandler) GetPBSDNS(c fiber.Ctx, p *apischema.Params) error {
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
	cfg, digest, err := client.GetDNS(ctx)
	if err != nil {
		return mapPBSHostError(err, "dns")
	}
	return c.JSON(fiber.Map{"config": cfg, "digest": digest})
}

// UpdatePBSDNS handles PUT /api/v1/pbs-servers/:pbs_id/node/dns. PBS is sent
// only what the caller named, a resolver sent empty as a clear, and the digest
// of the read the change was made from, which PBS refuses (409) once stale.
func (h *BackupHandler) UpdatePBSDNS(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	form := url.Values{}
	if search, ok := p.OptString("search"); ok {
		form.Set("search", search)
	}
	for _, key := range []string{"dns1", "dns2", "dns3"} {
		switch v, ok := p.OptString(key); {
		case !ok:
		case v == "":
			form.Add("delete", key)
		default:
			form.Set(key, v)
		}
	}
	for _, key := range p.Strings("delete") {
		if !slices.Contains(form["delete"], key) {
			form.Add("delete", key)
		}
	}
	if len(form) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Nothing to change")
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.UpdateDNS(c.Context(), form); err != nil {
		return mapPBSWriteError(err, "dns-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_dns_updated", map[string]any{
		"resource_name": "DNS settings",
		"fields":        pbsFormFieldNames(form),
	})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_dns_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// GetPBSTime handles GET /api/v1/pbs-servers/:pbs_id/node/time: the server's
// clock and time zone, the zone without the newline timedatectl ends it with.
func (h *BackupHandler) GetPBSTime(c fiber.Ctx, p *apischema.Params) error {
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
	t, err := client.GetTime(ctx)
	if err != nil {
		return mapPBSHostError(err, "")
	}
	return c.JSON(t)
}

// SetPBSTimezone handles PUT /api/v1/pbs-servers/:pbs_id/node/time.
func (h *BackupHandler) SetPBSTimezone(c fiber.Ctx, p *apischema.Params) error {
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
	if err := client.SetTimezone(c.Context(), p.String("timezone")); err != nil {
		return mapPBSWriteError(err, "time-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_timezone_updated", map[string]any{
		"resource_name": "time zone",
		"timezone":      p.String("timezone"),
	})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_timezone_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// GetPBSWebAuthn handles GET /api/v1/pbs-servers/:pbs_id/webauthn: PBS's
// WebAuthn relying party, or {} when none is set. Read-only: PBS lets only
// root@pam change it.
func (h *BackupHandler) GetPBSWebAuthn(c fiber.Ctx, p *apischema.Params) error {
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
	cfg, err := client.GetWebAuthnConfig(ctx)
	if err != nil {
		return mapPBSHostError(err, "webauthn")
	}
	return c.JSON(cfg)
}
