package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

type downloadLive struct{ ended atomic.Bool }

func (l *downloadLive) IsConsoleCredentialLive(context.Context, db.IsConsoleCredentialLiveParams) (bool, error) {
	return !l.ended.Load(), nil
}

type downloadGrants struct{ revoked atomic.Bool }

func (g *downloadGrants) HasPermission(context.Context, uuid.UUID, string, string, string, uuid.UUID) (bool, error) {
	return !g.revoked.Load(), nil
}

func (g *downloadGrants) HasGlobalPermission(context.Context, uuid.UUID, string, string) (bool, error) {
	return !g.revoked.Load(), nil
}

// A ticket streams its file once, to the browser that minted it, while its
// session is live and every permission its mint checked is still granted.
func TestDownloadTickets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		cookie bool
		before func(live *downloadLive, grants *downloadGrants, mr *miniredis.Miniredis)
		replay bool // redeem twice
		status int
	}{
		{"a redeem in the minting browser", true, nil, false, 200},
		{"a second redeem", true, nil, true, 404},
		{"a browser without the cookie", false, nil, false, 403},
		{"a session that ended", true, func(l *downloadLive, _ *downloadGrants, _ *miniredis.Miniredis) { l.ended.Store(true) }, false, 401},
		{"a permission revoked", true, func(_ *downloadLive, g *downloadGrants, _ *miniredis.Miniredis) { g.revoked.Store(true) }, false, 403},
		{"an expired ticket", true, func(_ *downloadLive, _ *downloadGrants, mr *miniredis.Miniredis) { mr.FastForward(2 * time.Minute) }, false, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mr := miniredis.RunT(t)
			live, grants := &downloadLive{}, &downloadGrants{}
			tickets := NewDownloadTickets(redis.NewClient(&redis.Options{Addr: mr.Addr()}), live, grants)
			var closed atomic.Bool
			tickets.RegisterKind("test", func(_ fiber.Ctx, g DownloadGrant) (*DownloadStream, error) {
				return &DownloadStream{Body: closeFlag{strings.NewReader("file-bytes"), &closed}, Size: 10,
					Filename: "dir/a \"b\".txt"}, nil
			})
			app := fiber.New()
			app.Post("/mint", func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				c.Locals(LocalsSessionID, uuid.New())
				return tickets.Mint(c, "test", []DownloadCheck{{Action: "manage", Resource: "backup", ScopeType: "cluster", ScopeID: uuid.New()}}, map[string]string{"k": "v"})
			})
			app.Get("/dl/:ticket", func(c fiber.Ctx) error { return tickets.redeem(c, c.Params("ticket")) })

			resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/mint", nil))
			if err != nil || resp.StatusCode != 200 {
				t.Fatalf("mint: %v, status %d", err, resp.StatusCode)
			}
			body, _ := io.ReadAll(resp.Body)
			ticket := between(string(body), `"ticket":"`, `"`)
			var cookie *http.Cookie
			if cs := resp.Cookies(); len(cs) == 1 {
				cookie = cs[0]
			}
			if len(ticket) != 43 || cookie == nil || !cookie.HttpOnly {
				t.Fatalf("mint answered %s with cookies %v, want a 43-character ticket and an HttpOnly cookie", body, resp.Cookies())
			}
			if tc.before != nil {
				tc.before(live, grants, mr)
			}
			redeem := func(withCookie bool) *http.Response {
				req := httptest.NewRequest(http.MethodGet, "/dl/"+ticket, nil)
				if withCookie {
					req.AddCookie(cookie)
				}
				r, err := app.Test(req)
				if err != nil {
					t.Fatalf("redeem: %v", err)
				}
				return r
			}
			if !tc.cookie {
				// A stranger's attempt must not use the ticket up for its owner.
				if got := redeem(false).StatusCode; got != tc.status {
					t.Fatalf("without the cookie: status %d, want %d", got, tc.status)
				}
				tc.status = 200
			}
			got := redeem(true)
			if tc.replay {
				got = redeem(true)
			}
			data, _ := io.ReadAll(got.Body)
			if got.StatusCode != tc.status {
				t.Fatalf("status %d (%s), want %d", got.StatusCode, data, tc.status)
			}
			if tc.status == 200 {
				disp := got.Header.Get("Content-Disposition")
				if string(data) != "file-bytes" || got.Header.Get("Content-Type") != "application/octet-stream" ||
					!strings.HasPrefix(disp, `attachment; filename="a _b_.txt"; filename*=UTF-8''a%20%22b%22.txt`) ||
					got.Header.Get("X-Content-Type-Options") != "nosniff" || got.Header.Get("Cache-Control") != "no-store" {
					t.Errorf("answer %q with headers %v", data, got.Header)
				}
				if !closed.Load() {
					t.Error("the file's body was not closed after the stream")
				}
			}
		})
	}
}

type closeFlag struct {
	io.Reader
	closed *atomic.Bool
}

func (c closeFlag) Close() error { c.closed.Store(true); return nil }

func between(s, start, end string) string {
	_, rest, _ := strings.Cut(s, start)
	v, _, _ := strings.Cut(rest, end)
	return v
}

// A ticket keeps what the mint was for: a record past 16 KiB is refused, the
// minting key rides to the opener (so its audit row names it), the binding cookie
// follows SECURE_COOKIES whatever the request's scheme, and a fifth stream of one
// user is refused until one closes; a stream whose opener fails holds no slot.
func TestDownloadTicketsLimitsAndIdentity(t *testing.T) {
	// Not parallel: SetCookieSecureMode is process-wide.
	mr := miniredis.RunT(t)
	live := &downloadLive{}
	tickets := NewDownloadTickets(redis.NewClient(&redis.Options{Addr: mr.Addr()}), live, &downloadGrants{})
	keyID, userID := uuid.New(), uuid.New()
	var openedKey uuid.UUID
	var bodies []io.Closer
	var openFails bool
	tickets.RegisterKind("test", func(c fiber.Ctx, g DownloadGrant) (*DownloadStream, error) {
		openedKey, _ = c.Locals(LocalsAPIKeyID).(uuid.UUID)
		if g.APIKeyID != keyID {
			t.Errorf("grant key = %v, want the minting key", g.APIKeyID)
		}
		if openFails {
			return nil, fiber.NewError(fiber.StatusBadGateway, "the file could not be opened")
		}
		b := io.NopCloser(strings.NewReader("x"))
		bodies = append(bodies, b)
		return &DownloadStream{Body: b, Size: 1, Filename: "f"}, nil
	})
	app := fiber.New()
	app.Post("/mint", func(c fiber.Ctx) error {
		c.Locals("user_id", userID)
		c.Locals(LocalsAuthMethod, AuthMethodAPIKey)
		c.Locals(LocalsAPIKeyID, keyID)
		var payload any = "p"
		if c.Query("big") != "" {
			payload = strings.Repeat("x", maxDownloadRecordLen)
		}
		return tickets.Mint(c, "test", nil, payload)
	})
	app.Get("/dl/:ticket", func(c fiber.Ctx) error { return tickets.redeem(c, c.Params("ticket")) })
	mint := func(target string) *http.Response {
		resp, err := app.Test(httptest.NewRequest(http.MethodPost, target, nil))
		if err != nil {
			t.Fatalf("mint: %v", err)
		}
		return resp
	}
	if got := mint("/mint?big=1").StatusCode; got != http.StatusRequestEntityTooLarge {
		t.Errorf("a record over 16 KiB: status %d, want 413", got)
	}

	SetCookieSecureMode("always")
	t.Cleanup(func() { SetCookieSecureMode("auto") })
	redeem := func() *http.Response {
		resp := mint("/mint")
		var minted struct{ Ticket string }
		data, _ := io.ReadAll(resp.Body)
		minted.Ticket = between(string(data), `"ticket":"`, `"`)
		if c := resp.Cookies(); len(c) != 1 || !c[0].Secure || !strings.HasPrefix(c[0].Name, "__Host-") {
			t.Fatalf("cookie %v, want a Secure __Host- cookie on a plain-http request under SECURE_COOKIES=always", c)
		}
		req := httptest.NewRequest(http.MethodGet, "/dl/"+minted.Ticket, nil)
		req.AddCookie(resp.Cookies()[0])
		got, err := app.Test(req)
		if err != nil {
			t.Fatalf("redeem: %v", err)
		}
		return got
	}
	for i := 1; i <= maxUserStreams; i++ {
		if got := redeem(); got.StatusCode != 200 {
			t.Fatalf("stream %d: status %d, want 200", i, got.StatusCode)
		}
	}
	if openedKey != keyID {
		t.Errorf("the opener saw API key %v, want the minting key %v", openedKey, keyID)
	}
	// app.Test reads each body to its end and closes it, which frees its slot;
	// hold the count at the cap by hand to see the fifth refused.
	mr.Set("download-streams:"+userID.String(), "4")
	if got := redeem(); got.StatusCode != http.StatusTooManyRequests {
		t.Errorf("a fifth concurrent stream: status %d, want 429", got.StatusCode)
	}
	mr.Set("download-streams:"+userID.String(), "3")
	if got := redeem(); got.StatusCode != 200 {
		t.Errorf("with a slot free: status %d, want 200", got.StatusCode)
	}
	if v, _ := mr.Get("download-streams:" + userID.String()); v != "3" {
		t.Errorf("slots held after the stream closed = %s, want 3 (released)", v)
	}
	openFails = true
	if got := redeem(); got.StatusCode != http.StatusBadGateway {
		t.Errorf("a failed open: status %d, want the opener's 502", got.StatusCode)
	}
	if v, _ := mr.Get("download-streams:" + userID.String()); v != "3" {
		t.Errorf("slots held after a failed open = %s, want 3 (released)", v)
	}
}
