package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/compress"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/fiber/v3/middleware/requestid"
	casestrings "github.com/gofiber/utils/v2/strings"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/logfile"
)

// contentSecurityPolicy is the default CSP for the SPA shell + API responses.
// JSX auto-escaping is otherwise the only XSS control, so this is the second
// line of defense. Notes on the directives:
//   - script-src 'self': the Vite production build emits only external module
//     scripts (no inline, no eval). index.html must NOT carry inline scripts —
//     they get silently blocked (console-only error). The pre-paint theme
//     bootstrap lives in frontend/public/theme-init.js for exactly this reason.
//   - style-src 'unsafe-inline': Tailwind/shadcn (Radix), Recharts, and React
//     Flow inject inline styles — required, and low-risk for styles.
//   - connect-src 'self': every socket the SPA opens (the event hub, the
//     consoles, noVNC) is on its own host, and CSP3's 'self' covers that host's
//     ws: and wss: too, so no fetch, XHR or socket reaches another host, even
//     after an XSS (which can still navigate away).
//     Safari before 16 lacks that match (WebKit fixed it in 2022) and refuses
//     the sockets.
//   - worker-src/img-src blob': noVNC/xterm renderers and canvas-to-blob.
//
// Handlers that serve downloadable HTML (reports, settings export) set their
// own stricter CSP via c.Set after this middleware, which overrides it.
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; " +
	"font-src 'self'; " +
	"connect-src 'self'; " +
	"worker-src 'self' blob:; " +
	"frame-ancestors 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'; " +
	"object-src 'none'"

// isAPIPath reports whether path is under /api/v1, as the router matches it:
// case-insensitively.
func isAPIPath(path string) bool {
	p := routerFold(path)
	return p == "/api/v1" || strings.HasPrefix(p, "/api/v1/")
}

// recoverPanics answers a request that panicked with a 500, and logs what it raised and, through
// crashlog, where. Nothing else would: the access log's line is written once the chain returns.
func recoverPanics() fiber.Handler {
	return recover.New(recover.Config{PanicHandler: func(c fiber.Ctx, caught any) error {
		slog.Error("a request panicked", "method", c.Method(), "path", c.Path(), "route", c.Route().Path,
			"request_id", requestid.FromContext(c), "user_id", c.Locals("user_id"), "panic", caught)
		return errPanicked
	}})
}

// errPanicked is a request that panicked, for errorHandler: what it raised has been logged.
var errPanicked = fiber.NewError(fiber.StatusInternalServerError)

// timeRequests tells the timings how long each request to the API took, by the route that
// answered it. It stands outside everything, so a panic has been answered for and an error
// has its status. The health check, which only pings the database, is timed apart: the
// container asks it every 10 seconds, so it says how the database has been doing.
func (s *Server) timeRequests(c fiber.Ctx) error {
	started := time.Now()
	err := c.Next()
	took, failed := time.Since(started), err != nil || c.Response().StatusCode() >= fiber.StatusInternalServerError
	switch route := c.Route().Path; {
	case route == "/healthz":
		s.timings.Pass("database ping", "", took, failed)
	case strings.HasPrefix(route, pathPrefix):
		s.timings.Request(c.Method()+" "+route, took, failed)
	}
	return err
}

// skipAccessLine leaves a passing health check out of the access log unless LOG_LEVEL is debug:
// the container's own, every 10 seconds, was most of the log. One answered with an error is always logged.
func (s *Server) skipAccessLine(c fiber.Ctx) bool {
	return c.Route().Path == "/healthz" && c.Response().StatusCode() < fiber.StatusBadRequest &&
		s.config.SlogLevel() > slog.LevelDebug
}

func (s *Server) setupMiddleware() {
	s.app.Use(s.timeRequests)
	s.app.Use(recoverPanics())

	// Security headers (proxy-agnostic — always present regardless of reverse proxy choice).
	s.app.Use(func(c fiber.Ctx) error {
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("X-Frame-Options", "DENY")
		c.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		// No cross-origin window keeps a handle on ours, nor ours on one: the
		// console opens its own tab with noopener and hands over by URL fragment
		// and storage, and SSO returns by a full-page redirect, so neither needs an
		// opener across origins.
		c.Set("Cross-Origin-Opener-Policy", "same-origin")
		// Nothing the API answers is for a cache to keep: a sign-in's or a
		// refresh's tokens, and every authenticated read. Set ahead of the handler,
		// so a refusal carries it too; the SPA's own files are not under /api/v1
		// and keep the caching frontend.go gives them.
		if isAPIPath(c.Path()) {
			c.Set(fiber.HeaderCacheControl, "no-store")
		}
		c.Set("Content-Security-Policy", contentSecurityPolicy)
		// HSTS is opt-in (HSTS_MAX_AGE > 0) — pinning HTTPS over a self-signed or
		// plain-HTTP origin would make cert errors unbypassable.
		if s.config.HSTSMaxAge > 0 {
			c.Set("Strict-Transport-Security", "max-age="+strconv.Itoa(s.config.HSTSMaxAge)+"; includeSubDomains")
		}
		return c.Next()
	})

	// Expose the shared Proxmox client cache to every request so
	// handlers.CreateProxmoxClient routes through it. Nil-safe: when
	// proxmoxCache is unset (no encryption key, test scaffolding) the
	// helper falls through to per-call construction.
	if s.proxmoxCache != nil {
		s.app.Use(func(c fiber.Ctx) error {
			handlers.SetProxmoxCacheLocal(c, s.proxmoxCache)
			return c.Next()
		})
	}

	// Add unique request ID.
	s.app.Use(requestid.New())

	// Structured request logging with request ID.
	// Fiber v3's requestid middleware registers a logger context tag
	// (logger.RegisterContextTag("requestid", …)), so the ID is referenced as
	// ${requestid} — the v2 ${locals:requestid} no longer resolves because
	// requestid stores the value in the request context, not c.Locals.
	//
	// DisableColors keeps a line whole: Fiber strips the colours for a stdout that is no
	// terminal by writing the line in pieces, and two requests' pieces used to mix.
	s.app.Use(logger.New(logger.Config{
		Skip:          s.skipAccessLine,
		Stream:        logfile.Tee(os.Stdout, s.logs.Access()),
		DisableColors: true,
		TimeFormat:    logfile.AccessTime,
		Format:        "${time} | ${status} | ${latency} | ${ip} | ${requestid} | ${account} | ${method} ${path}${wirepath}\n",
		CustomTags: map[string]logger.LogFunc{
			// The account the request was authenticated as, "-" for none. The line is
			// written once the chain returns, so the gates have set it by then.
			"account": func(output logger.Buffer, c fiber.Ctx, _ *logger.Data, _ string) (int, error) {
				if id, ok := c.Locals("user_id").(uuid.UUID); ok {
					return output.WriteString(id.String())
				}
				return output.WriteString("-")
			},
			"wirepath": func(output logger.Buffer, c fiber.Ctx, _ *logger.Data, _ string) (int, error) {
				return output.WriteString(wirePathSuffix(c.Request().URI().PathOriginal(), c.Path()))
			},
		},
	}))

	// Every audit row a request writes records the address it came from.
	s.app.Use(func(c fiber.Ctx) error {
		c.SetContext(audit.WithClientIP(c.Context(), strings.Clone(c.IP())))
		return c.Next()
	})

	// A signed-in account's request answered 403 leaves an audit row.
	if s.queries != nil {
		s.app.Use(handlers.RecordRefusals(s.queries, s.redis, s.eventPub))
	}

	// Refuse (400) a request whose head frames its body ambiguously — an
	// obs-fold line, or Transfer-Encoding: identity — before anything reads
	// it; see refuseAmbiguousFraming. It reads only the head, and sits with
	// the two gates below for the reasons they do: ahead of every route, and
	// behind requestid and the security headers, so its refusal carries both.
	s.app.Use(refuseAmbiguousFraming)

	// Refuse a content-coded request before any handler reads its body, so
	// that nothing ever decodes it. See refuseContentCodedRequests for what it
	// refuses, and why on the header alone.
	//
	// When it runs, fasthttp has copied at most the first 8 KiB of the body
	// into the request (readBodyWithStreaming, under StreamRequestBody),
	// undecoded; its read buffer (ReadBufferSize, 16 KiB) may already hold
	// more, and the rest is still on the socket. Unless the connection closes,
	// fasthttp then reads up to 256 KiB of what a handler leaves unread to
	// keep it alive, so the connection is closed after the refusal, by
	// closeConnectionsLeftMidBody (body_framing.go), which does that after
	// every answer that leaves a body unread.
	// TestContentCodingRefusalClosesTheConnection pins it for this one.
	//
	// Its position is what makes it cover every route, and it is the only
	// copy of the check. New runs setupMiddleware before setupRoutes, main.go
	// mounts the /ws upgraders and the embedded-SPA handler after New, and
	// Fiber runs app-level handlers in the order they were registered — so the
	// registry routes, the legacy ones in router.go, the WebSocket upgrades and
	// the SPA handler all sit behind it. The chunked-body refusal, the cross-origin log, CORS, the
	// body-size guard, the limiters and compression happen to come after it
	// too; none of them reads a body, so its place among them carries no
	// weight.
	//
	// What runs ahead of it — recover, the security headers, the Proxmox-cache
	// local, requestid, the logger and the ambiguous-framing refusal — reads
	// headers, never a body. It sits
	// after them rather than first so that a refusal carries the security
	// headers and a request id and is logged like every other rejection;
	// TestContentCodingRefusalIsAccessLogged pins the last. The logger is the
	// one of them that COULD read a body, and after the refusal at that: it
	// renders its line once the chain returns, its ${body} tag calls c.Body(),
	// which decodes, and a ${form:…} tag calls c.FormValue, which on a
	// multipart body gunzips through fasthttp's multipart reader. The format
	// above uses neither. TestContentCodedRequestIsRefusedBeforeItsBodyIsRead
	// drives this whole stack with a body stream that records reads, and
	// fails if any of it starts to.
	s.app.Use(refuseContentCodedRequests)

	// Refuse a chunked request body with 411 before anything reads it, but for
	// a streamed multipart upload (isStreamedUpload); see
	// refuseChunkedRequestBodies. It reads only the head, as the content-coding
	// gate does, and sits beside it for the same reasons: ahead of every route,
	// and behind requestid and the security headers, so its refusal carries
	// both.
	s.app.Use(refuseChunkedRequestBodies)

	// A browser's call from another origin that leaves without CORS headers is
	// logged, once an hour per origin (corsRefusalLog). It sits outside cors, so it
	// sees what cors answered, and is mounted whatever CORS_ALLOW_ORIGINS says.
	s.corsRefusals = newCORSRefusalLog()
	s.app.Use(s.corsRefusals.handle)

	// CORS, only for the origins CORS_ALLOW_ORIGINS names (corsAllowOrigins): with
	// none it is not mounted, since Fiber's cors would read an empty list as "*".
	// Fiber v3 takes []string for the allow-lists (v2 took comma-strings).
	origins, skipped := corsAllowOrigins(s.config.CORSAllowOrigins)
	for _, entry := range skipped {
		slog.Warn("CORS_ALLOW_ORIGINS: ignoring an entry that is not an origin; write it as scheme://host[:port], with no path",
			"entry", entry)
	}
	if len(origins) > 0 {
		s.app.Use(cors.New(cors.Config{
			AllowOrigins: origins,
			AllowHeaders: []string{"Origin", "Content-Type", "Accept", "Authorization"},
			AllowMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		}))
	}

	// Body-size guard: a declared Content-Length over 10 MiB is refused (413)
	// before any of the body is read — anywhere but as a streamed multipart
	// upload (isStreamedUpload).
	//
	// What bounds a request body, by kind:
	//
	//   - A body with a Content-Length: this guard. A registry endpoint that
	//     declares no body parameter also refuses a JSON body over 64 KiB
	//     unread (bodyValues).
	//   - A chunked body: refused (411) before any of it is read
	//     (refuseChunkedRequestBodies).
	//   - A content-coded body: refused (415) on every route
	//     (refuseContentCodedRequests), so nothing decodes a body past these
	//     bounds.
	//   - How long a body takes: bodyReadTimeout from when the handler starts
	//     (closeConnectionsLeftMidBody).
	//   - A streamed multipart upload: none of these, by design. ISO,
	//     CT-template and OVA files many GiB in size stream through the storage
	//     upload to Proxmox. The route is authenticated, and nothing reads the
	//     body before its handler has checked the caller's grants.
	//     isStreamedUpload is the exemption here, in the chunked refusal and in
	//     the body deadline; it matches the route only as it is declared, and a
	//     multipart body of no type the declaration's bodyValues reads as JSON
	//     — a +json type such as multipart/form-data+json is one, and bodyValues
	//     reads it before any grant is checked. Every other body sent there is
	//     bounded like a body sent anywhere else.
	//
	// BodyLimit bounds none of these reads: under StreamRequestBody fasthttp
	// streams a larger body instead of refusing it. Each refusal leaves the
	// body unread, and closeConnectionsLeftMidBody closes the connection after
	// it. The length compared is the one fasthttp parsed from the head
	// (RequestHeader.ContentLength), the same reading the chunked refusal and
	// the body's own reader take — -1 for a chunked body, which is never over
	// the limit here and is the chunked refusal's to answer.
	const apiBodyLimit = 10 * 1024 * 1024
	s.app.Use(func(c fiber.Ctx) error {
		if c.Request().Header.ContentLength() > apiBodyLimit && !isStreamedUploadRequest(c) {
			return fiber.ErrRequestEntityTooLarge
		}
		return c.Next()
	})

	// Strict rate limiter for login/register and TOTP code-validating paths
	// — 15 attempts per minute per IP. Applied before the general limiter so
	// auth brute-force is caught early. Includes Disable and
	// RegenerateRecoveryCodes because both validate a TOTP code; without this,
	// an attacker holding a stolen access token would have no per-IP cap and
	// only the per-user lockout (5 fails / 5 min cooldown) — see Phase 4.4.
	// Includes change-password and the 2FA setup for the same reason: each
	// validates the current password, and the per-user lockout
	// (handlers/password_lockout.go) is all that would otherwise stand between a
	// stolen token and a guess.
	//
	// Does NOT include logout-all, nor DELETE /auth/sessions/:id. Those routes are a
	// loop and not a guess, and each is capped per SESSION on the route itself
	// (logoutAllLimiter, sessionRevokeLimiter) instead: this bucket is per ADDRESS
	// and runs before authentication, so anyone could drain it — with no credentials
	// at all, from one address, or from every client behind a proxy while
	// TRUSTED_PROXIES is unset — and ending sessions is the remedy for a stolen
	// token, the one request an owner must not be refused because a stranger sent
	// fifteen logins.
	//
	// POST /auth/logout is left with no per-address limit at all, in this bucket or one
	// of its own, for the same reason. It is unauthenticated (the refresh cookie is its
	// credential), so anyone sharing an address — a NAT, a VPN, a proxy while
	// TRUSTED_PROXIES is unset — could loop it and have every honest sign-out from that
	// address answer 429; the SPA then clears the tab while the cookie and the server
	// session stay alive, and on a shared machine the next person resumes them. Keying
	// on the cookie does not help: an attacker sends a fresh random one each time.
	// TestLogout_HasNoPerAddressLimit holds it so.
	//
	// Also outside this set: setup-status, sso-status and oidc/token-exchange, the
	// anonymous probes capped in a bucket of their own below (authProbePaths), and,
	// with no per-address cap since the general limiter skips /api/v1/auth/,
	// totp/setup/verify (its own 5-attempt Redis budget). console-token is outside
	// it too, with a cap of its own below.
	//
	// ONE bucket serves every path in the set, on purpose: login, change-password
	// and the 2FA setup are three oracles for the same password, so an address gets
	// 15 guesses a minute across all of them, not 15 at each. Because it runs before
	// authentication it also counts what a later link refuses: an API key turned
	// away by the InteractiveOnly gate from change-password, /auth/totp/setup, DELETE
	// /auth/totp or /auth/totp/recovery-codes/regenerate has already spent a request
	// of its address's bucket here (TestDocs_TheRoutesThatSpendTheAuthBudgetAreTheOnesThatDo
	// holds the reference to that list).
	s.app.Use(s.sharedLimiter(limiter.Config{
		Max:        15,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":auth"
		},
		Next: func(c fiber.Ctx) bool {
			return !authLimitedPaths[limiterPath(c)]
		},
	}))

	// Refresh-specific rate limiter — 30/min/IP. Tighter than the general
	// limiter because /auth/refresh is below the general bypass; comfortably
	// above any legitimate pattern (proactive refresh fires once every ~14
	// minutes per session). Caps cookie-replay grinding without breaking
	// normal browser sessions.
	s.app.Use(s.sharedLimiter(limiter.Config{
		Max:        30,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":refresh"
		},
		Next: func(c fiber.Ctx) bool {
			return limiterPath(c) != refreshLimitedPath
		},
	}))

	// WS-token mint limiter — 60/min/IP. Each /ws connection mints one
	// token; legitimate reconnect/backoff is well under 1/sec. The
	// limiter sits inside the auth-bypassed group, so without this an
	// authenticated user could fire mints in a tight loop. Per-IP
	// (vs per-user) because limiter middleware runs before authRequired.
	s.app.Use(s.sharedLimiter(limiter.Config{
		Max:        60,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":ws-token"
		},
		Next: func(c fiber.Ctx) bool {
			return limiterPath(c) != wsTokenLimitedPath
		},
	}))

	// Console-token mint limiter — 60/min/IP, as the ws-token's. The SPA mints
	// one per console it opens; everything under /api/v1/auth/ is exempt from
	// the general limiter, so without this a loop of mints (and of the refusals
	// each audits) was capped by nothing.
	s.app.Use(s.sharedLimiter(limiter.Config{
		Max:        60,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			// A portal mint has its own bucket: a customer must not be able to
			// spend the budget staff open consoles with.
			if strings.HasPrefix(limiterPath(c), "/api/v1/portal/") {
				return c.IP() + ":portal-console-token"
			}
			return c.IP() + ":console-token"
		},
		Next: func(c fiber.Ctx) bool {
			return !isConsoleTokenMint(limiterPath(c))
		},
	}))

	// Auth-probe limiter — 60/min/IP, one bucket for the anonymous reads under
	// /api/v1/auth/ that no limiter above covers (authProbePaths). The general
	// limiter skips the auth subtree, so without it a loop of them was capped by
	// nothing; the login page asks two of them once per load.
	s.app.Use(s.sharedLimiter(limiter.Config{
		Max:        60,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":auth-probe"
		},
		Next: func(c fiber.Ctx) bool {
			return !authProbePaths[limiterPath(c)]
		},
	}))

	// Snapshot-resync limiter — each call makes one Proxmox listing plus one
	// DB write per snapshot, and the endpoint is view-gated, so without a
	// dedicated cap a read-only account could pin both the DB and PVE well
	// within the general limiter's budget.
	s.app.Use(s.sharedLimiter(limiter.Config{
		Max:        30,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":snapshot-resync"
		},
		Next: func(c fiber.Ctx) bool {
			return !strings.HasSuffix(limiterPath(c), "/guest-snapshots/resync")
		},
	}))

	// General rate limiting, counted in each instance's own memory: unlike the
	// limiters above (sharedLimiter, ratelimit.go) it is a coarse flood guard on
	// every API request, not worth a Redis round trip on each, so with N replicas a
	// client gets N times its budget. spendsGeneralBudget says what it counts.
	//
	// Not the auth subtree: what needs a cap there has a limiter of its own above,
	// sized for it — login and the TOTP codes, refresh, ws-token — and counting
	// those requests against this budget as well would let ordinary traffic from
	// the same address, a dashboard polling, spend what a refresh needs and have it
	// refused. A refused refresh no longer signs the user out (the SPA keeps the
	// session, fails the request that waited on it with the 429, and tries again
	// after the Retry-After), but that request still fails, and the refresh is what
	// keeps a session alive.
	//
	// Nor the web UI's own files: a page load fetches them all at once, so a few
	// people behind one address who reloaded together, as every open tab does after
	// an upgrade, had their pages' scripts refused.
	s.app.Use(limiter.New(limiter.Config{
		Max:        s.config.RateLimitMax,
		Expiration: s.config.RateLimitExpiration,
		Next:       func(c fiber.Ctx) bool { return !spendsGeneralBudget(limiterPath(c)) },
	}))

	// Refuse a write whose path ends in "/" before it can reach a route. See
	// refuseTrailingSlashWrites for what it refuses and why.
	//
	// Its position is what makes it cover every route, the same way the
	// content-coding gate's does: setupMiddleware runs before setupRoutes,
	// and main.go mounts the /ws upgraders and the embedded-SPA handler
	// after New, so the registry routes, the legacy ones in router.go, the
	// upgraders and the SPA handler all sit behind it.
	// TestTrailingSlashGatePrecedesEveryRoute sweeps the route table for it.
	//
	// Among the app-level middleware, each neighbour was chosen:
	//
	//   - After the logger, requestid and the security headers, so a refusal
	//     carries a request id and the security headers and is access-logged
	//     like any other rejection — with the path as sent, trailing slash
	//     included, since the logger's ${path} reads the same c.Path().
	//   - After the content-coding gate and the two framing refusals beside
	//     it (refuseAmbiguousFraming, refuseChunkedRequestBodies). A write
	//     any of them refuses — a content-coded or chunked one with a
	//     trailing slash, say — gets that refusal first.
	//   - After CORS, which for a request that is not a preflight sets its
	//     response headers and calls Next. So a cross-origin caller's refused
	//     write still carries Access-Control-Allow-Origin, and its browser
	//     hands the caller this 400 rather than an opaque CORS failure. A
	//     preflight never gets here: CORS answers it with a 204 first.
	//   - After the body-size guard and every limiter. A refused write still
	//     spends the caller's own limiter budget, the rule this API already
	//     follows for permission checks: a flood of them is throttled rather
	//     than answered with free refusals. It is also what keeps a trailing-
	//     slash spelling of an auth-limited path on the auth cap —
	//     TestAuthLimiterCannotBeSpelledAround requires that of POST
	//     /api/v1/auth/login/, and fails if this gate moves ahead of the
	//     limiters. None of them reads a body; nothing here does before a
	//     route runs.
	//   - Ahead of compression and of every route: a refusal returns before
	//     either runs.
	//
	// It does not read the body, and it does not close the connection itself:
	// closeConnectionsLeftMidBody (body_framing.go), which wraps the server's
	// handler and so sees every answer a middleware or route gives, closes the
	// connection after any answer that leaves a body unread — this refusal's,
	// as it does the 401, 404, 405, 413 and 429 answers — so what is left of
	// the body is never read as the next request. TestUnreadBodyClosesTheConnection holds it to that for this
	// refusal too.
	s.app.Use(refuseTrailingSlashWrites)

	// Response compression — see compressionSkipped for what is excluded and
	// why, and the block comment above it for the BREACH assessment.
	//
	// Registered last in setupMiddleware, so everything that produces a
	// compressible body sits INSIDE it: the route handlers setupRoutes mounts,
	// the /ws auth middleware and upgraders wsServer.RegisterRoutes adds, and
	// the embedded-SPA static handler RegisterFrontend appends — main.go calls
	// all three after New(). It is not the innermost app-level middleware in
	// the process (those three Use calls land after it); it is the last one
	// this function installs, which is what the ordering below is about.
	//
	// The ordering is load-bearing in four places, each of which breaks
	// something if reversed:
	//
	//   - Inside recoverPanics. Fiber's compress middleware post-processes
	//     after c.Next() returns and has no deferred recover of its own, so a
	//     panic unwinds straight past it: recover catches it and the 500 goes
	//     out uncompressed, rather than compress running against a
	//     half-written response.
	//   - Inside logger.New(). The logger measures latency around its own
	//     c.Next(), so compression time is counted in the latency it reports —
	//     which is the number the client actually experienced.
	//   - Inside cors.New(). A preflight is short-circuited by cors with a 204
	//     and never reaches compress at all. (shouldSkip would skip a 204
	//     anyway; this just avoids the call.)
	//   - Inside every limiter. A 429 or a 413 from the body-size guard
	//     short-circuits above this point, so a request being throttled never
	//     pays for compression. Those envelopes are all well under fasthttp's
	//     200-byte floor, so nothing is lost by not compressing them.
	//
	// One consequence worth stating because it is invisible from here: an
	// error RETURNED to Fiber is never compressed. Fiber's compress middleware
	// does `if err := c.Next(); err != nil { return err }` and skips its
	// post-processing entirely, and buildFiberConfig's ErrorHandler runs above
	// the whole Use chain — so every 4xx/5xx raised via fiber.NewError is
	// rendered after compress has already bailed out.
	//
	// That is a statement about the ErrorHandler path ONLY, not about error
	// responses in general. Plenty of handlers answer with c.Status(…).JSON(…)
	// and a nil error instead, and compress does post-process those. Most sit
	// on mutating routes, where compressionSkipped's method rule covers them;
	// the /ws auth rejections are the notable GET-shaped exception and reach
	// compress unguarded. Nothing comes of it either way — every one of those
	// bodies is a few dozen bytes, under the size floor — but the reason is
	// the floor, not this paragraph.
	//
	// TestCompression_ErrorEnvelopesAreNeverCompressed pins the ErrorHandler
	// half, with a body large enough that the floor cannot be why it passes.
	if s.config.CompressionEnabled {
		s.app.Use(compress.New(compress.Config{Next: compressionSkipped}))
	}
}

// contentCodingRefusal is the message refuseContentCodedRequests answers
// with.
const contentCodingRefusal = "request body must be sent uncompressed: no Content-Encoding other than identity is accepted"

// refuseContentCodedRequests answers 415 to any request that names a content
// coding other than identity, and never touches the body to do it.
//
// Fiber's c.Body() transparently decodes gzip, deflate, br and zstd (and the
// x-gzip and brotli spellings), each step up to the 32 MiB BodyLimit. The
// bounds Nexara puts on a body both read its Content-Length — the 10 MiB
// body-size guard, on everything but a streamed multipart upload, and
// bodyValues' 64 KiB, on an endpoint that declares no body parameter — so they
// measure the body as it crosses the wire, the compressed bytes, and never
// what it decodes to. Measured with fasthttp's own encoders,
// 32 MiB of repeated bytes is 52 bytes of brotli or about 3.5 KB of zstd, and
// gzip gets there from about 64 KiB at its default level.
//
// Those bounds have a gap of their own, which refuseChunkedRequestBodies
// closes rather than this: a chunked body carries no Content-Length for
// either to read, so it is refused with 411 on every route but the storage
// upload, whose handler reads the stream itself.
//
// Several routes read a body before any session exists —
// POST /api/v1/auth/login, and the legacy register and logout routes, among
// them. Nor is c.Body() the only decoder: c.FormFile and c.MultipartForm, and
// c.Bind().Body() whenever the caller labels its body multipart, go through
// fasthttp's MultipartFormWithLimit, which gunzips by itself. Nexara has no
// use for a compressed request, so it refuses every one, on every route,
// here — rather than capping what each of those decoders may inflate.
//
// Refused on the header alone, whatever the method and whether or not a body
// follows. Narrowing it to "a request that carries a body" would take a
// second reading of the request — Content-Length, which is -1 for a chunked
// body, or the method, when a GET can carry a body too — and that reading
// would have to agree with fasthttp's framing on every request or become the
// bypass. It would buy a conforming client nothing: Content-Encoding describes
// content, and a request without content has none to describe. A HEAD, an
// OPTIONS preflight or a WebSocket upgrade carries no Content-Encoding and
// passes untouched. A client that sends one anyway — as a session-wide default
// header, or mistaking it for a charset — is refused even on a GET, which
// before this check it was not.
//
// RFC 9110 §8.4 lets an origin server answer 415 to a content coding it does
// not accept, and §12.5.3 (restated in §15.5.16) asks a server that fails a
// request over a content coding to say in Accept-Encoding which codings it
// would have taken: here only identity, the synonym for "no encoding". The
// same section forbids that header on a 415 sent for any other reason; today
// this is the only 415 the API sends.
func refuseContentCodedRequests(c fiber.Ctx) error {
	if hasContentCoding(c) {
		c.Set(fiber.HeaderAcceptEncoding, "identity")
		// The body is left unread on purpose, and nothing here should read it:
		// fasthttp reads up to 256 KiB of what a handler leaves to keep the
		// connection alive, unless the connection closes. closeConnectionsLeftMidBody
		// closes it after this answer, as it does after every answer that
		// leaves a body unread. There is deliberately no close of
		// its own here: two copies of that decision would each hide the other
		// from every test, and TestContentCodingRefusalClosesTheConnection's
		// precondition fails if one comes back.
		return fiber.NewError(fiber.StatusUnsupportedMediaType, contentCodingRefusal)
	}
	return c.Next()
}

// trailingSlashRefusal is the message refuseTrailingSlashWrites answers
// with.
const trailingSlashRefusal = `only GET, HEAD and OPTIONS requests may end their path in "/"; ` +
	`send this one without the trailing slash`

// refuseTrailingSlashWrites answers 400 to a request whose path ends in "/"
// unless it is a GET, a HEAD or an OPTIONS, before any route can see it.
//
// # Why
//
// A browser resolves a "." or ".." path segment before a request leaves it:
// the WHATWG URL parser every browser shares drops a "." segment, drops a
// ".." segment together with the segment before it, and counts "%2e" in
// either case as a dot while doing so. Since v3.6 Fiber does the same to a
// request that arrives with one (curl --path-as-is, a client that does not
// resolve them): it removes dot segments, "%2e" included, before it routes
// (normalizeRequestPath). When the dot segment is the LAST one, what is left
// ends in a slash: ".../pools/." is ".../pools/" and ".../pools/.." is
// "/api/v1/clusters/<id>/", which is how the SPA's DELETE of a pool named
// ".." reached the server. Fiber ignores a trailing slash when it routes
// (StrictRouting is off in buildFiberConfig), so that request matched the
// CLUSTER delete route and removed the cluster. A final dot segment always
// leaves such a slash behind, so refusing it here closes that case for every
// route at once, whatever the id, the object or the caller. No caller needs one: the SPA sends every write without it. That
// includes the two write routes router.go registers on a group root, which
// the route table lists as POST /api/v1/alert-rules/ and POST
// /api/v1/firewall-templates/ but which Fiber matches without the slash.
//
// A dot segment in the MIDDLE of a path leaves no such mark. "." there
// just disappears and ".." takes the segment before it with it, so what is
// sent is an ordinary path — ".../pools/../members" goes out as
// "/api/v1/clusters/<id>/members" — which may be a real route, and Fiber
// routes it there too when the client sends the dot segment unresolved. Only
// the SPA's refusal to put a "." or ".." into a path at all covers that case
// (apiPath, frontend/src/lib/api-path.ts); this gate does not.
//
// # What it reads
//
// c.Path(), which is the request path exactly as the router sees it before
// its own case fold and trailing-slash strip: configDependentPaths takes
// fasthttp's PathOriginal — the query excluded — and normalizes it as RFC
// 3986 §6.2.2 says (normalizeRequestPath, Fiber v3.6): escapes of unreserved
// characters decoded, every other escape kept with upper-case hex, "." and
// ".." segments removed, empty segments kept. UnescapePath is off
// (buildFiberConfig does not set it), so nothing else is decoded. The router
// then trims every trailing "/" from the same bytes when the path is longer
// than one character, and this gate uses the same length test, so "/" alone
// is the root rather than a trailing slash and "//" at the end is refused like
// "/". "/x%2F" does not end in "/" to either of them.
//
// # Which methods
//
// Every method but GET, HEAD and OPTIONS — the three Nexara answers as reads.
// That list is Nexara's own contract, not HTTP's list of safe methods: RFC
// 9110 §9.2.1 also calls TRACE safe, RFC 10008 does QUERY, and Fiber v3
// routes both by default, but no Nexara route serves either, so exempting
// them would only let a trailing-slash QUERY through to whatever catch-all
// is added next. POST, PUT, PATCH and DELETE are the writes Nexara routes;
// refusing every method outside the three also covers CONNECT, TRACE, QUERY
// and a route added later under another method, without anyone having to
// remember this gate. The three pass because a mis-resolved one changes
// nothing: the worst a trailing-slash GET does is read the parent resource,
// with the caller's own permissions — the SPA handler serves deep links to
// GET under any path — and a HEAD is a GET without the body. An OPTIONS
// changes nothing either: a CORS preflight is answered by CORS before it
// gets here, and any other OPTIONS by the router. (A method Fiber does not
// know is answered 501 by the router before any middleware runs.)
//
// # Why 400
//
// The request is malformed, not aimed at something missing. A 404 would
// claim the resource does not exist, and a client that treats a 404 on
// DELETE as "already gone" would then record a deletion that never
// happened; a 405 would claim the method is not allowed there. Both are
// false — the same request without the slash reaches its route.
func refuseTrailingSlashWrites(c fiber.Ctx) error {
	if p := c.Path(); len(p) > 1 && p[len(p)-1] == '/' && !isReadMethod(c.Method()) {
		return fiber.NewError(fiber.StatusBadRequest, trailingSlashRefusal)
	}
	return c.Next()
}

// isReadMethod reports whether Nexara answers this method as a read, which
// is what exempts it from refuseTrailingSlashWrites: GET, HEAD and OPTIONS.
// See that function for why TRACE and QUERY are not on the list.
func isReadMethod(method string) bool {
	switch method {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return true
	}
	return false
}

// hasContentCoding reports whether the request names any content coding
// other than identity, on ANY of its Content-Encoding field lines.
//
// It walks the headers the way c.Body() does before it decodes — every field
// line whose name matches case-insensitively, combined into one list (RFC 9110
// §5.2) — because anything narrower is a bypass. fasthttp's
// Header.ContentEncoding() returns the first line alone, so a check built on
// it would pass "identity" followed by a second "gzip" line, which c.Body()
// inflates, and an empty line followed by "gzip", which it inflates too unless
// fasthttp happened to store that empty value as nil. Header.PeekAll
// would be no better once header normalising is off: it matches the name
// exactly, so "content-encoding: gzip" after "Content-Encoding: identity"
// would hide from it and not from c.Body(). Empty list elements are
// skipped, as §5.6.1.2 requires and as c.Body() does too, so an empty
// element can hide nothing. "identity" is §12.5.3's synonym for no
// encoding: §8.4 says a sender SHOULD NOT send it, but c.Body() reads it as
// the no-op it is, and refusing it would refuse a body that decodes to
// itself.
//
// It is wider than each decoder it stands in front of, never narrower.
// c.Body() decodes nothing unless some line is named exactly
// "Content-Encoding" (the fast path at the top of Fiber's DefaultReq.Body),
// and MultipartFormWithLimit gunzips only when the first such line is exactly
// "gzip"; this refuses a coding on any line, under any spelling of the name.
// With header normalising on, as Nexara runs, every spelling is parsed into
// "Content-Encoding" and the readings coincide.
func hasContentCoding(c fiber.Ctx) bool {
	for name, line := range c.Request().Header.All() {
		if !bytes.EqualFold(name, []byte(fiber.HeaderContentEncoding)) {
			continue
		}
		for coding := range bytes.SplitSeq(line, []byte{','}) {
			if coding = bytes.TrimSpace(coding); len(coding) > 0 && !bytes.EqualFold(coding, []byte("identity")) {
				return true
			}
		}
	}
	return false
}

// compressionSkipped reports whether a request's response must NOT be
// compressed. Returning true skips Fiber's compress middleware.
//
// ── BREACH assessment ───────────────────────────────────────────────────
//
// BREACH needs four things at once: a compressed response, a SECRET in that
// response body, ATTACKER-CHOSEN text reflected into the SAME body, and the
// ability to make the victim's browser issue that request thousands of times
// while measuring the compressed size. Nexara fails the fourth condition
// outright, for a reason that is structural rather than incidental:
//
//   - The credential that authorizes the entire /api/v1 surface is a Bearer
//     token (or an nxra_ API key) in the Authorization HEADER — see
//     extractBearerToken. A header is not covered by Content-Encoding, and
//     fasthttp speaks HTTP/1.1 only, so there is no HPACK header compression
//     either: the credential is never in the compressed stream. More
//     importantly, a header credential is not AMBIENT. A cross-origin page
//     cannot make a browser attach it, so an attacker cannot cause an
//     authenticated request at all — and anyone who CAN issue the request
//     already holds the token and can simply read the plaintext body. There
//     is no "cause it but can't read it" gap for a side channel to exploit.
//   - The one ambient credential is the refresh cookie, and it is HttpOnly +
//     SameSite=Strict + Path=/api/v1/auth/ (handlers/auth_cookies.go).
//     SameSite=Strict means it is not attached to ANY cross-site request,
//     including a top-level navigation from an attacker's page.
//   - No response body carries a STABLE secret paired with free-form
//     reflected input. Every token-bearing body mints a fresh random secret
//     per response (login, refresh, console/ws tokens, TOTP enrolment, API
//     key create, PVE token create). BREACH extracts a secret that repeats
//     across the responses it measures; a value that is re-randomised on
//     every request cannot be recovered a byte at a time.
//
// Conclusion: BREACH does not apply to Nexara as it stands. What follows is
// therefore not a fix for a live vulnerability — it is the cheap half of the
// trade. The endpoints excluded below are the only ones whose bodies can
// carry a credential, they are all small single-object responses, and they
// are all low-volume, so excluding them saves an attacker's future self a
// great deal and costs the operator no measurable bandwidth. It also means a
// later change to the auth model — cookie auth on /api/v1, a relaxed
// SameSite, a secret that stops being per-request — does not silently turn
// eleven handlers into oracles.
//
// ── What is NOT excluded, deliberately ──────────────────────────────────
//
// WebSocket upgrades (/ws, /ws/console, /ws/vnc) need no entry here. A
// successful upgrade leaves the response at 101, and compress's shouldSkip
// bails on any status < 200, so the library already excludes it and a /ws case
// would duplicate that. TestCompression_WebSocketUpgradeStillWorks pins the
// upgrade end-to-end so a Fiber release that changed shouldSkip would fail the
// build rather than break consoles in production.
//
// A REJECTED upgrade is a different matter, and not what it looks like: only
// the no-upgrade-header branch returns a *fiber.Error (fiber.ErrUpgradeRequired
// in ws/server.go); the token and scope/origin branches all answer with
// c.Status(…).JSON(…) and a nil error, so compress does post-process them.
// Nothing comes of it — those bodies are 20-60 bytes, well under the floor
// below — but the reason is the floor, not the error path.
//
// Likewise absent: a small-response floor (fasthttp declines to compress a
// BUFFERED body under 200 bytes — minCompressLen; a body STREAM has no floor,
// so a tiny file served by the SPA static handler can still be compressed,
// which is harmless), a content-type allow-list (fasthttp already restricts
// compression to text/*, application/*, image/svg, image/x-icon, font/* and
// multipart/*, so the branding PNG/JPEG/WEBP endpoints are skipped for free),
// an already-compressed check (both Fiber and fasthttp bail when
// Content-Encoding is already set), and Range requests (shouldSkip handles
// them, which is what keeps the SPA static handler's byte-range serving
// intact).
func compressionSkipped(c fiber.Ctx) bool {
	// Rule 1 — compress only responses to SAFE methods.
	//
	// Every one of the eleven handlers that puts a credential in a response
	// body answers a POST or a PUT: login/register/refresh, the console and
	// ws-token mints, all three TOTP enrolment steps, API key create, and PVE
	// token create/regenerate. Two of those additionally reflect caller-chosen
	// free text into the same body — the API key's `name` (100 chars) and the
	// PVE token's `comment` (1024 chars) — which is the literal shape BREACH
	// names, minus the delivery vehicle.
	//
	// Stated as a method rule rather than a list of paths on purpose: a path
	// list in this file and the routes in registry_*.go agree only by
	// spelling, so renaming a route would silently take the exclusion off
	// (the same trap limiterPath exists to document). The method is a property
	// of the request, and cannot drift.
	//
	// It costs nothing measurable. Every large payload this API produces is a
	// GET — the ~709 KB route catalogue, the {items,total} listings, metrics,
	// and the embedded SPA. No mutating endpoint returns a large body:
	// POST /reports/generate, the biggest candidate, answers with run METADATA
	// and leaves the rendered HTML to GET /reports/runs/:id/html.
	//
	// HEAD is swept up by the same comparison (compress's shouldSkip would
	// drop it too, but it never gets that far).
	if c.Method() != fiber.MethodGet {
		return true
	}

	// Rule 2 — never compress anything under the refresh cookie's own Path.
	//
	// Rule 1 guards the SECRET half of the BREACH precondition. This guards
	// the CAUSATION half: this prefix is the exact scope in which a browser
	// attaches a credential without the caller asking, and therefore the only
	// region of the API where an attacker could ever provoke a response they
	// cannot themselves read. The boundary is not a judgement call — it IS
	// handlers.RefreshCookiePath, the same constant, not a copy of it.
	//
	// Stated plainly: as the handlers stand today this rule is REDUNDANT with
	// rule 1. Every credential-bearing response is a POST or a PUT, and no
	// safe-method endpoint under this prefix returns a secret: /auth/me is a
	// profile, /auth/sessions omits token hashes, /auth/totp/status,
	// /auth/setup-status and /auth/sso-status are booleans, /auth/oidc/
	// authorize redirects to the IdP, and /auth/oidc/callback is a 302 whose
	// Location carries a 5-second exchange code — not a token in a body.
	//
	// The redundancy is the point, and is why it is kept rather than trimmed:
	// the two rules guard independent properties, so a future GET under this
	// prefix that does return a token — a /auth/session that re-issues, say —
	// would be compressed the day it lands with nothing to catch it. If the
	// cookie's Path is ever widened, this must widen with it;
	// TestCompression_AuthPathsAreAllExcluded pins that every rate-limited
	// auth path this file already tracks stays covered.
	//
	// Bandwidth cost is nil: these are sub-kilobyte responses, and the
	// busiest of them (/auth/refresh) fires once per session per ~14 minutes.
	//
	// limiterPath rather than c.Path(), for exactly the reason spelled out on
	// limiterPath: Fiber routes on a lowercased, slash-trimmed path, so a GET
	// of "/API/v1/auth/me/" reaches the handler while a raw comparison misses
	// it. The bare "/api/v1/auth" is named separately because the prefix's
	// trailing slash would not match it — it routes nowhere today, and the
	// point is that it would not need revisiting if it ever did.
	p := limiterPath(c)
	if p == authCookieScope || strings.HasPrefix(p, authCookieScopePrefix) {
		return true
	}

	// Rule 3 — never compress a download's redeem. Its binding cookie is the
	// same causation scope as Rule 2's refresh cookie, and what it streams is an
	// archive or a file that does not compress. Nor the support bundle, a zip whose
	// stream must end in an error when it is cut short, which compressing would hide.
	if strings.HasPrefix(p, routerFold(handlers.DownloadPathPrefix)) || p == routerFold(handlers.SupportBundlePath) {
		return true
	}

	// Rule 4 — never compress the web UI's assets here: the file server does, once
	// each, and keeps the copy (RegisterFrontend).
	return isHashedAsset(c)
}

// authCookieScopePrefix names the part of the API the refresh cookie is scoped
// to, and therefore the only part a browser will authenticate automatically.
// It is handlers.RefreshCookiePath itself — the Path attribute the cookie is
// actually issued with — rather than a literal that matches it today.
//
// That indirection is the point. This value and the cookie's Path have to be
// the same string or the compression exclusion stops mirroring the credential
// it exists to protect, and until now a comment was the only thing holding
// them together. The trailing slash is the part that bites: RFC 6265 §5.1.4
// makes "/api/v1/auth" match a neighbour like "/api/v1/auth-debug", so
// dropping it would widen both the cookie AND this exclusion onto a path that
// is not auth at all. Deriving the value means it cannot drift here without
// also drifting on the wire, where TestRefreshCookie_PathIsTheExportedScope
// sees it; TestCompressionSkipped_Decisions pins that the exclusion does not
// reach that neighbour, and TestCompressionExclusion_TracksTheRefreshCookiePath
// pins that it is still derived rather than re-copied.
//
// The direction is forced: internal/api imports internal/api/handlers, so the
// constant has to be exported from handlers and read here. Exporting it the
// other way round would be an import cycle.
const authCookieScopePrefix = handlers.RefreshCookiePath

// authCookieScope is the same subtree without the trailing slash — needed
// because limiterPath has already stripped trailing slashes by the time it is
// compared, so the bare subtree root has to be matched by equality rather than
// by the prefix. Derived, not written out, for the reason above.
var authCookieScope = strings.TrimSuffix(authCookieScopePrefix, "/")

// clusterCreateLimiter caps POST /api/v1/clusters at 10/min/IP.
//
// That endpoint is the one place Nexara can be handed a Proxmox password, and
// in bootstrap mode every call spends a real /access/ticket attempt against the
// operator's hypervisor. Without a dedicated cap the general limiter's much
// larger budget would make Nexara a convenient password-spraying proxy onto a
// cluster it is trusted to reach.
//
// Attached to the ROUTE rather than via app.Use, for two reasons:
//
//   - A path-matching Next() cannot be written safely at app level. Fiber routes
//     on a lowercased, slash-trimmed path (CaseSensitive and StrictRouting are
//     both false), so "POST /API/v1/Clusters" reaches this handler while a
//     comparison against "/api/v1/clusters" does not match it — the limiter
//     would be skipped by a request that still spends a login attempt. (The
//     slash-trimmed spellings of a POST no longer reach the handler at all:
//     refuseTrailingSlashWrites answers them first. The case-folded ones do.)
//   - App-level middleware runs before the group's authRequired, so anonymous
//     traffic could drain the bucket and lock legitimate onboarding out.
//     Behind a proxy with TRUSTED_PROXIES unset every client shares one bucket,
//     which makes that a one-line denial of service.
//
// Per-IP rather than per-user because the limiter still runs before the handler
// resolves the actor; manage:cluster is enforced inside Create.
func (s *Server) clusterCreateLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        10,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":cluster-create"
		},
	})
}

// guestMonitorLimiter caps the QEMU monitor and sendkey routes at 60 a minute per
// user, in one bucket: each call types into a running guest or runs a command in
// its monitor, so a script holding a session cannot flood either.
func (s *Server) guestMonitorLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        60,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":guest-monitor"
			}
			return c.IP() + ":guest-monitor"
		},
	})
}

// mappingUsageLimiter caps GET .../usb-mappings/:mapping_id/usage and
// GET .../pci-mappings/:mapping_id/usage at 10/min per user, the two together:
// buildRegistry makes ONE instance and both routes take it, so a user's checks
// of either kind spend the same budget — a second instance would give each
// user ten of each.
//
// Each call reads the configuration of every VM in the cluster — one Proxmox
// request per VM — and the routes are open to view:vm, which every built-in
// Viewer holds, so under the general limiter's budget a read-only account
// could multiply its requests into Proxmox by the size of the cluster. The
// SPA asks once per delete confirmation. The handlers also cap the scans in
// flight, per user and per cluster, in one pool for both kinds
// (mappingUsageScans in handlers/resource_mappings.go).
//
// Keyed on the user, unlike the per-IP limiters, because it can be: route
// limiters run after authRequired, which has set user_id. Per IP, everyone
// behind one NAT — or behind a proxy while TRUSTED_PROXIES is unset — would
// share ten checks a minute, and any one of them could spend them all. The IP
// is the fallback for a request without a user, which does not reach here.
//
// Attached to the routes rather than app-level, for the reasons spelled out on
// clusterCreateLimiter: a path-matching Next() cannot be written safely, and
// app-level middleware runs before authRequired.
func (s *Server) mappingUsageLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:          10,
		Expiration:   1 * time.Minute,
		KeyGenerator: mappingUsageLimiterKey,
	})
}

// mappingUsageLimiterKey is mappingUsageLimiter's bucket: the user when there
// is one, else the IP.
func mappingUsageLimiterKey(c fiber.Ctx) string {
	if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
		return "user:" + uid.String() + ":mapping-usage"
	}
	return c.IP() + ":mapping-usage"
}

// The two routes that end sessions are each capped per SESSION, on the route, and
// the caps are these: five calls a minute of sign-out everywhere, thirty of ending
// one session. They are constants so that the registry's Descriptions and the API
// reference state the figures the limiters have, and tests hold them there
// (TestDocs_TheSessionEndingCapsAreStatedWhereTheyAreDocumented).
const (
	logoutAllRateLimit     = 5
	sessionRevokeRateLimit = 30
)

// logoutAllLimiter caps POST /api/v1/auth/logout-all at logoutAllRateLimit (5) a
// minute per session (sessionLimiterSubject).
//
// Logout-all is a loop and not a guess: it ends every session of the account, so
// a caller that can repeat it keeps the owner signed out — every session the
// owner opens is gone at the next call. An API key never gets as far as this
// limiter: the route is InteractiveOnly and the gate runs ahead of it, so a leaked
// key can neither loop the route nor spend the owner's bucket.
//
// What this limiter does is bound how fast THIS route can be spent: five calls a
// minute for the session, from every address together. It is not a bound on what a
// stolen access token can do overall. The token can still end sessions through
// DELETE /auth/sessions/:id, at that route's own cap (sessionRevokeLimiter), for as
// long as it lives; and the remedy stays with the OWNER, who signs out everywhere
// (this route) and changes the password (which ends every session too).
//
// Keyed on the session and attached to the route, and NOT a member of
// authLimitedPaths, for one reason: that set is a bucket per address that runs
// before authentication and is shared with login, so anyone with no credentials at
// all — from one address, or from every client behind a proxy while TRUSTED_PROXIES
// is unset — could drain it and refuse the owner the remedy for a token thief,
// "sign out everywhere". A route limiter runs after authRequired and the gate, so
// only the account's own authenticated sessions spend its bucket — and each session
// its own: a bucket per user would let the holder of one stolen session spend the
// owner's, and keep the owner's own sign-out everywhere at 429. Five is a working
// budget for a person (one press of the button, a retry or two) and far from a
// loop.
func (s *Server) logoutAllLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:          logoutAllRateLimit,
		Expiration:   1 * time.Minute,
		KeyGenerator: logoutAllLimiterKey,
	})
}

// logoutAllLimiterKey is logoutAllLimiter's bucket (sessionLimiterSubject).
func logoutAllLimiterKey(c fiber.Ctx) string {
	return sessionLimiterSubject(c) + ":logout-all"
}

// sessionLimiterSubject is whose bucket a per-caller route limiter spends: the
// session the access token names, so that one session cannot spend another's; the
// user for a token that names none (issued before tokens named their session); the
// IP for a request without a user, which does not reach these limiters.
func sessionLimiterSubject(c fiber.Ctx) string {
	if sid, ok := c.Locals(handlers.LocalsSessionID).(uuid.UUID); ok && sid != uuid.Nil {
		return "session:" + sid.String()
	}
	if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
		return "user:" + uid.String()
	}
	return c.IP()
}

// sessionRevokeLimiter caps DELETE /api/v1/auth/sessions/:id at
// sessionRevokeRateLimit (30) a minute per session (sessionLimiterSubject).
//
// Ending one session is sign-out everywhere one device at a time. A caller that can
// list the account's sessions (GET /auth/sessions, an interactive session's route)
// and end each new one in a loop keeps the owner signed out as surely as a loop of
// logout-all — keeping its own session meanwhile — and with no limiter of its own it
// would never meet logoutAllLimiter's cap: the first probe sent two hundred of
// them for one user, all answered 204. So the route has a cap of its own, per session,
// after the InteractiveOnly gate for the reasons logoutAllLimiter gives (a refused
// key spends none of it), and a larger one, because ending several devices in one
// sitting is what a person does with this route: thirty a minute is a long way from
// a loop and from the way anyone uses it.
//
// A separate instance, not logoutAllLimiter's: ending one session and ending every
// session are different budgets, and sharing one would let a handful of single
// revokes refuse the owner's sign-out everywhere. Like it, this bounds how fast this
// route can be spent and not what a stolen token can do overall: the token can still
// end every session through logout-all, at its own cap.
func (s *Server) sessionRevokeLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:          sessionRevokeRateLimit,
		Expiration:   1 * time.Minute,
		KeyGenerator: sessionRevokeLimiterKey,
	})
}

// sessionRevokeLimiterKey is sessionRevokeLimiter's bucket (sessionLimiterSubject).
func sessionRevokeLimiterKey(c fiber.Ctx) string {
	return sessionLimiterSubject(c) + ":session-revoke"
}

// veeamConnectLimiter caps the Veeam endpoints that spend a real logon at
// 10/min/IP — create, update and test.
//
// Same reasoning as clusterCreateLimiter, and a worse target: every one of
// these calls performs an OAuth2 password grant against a VBR server that is
// usually Active-Directory-backed, with a `DOMAIN\user` credential. Under the
// general limiter's budget an authenticated manage:veeam holder could spray
// hundreds of domain logons a minute through Nexara's IP, and repeated /test
// calls against a stored account are a one-liner lockout DoS.
//
// Attached to the route rather than app-level, for the reasons spelled out on
// clusterCreateLimiter: a path-matching Next() cannot be written safely, and
// app-level middleware runs before authRequired.
func (s *Server) veeamConnectLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        10,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":veeam-connect"
		},
	})
}

// nutConnectLimiter caps the NUT routes that dial a server (create, probe,
// update, test) at 10/min/IP, for veeamConnectLimiter's reason: each one can
// send a stored or supplied upsd credential to an address of the caller's
// choosing.
func (s *Server) nutConnectLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        10,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":nut-connect"
		},
	})
}

// upsCommandLimiter caps the UPS command and variable routes at 30 a minute
// per user. Not nutConnectLimiter: that bucket is per address and spent before
// the permission check, so anyone signed in, or every client behind a proxy
// while TRUSTED_PROXIES is unset, could drain it and refuse an operator the
// command that cancels a shutdown. Each run dials upsd once.
func (s *Server) upsCommandLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        30,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":ups-command"
			}
			return c.IP() + ":ups-command"
		},
	})
}

// portalPowerLimiter caps a portal user's power requests at 30 a minute: each starts a
// Proxmox task. Per user, as upsCommandLimiter is, so one customer cannot spend another's.
func (s *Server) portalPowerLimiter() fiber.Handler { return s.portalUserLimiter("portal-power") }

// portalAddressLimiter caps a portal user's address reads at 30 a minute, in a bucket of
// their own: each can dial a guest agent, and polling them must never refuse a power request.
func (s *Server) portalAddressLimiter() fiber.Handler { return s.portalUserLimiter("portal-addresses") }

func (s *Server) portalUserLimiter(name string) fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        30,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":" + name
			}
			return c.IP() + ":" + name
		},
	})
}

// portalConsoleLimiter caps a person's portal console mints at 20 a minute, per
// user, after authentication: the per-address bucket alone is shared by everyone
// behind one proxy, and each console costs a vncproxy process on a node.
func (s *Server) portalConsoleLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        20,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":portal-console"
			}
			return c.IP() + ":portal-console"
		},
	})
}

// backupArchiveRefreshLimiter caps the backup archive Refresh at 10 a minute
// per user: each one lists every backup storage of the cluster, a share that
// stops answering costing its 30 s bound. Per user, as upsCommandLimiter is, so
// one caller cannot spend an operator's bucket.
func (s *Server) backupArchiveRefreshLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        10,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":backup-archive-refresh"
			}
			return c.IP() + ":backup-archive-refresh"
		},
	})
}

// backupConfigReadLimiter caps the two reads of the configuration a backup holds
// (a PBS snapshot's identity and an archive's config) at 20 a minute per user, the
// two together. Each runs vzdump extractconfig in pvedaemon, which has three
// workers and takes over a second a read, so a loop of either at view:backup
// could keep every worker busy.
func (s *Server) backupConfigReadLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        20,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			if uid, ok := c.Locals("user_id").(uuid.UUID); ok {
				return "user:" + uid.String() + ":backup-config-read"
			}
			return c.IP() + ":backup-config-read"
		},
	})
}

// veeamControlLimiter caps the Veeam job-control endpoints at 30/min/IP.
//
// A SEPARATE instance from veeamConnectLimiter, not a shared one, and that is
// the deliberate opposite of the note on the routes that share theirs. Job
// control is a routine action an operator repeats — start, watch, stop, read
// the log — while add/edit/test are one-offs. Sharing one 10/min budget would
// let an afternoon of ordinary job control lock an operator out of registering
// a server, and would let a fumbled add-server flow block a stop.
//
// Higher than 10 for the same reason, and still bounded: every one of these
// calls mints its own OAuth2 password grant against a domain-backed VBR
// server, so an unbounded route here is the same domain-logon spraying
// primitive veeamConnectLimiter exists to cap.
func (s *Server) veeamControlLimiter() fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        30,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":veeam-control"
		},
	})
}

// fingerprintFetchLimiter caps POST /api/v1/clusters/fetch-fingerprint at
// 30/min/IP.
//
// The endpoint dials an arbitrary caller-supplied host to read its
// certificate. It spends no credential, so it is not the spraying risk
// clusterCreateLimiter guards — but under the general limiter it was 600
// outbound TLS probes a minute, and the 200-vs-502 split is a clean
// "is something listening here" oracle. It is shared by the cluster, PBS and
// Veeam add-flows, so the cap is looser than the 10/min on the creates it
// precedes: a human fumbling the certificate step must not lock themselves
// out of the create that follows it.
//
// Each route that takes one gets an instance and a bucket of its own, named by
// bucket: in Redis two instances with one key would be one budget.
func (s *Server) fingerprintFetchLimiter(bucket string) fiber.Handler {
	return s.sharedLimiter(limiter.Config{
		Max:        30,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP() + ":" + bucket
		},
	})
}

// limiterPath returns the request path the way Fiber ROUTED it, which is the
// only spelling a path-matching limiter can safely compare against.
//
// Fiber builds a lowercased, slash-trimmed detectionPath and matches routes on
// that, while c.Path() returns the raw path — CaseSensitive and StrictRouting
// are both false here. A limiter gating on the raw path therefore steps aside
// for spellings that still reach the handler:
//
//	GET /api/v1/auth/oidc/authorize/   the auth limiter's exact match misses
//	                                   it, and the general limiter's
//	                                   "/api/v1/auth/" prefix still matches, so
//	                                   it is skipped too — the OIDC flow ends
//	                                   up with NO rate limit at all
//	POST /API/v1/auth/login            auth limiter skipped; the general
//	                                   limiter applies its far larger budget
//	                                   instead
//
// A write spelled with a trailing slash — POST /api/v1/auth/login/, the
// spelling that once left login with no limit at all — no longer reaches its
// handler: refuseTrailingSlashWrites refuses it. The limiters run ahead of
// that gate and still count it, which TestAuthLimiterCannotBeSpelledAround
// pins.
//
// Route-attached limiters (see clusterCreateLimiter) do not need this, because
// matching is Fiber's job by then.
// The three auth-facing rate limiters select their traffic by PATH rather
// than by route, because they are mounted app-wide with Use rather than on
// each route. That works — every request passes through them, registry and
// legacy alike — but it means the limiter and the route agree only by
// spelling, and nothing about a route's declaration mentions the cap that
// protects it.
//
// Hoisting the paths out of the closures is what makes that agreement
// checkable: TestGuard_RateLimitedPathsAreRegisteredRoutes asserts every
// entry below still names a route the server mounts, so renaming or
// reshaping one of these paths fails the build instead of silently taking
// its brute-force cap off. The comparison uses the same normalisation
// limiterPath applies, since that is what the closures compare against.
var (
	// authLimitedPaths are the login, current-password and TOTP-code paths capped
	// at 15 attempts per minute per IP, in one bucket.
	//
	// Change-password checks the caller's CURRENT password, so it is a second
	// place to guess the secret login guards, and it is reachable with nothing
	// but a bearer token. Until it was listed here it had no per-IP cap at all,
	// because everything under /api/v1/auth/ is exempt from the general limiter.
	//
	// Logout-all and DELETE /auth/sessions/:id are deliberately NOT here: a path in
	// this set shares a bucket that anyone can drain without authenticating, which
	// for the remedy against a stolen token is a denial of service (logoutAllLimiter
	// and sessionRevokeLimiter cap them per session).
	// TestGuard_CredentialRoutesKeepTheirRateLimit holds both out.
	//
	// The last two are the OIDC flow, which is unauthenticated and does real
	// work on every call: /authorize performs an outbound discovery fetch to
	// the IdP and writes a 10-minute Redis state key. Everything under
	// /api/v1/auth/ is exempt from the general limiter, so without them an
	// anonymous loop can pin the server on outbound HTTP, hammer the
	// operator's IdP, and grow the Redis instance that also holds sessions.
	authLimitedPaths = map[string]bool{
		"/api/v1/auth/login":                          true,
		"/api/v1/auth/register":                       true,
		"/api/v1/auth/change-password":                true,
		"/api/v1/auth/totp/setup":                     true,
		"/api/v1/auth/totp/setup/sso-step-up":         true,
		"/api/v1/auth/totp/verify-login":              true,
		"/api/v1/auth/totp":                           true,
		"/api/v1/auth/totp/recovery-codes/regenerate": true,
		"/api/v1/auth/oidc/authorize":                 true,
		"/api/v1/auth/oidc/callback":                  true,
		"/api/v1/auth/password-setup":                 true,
		"/api/v1/auth/password-setup/check":           true,
		"/api/v1/auth/password-reset":                 true,
		"/api/v1/auth/password-reset/check":           true,
		"/api/v1/auth/password-reset/request":         true,
	}

	// authProbePaths are the anonymous reads capped at 60 a minute per IP, in one
	// bucket: whether the install has a user and whether SSO is on (one boolean
	// each from an indexed read), and the OIDC code exchange (a 5-second
	// single-use key).
	authProbePaths = map[string]bool{
		"/api/v1/auth/setup-status":        true,
		"/api/v1/auth/sso-status":          true,
		"/api/v1/auth/oidc/token-exchange": true,
	}
)

const (
	// refreshLimitedPath is capped separately, at 30/min/IP.
	refreshLimitedPath = "/api/v1/auth/refresh"

	// wsTokenLimitedPath is capped separately, at 60/min/IP.
	wsTokenLimitedPath = "/api/v1/auth/ws-token"

	// consoleTokenLimitedPath is capped separately, at 60/min/IP, and so is a
	// PBS server's (isConsoleTokenMint), in the same bucket.
	consoleTokenLimitedPath = "/api/v1/auth/console-token"
)

// isConsoleTokenMint reports whether path (already folded, see limiterPath) mints
// a console token: the auth route, a PBS server's shell
// (/api/v1/pbs-servers/{id}/console-token) or a portal machine's console
// (/api/v1/portal/machines/{id}/console-token).
func isConsoleTokenMint(path string) bool {
	if path == consoleTokenLimitedPath {
		return true
	}
	for _, prefix := range []string{"/api/v1/pbs-servers/", "/api/v1/portal/machines/"} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			return strings.HasSuffix(rest, "/console-token") && strings.Count(rest, "/") == 1
		}
	}
	return false
}

// routerFold lower-cases path the way Fiber's router does for its detection path
// (appendLowerASCII, helpers.go in v3.7.0): ASCII letters only. strings.ToLower
// folds Unicode too ("İ" and "K" to "i" and "k"), which would have a gate match
// a path the router does not.
func routerFold(path string) string {
	return casestrings.ToLower(path)
}

func limiterPath(c fiber.Ctx) string {
	p := routerFold(c.Path())
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

// spendsGeneralBudget reports whether a request for path (see limiterPath) counts
// against the general limiter: the API's do, but for the auth subtree, and so does
// the health check, which pings the database for anyone. The rest is the WebSocket
// upgrades and the web UI's files. RegisterFrontend answers every path no route has,
// so a route added outside /api/v1 is counted only once it is named here;
// TestGuard_EveryRouteSpendsTheGeneralBudget fails until it is.
func spendsGeneralBudget(path string) bool {
	return path == "/healthz" || isAPIPath(path) && !strings.HasPrefix(path, authCookieScopePrefix)
}

// authRequired returns middleware that rejects unauthenticated requests.
func (s *Server) authRequired() fiber.Handler {
	return func(c fiber.Ctx) error {
		if s.jwtService == nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Auth not configured")
		}

		token := extractBearerToken(c)
		if token == "" {
			return fiber.NewError(fiber.StatusUnauthorized, "Missing authorization token")
		}

		if strings.HasPrefix(token, handlers.APIKeyTokenPrefix) {
			if err := s.authenticateAPIKey(c, token); err != nil {
				return err
			}
			return c.Next()
		}

		claims, err := s.jwtService.ValidateAccessToken(token)
		if err != nil {
			return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired token")
		}

		// Only an interactive session's access token authenticates an API request.
		// Scoped console tokens are single-purpose — they ONLY authorize a specific
		// WebSocket upgrade — and so are WS-hub tokens, which only authorize the /ws
		// upgrade; a leaked one must not be usable to call other endpoints. The
		// question is asked in the positive, of the one predicate (Claims.IsSession),
		// so that a kind of token added later is refused here until it is taught to
		// Claims.Kind, and not admitted until somebody adds a third test.
		if !claims.IsSession() {
			return fiber.NewError(fiber.StatusUnauthorized, refusedTokenMessage(claims))
		}

		c.Locals("user_id", claims.UserID)
		c.Locals("email", claims.Email)
		c.Locals("role", claims.Role)
		// An access token is an interactive session — the predicate above said so.
		// This is the only value the registry's InteractiveOnly gate admits, so a
		// request authenticated any other way — or by something added later that
		// forgot to say how — is refused there.
		c.Locals(handlers.LocalsAuthMethod, handlers.AuthMethodSession)
		c.Locals(handlers.LocalsSessionID, claims.SessionID)

		if s.rbacEngine != nil {
			c.Locals("rbac_engine", s.rbacEngine)
		}
		s.setPortalLoader(c)

		return c.Next()
	}
}

// refusedTokenMessage says, for a client's benefit, why a validly signed token is
// refused as API authentication: it is a console or hub token, or claims this code
// has no kind for. The decision is Claims.IsSession's; this is only the wording.
func refusedTokenMessage(claims *auth.Claims) string {
	switch claims.Kind() {
	case auth.TokenKindConsole:
		return "Console-scoped token cannot be used for API requests"
	case auth.TokenKindWSHub, auth.TokenKindWSPortal:
		return "WS-scoped token cannot be used for API requests"
	default:
		return "Token cannot be used for API requests"
	}
}

// authOptional returns middleware that extracts auth info if present, but doesn't require it.
func (s *Server) authOptional() fiber.Handler {
	return func(c fiber.Ctx) error {
		if s.jwtService == nil {
			return c.Next()
		}

		token := extractBearerToken(c)
		if token == "" {
			return c.Next()
		}

		if strings.HasPrefix(token, handlers.APIKeyTokenPrefix) {
			// Best-effort: a key that is refused continues unauthenticated. A lookup
			// that could not answer is not a refusal, and is answered as such.
			if err := s.authenticateAPIKey(c, token); err != nil {
				var fe *fiber.Error
				if errors.As(err, &fe) && fe.Code == fiber.StatusServiceUnavailable {
					return err
				}
				return c.Next()
			}
			return c.Next()
		}

		claims, err := s.jwtService.ValidateAccessToken(token)
		if err != nil {
			return c.Next()
		}

		// Scoped console / WS-hub tokens — and any kind that is not a session — must
		// not be treated as general-purpose auth: the same predicate authRequired asks.
		if !claims.IsSession() {
			return c.Next()
		}

		c.Locals("user_id", claims.UserID)
		c.Locals("email", claims.Email)
		c.Locals("role", claims.Role)
		// Whoever has a user_id has a method (authRequired does the same).
		c.Locals(handlers.LocalsAuthMethod, handlers.AuthMethodSession)
		c.Locals(handlers.LocalsSessionID, claims.SessionID)

		return c.Next()
	}
}

// extractBearerToken extracts the JWT from the Authorization header. The reading
// is auth.BearerToken's, which Logout's ownership check shares, so that both see
// the same token in a request.
func extractBearerToken(c fiber.Ctx) string {
	return auth.BearerToken(c.Get("Authorization"))
}

// apiKeyUncheckedMessage is the 503 of an API key whose lookup could not answer.
const apiKeyUncheckedMessage = "The API key could not be checked right now; try again shortly."

// defaultAPIKeyLookupTimeout bounds authenticateAPIKey's lookup: handlers' authDBTimeout.
const defaultAPIKeyLookupTimeout = 15 * time.Second

// authenticateAPIKey validates an nxra_ prefixed API key token and sets
// the user identity in Fiber locals. Returns an error on failure.
func (s *Server) authenticateAPIKey(c fiber.Ctx, token string) error {
	if s.queries == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Database not configured")
	}

	// Bounded, as every other authentication lookup is (handlers' authDBTimeout):
	// anyone can send a string that starts nxra_, the /auth/ paths skip the general
	// limiter, and a lookup left to wait on a starved pool would hold the request —
	// and the liveness check every other request needs — for as long as it likes.
	timeout := s.apiKeyLookupTimeout
	if timeout <= 0 {
		timeout = defaultAPIKeyLookupTimeout
	}
	ctx, cancel := context.WithTimeout(c.Context(), timeout)
	keyHash := auth.HashToken(token)
	row, err := s.queries.GetAPIKeyByHash(ctx, keyHash)
	cancel()
	if err != nil {
		// GetAPIKeyByHash filters revoked and expired keys, so no row is the only
		// answer that says the key is bad. Anything else is a lookup that could not
		// answer, and a client holding a good key must not be told to discard it.
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired API key")
		}
		slog.Warn("API key lookup failed; the key was neither accepted nor refused", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, apiKeyUncheckedMessage)
	}
	if !row.UserIsActive {
		return fiber.NewError(fiber.StatusUnauthorized, "User account is inactive")
	}

	c.Locals("user_id", row.UserID)
	c.Locals("email", row.UserEmail)
	c.Locals("role", row.UserRole)
	// How the caller authenticated, for the registry's InteractiveOnly gate — one
	// set of constants for the writers and that reader.
	c.Locals(handlers.LocalsAuthMethod, handlers.AuthMethodAPIKey)
	c.Locals(handlers.LocalsAPIKeyID, row.ID)

	if s.rbacEngine != nil {
		c.Locals("rbac_engine", s.rbacEngine)
	}
	s.setPortalLoader(c)

	// Update last_used asynchronously to avoid adding latency.
	keyID := row.ID
	ip := c.IP()
	if len(ip) > 45 { // max IPv6 length
		ip = ip[:45]
	}
	go func() { //nolint:gosec // G118: intentionally detached — async last_used update must outlive the request (Fiber recycles the request context)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if updateErr := s.queries.UpdateAPIKeyLastUsed(ctx, db.UpdateAPIKeyLastUsedParams{
			ID:         keyID,
			LastUsedIp: pgtype.Text{String: ip, Valid: ip != ""},
		}); updateErr != nil {
			slog.Default().Warn("failed to update API key last_used", "error", updateErr)
		}
	}()

	return nil
}

// wirePathMax bounds the wire spelling an access-log line repeats.
const wirePathMax = 256

// wirePathSuffix is what an access-log line adds after the routed path (c.Path())
// when the request spelled it otherwise on the wire: Fiber 3.6 resolves dot
// segments and decodes unreserved escapes before routing, so a probe such as
// /api/v1/x/../y or %41 would otherwise be logged as the path it was routed to.
// "" when the two agree. The original carries no query string (fasthttp's
// PathOriginal stops at "?"). Each byte outside printable ASCII is written as
// %XX, so the line holds no control character, and the spelling is cut after
// wirePathMax of its bytes with a trailing "…".
func wirePathSuffix(original []byte, routed string) string {
	if string(original) == routed {
		return ""
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString(" (sent as ")
	for i, c := range original {
		if i == wirePathMax {
			b.WriteString("…")
			break
		}
		if c <= ' ' || c >= 0x7f {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
			continue
		}
		b.WriteByte(c)
	}
	b.WriteString(")")
	return b.String()
}

// setPortalLoader hands the portal gate its loader, next to rbac_engine. With
// none the gate answers 500 (RequirePortalPermission), never lets a caller by.
func (s *Server) setPortalLoader(c fiber.Ctx) {
	if s.portalDirectory != nil {
		c.Locals(handlers.LocalsPortalLoader, s.portalDirectory)
	}
}
