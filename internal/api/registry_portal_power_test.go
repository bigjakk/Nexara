package api

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// portalPowerRouteCount is how many endpoints registerPortalPowerEndpoints declares.
const portalPowerRouteCount = 4

// Every route here is gated on the portal permission of the machine in the path: no cluster is named.
var portalPowerRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/portal/machines/:machine_id/addresses":      "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/power/start":   "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/power/stop":    "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/power/restart": "a portal machine, gated by the caller's membership; names no cluster",
}

// Every route under /api/v1/portal/ refuses a request that is not an interactive session, from the
// path alone: the probe's handler checks nothing, so only the mount can be what stops the key.
// The same holds for each declared portal route, and for no route outside the prefix.
func TestGuard_EveryPortalPathRouteIsSessionOnly(t *testing.T) {
	t.Parallel()
	asKey := func(c fiber.Ctx) error {
		c.Locals("user_id", uuid.MustParse(testUserID))
		if c.Get("X-Test-API-Key") != "" {
			c.Locals(handlers.LocalsAuthMethod, handlers.AuthMethodAPIKey)
			c.Locals(handlers.LocalsAPIKeyID, uuid.New())
		} else {
			asSession(c)
		}
		return c.Next()
	}
	probe := func(path string) Endpoint {
		return Endpoint{
			Method: fiber.MethodGet, Path: path, Description: "A probe.", Group: "Test", Parameters: apischema.Properties{},
			Permissions: Permissions{SelfService: "test: the route's own checks are not what is under test"},
			Handler:     func(c fiber.Ctx, _ *apischema.Params) error { return c.SendStatus(http.StatusNoContent) },
		}
	}
	declared := sharedRouteStub(t).registry.Endpoints()
	reg := NewRegistry()
	reg.Register(probe(portalPathPrefix + "probe"))
	reg.Register(probe(pathPrefix + "Portal/probe-case"))
	reg.Register(probe(pathPrefix + "portal"))
	reg.Register(probe(pathPrefix + "probe-outside"))
	var portalRoutes []Endpoint
	for _, e := range declared {
		// This guard's own rule, not the gate's predicate: folded case, the bare prefix, or the Portal kind.
		folded := strings.ToLower(strings.TrimRight(e.Path, "/"))
		if folded == "/api/v1/portal" || strings.HasPrefix(folded, "/api/v1/portal/") || e.Permissions.Portal != "" {
			portalRoutes = append(portalRoutes, e)
			reg.Register(e)
		}
	}
	if len(portalRoutes) == 0 {
		t.Fatal("no declared route under /api/v1/portal/, so this guard checked nothing")
	}
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	mountRegistry(app, reg, asKey, everyNodeIsAMember(), everySessionIsLive())

	status := func(method, path string, key bool) int {
		req := authedRequest(method, strings.ReplaceAll(path, ":machine_id", uuid.NewString()))
		if key {
			req.Header.Set("X-Test-API-Key", "yes")
		}
		code, _ := send(t, app, req)
		return code
	}
	if got := status("GET", portalPathPrefix+"probe", true); got != http.StatusForbidden {
		t.Errorf("an API key on an undeclared-gate portal route = %d, want 403", got)
	}
	if got := status("GET", portalPathPrefix+"probe", false); got != http.StatusNoContent {
		t.Errorf("a session on the probe = %d, want 204", got)
	}
	for _, odd := range []string{pathPrefix + "Portal/probe-case", pathPrefix + "portal"} {
		if got := status("GET", odd, true); got != http.StatusForbidden {
			t.Errorf("an API key on %s = %d, want 403: the gate must match case-insensitively and the bare prefix", odd, got)
		}
	}
	if got := status("GET", pathPrefix+"probe-outside", true); got != http.StatusNoContent {
		t.Errorf("an API key outside the prefix = %d, want it left alone (204)", got)
	}
	for _, e := range portalRoutes {
		if got := status(e.Method, e.Path, true); got != http.StatusForbidden {
			t.Errorf("%s %s with an API key = %d, want 403", e.Method, e.Path, got)
		}
	}
}

// The power and address routes share one per-user limiter, passed in from the server.
func TestPortalPowerRoutesCarryTheLimiter(t *testing.T) {
	t.Parallel()
	var seen int
	for _, e := range sharedRouteStub(t).registry.Endpoints() {
		if _, ok := portalPowerRoutesOutsideTheClusterCheckShape[e.Method+" "+e.Path]; !ok {
			continue
		}
		seen++
		if e.RateLimiter == nil {
			t.Errorf("%s %s has no rate limiter", e.Method, e.Path)
		}
	}
	if seen != portalPowerRouteCount {
		t.Errorf("saw %d power routes, want %d", seen, portalPowerRouteCount)
	}
}

// Address reads and power requests each have a bucket per user, as the server wires them:
// polling the first never gets a power request refused. The declared routes are mounted with
// the portal gate swapped for a stub, so what runs is their real limiters.
func TestPortalAddressPollingDoesNotSpendThePowerBucket(t *testing.T) {
	t.Parallel()
	reg := NewRegistry()
	for key, e := range sharedEndpoints(t) {
		if _, ok := portalPowerRoutesOutsideTheClusterCheckShape[key]; !ok {
			continue
		}
		e.Parameters = maps.Clone(e.Parameters)
		e.Permissions = Permissions{SelfService: "test: the gate is not what is under test"}
		e.Handler = func(c fiber.Ctx, _ *apischema.Params) error { return c.SendStatus(http.StatusNoContent) }
		reg.Register(e)
	}
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	mountRegistry(app, reg, noAuth(), everyNodeIsAMember(), everySessionIsLive())
	base := pathPrefix + "portal/machines/" + uuid.NewString()
	do := func(method, path string) int {
		code, _ := send(t, app, authedRequest(method, base+path))
		return code
	}
	var last int
	for range 31 {
		last = do("GET", "/addresses")
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("the 31st address read = %d, want 429", last)
	}
	if got := do("POST", "/power/start"); got != http.StatusNoContent {
		t.Errorf("a power request after address polling = %d, want it unaffected", got)
	}
}
