package handlers

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	recoverer "github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// newLDAPTestApp mounts the LDAP routes with a nil queries handle.
//
// This asserts the 422 CONTRACT — the status and the error code the admin page
// keys on. A fall-through panics on the nil handle, which the recover middleware
// turns into a 500 that fails the assertion rather than the test binary.
// TestRequireLDAPTransportAck covers the stopping half directly, by asserting
// the gate returns a non-nil error.
func newLDAPTestApp(t *testing.T) *fiber.App {
	t.Helper()

	handler := NewLDAPHandler(nil, testEncryptionKey, nil, nil)

	app := fiber.New(fiber.Config{
		ErrorHandler: testErrorHandler,
	})
	app.Use(recoverer.New())
	app.Use(func(c fiber.Ctx) error {
		if role := c.Get("X-Test-Role"); role != "" {
			c.Locals("role", role)
			c.Locals("user_id", uuid.New())
		}
		return c.Next()
	})
	installStubEngineMiddleware(app)

	app.Post("/ldap/configs", withRequestParams(t, ldapCreateMirror(t), nil, handler.Create))

	return app
}

// ldapCreateMirror is a local copy of the parts of POST /api/v1/ldap/configs'
// declaration (internal/api/registry_ldap.go) that Create reads.
//
// A mirror for the reason migrationListMirror gives — package api imports this
// package, not the other way round — and with the same caveat: what it has to
// get right is that every key the handler reads IS declared, and that the three
// transport booleans carry Default false. That last part is load-bearing here
// rather than incidental: an omitted start_tls meaning FALSE is the accident
// the gate under test exists to catch, so a mirror that made them tristate
// would quietly stop testing it.
func ldapCreateMirror(t *testing.T) apischema.Properties {
	t.Helper()
	return apischema.Properties{
		"name":                     {Type: apischema.String, Optional: true},
		"enabled":                  {Type: apischema.Boolean, Optional: true, Default: false},
		"server_url":               {Type: apischema.String, MinLength: apischema.Ptr(1)},
		"start_tls":                {Type: apischema.Boolean, Optional: true, Default: false},
		"skip_tls_verify":          {Type: apischema.Boolean, Optional: true, Default: false},
		"bind_dn":                  {Type: apischema.String, Optional: true},
		"bind_password":            {Type: apischema.String, Optional: true},
		"search_base_dn":           {Type: apischema.String, MinLength: apischema.Ptr(1)},
		"user_filter":              {Type: apischema.String, Optional: true},
		"username_attribute":       {Type: apischema.String, Optional: true},
		"email_attribute":          {Type: apischema.String, Optional: true},
		"display_name_attribute":   {Type: apischema.String, Optional: true},
		"group_search_base_dn":     {Type: apischema.String, Optional: true},
		"group_filter":             {Type: apischema.String, Optional: true},
		"group_attribute":          {Type: apischema.String, Optional: true},
		"group_role_mapping":       {Type: apischema.Object, Optional: true},
		"default_role_id":          {Type: apischema.String, Optional: true},
		"sync_interval_minutes":    {Type: apischema.Integer, Optional: true, Default: 60},
		"acknowledge_insecure_tls": {Type: apischema.Boolean, Optional: true, Default: false},
	}
}

func doLDAPRequest(t *testing.T, app *fiber.App, method, path, role, body string) (int, string) {
	t.Helper()

	req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func ldapCreateBody(serverURL string, startTLS, skipVerify bool) string {
	return `{"name":"Directory","enabled":true,"server_url":"` + serverURL + `",` +
		`"start_tls":` + boolJSON(startTLS) + `,"skip_tls_verify":` + boolJSON(skipVerify) + `,` +
		`"bind_dn":"cn=svc,dc=corp","bind_password":"hunter2","search_base_dn":"dc=corp",` +
		`"sync_interval_minutes":60}`
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// The handler must refuse an insecure transport with the structured 422 the
// admin page turns into a confirm prompt — and must do it WITHOUT reaching the
// database. See newLDAPTestApp for how the second half is enforced.
func TestLDAPCreate_InsecureTransportRequiresConfirmation(t *testing.T) {
	tests := []struct {
		name       string
		serverURL  string
		startTLS   bool
		skipVerify bool
		wantKind   string
	}{
		{
			name:      "cleartext ldap with no StartTLS",
			serverURL: "ldap://dc.example.com",
			wantKind:  "cleartext",
		},
		{
			name:       "ldaps but certificate never verified",
			serverURL:  "ldaps://dc.example.com",
			skipVerify: true,
			wantKind:   "unverified",
		},
		{
			name:       "StartTLS but certificate never verified",
			serverURL:  "ldap://dc.example.com",
			startTLS:   true,
			skipVerify: true,
			wantKind:   "unverified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := newLDAPTestApp(t)
			status, body := doLDAPRequest(t, app, http.MethodPost, "/ldap/configs", "admin",
				ldapCreateBody(tt.serverURL, tt.startTLS, tt.skipVerify))

			if status != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 — body: %s", status, body)
			}
			if !strings.Contains(body, "insecure_ldap_transport_confirm_required") {
				t.Errorf("response %s does not carry the confirm-required error code", body)
			}
			if !strings.Contains(body, tt.wantKind) {
				t.Errorf("response %s does not name the transport kind %q", body, tt.wantKind)
			}
		})
	}
}

// requireLDAPTransportAck returns an ERROR VALUE rather than writing the
// response itself, and the distinction is the whole fix: a version that wrote
// a 422 and returned nil left its callers' `if err != nil` false, so the
// handler ran on and saved the config the gate had just "refused".
//
// Nothing about the response body proves that — the status is 422 either way.
// Only the return value does, so it is asserted directly.
func TestRequireLDAPTransportAck(t *testing.T) {
	tests := []struct {
		name              string
		wasProtected      bool
		nowProtected      bool
		wasSkippingVerify bool
		nowSkippingVerify bool
		acknowledged      bool
		wantKind          string // empty means the request must be allowed through
	}{
		{
			name:         "no downgrade, no error",
			wasProtected: true, nowProtected: true,
		},
		{
			name:         "encryption lost",
			wasProtected: true, nowProtected: false,
			wantKind: "cleartext",
		},
		{
			name:         "verification lost",
			wasProtected: true, nowProtected: true,
			nowSkippingVerify: true,
			wantKind:          "unverified",
		},
		{
			// Losing encryption outranks losing verification: a cleartext
			// connection has no certificate to talk about, and the operator
			// needs the stronger of the two warnings.
			name:         "both lost reports cleartext",
			wasProtected: true, nowProtected: false,
			nowSkippingVerify: true,
			wantKind:          "cleartext",
		},
		{
			name:         "acknowledged downgrade is allowed through",
			wasProtected: true, nowProtected: false,
			acknowledged: true,
		},
		{
			name:         "acknowledged verification loss is allowed through",
			wasProtected: true, nowProtected: true,
			nowSkippingVerify: true,
			acknowledged:      true,
		},
		{
			name:         "already insecure, unchanged, not re-prompted",
			wasProtected: false, nowProtected: false,
			wasSkippingVerify: true, nowSkippingVerify: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := requireLDAPTransportAck(
				tt.wasProtected, tt.nowProtected,
				tt.wasSkippingVerify, tt.nowSkippingVerify,
				tt.acknowledged)

			if tt.wantKind == "" {
				if err != nil {
					t.Fatalf("got %v, want nil (request should pass the gate)", err)
				}
				return
			}
			if err == nil {
				t.Fatal("got nil, want a confirm-required error — the handler would have saved the config")
			}

			var confirmErr *confirmRequiredError
			if !errors.As(err, &confirmErr) {
				t.Fatalf("error %v is not a *confirmRequiredError, so renderConfirmRequired "+
					"would pass it through as a plain 500 instead of the confirm prompt", err)
			}
			if confirmErr.Code != confirmInsecureLDAPTransport {
				t.Errorf("Code = %q, want %q", confirmErr.Code, confirmInsecureLDAPTransport)
			}
			if got := confirmErr.Fields["transport_kind"]; got != tt.wantKind {
				t.Errorf("transport_kind = %v, want %q", got, tt.wantKind)
			}
		})
	}
}

// TestLDAPCreate_AFilterThatDoesNotCompileIsRefusedNamingIt: Create (and Update, through the same
// validateLDAPFilters) refuses a filter go-ldap cannot compile with a 400 that names the field.
func TestLDAPCreate_AFilterThatDoesNotCompileIsRefusedNamingIt(t *testing.T) {
	app := newLDAPTestApp(t)
	body := strings.Replace(ldapCreateBody("ldaps://dc.example.com", false, false), `"sync_interval_minutes"`,
		`"user_filter":"(|(uid={{username}})(mail={{username}})x","sync_interval_minutes"`, 1)
	status, raw := doLDAPRequest(t, app, http.MethodPost, "/ldap/configs", "admin", body)
	if status != http.StatusBadRequest || !strings.Contains(raw, "user_filter") {
		t.Errorf("status %d, body %s; want 400 naming user_filter", status, raw)
	}
}

// TestLDAPProbe: a test of unsaved settings uses what was sent, and sends the stored bind password
// only where a save would let it go: to the address it was saved for, over no weaker a connection
// unless that is confirmed, and never for a configuration the request does not name. What is left
// out gets a save's defaults.
func TestLDAPProbe(t *testing.T) {
	t.Parallel()
	stored, err := crypto.Encrypt("stored-secret", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	const saved, moved = "ldaps://dc.example.com:636", "ldaps://dc.example.com:3269"
	id := uuid.New()
	for _, tc := range []struct {
		name, body string
		status     int
		want       string // in the answer
		password   string // what reached the directory, when anything did
		audited    int    // redirect refusals
	}{
		{"the stored password goes to the address it was saved for", `"config_id":"` + id.String() + `","server_url":"` + saved + `"`, 200, `"success":true`, "stored-secret", 0},
		{"a typed password goes to a new address", `"config_id":"` + id.String() + `","server_url":"` + moved + `","bind_password":"typed"`, 200, `"success":true`, "typed", 0},
		{"the stored password never does", `"config_id":"` + id.String() + `","server_url":"` + moved + `"`, 400, "re-entering the bind password", "", 1},
		{"a weaker connection is confirmed first", `"config_id":"` + id.String() + `","server_url":"` + saved + `","skip_tls_verify":true`, 422, confirmInsecureLDAPTransport, "", 0},
		{"and tried once it is", `"config_id":"` + id.String() + `","server_url":"` + saved + `","skip_tls_verify":true,"acknowledge_insecure_tls":true`, 200, `"success":true`, "stored-secret", 0},
		{"a new directory borrows no stored password", `"server_url":"` + saved + `"`, 200, `"success":true`, "", 0},
		{"a filter that does not compile", `"server_url":"` + saved + `","user_filter":"(uid={{username}}"`, 400, "user_filter", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newEpochStore()
			store.ldapConfig = &db.LdapConfig{ID: id, ServerUrl: saved, BindPasswordEncrypted: stored}
			a := newEpochApp(t, store, epochOptions{})
			var dialled *auth.LDAPConfig
			h := &LDAPHandler{queries: a.users.queries, encryptionKey: testEncryptionKey, directory: func(cfg auth.LDAPConfig) ldapDirectory {
				dialled = &cfg
				return fakeDirectory{}
			}}
			mirror := ldapCreateMirror(t)
			mirror["search_base_dn"] = apischema.Property{Type: apischema.String, Optional: true}
			mirror["config_id"] = apischema.Property{Type: apischema.String, Optional: true, Format: "uuid"}
			mirror["test_username"] = apischema.Property{Type: apischema.String, Optional: true}
			app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
			app.Use(func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				return c.Next()
			})
			app.Post("/ldap/configs/probe", withRequestParams(t, mirror, nil, h.Probe))

			status, body := doLDAPRequest(t, app, http.MethodPost, "/ldap/configs/probe", "", "{"+tc.body+"}")
			if status != tc.status || !strings.Contains(body, tc.want) {
				t.Errorf("answered %d %s, want %d with %q", status, body, tc.status, tc.want)
			}
			if (dialled != nil) != (tc.status == 200) || dialled != nil && (dialled.BindPassword != tc.password || dialled.UsernameAttribute != "uid" || dialled.UserFilter == "") {
				t.Errorf("the directory was asked with %+v, want password %q, the default search and only after a 200", dialled, tc.password)
			}
			if rows, _ := auditOf(a, "ldap_credential_redirect_refused"); len(rows) != tc.audited {
				t.Errorf("%d redirect refusals audited, want %d", len(rows), tc.audited)
			}
			if rows, _ := auditOf(a, "ldap_config_tested"); (len(rows) == 1) != (tc.password == "stored-secret") {
				t.Errorf("%d tests audited, want one exactly when the stored password was used", len(rows))
			}
		})
	}
}
