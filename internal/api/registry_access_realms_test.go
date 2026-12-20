package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

const realmSyncUPID = "UPID:pve-01:0000ABCD:00001234:67890123:auth-realm-sync:realm01:nexara@pve:"

// The realm sync through its real route over the stand-in Proxmox, whose token user is
// nexara@pve: what a sync removes is read from the realm when none is sent, a removal in
// the token user's realm is refused unless forced, and what was gated is what is sent.
func TestAccessRealmSync(t *testing.T) {
	t.Parallel()
	domain := func(defaults string) string {
		return `{"data":{"type":"ldap","sync-defaults-options":"` + defaults + `"}}`
	}
	const ownUser = "GET /api2/json/access/users/nexara@pve"
	groups := func(g string) string { return `{"data":{"groups":[` + g + `]}}` }
	for _, tc := range []struct {
		name         string
		realm, body  string
		query        string
		domain       string // the realm read; "refuse" makes Proxmox refuse it
		userGroups   string // the token user's read
		wantStatus   int
		wantForm     url.Values // the sync Proxmox received; nil: none
		wantAction   string
		wantInDetail string
		wantInReason string // in the refusal's message
		listsFail    bool   // the cluster's realms cannot be read
	}{
		// "p.e" is a realm id whose "." matches the "v" of nexara@pve, as Proxmox's regex does.
		{name: "users in scope in the token user's realm, through the defaults: refused", realm: "p.e",
			domain: domain("scope=both,remove-vanished=entry"), wantStatus: fiber.StatusConflict},
		{name: "the same, forced: sent with the scope and removal that were gated", realm: "p.e", query: "?force=true",
			domain: domain("scope=both,remove-vanished=entry"), wantStatus: 200, wantAction: "sync",
			wantForm:     url.Values{"scope": {"both"}, "remove-vanished": {"entry"}, "enable-new": {"1"}},
			wantInDetail: `"remove_vanished_from_defaults":true`},
		{name: "none sent does not spare the token user's realm: enable and expire are overwritten", realm: "p.e",
			body: `{"scope":"users","remove_vanished":"none"}`, wantStatus: fiber.StatusConflict},
		// "p.m" matches root@pam the same way.
		{name: "a realm whose id matches root@pam: refused", realm: "p.m",
			body: `{"scope":"users","remove_vanished":"entry"}`, wantStatus: fiber.StatusConflict,
			wantInReason: "reaches realm pam:"},
		{name: "a realm whose id matches another realm's: refused", realm: "realm.1",
			body: `{"scope":"users","remove_vanished":"entry"}`, wantStatus: fiber.StatusConflict,
			wantInReason: "reaches realm realm01:"},
		{name: "a dotted realm id whose reach cannot be read: refused", realm: "p.m", listsFail: true,
			body: `{"scope":"users","remove_vanished":"entry"}`, wantStatus: fiber.StatusConflict, wantInReason: "could not read"},
		{name: "a groups sync whose realm id matches another realm's groups: refused", realm: "realm.1",
			body: `{"scope":"groups","remove_vanished":"entry"}`, userGroups: groups(`"ops"`), wantStatus: fiber.StatusConflict,
			wantInReason: "group devs-realm01:"},
		{name: "a dotted realm id that matches no other realm or group: passes", realm: "real.m01",
			body: `{"scope":"users","remove_vanished":"entry"}`, domain: `{"data":{"type":"ldap"}}`, wantStatus: 200,
			wantAction: "sync", wantForm: url.Values{"scope": {"users"}, "remove-vanished": {"entry"}, "enable-new": {"1"}}},
		{name: "a sync that removes nothing reaches no other realm: passes", realm: "p.m",
			body: `{"scope":"users","remove_vanished":"none"}`, domain: `{"data":{"type":"ldap"}}`, wantStatus: 200,
			wantAction: "sync", wantForm: url.Values{"scope": {"users"}, "remove-vanished": {"none"}, "enable-new": {"1"}}},
		{name: "a groups sync whose groups' ending is another realm's: refused", realm: "ldap", userGroups: groups(`"ops"`),
			body: `{"scope":"groups","remove_vanished":"entry"}`, wantStatus: fiber.StatusConflict,
			wantInReason: "the groups of realm test-ldap"},
		{name: "the same realm, groups only: passes, as it rewrites no user", realm: "p.m",
			body: `{"scope":"groups","remove_vanished":"none"}`, userGroups: groups(`"ops"`), wantStatus: 200,
			wantAction: "sync", wantForm: url.Values{"scope": {"groups"}, "remove-vanished": {"none"}, "enable-new": {"1"}}},
		{name: "groups only, token user in one of the realm's groups: refused", realm: "realm01",
			body: `{"scope":"groups","remove_vanished":"none"}`, userGroups: groups(`"ops-realm01"`), wantStatus: fiber.StatusConflict},
		{name: "groups only, token user in none of them: passes", realm: "realm01",
			body: `{"scope":"groups","remove_vanished":"none"}`, userGroups: groups(`"ops","ops-other"`), wantStatus: 200,
			wantAction: "sync", wantForm: url.Values{"scope": {"groups"}, "remove-vanished": {"none"}, "enable-new": {"1"}}},
		{name: "no scope anywhere: refused before anything is sent", realm: "realm01",
			domain: domain("remove-vanished=entry"), wantStatus: fiber.StatusBadRequest},
		{name: "groups only, the token user is in the realm: refused", realm: "p.e",
			body: `{"scope":"groups","remove_vanished":"none"}`, userGroups: groups(`"ops"`), wantStatus: fiber.StatusConflict},
		{name: "the scope comes from the defaults and is sent", realm: "realm01",
			domain: domain("scope=users,remove-vanished=acl;properties"), wantStatus: 200, wantAction: "sync",
			wantForm:     url.Values{"scope": {"users"}, "remove-vanished": {"acl;properties"}, "enable-new": {"1"}},
			wantInDetail: `"scope":"users"`},
		{name: "a realm that names no defaults sends none, so a later edit cannot widen it", realm: "realm01",
			body: `{"scope":"both"}`, domain: `{"data":{"type":"ldap"}}`, userGroups: groups(""), wantStatus: 200, wantAction: "sync",
			wantForm: url.Values{"scope": {"both"}, "remove-vanished": {"none"}, "enable-new": {"1"}}, wantInDetail: `"enable_new":"1"`},
		{name: "enable-new from the defaults is audited", realm: "realm01", body: `{"scope":"users"}`,
			domain: domain("enable-new=0"), wantStatus: 200, wantAction: "sync",
			wantForm: url.Values{"scope": {"users"}, "remove-vanished": {"none"}, "enable-new": {"0"}}, wantInDetail: `"enable_new":"0"`},
		{name: "a realm that cannot be read refuses the sync", realm: "realm01",
			domain: "refuse", wantStatus: fiber.StatusBadGateway},
		{name: "a preview reads nothing and refuses nothing", realm: "p.e", body: `{"dry_run":true,"scope":"users","enable_new":false}`,
			domain: domain("remove-vanished=entry"), wantStatus: 200, wantAction: "sync_preview",
			wantForm: url.Values{"dry-run": {"1"}, "scope": {"users"}, "enable-new": {"0"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app, pve, store := newAccessApp(t, manageAccess, func(h *handlers.AccessHandler) []realRoute {
				return []realRoute{{fiber.MethodPost, accessScope + "/domains/:realm/sync", h.SyncDomain}}
			})
			readPath := "GET /api2/json/access/domains/" + tc.realm
			switch tc.domain {
			case "":
			case "refuse":
				pve.refuse(readPath, http.StatusInternalServerError, `{"data":null}`)
			default:
				pve.reply(readPath, tc.domain)
			}
			if tc.userGroups != "" {
				pve.reply(ownUser, tc.userGroups)
			}
			pve.reply("POST /api2/json/access/domains/"+tc.realm+"/sync", `{"data":"`+realmSyncUPID+`"}`)
			pve.reply("GET /api2/json/access/domains", `{"data":[{"realm":"pam","type":"pam"},{"realm":"pve","type":"pve"},{"realm":"realm01","type":"ldap"},{"realm":"real.m01","type":"ldap"},{"realm":"test-ldap","type":"ldap"}]}`)
			pve.reply("GET /api2/json/access/groups", `{"data":[{"groupid":"devs-realm01"},{"groupid":"ops-real.m01"}]}`)
			if tc.listsFail {
				pve.refuse("GET /api2/json/access/domains", http.StatusInternalServerError, `{"data":null}`)
			}
			body := tc.body
			if body == "" {
				body = `{}`
			}
			target := strings.Replace(accessRoute(accessScope+"/domains/:realm/sync"), testAccessRealm, tc.realm, 1) + tc.query
			req := jsonRequest(http.MethodPost, target, body)
			req.Header.Set("X-Test-User", "yes")
			status, env := send(t, app, req)
			if status != tc.wantStatus {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tc.wantStatus)
			}
			if tc.wantStatus == fiber.StatusConflict && env.Error != handlers.CredentialGuardCode {
				t.Errorf("the refusal's slug is %q, want %q", env.Error, handlers.CredentialGuardCode)
			}
			if !strings.Contains(env.Message, tc.wantInReason) {
				t.Errorf("the refusal says %q, want it to say %q", env.Message, tc.wantInReason)
			}
			var synced []accessUpdatePVERequest
			for _, r := range pve.requests() {
				if r.method == http.MethodPost {
					synced = append(synced, r)
				}
			}
			if tc.wantForm == nil {
				if len(synced) != 0 || len(store.auditRows()) != 0 {
					t.Fatalf("a refused sync reached Proxmox (%d) or was audited (%d rows)", len(synced), len(store.auditRows()))
				}
				return
			}
			if len(synced) != 1 || !sameForm(synced[0].form, tc.wantForm) {
				t.Fatalf("Proxmox received %v, want one sync with %v", synced, tc.wantForm)
			}
			row := oneAccessAuditRow(t, store.auditRows())
			if row.resourceType != "pve_realm" || row.resourceID != tc.realm || row.action != tc.wantAction ||
				!strings.Contains(row.details, tc.wantInDetail) {
				t.Errorf("audit row = %+v, want pve_realm %s %s with %q", row, tc.realm, tc.wantAction, tc.wantInDetail)
			}
		})
	}
}
