package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
)

// limitedRoleDB creates a database and a role allowed limit connections to the
// server, and returns the role's URL and a superuser connection to that database.
// The role is not a superuser, which CONNECTION LIMIT would not hold. Both are
// dropped after the test.
func limitedRoleDB(t *testing.T, limit int) (roleURL string, admin *pgx.Conn) {
	t.Helper()
	adminURL := testDBURL(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%08x", rand.Uint32())
	dbName, role, password := "nexara_conn"+suffix+"test", "nexara_conn"+suffix, "pw"+suffix

	server, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = server.Close(ctx) }()
	for _, stmt := range []string{
		"CREATE DATABASE " + dbName + " TEMPLATE template0",
		fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' CONNECTION LIMIT %d", role, password, limit),
	} {
		if _, err := server.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), adminURL)
		if err != nil {
			t.Errorf("drop %s: %v", dbName, err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		for _, stmt := range []string{"DROP DATABASE IF EXISTS " + dbName + " WITH (FORCE)", "DROP ROLE IF EXISTS " + role} {
			if _, err := c.Exec(context.Background(), stmt); err != nil {
				t.Errorf("%s: %v", stmt, err)
			}
		}
	})

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	u.Path = "/" + dbName
	q := u.Query()
	q.Del("dbname")
	q.Del("database")
	u.RawQuery = q.Encode()
	admin, err = pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatalf("connect to %s: %v", dbName, err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	if _, err := admin.Exec(ctx, "GRANT USAGE, CREATE ON SCHEMA public TO "+role); err != nil {
		t.Fatalf("grant: %v", err)
	}
	u.User = url.UserPassword(role, password)
	return u.String(), admin
}

// A restart with nothing to migrate needs one connection: the version is read
// through the pool and golang-migrate's own connection is never opened, so a
// replica starts on a server with one slot free.
func TestEnsureSchema_ACurrentSchemaStartsOnOneConnection(t *testing.T) {
	t.Parallel()
	roleURL, admin := limitedRoleDB(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	latest, err := LatestMigrationVersion()
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)",
		fmt.Sprintf("INSERT INTO schema_migrations VALUES (%d, false)", latest),
		"GRANT SELECT ON schema_migrations TO PUBLIC",
	} {
		if _, err := admin.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	pool, err := ConnectWithRetry(ctx, roleURL+"&pool_max_conns=1", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if err := EnsureSchema(ctx, pool, roleURL, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("EnsureSchema on a current schema with one connection allowed: %v", err)
	}
}

// The migrator waits for a free slot instead of failing the start: its first
// connect is refused (the role's only slot is held), the slot is freed when the
// retry is logged, and a later try opens. A refused password is not waited out.
func TestNewMigrator_RetriesWhileTheServerIsFull(t *testing.T) {
	t.Parallel()
	roleURL, _ := limitedRoleDB(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	wrong, err := url.Parse(roleURL)
	if err != nil {
		t.Fatal(err)
	}
	wrong.User = url.UserPassword(wrong.User.Username(), "wrong")
	noRetry := slog.New(slog.NewTextHandler(writerFunc(func(line []byte) { t.Errorf("logged %s", line) }), nil))
	if _, _, err := NewMigrator(ctx, wrong.String(), noRetry); err == nil || !strings.Contains(err.Error(), "28P01") {
		t.Fatalf("NewMigrator with a wrong password: %v, want 28P01 at once", err)
	}

	held, err := pgx.Connect(ctx, roleURL)
	if err != nil {
		t.Fatalf("hold the slot: %v", err)
	}

	// Called from NewMigrator's own goroutine, as it logs.
	freed := false
	logger := slog.New(slog.NewTextHandler(writerFunc(func(line []byte) {
		if !freed && strings.Contains(string(line), "database not ready, retrying") {
			freed = true
			_ = held.Close(ctx)
		}
	}), nil))
	m, cleanup, err := NewMigrator(ctx, roleURL, logger)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	defer cleanup()
	if !freed {
		t.Fatal("the first connect was not refused and retried")
	}
	if _, _, err := m.Version(); !errors.Is(err, migrate.ErrNilVersion) {
		t.Fatalf("version of an empty database: %v, want ErrNilVersion", err)
	}
}

type writerFunc func([]byte)

func (f writerFunc) Write(p []byte) (int, error) { f(p); return len(p), nil }
