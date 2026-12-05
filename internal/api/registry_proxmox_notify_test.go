package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// notifyRouteCount is how many endpoints registerNotifyEndpoints declares.
const notifyRouteCount = 19

// notifyCall is a request the stand-in Proxmox received. form is nil for a read.
type notifyCall struct {
	method, path, query string
	form                url.Values
}

// notifyCase is one request through a real declaration and handler to a stand-in
// Proxmox that answers in the shape of Notifications.pm: replies is the data of
// each "METHOD /api2/json/path" (a path not in it answers null), or "unrouted"
// for the 501 an older Proxmox gives a path it does not have, or "stale" for the
// 400 a digest that no longer matches gets.
type notifyCase struct {
	name, method, route, target, body string
	grants                            []string
	nodeVersions                      []string // the cluster's nodes, as stored
	replies                           map[string]string
	status                            int
	want                              []notifyCall // what Proxmox received, in order
	reply                             []string     // in the answer
	notReply                          []string     // nowhere in the answer or an audit row
}

// notifyHandlers binds each route to its real handler.
func notifyHandlers(h *handlers.NotifyHandler) map[string]Handler {
	return map[string]Handler{
		"GET " + notifyScope + "/targets":               h.ListTargets,
		"GET " + notifyScope + "/matchers":              h.ListMatchers,
		"GET " + notifyScope + "/matcher-fields":        h.ListMatcherFields,
		"GET " + notifyScope + "/matcher-field-values":  h.ListMatcherFieldValues,
		"GET " + notifyScope + "/matchers/:name":        h.GetMatcher,
		"GET " + notifyScope + "/endpoints/:type/:name": h.GetEndpoint,

		"POST " + notifyScope + "/endpoints/sendmail":      h.CreateSendmail,
		"POST " + notifyScope + "/endpoints/smtp":          h.CreateSMTP,
		"POST " + notifyScope + "/endpoints/gotify":        h.CreateGotify,
		"POST " + notifyScope + "/endpoints/webhook":       h.CreateWebhook,
		"PUT " + notifyScope + "/endpoints/sendmail/:name": h.UpdateSendmail,
		"PUT " + notifyScope + "/endpoints/smtp/:name":     h.UpdateSMTP,
		"PUT " + notifyScope + "/endpoints/gotify/:name":   h.UpdateGotify,
		"PUT " + notifyScope + "/endpoints/webhook/:name":  h.UpdateWebhook,
		"DELETE " + notifyScope + "/endpoints/:type/:name": h.DeleteEndpoint,

		"POST " + notifyScope + "/matchers":           h.CreateMatcher,
		"PUT " + notifyScope + "/matchers/:name":      h.UpdateMatcher,
		"DELETE " + notifyScope + "/matchers/:name":   h.DeleteMatcher,
		"POST " + notifyScope + "/targets/:name/test": h.TestTarget,
	}
}

// runNotifyCase sends the case and checks what Proxmox received and what came back.
func runNotifyCase(t *testing.T, tt notifyCase) {
	t.Helper()
	var mu sync.Mutex
	var got []notifyCall
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		_ = r.ParseForm()
		mu.Lock()
		got = append(got, notifyCall{r.Method, r.URL.Path, r.URL.RawQuery, formOf(r)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		data, ok := tt.replies[r.Method+" "+r.URL.Path]
		switch {
		case data == "unrouted":
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = io.WriteString(w, `{"data":null,"message":"Method '`+r.Method+" "+r.URL.Path+` not implemented\n"}`)
		case data == "oldnode":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"data":null,"message":"At least one cluster node does not support matcher expressions. Please upgrade pve-manager to at least 9.2.26.\n"}`)
		case data == "taken":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"data":null,"message":"Cannot create 'hzgo01', an entity with the same name already exists\n"}`)
		case data == "stale":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"data":null,"message":"detected modified configuration - file changed by other user? Try again.\n"}`)
		case !ok:
			_, _ = io.WriteString(w, `{"data":null}`)
		default:
			_, _ = io.WriteString(w, `{"data":`+data+`}`)
		}
		return true
	}}
	key := tt.method + " " + tt.route
	app, dbtx := newPVEAppAs(t, pve, grantsOf(tt.grants...), tt.method, tt.route,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return notifyHandlers(handlers.NewNotifyHandler(q, backupRunEncKey, nil))[key]
		})
	nodes := make([]any, 0, len(tt.nodeVersions))
	for _, v := range tt.nodeVersions {
		nodes = append(nodes, db.Node{PveVersion: v})
	}
	dbtx.lists = map[string][]any{"ListNodesByCluster": nodes}

	req := jsonRequest(tt.method, tt.target, tt.body)
	req.Header.Set("X-Test-User", "yes")
	status, answer := sendBody(t, app, req)
	if status != tt.status {
		t.Fatalf("status = %d (%s), want %d", status, answer, tt.status)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.EqualFunc(got, tt.want, func(a, b notifyCall) bool {
		return a.method == b.method && a.path == b.path && a.query == b.query && urlValuesEqual(a.form, b.form)
	}) {
		t.Errorf("Proxmox received %v, want %v", got, tt.want)
	}
	text := string(answer)
	dbtx.mu.Lock()
	for _, row := range dbtx.audits {
		details, _ := row[5].(json.RawMessage)
		action, _ := row[4].(string)
		text += action + string(details)
	}
	dbtx.mu.Unlock()
	for _, part := range tt.reply {
		if !strings.Contains(text, part) {
			t.Errorf("the answer %s lacks %s", answer, part)
		}
	}
	for _, part := range tt.notReply {
		if strings.Contains(text, part) {
			t.Errorf("the answer or an audit row carries %s: %s", part, text)
		}
	}
}

// formOf is the form of a write, nil for a read.
func formOf(r *http.Request) url.Values {
	if r.Method == http.MethodGet {
		return nil
	}
	return r.PostForm
}

func urlValuesEqual(a, b url.Values) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !slices.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

// notifyURL is a route with the cluster in it and the rest of its parameters.
func notifyURL(route string, params ...string) string {
	target := strings.ReplaceAll(route, ":cluster_id", testClusterID)
	for i := 0; i+1 < len(params); i += 2 {
		target = strings.ReplaceAll(target, ":"+params[i], params[i+1])
	}
	return target
}

// TestNotifyReadsReachProxmoxAsItAnswers follows each read through the real
// declaration and handler: the paths are Notifications.pm's, migrate-to-expression
// is asked only when true and only of a cluster whose every node has it, an
// endpoint's detail needs manage:cluster, and a cluster before 8.1 is told so.
func TestNotifyReadsReachProxmoxAsItAnswers(t *testing.T) {
	t.Parallel()
	const base = "/api2/json/cluster/notifications"
	matcher := `{"name":"default-matcher","mode":"all","match-severity":["error"],"target":["mail-to-root"],` +
		`"origin":"builtin","digest":"d1g3st"}`
	webhook := `{"name":"hzwh01","url":"https://hooks.example.com/in","method":"post","header":["name=X-Env,value=cHJvZA=="],` +
		`"secret":["name=token"],"digest":"d1g3st"}`
	byName := notifyScope + "/matchers/:name"
	endpoint := notifyScope + "/endpoints/:type/:name"
	for _, tt := range []notifyCase{
		{name: "the targets", method: "GET", route: notifyScope + "/targets", target: notifyURL(notifyScope + "/targets"),
			grants:  []string{"view:cluster"},
			replies: map[string]string{"GET " + base + "/targets": `[{"name":"mail-to-root","type":"sendmail","origin":"builtin"}]`},
			status:  200, want: []notifyCall{{"GET", base + "/targets", "", nil}},
			reply: []string{`"items"`, `mail-to-root`, `"total":1`}},
		{name: "a matcher, not migrated", method: "GET", route: byName, target: notifyURL(byName, "name", "default-matcher"),
			grants: []string{"view:cluster"}, nodeVersions: []string{"pve-manager/9.2.20/abc"},
			replies: map[string]string{"GET " + base + "/matchers/default-matcher": matcher},
			status:  200, want: []notifyCall{{"GET", base + "/matchers/default-matcher", "", nil}},
			reply: []string{`"digest":"d1g3st"`}},
		{name: "a matcher migrated on a node that cannot", method: "GET", route: byName,
			target: notifyURL(byName, "name", "default-matcher") + "?migrate_to_expression=true",
			grants: []string{"view:cluster"}, nodeVersions: []string{"pve-manager/9.2.26/abc", "pve-manager/9.2.20/abc"},
			status: 400, reply: []string{"to at least 9.2.26"}},
		{name: "a matcher migrated where every node can", method: "GET", route: byName,
			target: notifyURL(byName, "name", "default-matcher") + "?migrate_to_expression=true",
			grants: []string{"view:cluster"}, nodeVersions: []string{"pve-manager/9.2.26/abc", "pve-manager/9.3.1/abc"},
			replies: map[string]string{"GET " + base + "/matchers/default-matcher": matcher},
			status:  200, want: []notifyCall{{"GET", base + "/matchers/default-matcher", "migrate-to-expression=1", nil}}},
		{name: "an endpoint without manage", method: "GET", route: endpoint,
			target: notifyURL(endpoint, "type", "webhook", "name", "hzwh01"), grants: []string{"view:cluster"}, status: 403},
		{name: "an endpoint with manage", method: "GET", route: endpoint,
			target: notifyURL(endpoint, "type", "webhook", "name", "hzwh01"), grants: []string{"manage:cluster"},
			replies: map[string]string{"GET " + base + "/endpoints/webhook/hzwh01": webhook},
			status:  200, want: []notifyCall{{"GET", base + "/endpoints/webhook/hzwh01", "", nil}},
			reply: []string{`"type":"webhook"`, `"secret":["name=token"]`, `"digest":"d1g3st"`}},
		{name: "a cluster before 8.1", method: "GET", route: notifyScope + "/targets", target: notifyURL(notifyScope + "/targets"),
			grants: []string{"view:cluster"}, replies: map[string]string{"GET " + base + "/targets": "unrouted"},
			status: 501, want: []notifyCall{{"GET", base + "/targets", "", nil}}, reply: []string{"notifications need 8.1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runNotifyCase(t, tt)
		})
	}
}

// TestNotifyEndpointWritesReachProxmoxAsItTakesThem follows each write through the
// real declaration and handler: only what is set is sent, arrays repeat their key and
// base64 is kept as sent, a stale digest is 409, and an address that moves while a
// secret would be kept travels nowhere. No audit row or answer holds a secret value.
func TestNotifyEndpointWritesReachProxmoxAsItTakesThem(t *testing.T) {
	t.Parallel()
	const base = "/api2/json/cluster/notifications/endpoints/"
	manage := []string{"manage:cluster"}
	hook := notifyScope + "/endpoints/webhook"
	gotify := notifyScope + "/endpoints/gotify"
	smtp := notifyScope + "/endpoints/smtp"
	storedHook := `{"name":"hzwh01","url":"https://hooks.example.com/in","method":"post","secret":["name=token"],"digest":"d1"}`
	storedGotify := `{"name":"hzgo01","server":"https://gotify.example.com","digest":"d1"}`
	storedSMTPNoLogin := `{"name":"hzsmtp01","server":"192.0.2.25","port":465,"mode":"tls","from-address":"hz@example.com","digest":"d1"}`
	storedSMTP := `{"name":"hzsmtp01","server":"192.0.2.25","port":465,"mode":"tls","username":"hz","from-address":"hz@example.com","digest":"d1"}`
	for _, tt := range []notifyCase{
		{name: "a webhook create", method: "POST", route: hook, target: notifyURL(hook), grants: manage,
			body: `{"name":"hzwh01","url":"https://hooks.example.com/in","method":"post",` +
				`"header":["name=X-Env,value=cHJvZA==","name=X-Id,value=NDI="],"body":"e30=","secret":["name=token,value=aHp0b2tlbg=="]}`,
			status: 201, want: []notifyCall{{"POST", base + "webhook", "", url.Values{"name": {"hzwh01"},
				"url": {"https://hooks.example.com/in"}, "method": {"post"},
				"header": {"name=X-Env,value=cHJvZA==", "name=X-Id,value=NDI="}, "body": {"e30="},
				"secret": {"name=token,value=aHp0b2tlbg=="}}}},
			reply:    []string{`"status":"ok"`, `"fields":["body","header","method","secret","url"]`},
			notReply: []string{"aHp0b2tlbg==", "hztoken", "cHJvZA==", "hooks.example.com"}},
		{name: "a gotify create without its token", method: "POST", route: gotify, target: notifyURL(gotify), grants: manage,
			body: `{"name":"hzgo01","server":"https://gotify.example.com"}`, status: 400},
		{name: "a view-only caller", method: "POST", route: gotify, target: notifyURL(gotify), grants: []string{"view:cluster"},
			body: `{"name":"hzgo01","server":"https://gotify.example.com","token":"hztoken"}`, status: 403},
		{name: "a taken name", method: "POST", route: gotify, target: notifyURL(gotify), grants: manage,
			body:    `{"name":"hzgo01","server":"https://gotify.example.com","token":"hztoken"}`,
			replies: map[string]string{"POST " + base + "gotify": "taken"}, status: 409,
			want: []notifyCall{{"POST", base + "gotify", "", url.Values{"name": {"hzgo01"},
				"server": {"https://gotify.example.com"}, "token": {"hztoken"}}}}, notReply: []string{"hztoken"}},
		{name: "a stale digest", method: "PUT", route: hook + "/:name", target: notifyURL(hook+"/:name", "name", "hzwh01"),
			grants: manage, body: `{"comment":"x","digest":"old"}`,
			replies: map[string]string{"PUT " + base + "webhook/hzwh01": "stale"}, status: 409,
			want: []notifyCall{{"GET", base + "webhook/hzwh01", "", nil},
				{"PUT", base + "webhook/hzwh01", "", url.Values{"comment": {"x"}, "digest": {"old"}}}},
			reply: []string{"configuration changed since this was opened"}},
		{name: "an update that clears and moves nothing", method: "PUT", route: hook + "/:name",
			target: notifyURL(hook+"/:name", "name", "hzwh01"), grants: manage, body: `{"delete":["header","body"],"disable":true}`,
			replies: map[string]string{"GET " + base + "webhook/hzwh01": storedHook}, status: 200,
			want: []notifyCall{{"GET", base + "webhook/hzwh01", "", nil},
				{"PUT", base + "webhook/hzwh01", "", url.Values{"delete": {"header", "body"}, "disable": {"1"}}}},
			reply: []string{`"fields":["disable"]`}},
		{name: "a gotify server moved without its token", method: "PUT", route: gotify + "/:name",
			target: notifyURL(gotify+"/:name", "name", "hzgo01"), grants: manage, body: `{"server":"https://evil.example.com"}`,
			replies: map[string]string{"GET " + base + "gotify/hzgo01": storedGotify}, status: 400,
			want: []notifyCall{{"GET", base + "gotify/hzgo01", "", nil}}, reply: []string{"re-entering the token", "credential_redirect_refused"},
			notReply: []string{"evil.example.com"}},
		{name: "a gotify server moved with its token", method: "PUT", route: gotify + "/:name",
			target: notifyURL(gotify+"/:name", "name", "hzgo01"), grants: manage,
			body:    `{"server":"https://gotify2.example.com","token":"hztoken"}`,
			replies: map[string]string{"GET " + base + "gotify/hzgo01": storedGotify}, status: 200,
			want: []notifyCall{{"GET", base + "gotify/hzgo01", "", nil},
				{"PUT", base + "gotify/hzgo01", "", url.Values{"server": {"https://gotify2.example.com"}, "token": {"hztoken"}}}},
			reply: []string{`"fields":["server","token"]`}, notReply: []string{"hztoken"}},
		{name: "a webhook URL moved while its secret is kept", method: "PUT", route: hook + "/:name",
			target: notifyURL(hook+"/:name", "name", "hzwh01"), grants: manage,
			body:    `{"url":"https://evil.example.com/in","secret":["name=token"]}`,
			replies: map[string]string{"GET " + base + "webhook/hzwh01": storedHook}, status: 400,
			want: []notifyCall{{"GET", base + "webhook/hzwh01", "", nil}}, reply: []string{"re-entering the secrets"}},
		{name: "a webhook URL moved with its secret sent again", method: "PUT", route: hook + "/:name",
			target: notifyURL(hook+"/:name", "name", "hzwh01"), grants: manage,
			body:    `{"url":"https://hooks2.example.com/in","secret":["name=token,value=aHp0b2tlbg=="]}`,
			replies: map[string]string{"GET " + base + "webhook/hzwh01": storedHook}, status: 200,
			want: []notifyCall{{"GET", base + "webhook/hzwh01", "", nil},
				{"PUT", base + "webhook/hzwh01", "", url.Values{"url": {"https://hooks2.example.com/in"},
					"secret": {"name=token,value=aHp0b2tlbg=="}}}},
			notReply: []string{"aHp0b2tlbg=="}},
		{name: "an SMTP port moved while a login is stored", method: "PUT", route: smtp + "/:name",
			target: notifyURL(smtp+"/:name", "name", "hzsmtp01"), grants: manage, body: `{"port":2525}`,
			replies: map[string]string{"GET " + base + "smtp/hzsmtp01": storedSMTP}, status: 400,
			want: []notifyCall{{"GET", base + "smtp/hzsmtp01", "", nil}}, reply: []string{"re-entering the password"}},
		{name: "an SMTP port restated as the mode's own", method: "PUT", route: smtp + "/:name",
			target: notifyURL(smtp+"/:name", "name", "hzsmtp01"), grants: manage, body: `{"port":465,"comment":"x"}`,
			replies: map[string]string{"GET " + base + "smtp/hzsmtp01": storedSMTP}, status: 200,
			want: []notifyCall{{"GET", base + "smtp/hzsmtp01", "", nil}, {"GET", base + "smtp/hzsmtp01", "", nil},
				{"PUT", base + "smtp/hzsmtp01", "", url.Values{"port": {"465"}, "comment": {"x"}, "digest": {"d1"}}}}},
		{name: "an SMTP login re-added with a new server after username was deleted", method: "PUT", route: smtp + "/:name",
			target: notifyURL(smtp+"/:name", "name", "hzsmtp01"), grants: manage, body: `{"server":"192.0.2.99","username":"hz"}`,
			replies: map[string]string{"GET " + base + "smtp/hzsmtp01": storedSMTPNoLogin}, status: 400,
			want: []notifyCall{{"GET", base + "smtp/hzsmtp01", "", nil}}, reply: []string{"re-entering the password"}},
		{name: "an SMTP server moved while its username is deleted", method: "PUT", route: smtp + "/:name",
			target: notifyURL(smtp+"/:name", "name", "hzsmtp01"), grants: manage,
			body:    `{"server":"192.0.2.99","delete":["username"]}`,
			replies: map[string]string{"GET " + base + "smtp/hzsmtp01": storedSMTP}, status: 400,
			want: []notifyCall{{"GET", base + "smtp/hzsmtp01", "", nil}}, reply: []string{"re-entering the password"}},
		{name: "an SMTP server moved after its username was deleted", method: "PUT", route: smtp + "/:name",
			target: notifyURL(smtp+"/:name", "name", "hzsmtp01"), grants: manage, body: `{"server":"192.0.2.99"}`,
			replies: map[string]string{"GET " + base + "smtp/hzsmtp01": storedSMTPNoLogin}, status: 400,
			want: []notifyCall{{"GET", base + "smtp/hzsmtp01", "", nil}}, reply: []string{"re-entering the password"}},
		{name: "an SMTP move to a relay with no login", method: "PUT", route: smtp + "/:name",
			target: notifyURL(smtp+"/:name", "name", "hzsmtp01"), grants: manage,
			body:    `{"server":"192.0.2.99","delete":["username","password"]}`,
			replies: map[string]string{"GET " + base + "smtp/hzsmtp01": storedSMTP}, status: 200,
			want: []notifyCall{{"GET", base + "smtp/hzsmtp01", "", nil},
				{"PUT", base + "smtp/hzsmtp01", "", url.Values{"server": {"192.0.2.99"}, "delete": {"username", "password"}}}}},
		{name: "an SMTP mode change that moves the port", method: "PUT", route: smtp + "/:name",
			target: notifyURL(smtp+"/:name", "name", "hzsmtp01"), grants: manage, body: `{"mode":"insecure"}`,
			replies: map[string]string{"GET " + base + "smtp/hzsmtp01": storedSMTP}, status: 400,
			want: []notifyCall{{"GET", base + "smtp/hzsmtp01", "", nil}}, reply: []string{"re-entering the password"}},
		{name: "a webhook body re-templated while its secret is kept", method: "PUT", route: hook + "/:name",
			target: notifyURL(hook+"/:name", "name", "hzwh01"), grants: manage, body: `{"body":"e3t7c2VjcmV0cy50b2tlbn19fQ=="}`,
			replies: map[string]string{"GET " + base + "webhook/hzwh01": storedHook}, status: 400,
			want: []notifyCall{{"GET", base + "webhook/hzwh01", "", nil}}, reply: []string{"re-entering the secrets"}},
		{name: "webhook headers changed with every secret sent again", method: "PUT", route: hook + "/:name",
			target: notifyURL(hook+"/:name", "name", "hzwh01"), grants: manage,
			body:    `{"header":["name=X-Env,value=dGVzdA=="],"secret":["name=token,value=aHp0b2tlbg=="]}`,
			replies: map[string]string{"GET " + base + "webhook/hzwh01": storedHook}, status: 200,
			want: []notifyCall{{"GET", base + "webhook/hzwh01", "", nil},
				{"PUT", base + "webhook/hzwh01", "", url.Values{"header": {"name=X-Env,value=dGVzdA=="},
					"secret": {"name=token,value=aHp0b2tlbg=="}}}}},
		{name: "a webhook create on a Proxmox before 8.3", method: "POST", route: hook, target: notifyURL(hook), grants: manage,
			body:    `{"name":"hzwh01","url":"https://hooks.example.com/in","method":"post"}`,
			replies: map[string]string{"POST " + base + "webhook": "unrouted"}, status: 501,
			want: []notifyCall{{"POST", base + "webhook", "", url.Values{"name": {"hzwh01"},
				"url": {"https://hooks.example.com/in"}, "method": {"post"}}}}, reply: []string{"webhook endpoints need 8.3"}},
		{name: "a delete", method: "DELETE", route: notifyScope + "/endpoints/:type/:name",
			target: notifyURL(notifyScope+"/endpoints/:type/:name", "type", "smtp", "name", "hzsmtp01"), grants: manage, status: 200,
			want: []notifyCall{{"DELETE", base + "smtp/hzsmtp01", "", nil}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runNotifyCase(t, tt)
		})
	}
}

// TestNotifyMatcherWritesAndTest follows a matcher through the real declaration and
// handler: match-field repeats, an expression is one key and none of the match-*
// options, a cluster with a node below 9.2.26 refuses it before Proxmox hears, and
// Test posts to the target.
func TestNotifyMatcherWritesAndTest(t *testing.T) {
	t.Parallel()
	const base = "/api2/json/cluster/notifications/"
	manage := []string{"manage:cluster"}
	matchers := notifyScope + "/matchers"
	byName := matchers + "/:name"
	expression := `{"constant":false}`
	for _, tt := range []notifyCase{
		{name: "a flat matcher", method: "POST", route: matchers, target: notifyURL(matchers), grants: manage,
			body: `{"name":"hzm01","mode":"any","match-field":["exact:type=hz-none","regex:hostname=pve-0[12]"],` +
				`"match-severity":["error"],"target":["hzwh01"],"invert-match":false}`,
			status: 201, want: []notifyCall{{"POST", base + "matchers", "", url.Values{"name": {"hzm01"}, "mode": {"any"},
				"match-field": {"exact:type=hz-none", "regex:hostname=pve-0[12]"}, "match-severity": {"error"},
				"target": {"hzwh01"}, "invert-match": {"0"}}}},
			reply:    []string{`"fields":["invert-match","match-field","match-severity","mode","target"]`},
			notReply: []string{"hz-none"}},
		{name: "an expression", method: "POST", route: matchers, target: notifyURL(matchers), grants: manage,
			nodeVersions: []string{"pve-manager/9.2.26/abc", "pve-manager/9.3.1/abc"},
			body:         `{"name":"hzm01","expression":"{\"constant\":false}"}`, status: 201,
			want: []notifyCall{{"POST", base + "matchers", "", url.Values{"name": {"hzm01"}, "expression": {expression}}}}},
		{name: "an expression on a cluster with an old node", method: "POST", route: matchers, target: notifyURL(matchers),
			grants: manage, nodeVersions: []string{"pve-manager/9.3.1/abc", "pve-manager/9.2.20/abc"},
			body: `{"name":"hzm01","expression":"{\"constant\":false}"}`, status: 400,
			reply: []string{"At least one cluster node does not support matcher expressions"}},
		{name: "an update with a stale digest", method: "PUT", route: byName, target: notifyURL(byName, "name", "hzm01"),
			grants: manage, body: `{"comment":"x","digest":"old"}`,
			replies: map[string]string{"PUT " + base + "matchers/hzm01": "stale"}, status: 409,
			want: []notifyCall{{"GET", base + "matchers/hzm01", "", nil},
				{"PUT", base + "matchers/hzm01", "", url.Values{"comment": {"x"}, "digest": {"old"}}}}},
		{name: "an update clearing a setting", method: "PUT", route: byName, target: notifyURL(byName, "name", "hzm01"),
			grants: manage, body: `{"delete":["match-field"],"mode":"all"}`, status: 200,
			replies: map[string]string{"GET " + base + "matchers/hzm01": `{"name":"hzm01","mode":"any","match-field":["exact:type=a"]}`},
			want: []notifyCall{{"GET", base + "matchers/hzm01", "", nil},
				{"PUT", base + "matchers/hzm01", "", url.Values{"delete": {"match-field"}, "mode": {"all"}}}},
			reply: []string{`"fields":["match-field","mode"]`}},
		{name: "a write refused for a stored expression on an old node", method: "PUT", route: byName,
			target: notifyURL(byName, "name", "hzm01"), grants: manage, body: `{"comment":"x"}`,
			replies: map[string]string{"PUT " + base + "matchers/hzm01": "oldnode"}, status: 400,
			want: []notifyCall{{"GET", base + "matchers/hzm01", "", nil},
				{"PUT", base + "matchers/hzm01", "", url.Values{"comment": {"x"}}}},
			reply: []string{"does not support matcher expressions. Please upgrade pve-manager to at least 9.2.26."}},
		{name: "a delete", method: "DELETE", route: byName, target: notifyURL(byName, "name", "hzm01"), grants: manage, status: 200,
			want: []notifyCall{{"DELETE", base + "matchers/hzm01", "", nil}}},
		{name: "a test", method: "POST", route: notifyScope + "/targets/:name/test",
			target: notifyURL(notifyScope+"/targets/:name/test", "name", "hzwh01"), grants: manage, status: 200,
			want:  []notifyCall{{"POST", base + "targets/hzwh01/test", "", url.Values{}}},
			reply: []string{"tested"}},
		{name: "a test by a view-only caller", method: "POST", route: notifyScope + "/targets/:name/test",
			target: notifyURL(notifyScope+"/targets/:name/test", "name", "hzwh01"), grants: []string{"view:cluster"}, status: 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runNotifyCase(t, tt)
		})
	}
}

// A header or secret entry is name=<name> with an optional non-empty base64
// value: an empty one would read as unset and keep the stored secret.
func TestNotifyEntryPatternRefusesEmptyValuesAndQuotes(t *testing.T) {
	t.Parallel()
	re := regexp.MustCompile(notifyEntryPattern)
	for entry, want := range map[string]bool{
		"name=tok": true, "name=tok,value=c2VjcmV0": true, "name=tok,value=": false,
		`name=tok,value=""`: false, "name=": false, `name="tok"`: false,
	} {
		if re.MatchString(entry) != want {
			t.Errorf("entry %q accepted = %v, want %v", entry, !want, want)
		}
	}
}
