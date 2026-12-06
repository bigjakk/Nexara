package proxmox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// A realm's two-factor setting is a property string that holds the Yubico API id,
// key and url, and Proxmox's single-realm read returns it whole. RealmTFAType
// reduces it to the type, and both realm reads do that before they return, so the
// raw string never leaves the client; the single read keeps the id and url apart
// from it, and never the key. These tests pin the reducer, that choke point, and
// the set of fields the realm types decode.

// The values a stored tfa holds, the key the one nothing that leaves the client may
// carry: findable in a body whatever they sit under, and none of them real.
const (
	realmProbeID  = "PROBE-YUBICO-ID-NOT-A-REAL-VALUE"
	realmProbeKey = "PROBE-YUBICO-KEY-NOT-A-REAL-VALUE"
	realmProbeURL = "https://example.com/wsapi/2.0/verify"

	// A key of domains.cfg that AccessDomain does not decode, an OIDC realm's client-key.
	realmProbeClientKey = "PROBE-REALM-CLIENT-KEY-NOT-A-REAL-VALUE"

	// A Yubico setting as Proxmox stores it.
	realmYubico = "type=yubico,id=" + realmProbeID + ",key=" + realmProbeKey + ",url=" + realmProbeURL
)

// TestRealmTFAType: the bare types are what Proxmox's realm list sends. The stored
// forms and the decoys are what its read returns, each run through pve-common's own
// parse_property_string over the real $tfa_format. The rest cannot come from Proxmox
// and are here for what must never leave: a value that is not a type.
func TestRealmTFAType(t *testing.T) {
	for _, tc := range []struct{ name, tfa, want string }{
		{"yubico, as the realm list sends it", "yubico", "yubico"},
		{"oath, as the realm list sends it", "oath", "oath"},

		{"yubico with its id, key and url", realmYubico, "yubico"},
		{"the same parts with type last", "url=" + realmProbeURL + ",key=" + realmProbeKey + ",id=" + realmProbeID + ",type=yubico", "yubico"},
		{"the same parts with type between them", "id=" + realmProbeID + ",type=yubico,key=" + realmProbeKey, "yubico"},
		{"yubico alone", "type=yubico", "yubico"},
		{"oath alone", "type=oath", "oath"},
		{"oath with digits and step", "type=oath,digits=8,step=30", "oath"},

		// Values that hold type= without starting a part with it.
		{"an id that reads like a type part, before the type", "id=type=oath,type=yubico", "yubico"},
		{"an id that reads like a type part, after the type", "type=yubico,id=type=oath", "yubico"},
		{"a key that reads like a type part", "key=type=yubico,type=oath", "oath"},
		{"a url that holds type=", "url=https://example.com/wsapi?a=1&type=oath,type=yubico", "yubico"},
		{"probes in the id, key and url", "id=" + realmProbeID + ",key=" + realmProbeKey + ",type=oath,url=" + realmProbeURL, "oath"},

		{"nothing", "", ""},
		{"only commas and blanks", " , ,\t", ""},
		{"no type", "id=" + realmProbeID + ",key=" + realmProbeKey + ",url=" + realmProbeURL, ""},
		{"a bare type with options", "yubico,id=" + realmProbeID + ",key=" + realmProbeKey, ""},
		{"a type Proxmox does not have", "type=totp,key=" + realmProbeKey, ""},
		{"a type in the wrong case", "type=YUBICO,key=" + realmProbeKey, ""},
		{"a type with a trailing space", "type=yubico ", ""},
		{"a type with a suffix", "type=yubicoX,key=" + realmProbeKey, ""},
		{"an empty type", "type=", ""},
		{"a known type as a value, not a type part", "key=yubico", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := RealmTFAType(tc.tfa)
			if got != tc.want {
				t.Errorf("RealmTFAType(%q) = %q, want %q", tc.tfa, got, tc.want)
			}
			requireRealmTFAOnlyAType(t, tc.tfa, got)
			if again := RealmTFAType(got); again != got {
				t.Errorf("RealmTFAType is not idempotent: %q gave %q, and that gave %q", tc.tfa, got, again)
			}
		})
	}
}

// requireRealmTFAOnlyAType fails unless got is "", "yubico" or "oath", and a type
// only when tfa is that type or has a type= part that says so. The values are
// spelled out here, not read from realmTFATypes, so the set the reducer draws from
// cannot be widened without failing this.
func requireRealmTFAOnlyAType(t *testing.T, tfa, got string) {
	t.Helper()
	switch got {
	case "":
		return
	case "yubico", "oath":
	default:
		t.Errorf("RealmTFAType(%q) = %q, which is not a two-factor type", tfa, got)
		return
	}
	if tfa != got && !strings.Contains(","+tfa, ",type="+got) {
		t.Errorf("RealmTFAType(%q) = %q, which nothing in the string says", tfa, got)
	}
	for _, leaked := range []string{"PROBE", "key=", "id=", "url=", "example.com"} {
		if strings.Contains(got, leaked) {
			t.Errorf("RealmTFAType(%q) = %q, which carries %q", tfa, got, leaked)
		}
	}
}

// TestRealmTFATypeAnswersOnlyATypeOrNothing runs every string of up to three
// parts from a set that holds each kind of part there is, the Yubico probes among
// them, and requires the answer to be a type the string says, or "". The table
// above shows what particular strings give; this is the property for all. Three
// parts put the type part in every position beside every decoy: the reducer's only
// branches are a bare type and the first part that starts with type=.
func TestRealmTFATypeAnswersOnlyATypeOrNothing(t *testing.T) {
	parts := []string{
		"type=yubico", "type=oath", "type=totp", "type=",
		"id=" + realmProbeID, "key=" + realmProbeKey, "url=" + realmProbeURL, "key=",
		"digits=8", "step=30", "yubico", "oath", "bogus=1", " ", "=", "id=type=oath", "key=type=yubico",
	}
	const maxParts = 3
	walked, want := 0, 0
	for n, total := 1, 1; n <= maxParts; n++ {
		total *= len(parts)
		want += total
	}
	var walk func(prefix []string)
	walk = func(prefix []string) {
		if len(prefix) > 0 {
			tfa := strings.Join(prefix, ",")
			requireRealmTFAOnlyAType(t, tfa, RealmTFAType(tfa))
			walked++
		}
		if len(prefix) == maxParts {
			return
		}
		for _, part := range parts {
			walk(append(prefix[:len(prefix):len(prefix)], part))
		}
	}
	walk(nil)
	if walked != want { // a walk that stopped early would prove less than the test says
		t.Fatalf("walked %d strings, want %d", walked, want)
	}
}

// requireNoRealmSecrets fails if v, marshalled, carries the Yubico API key, the
// property string it came in, the client-key the stand-in Proxmox holds, or a
// digest. The Yubico API id and url are no secret: Proxmox shows them to
// Sys.Audit (API2/Domains.pm read), and so does the realm read.
func requireNoRealmSecrets(t *testing.T, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, leaked := range []string{
		realmProbeKey, realmProbeClientKey, "key=", "id=", "url=", "type=yubico", "digest",
	} {
		if strings.Contains(string(raw), leaked) {
			t.Errorf("the client returned %q: %s", leaked, raw)
		}
	}
}

// TestGetAccessDomainReducesTFA drives the single-realm read against a stand-in
// Proxmox that answers as its read does, the realm's section as stored. What the
// client returns holds the type and no more, and the fields it does decode come
// through. This is the choke point: it does not depend on a handler shaping the
// result afterwards.
func TestGetAccessDomainReducesTFA(t *testing.T) {
	for _, tc := range []struct{ name, tfa, want string }{
		{"yubico with its id, key and url", realmYubico, "yubico"},
		{"oath", "type=oath,digits=8,step=30", "oath"},
		{"an id that reads like a type part", "id=type=oath,key=" + realmProbeKey + ",type=yubico", "yubico"},
		{"no two-factor setting", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := map[string]any{
				"type": "ldap", "comment": "sentinel-comment", "default": 1, "digest": "0123456789abcdef",
				"server1": "192.0.2.10", "client-key": realmProbeClientKey,
			}
			if tc.tfa != "" {
				section["tfa"] = tc.tfa
			}
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/access/domains/realm01": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, section) },
			})
			t.Cleanup(srv.Close)

			got, err := newTestClient(t, srv.URL).GetAccessDomain(context.Background(), "realm01")
			if err != nil {
				t.Fatalf("GetAccessDomain: %v", err)
			}
			if got.TFA != tc.want {
				t.Errorf("TFA = %q, want %q", got.TFA, tc.want)
			}
			if got.Realm != "realm01" || got.Type != "ldap" || got.Comment != "sentinel-comment" || !got.Default {
				t.Errorf("the other fields are %+v, want realm01, ldap, sentinel-comment and default", *got)
			}
			requireNoRealmSecrets(t, got)
		})
	}
}

// TestGetAccessDomainsReducesTFA drives the realm list twice over: as Proxmox
// answers it, each tfa the type alone, which must come through as it is; and with a
// stored string in one entry, which is not what Proxmox sends and must be reduced
// all the same.
func TestGetAccessDomainsReducesTFA(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/access/domains": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []map[string]any{
				{"realm": "realm02", "type": "ad", "tfa": "oath"},
				{"realm": "pve", "type": "pve", "comment": "sentinel-builtin", "default": 1},
				{"realm": "realm01", "type": "ldap", "tfa": realmYubico, "client-key": realmProbeClientKey},
				{"realm": "pam", "type": "pam", "tfa": "yubico"},
			})
		},
	})
	t.Cleanup(srv.Close)

	got, err := newTestClient(t, srv.URL).GetAccessDomains(context.Background())
	if err != nil {
		t.Fatalf("GetAccessDomains: %v", err)
	}
	want := []struct{ realm, tfa string }{{"pam", "yubico"}, {"pve", ""}, {"realm01", "yubico"}, {"realm02", "oath"}}
	if len(got) != len(want) {
		t.Fatalf("got %d realms, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Realm != w.realm || got[i].TFA != w.tfa {
			t.Errorf("realm %d is %q with tfa %q, want %q with %q", i, got[i].Realm, got[i].TFA, w.realm, w.tfa)
		}
	}
	if got[1].Comment != "sentinel-builtin" || !got[1].Default {
		t.Errorf("the other fields of pve are %+v, want its comment and default", got[1])
	}
	requireNoRealmSecrets(t, got)
}

// TestAccessDomainFieldSet pins the fields the realm types decode. Nothing else keeps
// a field added to one from reaching every Viewer: Proxmox's single-realm read
// returns the realm's section as stored, so a field that can hold a secret is sent
// the moment it is decoded, whatever its name.
func TestAccessDomainFieldSet(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		typ  reflect.Type
		want []string
	}{
		{reflect.TypeOf(AccessDomain{}), []string{"comment", "default", "realm", "tfa", "type"}},
		{reflect.TypeOf(AccessDomainDetail{}), []string{
			"acr-values", "audiences", "autocreate", "base_dn", "bind_dn", "capath", "case-sensitive", "cert",
			"certkey", "client-id", "comment", "default", "domain", "filter", "group_classes", "group_dn",
			"group_filter", "group_name_attr", "groups-autocreate", "groups-claim", "groups-overwrite",
			"issuer-url", "mode", "port", "prompt", "query-userinfo", "realm", "scopes", "secure", "server1",
			"server2", "sslversion", "sync-defaults-options", "sync_attributes", "tfa", "tfa_options", "type",
			"user_attr", "user_classes", "username-claim", "verify",
		}},
		{reflect.TypeOf(RealmTFAOptions{}), []string{"digits", "id", "step", "url"}},
	} {
		var got []string
		for i := range tc.typ.NumField() {
			field := tc.typ.Field(i)
			if !field.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			switch name {
			case "-":
				continue
			case "":
				name = field.Name
			}
			got = append(got, name)
		}
		sort.Strings(got)

		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s decodes %v, and this pins %v.\n"+
				"Proxmox's GET /access/domains/{realm} returns a realm's section as stored, and domains.cfg holds "+
				"secrets: an OIDC realm's client-key, and the Yubico API key inside a tfa. A field added here reaches "+
				"every Viewer with view:access unless it is classified first. Decide whether it can hold a secret; if "+
				"it can, leave it out or reduce it in GetAccessDomain and GetAccessDomains and in the handlers' "+
				"accessDomainForRead and accessDomainsForRead. Then update this list.", tc.typ.Name(), got, tc.want)
		}
	}
}

// TestGetAccessDomainDetail reads a realm of each type as Proxmox answers a holder of
// Realm.Allocate (API2/Domains.pm read): the section as stored, its secrets and the
// file's digest included. The keys of the realm's type come through, the tfa's
// options but its key, and none of the secrets.
func TestGetAccessDomainDetail(t *testing.T) {
	t.Parallel()
	eight, sixty := 8, 60
	for _, tc := range []struct {
		name    string
		section map[string]any
		check   func(*AccessDomainDetail) bool
	}{
		{"an OpenID Connect realm with its client key", map[string]any{
			"type": "openid", "issuer-url": "https://sso.example.com/realms/realm01", "client-id": "client01",
			"client-key": realmProbeClientKey, "autocreate": 1, "username-claim": "username", "query-userinfo": 0,
		}, func(d *AccessDomainDetail) bool {
			return d.IssuerURL == "https://sso.example.com/realms/realm01" && d.ClientID == "client01" &&
				d.UsernameClaim == "username" && d.Autocreate != nil && bool(*d.Autocreate) &&
				d.QueryUserinfo != nil && !bool(*d.QueryUserinfo) && d.TFAOptions == nil
		}},
		{"an LDAP realm with a Yubico setting", map[string]any{
			"type": "ldap", "server1": "192.0.2.10", "port": 636, "mode": "ldaps", "base_dn": "dc=example,dc=com",
			"bind_dn": "cn=bind01,dc=example,dc=com", "user_attr": "uid", "sync-defaults-options": "scope=users",
			"tfa": "type=yubico,id=yubico01,key=" + realmProbeKey + ",url=https://example.com/verify",
		}, func(d *AccessDomainDetail) bool {
			return d.Server1 == "192.0.2.10" && d.Port != nil && *d.Port == 636 && d.Mode == "ldaps" &&
				d.BindDN == "cn=bind01,dc=example,dc=com" && d.SyncDefaultsOptions == "scope=users" && d.TFA == "yubico" &&
				reflect.DeepEqual(d.TFAOptions, &RealmTFAOptions{ID: "yubico01", URL: "https://example.com/verify"})
		}},
		{"an Active Directory realm with TOTP", map[string]any{
			"type": "ad", "domain": "example.com", "server1": "192.0.2.11", "case-sensitive": 0,
			"tfa": "type=oath,digits=8,step=60",
		}, func(d *AccessDomainDetail) bool {
			return d.Domain == "example.com" && d.CaseSensitive != nil && !bool(*d.CaseSensitive) && d.TFA == "oath" &&
				reflect.DeepEqual(d.TFAOptions, &RealmTFAOptions{Digits: &eight, Step: &sixty})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.section["digest"] = "0123456789abcdef0123456789abcdef01234567"
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/access/domains/realm01": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, tc.section) },
			})
			t.Cleanup(srv.Close)

			got, err := newTestClient(t, srv.URL).GetAccessDomain(context.Background(), "realm01")
			if err != nil {
				t.Fatalf("GetAccessDomain: %v", err)
			}
			if !tc.check(got) {
				raw, _ := json.Marshal(got)
				t.Errorf("the realm read is %s", raw)
			}
			requireNoRealmSecrets(t, got)
		})
	}
}

// TestRealmTFAOptions: a tfa that pve-common's parse_property_string refuses gives no
// options, as Proxmox's read drops it; one it takes gives every part but the key.
func TestRealmTFAOptions(t *testing.T) {
	t.Parallel()
	six, seven, thirty := 6, 7, 30
	for _, tc := range []struct {
		name, tfa string
		want      *RealmTFAOptions
	}{
		{"TOTP digits and step", "type=oath,digits=6,step=30", &RealmTFAOptions{Digits: &six, Step: &thirty}},
		{"a Yubico id and url, not its key", "url=https://example.com/v,key=" + realmProbeKey + ",type=yubico,id=yubico01",
			&RealmTFAOptions{ID: "yubico01", URL: "https://example.com/v"}},
		{"a blank part is skipped", "type=oath, ,digits=7", &RealmTFAOptions{Digits: &seven}},
		{"a type and nothing else", "type=oath", nil},
		{"no type", "id=yubico01,key=" + realmProbeKey, nil},
		{"a type Proxmox does not have", "type=totp,digits=6", nil},
		{"a key Proxmox does not have", "type=yubico,id=yubico01,bogus=1", nil},
		{"a key given twice", "type=yubico,id=yubico01,id=yubico02", nil},
		{"a key with no value", "type=yubico,id=yubico01,key=", nil},
		{"a part with no key", "type=oath,7", nil},
		{"digits out of range", "type=oath,digits=9", nil},
		{"a step under 10", "type=oath,step=5", nil},
		{"a step that is no integer", "type=oath,step=30s", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := realmTFAOptions(tc.tfa); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("realmTFAOptions(%q) = %+v, want %+v", tc.tfa, got, tc.want)
			}
		})
	}
}

// TestRealmWriteVerbs: the realm write verbs send Proxmox's own keys, refuse a key both
// set and deleted before anything leaves, and GetAccessDomainForEdit keeps the two
// secrets of the section apart from what it decodes.
func TestRealmWriteVerbs(t *testing.T) {
	t.Parallel()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.PostForm.Encode())
		_, _ = w.Write([]byte(`{"data":{"type":"openid","issuer-url":"https://192.0.2.50","client-key":"k","digest":"d",` +
			`"tfa":"type=yubico,id=1,key=yk,url=https://192.0.2.60"}}`))
	}))
	t.Cleanup(srv.Close)
	c := newTestClient(t, srv.URL)
	edit, err := c.GetAccessDomainForEdit(context.Background(), "realm01")
	if err != nil || !edit.ClientKeySet || edit.TFAKey != "yk" || edit.Digest != "d" || edit.Detail.TFA != "yubico" {
		t.Fatalf("GetAccessDomainForEdit = %+v, %v", edit, err)
	}
	if out, _ := json.Marshal(edit); strings.Contains(string(out), "yk") {
		t.Errorf("the Yubico key is serialized: %s", out)
	}
	if err := c.UpdateAccessDomain(context.Background(), "realm01", url.Values{"comment": {"x"}, "delete": {"comment"}}); err == nil {
		t.Error("a key both set and deleted was sent")
	}
	if err := c.UpdateAccessDomain(context.Background(), "realm01", url.Values{"comment": {"x"}, "digest": {"d"}}); err != nil {
		t.Fatal(err)
	}
	if got := seen[len(seen)-1]; got != "PUT /api2/json/access/domains/realm01 comment=x&digest=d" {
		t.Errorf("update sent %q", got)
	}
}
