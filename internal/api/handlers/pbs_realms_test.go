package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

const (
	realmDigest1 = "3333333333333333333333333333333333333333333333333333333333333333"
	realmDigest2 = "4444444444444444444444444444444444444444444444444444444444444444"
	// An OpenID realm as PBS answers it: the client key is in the clear.
	realmOpenIDJSON = `{"realm":"realm01","issuer-url":"https://192.0.2.50","client-id":"client01",` +
		`"client-key":"client-key-sentinel-01","autocreate":true,"default":true}`
	// A directory realm that binds, over LDAPS with the certificate checked.
	realmLDAPJSON = `{"realm":"realm02","server1":"192.0.2.60","base-dn":"dc=example,dc=com","user-attr":"uid",` +
		`"bind-dn":"cn=user,dc=example,dc=com","mode":"ldaps","verify":true}`
)

// realmMirror mirrors a realm route's parameters (registry_pbs_realms.go): the
// handler reads every key of its lists, so each is declared.
func realmMirror(t *testing.T, strs, bools []string, extra apischema.Properties) apischema.Properties {
	t.Helper()
	props := apischema.Properties{}
	for _, key := range strs {
		props[key] = apischema.Property{Type: apischema.String, Optional: true}
	}
	for _, key := range bools {
		props[key] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	for key, prop := range extra {
		props[key] = prop
	}
	return compiledMirror(t, props)
}

func mountPBSRealmRoutes(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	str := apischema.Property{Type: apischema.String, Optional: true}
	realm := apischema.Property{Type: apischema.String}
	del := apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	h.mount(http.MethodGet, "/access/domains/openid", nil, h.handler.ListPBSOpenIDRealms)
	h.mount(http.MethodPut, "/access/domains/openid/:realm", realmMirror(t, pbsOpenIDUpdateStrings, pbsOpenIDBools,
		apischema.Properties{"realm": realm, "delete": del, "save_token": str}), h.handler.UpdatePBSOpenIDRealm)
	h.mount(http.MethodDelete, "/access/domains/openid/:realm", compiledMirror(t, apischema.Properties{
		"realm": realm, "save_token": str}), h.handler.DeletePBSOpenIDRealm)
	h.mount(http.MethodDelete, "/access/domains/ldap/:realm", compiledMirror(t, apischema.Properties{
		"realm": realm, "save_token": str}), h.handler.DeletePBSLDAPRealm)
	h.mount(http.MethodPut, "/access/domains/ldap/:realm", realmMirror(t, pbsLDAPStringKeys("ldap"), pbsLDAPBools,
		apischema.Properties{"realm": realm, "delete": del, "save_token": str,
			"port": {Type: apischema.Integer, Optional: true}, "acknowledge_insecure_tls": {Type: apischema.Boolean, Optional: true}}),
		h.handler.UpdatePBSLDAPRealm)
	h.mount(http.MethodPut, "/access/domains/pam", realmMirror(t, []string{"comment"}, []string{"default"},
		apischema.Properties{"delete": del, "save_token": str}), h.handler.UpdatePBSPAMRealm)
	h.mount(http.MethodPost, "/access/domains/ldap", realmMirror(t, pbsLDAPStringKeys("ldap"), pbsLDAPBools,
		apischema.Properties{"realm": realm, "port": {Type: apischema.Integer, Optional: true}}), h.handler.CreatePBSLDAPRealm)
	h.mount(http.MethodPost, "/access/domains/ldap/:realm/sync", realmMirror(t, []string{"remove-vanished"},
		[]string{"dry-run", "enable-new"}, apischema.Properties{"realm": realm}), h.handler.SyncPBSLDAPRealm)
}

// A realm read names whether a client key is set and never carries it, and
// answers a save token in place of PBS's digest. A change sends PBS the file's
// fresh digest only while the token still matches (409 otherwise, nothing sent),
// forwards only what was named, and its audit row names no secret.
func TestPBSRealmReadAndWrite(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSRealmRoutes(t, h)
	h.answer(http.MethodGet, "/config/access/openid", pbsData("["+realmOpenIDJSON+"]", realmDigest1))

	status, body := h.call(t, http.MethodGet, "/access/domains/openid", "")
	if status != http.StatusOK || strings.Contains(body, "client-key-sentinel-01") || strings.Contains(body, realmDigest1) {
		t.Fatalf("read = %d %s, want no client key and no raw digest", status, body)
	}
	var read struct {
		Items []pbsOpenIDRealmView `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &read); err != nil || len(read.Items) != 1 ||
		!read.Items[0].ClientKeySet || read.Items[0].SaveToken == "" {
		t.Fatalf("read = %s (%v), want client-key-set and a save token", body, err)
	}
	update := `{"save_token":"` + read.Items[0].SaveToken + `","issuer-url":"https://192.0.2.51","client-key":"client-key-sentinel-02","default":true}`

	// domains.cfg changed since the read.
	h.answer(http.MethodGet, "/config/access/openid/realm01", pbsData(realmOpenIDJSON, realmDigest2))
	if status, body := h.call(t, http.MethodPut, "/access/domains/openid/realm01", update); status != http.StatusConflict {
		t.Fatalf("a stale token = %d %s, want 409", status, body)
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPut {
			t.Fatalf("PBS was sent a write after a stale token: %v", call)
		}
	}

	h.answer(http.MethodGet, "/config/access/openid/realm01", pbsData(realmOpenIDJSON, realmDigest1))
	h.answer(http.MethodPut, "/config/access/openid/realm01", pbsData("null"))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPut, "/access/domains/openid/realm01", update); status != http.StatusOK {
		t.Fatalf("update = %d %s", status, body)
	}
	calls := h.capture.received()
	form := calls[len(calls)-1].Form
	if form.Get("digest") != realmDigest1 || form.Get("issuer-url") != "https://192.0.2.51" ||
		form.Get("default") != "true" || form.Has("save_token") || form.Has("comment") {
		t.Errorf("PBS was sent %v, want the named fields and PBS's fresh digest only", form)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "pbs_realm_updated" ||
		strings.Contains(string(audits[0].Details), "client-key-sentinel-02") ||
		strings.Contains(string(audits[0].Details), `"client-key"`) {
		t.Errorf("audit rows = %+v, want one realm update that names no client key", audits)
	}
}

// The pam realm's change forwards only the comment that changed.
func TestPBSSimpleRealmForwardsOnlyTheComment(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSRealmRoutes(t, h)
	h.answer(http.MethodPut, "/config/access/pam", pbsData("null"))
	if status, body := h.call(t, http.MethodPut, "/access/domains/pam", `{"comment":"c1"}`); status != http.StatusOK {
		t.Fatalf("update = %d %s", status, body)
	}
	calls := h.capture.received()
	if form := calls[len(calls)-1].Form; len(form) != 1 || form.Get("comment") != "c1" {
		t.Errorf("PBS was sent %v, want the comment alone", form)
	}
}

// A directory realm's bind password goes to PBS and into no audit row or error
// text; a sync that removes anything and is not a dry run needs delete:pbs, and
// its UPID is tracked.
func TestPBSDirectoryRealmCreateAndSync(t *testing.T) {
	t.Parallel()
	const secret = "bind-password-sentinel-01"
	h := newPBSHarness(t)
	mountPBSRealmRoutes(t, h)
	h.answer(http.MethodPost, "/config/access/ldap", pbsData("null"))
	status, body := h.call(t, http.MethodPost, "/access/domains/ldap",
		`{"realm":"realm02","server1":"192.0.2.60","base-dn":"dc=example,dc=com","user-attr":"uid","verify":true,"port":636,"password":"`+secret+`"}`)
	if status != http.StatusOK {
		t.Fatalf("create = %d %s", status, body)
	}
	calls := h.capture.received()
	if form := calls[len(calls)-1].Form; form.Get("password") != secret || form.Get("verify") != "true" ||
		form.Get("port") != "636" || form.Get("realm") != "realm02" {
		t.Errorf("PBS was sent %v, want the fields as given", form)
	}
	for _, audit := range h.dbtx.auditInserts(t) {
		if strings.Contains(string(audit.Details), secret) || strings.Contains(string(audit.Details), `"password"`) {
			t.Errorf("audit details %s carry the bind password", audit.Details)
		}
	}
	h.answer(http.MethodPost, "/config/access/ldap", pbsRefusal(http.StatusBadRequest, "bind failed for "+secret))
	if status, body := h.call(t, http.MethodPost, "/access/domains/ldap",
		`{"realm":"realm03","server1":"192.0.2.60","password":"`+secret+`"}`); status < 400 || strings.Contains(body, secret) {
		t.Errorf("a refusal = %d %s, want an error without the password", status, body)
	}

	const (
		plainDefaults  = `{"realm":"realm02","server1":"192.0.2.60","sync-defaults-options":"enable-new=1"}`
		removeDefaults = `{"realm":"realm02","server1":"192.0.2.60","sync-defaults-options":"enable-new=1,remove-vanished=entry"}`
	)
	for _, tt := range []struct {
		name, body, realm string
		grants            []string
		status            int
	}{
		{"remove-vanished needs delete:pbs", `{"remove-vanished":"entry"}`, plainDefaults, []string{"manage:pbs", "manage:access"}, http.StatusForbidden},
		{"a dry run does not", `{"remove-vanished":"entry","dry-run":true}`, plainDefaults, []string{"manage:pbs", "manage:access"}, http.StatusOK},
		{"neither does a sync of a realm whose defaults remove nothing", `{"enable-new":true}`, plainDefaults, []string{"manage:pbs", "manage:access"}, http.StatusOK},
		{"a sync that names none applies the realm's removing defaults", `{"enable-new":true}`, removeDefaults, []string{"manage:pbs", "manage:access"}, http.StatusForbidden},
		{"a realm that cannot be read refuses the sync", `{"enable-new":true}`, "", []string{"manage:pbs", "manage:access"}, http.StatusNotFound},
		{"with delete:pbs", `{"remove-vanished":"acl;entry"}`, plainDefaults, []string{"manage:pbs", "manage:access", "delete:pbs"}, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newPBSHarness(t)
			mountPBSRealmRoutes(t, h)
			h.engine = newGrantEngine(tt.grants...)
			if tt.realm != "" {
				h.answer(http.MethodGet, "/config/access/ldap/realm02", pbsData(tt.realm, realmDigest1))
			}
			h.answer(http.MethodPost, "/access/domains/realm02/sync", pbsData(`"`+pbsUPIDSample+`"`))
			status, body := h.call(t, http.MethodPost, "/access/domains/ldap/realm02/sync", tt.body)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			if tt.status == http.StatusOK {
				if !strings.Contains(body, pbsUPIDSample) || len(h.dbtx.queried("InsertPBSTaskHistory")) != 1 {
					t.Errorf("answer %s, task rows %d, want the UPID tracked once", body, len(h.dbtx.queried("InsertPBSTaskHistory")))
				}
			}
		})
	}
}

// A realm change that moves where PBS binds, or where it sends the OpenID client
// key, is refused until the secret is entered again; a weaker transport needs an
// acknowledgement; the write carries the digest of the read it was decided from;
// and a realm is removed only as its own type.
func TestPBSRealmWriteGates(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, method, path, body string
		stored                   string // the read PBS answers, at storedPath
		storedPath               string
		status                   int
		sent                     bool // PBS was sent the write
		refused                  bool // the redirect refusal was audited
	}{
		{"a new server without the bind password", http.MethodPut, "/access/domains/ldap/realm02",
			`{"server1":"192.0.2.61"}`, realmLDAPJSON, "/config/access/ldap/realm02", http.StatusBadRequest, false, true},
		// PBS binds with the stored password even when the bind DN is empty.
		{"a new server on a realm with no bind DN", http.MethodPut, "/access/domains/ldap/realm02",
			`{"server1":"192.0.2.61"}`, `{"realm":"realm02","server1":"192.0.2.60","base-dn":"dc=example,dc=com","user-attr":"uid"}`,
			"/config/access/ldap/realm02", http.StatusBadRequest, false, true},
		// PBS clears what delete lists first and then applies what is sent.
		{"a bind DN sent and deleted", http.MethodPut, "/access/domains/ldap/realm02",
			`{"server1":"192.0.2.61","bind-dn":"cn=user,dc=example,dc=com","delete":["bind-dn"]}`, realmLDAPJSON,
			"/config/access/ldap/realm02", http.StatusBadRequest, false, false},
		{"a port and a fallback sent and deleted", http.MethodPut, "/access/domains/ldap/realm02",
			`{"server2":"192.0.2.62","port":636,"delete":["server2","port"]}`, realmLDAPJSON,
			"/config/access/ldap/realm02", http.StatusBadRequest, false, false},
		{"a new server with it", http.MethodPut, "/access/domains/ldap/realm02",
			`{"server1":"192.0.2.61","password":"pw-sentinel-0001"}`, realmLDAPJSON, "/config/access/ldap/realm02", http.StatusOK, true, false},
		{"a new bind account with the password deleted", http.MethodPut, "/access/domains/ldap/realm02",
			`{"bind-dn":"cn=other,dc=example,dc=com","delete":["password"]}`, realmLDAPJSON, "/config/access/ldap/realm02", http.StatusOK, true, false},
		{"a comment alone", http.MethodPut, "/access/domains/ldap/realm02",
			`{"comment":"c1"}`, realmLDAPJSON, "/config/access/ldap/realm02", http.StatusOK, true, false},
		{"LDAPS to plain LDAP needs the acknowledgement", http.MethodPut, "/access/domains/ldap/realm02",
			`{"mode":"ldap","password":"pw-sentinel-0001"}`, realmLDAPJSON, "/config/access/ldap/realm02", http.StatusUnprocessableEntity, false, false},
		{"acknowledged", http.MethodPut, "/access/domains/ldap/realm02",
			`{"mode":"ldap","password":"pw-sentinel-0001","acknowledge_insecure_tls":true}`, realmLDAPJSON, "/config/access/ldap/realm02", http.StatusOK, true, false},
		{"a new issuer without the client key", http.MethodPut, "/access/domains/openid/realm01",
			`{"issuer-url":"https://192.0.2.51"}`, realmOpenIDJSON, "/config/access/openid/realm01", http.StatusBadRequest, false, true},
		{"another type's realm is not removed by this route", http.MethodDelete, "/access/domains/openid/realm02",
			"", "", "/config/access/openid/realm02", http.StatusNotFound, false, false},
		{"pam is not removed", http.MethodDelete, "/access/domains/ldap/pam",
			"", "", "/config/access/ldap/pam", http.StatusBadRequest, false, false},
		{"a realm of its type is removed with the read's digest", http.MethodDelete, "/access/domains/ldap/realm02",
			"", realmLDAPJSON, "/config/access/ldap/realm02", http.StatusOK, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			mountPBSRealmRoutes(t, h)
			if tt.stored != "" {
				h.answer(http.MethodGet, tt.storedPath, pbsData(tt.stored, realmDigest1))
			} else {
				h.answer(http.MethodGet, tt.storedPath, pbsRefusal(http.StatusBadRequest, "unable to find realm"))
			}
			h.answer(tt.method, tt.storedPath, pbsData("null"))
			status, body := h.call(t, tt.method, tt.path, tt.body)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			var writes []pbsCall
			for _, call := range h.capture.received() {
				if call.Method == tt.method {
					writes = append(writes, call)
				}
			}
			if tt.sent != (len(writes) == 1) {
				t.Fatalf("PBS saw %d writes, want sent=%v", len(writes), tt.sent)
			}
			if tt.sent {
				if got := writes[0].Form.Get("digest"); tt.method == http.MethodPut && got != realmDigest1 {
					t.Errorf("the write carried digest %q, want the read's", got)
				}
				if tt.method == http.MethodDelete && !strings.Contains(writes[0].Target, realmDigest1) {
					t.Errorf("the removal %q does not carry the read's digest", writes[0].Target)
				}
			}
			if tt.refused {
				audits := h.dbtx.auditInserts(t)
				if len(audits) != 1 || audits[0].Action != "pbs_realm_credential_redirect_refused" {
					t.Errorf("audit rows = %+v, want the refusal", audits)
				}
			}
		})
	}
}
