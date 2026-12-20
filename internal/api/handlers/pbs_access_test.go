package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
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
	case "acl-list":
		props["path"], props["exact"] = text, flag
	case "acl-change":
		props["path"], props["role"], props["auth-id"] = apischema.Property{Type: apischema.String},
			apischema.Property{Type: apischema.String}, apischema.Property{Type: apischema.String}
		props["propagate"], props["delete"], props["digest"], props["force"] = flag, flag, text, force
	case "permissions":
		props["auth_id"], props["path"] = text, text
	case "tfa", "tfa-change":
		props["userid"], props["entry_id"] = apischema.Property{Type: apischema.String}, apischema.Property{Type: apischema.String}
		if kind == "tfa-change" {
			props["description"], props["enable"] = text, flag
		}
	case "removal":
		props["userid"] = apischema.Property{Type: apischema.String}
		props["digest"], props["force"] = text, force
	case "token-read", "token-removal", "token-create", "token-change":
		props["userid"], props["token_name"] = apischema.Property{Type: apischema.String}, apischema.Property{Type: apischema.String}
		if kind == "token-removal" || kind == "token-change" {
			props["digest"], props["force"] = text, force
		}
		if kind == "token-create" || kind == "token-change" {
			props["comment"], props["enable"], props["digest"] = text, flag, text
			props["expire"] = apischema.Property{Type: apischema.Integer, Optional: true}
		}
		if kind == "token-change" {
			props["regenerate"] = flag
			props["delete"] = apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
		}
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
	h.mount(http.MethodGet, "/access/users/:userid/token", pbsAccessMirror("user"), h.handler.ListPBSTokens)
	h.mount(http.MethodGet, "/access/users/:userid/token/:token_name", pbsAccessMirror("token-read"), h.handler.GetPBSToken)
	h.mount(http.MethodPost, "/access/users/:userid/token/:token_name", pbsAccessMirror("token-create"), h.handler.CreatePBSToken)
	h.mount(http.MethodPut, "/access/users/:userid/token/:token_name", pbsAccessMirror("token-change"), h.handler.UpdatePBSToken)
	h.mount(http.MethodDelete, "/access/users/:userid/token/:token_name", pbsAccessMirror("token-removal"), h.handler.DeletePBSToken)
	h.mount(http.MethodPost, "/rotate-token", nil, h.handler.RotatePBSToken)
	h.mount(http.MethodGet, "/access/acl", pbsAccessMirror("acl-list"), h.handler.ListPBSACL)
	h.mount(http.MethodGet, "/access/roles", nil, h.handler.ListPBSRoles)
	h.mount(http.MethodGet, "/access/tfa", nil, h.handler.ListPBSTFA)
	h.mount(http.MethodGet, "/access/permissions", pbsAccessMirror("permissions"), h.handler.GetPBSAccessPermissions)
	h.mount(http.MethodPut, "/access/acl", pbsAccessMirror("acl-change"), h.handler.UpdatePBSACL)
	h.mount(http.MethodPut, "/access/tfa/:userid/:entry_id", pbsAccessMirror("tfa-change"), h.handler.UpdatePBSTFAEntry)
	h.mount(http.MethodDelete, "/access/tfa/:userid/:entry_id", pbsAccessMirror("tfa"), h.handler.DeletePBSTFAEntry)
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
		says                     string // a sentence the answer holds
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
			status: http.StatusBadRequest,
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
			status: http.StatusBadRequest,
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
			name: "unlock of a user with no second factor: nothing was locked", method: http.MethodPut, path: "/access/users/alice%40pbs/unlock-tfa",
			pbs: []pbsJobRoute{{http.MethodPut, "/unlock-tfa", []pbsAnswer{pbsRefusal(http.StatusBadRequest, "no such user")}},
				{http.MethodGet, "/access/users/alice@pbs", []pbsAnswer{pbsData(`{"userid":"alice@pbs"}`, digest)}}},
			status: http.StatusOK, answer: `{"status":"unlocked","was_locked":false}`,
			calls: []pbsCall{{Method: http.MethodPut, Target: "/api2/json/access/users/alice@pbs/unlock-tfa"},
				{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"}},
			action:  "pbs_user_tfa_unlocked",
			details: map[string]any{"resource_name": "alice@pbs", "userid": "alice@pbs", "was_locked": false},
		},
		{
			name: "unlock of a user PBS does not have", method: http.MethodPut, path: "/access/users/alice%40pbs/unlock-tfa",
			pbs: []pbsJobRoute{{http.MethodPut, "/unlock-tfa", []pbsAnswer{pbsRefusal(http.StatusBadRequest, "no such user")}},
				{http.MethodGet, "/access/users/alice@pbs", []pbsAnswer{pbsRefusal(http.StatusBadRequest, "no such user 'alice@pbs'")}}},
			status: http.StatusNotFound,
			calls: []pbsCall{{Method: http.MethodPut, Target: "/api2/json/access/users/alice@pbs/unlock-tfa"},
				{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"}},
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
			name: "token create answers the secret once", method: http.MethodPost,
			path: "/access/users/alice%40pbs/token/token01", body: `{"comment":"c1","expire":1893456000}`,
			pbs: []pbsJobRoute{{http.MethodPost, "/token/token01", []pbsAnswer{pbsData(
				`{"tokenid":"alice@pbs!token01","value":"` + secret + `"}`)}},
				{http.MethodGet, "/access/users/alice@pbs", []pbsAnswer{pbsData(`{"userid":"alice@pbs"}`, digest)}}},
			status: http.StatusOK, answer: `{"status":"created","tokenid":"alice@pbs!token01","secret":"` + secret + `"}`,
			calls: []pbsCall{{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"},
				{Method: http.MethodPost, Target: "/api2/json/access/users/alice@pbs/token/token01",
					Form: url.Values{"comment": {"c1"}, "expire": {"1893456000"}}}},
			action: "pbs_token_created",
			details: map[string]any{"resource_name": "alice@pbs!token01", "tokenid": "alice@pbs!token01",
				"fields": []any{"comment", "expire"}},
		},
		{
			// PBS would make the token: its generate_token never checks that the user exists.
			name: "token create for a user PBS does not have", method: http.MethodPost,
			path: "/access/users/alice%40pbs/token/token01", body: `{}`,
			pbs:    []pbsJobRoute{{http.MethodGet, "/access/users/alice@pbs", []pbsAnswer{pbsRefusal(http.StatusBadRequest, "no such user 'alice@pbs'")}}},
			status: http.StatusNotFound,
			calls:  []pbsCall{{Method: http.MethodGet, Target: "/api2/json/access/users/alice@pbs"}},
		},
		{
			name: "token regenerate answers the secret once", method: http.MethodPut,
			path: "/access/users/alice%40pbs/token/token01", body: `{"regenerate":true}`,
			pbs:    []pbsJobRoute{{http.MethodPut, "/token/token01", []pbsAnswer{pbsData(`{"secret":"` + secret + `"}`)}}},
			status: http.StatusOK, answer: `{"status":"regenerated","tokenid":"alice@pbs!token01","secret":"` + secret + `"}`,
			calls: []pbsCall{{Method: http.MethodPut, Target: "/api2/json/access/users/alice@pbs/token/token01",
				Form: url.Values{"regenerate": {"true"}}}},
			action: "pbs_token_regenerated",
			details: map[string]any{"resource_name": "alice@pbs!token01", "tokenid": "alice@pbs!token01",
				"fields": []any{"regenerate"}},
		},
		{
			name: "regenerating Nexara's own token needs force", method: http.MethodPut,
			path: "/access/users/nexara%40pbs/token/token01", body: `{"regenerate":true}`, status: http.StatusConflict,
		},
		{
			name: "removing Nexara's own token needs force", method: http.MethodDelete,
			path: "/access/users/nexara%40pbs/token/token01", status: http.StatusConflict,
		},
		{
			name: "another user's token of the same name is removed", method: http.MethodDelete,
			path:    "/access/users/alice%40pbs/token/token01",
			pbs:     []pbsJobRoute{{http.MethodDelete, "/token/token01", []pbsAnswer{pbsData("null")}}},
			status:  http.StatusOK,
			calls:   []pbsCall{{Method: http.MethodDelete, Target: "/api2/json/access/users/alice@pbs/token/token01"}},
			action:  "pbs_token_deleted",
			details: map[string]any{"resource_name": "alice@pbs!token01", "tokenid": "alice@pbs!token01"},
		},
		{
			name: "ACL list", method: http.MethodGet, path: "/access/acl?path=%2Fdatastore%2Fdatastore01&exact=true",
			pbs: []pbsJobRoute{{http.MethodGet, "/access/acl", []pbsAnswer{pbsData(
				`[{"path":"/datastore/datastore01","ugid":"alice@pbs!token01","ugid_type":"user","roleid":"DatastoreAudit","propagate":true}]`, digest)}}},
			status: http.StatusOK,
			answer: `{"items":[{"path":"/datastore/datastore01","ugid":"alice@pbs!token01","ugid_type":"user","roleid":"DatastoreAudit","propagate":true}],"total":1}`,
			calls: []pbsCall{{Method: http.MethodGet,
				Target: "/api2/json/access/acl?exact=1&path=%2Fdatastore%2Fdatastore01"}},
		},
		{
			name: "show permissions of a token", method: http.MethodGet,
			path:   "/access/permissions?auth_id=alice%40pbs%21token01&path=%2Fdatastore%2Fdatastore01",
			pbs:    []pbsJobRoute{{http.MethodGet, "/access/permissions", []pbsAnswer{pbsData(`{"/datastore/datastore01":{"Datastore.Audit":true}}`)}}},
			status: http.StatusOK, answer: `{"/datastore/datastore01":{"Datastore.Audit":true}}`,
			calls: []pbsCall{{Method: http.MethodGet,
				Target: "/api2/json/access/permissions?auth-id=alice%40pbs%21token01&path=%2Fdatastore%2Fdatastore01"}},
		},
		{
			name: "ACL grant sends the five fields", method: http.MethodPut, path: "/access/acl",
			body:   `{"path":"/datastore/datastore01","auth-id":"alice@pbs!token01","role":"DatastoreAudit","propagate":false,"digest":"` + digest + `"}`,
			pbs:    []pbsJobRoute{{http.MethodPut, "/access/acl", []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodPut, Target: "/api2/json/access/acl", Form: url.Values{
				"path": {"/datastore/datastore01"}, "auth-id": {"alice@pbs!token01"}, "role": {"DatastoreAudit"},
				"propagate": {"false"}, "digest": {digest}}}},
			action: "pbs_acl_granted",
			details: map[string]any{"resource_name": "alice@pbs!token01", "path": "/datastore/datastore01",
				"auth_id": "alice@pbs!token01", "role": "DatastoreAudit"},
		},
		{
			name: "ACL removal needs delete:pbs", method: http.MethodPut, path: "/access/acl",
			body:   `{"path":"/","auth-id":"alice@pbs","role":"Audit","delete":true}`,
			grants: []string{"manage:pbs", "manage:access"}, status: http.StatusForbidden,
		},
		{
			// A role on a deeper path replaces the inherited one, and a grant that
			// does not propagate narrows too: any write naming Nexara's token needs force.
			name: "a grant on a deeper path for Nexara's own token needs force", method: http.MethodPut, path: "/access/acl",
			body: `{"path":"/datastore/datastore01","auth-id":"nexara@pbs!token01","role":"DatastoreAudit"}`, status: http.StatusConflict,
		},
		{
			name: "a grant that does not propagate for Nexara's own token needs force", method: http.MethodPut, path: "/access/acl",
			body: `{"path":"/","auth-id":"nexara@pbs!token01","role":"Admin","propagate":false}`, status: http.StatusConflict,
		},
		{
			name: "show permissions of another user PBS will not list", method: http.MethodGet,
			path:   "/access/permissions?auth_id=alice%40pbs",
			pbs:    []pbsJobRoute{{http.MethodGet, "/access/permissions", []pbsAnswer{pbsRefusal(http.StatusBadRequest, "not allowed to list permissions of alice@pbs")}}},
			status: http.StatusForbidden, says: "Sys.Audit on /access",
			calls: []pbsCall{{Method: http.MethodGet, Target: "/api2/json/access/permissions?auth-id=alice%40pbs"}},
		},
		{
			name: "removing an entry of Nexara's own token needs force", method: http.MethodPut, path: "/access/acl",
			body:   `{"path":"/","auth-id":"nexara@pbs!token01","role":"Audit","delete":true}`,
			status: http.StatusConflict,
		},
		{
			name: "granting NoAccess to Nexara's own user needs force", method: http.MethodPut, path: "/access/acl",
			body: `{"path":"/","auth-id":"nexara@pbs","role":"NoAccess"}`, status: http.StatusConflict,
		},
		{
			name: "a TFA removal by a token that is not root@pam", method: http.MethodDelete,
			path:   "/access/tfa/alice%40pbs/abc-DEF_1",
			pbs:    []pbsJobRoute{{http.MethodDelete, "/access/tfa/alice@pbs/abc-DEF_1", []pbsAnswer{pbsRefusal(http.StatusUnauthorized, "missing password")}}},
			status: http.StatusForbidden, says: pbsTFAPasswordRefusal,
			calls: []pbsCall{{Method: http.MethodDelete, Target: "/api2/json/access/tfa/alice@pbs/abc-DEF_1"}},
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
			if tt.says != "" && !strings.Contains(body, tt.says) {
				t.Errorf("answered %s, want it to say %q", body, tt.says)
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

// pbsRotatePool begins the transaction a rotation holds the row in, on the
// harness's stand-in database, and records how it ended.
type pbsRotatePool struct {
	d         *pbsUPIDDBTX
	commitErr error
	began     int
	committed bool
	ended     bool
}

func (p *pbsRotatePool) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	p.began++
	return &pbsRotateTx{pool: p}, nil
}

type pbsRotateTx struct {
	pgx.Tx
	pool *pbsRotatePool
}

func (t *pbsRotateTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return t.pool.d.Exec(ctx, sql, args...)
}

func (t *pbsRotateTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return t.pool.d.QueryRow(ctx, sql, args...)
}

func (t *pbsRotateTx) Commit(context.Context) error {
	if t.pool.commitErr != nil {
		return t.pool.commitErr
	}
	t.pool.committed = true
	return nil
}

func (t *pbsRotateTx) Rollback(context.Context) error {
	t.pool.ended = true
	return pgx.ErrTxClosed
}

// Rotate regenerates the token Nexara's row names and stores the new secret
// encrypted, with the row locked, keeping the pairing; the answer never carries
// the secret. When the store fails the answer says the token was regenerated,
// and still carries no secret.
func TestRotatePBSToken(t *testing.T) {
	t.Parallel()
	const secret = "rotated-secret-sentinel"
	regenerated := pbsJobRoute{http.MethodPut, "/access/users/nexara@pbs/token/token01", []pbsAnswer{pbsData(`{"secret":"` + secret + `"}`)}}
	for _, tt := range []struct {
		name      string
		pbs       pbsJobRoute
		stored    bool // the row's update answers; otherwise it matches no row
		commitErr error
		status    int
		audit     bool
		wantStore bool
	}{
		{name: "stored", pbs: regenerated, stored: true, status: http.StatusOK, audit: true, wantStore: true},
		{name: "a commit that failed and did not land", pbs: regenerated, stored: true, commitErr: errors.New("connection lost"),
			status: http.StatusInternalServerError, audit: true},
		{name: "the row changed under it", pbs: regenerated, status: http.StatusInternalServerError, audit: true},
		{name: "PBS refused", pbs: pbsJobRoute{http.MethodPut, "/token/token01", []pbsAnswer{
			pbsRefusal(http.StatusForbidden, "permission check failed")}}, status: http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSAccessHarness(t)
			pool := &pbsRotatePool{d: h.dbtx, commitErr: tt.commitErr}
			h.handler.SetTxPool(pool)
			h.dbtx.allow("LockPBSServerForUpdate", h.dbtx.row)
			if tt.stored {
				h.dbtx.allow("UpdatePBSServerTokenSecret", h.dbtx.row)
			} else {
				h.dbtx.allow("UpdatePBSServerTokenSecret")
			}
			h.answer(tt.pbs.method, tt.pbs.suffix, tt.pbs.answers...)

			status, body := h.call(t, http.MethodPost, "/rotate-token", "")
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			if strings.Contains(body, secret) {
				t.Errorf("the answer carries the secret: %s", body)
			}
			if raw, _ := json.Marshal(h.dbtx.auditInserts(t)); strings.Contains(string(raw), secret) {
				t.Errorf("an audit row carries the secret: %s", raw)
			}
			if got := len(h.dbtx.auditInserts(t)); tt.audit != (got == 1) {
				t.Errorf("%d audit rows, want audited %v", got, tt.audit)
			}
			if got := len(h.dbtx.queried("LockPBSServerForUpdate")); got != 1 || pool.began != 1 {
				t.Errorf("the row was locked %d times in %d transactions, want one of each", got, pool.began)
			}
			updates := h.dbtx.queried("UpdatePBSServerTokenSecret")
			if tt.status == http.StatusForbidden {
				if len(updates) != 0 || pool.committed {
					t.Errorf("a refused regenerate stored %v (committed %v)", updates, pool.committed)
				}
				return
			}
			if len(updates) != 1 || updates[0][0] != h.pbsID || updates[0][1] != "nexara@pbs!token01" ||
				updates[0][2] != h.dbtx.row.ApiUrl {
				t.Fatalf("the store was %v, want the locked row's id, token id and address", updates)
			}
			if got, err := crypto.Decrypt(updates[0][3].(string), pbsUPIDEncKey); err != nil || got != secret {
				t.Errorf("the stored secret decrypts to %q (%v), want the regenerated one", got, err)
			}
			if pool.committed != tt.wantStore {
				t.Errorf("committed = %v, want %v", pool.committed, tt.wantStore)
			}
			if !tt.wantStore && !strings.Contains(body, "regenerated the token") {
				t.Errorf("a failed store answered %s, want it to say the token was regenerated", body)
			}
		})
	}
}

// Edit server writes only while the row still holds the secret and the pin it
// was read with: after a Rotate (or a Trust) the edit is a 409 and the row
// keeps what the Rotate stored, instead of the revoked secret written back.
func TestPBSEditAfterARotateIsRefused(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		match  bool // the row still holds what the edit read
		status int
	}{
		{"unchanged since the read", true, http.StatusOK},
		{"rotated since the read", false, http.StatusConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			if tt.match {
				h.dbtx.allow("UpdatePBSServerIfUnchanged", h.dbtx.row)
			} else {
				h.dbtx.allow("UpdatePBSServerIfUnchanged")
			}
			props := pbsMirror(t, apischema.Properties{"id": {Type: apischema.String}})
			for key, prop := range props {
				if key != "id" {
					prop.Optional = true
					props[key] = prop
				}
			}
			h.app.Put("/api/v1/pbs-servers/:id", withRequestParams(t, props, []string{"id"},
				(&PBSHandler{queries: h.handler.queries, encryptionKey: pbsUPIDEncKey, eventPub: h.handler.eventPub}).Update))

			status, body := h.call(t, http.MethodPut, "", `{"name":"pbs02"}`)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			got := h.dbtx.queried("UpdatePBSServerIfUnchanged")
			if len(got) != 1 || got[0][8] != h.dbtx.row.TokenSecretEncrypted {
				t.Errorf("the update was %v, want one that names the secret the edit read", got)
			}
		})
	}
}

// A token id is split at the last "!" after the last "@", as PBS does: a user
// name may hold a "!", so the guard still sees its own token.
func TestPBSAuthIDPartsAndOwnTokenGuard(t *testing.T) {
	t.Parallel()
	const own = "a!b@pbs!t1"
	if user, token := pbsAuthIDParts(own); user != "a!b@pbs" || token != "t1" {
		t.Errorf("pbsAuthIDParts(%q) = %q, %q", own, user, token)
	}
	if err := pbsACLNarrowingRefusal(false, own, own); err == nil {
		t.Error("a grant for the own token whose user holds a \"!\" is not refused")
	}
	if err := pbsACLNarrowingRefusal(false, own, "a!b@pbs!t2"); err != nil {
		t.Errorf("another token of the user is refused: %v", err)
	}
}
