package handlers

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

const (
	acmeDigest1 = "1111111111111111111111111111111111111111111111111111111111111111"
	acmeDigest2 = "2222222222222222222222222222222222222222222222222222222222222222"
	// A DNS plugin as PBS answers it: data is decoded, in the clear.
	acmePluginJSON = `{"plugin":"dns01","type":"dns","api":"cf","validation-delay":30,` +
		`"data":"CF_Token=token-value-01\nCF_Account_ID=account-value-01"}`
)

func mountPBSACMERoutes(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	str := apischema.Property{Type: apischema.String, Optional: true}
	name := apischema.Property{Type: apischema.String}
	h.mount(http.MethodGet, "/acme/plugins", nil, h.handler.ListPBSACMEPlugins)
	h.mount(http.MethodPost, "/acme/plugins", compiledMirror(t, apischema.Properties{
		"plugin_id": name, "type": name, "api": str, "data": str,
		"disable": {Type: apischema.Boolean, Optional: true}, "validation-delay": {Type: apischema.Integer, Optional: true},
	}), h.handler.CreatePBSACMEPlugin)
	h.mount(http.MethodPut, "/acme/plugins/:plugin_id", compiledMirror(t, apischema.Properties{
		"plugin_id": name, "api": str, "data": str, "save_token": str,
		"disable":          {Type: apischema.Boolean, Optional: true},
		"validation-delay": {Type: apischema.Integer, Optional: true},
		"delete":           {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	}), h.handler.UpdatePBSACMEPlugin)
	h.mount(http.MethodPost, "/acme/accounts", compiledMirror(t, apischema.Properties{
		"name": str, "contact": name, "directory": str, "tos_url": str, "eab_kid": str, "eab_hmac_key": str,
	}), h.handler.RegisterPBSACMEAccount)
	h.mount(http.MethodGet, "/node/acme-config", nil, h.handler.GetPBSNodeACMEConfig)
	cfg := apischema.Properties{
		"save_token": str,
		"delete":     {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	}
	for _, key := range pbsACMEConfigKeys {
		cfg[key] = str
	}
	h.mount(http.MethodPut, "/node/acme-config", compiledMirror(t, cfg), h.handler.UpdatePBSNodeACMEConfig)
}

// A plugin read names the credentials it holds and never carries their values;
// its save token is what the write checks in place of PBS's digest, so a plugin
// file that changed since the read is 409 and sends PBS nothing. A change sends
// the whole data as base64, the properties to clear as repeated delete keys and
// PBS's fresh digest; the audit row names the fields and not the data.
func TestPBSACMEPluginReadAndWrite(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSACMERoutes(t, h)
	h.answer(http.MethodGet, "/acme/plugins", pbsData("["+acmePluginJSON+"]", acmeDigest1))

	status, body := h.call(t, http.MethodGet, "/acme/plugins", "")
	if status != http.StatusOK || strings.Contains(body, "token-value-01") || strings.Contains(body, "account-value-01") ||
		strings.Contains(body, acmeDigest1) {
		t.Fatalf("read = %d %s, want no credential values and no raw digest", status, body)
	}
	var read struct {
		Items []pbsACMEPluginView `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &read); err != nil || len(read.Items) != 1 ||
		strings.Join(read.Items[0].DataKeys, ",") != "CF_Account_ID,CF_Token" || read.Items[0].SaveToken == "" {
		t.Fatalf("read = %s (%v), want the key names and a save token", body, err)
	}
	token := read.Items[0].SaveToken
	update := `{"save_token":"` + token + `","data":"CF_Token=token-value-02","delete":["validation-delay"],"disable":true}`

	// The plugin file changed since the read.
	h.answer(http.MethodGet, "/acme/plugins/dns01", pbsData(acmePluginJSON, acmeDigest2))
	if status, body := h.call(t, http.MethodPut, "/acme/plugins/dns01", update); status != http.StatusConflict {
		t.Fatalf("a stale token = %d %s, want 409", status, body)
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPut {
			t.Fatalf("PBS was sent a write after a stale token: %v", call)
		}
	}

	// Unchanged since the read: a later answer replaces the earlier one.
	h.answer(http.MethodGet, "/acme/plugins/dns01", pbsData(acmePluginJSON, acmeDigest1))
	h.answer(http.MethodPut, "/acme/plugins/dns01", pbsData("null"))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPut, "/acme/plugins/dns01", update); status != http.StatusOK {
		t.Fatalf("update = %d %s", status, body)
	}
	calls := h.capture.received()
	form := calls[len(calls)-1].Form
	if form.Get("digest") != acmeDigest1 || form.Get("disable") != "true" ||
		strings.Join(form["delete"], ",") != "validation-delay" || form.Has("save_token") {
		t.Errorf("PBS was sent %v, want PBS's fresh digest, disable and delete, and no save token", form)
	}
	if decoded, err := base64.StdEncoding.DecodeString(form.Get("data")); err != nil || string(decoded) != "CF_Token=token-value-02" {
		t.Errorf("data = %q (%v), want the caller's whole data as base64", form.Get("data"), err)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "pbs_acme_plugin_updated" ||
		strings.Contains(string(audits[0].Details), "token-value-02") ||
		strings.Contains(string(audits[0].Details), form.Get("data")) ||
		strings.Contains(string(audits[0].Details), `"data"`) {
		t.Errorf("audit rows = %+v, want one plugin update that names no data", audits)
	}
}

// Moving a plugin's DNS API without entering its data again would send the stored
// credentials to another provider: refused and audited, and PBS is sent nothing.
// With data the write goes through, pinned to the digest the check read.
func TestPBSACMEPluginProviderChangeNeedsData(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSACMERoutes(t, h)
	h.answer(http.MethodGet, "/acme/plugins/dns01", pbsData(acmePluginJSON, acmeDigest1))
	h.answer(http.MethodPut, "/acme/plugins/dns01", pbsData("null"))
	for _, body := range []string{`{"api":"other"}`, `{"validation-delay":60,"delete":["validation-delay"]}`, `{"disable":true,"delete":["disable"]}`} {
		if status, out := h.call(t, http.MethodPut, "/acme/plugins/dns01", body); status != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", body, status, out)
		}
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPut {
			t.Fatalf("PBS was sent a write after a refused move: %v", call)
		}
	}
	if a := h.dbtx.auditInserts(t); len(a) != 1 || a[0].Action != "pbs_credential_redirect_refused" ||
		strings.Contains(string(a[0].Details), "other") {
		t.Fatalf("audit rows = %+v, want one refusal naming no value", a)
	}
	if status, out := h.call(t, http.MethodPut, "/acme/plugins/dns01", `{"api":"other","data":"K=v"}`); status != http.StatusOK {
		t.Fatalf("with data = %d %s, want 200", status, out)
	}
	calls := h.capture.received()
	if got := calls[len(calls)-1].Form.Get("digest"); got != acmeDigest1 {
		t.Errorf("digest = %q, want the read's %q", got, acmeDigest1)
	}
}

// Registering an account is a task; the External Account Binding key goes to
// PBS and into no audit row and no error text, and PBS's refusal of one half of
// the pair is answered before it is asked.
func TestRegisterPBSACMEAccount(t *testing.T) {
	t.Parallel()
	const hmac = "eab-hmac-secret-value-01"
	h := newPBSHarness(t)
	mountPBSACMERoutes(t, h)
	h.answer(http.MethodPost, "/config/acme/account", pbsData(`"`+pbsUPIDSample+`"`))

	status, body := h.call(t, http.MethodPost, "/acme/accounts",
		`{"name":"acct01","contact":"alice@example.com","eab_kid":"kid01","eab_hmac_key":"`+hmac+`"}`)
	if status != http.StatusOK || !strings.Contains(body, pbsUPIDSample) {
		t.Fatalf("register = %d %s, want the task's UPID", status, body)
	}
	calls := h.capture.received()
	if form := calls[len(calls)-1].Form; form.Get("eab_hmac_key") != hmac || form.Get("eab_kid") != "kid01" ||
		form.Get("name") != "acct01" || form.Get("contact") != "alice@example.com" {
		t.Errorf("PBS was sent %v, want the registration as given", form)
	}
	if n := len(h.dbtx.queried("InsertPBSTaskHistory")); n != 1 {
		t.Errorf("the task was recorded %d times, want once", n)
	}
	for _, audit := range h.dbtx.auditInserts(t) {
		if strings.Contains(string(audit.Details), hmac) {
			t.Errorf("audit details %s carry the EAB key", audit.Details)
		}
	}

	if status, _ := h.call(t, http.MethodPost, "/acme/accounts", `{"contact":"alice@example.com","eab_kid":"kid01"}`); status != http.StatusBadRequest {
		t.Errorf("a kid without its key = %d, want 400", status)
	}

	// PBS echoing the key in a refusal is not passed on.
	h.answer(http.MethodPost, "/config/acme/account", pbsRefusal(http.StatusBadRequest, "bad eab_hmac_key "+hmac))
	if status, body := h.call(t, http.MethodPost, "/acme/accounts",
		`{"contact":"alice@example.com","eab_kid":"kid01","eab_hmac_key":"`+hmac+`"}`); status < 400 || strings.Contains(body, hmac) {
		t.Errorf("a refusal = %d %s, want an error without the key", status, body)
	}
}

// The node's ACME settings come without the rest of node.cfg (its http-proxy
// can carry a password); a write forwards the five domain slots with node.cfg's
// fresh digest, and one that sets and deletes the same key is refused.
func TestPBSNodeACMEConfig(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSACMERoutes(t, h)
	h.answer(http.MethodGet, "/nodes/localhost/config", pbsData(`{"acme":"account=acct01",`+
		`"acmedomain0":"domain=pbs01.example.com,plugin=dns01","http-proxy":"http://proxyuser:proxy-pass-01@192.0.2.9:3128"}`, acmeDigest1))
	h.answer(http.MethodPut, "/nodes/localhost/config", pbsData("null"))

	status, body := h.call(t, http.MethodGet, "/node/acme-config", "")
	var got pbsNodeACMEConfigView
	if err := json.Unmarshal([]byte(body), &got); status != http.StatusOK || err != nil ||
		got.ACMEDomain0 != "domain=pbs01.example.com,plugin=dns01" || got.ACME != "account=acct01" || got.SaveToken == "" ||
		strings.Contains(body, "proxy-pass-01") {
		t.Fatalf("read = %d %s (%v), want the ACME keys and a token, and no proxy", status, body, err)
	}

	put := `{"save_token":"` + got.SaveToken + `","acmedomain4":"domain=b.example.com","delete":["acmedomain1"]}`
	if status, body := h.call(t, http.MethodPut, "/node/acme-config", put); status != http.StatusOK {
		t.Fatalf("update = %d %s", status, body)
	}
	calls := h.capture.received()
	if form := calls[len(calls)-1].Form; form.Get("acmedomain4") != "domain=b.example.com" ||
		strings.Join(form["delete"], ",") != "acmedomain1" || form.Get("digest") != acmeDigest1 {
		t.Errorf("PBS was sent %v, want acmedomain4, delete acmedomain1 and node.cfg's digest", form)
	}
	if status, _ := h.call(t, http.MethodPut, "/node/acme-config", `{"acmedomain2":"domain=c.example.com","delete":["acmedomain2"]}`); status != http.StatusBadRequest {
		t.Errorf("set and delete of one key = %d, want 400", status)
	}
}
