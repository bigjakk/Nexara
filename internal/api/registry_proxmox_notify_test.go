package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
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
const notifyRouteCount = 6

// notifyCall is a request the stand-in Proxmox received. form is nil for a read.
type notifyCall struct {
	method, path, query string
	form                url.Values
}

// notifyCase is one request through a real declaration and handler to a stand-in
// Proxmox that answers in the shape of Notifications.pm: replies is the data of
// each "METHOD /api2/json/path" (a path not in it answers null), or "unrouted"
// for the 501 an older Proxmox gives a path it does not have.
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
		text += string(details)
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
