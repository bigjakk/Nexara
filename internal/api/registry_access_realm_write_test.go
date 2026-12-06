package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The realm write routes through their real declarations over the stand-in Proxmox:
// what reaches Proxmox, what is audited (names, never a secret), and the gates a
// stored credential is behind.

const (
	realmWriteBind  = "bind-secret-sentinel"
	realmWriteKey   = "client-key-sentinel"
	realmWriteYubi  = "yubico-key-sentinel"
	realmWritePath  = "/api2/json/access/domains/realm01"
	realmWriteRoute = accessScope + "/domains/:realm"
)

func realmWriteApp(t *testing.T) (*fiber.App, *accessUpdatePVE, *accessUpdateDB) {
	t.Helper()
	return newAccessApp(t, grantsOf("view:"+handlers.AccessResource, "manage:"+handlers.AccessResource), func(h *handlers.AccessHandler) []realRoute {
		return []realRoute{
			{fiber.MethodGet, realmWriteRoute, h.GetDomain},
			{fiber.MethodPut, realmWriteRoute, h.UpdateDomain},
			{fiber.MethodDelete, realmWriteRoute, h.DeleteDomain},
			{fiber.MethodPost, accessScope + "/domains", h.CreateDomain},
		}
	})
}

func realmWriteRequest(method, realm, query, body string) *http.Request {
	target := accessRoute(accessScope + "/domains")
	if realm != "" {
		target = strings.Replace(accessRoute(realmWriteRoute), testAccessRealm, realm, 1)
	}
	req := jsonRequest(method, target+query, body)
	req.Header.Set("X-Test-User", "yes")
	return req
}

func realmSection(digest string, fields string) string {
	return `{"data":{` + fields + `,"digest":"` + digest + `"}}`
}

const (
	realmLDAP = `"type":"ldap","server1":"192.0.2.10","base_dn":"dc=example,dc=com","user_attr":"uid","mode":"ldaps","verify":1,"bind_dn":"cn=bind"`
	realmOIDC = `"type":"openid","issuer-url":"https://192.0.2.50","client-id":"client01","client-key":"` + realmWriteKey + `"`
	realmPVE  = `"type":"pve","tfa":"type=yubico,id=77,key=` + realmWriteYubi + `,url=https://192.0.2.60/api"`
)

func TestAccessRealmWrite(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		method       string
		realm        string
		query, body  string
		section      string // the realm as the first read finds it
		changedFile  bool   // the file moved after the client's read
		tokenOwner   string // the token's user, when not nexara@pve
		wantStatus   int
		wantForm     url.Values // what reached Proxmox; nil: nothing was written
		wantAction   string     // the one audit row; "": none
		wantInDetail string
	}{
		{name: "an LDAP server moved without the bind password is refused and audited", method: "PUT", realm: "realm01",
			body: `{"server1":"192.0.2.99"}`, section: realmLDAP, wantStatus: 400, wantAction: "credential_redirect_refused",
			wantInDetail: `"field":"server, port, mode, verify or bind_dn"`},
		{name: "the same with the password entered passes, pinned to the read's digest", method: "PUT", realm: "realm01",
			body: `{"server1":"192.0.2.99","password":"` + realmWriteBind + `"}`, section: realmLDAP, wantStatus: 200,
			wantForm:   url.Values{"server1": {"192.0.2.99"}, "password": {realmWriteBind}, "digest": {"d1"}},
			wantAction: "updated", wantInDetail: `"password_set":true`},
		{name: "the same with the password and the bind user cleared passes", method: "PUT", realm: "realm01",
			body: `{"server1":"192.0.2.99","delete":["password","bind_dn"]}`, section: realmLDAP, wantStatus: 200,
			wantForm:   url.Values{"server1": {"192.0.2.99"}, "delete": {"password,bind_dn"}, "digest": {"d1"}},
			wantAction: "updated"},
		{name: "clearing the password with a bind user left is not entering one", method: "PUT", realm: "realm01",
			body: `{"server1":"192.0.2.99","delete":["password"],"check_connection":true}`, section: realmLDAP, wantStatus: 400,
			wantAction: "credential_redirect_refused"},
		{name: "a comment change needs no password", method: "PUT", realm: "realm01", body: `{"comment":"c"}`, section: realmLDAP,
			wantStatus: 200, wantForm: url.Values{"comment": {"c"}, "digest": {"d1"}}, wantAction: "updated"},
		{name: "a key both sent and cleared is refused", method: "PUT", realm: "realm01",
			body: `{"comment":"c","delete":["comment"]}`, section: realmLDAP, wantStatus: 400},
		{name: "a required setting is not cleared", method: "PUT", realm: "realm01",
			body: `{"delete":["server1"]}`, section: realmLDAP, wantStatus: 400},
		{name: "a setting of another kind is refused", method: "PUT", realm: "realm01",
			body: `{"issuer-url":"https://192.0.2.51"}`, section: realmLDAP, wantStatus: 400},
		{name: "a stale save token is a conflict", method: "PUT", realm: "realm01", body: `{"comment":"c"}`,
			section: realmLDAP, changedFile: true, wantStatus: 409},
		{name: "ldaps down to plain ldap needs the acknowledgement", method: "PUT", realm: "realm01",
			body: `{"mode":"ldap","password":"` + realmWriteBind + `"}`, section: realmLDAP, wantStatus: 422},
		{name: "an OpenID issuer moved without the stored client key is refused", method: "PUT", realm: "realm01",
			body: `{"issuer-url":"https://192.0.2.51"}`, section: realmOIDC, wantStatus: 400, wantAction: "credential_redirect_refused"},
		{name: "with the client key it passes, and the key is not audited", method: "PUT", realm: "realm01",
			body: `{"issuer-url":"https://192.0.2.51","client-key":"` + realmWriteKey + `"}`, section: realmOIDC, wantStatus: 200,
			wantForm:   url.Values{"issuer-url": {"https://192.0.2.51"}, "client-key": {realmWriteKey}, "digest": {"d1"}},
			wantAction: "updated", wantInDetail: `"client_key_set":true`},
		{name: "a Yubico URL moved without its key is refused", method: "PUT", realm: "realm01",
			body: `{"tfa":"type=yubico,id=77,url=https://192.0.2.61/api"}`, section: realmPVE, wantStatus: 400,
			wantAction: "credential_redirect_refused"},
		{name: "an OpenID issuer is gated even when Proxmox returned no client key", method: "PUT", realm: "realm01",
			body: `{"issuer-url":"https://192.0.2.51"}`, section: `"type":"openid","issuer-url":"https://192.0.2.50","client-id":"c"`,
			wantStatus: 400, wantAction: "credential_redirect_refused"},
		{name: "a key part of the caller's own, even empty, is never spliced onto", method: "PUT", realm: "realm01",
			body: `{"tfa":"type=yubico,id=77,key=,url=https://192.0.2.60/api"}`, section: realmPVE, wantStatus: 200,
			wantForm:   url.Values{"tfa": {"type=yubico,id=77,key=,url=https://192.0.2.60/api"}, "digest": {"d1"}},
			wantAction: "updated"},
		{name: "a Yubico id edit keeps the stored key", method: "PUT", realm: "realm01",
			body: `{"tfa":"type=yubico,id=78,url=https://192.0.2.60/api"}`, section: realmPVE, wantStatus: 200,
			wantForm:   url.Values{"tfa": {"type=yubico,id=78,url=https://192.0.2.60/api,key=" + realmWriteYubi}, "digest": {"d1"}},
			wantAction: "updated", wantInDetail: `"tfa_type":"yubico"`},
		{name: "the token user's realm is not removed unless forced", method: "DELETE", realm: "realm01", section: realmLDAP,
			tokenOwner: "nexara@realm01", wantStatus: 409},
		{name: "removal, forced", method: "DELETE", realm: "realm01", query: "?force=true", section: realmLDAP,
			tokenOwner: "nexara@realm01", wantStatus: 204, wantForm: url.Values{}, wantAction: "deleted"},
		{name: "pam and pve stay", method: "DELETE", realm: "pve", section: realmPVE, wantStatus: 400},
		{name: "create without a required setting", method: "POST", body: `{"realm":"realm01","type":"ldap","server1":"192.0.2.10"}`,
			wantStatus: 400},
		{name: "create of a reserved name", method: "POST", body: `{"realm":"pam","type":"openid","issuer-url":"https://192.0.2.50","client-id":"c"}`,
			wantStatus: 400},
		{name: "create of an unencrypted LDAP realm needs the acknowledgement", method: "POST",
			body:       `{"realm":"realm01","type":"ldap","server1":"192.0.2.10","base_dn":"dc=example,dc=com","user_attr":"uid"}`,
			wantStatus: 422},
		{name: "create, acknowledged: the password goes to Proxmox, never to the audit row", method: "POST",
			body: `{"realm":"realm01","type":"ldap","server1":"192.0.2.10","base_dn":"dc=example,dc=com","user_attr":"uid",` +
				`"password":"` + realmWriteBind + `","check_connection":true,"acknowledge_insecure_tls":true}`,
			wantStatus: 201, wantAction: "created", wantInDetail: `"password_set":true`,
			wantForm: url.Values{"realm": {"realm01"}, "type": {"ldap"}, "server1": {"192.0.2.10"}, "base_dn": {"dc=example,dc=com"},
				"user_attr": {"uid"}, "password": {realmWriteBind}, "check-connection": {"1"}}},
		{name: "create of an OpenID realm", method: "POST",
			body:       `{"realm":"realm02","type":"openid","issuer-url":"https://192.0.2.50","client-id":"client01","client-key":"` + realmWriteKey + `"}`,
			wantStatus: 201, wantAction: "created", wantInDetail: `"client_key_set":true`,
			wantForm: url.Values{"realm": {"realm02"}, "type": {"openid"}, "issuer-url": {"https://192.0.2.50"},
				"client-id": {"client01"}, "client-key": {realmWriteKey}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app, pve, store := realmWriteApp(t)
			if tc.tokenOwner != "" {
				store.cluster.TokenID = tc.tokenOwner + "!api"
			}
			path := realmWritePath
			if tc.realm == "pve" {
				path = "/api2/json/access/domains/pve"
			}
			var token string
			if tc.section != "" {
				// The file as the first read finds it, and as the save finds it.
				pve.reply("GET "+path, realmSection("d1", tc.section))
				if tc.changedFile {
					pve.reply("GET "+path, realmSection("d2", tc.section))
					pve.replyEach("GET "+path, realmSection("d1", tc.section))
				}
				status, raw := sendBody(t, app, realmWriteRequest("GET", tc.realm, "", ""))
				var got struct {
					SaveToken string `json:"save_token"`
				}
				if status != 200 || json.Unmarshal(raw, &got) != nil || got.SaveToken == "" {
					t.Fatalf("the read answered %d %s, want a save token", status, raw)
				}
				token = got.SaveToken
				if strings.Contains(string(raw), realmWriteKey) || strings.Contains(string(raw), realmWriteYubi) {
					t.Fatalf("the read carries a secret: %s", raw)
				}
				store.audits = nil
				pve.mu.Lock()
				pve.seen = nil
				pve.mu.Unlock()
			}
			body := tc.body
			if tc.method == "PUT" && token != "" {
				// Every save carries the token of the read it was made on.
				body = strings.Replace(body, "{", `{"save_token":"`+token+`",`, 1)
			}
			status, raw := sendBody(t, app, realmWriteRequest(tc.method, tc.realm, tc.query, body))
			if status != tc.wantStatus {
				t.Fatalf("status = %d (%s), want %d", status, clipForFailure(string(raw), 300), tc.wantStatus)
			}
			if tc.wantStatus == fiber.StatusConflict && !tc.changedFile &&
				!strings.Contains(string(raw), handlers.CredentialGuardCode) {
				t.Errorf("the refusal %s does not carry the guard's slug", raw)
			}
			var written *accessUpdatePVERequest
			for _, r := range pve.requests() {
				if r.method != http.MethodGet {
					r := r
					written = &r
				}
			}
			switch {
			case tc.wantForm == nil && written != nil:
				t.Fatalf("a refused request reached Proxmox: %s %s %v", written.method, written.path, written.form)
			case tc.wantForm != nil && (written == nil || !sameForm(written.form, tc.wantForm)):
				t.Fatalf("Proxmox received %+v, want %v", written, tc.wantForm)
			}
			rows := store.auditRows()
			if tc.wantAction == "" {
				if len(rows) != 0 {
					t.Fatalf("the request wrote %d audit rows, want none", len(rows))
				}
				return
			}
			row := oneAccessAuditRow(t, rows)
			if row.resourceType != "pve_realm" || row.action != tc.wantAction || !strings.Contains(row.details, tc.wantInDetail) {
				t.Errorf("audit row = %+v, want pve_realm %s with %q", row, tc.wantAction, tc.wantInDetail)
			}
			for _, secret := range []string{realmWriteBind, realmWriteKey, realmWriteYubi} {
				if strings.Contains(row.details, secret) || strings.Contains(string(raw), secret) {
					t.Errorf("a secret reached the audit row or the answer: %s / %s", row.details, raw)
				}
			}
		})
	}
}
