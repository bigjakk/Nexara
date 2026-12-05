package handlers

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

const (
	remoteDigest1 = "1111111111111111111111111111111111111111111111111111111111111111"
	remoteDigest2 = "2222222222222222222222222222222222222222222222222222222222222222"
	// A remote as PBS answers it: no password.
	remoteJSON = `{"name":"remote01","host":"192.0.2.10","port":8007,"auth-id":"alice@pbs","comment":"site"}`
)

func mountPBSRemoteRoutes(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	str := apischema.Property{Type: apischema.String, Optional: true}
	id := apischema.Property{Type: apischema.String}
	settings := apischema.Properties{}
	for _, key := range pbsRemoteText {
		settings[key] = str
	}
	settings["port"] = apischema.Property{Type: apischema.Integer, Optional: true}
	settings["use-node-proxy"] = apischema.Property{Type: apischema.Boolean, Optional: true}
	create := apischema.Properties{"name": id}
	update := apischema.Properties{
		"remote": id, "save_token": str,
		"delete": {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	}
	for k, v := range settings {
		create[k], update[k] = v, v
	}
	h.mount(http.MethodGet, "/remotes/:remote", compiledMirror(t, apischema.Properties{"remote": id}), h.handler.GetPBSRemote)
	h.mount(http.MethodPost, "/remotes", compiledMirror(t, create), h.handler.CreatePBSRemote)
	h.mount(http.MethodPut, "/remotes/:remote", compiledMirror(t, update), h.handler.UpdatePBSRemote)
	h.mount(http.MethodDelete, "/remotes/:remote", compiledMirror(t, apischema.Properties{"remote": id, "save_token": str}), h.handler.DeletePBSRemote)
}

// A read carries no password and a save token in place of PBS's digest; a write
// needs manage:pbs; a stale token is 409 and sends nothing; the password reaches
// PBS and no audit row; a remote a sync job uses is 409 in PBS's words.
func TestPBSRemoteReadWriteDelete(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSRemoteRoutes(t, h)
	h.answer(http.MethodGet, "/config/remote/remote01", pbsData(remoteJSON, remoteDigest1))
	status, body := h.call(t, http.MethodGet, "/remotes/remote01", "")
	if status != http.StatusOK || strings.Contains(body, remoteDigest1) || strings.Contains(body, "password") ||
		!strings.Contains(body, `"save_token":"`) {
		t.Fatalf("read = %d %s, want no password, no raw digest and a save token", status, body)
	}
	token := body[strings.Index(body, `"save_token":"`)+len(`"save_token":"`):]
	token = token[:strings.Index(token, `"`)]

	h.answer(http.MethodPost, "/config/remote", pbsData("null"))
	create := `{"name":"remote02","host":"192.0.2.11","auth-id":"alice@pbs","password":"password-value-01"}`
	h.engine = &stubEngine{role: "viewer"}
	if status, _ := h.call(t, http.MethodPost, "/remotes", create); status != http.StatusForbidden {
		t.Fatalf("create without manage:pbs = %d, want 403", status)
	}
	h.engine = &stubEngine{role: "admin"}
	if status, body := h.call(t, http.MethodPost, "/remotes", create); status != http.StatusOK || strings.Contains(body, "password-value") {
		t.Fatalf("create = %d %s", status, body)
	}
	if got := h.capture.received()[len(h.capture.received())-1].Form; got.Get("name") != "remote02" || got.Get("password") != "password-value-01" {
		t.Errorf("PBS was sent %v, want the name and the password", got)
	}

	update := `{"save_token":"` + token + `","comment":"new","host":"192.0.2.12","password":"password-value-02","delete":["fingerprint"]}`
	h.answer(http.MethodGet, "/admin/sync", pbsData("[]"))
	h.answer(http.MethodGet, "/config/remote/remote01", pbsData(remoteJSON, remoteDigest2))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPut, "/remotes/remote01", update); status != http.StatusConflict {
		t.Fatalf("a stale token = %d %s, want 409", status, body)
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPut {
			t.Fatalf("PBS was sent a write after a stale token: %v", call)
		}
	}
	h.answer(http.MethodGet, "/config/remote/remote01", pbsData(remoteJSON, remoteDigest1))
	h.answer(http.MethodPut, "/config/remote/remote01", pbsData("null"))
	if status, body := h.call(t, http.MethodPut, "/remotes/remote01", update); status != http.StatusOK {
		t.Fatalf("update = %d %s", status, body)
	}
	calls := h.capture.received()
	want := url.Values{"comment": {"new"}, "host": {"192.0.2.12"}, "password": {"password-value-02"}, "delete": {"fingerprint"}, "digest": {remoteDigest1}}
	if got := calls[len(calls)-1].Form; !reflect.DeepEqual(got, want) {
		t.Errorf("PBS was sent %v, want %v (no save token)", got, want)
	}
	for _, a := range h.dbtx.auditInserts(t) {
		if strings.Contains(string(a.Details), "password-value") || strings.Contains(string(a.Details), `"password"`) {
			t.Errorf("audit details %s carry the password", a.Details)
		}
	}

	h.answer(http.MethodDelete, "/config/remote/remote01", pbsRefusal(http.StatusBadRequest,
		"parameter verification failed - 'name': remote 'remote01' is used by sync job 's-0000000a-0001' (datastore 'datastore01')"))
	status, body = h.call(t, http.MethodDelete, "/remotes/remote01", "")
	if status != http.StatusConflict || !strings.Contains(body, "is used by sync job") {
		t.Errorf("delete of a remote in use = %d %s, want 409 with PBS's sentence", status, body)
	}
}

// A stored password never follows a changed address: host, port, fingerprint or
// node proxy set or cleared without a new password is refused, audited and not
// sent; a key both sent and deleted is refused too.
func TestPBSRemoteRedirectNeedsThePassword(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, body string
		jobs       string // PBS's live sync jobs; when set the caller holds manage:pbs alone
		want       int
	}{
		{"host changed", `{"host":"192.0.2.12"}`, "", http.StatusBadRequest},
		{"port cleared", `{"delete":["port"]}`, "", http.StatusBadRequest},
		{"fingerprint set", `{"fingerprint":"AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"}`, "", http.StatusBadRequest},
		{"node proxy cleared", `{"delete":["use-node-proxy"]}`, "", http.StatusBadRequest},
		{"sent and deleted", `{"password":"p","comment":"x","delete":["comment"]}`, "", http.StatusBadRequest},
		{"a password without a save token", `{"host":"192.0.2.12","password":"password-value-03"}`, "", http.StatusBadRequest},
		{"a comment needs none", `{"comment":"x"}`, "", http.StatusOK},
		{"auth-id changed, a job removes vanished, no delete:backup", `{"auth-id":"bob@pbs"}`, "[" + syncJobVanishing + "]", http.StatusForbidden},
		{"auth-id changed, no job does", `{"auth-id":"bob@pbs"}`, "[" + syncJobAfter + "]", http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			mountPBSRemoteRoutes(t, h)
			h.answer(http.MethodPut, "/config/remote/remote01", pbsData("null"))
			if tt.jobs != "" {
				h.engine = newGrantEngine("manage:pbs")
				h.answer(http.MethodGet, "/admin/sync", pbsData(tt.jobs))
			}
			status, body := h.call(t, http.MethodPut, "/remotes/remote01", tt.body)
			if status != tt.want {
				t.Fatalf("%s = %d %s, want %d", tt.name, status, body, tt.want)
			}
			if tt.want == http.StatusBadRequest {
				for _, call := range h.capture.received() {
					if call.Method == http.MethodPut {
						t.Errorf("PBS was sent %v after a refusal", call)
					}
				}
			}
		})
	}
	h := newPBSHarness(t)
	mountPBSRemoteRoutes(t, h)
	if status, _ := h.call(t, http.MethodPut, "/remotes/remote01", `{"host":"192.0.2.12"}`); status != http.StatusBadRequest {
		t.Fatalf("status %d", status)
	}
	if audits := h.dbtx.auditInserts(t); len(audits) != 1 || audits[0].Action != "pbs_credential_redirect_refused" {
		t.Errorf("audit rows %+v, want one pbs_credential_redirect_refused", audits)
	}
}
