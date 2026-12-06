package handlers

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Realm create, change and removal (Datacenter > Permissions > Realms in Proxmox's
// GUI; API2/Domains.pm). Every one needs Realm.Allocate, which Nexara asks of the
// token and answers with manage:access, the permission that deletes a PVE user.
//
// Secrets: the bind password, an OpenID client key and a Yubico API key are request
// fields that go to Proxmox and nowhere else. This file joins identitySecretFiles:
// an audit row names what was sent and never its value, and a read answers whether
// a key is set, not the key.

// realmSpec is what a kind of realm takes, under Proxmox's names.
type realmSpec struct {
	strs, bools, ints []string
	// required are the settings a create must send and a change never deletes.
	required []string
	// secret is the credential the kind keeps: "password" or "client-key".
	secret string
	// tfa is whether the kind takes a second factor.
	tfa bool
	// fixed settings cannot change after the create (openid's username-claim).
	fixed []string
}

var realmDirectoryStrs = []string{"server1", "server2", "base_dn", "bind_dn", "user_attr", "filter", "sync_attributes",
	"user_classes", "group_dn", "group_name_attr", "group_filter", "group_classes", "sync-defaults-options", "mode", "comment"}

// realmSpecs are the kinds Proxmox lists. capath, cert, certkey and sslversion are
// left out: no editor of Proxmox's sets them, and the first three are paths on the
// node.
var realmSpecs = map[string]realmSpec{
	"ldap": {
		strs: realmDirectoryStrs, bools: []string{"verify", "case-sensitive", "default"}, ints: []string{"port"},
		required: []string{"server1", "base_dn", "user_attr"}, secret: "password", tfa: true,
	},
	"ad": {
		strs: append([]string{"domain"}, realmDirectoryStrs...), bools: []string{"verify", "case-sensitive", "default"},
		ints: []string{"port"}, required: []string{"server1", "domain"}, secret: "password", tfa: true,
	},
	"openid": {
		strs: []string{"issuer-url", "client-id", "username-claim", "scopes", "prompt", "acr-values", "audiences",
			"groups-claim", "comment"},
		bools:    []string{"autocreate", "groups-autocreate", "groups-overwrite", "query-userinfo", "default"},
		required: []string{"issuer-url", "client-id"}, secret: "client-key", fixed: []string{"username-claim"},
	},
	"pam": {strs: []string{"comment"}, bools: []string{"default"}, tfa: true},
	"pve": {strs: []string{"comment"}, bools: []string{"default"}, tfa: true},
}

// realmAllKeys is every setting any kind takes: what the registry declares, and what
// a request is checked against (a key that is another kind's is refused).
func realmAllKeys() []string {
	var all []string
	for _, spec := range realmSpecs {
		all = append(all, spec.strs...)
		all = append(all, spec.bools...)
		all = append(all, spec.ints...)
		if spec.secret != "" {
			all = append(all, spec.secret)
		}
	}
	all = append(all, "tfa")
	slices.Sort(all)
	return slices.Compact(all)
}

// RealmAllKeys is realmAllKeys for the registry's declaration.
func RealmAllKeys() []string { return realmAllKeys() }

// settable are the settings the kind takes in a request.
func (s realmSpec) settable() []string {
	keys := slices.Concat(s.strs, s.bools, s.ints)
	if s.secret != "" {
		keys = append(keys, s.secret)
	}
	if s.tfa {
		keys = append(keys, "tfa")
	}
	return keys
}

// deletable are the settings a change may clear: every optional one, and the
// deprecated secure of an LDAP or AD realm.
func (s realmSpec) deletable() []string {
	var keys []string
	for _, k := range s.settable() {
		if !slices.Contains(s.required, k) && !slices.Contains(s.fixed, k) {
			keys = append(keys, k)
		}
	}
	if s.secret == "password" {
		keys = append(keys, "secure")
	}
	return keys
}

// RealmDeletableKeys are the settings any kind lets a change clear, for the registry.
func RealmDeletableKeys() []string {
	var all []string
	for _, spec := range realmSpecs {
		all = append(all, spec.deletable()...)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// realmForm reads the settings of spec the request carries into Proxmox's form.
// An empty text is not sent: clearing a setting is delete's.
func realmForm(p *apischema.Params, spec realmSpec) url.Values {
	form := url.Values{}
	for _, key := range spec.strs {
		if v, ok := p.OptString(key); ok && v != "" {
			form.Set(key, v)
		}
	}
	for _, key := range spec.bools {
		if v, ok := p.OptBool(key); ok {
			form.Set(key, boolToPVEString(v))
		}
	}
	for _, key := range spec.ints {
		if n, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(n, 10))
		}
	}
	if spec.secret != "" {
		if v, ok := p.OptString(spec.secret); ok && v != "" {
			form.Set(spec.secret, v)
		}
	}
	if spec.tfa {
		if v, ok := p.OptString("tfa"); ok && v != "" {
			form.Set("tfa", v)
		}
	}
	return form
}

// realmForeignKey is a setting the request carries that the kind does not take.
func realmForeignKey(p *apischema.Params, spec realmSpec) string {
	settable := spec.settable()
	for _, key := range realmAllKeys() {
		if p.Has(key) && !slices.Contains(settable, key) {
			return key
		}
	}
	return ""
}

// realmDeletes reads delete against the kind: only its optional settings, and none
// that the same request also sets.
func realmDeletes(p *apischema.Params, spec realmSpec, form url.Values) ([]string, error) {
	var out []string
	for _, key := range p.Strings("delete") {
		if !slices.Contains(spec.deletable(), key) {
			return nil, fiber.NewError(fiber.StatusBadRequest, key+" cannot be cleared on this kind of realm")
		}
		if form.Has(key) {
			return nil, fiber.NewError(fiber.StatusBadRequest, key+" is both set and cleared in the same request")
		}
		if !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out, nil
}

// realmFields are the names of what a realm write sent, never a value: the
// credentials are left out, the second factor is its type.
func realmFields(form url.Values) []string {
	clean := form.Clone()
	for _, key := range []string{"realm", "type", "digest", "password", "client-key", "tfa", "check-connection"} {
		clean.Del(key)
	}
	names := auditFieldNames(clean)
	if names == nil {
		names = []string{}
	}
	if form.Has("tfa") {
		names = append(names, "tfa")
		slices.Sort(names)
	}
	return names
}

// realmDetails are the audit details of a realm write.
func realmDetails(kind, realm string, form url.Values, forced bool) map[string]any {
	details := map[string]any{"resource_name": realm, "realm": realm, "type": kind}
	if form == nil {
		details["forced"] = forced
		return details
	}
	details["fields"] = realmFields(form)
	details["password_set"] = form.Has("password")
	details["client_key_set"] = form.Has("client-key")
	if form.Has("tfa") {
		details["tfa_type"] = proxmox.RealmTFAType(form.Get("tfa"))
	}
	details["check_connection"] = form.Get("check-connection") == "1"
	return details
}

// realmDirectoryAddress is what a directory realm's bind goes to and how: the
// servers, port, mode, certificate check and the account that binds. The stored
// bind password follows all of it, so a change of any is a move of the credential.
// The values are the effective ones after the change.
func realmDirectoryAddress(stored proxmox.AccessDomainDetail, form url.Values, deletes []string) (address, existing string) {
	pick := func(key, was string) string {
		if slices.Contains(deletes, key) {
			return ""
		}
		if form.Has(key) {
			return form.Get(key)
		}
		return was
	}
	storedPort := ""
	if stored.Port != nil {
		storedPort = strconv.Itoa(int(*stored.Port))
	}
	storedVerify := "0"
	if stored.Verify != nil && bool(*stored.Verify) {
		storedVerify = "1"
	}
	secure := stored.Secure != nil && bool(*stored.Secure)
	mode := func(m string, secureNow bool) string {
		switch {
		case m != "":
			return m
		case secureNow:
			return "ldaps"
		}
		return "ldap"
	}
	line := func(parts ...string) string { return strings.Join(parts, "\x00") }
	existing = line(stored.Server1, stored.Server2, storedPort, mode(stored.Mode, secure), storedVerify, stored.BindDN)
	address = line(pick("server1", stored.Server1), pick("server2", stored.Server2), pick("port", storedPort),
		mode(pick("mode", stored.Mode), secure && !slices.Contains(deletes, "secure")),
		pick("verify", storedVerify), pick("bind_dn", stored.BindDN))
	return address, existing
}

// realmTransport is a directory realm's connection as the transport gate reads it.
func realmTransport(stored proxmox.AccessDomainDetail, form url.Values, deletes []string) (protected, verifies bool) {
	secure := stored.Secure != nil && bool(*stored.Secure) && !slices.Contains(deletes, "secure")
	mode := stored.Mode
	if slices.Contains(deletes, "mode") {
		mode = ""
	} else if form.Has("mode") {
		mode = form.Get("mode")
	}
	if mode == "" && secure {
		mode = "ldaps"
	}
	verify := stored.Verify != nil && bool(*stored.Verify)
	if slices.Contains(deletes, "verify") {
		verify = false
	} else if form.Has("verify") {
		verify = form.Get("verify") == "1"
	}
	return mode == "ldaps" || mode == "ldap+starttls", verify
}

// realmTFASplice carries the stored Yubico API key into a second-factor setting
// that names none, when the Yubico URL it goes to has not moved: an edit of the
// digits or the id keeps the key. A new URL without the key is refused (moved).
func realmTFASplice(sent string, edit *proxmox.AccessDomainEdit) (out string, moved bool) {
	props := map[string]string{}
	for part := range strings.SplitSeq(sent, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		if k == "key" {
			// Any key part, even an empty one, is the caller's own word on the key.
			return sent, false
		}
		props[k] = v
	}
	if props["type"] != "yubico" || edit.TFAKey == "" {
		return sent, false
	}
	storedURL := ""
	if edit.Detail.TFAOptions != nil {
		storedURL = edit.Detail.TFAOptions.URL
	}
	if props["url"] != storedURL {
		return sent, true
	}
	return sent + ",key=" + edit.TFAKey, false
}

// accessDomainView is GET .../access/domains/:realm: the realm without its secrets,
// whether the secrets are set (a writer's to know), and the save token.
type accessDomainView struct {
	proxmox.AccessDomainDetail
	SaveToken    string `json:"save_token,omitempty"`
	ClientKeySet *bool  `json:"client_key_set,omitempty"`
	TFAKeySet    *bool  `json:"tfa_key_set,omitempty"`
}

// accessDomainViewOf is the body of GET .../access/domains/:realm: the realm as
// accessDomainForRead shapes it, and for a writer the token and whether the keys are set.
func accessDomainViewOf(edit *proxmox.AccessDomainEdit, token string, writer bool) accessDomainView {
	view := accessDomainView{AccessDomainDetail: accessDomainForRead(edit.Detail)}
	if writer {
		clientKey, tfaKey := edit.ClientKeySet, edit.TFAKey != ""
		view.SaveToken, view.ClientKeySet, view.TFAKeySet = token, &clientKey, &tfaKey
	}
	return view
}

// CreateDomain handles POST /clusters/:cluster_id/access/domains.
func (h *AccessHandler) CreateDomain(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	realm, kind := p.String("realm"), p.String("type")
	spec, ok := realmSpecs[kind]
	if !ok || kind == "pam" || kind == "pve" {
		return fiber.NewError(fiber.StatusBadRequest, "A realm is created as ldap, ad or openid; pam and pve exist already")
	}
	if realm == "pam" || realm == "pve" {
		return fiber.NewError(fiber.StatusBadRequest, "unable to use reserved name '"+realm+"'")
	}
	if key := realmForeignKey(p, spec); key != "" {
		return fiber.NewError(fiber.StatusBadRequest, key+" is not a setting of a "+kind+" realm")
	}
	form := realmForm(p, spec)
	for _, key := range spec.required {
		if !form.Has(key) {
			return fiber.NewError(fiber.StatusBadRequest, key+" is required for a "+kind+" realm")
		}
	}
	if kind == "ldap" || kind == "ad" {
		protected, verifies := realmTransport(proxmox.AccessDomainDetail{}, form, nil)
		if err := requireLDAPTransportAck(true, protected, false, protected && !verifies,
			p.Bool("acknowledge_insecure_tls")); err != nil {
			return renderConfirmRequired(c, err)
		}
		if v, ok := p.OptBool("check_connection"); ok {
			form.Set("check-connection", boolToPVEString(v))
		}
	} else if p.Has("check_connection") {
		return fiber.NewError(fiber.StatusBadRequest, "check_connection is a setting of ldap and ad realms")
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	form.Set("realm", realm)
	form.Set("type", kind)
	if err := pxClient.CreateAccessDomain(c.Context(), form); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(realmDetails(kind, realm, form, false))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_realm", realm, "created", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_realm", realm, "created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok", "realm": realm})
}

// refuseRealmRedirect audits and answers the refusal of a credential moved.
func (h *AccessHandler) refuseRealmRedirect(c fiber.Ctx, clusterID uuid.UUID, realm, field, addressNoun, credentialNoun string) error {
	details, _ := json.Marshal(map[string]any{"resource_name": realm, "realm": realm, "field": field})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_realm", realm, "credential_redirect_refused", details)
	return errCredentialRedirect(addressNoun, credentialNoun)
}

// UpdateDomain handles PUT /clusters/:cluster_id/access/domains/:realm.
//
// The realm is read once: that read decides the save-token check (409), the
// credential gates (400, audited) and the digest the write carries, so Proxmox
// refuses the write if domains.cfg moved after the gates looked.
func (h *AccessHandler) UpdateDomain(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	realm, err := accessParam(p.String("realm"), "realm")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	edit, err := pxClient.GetAccessDomainForEdit(c.Context(), realm)
	if err != nil {
		return mapProxmoxError(err)
	}
	kind := edit.Detail.Type
	spec, ok := realmSpecs[kind]
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "A realm of type "+kind+" cannot be changed here")
	}
	if key := realmForeignKey(p, spec); key != "" {
		return fiber.NewError(fiber.StatusBadRequest, key+" is not a setting of a "+kind+" realm")
	}
	for _, key := range spec.fixed {
		if p.Has(key) {
			return fiber.NewError(fiber.StatusBadRequest, key+" cannot change after the realm is created")
		}
	}
	form := realmForm(p, spec)
	deletes, err := realmDeletes(p, spec, form)
	if err != nil {
		return err
	}
	digest, err := pveConfigSaveDigest(h.encryptionKey, clusterID, pveCfgDomains, realm, edit.Digest, p.String("save_token"))
	if err != nil {
		return err
	}

	// A stored credential only ever goes to the address it was saved for.
	supplied := form.Get("password")
	// Clearing the password stands for entering one only with no bind user left:
	// Proxmox deletes one credential file and then falls back to the older
	// /etc/pve/priv/ldap/<realm>.pw (LDAP.pm get_cred_file), which would bind to
	// the new server with the old password.
	bindAfter := edit.Detail.BindDN
	if slices.Contains(deletes, "bind_dn") {
		bindAfter = ""
	} else if form.Has("bind_dn") {
		bindAfter = form.Get("bind_dn")
	}
	if slices.Contains(deletes, "password") && bindAfter == "" {
		supplied = "deleted"
	}
	switch kind {
	case "ldap", "ad":
		// Proxmox keeps the bind password out of reach: one is assumed stored.
		address, existing := realmDirectoryAddress(edit.Detail, form, deletes)
		if credentialRedirected(address, existing, storedMarker(true), supplied) {
			return h.refuseRealmRedirect(c, clusterID, realm, "server, port, mode, verify or bind_dn",
				"server, port, mode, certificate check or bind account", "bind password")
		}
		wasProtected, wasVerifies := realmTransport(edit.Detail, url.Values{}, nil)
		nowProtected, nowVerifies := realmTransport(edit.Detail, form, deletes)
		if err := requireLDAPTransportAck(wasProtected, nowProtected, wasProtected && !wasVerifies,
			nowProtected && !nowVerifies, p.Bool("acknowledge_insecure_tls")); err != nil {
			return renderConfirmRequired(c, err)
		}
		if v, ok := p.OptBool("check_connection"); ok {
			form.Set("check-connection", boolToPVEString(v))
		}
	case "openid":
		// A client key is assumed stored, whatever Proxmox returned of it.
		if issuer := form.Get("issuer-url"); issuer != "" && issuer != edit.Detail.IssuerURL &&
			!form.Has("client-key") && !slices.Contains(deletes, "client-key") {
			return h.refuseRealmRedirect(c, clusterID, realm, "issuer-url", "issuer URL", "client key")
		}
		if p.Has("check_connection") {
			return fiber.NewError(fiber.StatusBadRequest, "check_connection is a setting of ldap and ad realms")
		}
	default:
		if p.Has("check_connection") {
			return fiber.NewError(fiber.StatusBadRequest, "check_connection is a setting of ldap and ad realms")
		}
	}
	if tfa := form.Get("tfa"); tfa != "" {
		spliced, moved := realmTFASplice(tfa, edit)
		if moved {
			return h.refuseRealmRedirect(c, clusterID, realm, "tfa", "Yubico API URL", "Yubico API key")
		}
		form.Set("tfa", spliced)
	}
	if len(deletes) > 0 {
		form.Set("delete", strings.Join(deletes, ","))
	}
	// A write that names nothing is Proxmox's "no options specified".
	if len(form) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Nothing to change")
	}
	form.Set("digest", digest)
	if err := pxClient.UpdateAccessDomain(c.Context(), realm, form); err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, pveConfigChangedMessage, staleDigestPhrases, err)
	}
	details, _ := json.Marshal(realmDetails(kind, realm, form, false))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_realm", realm, "updated", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_realm", realm, "updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteDomain handles DELETE /clusters/:cluster_id/access/domains/:realm.
//
// pam and pve stay, as Proxmox's GUI keeps them. The realm of the token Nexara
// authenticates with is refused unless forced: its users can no longer sign in.
func (h *AccessHandler) DeleteDomain(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	realm, err := accessParam(p.String("realm"), "realm")
	if err != nil {
		return err
	}
	if realm == "pam" || realm == "pve" {
		return fiber.NewError(fiber.StatusBadRequest, "The "+realm+" realm is built in and cannot be removed")
	}
	force := p.Bool("force")
	if err := h.guardCredentialDependency(c, clusterID, force, func(_ context.Context, o ownCredential) (string, error) {
		if strings.HasSuffix(strings.ToLower(o.user), "@"+strings.ToLower(realm)) {
			return "it removes realm " + realm + ", which the token's user " + o.user + " is in", nil
		}
		return "", nil
	}); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteAccessDomain(c.Context(), realm); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(realmDetails("", realm, nil, force))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_realm", realm, "deleted", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_realm", realm, "deleted")
	return c.SendStatus(fiber.StatusNoContent)
}
