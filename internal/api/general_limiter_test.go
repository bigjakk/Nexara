package api

import (
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/valyala/fasthttp"

	"github.com/bigjakk/nexara/internal/config"
)

// The general budget is the API's. A page load fetches the web UI's files by the dozen, so they
// never spend it, and nothing the router takes to an API route is served without spending it,
// however its path is spelled. Every target goes on the wire as it is written here.
func TestGeneralLimiter_CountsTheAPIAndNotTheWebUI(t *testing.T) {
	t.Parallel()
	webUI := []string{
		"/", "/clusters/123/vms", "/assets/app-123.js", "/manifest.webmanifest", "/assets/gone-456.js",
		// Not the API's to the router, which serves the page for them.
		"//api/v1/version", "/api%2Fv1/version", "/apı/v1/version",
	}
	counted := []string{
		"/api/v1/version", "/API/V1/Version", "/api/v1/version/", "/%61pi/%76%31/version",
		"http://example.com/api/v1/version",
		// Through a place that is not counted.
		"/assets/../api/v1/version", "/assets/%2e%2e/api/v1/version", "/ws/../api/v1/version", "/api/v1/auth/../version",
		// Outside the API, and it pings the database for anyone.
		"/healthz", "/HealthZ/",
	}
	s := newTestServerOn(t, nil, func(cfg *config.Config) { cfg.RateLimitMax = len(counted) })
	s.RegisterFrontend(spaTestFS())
	get := func(target string) *fasthttp.Response {
		fctx, _ := wireRequest{method: fiber.MethodGet, target: target}.build(t)
		serveThroughApp(s, fctx)
		return &fctx.Response
	}
	webUIIsServed := func(when string) {
		for range 3 {
			for _, target := range webUI {
				resp := get(target)
				if resp.StatusCode() != fiber.StatusOK || strings.Contains(string(resp.Body()), "go_version") {
					t.Errorf("%s: GET %s = %d %.60q, want the web UI's file", when, target, resp.StatusCode(), resp.Body())
				}
			}
		}
	}

	webUIIsServed("before any API call")
	for i, target := range counted {
		resp := get(target)
		if resp.StatusCode() != fiber.StatusOK || !strings.HasPrefix(string(resp.Header.ContentType()), "application/json") {
			t.Fatalf("GET %s = %d %.60q: it no longer reaches its route, so this checks nothing", target, resp.StatusCode(), resp.Body())
		}
		if left, want := string(resp.Header.Peek("X-RateLimit-Remaining")), strconv.Itoa(len(counted)-1-i); left != want {
			t.Errorf("after GET %s the budget has %q requests left, want %s", target, left, want)
		}
	}
	for _, target := range counted {
		if resp := get(target); resp.StatusCode() != fiber.StatusTooManyRequests {
			t.Errorf("GET %s with the budget spent = %d, want 429", target, resp.StatusCode())
		}
	}
	webUIIsServed("with the budget spent")
}

// RegisterFrontend answers every path no route has, so a route outside /api/v1 looks like one of
// its files until spendsGeneralBudget names it.
func TestGuard_EveryRouteSpendsTheGeneralBudget(t *testing.T) {
	seen := 0
	for _, r := range sharedRouteStub(t).app.GetRoutes(true) {
		path := limiterPathOf(r.Path)
		if strings.HasPrefix(path, authCookieScopePrefix) {
			continue // the auth subtree has limiters of its own
		}
		seen++
		if !spendsGeneralBudget(path) {
			t.Errorf("%s %s spends no rate limit: name it in spendsGeneralBudget", r.Method, r.Path)
		}
	}
	if seen < 100 {
		t.Fatalf("only %d routes looked at", seen)
	}
}
