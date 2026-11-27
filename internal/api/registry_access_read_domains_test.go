package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// Both realm reads are gated on view:access, which every built-in Viewer holds.
// Proxmox's single-realm read returns a realm's section as stored, and that holds
// secrets: a Yubico setting's API key inside tfa, and an OIDC realm's client-key. The
// reads send the type alone, as Proxmox's own realm list does (the single read the rest
// of the setting but the key apart from it), and nothing else of the sort. Two layers
// see to it, the client (proxmox.RealmTFAType,
// pinned in internal/proxmox) and the handlers' shapers (access_realm_test.go in
// internal/api/handlers), and each hides the other's absence from a test that goes
// through both, so this file proves the end result on the REAL declarations, permission
// gate, handlers and client over the stand-ins.

// The values the stand-in Proxmox holds in a realm: the Yubico values in its tfa, the
// key the secret among them, and a client-key. Findable in a body whatever they sit
// under, and none real.
const (
	realmReadID  = "PROBE-REALM-YUBICO-ID-NOT-A-REAL-VALUE"
	realmReadKey = "PROBE-REALM-YUBICO-KEY-NOT-A-REAL-VALUE"
	realmReadURL = "https://example.com/wsapi/2.0/verify"
	// realmReadClientKey stands for a key of domains.cfg that no realm type decodes:
	// an OIDC realm's client-key.
	realmReadClientKey = "PROBE-REALM-CLIENT-KEY-NOT-A-REAL-VALUE"
	// realmReadYubico is a Yubico setting as Proxmox stores it and its single read returns it.
	realmReadYubico = "type=yubico,id=" + realmReadID + ",key=" + realmReadKey + ",url=" + realmReadURL

	realmReadRealm = "realm01"
)

// realmReadSingle is what the stand-in Proxmox answers to GET /access/domains/realm01:
// the realm's stored section, tfa (when there is one) in the property-string form, and
// a client-key and the file's digest, which no read returns. It sends no realm id, as
// Proxmox does not, and default as 1.
func realmReadSingle(tfa string) string {
	stored := `"type":"ldap","comment":"sentinel-comment","default":1,"digest":"0123456789abcdef",` +
		`"server1":"192.0.2.10","base_dn":"dc=example,dc=com","user_attr":"uid","client-key":"` + realmReadClientKey + `"`
	if tfa != "" {
		stored += `,"tfa":"` + tfa + `"`
	}
	return `{"data":{` + stored + `}}`
}

// realmReadIndex is what the stand-in Proxmox answers to GET /access/domains: tfa is
// the type alone, or absent.
const realmReadIndex = `{"data":[
	{"realm":"realm02","type":"ad","tfa":"oath"},
	{"realm":"pve","type":"pve","comment":"sentinel-builtin","default":1},
	{"realm":"realm01","type":"ldap","comment":"sentinel-comment","tfa":"yubico"},
	{"realm":"pam","type":"pam"}
]}`

// realmReadUnreducedIndex is a realm list whose tfa is the stored string, which is not
// what Proxmox sends and is what a Proxmox that stopped reducing it would: a Yubico
// setting, an oath one, and one with a key Proxmox does not know.
const realmReadUnreducedIndex = `{"data":[
	{"realm":"realm01","type":"ldap","tfa":"` + realmReadYubico + `"},
	{"realm":"realm02","type":"ad","tfa":"type=oath,digits=8,step=30"},
	{"realm":"realm03","type":"ldap","tfa":"type=yubico,key=` + realmReadKey + `,bogus=1"}
]}`

func newAccessRealmReadApp(t *testing.T, replies map[string]string) *fiber.App {
	t.Helper()
	return newAccessReadApp(t, replies, func(h *handlers.AccessHandler) []realRoute {
		return []realRoute{
			{fiber.MethodGet, accessScope + "/domains", h.ListDomains},
			{fiber.MethodGet, accessScope + "/domains/:realm", h.GetDomain},
		}
	})
}

// requireNoRealmSecrets fails if body carries the Yubico API key, the setting's
// property-string form, the client-key, or a digest, under any key. The Yubico API id
// and url are no secret: Proxmox shows them to Sys.Audit, and the realm read does too.
func requireNoRealmSecrets(t *testing.T, body string) {
	t.Helper()
	for _, leaked := range []string{
		realmReadKey, realmReadClientKey, "key=", "id=", "url=", "type=yubico", "client-key", "digest",
	} {
		if strings.Contains(body, leaked) {
			t.Errorf("the body carries %q: %s", leaked, body)
		}
	}
}

// TestAccessRealmDetailSendsNoSecret drives GET .../access/domains/:realm for a realm
// whose stored tfa is each thing it can be, and whose section holds a client-key and the
// file's digest besides. A Viewer's body never holds the Yubico key, the client-key or
// the digest; its tfa is the type, or "" when there is no type to send; tfa_options holds
// the rest of a setting that parses, and the realm's other keys come through.
func TestAccessRealmDetailSendsNoSecret(t *testing.T) {
	yubico := map[string]any{"id": realmReadID, "url": realmReadURL}
	for _, tt := range []struct {
		name string
		tfa  string // as Proxmox stores it; "" for a realm with none
		want string
		opts map[string]any // tfa_options; nil when absent
	}{
		{"yubico with its id, key and url", realmReadYubico, "yubico", yubico},
		{"the same parts in another order", "url=" + realmReadURL + ",key=" + realmReadKey + ",id=" + realmReadID + ",type=yubico", "yubico", yubico},
		{"oath", "type=oath,digits=8,step=30", "oath", map[string]any{"digits": float64(8), "step": float64(30)}},
		{"an id that reads like a type part", "id=type=oath,key=" + realmReadKey + ",type=yubico", "yubico", map[string]any{"id": "type=oath"}},
		{"no two-factor setting", "", "", nil},
		{"a setting with a key Proxmox does not know", "type=yubico,key=" + realmReadKey + ",bogus=1", "yubico", nil},
		{"a setting with no type", "id=" + realmReadID + ",key=" + realmReadKey, "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := newAccessRealmReadApp(t, map[string]string{"/api2/json/access/domains/" + realmReadRealm: realmReadSingle(tt.tfa)})

			status, body := getAccessRead(t, app, accessRoute(accessScope+"/domains")+"/"+realmReadRealm)
			if status != fiber.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}
			requireNoRealmSecrets(t, body)

			var got map[string]any
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("the body is not a JSON object (%s): %v", body, err)
			}
			want := map[string]any{
				"realm": realmReadRealm, "type": "ldap", "comment": "sentinel-comment", "default": true, "tfa": tt.want,
				"server1": "192.0.2.10", "base_dn": "dc=example,dc=com", "user_attr": "uid",
			}
			if tt.opts != nil {
				want["tfa_options"] = tt.opts
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the body is %s, want exactly %v", body, want)
			}
		})
	}
}

// realmReadListed decodes a realm list and indexes its entries by realm.
func realmReadListed(t *testing.T, body string) (map[string]map[string]any, int) {
	t.Helper()
	var list struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("the body is not the {items,total} envelope (%s): %v", body, err)
	}
	if list.Total != len(list.Items) {
		t.Fatalf("total = %d with %d items: %s", list.Total, len(list.Items), body)
	}
	byRealm := map[string]map[string]any{}
	for _, item := range list.Items {
		id, _ := item["realm"].(string)
		byRealm[id] = item
	}
	return byRealm, list.Total
}

// TestAccessRealmListSendsTheTypeOnly drives GET .../access/domains twice: with the
// reply Proxmox gives, its tfa the type alone, which must come through as it is, since
// the SPA shows it; and with one whose tfa is the stored string, which is not what
// Proxmox sends, and must be reduced all the same.
func TestAccessRealmListSendsTheTypeOnly(t *testing.T) {
	for _, tt := range []struct {
		name  string
		reply string
		want  map[string]string // realm -> tfa
	}{
		{"as Proxmox sends it", realmReadIndex, map[string]string{"pam": "", "pve": "", "realm01": "yubico", "realm02": "oath"}},
		{"with the stored string in place of the type", realmReadUnreducedIndex,
			map[string]string{"realm01": "yubico", "realm02": "oath", "realm03": "yubico"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := newAccessRealmReadApp(t, map[string]string{"/api2/json/access/domains": tt.reply})

			status, body := getAccessRead(t, app, accessRoute(accessScope+"/domains"))
			if status != fiber.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}
			requireNoRealmSecrets(t, body)

			byRealm, total := realmReadListed(t, body)
			if total != len(tt.want) {
				t.Fatalf("total = %d, want %d: %s", total, len(tt.want), body)
			}
			for realm, tfa := range tt.want {
				item, ok := byRealm[realm]
				if !ok {
					t.Fatalf("the list has no %s: %s", realm, body)
				}
				requireFields(t, item, map[string]any{"tfa": tfa})
			}
		})
	}
}

// TestAccessRealmListCarriesEveryOtherField keeps what the SPA reads of a realm list as
// it was: the realm, its type and comment, and which is the default, for the reply
// Proxmox gives.
func TestAccessRealmListCarriesEveryOtherField(t *testing.T) {
	app := newAccessRealmReadApp(t, map[string]string{"/api2/json/access/domains": realmReadIndex})

	status, body := getAccessRead(t, app, accessRoute(accessScope+"/domains"))
	if status != fiber.StatusOK {
		t.Fatalf("status = %d (%s), want 200", status, body)
	}
	byRealm, _ := realmReadListed(t, body)

	want := map[string]map[string]any{
		"pam":     {"realm": "pam", "type": "pam", "comment": "", "default": false},
		"pve":     {"realm": "pve", "type": "pve", "comment": "sentinel-builtin", "default": true},
		"realm01": {"realm": "realm01", "type": "ldap", "comment": "sentinel-comment", "default": false},
		"realm02": {"realm": "realm02", "type": "ad", "comment": "", "default": false},
	}
	for realm, w := range want {
		t.Run(realm, func(t *testing.T) {
			got, ok := byRealm[realm]
			if !ok {
				t.Fatalf("the list has no %s: %s", realm, body)
			}
			requireFields(t, got, w)
		})
	}
}

func TestAccessRealmListOfNoRealmsIsAnEmptyList(t *testing.T) {
	requireEmptyList(t, newAccessRealmReadApp, "/api2/json/access/domains", accessRoute(accessScope+"/domains"))
}
