package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/notifications"
)

// oidcConfigMirror is a local copy of the OIDC write body's declaration
// (internal/api/registry_oidc.go), for the reason migrationListMirror gives.
func oidcConfigMirror() apischema.Properties {
	str := apischema.Property{Type: apischema.String, Optional: true}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true, Default: false}
	list := apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	return apischema.Properties{
		"id":   {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Optional: true},
		"name": str, "enabled": flag, "issuer_url": {Type: apischema.String, MinLength: apischema.Ptr(1)},
		"client_id": {Type: apischema.String, MinLength: apischema.Ptr(1)}, "client_secret": str,
		"redirect_uri": str, "scopes": list, "email_claim": str, "display_name_claim": str, "groups_claim": str,
		"group_role_mapping": {Type: apischema.Object, Optional: true}, "default_role_id": str,
		"auto_provision": flag, "allowed_domains": list, "acknowledge_insecure_redirect": flag,
		"allow_private_address": flag, "acknowledge_issuer_change": flag, "relaxed_step_up": flag,
	}
}

// TestOIDCConfigWrites_AskToConfirmAPrivateIssuer: an issuer on a private address is
// refused with the notification channels' 422 and its address until confirmed; the
// confirmation is stored and audited, kept by an edit that leaves the issuer alone and
// asked again for a new one, and the test of an unconfirmed one, stored or not, answers the
// same 422. Loopback and a zoned address are refused confirmed or not. A new issuer while
// accounts are linked to the old one asks to confirm the change, with their count.
func TestOIDCConfigWrites_AskToConfirmAPrivateIssuer(t *testing.T) {
	t.Parallel()
	const redirect = `"redirect_uri":"https://nexara.example.com/api/v1/auth/oidc/callback"`
	body := func(issuer string, confirm bool) string {
		b := `{"issuer_url":"` + issuer + `","client_id":"nexara",` + redirect
		if confirm {
			b += `,"allow_private_address":true`
		}
		return b + "}"
	}
	confirmed := &db.OidcConfig{ID: uuid.New(), IssuerUrl: "https://10.0.0.5/realms/main", AllowPrivateAddress: true,
		RedirectUri: "https://nexara.example.com/api/v1/auth/oidc/callback"}
	// A configuration from before v1.18.0 keeps carrier-grade NAT (000157) while its
	// issuer stays; a write that keeps it is the only one that leaves it set.
	legacy := &db.OidcConfig{ID: uuid.New(), IssuerUrl: "https://100.64.0.9/realms/main", CgnatGrandfathered: true,
		RedirectUri: "https://nexara.example.com/api/v1/auth/oidc/callback"}
	// Port 99999 passes the address rule and cannot be dialled: a 200 says the rule let it through.
	undialled := &db.OidcConfig{ID: uuid.New(), IssuerUrl: "https://10.0.0.5:99999/realms/main", AllowPrivateAddress: true}
	keepsCGNAT := map[string]bool{"update from before v1.18.0, issuer kept": true}
	for _, tc := range []struct {
		name, method, path, body string
		stored                   *db.OidcConfig
		status                   int
		allowStored              bool   // what the configuration holds after a write that answered 2xx
		ip                       string // details.ip of a 422
		linked                   int    // accounts linked under the stored issuer; a 422 asks to confirm the move
	}{
		{"create, not confirmed", http.MethodPost, "/oidc/configs", body("https://10.0.0.5/realms/main", false), nil, 422, false, "10.0.0.5", 0},
		{"create, confirmed", http.MethodPost, "/oidc/configs", body("https://10.0.0.5/realms/main", true), nil, 201, true, "", 0},
		{"create, loopback confirmed", http.MethodPost, "/oidc/configs", body("https://127.0.0.1/realms/main", true), nil, 400, false, "", 0},
		{"create, a zoned private address confirmed", http.MethodPost, "/oidc/configs", body("https://[fd12::1%25eth0]/realms/main", true), nil, 400, false, "", 0},
		{"create, an issuer with a fragment", http.MethodPost, "/oidc/configs", body("https://10.0.0.5/realms/main#", true), nil, 400, false, "", 0},
		{"update, issuer kept", http.MethodPut, "/oidc/configs/" + confirmed.ID.String(), body(confirmed.IssuerUrl, false), confirmed, 200, true, "", 0},
		{"update, a new private issuer", http.MethodPut, "/oidc/configs/" + confirmed.ID.String(), body("https://10.0.0.6/realms/main", false), confirmed, 422, false, "10.0.0.6", 0},
		{"test, not confirmed", http.MethodPost, "/oidc/configs/" + confirmed.ID.String() + "/test", "",
			&db.OidcConfig{ID: confirmed.ID, IssuerUrl: confirmed.IssuerUrl}, 422, false, "10.0.0.5", 0},
		{"probe, a new configuration", http.MethodPost, "/oidc/configs/probe", `{"issuer_url":"https://10.0.0.5/realms/main"}`, nil, 422, false, "10.0.0.5", 0},
		{"probe, a new issuer for a confirmed configuration", http.MethodPost, "/oidc/configs/probe",
			`{"issuer_url":"https://10.0.0.6/realms/main","config_id":"` + confirmed.ID.String() + `"}`, confirmed, 422, false, "10.0.0.6", 0},
		{"probe, confirmed for the test", http.MethodPost, "/oidc/configs/probe",
			`{"issuer_url":"` + undialled.IssuerUrl + `","allow_private_address":true}`, nil, 200, false, "", 0},
		{"probe, the issuer the configuration confirmed", http.MethodPost, "/oidc/configs/probe",
			`{"issuer_url":"` + undialled.IssuerUrl + `","config_id":"` + undialled.ID.String() + `"}`, undialled, 200, false, "", 0},
		{"update, a new issuer with accounts linked to the old", http.MethodPut, "/oidc/configs/" + confirmed.ID.String(),
			body("https://10.0.0.6/realms/main", true), confirmed, 422, false, "", 2},
		{"update, a new issuer with linked accounts, confirmed", http.MethodPut, "/oidc/configs/" + confirmed.ID.String(),
			strings.TrimSuffix(body("https://10.0.0.6/realms/main", true), "}") + `,"acknowledge_issuer_change":true}`, confirmed, 200, true, "", 2},
		{"update from before v1.18.0, issuer kept", http.MethodPut, "/oidc/configs/" + legacy.ID.String(), body(legacy.IssuerUrl, false), legacy, 200, false, "", 0},
		{"update from before v1.18.0, a new CGNAT issuer", http.MethodPut, "/oidc/configs/" + legacy.ID.String(),
			body("https://100.64.0.10/realms/main", false), legacy, 422, false, "100.64.0.10", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newEpochStore()
			for range tc.linked {
				u := epochUser(t, uuid.NewString()+"@example.com", 0)
				u.AuthSource, u.OidcIssuer, u.OidcSubject = "oidc", confirmed.IssuerUrl, uuid.NewString()
				store.users[u.ID] = &u
			}
			if tc.stored != nil {
				cfg := *tc.stored
				store.oidcConfig = &cfg
			}
			a := newEpochApp(t, store, epochOptions{})
			app := fiber.New(fiber.Config{ErrorHandler: authErrorHandler})
			app.Use(func(c fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
			app.Post("/oidc/configs", withRequestParams(t, oidcConfigMirror(), nil, a.oidc.Create))
			app.Put("/oidc/configs/:id", withRequestParams(t, oidcConfigMirror(), []string{"id"}, a.oidc.Update))
			app.Post("/oidc/configs/probe", withRequestParams(t, apischema.Properties{"issuer_url": {Type: apischema.String},
				"config_id": {Type: apischema.String, Optional: true}, "allow_private_address": {Type: apischema.Boolean, Optional: true}}, nil, a.oidc.Probe))
			app.Post("/oidc/configs/:id/test", withRequestParams(t, apischema.Properties{
				"id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}, []string{"id"}, a.oidc.TestConnection))
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)

			if resp.StatusCode != tc.status {
				t.Fatalf("status %d (%s), want %d", resp.StatusCode, raw, tc.status)
			}
			var env struct {
				Error   string         `json:"error"`
				Details map[string]any `json:"details"`
			}
			_ = json.Unmarshal(raw, &env)
			if tc.ip != "" && (env.Error != "private_address_confirm_required" || env.Details["ip"] != tc.ip) {
				t.Errorf("answer %s, want private_address_confirm_required with ip %s", raw, tc.ip)
			}
			if tc.status == 422 && tc.linked > 0 && (env.Error != "oidc_issuer_change_confirm_required" ||
				env.Details["linked_accounts"] != float64(tc.linked)) {
				t.Errorf("answer %s, want oidc_issuer_change_confirm_required with linked_accounts %d", raw, tc.linked)
			}
			wrote := len(store.named("CreateOIDCConfig"))+len(store.named("UpdateOIDCConfig")) > 0
			if want := tc.status < 300 && !strings.HasSuffix(tc.path, "/probe"); wrote != want {
				t.Errorf("the configuration was written: %v, answering %d", wrote, tc.status)
			}
			if wrote && store.oidcConfig.AllowPrivateAddress != tc.allowStored {
				t.Errorf("allow_private_address stored %v, want %v", store.oidcConfig.AllowPrivateAddress, tc.allowStored)
			}
			if wrote && store.oidcConfig.CgnatGrandfathered != keepsCGNAT[tc.name] {
				t.Errorf("cgnat_grandfathered stored %v, want %v", store.oidcConfig.CgnatGrandfathered, keepsCGNAT[tc.name])
			}
			if wrote && tc.allowStored {
				if d := store.auditDetailsWritten(); len(d) != 1 || !strings.Contains(d[0], `"allow_private_address":true`) {
					t.Errorf("audit details %v, want the confirmation recorded", d)
				}
			}
		})
	}
}

// TestOIDCConfigWrites_TheRelaxedStepUpIsTheOperatorsAndAudited: relaxed_step_up is
// stored when sent, audited when it changes, kept by an update that does not name it,
// and returned in the configuration's answer.
func TestOIDCConfigWrites_TheRelaxedStepUpIsTheOperatorsAndAudited(t *testing.T) {
	t.Parallel()
	stored := db.OidcConfig{ID: uuid.New(), IssuerUrl: "https://10.0.0.5/realms/main", AllowPrivateAddress: true,
		RedirectUri: "https://nexara.example.com/api/v1/auth/oidc/callback"}
	store := newEpochStore()
	store.oidcConfig = &stored
	a := newEpochApp(t, store, epochOptions{})
	app := fiber.New(fiber.Config{ErrorHandler: authErrorHandler})
	app.Use(func(c fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Put("/oidc/configs/:id", withRequestParams(t, oidcConfigMirror(), []string{"id"}, a.oidc.Update))
	put := func(extra string) string {
		body := `{"issuer_url":"` + stored.IssuerUrl + `","client_id":"nexara","redirect_uri":"` + stored.RedirectUri + `"` + extra + `}`
		req := httptest.NewRequest(http.MethodPut, "/oidc/configs/"+stored.ID.String(), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		return string(raw)
	}
	put(`,"relaxed_step_up":true`)
	if !store.oidcConfig.RelaxedStepUp {
		t.Fatal("relaxed_step_up was not stored")
	}
	if answer := put(""); !store.oidcConfig.RelaxedStepUp || !strings.Contains(answer, `"relaxed_step_up":true`) {
		t.Errorf("an update that does not name it: stored %v, answer %s; want it kept and returned", store.oidcConfig.RelaxedStepUp, answer)
	}
	if d := store.auditDetailsWritten(); len(d) != 2 || !strings.Contains(d[0], `"relaxed_step_up":true`) || strings.Contains(d[1], "relaxed_step_up") {
		t.Errorf("audit details %v, want the change recorded once", d)
	}
}

// TestJudgeOIDCDiscovery: the test passes only a document a sign-in could use — its
// authorization endpoint by the sign-in's own rule — and says whether the provider says
// it sends auth_time, which decides whether the strict 2FA confirmation can work.
func TestJudgeOIDCDiscovery(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	for _, tc := range []struct {
		name       string
		doc        string
		pass       bool
		advertised *bool
	}{
		{name: "auth_time listed", doc: `{"authorization_endpoint":"https://idp.example.com/auth",` +
			`"claims_supported":["sub","auth_time"]}`, pass: true, advertised: &yes},
		{name: "no claims listed", doc: `{"authorization_endpoint":"https://idp.example.com/auth"}`,
			pass: true, advertised: &no},
		{name: "claims listed without auth_time", doc: `{"authorization_endpoint":"https://idp.example.com/auth",` +
			`"claims_supported":["sub"]}`, pass: true, advertised: &no},
		{name: "an endpoint a sign-in refuses", doc: `{"authorization_endpoint":"javascript:alert(1)//x",` +
			`"claims_supported":["auth_time"]}`},
		{name: "not a document", doc: `<html>`},
		{name: "another issuer than the configured one", doc: `{"issuer":"https://idp.example.com/other",` +
			`"authorization_endpoint":"https://idp.example.com/auth","claims_supported":["auth_time"]}`},
	} {
		if !strings.Contains(tc.doc, `"issuer"`) && strings.HasPrefix(tc.doc, "{") {
			tc.doc = `{"issuer":"https://idp.example.com",` + tc.doc[1:]
		}
		got := judgeOIDCDiscovery([]byte(tc.doc), "https://idp.example.com")
		if got.Success != tc.pass || (got.AuthTimeAdvertised == nil) != (tc.advertised == nil) ||
			tc.advertised != nil && *got.AuthTimeAdvertised != *tc.advertised {
			t.Errorf("%s: %+v, want pass %v, auth_time advertised %v", tc.name, got, tc.pass, tc.advertised)
		}
	}
	// The issuer a document names is quoted back, but not at any length.
	long := judgeOIDCDiscovery([]byte(`{"issuer":"https://idp.example.com/`+strings.Repeat("a", 300)+`"}`), "https://idp.example.com")
	if strings.Contains(long.Message, strings.Repeat("a", 250)) {
		t.Errorf("the refusal quotes the whole issuer: %d bytes", len(long.Message))
	}
}

// The sign-in configuration built from a stored row carries the row's issuer
// allowance, the carrier-grade NAT of one from before v1.18.0 included: it is
// what every contact with the provider dials with (auth.NewOIDCProvider).
func TestBuildOIDCConfig_CarriesTheIssuerAllowance(t *testing.T) {
	t.Parallel()
	got, err := (&OIDCHandler{}).buildOIDCConfig(db.OidcConfig{IssuerUrl: "https://100.64.0.9/realms/main", CgnatGrandfathered: true})
	if want := (notifications.Allowance{CGNAT: true}); err != nil || got.IssuerAllowance != want {
		t.Errorf("issuer allowance %+v, %v; want %+v", got.IssuerAllowance, err, want)
	}
}
