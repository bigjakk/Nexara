package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// supportRouteCount is how many endpoints registerSupportEndpoints declares.
const supportRouteCount = 6

// supportRoutesOutsideTheClusterCheckShape records why none of the routes is a cluster's.
var supportRoutesOutsideTheClusterCheckShape = map[string]string{
	"POST /api/v1/support/ui-crashes":        "the server log is the install's, and the web UI may crash on any page",
	"GET /api/v1/support/logs":               "the log files are the install's, not one cluster's",
	"PUT /api/v1/support/verbose-logging":    "the log level is the install's, not one cluster's",
	"DELETE /api/v1/support/verbose-logging": "the log level is the install's, not one cluster's",
	"GET /api/v1/support/bundle": "AllOf, install-wide: a bundle holds every cluster's tasks, nodes and connections, " +
		"so it needs each permission that shows them",
	"POST /api/v1/support/bundle": "AllOf, as the GET: it mints the ticket for the same bundle",
}

// TestUICrashIsLogged: whoever is signed in, with no permission at all, gets a page's crash into
// the server log, on one line whatever the text holds.
func TestUICrashIsLogged(t *testing.T) {
	if declaredEndpoint(t, fiber.MethodPost, pathPrefix+"support/ui-crashes").RateLimiter == nil {
		t.Error("the route has no limiter: a customer's account could fill the log")
	}
	reg := NewRegistry()
	registerSupportEndpoints(reg, handlers.NewSupportHandler(handlers.SupportDeps{}), false, nil)
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	mountRegistry(app, reg, stubAuth(nil), nil, everySessionIsLive())
	report := func(user, message string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/support/ui-crashes",
			strings.NewReader(`{"error":"`+message+`","page":"/clusters","stack":"at P\nlevel=INFO msg=forged"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Browser/1.0")
		req.Header.Set("X-Test-User", user)
		return req
	}
	logged := captureSlog(t)
	for _, tt := range []struct {
		name, user, message string
		want                int
	}{
		{"signed out", "", "x", http.StatusUnauthorized},
		{"too long", testUserID, strings.Repeat("m", 1001), http.StatusBadRequest},
		{"a crash", testUserID, "x is undefined", http.StatusNoContent},
	} {
		if status, env := send(t, app, report(tt.user, tt.message)); status != tt.want {
			t.Errorf("%s: %d %q, want %d", tt.name, status, env.Message, tt.want)
		}
	}
	out := logged()
	for _, want := range []string{"the web UI crashed", "page=/clusters", `error="x is undefined"`, "user_id=" + testUserID, "browser=Browser/1.0"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log has no %s:\n%s", want, out)
		}
	}
	if strings.Count(out, "\n") != 1 {
		t.Errorf("logged %q, want one line for the one crash taken", out)
	}
}
