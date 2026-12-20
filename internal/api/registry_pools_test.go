package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// poolRouteCount is how many endpoints registerPoolEndpoints declares. The
// pool LISTING is VMHandler's and is counted under vmRouteCount. Four path-id
// routes (poolLegacyRouteCount) plus the three parameter-id routes of /pool.
const (
	poolRouteCount       = 7
	poolLegacyRouteCount = 4
)

// poolLegacyPermissions is the permission each handler checked with a
// hand-placed requireClusterPerm call BEFORE Phase 6j, transcribed from
// `git show HEAD:internal/api/handlers/pools.go` at commit eaeafa7 — four
// handlers, four calls, every one cluster-scoped on the "pool" resource.
var poolLegacyPermissions = map[string]string{
	"POST /api/v1/clusters/:cluster_id/pools":            "manage:pool",
	"GET /api/v1/clusters/:cluster_id/pools/:pool_id":    "view:pool",
	"PUT /api/v1/clusters/:cluster_id/pools/:pool_id":    "manage:pool",
	"DELETE /api/v1/clusters/:cluster_id/pools/:pool_id": "manage:pool",
}

func declaredPoolEndpoints(t *testing.T) map[string]Endpoint {
	t.Helper()
	return declaredEndpointsWhere(t, keyedIn(poolLegacyPermissions))
}

// TestPoolRoutesDeclareTheSamePermissionTheyEnforced is the tally that makes
// deleting four requireClusterPerm calls a refactor rather than a change.
func TestPoolRoutesDeclareTheSamePermissionTheyEnforced(t *testing.T) {
	declared := declaredPoolEndpoints(t)
	if len(declared) != poolLegacyRouteCount {
		t.Fatalf("the registry declares %d pool routes, want %d", len(declared), poolLegacyRouteCount)
	}
	if len(poolLegacyPermissions) != poolLegacyRouteCount {
		t.Fatalf("poolLegacyPermissions has %d entries, want %d", len(poolLegacyPermissions), poolLegacyRouteCount)
	}

	var view, manage int
	for key, want := range poolLegacyPermissions {
		switch want {
		case "view:pool":
			view++
		case "manage:pool":
			manage++
		}
		e, ok := declared[key]
		if !ok {
			t.Errorf("%s was gated %s before the migration but is not declared in the registry", key, want)
			continue
		}
		if e.Permissions.Check == nil {
			t.Errorf("%s declares %q rather than a Check", key, e.Permissions.Describe())
			continue
		}
		if got := e.Permissions.Describe(); got != want {
			t.Errorf("%s declares %q but the handler enforced %q before the migration", key, got, want)
		}
		if e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s is %s-scoped; requireClusterPerm resolved the cluster from the path", key, e.Permissions.Check.Scope)
		}
	}
	if view != 1 || manage != 3 {
		t.Errorf("the tally splits %d view:pool / %d manage:pool, want 1 / 3", view, manage)
	}
}

// TestPoolIDIsLooserThanConfigID is the compatibility assertion this domain needed a decision about. A
// pool created outside Nexara can be named in ways pve-configid refuses (a leading digit, a dot), and
// tightening the PATH parameter would make an existing pool unmanageable through this API (the trap
// snapshotNameParam documents). The accepted set is pve-poolid's segment charset, [A-Za-z0-9._-]+, read
// off verify_poolname in pve-access-control, not guessed: a leading DASH was once pinned here as a 400 and
// is valid, the invented strictness this test exists to prevent. Refused: a character outside the charset;
// NESTING ("infra/prod" is valid upstream but a slash cannot survive a path segment, see poolIDParam); and
// a name that is EXACTLY "." or "..", which TestPoolTraversalIsRefusedAtTheRoute asserts the handler never
// ran for. The dotted rows are the other half of that carve-out: a dot INSIDE a name, or two leading
// dots, is an ordinary pool name, and the tempting one-branch rule accepts ".hidden" and refuses "..archive".
func TestPoolIDIsLooserThanConfigID(t *testing.T) {
	const path = clusterScope + "/pools/:pool_id"
	prop := declaredEndpoint(t, fiber.MethodDelete, path).Parameters["pool_id"]
	if prop.Format != "" {
		t.Fatalf("pool_id declares format %q; pve-configid refuses a leading digit and a dot, which a "+
			"pool created outside Nexara may carry — and an unaddressable pool cannot be deleted", prop.Format)
	}

	for _, tt := range []struct {
		id   string
		want int
	}{
		{"Pool-01", fiber.StatusNoContent},
		{"01.pool", fiber.StatusNoContent},
		{"p", fiber.StatusNoContent},             // one character: pve-configid demands two
		{"db", fiber.StatusNoContent},            // two, the length the dot carve-out splits on
		{"-leading-dash", fiber.StatusNoContent}, // valid to verify_poolname
		{".hidden", fiber.StatusNoContent},       // ditto
		{".a", fiber.StatusNoContent},            // a leading dot at the shortest length that is not "."
		{"..archive", fiber.StatusNoContent},     // two leading dots; not "..", so nothing normalises it
		{"...", fiber.StatusNoContent},           // ditto, and the shape the naive one-branch regex breaks
		{"pool@name", fiber.StatusBadRequest},    // "@" is outside the charset
		// 404, not 400, and the difference is the point: a slash or an
		// empty segment does not match the ROUTE, so the request never
		// reaches the parameter schema. A nested pool id is unaddressable
		// here no matter what pattern this parameter carries.
		{"infra/prod", fiber.StatusNotFound},
		{"", fiber.StatusNotFound},
	} {
		cap := &capture{}
		e := declaredEndpoint(t, fiber.MethodDelete, path)
		e.Handler = cap.handler()
		e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), e)

		target := strings.NewReplacer(":cluster_id", testClusterID, ":pool_id", tt.id).Replace(path)
		status, env := send(t, app, httptest.NewRequest(http.MethodDelete, target, nil))
		if status != tt.want {
			t.Errorf("pool id %q: status = %d (%q), want %d", tt.id, status, env.Message, tt.want)
		}
	}
}

// TestPoolTraversalIsRefusedAtTheRoute proves no "." or ".." pool id, raw or escaped, reaches the pool
// handler on a real request. Since v3.6 Fiber removes the dot segment before it routes, so none of them
// is a pool id at all: the path is the pool collection's or the cluster's, with a trailing slash, which
// this one-route app answers 404 and the assembled server's trailing-slash refusal answers 400 for a write
// (TestAnUnresolvedDotSegmentNeverReachesThePoolOrTheCluster). The pool_id rule that refuses the pair stays
// a second layer, as proxmox.validatePathSegment is a third.
func TestPoolTraversalIsRefusedAtTheRoute(t *testing.T) {
	const path = clusterScope + "/pools/:pool_id"

	for _, id := range []string{".", "..", "%2e", "%2e%2e"} {
		cap := &capture{}
		e := declaredEndpoint(t, fiber.MethodDelete, path)
		e.Handler = cap.handler()
		e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), e)

		target := pathPrefix + "clusters/" + testClusterID + "/pools/" + id
		status, env := send(t, app, httptest.NewRequest(http.MethodDelete, target, nil))
		if status != fiber.StatusNotFound {
			t.Errorf("pool id %q: status = %d (%q), want 404: the router removes the segment", id, status, env.Message)
		}
		if cap.called {
			t.Errorf("pool id %q: the handler ran for a relative segment", id)
		}
	}
}

// TestPoolCreateAcceptsANestedID is the counterpart to the 404 rows above.
// A nested pool id is unreachable as a path segment, but CREATING one is a
// plain form field to Proxmox, so the create body must not inherit the
// path parameter's no-slash restriction.
//
// It is asserted separately from TestPoolIDIsLooserThanConfigID because
// the two parameters are now different declarations for a reason, and a
// test that walked "every pool id parameter" would have to pick one rule
// and would quietly re-merge them.
func TestPoolCreateAcceptsANestedID(t *testing.T) {
	const path = clusterScope + "/pools"
	target := strings.NewReplacer(":cluster_id", testClusterID).Replace(path)

	for _, tt := range []struct {
		id   string
		want int
	}{
		{"prod01", fiber.StatusNoContent},
		{"infra/prod", fiber.StatusNoContent},    // two levels
		{"infra/prod/db", fiber.StatusNoContent}, // three, pve-poolid's max
		{"a/b/c/d", fiber.StatusBadRequest},      // four
		{"infra//prod", fiber.StatusBadRequest},  // empty segment
		{"infra/prod/", fiber.StatusBadRequest},  // trailing separator
		{"pool@name", fiber.StatusBadRequest},    // outside the charset
	} {
		cap := &capture{}
		e := declaredEndpoint(t, fiber.MethodPost, path)
		e.Handler = cap.handler()
		e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), e)

		body := `{"poolid":"` + tt.id + `"}`
		status, env := send(t, app, jsonRequest(http.MethodPost, target, body))
		if status != tt.want {
			t.Errorf("poolid %q: status = %d (%q), want %d", tt.id, status, env.Message, tt.want)
			continue
		}
		if tt.want == fiber.StatusNoContent && cap.params.String("poolid") != tt.id {
			t.Errorf("poolid %q reached the handler as %q", tt.id, cap.params.String("poolid"))
		}
	}
}

// TestPoolCreateRefusesADotSegmentID pins the create side's refusal of the two ids no browser can address,
// on a real request, before the handler runs, as a 400 naming the parameter, and that everything else a
// pool id may be still reaches the handler untouched: a nested id, a leading dot or dash, dots inside a
// name, and a nested id whose segments are dots (which pve-poolid-new admits on purpose). The precondition
// makes the refusal Nexara's rather than a restatement of Proxmox's: pve-poolid admits both ids, so this
// route accepted them before, and a Proxmox predating pve-manager 7eadbed6 would too.
func TestPoolCreateRefusesADotSegmentID(t *testing.T) {
	const path = clusterScope + "/pools"
	target := strings.NewReplacer(":cluster_id", testClusterID).Replace(path)

	loose := apischema.Properties{"poolid": {Type: apischema.String, Pattern: apischema.Rule("pve-poolid")}}
	for _, id := range []string{".", ".."} {
		if _, err := loose.Validate(map[string]any{"poolid": id}); err != nil {
			t.Fatalf("precondition: pve-poolid refuses %q (%v), so refusing it here would be Proxmox's rule, "+
				"not a Nexara restriction", id, err)
		}
	}

	for _, tt := range []struct {
		id      string
		refused bool
	}{
		{".", true},
		{"..", true},
		{"infra/prod", false},
		{".x", false},
		{"-x", false},
		{"..archive", false},
		{"...", false},
		{"a/..", false},
		{"./b", false},
	} {
		cap := &capture{}
		e := declaredEndpoint(t, fiber.MethodPost, path)
		e.Handler = cap.handler()
		e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), e)

		body, err := json.Marshal(map[string]string{"poolid": tt.id})
		if err != nil {
			t.Fatalf("encoding body for %q: %v", tt.id, err)
		}
		status, env := send(t, app, jsonRequest(http.MethodPost, target, string(body)))
		if tt.refused {
			if status != fiber.StatusBadRequest || env.Error != "bad_request" || !strings.HasPrefix(env.Message, "poolid: ") {
				t.Errorf("poolid %q: answered %d %+v, want a 400 naming poolid", tt.id, status, env)
			}
			if cap.called {
				t.Errorf("poolid %q: the handler ran; the refusal has to come from the declaration", tt.id)
			}
			continue
		}
		if status != fiber.StatusNoContent || !cap.called || cap.params.String("poolid") != tt.id {
			t.Errorf("poolid %q: answered %d %+v and reached the handler as %v, want it passed through",
				tt.id, status, env, cap.called)
		}
	}
}

// TestPoolUpdateCommentStaysTristate pins the absent-versus-empty distinction
// the handler forwards as a *string.
//
// Omitting `comment` must leave the stored one alone; sending it empty must
// clear it. The handler's p.OptString read keeps the two apart whatever the
// declaration says (apischema.Property.Default), so the declaration check
// below is about the docs, and the requests after it pin the distinction.
func TestPoolUpdateCommentStaysTristate(t *testing.T) {
	const path = clusterScope + "/pools/:pool_id"
	prop := declaredEndpoint(t, fiber.MethodPut, path).Parameters["comment"]
	if !prop.Optional {
		t.Error("comment is required; the edit dialog saves without it")
	}
	if prop.Default != nil {
		t.Errorf("comment declares default %#v; an omitted comment is left alone, and a default "+
			"would document it as written", prop.Default)
	}

	target := strings.NewReplacer(":cluster_id", testClusterID, ":pool_id", "pool01").Replace(path)
	for _, tt := range []struct {
		body     string
		supplied bool
		value    string
	}{
		{body: `{}`, supplied: false},
		{body: `{"comment":""}`, supplied: true, value: ""},
		{body: `{"comment":"nightly"}`, supplied: true, value: "nightly"},
	} {
		cap := &capture{}
		e := declaredEndpoint(t, fiber.MethodPut, path)
		e.Handler = cap.handler()
		e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), e)

		status, env := send(t, app, jsonRequest(http.MethodPut, target, tt.body))
		if status != fiber.StatusNoContent {
			t.Fatalf("body %s: status = %d (%q), want 204", tt.body, status, env.Message)
		}
		value, supplied := cap.params.OptString("comment")
		if supplied != tt.supplied || (tt.supplied && value != tt.value) {
			t.Errorf("body %s: comment read back as (%q, supplied=%v), want (%q, %v)",
				tt.body, value, supplied, tt.value, tt.supplied)
		}
	}
}

// TestEveryPoolEndpointIsDocumented holds the declarations to the standard that
// makes this whole effort worth doing.
func TestEveryPoolEndpointIsDocumented(t *testing.T) {
	for key, e := range declaredPoolEndpoints(t) {
		if err := e.Parameters.Compile(); err != nil {
			t.Errorf("%s: %v", key, err)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s has no description", key)
		}
		if e.Group != "Virtual Machines" {
			t.Errorf("%s is in group %q, want Virtual Machines — the section the pool listing already sits in",
				key, e.Group)
		}
		names := pathParamNames(e.Path)
		if len(names) == 0 || names[0] != "cluster_id" {
			t.Errorf("%s has path parameters %v; :cluster_id must be the first", key, names)
		}
		for name, prop := range e.Parameters {
			if strings.TrimSpace(prop.Description) == "" {
				t.Errorf("%s: parameter %q has no description", key, name)
			}
		}
	}
}

// TestPoolDeleteAnswersEverySpellingOfAPoolID drives DELETE .../pools/:pool_id through the server's
// middleware, the real pool handler and Proxmox client, and records what each spelling of the id answers
// and what reaches Proxmox, now that Fiber v3.6 normalizes the path before it routes. pveproxy takes "."
// and ".." literally, so no dot segment may reach it. "%41" reaches it as the "A" it is equivalent to
// (RFC 3986 §6.2.2): the normalization the operator accepted, not a new name.
func TestPoolDeleteAnswersEverySpellingOfAPoolID(t *testing.T) {
	for _, tt := range []struct {
		segment string
		status  int
		refusal string // a prefix of the refusal's message
		pve     string // what the stand-in Proxmox was sent; "" for nothing
	}{
		// No version stored, and none read back: the 8.1 query form, where the id is not a path segment.
		{"pool01", fiber.StatusOK, "", "GET /api2/json/version, DELETE /api2/json/pools"},
		{"..", fiber.StatusBadRequest, trailingSlashRefusal, ""}, // the cluster's path, with its slash
		{".", fiber.StatusBadRequest, trailingSlashRefusal, ""},  // the collection's path, ditto
		{"%2e%2e", fiber.StatusBadRequest, trailingSlashRefusal, ""},
		{"%2E%2E", fiber.StatusBadRequest, trailingSlashRefusal, ""},
		{"%252e%252e", fiber.StatusBadRequest, "pool_id: ", ""}, // "%2e%2e" to the rule, which admits no "%"
		{"a%2fb", fiber.StatusBadRequest, "pool_id: ", ""},      // kept encoded, as "a%2Fb"
		{"%41", fiber.StatusOK, "", "GET /api2/json/version, DELETE /api2/json/pools"},
		{"pool01.", fiber.StatusOK, "", "GET /api2/json/version, DELETE /api2/json/pools"},
	} {
		t.Run(tt.segment, func(t *testing.T) {
			// The handler needs the stand-in database newClusterDeleteApp builds.
			var pools *handlers.PoolHandler
			pe := declaredEndpoint(t, fiber.MethodDelete, clusterScope+"/pools/:pool_id")
			pe.Handler = func(c fiber.Ctx, p *apischema.Params) error { return pools.DeletePool(c, p) }
			app, store, pve := newClusterDeleteApp(t, clusterDeleteFixture{name: "cluster01", extra: []Endpoint{pe}})
			pools = handlers.NewPoolHandler(db.New(store), clusterDeleteEncKey, nil)

			target := pathPrefix + "clusters/" + testClusterID + "/pools/" + tt.segment
			req := authedRequest(http.MethodDelete, target)
			if req.URL.EscapedPath() != target {
				t.Fatalf("the request would go out as %q, not %q", req.URL.EscapedPath(), target)
			}
			status, env := send(t, app, req)
			if deleted, _ := store.state(); deleted {
				t.Fatal("the cluster was deleted")
			}
			if status != tt.status || !strings.HasPrefix(env.Message, tt.refusal) {
				t.Errorf("status %d %q, want %d %q", status, env.Message, tt.status, tt.refusal)
			}
			if got := strings.Join(pve.lines(), ", "); got != tt.pve {
				t.Errorf("Proxmox was sent %q, want %q", got, tt.pve)
			}
		})
	}
}

// TestPoolUpdateMovesAGuestFromAnotherPool: the Pools tab's Add sends allow-move, which reaches Proxmox
// from PVE 8.1 (an 8.0 cluster keeps Proxmox's refusal), and a guest it took out of another pool gets
// SetVMPool's set_pool row, which that pool's History lists and the observer reads as the guest leaving.
func TestPoolUpdateMovesAGuestFromAnotherPool(t *testing.T) {
	t.Parallel()
	cluster := uuid.MustParse(testClusterID)
	for _, tt := range []struct {
		version  string
		wantForm string
		moved    bool
	}{
		{"9.3", "/pools allow-move=1&poolid=pool02&vms=101", true},
		{"8.0", "/pools/pool02 vms=101", false},
	} {
		t.Run(tt.version, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var sent []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPut || !strings.HasPrefix(r.URL.Path, "/api2/json/pools") {
					return false
				}
				_ = r.ParseForm()
				mu.Lock()
				sent = append(sent, strings.TrimPrefix(r.URL.Path, "/api2/json")+" "+r.PostForm.Encode())
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":null}`))
				return true
			}}
			path := clusterScope + "/pools/:pool_id"
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:pool"), fiber.MethodPut, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewPoolHandler(q, backupRunEncKey, nil).UpdatePool
				})
			dbtx.lookups = map[string]any{
				"GetCluster":            db.Cluster{ID: cluster, PveVersion: tt.version},
				"GetVMByClusterAndVmid": db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, Vmid: 101, Pool: "pool01"},
			}
			dbtx.execs = []string{"UpdateVMPool"}
			req := httptest.NewRequest(http.MethodPut, strings.NewReplacer(":pool_id", "pool02").Replace(backupRoute(path)),
				strings.NewReader(`{"vms":"101","allow-move":true}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			mu.Lock()
			defer mu.Unlock()
			if want := []string{tt.wantForm}; status != http.StatusOK || !slices.Equal(sent, want) {
				t.Fatalf("answered %d %s after %v; want 200 after %v", status, body, sent, want)
			}
			var actions []string
			for _, a := range dbtx.decodedAudits(t) {
				actions = append(actions, a.resourceType+" "+a.action+" "+a.raw)
			}
			want := []string{`pool updated {"poolid":"pool02","vms":"101"}`}
			if tt.moved {
				want = append([]string{`vm set_pool {"new_pool":"pool02","old_pool":"pool01"}`}, want...)
			}
			if !slices.Equal(actions, want) || !slices.Equal(dbtx.executed, []string{"UpdateVMPool"}) {
				t.Errorf("audited %q and ran %v; want %q and UpdateVMPool", actions, dbtx.executed, want)
			}
		})
	}
}

// A cluster whose release Nexara has not stored yet (just added) is asked for it, so
// one before 8.1 gets the path form its pool calls need, not the 8.1 query form.
func TestPoolRoutesAskARelease(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ live, form, answer string }{
		{"8.0.4", "GET /pools/web", `{"data":{"poolid":"web"}}`},
		{"9.1.2", "GET /pools", `{"data":[{"poolid":"web"}]}`},
	} {
		t.Run(tt.live, func(t *testing.T) {
			t.Parallel()
			// Any call it is not told to answer fails the test.
			stub := &pve93Stub{answers: map[string]string{
				"GET /version": `{"data":{"version":"` + tt.live + `"}}`, tt.form: tt.answer}}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("view:pool"), http.MethodGet, clusterScope+"/pool",
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewPoolHandler(q, backupRunEncKey, nil).GetPool
				})
			dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID)}}
			if status, body := sendAs(t, app, http.MethodGet, backupRoute(clusterScope+"/pool")+"?pool_id=web", ""); status != http.StatusOK {
				t.Errorf("answered %d %s, want 200", status, body)
			}
		})
	}
}

// TestPoolRoutesCarryTheIDOutsideThePath: GET and DELETE .../pool?pool_id= and PUT .../pool (pool_id in
// the body) reach a nested or dotted pool through Proxmox's 8.1 query forms, and refuse an id that could
// name a parent, another pool or nothing (the route's pattern or the client's segment check) before Proxmox.
func TestPoolRoutesCarryTheIDOutsideThePath(t *testing.T) {
	t.Parallel()
	const path = clusterScope + "/pool"
	for _, tt := range []struct {
		method, id string
		status     int
		pve        string // what the stand-in Proxmox was sent; "" for nothing
	}{
		{http.MethodGet, "infra/prod", http.StatusOK, "GET /pools?poolid=infra%2Fprod"},
		{http.MethodGet, ".hidden", http.StatusOK, "GET /pools?poolid=.hidden"},
		{http.MethodDelete, "a/b", http.StatusOK, "DELETE /pools?poolid=a%2Fb"},
		{http.MethodPut, "a/b", http.StatusOK, "PUT /pools poolid=a%2Fb&vms=101"},
		{http.MethodGet, "..", http.StatusBadRequest, ""},
		{http.MethodDelete, "a/..", http.StatusBadRequest, ""},
		{http.MethodPut, "./b", http.StatusBadRequest, ""},
		{http.MethodGet, "a//b", http.StatusBadRequest, ""},
		{http.MethodGet, "/a", http.StatusBadRequest, ""},
		{http.MethodDelete, "a/", http.StatusBadRequest, ""},
		{http.MethodGet, "a/b/c/d", http.StatusBadRequest, ""},
	} {
		t.Run(tt.method+" "+tt.id, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var sent []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasPrefix(r.URL.Path, "/api2/json/pools") {
					return false
				}
				_ = r.ParseForm()
				line := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api2/json")
				if q := r.URL.RawQuery; q != "" {
					line += "?" + q
				}
				if f := r.PostForm.Encode(); f != "" {
					line += " " + f
				}
				mu.Lock()
				sent = append(sent, line)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"poolid":"` + tt.id + `"}]}`))
				return true
			}}
			app, dbtx := newPVEAppAs(t, pve, grantsOf("view:pool", "manage:pool"), tt.method, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					h := handlers.NewPoolHandler(q, backupRunEncKey, nil)
					return map[string]func(fiber.Ctx, *apischema.Params) error{
						http.MethodGet: h.GetPool, http.MethodPut: h.UpdatePool, http.MethodDelete: h.DeletePool,
					}[tt.method]
				})
			dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID), PveVersion: "9.3"}}
			target, body := backupRoute(path)+"?pool_id="+url.QueryEscape(tt.id), ""
			if tt.method == http.MethodPut {
				target, body = backupRoute(path), `{"pool_id":`+strconv.Quote(tt.id)+`,"vms":"101"}`
			}
			status, resp := sendAs(t, app, tt.method, target, body)
			mu.Lock()
			defer mu.Unlock()
			if got := strings.Join(sent, ", "); status != tt.status || got != tt.pve {
				t.Errorf("answered %d %s after %q; want %d after %q", status, resp, got, tt.status, tt.pve)
			}
		})
	}
}
