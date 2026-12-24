package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The pool is 10 connections, idle ones closed after 5 minutes, unless DATABASE_URL
// says otherwise, however it spells the key: pgx decodes an escaped one, and
// repair-integrity takes the keyword/value form. Never below pool_min_conns.
func TestNewAppPoolConfig_SizeIdleAndName(t *testing.T) {
	t.Parallel()
	const base = "postgres://nexara@db.example.com:5432/nexara?sslmode=disable"
	app := applicationName("nexara")
	for _, tc := range []struct {
		name, dsn string
		maxConns  int32
		idle      time.Duration
		appName   string
	}{
		{"defaults", base, 10, 5 * time.Minute, app},
		{"larger pool", base + "&pool_max_conns=25", 25, 5 * time.Minute, app},
		{"smaller pool", base + "&pool_max_conns=2", 2, 5 * time.Minute, app},
		{"escaped key", base + "&pool%5Fmax%5Fconns=3", 3, 5 * time.Minute, app},
		{"keyword/value", "host=db.example.com user=nexara dbname=nexara pool_max_conns=3", 3, 5 * time.Minute, app},
		{"idle time", base + "&pool_max_conn_idle_time=30m", 10, 30 * time.Minute, app},
		{"minimum above ten", base + "&pool_min_conns=12", 12, 5 * time.Minute, app},
		{"own application_name", base + "&application_name=custom", 10, 5 * time.Minute, "custom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := newAppPoolConfig(tc.dsn, slog.New(slog.DiscardHandler), nil)
			if err != nil {
				t.Fatalf("newAppPoolConfig: %v", err)
			}
			if got := cfg.ConnConfig.RuntimeParams["application_name"]; cfg.MaxConns != tc.maxConns || cfg.MaxConnIdleTime != tc.idle || got != tc.appName {
				t.Errorf("MaxConns %d, MaxConnIdleTime %s, application_name %q; want %d, %s, %q",
					cfg.MaxConns, cfg.MaxConnIdleTime, got, tc.maxConns, tc.idle, tc.appName)
			}
		})
	}
}

// pgx 5.11 and later read a URL as libpq does (see canonicalURL). What DATABASE_URL
// has always meant must reach pgx: compose pastes the password in unescaped.
func TestNewAppPoolConfig_ReadsTheURLAsItAlwaysHas(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, dsn, password, database, appName string }{
		{"raw @ in the password", "postgres://nexara:p@ss@db.example.com:5432/nexara?application_name=x", "p@ss", "nexara", "x"},
		{"escaped password", "postgresql://nexara:p%40s%2Fs%25+x@db.example.com:5432/nexara?application_name=x", "p@s/s%+x", "nexara", "x"},
		{"@ in the query of a URL with no path", "postgres://nexara:pw@db.example.com:5432?dbname=nexara&application_name=a@b", "pw", "nexara", "a@b"},
		{"plus is a space, the first of a repeated key wins", "postgres://nexara:pw@db.example.com:5432/nexara?application_name=a+b&application_name=c", "pw", "nexara", "a b"},
		{"fragment ignored", "postgres://nexara:pw@db.example.com:5432/nexara?application_name=x#y", "pw", "nexara", "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := newAppPoolConfig(tc.dsn, slog.New(slog.DiscardHandler), nil)
			if err != nil {
				t.Fatalf("newAppPoolConfig: %v", err)
			}
			c := cfg.ConnConfig
			if c.Host != "db.example.com" || c.Port != 5432 || c.User != "nexara" || c.Password != tc.password ||
				c.Database != tc.database || c.RuntimeParams["application_name"] != tc.appName {
				t.Errorf("read %s:%d user %q password %q database %q application_name %q", c.Host, c.Port, c.User,
					c.Password, c.Database, c.RuntimeParams["application_name"])
			}
		})
	}
	cfg, err := newAppPoolConfig("postgres://nexara:pw@db1.example.com,db2.example.com:6432/nexara?sslmode=disable", slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatalf("two hosts: %v", err)
	}
	if c := cfg.ConnConfig; c.Port != 6432 || len(c.Fallbacks) != 1 || c.Fallbacks[0].Port != 6432 {
		t.Errorf("two hosts and one port: read %s:%d and %+v, want 6432 on both", c.Host, c.Port, c.Fallbacks)
	}
	if _, err := newAppPoolConfig("postgres://nexara:s3cr3t%@db.example.com/nexara", slog.New(slog.DiscardHandler), nil); err == nil ||
		strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("a malformed escape: error %v, want one without the password", err)
	}
}

// A connection refused for want of a free slot is logged with the sizing rule, once
// a minute however many follow; other connect failures are not.
func TestBackstopTracer_LogsAFullServerOnceAMinute(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	tracer := &backstopTracer{logger: slog.New(slog.NewTextHandler(&logs, nil)), maxConns: 10, lastFull: new(atomic.Int64)}
	full := &pgconn.PgError{Code: "53300", Message: "sorry, too many clients already"}
	for _, err := range []error{fmt.Errorf("connect: %w", full), full, &pgconn.PgError{Code: "28P01"}} {
		tracer.TraceConnectEnd(context.Background(), pgx.TraceConnectEndData{Err: err})
	}
	if out := logs.String(); strings.Count(out, "no free connection slot") != 1 || !strings.Contains(out, "pool_max_conns=10") {
		t.Errorf("want one line with pool_max_conns=10, got:\n%s", out)
	}
}

// The migrator's connect is tried again while the server may still take it. A
// refused password, which pgx wraps in a ConnectError, is pinned against a real
// server in TestNewMigrator_RetriesWhileTheServerIsFull.
func TestMigratorConnectRetryable(t *testing.T) {
	t.Parallel()
	_, refused := pgconn.Connect(context.Background(), "postgres://nobody@127.0.0.1:1/none?sslmode=disable")
	if refused == nil {
		t.Fatal("connected to 127.0.0.1:1")
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"server full", fmt.Errorf("ping: %w", &pgconn.PgError{Code: "53300"}), true},
		{"server starting", &pgconn.PgError{Code: "57P03"}, true},
		{"nothing listening", refused, true},
		{"not a connect error", errors.New("syntax error"), false},
	} {
		if got := migratorConnectRetryable(tc.err); got != tc.want {
			t.Errorf("%s: retryable = %t, want %t", tc.name, got, tc.want)
		}
	}
}
