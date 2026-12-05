package handlers

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsACMEWriteSecretKeys are the form fields of an ACME write that are
// credentials: an account's External Account Binding key and a DNS plugin's
// data. They go to PBS and nowhere else: not into an audit row (the rows name
// the other fields and say a secret changed), not into a response.
var pbsACMEWriteSecretKeys = []string{"eab_hmac_key", "data"}

// The ACME settings a node's configuration holds: pbs-api-types NodeConfig's
// acme and its five domain slots.
var (
	pbsACMEDomainKeys = []string{"acmedomain0", "acmedomain1", "acmedomain2", "acmedomain3", "acmedomain4"}
	pbsACMEConfigKeys = append([]string{"acme"}, pbsACMEDomainKeys...)
)

// pbsACMEAuditFields are the names of the fields a write sent, the secret ones
// left out.
func pbsACMEAuditFields(form url.Values) []string {
	names := auditFieldNames(form)
	return slices.DeleteFunc(names, func(name string) bool {
		return slices.Contains(pbsACMEWriteSecretKeys, name)
	})
}

// mapPBSConfigWriteError answers a failed PBS config write: a refusal names the
// privilege the token needs (needID), a stale digest is 409, anything else is
// mapProxmoxError's.
func mapPBSConfigWriteError(err error, needID string) error {
	if errors.Is(err, proxmox.ErrForbidden) {
		return mapPBSHostError(err, needID)
	}
	return mapPBSConfigError(err)
}

// pbsACMEReader is the gate and client of a read: view:pbs on the server.
func (h *BackupHandler) pbsACMEReader(c fiber.Ctx, p *apischema.Params) (uuid.UUID, *proxmox.PBSClient, error) {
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

// ListPBSACMEAccounts handles GET /api/v1/pbs-servers/:pbs_id/acme/accounts.
func (h *BackupHandler) ListPBSACMEAccounts(c fiber.Ctx, p *apischema.Params) error {
	_, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	accounts, err := client.ListPBSACMEAccounts(ctx)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	return RespondItems(c, accounts)
}

// GetPBSACMEAccount handles GET /api/v1/pbs-servers/:pbs_id/acme/accounts/:name.
func (h *BackupHandler) GetPBSACMEAccount(c fiber.Ctx, p *apischema.Params) error {
	_, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	info, err := client.GetPBSACMEAccount(ctx, p.String("name"))
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	return c.JSON(info)
}

// GetPBSACMETOS handles GET /api/v1/pbs-servers/:pbs_id/acme/tos. PBS fetches
// the directory it is given, so one the caller names is a request PBS makes for
// them: it takes the permission to change certificates, as the Proxmox VE route does.
func (h *BackupHandler) GetPBSACMETOS(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	directory, _ := p.OptString("directory")
	if directory != "" {
		if _, err := h.requirePBSCertificateWrite(c, pbsID); err != nil {
			return err
		}
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	tos, err := client.GetPBSACMETOS(ctx, directory)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	return c.JSON(fiber.Map{"url": tos})
}

// ListPBSACMEDirectories handles GET /api/v1/pbs-servers/:pbs_id/acme/directories.
func (h *BackupHandler) ListPBSACMEDirectories(c fiber.Ctx, p *apischema.Params) error {
	_, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	dirs, err := client.ListPBSACMEDirectories(ctx)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	return RespondItems(c, dirs)
}

// ListPBSACMEChallengeSchemas handles GET /api/v1/pbs-servers/:pbs_id/acme/challenge-schema.
func (h *BackupHandler) ListPBSACMEChallengeSchemas(c fiber.Ctx, p *apischema.Params) error {
	_, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	schemas, err := client.ListPBSACMEChallengeSchemas(ctx)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	return RespondItems(c, schemas)
}

// pbsACMEPluginView is a plugin as a read answers it: its settings, the names
// of the credentials it holds, and the save token of the plugin file. The
// credentials themselves are never read.
type pbsACMEPluginView struct {
	proxmox.PBSACMEPlugin
	SaveToken string `json:"save_token"`
}

// ListPBSACMEPlugins handles GET /api/v1/pbs-servers/:pbs_id/acme/plugins.
func (h *BackupHandler) ListPBSACMEPlugins(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	plugins, digest, err := client.ListPBSACMEPlugins(ctx)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgACMEPlugins, digest)
	if err != nil {
		return err
	}
	views := make([]pbsACMEPluginView, 0, len(plugins))
	for _, plugin := range plugins {
		views = append(views, pbsACMEPluginView{PBSACMEPlugin: plugin, SaveToken: token})
	}
	return RespondItems(c, views)
}

// GetPBSACMEPlugin handles GET /api/v1/pbs-servers/:pbs_id/acme/plugins/:plugin_id.
func (h *BackupHandler) GetPBSACMEPlugin(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	plugin, digest, err := client.GetPBSACMEPlugin(ctx, p.String("plugin_id"))
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgACMEPlugins, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsACMEPluginView{PBSACMEPlugin: *plugin, SaveToken: token})
}

// RegisterPBSACMEAccount handles POST /api/v1/pbs-servers/:pbs_id/acme/accounts:
// the registration is a task PBS runs against the ACME directory. The External
// Account Binding key goes to PBS only.
func (h *BackupHandler) RegisterPBSACMEAccount(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	reg := proxmox.PBSACMEAccountRegistration{
		Contact: p.String("contact"),
	}
	reg.Name, _ = p.OptString("name")
	reg.Directory, _ = p.OptString("directory")
	reg.TOSURL, _ = p.OptString("tos_url")
	reg.EABKid, _ = p.OptString("eab_kid")
	reg.EABHMACKey, _ = p.OptString("eab_hmac_key")
	// PBS refuses one without the other; say so before asking it.
	if (reg.EABKid == "") != (reg.EABHMACKey == "") {
		return fiber.NewError(fiber.StatusBadRequest, "eab_kid and eab_hmac_key must be given together")
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	upid, err := client.RegisterPBSACMEAccount(c.Context(), reg)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	name := reg.Name
	if name == "" {
		name = "default"
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Action: "pbs_acme_account_registered",
		UPID: upid, Description: "Register ACME account " + name,
		Extra: map[string]any{"resource_name": name, "directory": auditSafe(reg.Directory), "eab": reg.EABKid != ""}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_acme_account_registered")
	return c.JSON(fiber.Map{"upid": upid})
}

// UpdatePBSACMEAccount handles PUT /api/v1/pbs-servers/:pbs_id/acme/accounts/:name.
func (h *BackupHandler) UpdatePBSACMEAccount(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	upid, err := client.UpdatePBSACMEAccount(c.Context(), name, optStr(p, "contact"))
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Action: "pbs_acme_account_updated",
		UPID: upid, Description: "Update ACME account " + name, Extra: map[string]any{"resource_name": name}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_acme_account_updated")
	return c.JSON(fiber.Map{"upid": upid})
}

// DeactivatePBSACMEAccount handles DELETE /api/v1/pbs-servers/:pbs_id/acme/accounts/:name.
func (h *BackupHandler) DeactivatePBSACMEAccount(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("name")
	force := p.Bool("force")
	upid, err := client.DeactivatePBSACMEAccount(c.Context(), name, force)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Action: "pbs_acme_account_deactivated",
		UPID: upid, Description: "Deactivate ACME account " + name,
		Extra: map[string]any{"resource_name": name, "force": force}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_acme_account_deactivated")
	return c.JSON(fiber.Map{"upid": upid})
}

// pbsACMEPluginSettings is what a plugin create and a plugin update both send
// PBS: the settings the caller named under PBS's names, and the credentials
// base64 encoded as PBS wants them.
func pbsACMEPluginSettings(p *apischema.Params) url.Values {
	form := url.Values{}
	if v, ok := p.OptString("api"); ok {
		form.Set("api", v)
	}
	if v, ok := p.OptBool("disable"); ok {
		form.Set("disable", strconv.FormatBool(v))
	}
	if v, ok := p.OptInt("validation-delay"); ok {
		form.Set("validation-delay", strconv.FormatInt(v, 10))
	}
	if v, ok := p.OptString("data"); ok {
		form.Set("data", proxmox.PBSACMEPluginData(v))
	}
	return form
}

// CreatePBSACMEPlugin handles POST /api/v1/pbs-servers/:pbs_id/acme/plugins.
func (h *BackupHandler) CreatePBSACMEPlugin(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	form := pbsACMEPluginSettings(p)
	form.Set("id", p.String("plugin_id"))
	form.Set("type", p.String("type"))
	if err := client.CreatePBSACMEPlugin(c.Context(), form); err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	id := p.String("plugin_id")
	h.auditPBS(c, scope, pbsID, "", "pbs_acme_plugin_created", map[string]any{
		"resource_name": id, "api": form.Get("api"), "data_set": form.Has("data")})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_acme_plugin_created")
	return c.JSON(fiber.Map{"status": "created"})
}

// pbsACMEPluginRedirected reports whether an update moves a plugin's stored DNS
// credentials to another provider without entering new ones: `api` changes (or is
// cleared) while data is stored and the request neither replaces nor clears it.
func pbsACMEPluginRedirected(stored *proxmox.PBSACMEPlugin, form url.Values) bool {
	deleted := form["delete"]
	newAPI := stored.API
	if form.Has("api") {
		newAPI = form.Get("api")
	}
	if slices.Contains(deleted, "api") {
		newAPI = ""
	}
	secret := ""
	if (len(stored.DataKeys) > 0 || stored.Type == "dns") && !form.Has("data") && !slices.Contains(deleted, "data") {
		secret = "stored"
	}
	return credentialRedirected(newAPI, stored.API, secret, "")
}

// UpdatePBSACMEPlugin handles PUT /api/v1/pbs-servers/:pbs_id/acme/plugins/:plugin_id.
// A data value replaces the plugin's whole data, as PBS does; the save token
// stands for the plugin file the form was read from, in place of its digest.
func (h *BackupHandler) UpdatePBSACMEPlugin(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	id := p.String("plugin_id")
	token, _ := p.OptString("save_token")
	// One read decides the token check, the credential gate and the digest the write
	// carries, so PBS refuses the write if the file moved after the gate looked.
	stored, fresh, err := client.GetPBSACMEPlugin(c.Context(), id)
	if err != nil {
		return mapProxmoxError(err)
	}
	digest, err := pbsConfigSaveDigest(c.Context(), h.encryptionKey, pbsID, pbsCfgACMEPlugins, token,
		func(context.Context) (string, error) { return fresh, nil })
	if err != nil {
		return err
	}
	if digest == "" {
		digest = fresh
	}
	form := pbsACMEPluginSettings(p)
	for _, key := range p.Strings("delete") {
		if form.Has(key) {
			return fiber.NewError(fiber.StatusBadRequest, key+" cannot be set and deleted in one request")
		}
		form.Add("delete", key)
	}
	if pbsACMEPluginRedirected(stored, form) {
		h.auditPBS(c, scope, pbsID, "", "pbs_credential_redirect_refused", map[string]any{
			"resource_name": id, "fields": []string{"api"}})
		return errCredentialRedirect("DNS API", "API data")
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := client.UpdatePBSACMEPlugin(c.Context(), id, form); err != nil {
		return mapPBSConfigWriteError(err, pbsCertificatesNeed)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_acme_plugin_updated", map[string]any{
		"resource_name": id, "fields": pbsACMEAuditFields(form), "data_changed": form.Has("data")})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_acme_plugin_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeletePBSACMEPlugin handles DELETE /api/v1/pbs-servers/:pbs_id/acme/plugins/:plugin_id.
func (h *BackupHandler) DeletePBSACMEPlugin(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	id := p.String("plugin_id")
	if err := client.DeletePBSACMEPlugin(c.Context(), id); err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_acme_plugin_deleted", map[string]any{"resource_name": id})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_acme_plugin_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// pbsNodeACMEConfigView is GET …/node/acme-config: the node's ACME settings and
// the save token of node.cfg, which also holds the options and the notes.
type pbsNodeACMEConfigView struct {
	proxmox.PBSNodeACMEConfig
	SaveToken string `json:"save_token"`
}

// GetPBSNodeACMEConfig handles GET /api/v1/pbs-servers/:pbs_id/node/acme-config.
func (h *BackupHandler) GetPBSNodeACMEConfig(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsACMEReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	config, digest, err := client.GetPBSNodeACMEConfig(ctx)
	if err != nil {
		return mapPBSHostError(err, "acme-domains")
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgNode, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsNodeACMEConfigView{PBSNodeACMEConfig: *config, SaveToken: token})
}

// UpdatePBSNodeACMEConfig handles PUT /api/v1/pbs-servers/:pbs_id/node/acme-config.
// Only the account and the five domain slots can be written here, so the rest of
// node.cfg is not touched whatever the save token covers.
func (h *BackupHandler) UpdatePBSNodeACMEConfig(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	form := url.Values{}
	for _, key := range pbsACMEConfigKeys {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range p.Strings("delete") {
		if form.Has(key) {
			return fiber.NewError(fiber.StatusBadRequest, key+" cannot be set and deleted in one request")
		}
		form.Add("delete", key)
	}
	token, _ := p.OptString("save_token")
	digest, err := pbsConfigSaveDigest(c.Context(), h.encryptionKey, pbsID, pbsCfgNode, token,
		func(ctx context.Context) (string, error) {
			_, fresh, err := client.GetPBSNodeACMEConfig(ctx)
			return fresh, err
		})
	if err != nil {
		return err
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := client.UpdatePBSNodeACMEConfig(c.Context(), form); err != nil {
		return mapPBSConfigWriteError(err, "acme-domains-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_acme_config_updated", map[string]any{"fields": auditFieldNames(form)})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_acme_config_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// optStr is an optional string parameter, "" when not sent.
func optStr(p *apischema.Params, key string) string {
	v, _ := p.OptString(key)
	return v
}
