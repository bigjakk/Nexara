package api

import (
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
)

// corsAllowOrigins converts the comma-separated CORS_ALLOW_ORIGINS config value
// into the []string that Fiber v3's cors middleware expects (v2 accepted a raw
// comma-string): the origins it names, "*" when it names "*", and none when it
// names none, the default, under which no CORS headers are sent at all: the SPA is
// served from the API's own origin and needs none. The cors middleware sets no
// credentials here, so a wildcard origin is valid and does not trip v3's
// AllowCredentials+"*" guard. An entry cors would refuse (a bare host, a path,
// "null") is left out and returned in skipped: cors.New panics on one, which would
// stop Nexara from starting over a typo in a setting it used to ignore under Docker.
func corsAllowOrigins(raw string) (origins, skipped []string) {
	for _, o := range strings.Split(raw, ",") {
		switch o = strings.TrimSpace(o); {
		case o == "":
		case o == "*": // Fiber reads a "*" among others as any origin: say so
			return []string{"*"}, nil
		case corsOriginValid(o):
			origins = append(origins, o)
		default:
			skipped = append(skipped, o)
		}
	}
	return origins, skipped
}

// corsOriginValid reports whether Fiber's cors accepts entry as an allowed origin
// (scheme://host[:port], or scheme://*.host for its subdomains). It asks cors itself,
// which panics on an entry it refuses, so the rule cannot drift from Fiber's.
func corsOriginValid(entry string) (valid bool) {
	defer func() {
		if recover() != nil {
			valid = false
		}
	}()
	cors.New(cors.Config{AllowOrigins: []string{entry}})
	return true
}

const (
	corsRefusalLogEvery   = time.Hour
	corsRefusalLogOrigins = 512 // origins remembered at once; past it a new one waits for one to age out
	corsRefusalOriginMax  = 256 // bytes of an Origin header kept
)

// corsRefusalLog logs a browser's call from another origin that the API answered
// without CORS headers, at most once an hour per origin, naming the setting that
// allows it: an operator whose own page on another origin is refused finds the fix
// in the log, not only in that browser's console. Only browsers send what
// crossOriginBrowserCall reads, so the SPA (same-origin) and non-browser clients
// never log.
type corsRefusalLog struct {
	mu       sync.Mutex
	last     map[string]time.Time // origin → when it was last logged
	fullTill time.Time            // while the map is full, no entry ages out before this
	max      int
	now      func() time.Time
	warn     func(origin, path string)
}

func newCORSRefusalLog() *corsRefusalLog {
	return &corsRefusalLog{
		last: map[string]time.Time{},
		max:  corsRefusalLogOrigins,
		now:  time.Now,
		warn: func(origin, path string) {
			slog.Warn("a browser page on another origin got no CORS headers (logged once an hour per origin); "+
				"if the page is yours, add its origin to CORS_ALLOW_ORIGINS", "origin", origin, "path", path)
		},
	}
}

// crossOriginBrowserCall reports whether a browser sent the request from a page on
// another origin: a CORS preflight, or a fetch whose Sec-Fetch-Site names another
// site or another origin on the same site. The browser decides both from the page's
// own address, so a reverse proxy rewriting Host cannot make a same-origin call look
// like one.
func crossOriginBrowserCall(c fiber.Ctx) bool {
	if c.Method() == fiber.MethodOptions && c.Get(fiber.HeaderAccessControlRequestMethod) != "" {
		return true
	}
	if !strings.EqualFold(c.Get("Sec-Fetch-Mode"), "cors") {
		return false
	}
	site := c.Get("Sec-Fetch-Site")
	return strings.EqualFold(site, "cross-site") || strings.EqualFold(site, "same-site")
}

// handle runs the rest of the chain, cors included, then logs the call if it was
// a browser's from another origin and left without Access-Control-Allow-Origin.
func (l *corsRefusalLog) handle(c fiber.Ctx) error {
	err := c.Next()
	origin := c.Get(fiber.HeaderOrigin)
	if origin == "" || len(c.Response().Header.Peek(fiber.HeaderAccessControlAllowOrigin)) > 0 ||
		!crossOriginBrowserCall(c) {
		return err
	}
	// "null" is a local file's or a sandboxed frame's origin: no entry but "*" admits
	// it, so the log's advice would be wrong for it.
	if strings.EqualFold(origin, "null") {
		return err
	}
	if len(origin) > corsRefusalOriginMax {
		origin = origin[:corsRefusalOriginMax]
	}
	if l.due(origin) {
		l.warn(origin, c.Path())
	}
	return err
}

// due reports whether origin may be logged now, and remembers it if so.
func (l *corsRefusalLog) due(origin string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if at, ok := l.last[origin]; ok && now.Sub(at) < corsRefusalLogEvery {
		return false
	}
	if len(l.last) >= l.max {
		if now.Before(l.fullTill) {
			return false
		}
		oldest := now
		for o, at := range l.last {
			if now.Sub(at) >= corsRefusalLogEvery {
				delete(l.last, o)
			} else if at.Before(oldest) {
				oldest = at
			}
		}
		if len(l.last) >= l.max {
			l.fullTill = oldest.Add(corsRefusalLogEvery)
			return false
		}
	}
	// Cloned: the origin may point into the request's buffer, which Fiber reuses.
	l.last[strings.Clone(origin)] = now
	return true
}
