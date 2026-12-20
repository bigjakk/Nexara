package api

import (
	"go/ast"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/pkg/redisutil/redistest"
)

// sharedLimiter answers as Fiber's limiter does while two servers on one Redis spend one
// budget, a window's end frees it, and with Redis gone each server still refuses at its limit.
func TestSharedLimiter(t *testing.T) {
	t.Parallel()
	const budget = 15
	newApp := func(rdb *redis.Client) *fiber.App {
		app := fiber.New()
		app.Get("/", (&Server{redis: rdb}).sharedLimiter(limiter.Config{
			Max: budget, Expiration: time.Minute, KeyGenerator: func(fiber.Ctx) string { return "client:x" },
		}), func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
		return app
	}
	get := func(t *testing.T, app *fiber.App) (*http.Response, string) {
		t.Helper()
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil), fiber.TestConfig{Timeout: 20 * time.Second})
		if err != nil {
			t.Fatalf("Test: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, string(body)
	}

	t.Run("two servers share one budget", func(t *testing.T) {
		t.Parallel()
		mr := miniredis.RunT(t)
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		apps := []*fiber.App{newApp(rdb), newApp(rdb)}
		for i := range budget {
			resp, _ := get(t, apps[i%2])
			if resp.StatusCode != fiber.StatusOK {
				t.Fatalf("request %d answered %d, want 200", i+1, resp.StatusCode)
			}
			if i == 0 {
				h := resp.Header
				if h.Get("X-RateLimit-Limit") != "15" || h.Get("X-RateLimit-Remaining") != "14" || h.Get("X-RateLimit-Reset") != "60" {
					t.Errorf("first answer's headers: limit %q, remaining %q, reset %q; want 15, 14, 60",
						h.Get("X-RateLimit-Limit"), h.Get("X-RateLimit-Remaining"), h.Get("X-RateLimit-Reset"))
				}
			}
		}
		resp, body := get(t, apps[1])
		if resp.StatusCode != fiber.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" || body != "Too Many Requests" {
			t.Errorf("the 16th request across both answered %d, Retry-After %q, %q; want 429, 60, Too Many Requests",
				resp.StatusCode, resp.Header.Get("Retry-After"), body)
		}
		if mr.TTL("rl:client:x") <= 0 {
			t.Error("the count's key has no expiry")
		}
		mr.FastForward(time.Minute)
		if resp, _ := get(t, apps[0]); resp.StatusCode != fiber.StatusOK {
			t.Errorf("after the window ended the request answered %d, want 200", resp.StatusCode)
		}
	})

	t.Run("a redis that never answers is let go at the bound", func(t *testing.T) {
		t.Parallel()
		app := newApp(redistest.ProductionClientTo(t, redistest.BlackHole(t)))
		began := time.Now()
		resp, _ := get(t, app)
		// The production client waits out its 5 s ReadTimeout; the limiter stops at 500 ms.
		if waited := time.Since(began); resp.StatusCode != fiber.StatusOK || waited > 2500*time.Millisecond {
			t.Errorf("with Redis stalled the request answered %d after %v; want 200, counted here, well inside 5 s", resp.StatusCode, waited)
		}
	})

	t.Run("redis gone counts in the instance", func(t *testing.T) {
		t.Parallel()
		mr := miniredis.RunT(t)
		app := newApp(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
		mr.Close()
		for i := range budget {
			if resp, _ := get(t, app); resp.StatusCode != fiber.StatusOK {
				t.Fatalf("request %d answered %d, want 200", i+1, resp.StatusCode)
			}
		}
		if resp, _ := get(t, app); resp.StatusCode != fiber.StatusTooManyRequests {
			t.Errorf("the 16th request with Redis gone answered %d, want 429", resp.StatusCode)
		}
	})
}

// With Redis the server's own limiters count there: the auth budget's 16th sign-in is refused
// and its count is the Redis key's, which a per-process limiter would never write.
func TestServerLimitersCountInRedis(t *testing.T) {
	t.Parallel()
	mr := miniredis.RunT(t)
	s := newTestServerOn(t, redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	var last int
	for range 16 {
		resp, err := s.app.Test(httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil))
		if err != nil {
			t.Fatalf("Test: %v", err)
		}
		last = resp.StatusCode
		_ = resp.Body.Close()
	}
	var counted string
	for _, k := range mr.Keys() {
		if strings.HasPrefix(k, "rl:") && strings.HasSuffix(k, ":auth") {
			counted, _ = mr.Get(k)
		}
	}
	if last != fiber.StatusTooManyRequests || counted != "16" {
		t.Errorf("16 sign-ins: the last answered %d and Redis counted %q; want 429 and 16", last, counted)
	}
}

// Every limiter but General is a sharedLimiter, so a new one counts in Redis too: limiter.New
// is called in ratelimit.go (the fallback) and for General alone.
func TestGuard_OnlyGeneralLimitsPerProcess(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]int{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parsedSource(name)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "New" {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "limiter" {
					calls[name]++
				}
			}
			return true
		})
	}
	if want := map[string]int{"ratelimit.go": 1, "middleware.go": 1}; !maps.Equal(calls, want) {
		t.Errorf("limiter.New is called %v; want only sharedLimiter's fallback and General %v — build a new limiter with s.sharedLimiter", calls, want)
	}
}
