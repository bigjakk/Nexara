package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// nodeConfigSample is node.cfg as PBS answers it, the notes and the proxy's
// credentials included.
const nodeConfigSample = `{"email-from":"pbs@example.com","http-proxy":"http://alice:hunter2@192.0.2.9:3128",` +
	`"description":"root password is hunter3","location":"latitude=1,longitude=2","task-log-max-days":30,` +
	`"acme":"account=default"}`

func pbsNodeOptionsMirror(t *testing.T) apischema.Properties {
	t.Helper()
	props := apischema.Properties{
		"task-log-max-days": {Type: apischema.Integer, Optional: true},
		"delete":            {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
		"save_token":        {Type: apischema.String, Optional: true},
	}
	for _, key := range pbsNodeTextOptions {
		props[key] = apischema.Property{Type: apischema.String, Optional: true}
	}
	return compiledMirror(t, props)
}

func newPBSSystemHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/node/options", nil, h.handler.GetPBSNodeOptions)
	h.mount(http.MethodGet, "/node/notes", nil, h.handler.GetPBSNodeNotes)
	h.mount(http.MethodPut, "/node/options", pbsNodeOptionsMirror(t), h.handler.UpdatePBSNodeOptions)
	h.answer(http.MethodGet, "/nodes/localhost/config", pbsData(nodeConfigSample, strings.Repeat("ab", 32)))
	h.answer(http.MethodPut, "/nodes/localhost/config", pbsData("null"))
	return h
}

// A reader without manage:pbs gets the proxy's credentials masked and no
// notes; the notes route needs manage:pbs; neither answer holds the raw digest.
func TestPBSNodeOptionsReads(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, path string
		perms      []string
		status     int
		want       []string // substrings the body holds
		not        []string // and must not
	}{
		{"viewer options", "/node/options", []string{"view:pbs"}, 200,
			[]string{`"email-from":"pbs@example.com"`, "save_token", "(set)@192.0.2.9"}, []string{"alice", "hunter2", "hunter3", "description", "acme", strings.Repeat("ab", 32)}},
		{"manager options", "/node/options", []string{"view:pbs", "manage:pbs"}, 200,
			[]string{"hunter2"}, []string{"hunter3"}},
		{"viewer notes", "/node/notes", []string{"view:pbs"}, 403, nil, nil},
		{"manager notes", "/node/notes", []string{"manage:pbs"}, 200,
			[]string{"hunter3", "save_token"}, []string{"hunter2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSSystemHarness(t)
			h.engine = newGrantEngine(tt.perms...)
			status, body := h.call(t, http.MethodGet, tt.path, "")
			if status != tt.status {
				t.Fatalf("status %d: %s", status, body)
			}
			for _, s := range tt.want {
				if !strings.Contains(body, s) {
					t.Errorf("body lacks %q: %s", s, body)
				}
			}
			for _, s := range tt.not {
				if strings.Contains(body, s) {
					t.Errorf("body holds %q: %s", s, body)
				}
			}
		})
	}
}

// A change sends only what was named, an emptied option as delete and the
// fresh raw digest in place of the token; a stale token is 409 and sends
// nothing; the audit row names keys, never values.
func TestPBSNodeOptionsWrite(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("ab", 32)
	for _, tt := range []struct {
		name   string
		body   string
		status int
		form   map[string][]string // nil: PBS is not written
	}{
		{"set, clear and delete", `{"email-from":"","http-proxy":"http://bob:s3cret@192.0.2.9","task-log-max-days":7,` +
			`"delete":["location"],"save_token":"FRESH"}`, 200,
			map[string][]string{"http-proxy": {"http://bob:s3cret@192.0.2.9"}, "task-log-max-days": {"7"},
				"delete": {"email-from", "location"}, "digest": {digest}}},
		{"a stale token", `{"email-from":"a@example.com","save_token":"v1.AAAA"}`, 409, nil},
		{"nothing named", `{}`, 400, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSSystemHarness(t)
			fresh, err := pbsConfigToken(pbsUPIDEncKey, h.pbsID, pbsCfgNode, digest)
			if err != nil {
				t.Fatal(err)
			}
			status, body := h.call(t, http.MethodPut, "/node/options", strings.ReplaceAll(tt.body, "FRESH", fresh))
			if status != tt.status {
				t.Fatalf("status %d: %s", status, body)
			}
			var put *pbsCall
			for _, call := range h.capture.received() {
				if call.Method == http.MethodPut {
					put = &call
				}
			}
			if (put != nil) != (tt.form != nil) {
				t.Fatalf("PUT sent = %v, want %v", put != nil, tt.form != nil)
			}
			if put == nil {
				return
			}
			if len(put.Form) != len(tt.form) {
				t.Errorf("form = %v, want %v", put.Form, tt.form)
			}
			for k, v := range tt.form {
				if strings.Join(put.Form[k], ",") != strings.Join(v, ",") {
					t.Errorf("form[%s] = %v, want %v", k, put.Form[k], v)
				}
			}
			raw, _ := json.Marshal(h.dbtx.auditInserts(t))
			for _, leak := range []string{"s3cret", "bob", digest, "192.0.2.9"} {
				if strings.Contains(string(raw), leak) {
					t.Errorf("the audit row holds %q: %s", leak, raw)
				}
			}
			if !strings.Contains(string(raw), "pbs_node_options_updated") {
				t.Errorf("no pbs_node_options_updated audit row: %s", raw)
			}
		})
	}
}

func pbsDNSMirror(t *testing.T) apischema.Properties {
	t.Helper()
	props := apischema.Properties{
		"delete": {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
		"digest": {Type: apischema.String, Optional: true},
	}
	for _, key := range []string{"search", "dns1", "dns2", "dns3", "timezone"} {
		props[key] = apischema.Property{Type: apischema.String, Optional: true}
	}
	return compiledMirror(t, props)
}

// DNS sends only the keys named, an emptied resolver as delete and the digest
// the read answered; the time zone is read without the newline timedatectl
// ends it with and written as the one key.
func TestPBSDNSAndTime(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("cd", 32)
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/node/dns", nil, h.handler.GetPBSDNS)
	h.mount(http.MethodPut, "/node/dns", pbsDNSMirror(t), h.handler.UpdatePBSDNS)
	h.mount(http.MethodGet, "/node/time", nil, h.handler.GetPBSTime)
	h.mount(http.MethodPut, "/node/time", pbsDNSMirror(t), h.handler.SetPBSTimezone)
	h.answer(http.MethodGet, "/nodes/localhost/dns", pbsData(`{"search":"example.com","dns1":"192.0.2.53","digest":"`+digest+`"}`))
	h.answer(http.MethodGet, "/nodes/localhost/time", pbsData(`{"timezone":"Etc/UTC\n","time":1,"localtime":2}`))
	h.answer(http.MethodPut, "", pbsData("null"))

	if status, body := h.call(t, http.MethodGet, "/node/dns", ""); status != 200 ||
		!jsonEqual(body, `{"config":{"search":"example.com","dns1":"192.0.2.53"},"digest":"`+digest+`"}`) {
		t.Errorf("dns read = %d %s", status, body)
	}
	if status, body := h.call(t, http.MethodGet, "/node/time", ""); status != 200 ||
		!jsonEqual(body, `{"timezone":"Etc/UTC","time":1,"localtime":2}`) {
		t.Errorf("time read = %d %s", status, body)
	}

	if status, body := h.call(t, http.MethodPut, "/node/dns",
		`{"dns1":"","dns2":"192.0.2.54","digest":"`+digest+`"}`); status != 200 {
		t.Fatalf("dns write = %d %s", status, body)
	}
	if status, body := h.call(t, http.MethodPut, "/node/time", `{"timezone":"Europe/London"}`); status != 200 {
		t.Fatalf("time write = %d %s", status, body)
	}
	var forms []map[string][]string
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPut {
			forms = append(forms, call.Form)
		}
	}
	want := []map[string][]string{
		{"delete": {"dns1"}, "dns2": {"192.0.2.54"}, "digest": {digest}},
		{"timezone": {"Europe/London"}},
	}
	if !reflect.DeepEqual(forms, want) {
		t.Errorf("PUT forms = %v, want %v", forms, want)
	}
}

// WebAuthn is PBS's object as it answers it, {} when PBS answers null, and a
// read only: no PUT is mounted.
func TestPBSWebAuthnRead(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, data, want string }{
		{"configured", `{"rp":"example.com","origin":"https://pbs.example.com:8007","id":"example.com","allow-subdomains":true}`,
			`{"rp":"example.com","origin":"https://pbs.example.com:8007","id":"example.com","allow-subdomains":true}`},
		{"not configured", `null`, `{}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.mount(http.MethodGet, "/webauthn", nil, h.handler.GetPBSWebAuthn)
			h.answer(http.MethodGet, "/config/access/tfa/webauthn", pbsData(tt.data))
			if status, body := h.call(t, http.MethodGet, "/webauthn", ""); status != 200 || !jsonEqual(body, tt.want) {
				t.Errorf("webauthn read = %d %s", status, body)
			}
		})
	}
}
