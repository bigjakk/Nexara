package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// proxmoxJSONTags returns the wire names a Proxmox parameter struct
// forwards, read off its json tags.
//
// Reading the struct rather than repeating its field list is what makes
// TestClusterOptionsBodyCoversEveryProxmoxProperty a ratchet: a field
// added to the struct and not declared in the schema would otherwise be a
// parameter the endpoint silently rejects, which is the exact failure
// closing the parameter set was meant to remove.
func proxmoxJSONTags(t *testing.T, v any) []string {
	t.Helper()
	typ := reflect.TypeOf(v)
	out := make([]string, 0, typ.NumField())
	for i := range typ.NumField() {
		tag, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if tag == "" || tag == "-" {
			t.Fatalf("%s.%s has no json tag; this comparison reads wire names off them",
				typ.Name(), typ.Field(i).Name)
		}
		out = append(out, tag)
	}
	return out
}

// These tests drive the REAL declarations — the ones setupRoutes mounts —
// rather than a fixture shaped like them, so a change to
// registry_cluster_options.go that quietly loosened a parameter would show
// up here.

// clusterOptionsRouteCount is how many endpoints
// registerClusterOptionsEndpoints declares. See vmRouteCount in
// registry_vms_test.go for why the registry total is a sum of per-domain
// constants rather than one number.
const clusterOptionsRouteCount = 9

// clusterOptionsPaths are this domain's routes. They hang off the cluster
// directly rather than off a prefix of their own, so they are listed
// rather than matched — a prefix filter would sweep in every other
// cluster-scoped domain.
var clusterOptionsPaths = map[string]bool{
	clusterScope + "/options":      true,
	clusterScope + "/description":  true,
	clusterScope + "/tags":         true,
	clusterScope + "/config":       true,
	clusterScope + "/config/join":  true,
	clusterScope + "/config/nodes": true,
}

// clusterOptionsLegacyPermissions is the permission each handler checked
// with a hand-placed requireClusterPerm call BEFORE Phase 6c, transcribed
// from internal/api/handlers/cluster_options.go at commit 3099aa8 — 9
// handlers, 9 calls, every one of them cluster-scoped on the "cluster"
// resource. One deliberate change since: the notes read (GET description)
// was view:cluster and is manage:cluster, as a node's notes are.
var clusterOptionsLegacyPermissions = map[string]string{
	"GET /api/v1/clusters/:cluster_id/options":      "view:cluster",
	"PUT /api/v1/clusters/:cluster_id/options":      "manage:cluster",
	"GET /api/v1/clusters/:cluster_id/description":  "manage:cluster",
	"PUT /api/v1/clusters/:cluster_id/description":  "manage:cluster",
	"GET /api/v1/clusters/:cluster_id/tags":         "view:cluster",
	"PUT /api/v1/clusters/:cluster_id/tags":         "manage:cluster",
	"GET /api/v1/clusters/:cluster_id/config":       "view:cluster",
	"GET /api/v1/clusters/:cluster_id/config/join":  "view:cluster",
	"GET /api/v1/clusters/:cluster_id/config/nodes": "view:cluster",
}

// declaredClusterOptionsEndpoints returns every declaration in this
// domain, keyed "METHOD path".
func declaredClusterOptionsEndpoints(t *testing.T) map[string]Endpoint {
	t.Helper()
	return declaredEndpointsWhere(t, func(e Endpoint) bool { return clusterOptionsPaths[e.Path] })
}

// TestClusterOptionsRoutesDeclareTheSamePermissionTheyEnforced is the
// tally that makes deleting 9 requireClusterPerm calls a refactor rather
// than a change.
func TestClusterOptionsRoutesDeclareTheSamePermissionTheyEnforced(t *testing.T) {
	declared := declaredClusterOptionsEndpoints(t)
	if len(declared) != clusterOptionsRouteCount {
		t.Fatalf("the registry declares %d cluster option routes, want %d", len(declared), clusterOptionsRouteCount)
	}
	if len(clusterOptionsLegacyPermissions) != clusterOptionsRouteCount {
		t.Fatalf("clusterOptionsLegacyPermissions has %d entries, want %d — the table must cover every route",
			len(clusterOptionsLegacyPermissions), clusterOptionsRouteCount)
	}

	var view, manage int
	for key, want := range clusterOptionsLegacyPermissions {
		switch want {
		case "view:cluster":
			view++
		case "manage:cluster":
			manage++
		}
		e, ok := declared[key]
		if !ok {
			t.Errorf("%s was gated %s before the migration but is not declared in the registry", key, want)
			continue
		}
		if e.Permissions.Check == nil {
			t.Errorf("%s declares %q rather than a Check; every route in this domain resolved its cluster "+
				"from the path and then made one static call", key, e.Permissions.Describe())
			continue
		}
		if got := e.Permissions.Describe(); got != want {
			t.Errorf("%s declares %q but the handler enforced %q before the migration", key, got, want)
		}
		if e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s is %s-scoped; requireClusterPerm resolved the cluster from the path, so the "+
				"declaration has to as well", key, e.Permissions.Check.Scope)
		}
	}
	if view != 5 || manage != 4 {
		t.Errorf("the tally splits %d view:cluster / %d manage:cluster, want 5 / 4", view, manage)
	}

	for key := range declared {
		if _, listed := clusterOptionsLegacyPermissions[key]; !listed {
			t.Errorf("%s is declared but is not in clusterOptionsLegacyPermissions — a new cluster option "+
				"route must be added to the tally, or the tally stops being a review surface", key)
		}
	}
}

// probeClusterOptionsEndpoint is a declared endpoint with its handler
// swapped for a capture.
func probeClusterOptionsEndpoint(t *testing.T, method, path string, cap *capture) Endpoint {
	t.Helper()
	e := declaredEndpoint(t, method, path)
	e.Handler = cap.handler()
	e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
	return e
}

func clusterOptionsRoute(path string) string {
	return strings.Replace(path, ":cluster_id", testClusterID, 1)
}

// TestClusterOptionsBodyCoversEveryProxmoxProperty is the assertion that makes this endpoint's
// declaration worth having. The handler bound proxmox.UpdateClusterOptionsParams directly, so a key the
// struct did not name was silently dropped and the caller got a 200 for a save that changed nothing. The
// schema closes the set, which only helps if it declares EVERY field the struct forwards (a missing one
// turns a working save into "unknown parameter"). The want list is derived from the struct's own json tags,
// so adding a field to the struct without declaring it fails the build rather than shipping a
// silently-dropped parameter.
func TestClusterOptionsBodyCoversEveryProxmoxProperty(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/options")

	want := proxmoxJSONTags(t, proxmox.UpdateClusterOptionsParams{})
	got := make([]string, 0, len(e.Parameters))
	for name := range e.Parameters {
		if name == "cluster_id" {
			continue // the path parameter, not a Proxmox property
		}
		got = append(got, name)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("the options body declares %v\nbut proxmox.UpdateClusterOptionsParams forwards %v", got, want)
	}

	// Every one of them is optional: this is a partial update, and the
	// handler never required any of them.
	for name, prop := range e.Parameters {
		if name == "cluster_id" {
			continue
		}
		if !prop.Optional {
			t.Errorf("%q is required; PUT /options has always been a partial update", name)
		}
	}
}

// TestClusterOptionsAcceptsTheOptionsTabPayload is the compatibility
// assertion for this domain: the exact shape ClusterOptionsTab sends,
// including the hyphenated keys and the `delete` list it uses to clear a
// field (Proxmox 500s on an empty form value for most of these, so an
// empty string is NOT how the UI clears one).
func TestClusterOptionsAcceptsTheOptionsTabPayload(t *testing.T) {
	const path = clusterScope + "/options"
	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, path, cap))

	body := `{"console":"xtermjs","keyboard":"en-us","language":"en","email_from":"noreply@example.com",` +
		`"http_proxy":"","mac_prefix":"","fencing":"watchdog","max_workers":8,` +
		`"migration":"type=secure","ha":"shutdown_policy=migrate","crs":"ha=basic",` +
		`"bwlimit":"migration=100000","next-id":"lower=100,upper=1000",` +
		`"delete":"http_proxy,mac_prefix,max_workers"}`
	status, env := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(path), body))
	if status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204 — this is the shape the options tab sends", status, env.Message)
	}
	if got := cap.params.String("next-id"); got != "lower=100,upper=1000" {
		t.Errorf("next-id = %q; the hyphenated Proxmox spelling has to survive", got)
	}
	if got := cap.params.String("delete"); got != "http_proxy,mac_prefix,max_workers" {
		t.Errorf("delete = %q, want the clear list to reach the handler", got)
	}
	if value, supplied := cap.params.OptInt("max_workers"); !supplied || value != 8 {
		t.Errorf("max_workers read back as (%d, supplied=%v)", value, supplied)
	}
}

// Proxmox's max_workers minimum is 1 and 0 is a 400, so the route refuses 0.
func TestClusterOptionsMaxWorkersZeroRefused(t *testing.T) {
	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, clusterScope+"/options", cap))
	if status, _ := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(clusterScope+"/options"), `{"max_workers":0}`)); status != fiber.StatusBadRequest || cap.called {
		t.Errorf("max_workers:0 = status %d, handler ran %v; want 400 and not run", status, cap.called)
	}
}

// TestClusterOptionsKeepTheirTriState pins the *string semantics the bound
// struct had: an omitted key must NOT reach Proxmox, and an empty one must.
// Folding the two together would either send every property on every save
// or make clearing one impossible.
func TestClusterOptionsKeepTheirTriState(t *testing.T) {
	const path = clusterScope + "/options"

	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, path, cap))
	if status, env := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(path), `{"console":""}`)); status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204", status, env.Message)
	}
	if value, supplied := cap.params.OptString("console"); !supplied || value != "" {
		t.Errorf("an explicit console:\"\" read back as (%q, supplied=%v)", value, supplied)
	}
	if _, supplied := cap.params.OptString("keyboard"); supplied {
		t.Error("keyboard reads as supplied on a body that omitted it; UpdateOptions would send it to Proxmox")
	}

	// And an empty body is a real request — "change nothing".
	cap = &capture{}
	app = newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, path, cap))
	if status, env := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(path), `{}`)); status != fiber.StatusNoContent {
		t.Errorf("empty body: status = %d (%q), want 204", status, env.Message)
	}
}

// TestClusterOptionsRejectsAMisspelledKey is the other half of closing the
// parameter set: the failure mode the bound struct had was silence.
func TestClusterOptionsRejectsAMisspelledKey(t *testing.T) {
	for _, tt := range []struct{ path, body, field string }{
		// "registered_tags" is the /tags spelling; on /options the property
		// is hyphenated, and sending the wrong one used to do nothing.
		{clusterScope + "/options", `{"registered_tags":"a;b"}`, "registered_tags:"},
		{clusterScope + "/options", `{"max_wrokers":4}`, "max_wrokers:"},
		// And the mirror image on /tags, where the hyphenated spelling is
		// the wrong one.
		{clusterScope + "/tags", `{"registered-tags":"a;b"}`, "registered-tags:"},
	} {
		t.Run(tt.path+" "+tt.field, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, tt.path, cap))
			status, env := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(tt.path), tt.body))
			if status != fiber.StatusBadRequest {
				t.Fatalf("status = %d (%q), want 400", status, env.Message)
			}
			if !strings.HasPrefix(env.Message, tt.field) {
				t.Errorf("message = %q, want it to start with %q", env.Message, tt.field)
			}
			if cap.called {
				t.Error("the handler ran for a request the schema rejected")
			}
		})
	}
}

// TestClusterDescriptionClearsOnAnOmittedKey pins the one place in this
// domain where an omitted parameter is NOT "leave it alone".
//
// UpdateDescription bound a plain string and took its address
// unconditionally, so a body with no description cleared it. The schema's
// Default of "" states that rather than changing it — declaring the
// parameter required would 400 a request that used to work.
func TestClusterDescriptionClearsOnAnOmittedKey(t *testing.T) {
	const path = clusterScope + "/description"
	if got := declaredEndpoint(t, fiber.MethodPut, path).Parameters["description"].Default; got != "" {
		t.Errorf("description default = %#v, want the empty string the handler already applied", got)
	}

	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, path, cap))
	if status, env := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(path), `{}`)); status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204", status, env.Message)
	}
	if got := cap.params.String("description"); got != "" {
		t.Errorf("description = %q, want \"\"", got)
	}

	cap = &capture{}
	app = newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, path, cap))
	body := `{"description":"Primary datacenter"}`
	if status, env := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(path), body)); status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204", status, env.Message)
	}
	if got := cap.params.String("description"); got != "Primary datacenter" {
		t.Errorf("description = %q, want it carried through", got)
	}
}

// TestClusterDescriptionTakesProxmoxsLimit: Proxmox's datacenter notes hold up
// to 64 KiB; both routes that write them used to stop at 8 KiB.
func TestClusterDescriptionTakesProxmoxsLimit(t *testing.T) {
	t.Parallel()
	for _, path := range []string{clusterScope + "/description", clusterScope + "/options"} {
		for _, tc := range []struct {
			size int
			want int
		}{{9000, fiber.StatusNoContent}, {65536, fiber.StatusNoContent}, {65537, fiber.StatusBadRequest}} {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeClusterOptionsEndpoint(t, fiber.MethodPut, path, cap))
			body := `{"description":"` + strings.Repeat("x", tc.size) + `"}`
			if status, env := send(t, app, jsonRequest(http.MethodPut, clusterOptionsRoute(path), body)); status != tc.want {
				t.Errorf("PUT %s with %d characters: status = %d (%q), want %d", path, tc.size, status, env.Message, tc.want)
			}
		}
	}
}

// TestClusterNotesPveproxyBodyLimitIs413: before PVE 8.4 pveproxy refuses a body over 64 KiB
// once encoded with a 501 "for data too large"; a note inside the declared bound can be that
// long. It is the caller's own request, so a 413 and not a gateway failure.
func TestClusterNotesPveproxyBodyLimitIs413(t *testing.T) {
	t.Parallel()
	h := handlers.NewClusterOptionsHandler(db.New(&haCreateDBTX{}), haCreateEncKey, nil)
	for _, tc := range []struct {
		path string
		call func(fiber.Ctx, *apischema.Params) error
	}{
		{clusterScope + "/description", h.UpdateDescription},
		{clusterScope + "/options", h.UpdateOptions},
	} {
		pve := &haCreatePVE{replies: map[string]string{"PUT /api2/json/cluster/options": "toolarge"}}
		e := declaredEndpoint(t, fiber.MethodPut, tc.path)
		e.Handler = tc.call
		app := newHAStandInApp(t, e, pve, &haCreateDBTX{}, map[string]bool{"manage:cluster": true})
		req := jsonRequest(http.MethodPut, "/api/v1/clusters/"+testClusterID+strings.TrimPrefix(tc.path, clusterScope),
			`{"description":"`+strings.Repeat("\\n", 20000)+`"}`)
		req.Header.Set("X-Test-User", "yes")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != fiber.StatusRequestEntityTooLarge {
			t.Errorf("PUT %s: status = %d, want 413", tc.path, resp.StatusCode)
		}
	}
}

// TestClusterOptionsRouteIsGatedByItsDeclaration proves the permission the
// declaration states is the permission the route enforces, end to end.
//
// It is run against PUT /options, the most consequential of the nine: one
// write here changes migration, HA and fencing policy for the whole
// datacenter.
func TestClusterOptionsRouteIsGatedByItsDeclaration(t *testing.T) {
	const path = clusterScope + "/options"
	e := declaredEndpoint(t, fiber.MethodPut, path)
	if e.Permissions.Describe() != "manage:cluster" {
		t.Fatalf("PUT /options declares %q, want manage:cluster", e.Permissions.Describe())
	}

	cap := &capture{}
	gated := e
	gated.Handler = cap.handler()
	target := clusterOptionsRoute(path)

	t.Run("a caller holding only view:cluster is refused", func(t *testing.T) {
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:cluster": true}), gated)
		status, _ := send(t, app, authedRequest(http.MethodPut, target))
		if status != fiber.StatusForbidden {
			t.Fatalf("status = %d, want 403", status)
		}
		if cap.called {
			t.Error("the handler ran for a caller without the declared permission")
		}
	})

	t.Run("a caller holding manage:cluster gets through", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"manage:cluster": true}), gated)
		status, env := send(t, app, authedRequest(http.MethodPut, target))
		if status != fiber.StatusNoContent {
			t.Fatalf("status = %d (%q), want 204", status, env.Message)
		}
		if !cap.called {
			t.Error("the handler did not run for a caller holding the declared permission")
		}
	})

	t.Run("an anonymous caller is refused before the gate", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"manage:cluster": true}), gated)
		status, _ := send(t, app, httptest.NewRequest(http.MethodPut, target, nil))
		if status != fiber.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", status)
		}
		if cap.called {
			t.Error("the handler ran for a request carrying no session")
		}
	})
}

// TestEveryClusterOptionsEndpointIsDocumented holds the declarations to
// the standard that makes this whole effort worth doing.
func TestEveryClusterOptionsEndpointIsDocumented(t *testing.T) {
	for key, e := range declaredClusterOptionsEndpoints(t) {
		if err := e.Parameters.Compile(); err != nil {
			t.Errorf("%s: %v", key, err)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s has no description", key)
		}
		if e.Group != "Clusters" {
			t.Errorf("%s is in group %q, want Clusters", key, e.Group)
		}
		for name, prop := range e.Parameters {
			if strings.TrimSpace(prop.Description) == "" {
				t.Errorf("%s: parameter %q has no description", key, name)
			}
		}
	}
}

// A Viewer (view:cluster) reads the options without http_proxy's credentials
// and without the datacenter's notes; a manager, who edits both, gets them as
// Proxmox holds them.
func TestGetClusterOptionsMasksProxyCredentialsForViewers(t *testing.T) {
	t.Parallel()
	const proxy = "http://user:secret@192.0.2.40:3128/"
	const notes = "backup key: hunter2"
	const otherClusterID = "9f2504e0-4f89-11d3-9a0c-0305e82c3309"
	const digest = "0123456789abcdef"
	for _, tt := range []struct {
		name      string
		grants    map[string]bool
		want      string
		wantNotes string
	}{
		{"viewer", map[string]bool{"view:cluster": true}, "http://(set)@192.0.2.40:3128/", ""},
		{"manage on another cluster", map[string]bool{"view:cluster": true, "manage:cluster@" + otherClusterID: true}, "http://(set)@192.0.2.40:3128/", ""},
		{"manager", map[string]bool{"view:cluster": true, "manage:cluster": true}, proxy, notes},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &haCreatePVE{replies: map[string]string{
				"GET /api2/json/cluster/options": `{"http_proxy":"` + proxy + `","description":"` + notes + `","digest":"` + digest + `"}`,
			}}
			e := declaredEndpoint(t, fiber.MethodGet, clusterScope+"/options")
			e.Handler = handlers.NewClusterOptionsHandler(db.New(&haCreateDBTX{}), haCreateEncKey, nil).GetOptions
			app := newHAStandInApp(t, e, pve, &haCreateDBTX{}, tt.grants)
			resp, err := app.Test(authedRequest(http.MethodGet, "/api/v1/clusters/"+testClusterID+"/options"))
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer resp.Body.Close()
			var got struct {
				HTTPProxy   string `json:"http_proxy"`
				Description string `json:"description"`
				Digest      string `json:"digest"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.Digest != "" {
				t.Fatalf("digest = %q, want it withheld", got.Digest)
			}
			if got.HTTPProxy != tt.want {
				t.Fatalf("http_proxy = %q, want %q", got.HTTPProxy, tt.want)
			}
			if got.Description != tt.wantNotes {
				t.Fatalf("description = %q, want %q", got.Description, tt.wantNotes)
			}
		})
	}
}

// A masked http_proxy saved back would overwrite the real credential.
func TestPutClusterOptionsRefusesMaskedProxy(t *testing.T) {
	t.Parallel()
	for _, proxy := range []string{"(set)", "http://(set)@192.0.2.40:3128/"} {
		pve := &haCreatePVE{}
		e := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/options")
		e.Handler = handlers.NewClusterOptionsHandler(db.New(&haCreateDBTX{}), haCreateEncKey, nil).UpdateOptions
		app := newHAStandInApp(t, e, pve, &haCreateDBTX{}, map[string]bool{"manage:cluster": true})
		req := authedRequest(http.MethodPut, "/api/v1/clusters/"+testClusterID+"/options")
		req.Header.Set("Content-Type", "application/json")
		req.Body = io.NopCloser(strings.NewReader(`{"http_proxy":"` + proxy + `"}`))
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("PUT http_proxy=%q: status %d, want 400", proxy, resp.StatusCode)
		}
		if len(pve.seen) != 0 {
			t.Fatalf("the refused write still reached Proxmox: %+v", pve.seen)
		}
	}
}

// Six datacenter options Proxmox has reach its form as sent, the audit row naming each but
// never holding its value (a consent text or an origin is the operator's text). migration_type
// is no Proxmox option and failed the whole save there: it is refused before any request.
func TestPutClusterOptionsForwardsEveryDatacenterOption(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ key, value string }{
		{"replication", "type=secure,network=192.0.2.0/24"},
		{"u2f", "appid=https://pve.example.com"},
		{"webauthn", "rp=pve.example.com,origin=https://pve.example.com:8006,id=pve.example.com"},
		{"token-policy", "require-expiry=1,max-lifetime=2592000"},
		{"consent-text", "aHogY29uc2VudA=="},
		{"location", "latitude=12.5,longitude=-45.25,name=Site A"},
		{"migration_type", "secure"},
	} {
		t.Run(tt.key, func(t *testing.T) {
			t.Parallel()
			pve, dbtx := &haCreatePVE{}, &haCreateDBTX{}
			e := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/options")
			e.Handler = handlers.NewClusterOptionsHandler(db.New(dbtx), haCreateEncKey, nil).UpdateOptions
			app := newHAStandInApp(t, e, pve, dbtx, map[string]bool{"manage:cluster": true})
			body, _ := json.Marshal(map[string]string{tt.key: tt.value})
			req := jsonRequest(http.MethodPut, clusterOptionsRoute(clusterScope+"/options"), string(body))
			req.Header.Set("X-Test-User", "yes")
			status, env := send(t, app, req)
			pve.mu.Lock()
			defer pve.mu.Unlock()
			if tt.key == "migration_type" {
				if status != fiber.StatusBadRequest || len(pve.seen) != 0 {
					t.Fatalf("status %d (%q), Proxmox saw %+v; want 400 and nothing sent", status, env.Message, pve.seen)
				}
				return
			}
			if status != fiber.StatusOK {
				t.Fatalf("status = %d (%q), want 200", status, env.Message)
			}
			var puts []url.Values
			for _, r := range pve.seen {
				if r.method == http.MethodPut {
					puts = append(puts, r.form)
				}
			}
			if len(puts) != 1 || len(puts[0]) != 1 || puts[0].Get(tt.key) != tt.value {
				t.Fatalf("Proxmox's PUTs = %v, want one with only %s=%q", puts, tt.key, tt.value)
			}
			dbtx.mu.Lock()
			defer dbtx.mu.Unlock()
			if len(dbtx.audits) != 1 {
				t.Fatalf("%d audit rows, want 1", len(dbtx.audits))
			}
			details, _ := dbtx.audits[0][5].(json.RawMessage)
			if !strings.Contains(string(details), `"settings":["`+tt.key+`"]`) || strings.Contains(string(details), tt.value) {
				t.Errorf("audit details = %s, want the name %s and not its value", details, tt.key)
			}
		})
	}
}

// PUT /tags reaches Proxmox with the delete list and the hyphenated names, and only the
// tag options can be cleared through it (the rest are /options').
func TestClusterTagsDeleteReachesProxmox(t *testing.T) {
	for _, tt := range []struct {
		name, body, wantDelete string
		wantStatus             int
	}{
		{"clears both", `{"delete":"registered-tags,user-tag-access"}`, "registered-tags,user-tag-access", fiber.StatusOK},
		{"another option is refused", `{"delete":"crs"}`, "", fiber.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pve, dbtx := &haCreatePVE{}, &haCreateDBTX{}
			e := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/tags")
			e.Handler = handlers.NewClusterOptionsHandler(db.New(dbtx), haCreateEncKey, nil).UpdateTags
			app := newHAStandInApp(t, e, pve, dbtx, map[string]bool{"manage:cluster": true})
			req := jsonRequest(http.MethodPut, clusterOptionsRoute(clusterScope+"/tags"), tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != tt.wantStatus {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.wantStatus)
			}
			pve.mu.Lock()
			defer pve.mu.Unlock()
			if tt.wantDelete == "" {
				if len(pve.seen) != 0 {
					t.Fatalf("a refused request still reached Proxmox: %+v", pve.seen)
				}
				return
			}
			if len(pve.seen) != 1 || pve.seen[0].method != http.MethodPut || pve.seen[0].form.Get("delete") != tt.wantDelete {
				t.Errorf("Proxmox saw %+v, want one PUT with delete=%q", pve.seen, tt.wantDelete)
			}
		})
	}
}
