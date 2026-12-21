package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"

	nexapp "github.com/bigjakk/nexara/internal/app"
	"github.com/bigjakk/nexara/internal/config"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	return newTestServerOn(t, nil)
}

// newTestServerOn is newTestServer with rdb as its Redis (nil for none), and the
// configuration changed by tweak.
func newTestServerOn(t *testing.T, rdb *redis.Client, tweak ...func(*config.Config)) *Server {
	t.Helper()
	cfg := &config.Config{
		APIPort:             8080,
		LogLevel:            "info",
		CORSAllowOrigins:    "*",
		RateLimitMax:        100,
		RateLimitExpiration: time.Minute,
		AccessTokenTTL:      15 * time.Minute,
		RefreshTokenTTL:     7 * 24 * time.Hour,
		// Matches the envconfig default. A Config built as a struct literal
		// bypasses envconfig entirely, so every defaulted field has to be
		// restated or the stub server runs in a shape production never has —
		// here, with the compress middleware absent from the chain.
		CompressionEnabled: true,
	}
	for _, f := range tweak {
		f(cfg)
	}
	// Nil pool and nil Redis: app.New leaves every DB- and Redis-backed
	// singleton nil, which is the same degraded shape the server has always
	// been constructed with in tests.
	return New(nexapp.New(context.Background(), cfg, nil, rdb, slog.Default()))
}

func TestHealthEndpoint_ReturnsOK(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	resp, err := s.App().Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	body, _ := io.ReadAll(resp.Body)
	var result map[string]string
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if result["status"] != "ok" {
		t.Errorf("status = %q, want %q", result["status"], "ok")
	}
}

func TestVersionEndpoint_ReturnsJSON(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
	resp, err := s.App().Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	body, _ := io.ReadAll(resp.Body)
	var result versionResponse
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	if result.Version == "" {
		t.Error("version should not be empty")
	}
	if result.GoVersion == "" {
		t.Error("go_version should not be empty")
	}
}

func TestRequestID_InResponse(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	resp, err := s.App().Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	rid := resp.Header.Get("X-Request-Id")
	if rid == "" {
		t.Error("X-Request-Id header should be present")
	}
}

func TestNotFound_ReturnsErrorEnvelope(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/nonexistent", nil)
	resp, err := s.App().Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}

	body, _ := io.ReadAll(resp.Body)
	var result ErrorResponse
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if result.Error != "not_found" {
		t.Errorf("error = %q, want %q", result.Error, "not_found")
	}
}

func TestCORS_Preflight(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/version", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", "GET")
	resp, err := s.App().Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	acao := resp.Header.Get("Access-Control-Allow-Origin")
	if acao == "" {
		t.Error("Access-Control-Allow-Origin header should be present")
	}
}

// CORS headers go only to the origins CORS_ALLOW_ORIGINS names, any origin only for "*",
// and none at all by default: the SPA is served from the API's own origin. A browser's
// call from another origin that gets none is logged; the SPA's own calls never are.
func TestCORS_OnlyTheNamedOrigins(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		setting, origin, site, want string // site: Sec-Fetch-Site, "" for a preflight without it
		logged                      bool
	}{
		{"", "https://app.example.com", "cross-site", "", true},
		{"", "https://nexara.example.com", "same-origin", "", false}, // the SPA itself
		{"", "https://app.example.com", "", "", true},                // an older browser's preflight
		{"", "null", "cross-site", "", false},                        // a local file: only "*" admits it
		{"*", "https://app.example.com", "cross-site", "*", false},
		{"https://app.example.com, https://ops.example.com", "https://ops.example.com", "cross-site", "https://ops.example.com", false},
		{"https://app.example.com", "https://elsewhere.example.com", "same-site", "", true},
		{"https://app.example.com, *", "https://elsewhere.example.com", "cross-site", "*", false},                                  // Fiber reads any "*" as any origin
		{"nexara.example.com, https://app.example.com", "https://app.example.com", "cross-site", "https://app.example.com", false}, // a bare host is skipped, not a panic
	} {
		s := newTestServerOn(t, nil, func(c *config.Config) { c.CORSAllowOrigins = tc.setting })
		seen := make(chan string, 4)
		s.corsRefusals.warn = func(origin, _ string) { seen <- origin }
		req := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
		if tc.site == "" {
			req = httptest.NewRequest(http.MethodOptions, "/api/v1/version", nil)
			req.Header.Set("Access-Control-Request-Method", "GET")
		} else {
			req.Header.Set("Sec-Fetch-Mode", "cors")
			req.Header.Set("Sec-Fetch-Site", tc.site)
		}
		req.Header.Set("Origin", tc.origin)
		resp, err := s.App().Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		_ = resp.Body.Close()
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != tc.want {
			t.Errorf("CORS_ALLOW_ORIGINS %q, Origin %s: Access-Control-Allow-Origin %q, want %q", tc.setting, tc.origin, got, tc.want)
		}
		var logged, want []string
		for len(seen) > 0 {
			logged = append(logged, <-seen)
		}
		if tc.logged {
			want = []string{tc.origin}
		}
		if !slices.Equal(logged, want) {
			t.Errorf("CORS_ALLOW_ORIGINS %q, Origin %s (%q): logged %q, want %q", tc.setting, tc.origin, tc.site, logged, want)
		}
	}
}

// An entry Fiber's cors would refuse is skipped and reported, never passed on: cors.New
// panics on one, and Nexara would not start.
func TestCORSAllowOrigins_SkipsWhatCORSRefuses(t *testing.T) {
	t.Parallel()
	origins, skipped := corsAllowOrigins(" https://app.example.com/ ,nexara.example.com, null,https://app.example.com/app, https://*.example.com,")
	if want := []string{"https://app.example.com/", "https://*.example.com"}; !slices.Equal(origins, want) {
		t.Errorf("origins %q, want %q", origins, want)
	}
	if want := []string{"nexara.example.com", "null", "https://app.example.com/app"}; !slices.Equal(skipped, want) {
		t.Errorf("skipped %q, want %q", skipped, want)
	}
}

// The refusal log names an origin at most once an hour and remembers at most max
// origins at once, so a page sending many origins cannot grow it without bound.
func TestCORSRefusalLog_OncePerOriginPerHour(t *testing.T) {
	t.Parallel()
	start := time.Unix(0, 0)
	now := start
	l := newCORSRefusalLog()
	l.now = func() time.Time { return now }
	l.max = 2
	for _, step := range []struct {
		advance time.Duration
		origin  string
		want    bool
	}{
		{0, "https://a.example.com", true},
		{time.Minute, "https://a.example.com", false}, // within the hour
		{0, "https://b.example.com", true},
		{30 * time.Minute, "https://c.example.com", false}, // two remembered, both within the hour: no room
		{30 * time.Minute, "https://a.example.com", true},  // an hour after a was logged, not after the full map was seen
		{0, "https://c.example.com", true},                 // a and b aged out, so c has room
	} {
		now = now.Add(step.advance)
		if got := l.due(step.origin); got != step.want {
			t.Errorf("at +%v, %s: due %t, want %t", now.Sub(start), step.origin, got, step.want)
		}
	}
}

// TRUSTED_PROXIES decides whose address a limiter counts: behind a trusted proxy each
// client named in X-Forwarded-For has its own sign-in budget; with the proxy not
// trusted, the header is ignored and every client shares the proxy's.
func TestTrustedProxies_DecideWhoseAddressIsCounted(t *testing.T) {
	t.Parallel()
	for _, trusted := range []bool{true, false} {
		s := newTestServerOn(t, nil, func(c *config.Config) {
			c.ProxyHeader = fiber.HeaderXForwardedFor
			if trusted {
				c.TrustedProxies = []string{"0.0.0.0"} // the test connection's own address
			}
		})
		login := func(client string) int {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
			req.Header.Set(fiber.HeaderXForwardedFor, client)
			resp, err := s.App().Test(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			_ = resp.Body.Close()
			return resp.StatusCode
		}
		for range 15 {
			login("192.0.2.10")
		}
		if got := login("192.0.2.11"); (got == fiber.StatusTooManyRequests) == trusted {
			t.Errorf("trusted %t: another client after one spent its budget answered %d", trusted, got)
		}
	}
}
