package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// pbsAccessMirror mirrors an access route's parameters (registry_pbs_access.go),
// for the reason pbsTaskUPIDMirror gives: kind names the route's shape.
func pbsAccessMirror(kind string) apischema.Properties {
	text := apischema.Property{Type: apischema.String, Optional: true}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	force := apischema.Property{Type: apischema.Boolean, Optional: true, Source: apischema.SourceQuery}
	props := apischema.Properties{}
	switch kind {
	case "list":
		props["include_tokens"] = flag
	case "user":
		props["userid"] = apischema.Property{Type: apischema.String}
	case "unlock":
		props["userid"] = apischema.Property{Type: apischema.String}
	case "removal":
		props["userid"] = apischema.Property{Type: apischema.String}
		props["digest"], props["force"] = text, force
	case "create", "change":
		for _, key := range []string{"comment", "email", "firstname", "lastname"} {
			props[key] = text
		}
		props["enable"], props["expire"] = flag, apischema.Property{Type: apischema.Integer, Optional: true}
		if kind == "create" {
			props["userid"], props["password"] = apischema.Property{Type: apischema.String}, text
			break
		}
		props["userid"] = apischema.Property{Type: apischema.String}
		props["delete"] = apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
		props["digest"], props["force"] = text, force
	}
	return props
}

// newPBSAccessHarness is newPBSHarness with the user routes mounted.
func newPBSAccessHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/access/users", pbsAccessMirror("list"), h.handler.ListPBSUsers)
	h.mount(http.MethodGet, "/access/users/:userid", pbsAccessMirror("user"), h.handler.GetPBSUser)
	h.mount(http.MethodGet, "/access/domains", nil, h.handler.ListPBSRealms)
	h.mount(http.MethodPost, "/access/users", pbsAccessMirror("create"), h.handler.CreatePBSUser)
	h.mount(http.MethodPut, "/access/users/:userid", pbsAccessMirror("change"), h.handler.UpdatePBSUser)
	h.mount(http.MethodPut, "/access/users/:userid/unlock-tfa", pbsAccessMirror("unlock"), h.handler.UnlockPBSUserTFA)
	h.mount(http.MethodDelete, "/access/users/:userid", pbsAccessMirror("removal"), h.handler.DeletePBSUser)
	return h
}

// A user's list, create, change, unlock and removal reach PBS in its own names,
// sending only what was named; the password reaches PBS and no audit row; the
// user Nexara's token belongs to is refused without force, and a user whose
// password PBS refused after saving it is audited as created without one.
func TestPBSUsersReachPBS(t *testing.T) {
	t.Parallel()
	const secret = "pw-sentinel-0001"
	digest := strings.Repeat("0f", 32)
	for _, tt := range []struct {
		name, method, path, body string
		pbs                      []pbsJobRoute
		grants                   []string // the caller's permissions; none is every one
		status                   int
		answer                   string
		calls                    []pbsCall
		action                   string
		details                  map[string]any
	}{
		{
			name: "list with tokens", method: http.MethodGet, path: "/access/users?include_tokens=true",
			pbs: []pbsJobRoute{{http.MethodGet, "/access/users", []pbsAnswer{pbsData(
				`[{"userid":"alice@pbs","enable":true,"tokens":[{"tokenid":"alice@pbs!token01"}]}]`, digest)}}},
			status: http.StatusOK,
			answer: `{"items":[{"userid":"alice@pbs","enable":true,"tokens":[{"tokenid":"alice@pbs!token01"}]}],"total":1}`,
			calls:  []pbsCall{{Method: http.MethodGet, Target: "/api2/json/access/users?include_tokens=1"}},
		},
		{
			name: "create", method: http.MethodPost, path: "/access/users",
			body: `{"userid":"alice@pbs","password":"` + secret + `","comment":"c1","email":"alice@example.com",` +
				`"firstname":"Al","enable":false,"expire":1893456000}`,
			pbs:    []pbsJobRoute{{http.MethodPost, "/access/users", []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK, answer: `{"status":"created","userid":"alice@pbs"}`,
			calls: []pbsCall{{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"},
				{Method: http.MethodPost, Target: "/api2/json/access/users", Form: url.Values{
					"userid": {"alice@pbs"}, "password": {secret}, "comment": {"c1"}, "email": {"alice@example.com"},
					"firstname": {"Al"}, "enable": {"false"}, "expire": {"1893456000"}}}},
			action: "pbs_user_created",
			details: map[string]any{"resource_name": "alice@pbs", "userid": "alice@pbs", "password_set": true,
				"fields": []any{"comment", "email", "enable", "expire", "firstname"}},
		},
		{
			// PBS saves the user, then sets the password: the user exists, the password does not.
			name: "create whose password PBS refused", method: http.MethodPost, path: "/access/users",
			body: `{"userid":"alice@pbs","password":"` + secret + `"}`,
			pbs: []pbsJobRoute{
				{http.MethodPost, "/access/users", []pbsAnswer{pbsRefusal(http.StatusBadRequest, "password too weak")}},
				{http.MethodGet, "/access/users/alice@pbs", []pbsAnswer{pbsRefusal(http.StatusNotFound, "no such user"),
					pbsData(`{"userid":"alice@pbs"}`, digest)}}},
			status: http.StatusBadGateway,
			calls: []pbsCall{{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"},
				{Method: http.MethodPost, Target: "/api2/json/access/users", Form: url.Values{
					"userid": {"alice@pbs"}, "password": {secret}}},
				{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"}},
			action:  "pbs_user_created",
			details: map[string]any{"resource_name": "alice@pbs", "userid": "alice@pbs", "password_set": false, "fields": []any{}},
		},
		{
			// PBS refuses an existing user's create; that is no "User added".
			name: "create of a user that already exists", method: http.MethodPost, path: "/access/users",
			body: `{"userid":"alice@pbs","password":"` + secret + `"}`,
			pbs: []pbsJobRoute{
				{http.MethodPost, "/access/users", []pbsAnswer{pbsRefusal(http.StatusBadRequest, "user 'alice@pbs' already exists.")}},
				{http.MethodGet, "/access/users/alice@pbs", []pbsAnswer{pbsData(`{"userid":"alice@pbs"}`, digest)}}},
			status: http.StatusBadGateway,
			calls: []pbsCall{{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"},
				{Method: http.MethodPost, Target: "/api2/json/access/users", Form: url.Values{
					"userid": {"alice@pbs"}, "password": {secret}}}},
		},
		{
			name: "change clears and sends the digest", method: http.MethodPut, path: "/access/users/alice%40pbs",
			body:   `{"comment":"c2","delete":["email"],"digest":"` + digest + `"}`,
			pbs:    []pbsJobRoute{{http.MethodPut, "/access/users/alice@pbs", []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodPut, Target: "/api2/json/access/users/alice@pbs",
				Form: url.Values{"comment": {"c2"}, "delete": {"email"}, "digest": {digest}}}},
			action:  "pbs_user_updated",
			details: map[string]any{"resource_name": "alice@pbs", "userid": "alice@pbs", "fields": []any{"comment", "email"}},
		},
		{
			name: "disabling the user of Nexara's token needs force", method: http.MethodPut,
			path: "/access/users/nexara%40pbs", body: `{"enable":false}`, status: http.StatusConflict,
		},
		{
			name: "unlock", method: http.MethodPut, path: "/access/users/alice%40pbs/unlock-tfa",
			pbs:    []pbsJobRoute{{http.MethodPut, "/unlock-tfa", []pbsAnswer{pbsData("true")}}},
			status: http.StatusOK, answer: `{"status":"unlocked","was_locked":true}`,
			calls:   []pbsCall{{Method: http.MethodPut, Target: "/api2/json/access/users/alice@pbs/unlock-tfa"}},
			action:  "pbs_user_tfa_unlocked",
			details: map[string]any{"resource_name": "alice@pbs", "userid": "alice@pbs", "was_locked": true},
		},
		{
			name: "removal of the user of Nexara's token needs force", method: http.MethodDelete,
			path: "/access/users/nexara%40pbs", status: http.StatusConflict,
		},
		{
			name: "forced removal reaches PBS", method: http.MethodDelete,
			path:   "/access/users/nexara%40pbs?force=true&digest=" + digest,
			pbs:    []pbsJobRoute{{http.MethodDelete, "/access/users/nexara@pbs", []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodDelete,
				Target: "/api2/json/access/users/nexara@pbs?digest=" + digest}},
			action:  "pbs_user_deleted",
			details: map[string]any{"resource_name": "nexara@pbs", "userid": "nexara@pbs"},
		},
		{
			// manage:pbs alone is not enough: the second gate is manage:access.
			name: "a write without manage:access", method: http.MethodPost, path: "/access/users",
			body: `{"userid":"alice@pbs"}`, grants: []string{"manage:pbs"}, status: http.StatusForbidden,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSAccessHarness(t)
			if tt.grants != nil {
				h.engine = newGrantEngine(tt.grants...)
			}
			for _, r := range tt.pbs {
				h.answer(r.method, r.suffix, r.answers...)
			}
			status, body := h.call(t, tt.method, tt.path, tt.body)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			if tt.answer != "" && !jsonEqual(body, tt.answer) {
				t.Errorf("answered %s, want %s", body, tt.answer)
			}
			calls := h.capture.received()
			for i := range calls {
				if len(calls[i].Form) == 0 {
					calls[i].Form = nil
				}
			}
			// The version read of a route that checks the server is not a user call.
			calls = filterPBSCalls(calls, "/api2/json/version")
			if !reflect.DeepEqual(calls, tt.calls) {
				t.Errorf("PBS saw %+v\nwant %+v", calls, tt.calls)
			}
			audits := h.dbtx.auditInserts(t)
			if tt.action == "" {
				if len(audits) != 0 {
					t.Errorf("a refused or read-only call recorded %+v", audits)
				}
				return
			}
			var details map[string]any
			if len(audits) != 1 || audits[0].Action != tt.action || audits[0].ResourceID != h.pbsID.String() ||
				json.Unmarshal(audits[0].Details, &details) != nil || !reflect.DeepEqual(details, tt.details) {
				t.Errorf("audit rows %+v, want one %s with %v", audits, tt.action, tt.details)
			}
			if raw, _ := json.Marshal(audits); strings.Contains(string(raw), secret) {
				t.Errorf("the password reached an audit row: %s", raw)
			}
		})
	}
}

// filterPBSCalls drops the calls to target.
func filterPBSCalls(calls []pbsCall, target string) []pbsCall {
	var out []pbsCall
	for _, c := range calls {
		if c.Target != target {
			out = append(out, c)
		}
	}
	return out
}
