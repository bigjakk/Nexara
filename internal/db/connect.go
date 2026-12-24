package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// startupAttempts bounds how long startup waits for the database: 30 tries, the
// wait between them doubling from 1 s to 5 s, 137 s in all. An orchestrator such
// as Docker Swarm or Kubernetes does not order service startup, and a database
// that is restarting or full (too many clients) comes back.
const startupAttempts = 30

// ConnectWithRetry attempts to connect to PostgreSQL, retrying with exponential
// backoff. This is necessary for orchestrators like Docker Swarm and Kubernetes
// where service startup order is not guaranteed.
func ConnectWithRetry(ctx context.Context, databaseURL string, logger *slog.Logger) (*pgxpool.Pool, error) {
	var pool *pgxpool.Pool
	lastFull := new(atomic.Int64) // one "no free slot" line a minute across the retries
	err := retryConnect(ctx, logger, "pool", func() (bool, error) {
		p, err := newAppPool(ctx, databaseURL, logger, lastFull)
		if err != nil {
			return true, err
		}
		if err := p.Ping(ctx); err != nil {
			p.Close()
			return true, fmt.Errorf("ping failed: %w", err)
		}
		pool = p
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	return pool, nil
}

// retryConnect calls try until it succeeds, fails with an error it reports will
// not pass, or has failed startupAttempts times. try returns its error as it may
// be logged.
func retryConnect(ctx context.Context, logger *slog.Logger, conn string, try func() (retryable bool, err error)) error {
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		retryable, err := try()
		if err == nil {
			if attempt > 1 {
				logger.Info("connected to database", "connection", conn, "attempt", attempt)
			}
			return nil
		}
		if !retryable {
			return err
		}
		if attempt == startupAttempts {
			return fmt.Errorf("database not reachable after %d attempts: %w", startupAttempts, err)
		}

		logger.Warn("database not ready, retrying...", "connection", conn, "attempt", attempt, "backoff", backoff, "error", err)

		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled waiting for database: %w", ctx.Err())
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 5*time.Second)
	}
}

// canonicalURL returns a postgres:// DATABASE_URL re-encoded so that net/url,
// libpq and pgx read it alike, with the meaning it has always had here.
//
// Up to v5.10 pgx read a URL with net/url. Since v5.11 it reads one as libpq
// does: the password ends at the first "@" instead of the last, "+" in a query
// value is a plus, "#" is data, the last of a repeated key wins, and a port
// belongs to its own host only ("h1,h2:6432" was 6432 on both). Compose
// pastes POSTGRES_PASSWORD into DATABASE_URL unescaped, so a password "p@ss"
// that has always worked would become "p", sent to the host "ss@nexara-db". So
// the URL is read once, by net/url, and handed on with every reserved character
// escaped. The pool and the migrator both use it, so they cannot disagree.
//
// A keyword/value string is returned as it is. The error withholds the value:
// net/url's own quotes the URL, password included.
func canonicalURL(databaseURL string) (string, error) {
	if requireURLForm(databaseURL) != nil {
		return databaseURL, nil
	}
	u, err := url.Parse(databaseURL)
	if err != nil {
		return "", errors.New("DATABASE_URL is not a valid URL (value withheld from logs)")
	}
	var out strings.Builder
	out.WriteString("postgres://")
	if u.User != nil {
		out.WriteString(escapeURLPart(u.User.Username()))
		if password, ok := u.User.Password(); ok {
			out.WriteString(":" + escapeURLPart(password))
		}
		out.WriteString("@")
	}
	out.WriteString(strings.ReplaceAll(sharedPort(u.Host), "%", "%25")) // an IPv6 zone
	if u.Path != "" {
		out.WriteString("/" + escapeURLPart(strings.TrimLeft(u.Path, "/")))
	}
	query := u.Query()
	sep := "?"
	for _, key := range slices.Sorted(maps.Keys(query)) {
		out.WriteString(sep + escapeURLPart(key) + "=" + escapeURLPart(query.Get(key)))
		sep = "&"
	}
	return out.String(), nil
}

// sharedPort gives every host of a list a port when only some have one: the first
// one given, as pgx did up to v5.10.
func sharedPort(hostList string) string {
	hosts := strings.Split(hostList, ",")
	var ports []string
	for i, host := range hosts {
		if colon := strings.LastIndexByte(host, ':'); colon > strings.LastIndexByte(host, ']') {
			hosts[i] = host[:colon]
			ports = append(ports, host[colon+1:])
		}
	}
	if len(ports) == 0 || len(ports) == len(hosts) {
		return hostList
	}
	for i := range hosts {
		port := ports[0]
		if i < len(ports) {
			port = ports[i]
		}
		hosts[i] += ":" + port
	}
	return strings.Join(hosts, ",")
}

// escapeURLPart escapes everything but letters, digits and "-_.~", a space as
// "%20": in a query net/url reads "+" as a space and libpq does not.
func escapeURLPart(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
