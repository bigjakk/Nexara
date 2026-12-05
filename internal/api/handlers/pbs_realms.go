package handlers

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The realms of a PBS server (Configuration > Access Control > Realms in PBS):
// pam and pbs, OpenID Connect, LDAP and Active Directory, all kept in
// domains.cfg. A read gates on view:pbs; a write on manage:pbs and manage:access
// (delete:pbs and manage:access to remove one), on the scope the host gate
// returned. domains.cfg holds the OpenID client keys, so a read answers a save
// token in place of PBS's digest (pbsConfigToken).
//
// Secrets: an OpenID client key and an LDAP or AD bind password are request
// fields and go to PBS only; PBS never answers a bind password and Nexara drops
// the client key from what it answers. Neither is audited, and this file joins
// identitySecretFiles for that reason.

const (
	// pbsRealmReadNeed is the pbsTokenNeeds entry for reading one realm.
	pbsRealmReadNeed = "realms"
	// pbsRealmWriteNeed is the entry for what PBS asks Realm.Allocate for: a
	// type's list and every change.
	pbsRealmWriteNeed = "realms-allocate"
	// pbsRealmSyncNeed is the entry for the sync, which PBS asks
	// Permissions.Modify on /access/users for.
	pbsRealmSyncNeed = "users-act"
)

// The properties of each realm kind a request may set, under PBS's names: the
// parameters its registry entry declares.
var (
	pbsOpenIDCreateStrings = []string{"issuer-url", "client-id", "client-key", "username-claim", "scopes", "prompt",
		"acr-values", "audiences", "comment"}
	// PBS's update does not touch username-claim.
	pbsOpenIDUpdateStrings = []string{"issuer-url", "client-id", "client-key", "scopes", "prompt",
		"acr-values", "audiences", "comment"}
	pbsOpenIDBools = []string{"autocreate", "default"}
	pbsLDAPStrings = []string{"server1", "server2", "mode", "capath", "base-dn", "bind-dn", "filter", "user-classes",
		"sync-attributes", "sync-defaults-options", "comment", "password"}
	pbsLDAPBools = []string{"verify", "default"}
	pbsLDAPInts  = []string{"port"}
)

// pbsLDAPStringKeys are the string properties of a kind of directory realm:
// user-attr is LDAP's alone.
func pbsLDAPStringKeys(kind string) []string {
	if kind == proxmox.PBSRealmLDAP {
		return append(slices.Clone(pbsLDAPStrings), "user-attr")
	}
	return pbsLDAPStrings
}

// pbsRealmForm is the form a realm create or change sends PBS: each property of
// the lists the caller named, a flag as true or false and a count as a number.
func pbsRealmForm(p *apischema.Params, strs, bools, ints []string) url.Values {
	form := url.Values{}
	for _, key := range strs {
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
		if n, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(n, 10))
		}
	}
	return form
}

// pbsRealmSecretKeys are the form fields that are credentials.
var pbsRealmSecretKeys = []string{"password", "client-key"}

// pbsRealmFields are the names of what a realm write sent, the credentials left
// out: a History reader may see which properties changed, never a value.
func pbsRealmFields(form url.Values) []string {
	out := form.Clone()
	for _, key := range append([]string{"realm", "digest"}, pbsRealmSecretKeys...) {
		out.Del(key)
	}
	if names := auditFieldNames(out); names != nil {
		return names
	}
	return []string{}
}

// pbsRealmDetails are the audit details of a realm write; a removal (nil form)
// names the realm alone.
func pbsRealmDetails(kind, realm string, form url.Values) map[string]any {
	details := map[string]any{"resource_name": realm, "realm": realm, "type": kind}
	if form != nil {
		details["fields"] = pbsRealmFields(form)
		details["password_set"] = form.Has("password")
		details["client_key_set"] = form.Has("client-key")
	}
	return details
}

// pbsRealmReader is the gate and client of a read: view:pbs on the server.
func (h *BackupHandler) pbsRealmReader(c fiber.Ctx, p *apischema.Params) (uuid.UUID, *proxmox.PBSClient, error) {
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

// pbsRealmWriteGate is the gate of a realm change: manage:pbs, then manage:access
// on the same scope. It returns the scope for the audit row.
func (h *BackupHandler) pbsRealmWriteGate(c fiber.Ctx, pbsID uuid.UUID) (pgtype.UUID, error) {
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return scope, err
	}
	return scope, h.pbsAccessWriteScope(c, scope)
}

// pbsRealmRemoveGate is the gate of a realm's removal: delete:pbs, then
// manage:access on the same scope.
func (h *BackupHandler) pbsRealmRemoveGate(c fiber.Ctx, pbsID uuid.UUID) (pgtype.UUID, error) {
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return scope, err
	}
	return scope, h.pbsAccessWriteScope(c, scope)
}

// pbsRealmWriter is pbsRealmWriteGate for a handler that has its params.
func (h *BackupHandler) pbsRealmWriter(c fiber.Ctx, p *apischema.Params) (pbsID uuid.UUID, scope pgtype.UUID, client *proxmox.PBSClient, err error) {
	if pbsID, err = pbsIDFromParams(p); err != nil {
		return uuid.Nil, pgtype.UUID{}, nil, err
	}
	if scope, err = h.pbsRealmWriteGate(c, pbsID); err != nil {
		return uuid.Nil, scope, nil, err
	}
	client, err = h.createPBSClient(c, pbsID)
	return pbsID, scope, client, err
}

// pbsRealmRemover is pbsRealmRemoveGate for a handler that has its params.
func (h *BackupHandler) pbsRealmRemover(c fiber.Ctx, p *apischema.Params) (pbsID uuid.UUID, scope pgtype.UUID, client *proxmox.PBSClient, err error) {
	if pbsID, err = pbsIDFromParams(p); err != nil {
		return uuid.Nil, pgtype.UUID{}, nil, err
	}
	if scope, err = h.pbsRealmRemoveGate(c, pbsID); err != nil {
		return uuid.Nil, scope, nil, err
	}
	client, err = h.createPBSClient(c, pbsID)
	return pbsID, scope, client, err
}

// pbsRealmSaveDigest turns a write's save token into the digest PBS is to
// compare: the digest of domains.cfg read now through readDigest.
func (h *BackupHandler) pbsRealmSaveDigest(c fiber.Ctx, p *apischema.Params, pbsID uuid.UUID,
	readDigest func(context.Context) (string, error)) (string, error) {
	token, _ := p.OptString("save_token")
	return pbsConfigSaveDigest(c.Context(), h.encryptionKey, pbsID, pbsCfgDomains, token, readDigest)
}

// pbsRealmDeletes adds the request's delete list to the form. PBS clears the
// listed properties first and then applies the sent values, so a key that is both
// sent and deleted would be set whatever the gates compared; it is refused.
func pbsRealmDeletes(p *apischema.Params, form url.Values) ([]string, error) {
	deletes := p.Strings("delete")
	for _, key := range deletes {
		if form.Has(key) {
			return nil, fiber.NewError(fiber.StatusBadRequest, key+" cannot be set and deleted in one request")
		}
		form.Add("delete", key)
	}
	return deletes, nil
}

// pbsRealmPin is the digest a realm write sends PBS: the one of the read the
// write was decided from, so a realm file that changes between that read and the
// write is refused by PBS. A save token the caller sent must stand for that same
// digest, or the realm changed since the form was read (409).
func (h *BackupHandler) pbsRealmPin(p *apischema.Params, pbsID uuid.UUID, fresh string) (string, error) {
	token, _ := p.OptString("save_token")
	if token == "" {
		return fresh, nil
	}
	ok, err := pbsConfigTokenMatches(h.encryptionKey, pbsID, pbsCfgDomains, fresh, token)
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to check the save token")
	}
	if !ok {
		return "", fiber.NewError(fiber.StatusConflict, pbsConfigChangedMessage)
	}
	return fresh, nil
}

// pbsRealmReadError answers a failed read of the realm a write is about to touch.
// PBS looks the realm up by its type, so any other refusal of a 4xx means there is
// no such realm of that type: 404, the status a caller who named another type's
// realm deserves.
func pbsRealmReadError(err error, kind, realm string) error {
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 &&
		!errors.Is(err, proxmox.ErrForbidden) {
		return fiber.NewError(fiber.StatusNotFound, "There is no "+kind+" realm "+realm+" on this server.")
	}
	return mapPBSHostError(err, pbsRealmReadNeed)
}

// pbsRealmRefused audits a refused realm change by field name alone.
func (h *BackupHandler) pbsRealmRefused(c fiber.Ctx, scope pgtype.UUID, pbsID uuid.UUID, kind, realm, field string) {
	h.auditPBS(c, scope, pbsID, "", "pbs_realm_credential_redirect_refused", map[string]any{
		"resource_name": realm, "realm": realm, "type": kind, "field": field,
	})
}

// pbsDefaultsRemoveVanished is the remove-vanished a sync-defaults-options
// property string carries ("enable-new=1,remove-vanished=acl;entry"), or "".
func pbsDefaultsRemoveVanished(defaults string) string {
	for _, part := range strings.Split(defaults, ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "remove-vanished="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// pbsRealmDefaultsGate: a realm whose sync defaults remove vanished users makes
// every sync that names no option remove them, so writing such defaults takes
// delete:pbs as a sync that removes does.
func pbsRealmDefaultsGate(c fiber.Ctx, scope pgtype.UUID, form url.Values) error {
	if pbsDefaultsRemoveVanished(form.Get("sync-defaults-options")) == "" {
		return nil
	}
	return requirePBSScopePerm(c, scope, "delete", "pbs")
}

// pbsRealmWritten is the audit row and the change event of a realm write.
func (h *BackupHandler) pbsRealmWritten(c fiber.Ctx, scope pgtype.UUID, pbsID uuid.UUID, action, kind, realm string, form url.Values) {
	h.auditPBS(c, scope, pbsID, "", action, pbsRealmDetails(kind, realm, form))
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, action)
}

// The views a read answers: the realm, and the save token of domains.cfg.
type (
	pbsSimpleRealmView struct {
		proxmox.PBSSimpleRealm
		SaveToken string `json:"save_token"`
	}
	pbsOpenIDRealmView struct {
		proxmox.PBSOpenIDRealm
		SaveToken string `json:"save_token"`
	}
	pbsLDAPRealmView struct {
		proxmox.PBSLDAPRealm
		SaveToken string `json:"save_token"`
	}
)

// --- pam and pbs -----------------------------------------------------------

// GetPBSPAMRealm handles GET /api/v1/pbs-servers/:pbs_id/access/domains/pam.
func (h *BackupHandler) GetPBSPAMRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.getSimpleRealm(c, p, proxmox.PBSRealmPAM)
}

// GetPBSPBSRealm handles GET /api/v1/pbs-servers/:pbs_id/access/domains/pbs.
func (h *BackupHandler) GetPBSPBSRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.getSimpleRealm(c, p, proxmox.PBSRealmPBS)
}

func (h *BackupHandler) getSimpleRealm(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, client, err := h.pbsRealmReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	realm, digest, err := client.GetSimpleRealm(ctx, kind)
	if err != nil {
		return mapPBSHostError(err, pbsRealmReadNeed)
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgDomains, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsSimpleRealmView{PBSSimpleRealm: *realm, SaveToken: token})
}

// UpdatePBSPAMRealm handles PUT /api/v1/pbs-servers/:pbs_id/access/domains/pam.
func (h *BackupHandler) UpdatePBSPAMRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.updateSimpleRealm(c, p, proxmox.PBSRealmPAM)
}

// UpdatePBSPBSRealm handles PUT /api/v1/pbs-servers/:pbs_id/access/domains/pbs.
func (h *BackupHandler) UpdatePBSPBSRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.updateSimpleRealm(c, p, proxmox.PBSRealmPBS)
}

// updateSimpleRealm sends PBS what the caller named. PBS clears the default flag
// of a realm whose update does not send default=true, so a caller that keeps
// the flag sends it again.
func (h *BackupHandler) updateSimpleRealm(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, scope, client, err := h.pbsRealmWriter(c, p)
	if err != nil {
		return err
	}
	form := pbsRealmForm(p, []string{"comment"}, []string{"default"}, nil)
	if _, err := pbsRealmDeletes(p, form); err != nil {
		return err
	}
	digest, err := h.pbsRealmSaveDigest(c, p, pbsID, func(ctx context.Context) (string, error) {
		_, fresh, err := client.GetSimpleRealm(ctx, kind)
		return fresh, err
	})
	if err != nil {
		return err
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := client.UpdateSimpleRealm(c.Context(), kind, form); err != nil {
		return mapPBSConfigWriteError(err, pbsRealmWriteNeed)
	}
	h.pbsRealmWritten(c, scope, pbsID, "pbs_realm_updated", kind, kind, form)
	return c.JSON(fiber.Map{"status": "updated"})
}

// --- OpenID Connect --------------------------------------------------------

// ListPBSOpenIDRealms handles GET /api/v1/pbs-servers/:pbs_id/access/domains/openid.
func (h *BackupHandler) ListPBSOpenIDRealms(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsRealmReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	realms, digest, err := client.ListOpenIDRealms(ctx)
	if err != nil {
		return mapPBSHostError(err, pbsRealmWriteNeed)
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgDomains, digest)
	if err != nil {
		return err
	}
	views := make([]pbsOpenIDRealmView, 0, len(realms))
	for _, realm := range realms {
		views = append(views, pbsOpenIDRealmView{PBSOpenIDRealm: realm, SaveToken: token})
	}
	return RespondItems(c, views)
}

// GetPBSOpenIDRealm handles GET /api/v1/pbs-servers/:pbs_id/access/domains/openid/:realm.
func (h *BackupHandler) GetPBSOpenIDRealm(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsRealmReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	realm, digest, err := client.GetOpenIDRealm(ctx, p.String("realm"))
	if err != nil {
		return mapPBSHostError(err, pbsRealmReadNeed)
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgDomains, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsOpenIDRealmView{PBSOpenIDRealm: *realm, SaveToken: token})
}

// CreatePBSOpenIDRealm handles POST /api/v1/pbs-servers/:pbs_id/access/domains/openid.
func (h *BackupHandler) CreatePBSOpenIDRealm(c fiber.Ctx, p *apischema.Params) error {
	pbsID, scope, client, err := h.pbsRealmWriter(c, p)
	if err != nil {
		return err
	}
	realm := p.String("realm")
	form := pbsRealmForm(p, pbsOpenIDCreateStrings, pbsOpenIDBools, nil)
	form.Set("realm", realm)
	if err := client.CreateOpenIDRealm(c.Context(), form); err != nil {
		return mapPBSHostError(err, pbsRealmWriteNeed)
	}
	h.pbsRealmWritten(c, scope, pbsID, "pbs_realm_created", proxmox.PBSRealmOpenID, realm, form)
	return c.JSON(fiber.Map{"status": "created", "realm": realm})
}

// UpdatePBSOpenIDRealm handles PUT /api/v1/pbs-servers/:pbs_id/access/domains/openid/:realm.
// The client key is written when named and kept otherwise; delete may name it.
// The realm is read first: the write is pinned to that read, and a new issuer URL
// needs the client key entered again when one is stored, since PBS would send the
// stored key to the issuer.
func (h *BackupHandler) UpdatePBSOpenIDRealm(c fiber.Ctx, p *apischema.Params) error {
	pbsID, scope, client, err := h.pbsRealmWriter(c, p)
	if err != nil {
		return err
	}
	realm := p.String("realm")
	form := pbsRealmForm(p, pbsOpenIDUpdateStrings, pbsOpenIDBools, nil)
	deletes, err := pbsRealmDeletes(p, form)
	if err != nil {
		return err
	}
	stored, fresh, err := client.GetOpenIDRealm(c.Context(), realm)
	if err != nil {
		return pbsRealmReadError(err, proxmox.PBSRealmOpenID, realm)
	}
	digest, err := h.pbsRealmPin(p, pbsID, fresh)
	if err != nil {
		return err
	}
	supplied := form.Get("client-key")
	if slices.Contains(deletes, "client-key") {
		supplied = "deleted"
	}
	if form.Has("issuer-url") &&
		credentialRedirected(form.Get("issuer-url"), stored.IssuerURL, storedMarker(stored.ClientKeySet), supplied) {
		h.pbsRealmRefused(c, scope, pbsID, proxmox.PBSRealmOpenID, realm, "issuer-url")
		return errCredentialRedirect("issuer URL", "client key")
	}
	form.Set("digest", digest)
	if err := client.UpdateOpenIDRealm(c.Context(), realm, form); err != nil {
		return mapPBSConfigWriteError(err, pbsRealmWriteNeed)
	}
	h.pbsRealmWritten(c, scope, pbsID, "pbs_realm_updated", proxmox.PBSRealmOpenID, realm, form)
	return c.JSON(fiber.Map{"status": "updated"})
}

// storedMarker is the stand-in for a stored secret credentialRedirected tests for.
func storedMarker(set bool) string {
	if set {
		return "stored"
	}
	return ""
}

// pbsTypedRealmRemove is the removal of an openid, ldap or ad realm. PBS's own
// delete removes whatever realm the name belongs to, whatever the route's type
// (and the OpenID one leaves the realm's bind password behind), so the realm is
// read as its type first: a realm of another type is a 404, and pam and pbs are
// never removed. The removal sends that read's digest.
func (h *BackupHandler) pbsTypedRealmRemove(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, scope, client, err := h.pbsRealmRemover(c, p)
	if err != nil {
		return err
	}
	realm := p.String("realm")
	if realm == proxmox.PBSRealmPAM || realm == proxmox.PBSRealmPBS {
		return fiber.NewError(fiber.StatusBadRequest, "The "+realm+" realm cannot be removed.")
	}
	var fresh string
	if kind == proxmox.PBSRealmOpenID {
		_, fresh, err = client.GetOpenIDRealm(c.Context(), realm)
	} else {
		_, fresh, err = client.GetLDAPRealm(c.Context(), kind, realm)
	}
	if err != nil {
		return pbsRealmReadError(err, kind, realm)
	}
	digest, err := h.pbsRealmPin(p, pbsID, fresh)
	if err != nil {
		return err
	}
	if kind == proxmox.PBSRealmOpenID {
		err = client.DeleteOpenIDRealm(c.Context(), realm, digest)
	} else {
		err = client.DeleteLDAPRealm(c.Context(), kind, realm, digest)
	}
	if err != nil {
		return mapPBSConfigWriteError(err, pbsRealmWriteNeed)
	}
	h.pbsRealmWritten(c, scope, pbsID, "pbs_realm_deleted", kind, realm, nil)
	return c.JSON(fiber.Map{"status": "deleted"})
}

// DeletePBSOpenIDRealm handles DELETE /api/v1/pbs-servers/:pbs_id/access/domains/openid/:realm.
func (h *BackupHandler) DeletePBSOpenIDRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.pbsTypedRealmRemove(c, p, proxmox.PBSRealmOpenID)
}

// --- LDAP and Active Directory ---------------------------------------------

// ListPBSLDAPRealms handles GET /api/v1/pbs-servers/:pbs_id/access/domains/ldap.
func (h *BackupHandler) ListPBSLDAPRealms(c fiber.Ctx, p *apischema.Params) error {
	return h.listDirectoryRealms(c, p, proxmox.PBSRealmLDAP)
}

// ListPBSADRealms handles GET /api/v1/pbs-servers/:pbs_id/access/domains/ad.
func (h *BackupHandler) ListPBSADRealms(c fiber.Ctx, p *apischema.Params) error {
	return h.listDirectoryRealms(c, p, proxmox.PBSRealmAD)
}

func (h *BackupHandler) listDirectoryRealms(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, client, err := h.pbsRealmReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	realms, digest, err := client.ListLDAPRealms(ctx, kind)
	if err != nil {
		return mapPBSHostError(err, pbsRealmWriteNeed)
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgDomains, digest)
	if err != nil {
		return err
	}
	views := make([]pbsLDAPRealmView, 0, len(realms))
	for _, realm := range realms {
		views = append(views, pbsLDAPRealmView{PBSLDAPRealm: realm, SaveToken: token})
	}
	return RespondItems(c, views)
}

// GetPBSLDAPRealm handles GET /api/v1/pbs-servers/:pbs_id/access/domains/ldap/:realm.
func (h *BackupHandler) GetPBSLDAPRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.getDirectoryRealm(c, p, proxmox.PBSRealmLDAP)
}

// GetPBSADRealm handles GET /api/v1/pbs-servers/:pbs_id/access/domains/ad/:realm.
func (h *BackupHandler) GetPBSADRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.getDirectoryRealm(c, p, proxmox.PBSRealmAD)
}

func (h *BackupHandler) getDirectoryRealm(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, client, err := h.pbsRealmReader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	realm, digest, err := client.GetLDAPRealm(ctx, kind, p.String("realm"))
	if err != nil {
		return mapPBSHostError(err, pbsRealmReadNeed)
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgDomains, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsLDAPRealmView{PBSLDAPRealm: *realm, SaveToken: token})
}

// CreatePBSLDAPRealm handles POST /api/v1/pbs-servers/:pbs_id/access/domains/ldap.
func (h *BackupHandler) CreatePBSLDAPRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.createDirectoryRealm(c, p, proxmox.PBSRealmLDAP)
}

// CreatePBSADRealm handles POST /api/v1/pbs-servers/:pbs_id/access/domains/ad.
func (h *BackupHandler) CreatePBSADRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.createDirectoryRealm(c, p, proxmox.PBSRealmAD)
}

// createDirectoryRealm: PBS binds to the directory before it saves, so a server
// that does not answer is PBS's refusal, in its sentence, after seconds.
func (h *BackupHandler) createDirectoryRealm(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, scope, client, err := h.pbsRealmWriter(c, p)
	if err != nil {
		return err
	}
	realm := p.String("realm")
	form := pbsRealmForm(p, pbsLDAPStringKeys(kind), pbsLDAPBools, pbsLDAPInts)
	form.Set("realm", realm)
	if err := pbsRealmDefaultsGate(c, scope, form); err != nil {
		return err
	}
	if err := client.CreateLDAPRealm(c.Context(), kind, form); err != nil {
		return mapPBSHostError(err, pbsRealmWriteNeed)
	}
	h.pbsRealmWritten(c, scope, pbsID, "pbs_realm_created", kind, realm, form)
	return c.JSON(fiber.Map{"status": "created", "realm": realm})
}

// UpdatePBSLDAPRealm handles PUT /api/v1/pbs-servers/:pbs_id/access/domains/ldap/:realm.
func (h *BackupHandler) UpdatePBSLDAPRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.updateDirectoryRealm(c, p, proxmox.PBSRealmLDAP)
}

// UpdatePBSADRealm handles PUT /api/v1/pbs-servers/:pbs_id/access/domains/ad/:realm.
func (h *BackupHandler) UpdatePBSADRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.updateDirectoryRealm(c, p, proxmox.PBSRealmAD)
}

// pbsDirectoryAddress is what a directory realm's bind is sent to and how: the
// servers, port, mode, certificate check and CA, and the account that binds. A
// stored bind password follows all of it, so a change of any is a move of the
// credential. The comparison is on the effective value after the change.
func pbsDirectoryAddress(stored *proxmox.PBSLDAPRealm, form url.Values, deletes []string) (address, existing string) {
	pick := func(key, was string) string {
		if slices.Contains(deletes, key) {
			return ""
		}
		if form.Has(key) {
			return form.Get(key)
		}
		return was
	}
	mode := func(m string) string {
		if m == "" {
			return proxmox.PBSRealmLDAP
		}
		return m
	}
	line := func(server1, server2, port, mode, verify, capath, bindDN string) string {
		return strings.Join([]string{server1, server2, port, mode, verify, capath, bindDN}, "\x00")
	}
	storedPort := ""
	if stored.Port != 0 {
		storedPort = strconv.Itoa(int(stored.Port))
	}
	verifyOf := func(v string) string {
		if v == "true" {
			return "true"
		}
		return "false"
	}
	existing = line(stored.Server1, stored.Server2, storedPort, mode(stored.Mode),
		verifyOf(strconv.FormatBool(bool(stored.Verify))), stored.CAPath, stored.BindDN)
	address = line(pick("server1", stored.Server1), pick("server2", stored.Server2), pick("port", storedPort),
		mode(pick("mode", stored.Mode)), verifyOf(pick("verify", strconv.FormatBool(bool(stored.Verify)))),
		pick("capath", stored.CAPath), pick("bind-dn", stored.BindDN))
	return address, existing
}

// updateDirectoryRealm sends only what was named; delete may name password,
// which removes the stored bind password. PBS binds with the stored password
// during the update, so the realm is read first: the write is pinned to that
// read, a move of the server, port, mode, certificate check, CA or bind account
// needs the bind password entered again (or deleted), and a weaker transport
// needs an acknowledgement.
func (h *BackupHandler) updateDirectoryRealm(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, scope, client, err := h.pbsRealmWriter(c, p)
	if err != nil {
		return err
	}
	realm := p.String("realm")
	form := pbsRealmForm(p, pbsLDAPStringKeys(kind), pbsLDAPBools, pbsLDAPInts)
	deletes, err := pbsRealmDeletes(p, form)
	if err != nil {
		return err
	}
	stored, fresh, err := client.GetLDAPRealm(c.Context(), kind, realm)
	if err != nil {
		return pbsRealmReadError(err, kind, realm)
	}
	digest, err := h.pbsRealmPin(p, pbsID, fresh)
	if err != nil {
		return err
	}
	address, existing := pbsDirectoryAddress(stored, form, deletes)
	supplied := form.Get("password")
	if slices.Contains(deletes, "password") {
		supplied = "deleted"
	}
	// PBS never says whether a password is stored, and binds with it even when the
	// bind DN is empty: every realm is assumed to hold one.
	if credentialRedirected(address, existing, storedMarker(true), supplied) {
		h.pbsRealmRefused(c, scope, pbsID, kind, realm, "server, port, mode, verify, capath or bind-dn")
		return errCredentialRedirect("server, port, mode, certificate check, CA or bind account", "bind password")
	}
	wasProtected := stored.Mode == "ldaps" || stored.Mode == "ldap+starttls"
	mode := stored.Mode
	if slices.Contains(deletes, "mode") {
		mode = ""
	} else if form.Has("mode") {
		mode = form.Get("mode")
	}
	nowProtected := mode == "ldaps" || mode == "ldap+starttls"
	verify := bool(stored.Verify)
	if slices.Contains(deletes, "verify") {
		verify = false
	} else if form.Has("verify") {
		verify = form.Get("verify") == "true"
	}
	acknowledged, _ := p.OptBool("acknowledge_insecure_tls")
	if err := requireLDAPTransportAck(wasProtected, nowProtected,
		wasProtected && !bool(stored.Verify), nowProtected && !verify, acknowledged); err != nil {
		return renderConfirmRequired(c, err)
	}
	if err := pbsRealmDefaultsGate(c, scope, form); err != nil {
		return err
	}
	form.Set("digest", digest)
	if err := client.UpdateLDAPRealm(c.Context(), kind, realm, form); err != nil {
		return mapPBSConfigWriteError(err, pbsRealmWriteNeed)
	}
	h.pbsRealmWritten(c, scope, pbsID, "pbs_realm_updated", kind, realm, form)
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeletePBSLDAPRealm handles DELETE /api/v1/pbs-servers/:pbs_id/access/domains/ldap/:realm.
func (h *BackupHandler) DeletePBSLDAPRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.deleteDirectoryRealm(c, p, proxmox.PBSRealmLDAP)
}

// DeletePBSADRealm handles DELETE /api/v1/pbs-servers/:pbs_id/access/domains/ad/:realm.
func (h *BackupHandler) DeletePBSADRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.deleteDirectoryRealm(c, p, proxmox.PBSRealmAD)
}

func (h *BackupHandler) deleteDirectoryRealm(c fiber.Ctx, p *apischema.Params, kind string) error {
	return h.pbsTypedRealmRemove(c, p, kind)
}

// SyncPBSLDAPRealm handles POST /api/v1/pbs-servers/:pbs_id/access/domains/ldap/:realm/sync.
func (h *BackupHandler) SyncPBSLDAPRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.syncDirectoryRealm(c, p, proxmox.PBSRealmLDAP)
}

// SyncPBSADRealm handles POST /api/v1/pbs-servers/:pbs_id/access/domains/ad/:realm/sync.
func (h *BackupHandler) SyncPBSADRealm(c fiber.Ctx, p *apischema.Params) error {
	return h.syncDirectoryRealm(c, p, proxmox.PBSRealmAD)
}

// syncDirectoryRealm starts a realm's user sync as a task. A sync that removes
// anything (remove-vanished, not a dry run) also needs delete:pbs, since it
// deletes users, their entries or their properties on the server.
func (h *BackupHandler) syncDirectoryRealm(c fiber.Ctx, p *apischema.Params, kind string) error {
	pbsID, scope, client, err := h.pbsRealmWriter(c, p)
	if err != nil {
		return err
	}
	realm := p.String("realm")
	dryRun, dryRunSet := p.OptBool("dry-run")
	removeVanished := optStr(p, "remove-vanished")
	// With none named PBS applies the realm's own sync defaults, and cannot be
	// told "none": the removal that applies is read from the realm, and a read
	// that fails refuses the sync.
	applied, fromDefaults := removeVanished, false
	if !dryRun && applied == "" {
		stored, _, err := client.GetLDAPRealm(c.Context(), kind, realm)
		if err != nil {
			return pbsRealmReadError(err, kind, realm)
		}
		applied = pbsDefaultsRemoveVanished(stored.SyncDefaultOptions)
		fromDefaults = applied != ""
	}
	if applied != "" && !dryRun {
		if err := requirePBSScopePerm(c, scope, "delete", "pbs"); err != nil {
			return err
		}
	}
	form := url.Values{}
	if dryRunSet {
		form.Set("dry-run", strconv.FormatBool(dryRun))
	}
	if enableNew, ok := p.OptBool("enable-new"); ok {
		form.Set("enable-new", strconv.FormatBool(enableNew))
	}
	if removeVanished != "" {
		form.Set("remove-vanished", removeVanished)
	}
	upid, err := client.SyncRealm(c.Context(), realm, form)
	if err != nil {
		return mapPBSHostError(err, pbsRealmSyncNeed)
	}
	description := "Sync realm " + realm
	if dryRun {
		description = "Preview sync of realm " + realm
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Action: "pbs_realm_synced", UPID: upid,
		Description: description, Extra: map[string]any{
			"resource_name": realm, "realm": realm, "type": kind, "dry_run": dryRun,
			"remove_vanished": applied, "remove_vanished_from_defaults": fromDefaults, "enable_new": form.Get("enable-new"),
		}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_realm_synced")
	return c.JSON(fiber.Map{"upid": upid})
}
