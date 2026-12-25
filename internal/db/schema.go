package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/bigjakk/nexara/migrations"
)

// EnsureSchema applies any pending SQL migrations from the embedded migrations
// FS using golang-migrate. The schema_migrations table is the single source of
// truth for migration state.
//
// On first boot of a binary upgraded from the old bespoke schema runner, this
// function seeds schema_migrations from the legacy applied_schema_files table
// so the new tracker picks up where the old one left off (one-time, idempotent).
//
// golang-migrate needs a connection of its own (see NewMigrator), so a start
// with nothing to apply reads the version through the pool and stops there: a
// restart then needs one connection, not two, and starts on a server with one
// free slot.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool, databaseURL string, logger *slog.Logger) error {
	if err := requireURLForm(databaseURL); err != nil {
		return err
	}
	if err := seedFromLegacyTable(ctx, pool, logger); err != nil {
		return fmt.Errorf("seed schema_migrations from legacy table: %w", err)
	}

	version, current, err := schemaIsCurrent(ctx, pool)
	if err != nil {
		logger.Warn("could not read the schema version; opening the migrator", "error", err)
	} else if current {
		logger.Info("database schema up to date", "version", version, "dirty", false)
		return nil
	}

	m, cleanup, err := NewMigrator(ctx, databaseURL, logger)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}

	if version, dirty, verr := m.Version(); verr == nil {
		logger.Info("database schema up to date", "version", version, "dirty", dirty)
	}
	return nil
}

// schemaIsCurrent reports whether schema_migrations records this binary's latest
// migration, applied cleanly: the one state with nothing to do. It reads the row
// as golang-migrate does (one row, LIMIT 1). No table, no row, a dirty row, an
// older version or a newer one (an older image on a newer schema, which
// golang-migrate refuses) all go to the migrator.
func schemaIsCurrent(ctx context.Context, pool *pgxpool.Pool) (version int64, current bool, err error) {
	latest, err := LatestMigrationVersion()
	if err != nil {
		return 0, false, err
	}
	var dirty bool
	err = pool.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&version, &dirty)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.As(err, &pgErr) && pgErr.Code == "42P01": // undefined_table
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	return version, version >= 0 && uint64(version) == latest && !dirty, nil
}

// Versions is what the support bundle says about the database.
type Versions struct {
	Postgres    string `json:"postgres"`
	TimescaleDB string `json:"timescaledb"`
	Schema      int64  `json:"schema"`
	SchemaDirty bool   `json:"schema_dirty"`
}

// ReadVersions reads the server's, TimescaleDB's and the schema's version. It is not a sqlc
// query because sqlc knows neither golang-migrate's table nor the system catalogs.
func ReadVersions(ctx context.Context, pool *pgxpool.Pool) (Versions, error) {
	var v Versions
	err := pool.QueryRow(ctx, `SELECT current_setting('server_version'),
		COALESCE((SELECT extversion FROM pg_extension WHERE extname = 'timescaledb'), ''),
		version, dirty FROM schema_migrations LIMIT 1`).Scan(&v.Postgres, &v.TimescaleDB, &v.Schema, &v.SchemaDirty)
	if err != nil {
		return Versions{}, fmt.Errorf("read the database versions: %w", err)
	}
	return v, nil
}

// requireURLForm refuses a DATABASE_URL that is not a URL. Only the URL form is
// accepted. golang-migrate takes everything before the first ":" as a driver
// name, so a keyword/value DATABASE_URL (host=… password=…) made it answer
// "unknown driver <that text>", password included, into the startup fatal and
// the CLI's stderr. It is refused, not converted: a second parse of the string
// would be a second reading of the credentials beside the pool's (pgx). It is
// checked on every start, migrator or not, so the refusal does not wait for the
// next upgrade.
func requireURLForm(databaseURL string) error {
	if !strings.HasPrefix(databaseURL, "postgres://") && !strings.HasPrefix(databaseURL, "postgresql://") {
		return errors.New("init migrate: DATABASE_URL must be a URL of the form " +
			"postgres://user:password@host:5432/dbname?sslmode=disable; the keyword/value form (host=... password=...) " +
			"is not supported (value withheld from logs)")
	}
	return nil
}

// NewMigrator constructs a migrate.Migrate over the embedded migration FS,
// pointed at databaseURL. Shared by the automatic startup path (EnsureSchema)
// and the `nexara migrate` operator CLI, so both always act on the exact
// migration set baked into this binary. The returned cleanup releases the
// source and database handles.
//
// The migrator has a connection of its own, not one of the pool's, because the
// pool's sessions carry the backstops (pool_backstop.go) and a migration may
// wait for a lock or run long. Its connect is retried like the pool's while the
// server is full, starting or unreachable.
func NewMigrator(ctx context.Context, databaseURL string, logger *slog.Logger) (*migrate.Migrate, func(), error) {
	if err := requireURLForm(databaseURL); err != nil {
		return nil, nil, err
	}
	// The same reading of the URL as the pool's.
	canonical, err := canonicalURL(databaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("init migrate: %w", err)
	}
	// url.Error embeds the URL, password included, and the message below ends up
	// in container logs via both the startup fatal and the migrate CLI's stderr.
	parsed, err := url.Parse(toPgx5URL(canonical))
	if err != nil {
		return nil, nil, errors.New("init migrate: DATABASE_URL is not a valid URL (value withheld from logs)")
	}
	// golang-migrate's text is not ours to trust: anything in it that spells the
	// URL or its password is replaced before it can be logged or printed.
	scrubbed := func(err error) error {
		return errors.New(withoutSecrets(withoutSecrets(err.Error(), databaseURL, parsed), canonical, parsed))
	}

	connConfig, err := pgx.ParseConfig("postgres://" + strings.TrimPrefix(toPgx5URL(canonical), "pgx5://"))
	if err != nil {
		return nil, nil, fmt.Errorf("init migrate: %w", scrubbed(err))
	}
	if connConfig.RuntimeParams["application_name"] == "" {
		connConfig.RuntimeParams["application_name"] = applicationName("nexara-migrate")
	}
	// Each try is bounded, so a host that drops packets costs seconds a try, not
	// the kernel's two-minute connect timeout. The URL's connect_timeout wins.
	if connConfig.ConnectTimeout == 0 {
		connConfig.ConnectTimeout = 10 * time.Second
	}

	var driver database.Driver
	err = retryConnect(ctx, logger, "migrator", func() (bool, error) {
		sqlDB := stdlib.OpenDB(*connConfig)
		// The database name is the URL's path, as golang-migrate's own Open passes
		// it: it names the advisory lock that keeps two migrators apart, so every
		// version of Nexara, and `nexara migrate`, must spell it alike.
		d, err := migratepgx.WithInstance(sqlDB, &migratepgx.Config{DatabaseName: parsed.Path})
		if err != nil {
			_ = sqlDB.Close()
			return migratorConnectRetryable(err), scrubbed(err)
		}
		driver = d
		return false, nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("init migrate: %w", err)
	}

	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		_ = driver.Close()
		return nil, nil, fmt.Errorf("init iofs migration source: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", driver)
	if err != nil {
		_ = src.Close()
		_ = driver.Close()
		return nil, nil, fmt.Errorf("init migrate: %w", scrubbed(err))
	}

	// migrate.Close closes both the source and database drivers.
	cleanup := func() { _, _ = m.Close() }
	return m, cleanup, nil
}

// migratorConnectRetryable reports whether a failed connect of the migrator may
// pass when tried again: the server has no free slot (53300), is starting or
// stopping (57P03, 57P01, 57P02), the connection broke (class 08), or it failed
// before the server answered (a dial, a reset, a timeout). A refused password
// or a missing database stays refused.
func migratorConnectRetryable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "53300", "57P01", "57P02", "57P03":
			return true
		}
		return strings.HasPrefix(pgErr.Code, "08")
	}
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	return errors.As(err, &connectErr) || errors.As(err, &netErr)
}

// withoutSecrets replaces in msg every spelling of the configured URL and of its
// password: as given, as handed to golang-migrate, and the password raw, query- and
// path-escaped, as canonicalURL writes it, and escaped as url.URL writes userinfo
// (a:b;c is a%3Ab;c there).
func withoutSecrets(msg, databaseURL string, parsed *url.URL) string {
	secrets := []string{databaseURL, toPgx5URL(databaseURL)}
	if pw, ok := parsed.User.Password(); ok && pw != "" {
		secrets = append(secrets, pw, url.QueryEscape(pw), url.PathEscape(pw), escapeURLPart(pw))
		if _, written, ok := strings.Cut(parsed.User.String(), ":"); ok {
			secrets = append(secrets, written)
		}
	}
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "REDACTED")
		}
	}
	return msg
}

// LatestMigrationVersion reports the highest migration version embedded in
// this binary — the version a fully migrated database should be at.
func LatestMigrationVersion() (uint64, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return 0, fmt.Errorf("read embedded migrations: %w", err)
	}
	var latest uint64
	for _, entry := range entries {
		if v, ok := parseMigrationVersion(entry.Name()); ok && v > latest {
			latest = v
		}
	}
	return latest, nil
}

// toPgx5URL rewrites a libpq-style postgres URL to the pgx5 scheme used by the
// golang-migrate pgx/v5 driver, and drops the query keys only pgxpool reads
// (poolOnlyKeys): golang-migrate opens a plain connection, which would send them
// to the server as runtime parameters and be refused at startup ("unrecognized
// configuration parameter"), and the app pool's two timeouts. Every other key
// is kept, in order, byte for byte.
func toPgx5URL(databaseURL string) string {
	var rest string
	switch {
	case strings.HasPrefix(databaseURL, "postgres://"):
		rest = strings.TrimPrefix(databaseURL, "postgres://")
	case strings.HasPrefix(databaseURL, "postgresql://"):
		rest = strings.TrimPrefix(databaseURL, "postgresql://")
	default:
		return databaseURL
	}
	return "pgx5://" + withoutPoolKeys(rest)
}

// poolOnlyKeys are the connection-string keys pgxpool.ParseConfig consumes and
// removes before connecting (pgxpool/pool.go, pgx v5.13.0).
var poolOnlyKeys = map[string]bool{
	"pool_max_conns":                true,
	"pool_min_conns":                true,
	"pool_min_idle_conns":           true,
	"pool_max_conn_lifetime":        true,
	"pool_max_conn_idle_time":       true,
	"pool_health_check_period":      true,
	"pool_max_conn_lifetime_jitter": true,
	"pool_ping_timeout":             true,
	// Not pgxpool's, but the app pool's backstops (pool_backstop.go): an
	// operator's value is meant for the app, and a migration must not be cut.
	"lock_timeout":                        true,
	"idle_in_transaction_session_timeout": true,
}

// withoutPoolKeys removes poolOnlyKeys from the query of a URL (past its scheme),
// leaving any fragment and every other pair untouched.
func withoutPoolKeys(u string) string {
	base, query, ok := strings.Cut(u, "?")
	if !ok {
		return u
	}
	query, fragment, hasFragment := strings.Cut(query, "#")
	var kept []string
	for _, pair := range strings.Split(query, "&") {
		key, _, _ := strings.Cut(pair, "=")
		if name, err := url.QueryUnescape(key); err == nil && poolOnlyKeys[name] {
			continue
		}
		kept = append(kept, pair)
	}
	out := base
	if len(kept) > 0 {
		out += "?" + strings.Join(kept, "&")
	}
	if hasFragment {
		out += "#" + fragment
	}
	return out
}

// seedFromLegacyTable seeds schema_migrations.version from the legacy
// applied_schema_files tracker so a binary upgrade does not re-apply
// migrations that were already run by the bespoke EnsureSchema.
//
// Idempotent: returns early once schema_migrations has any row, so the seed
// runs at most once per install.
func seedFromLegacyTable(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	smExists, err := tableExists(ctx, pool, "schema_migrations")
	if err != nil {
		return fmt.Errorf("check schema_migrations: %w", err)
	}
	if smExists {
		var rowCount int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&rowCount); err != nil {
			return fmt.Errorf("count schema_migrations rows: %w", err)
		}
		if rowCount > 0 {
			return nil
		}
	}

	legacyExists, err := tableExists(ctx, pool, "applied_schema_files")
	if err != nil {
		return fmt.Errorf("check applied_schema_files: %w", err)
	}
	if !legacyExists {
		return nil
	}

	maxVersion, found, err := highestLegacyVersion(ctx, pool)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version BIGINT NOT NULL PRIMARY KEY,
		dirty BOOLEAN NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	if _, err := pool.Exec(ctx,
		`INSERT INTO schema_migrations (version, dirty) VALUES ($1, FALSE) ON CONFLICT (version) DO NOTHING`,
		maxVersion,
	); err != nil {
		return fmt.Errorf("seed schema_migrations: %w", err)
	}

	logger.Info("seeded schema_migrations from legacy applied_schema_files", "version", maxVersion)
	return nil
}

func tableExists(ctx context.Context, pool *pgxpool.Pool, name string) (bool, error) {
	var exists bool
	err := pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name = $1
	)`, name).Scan(&exists)
	return exists, err
}

// highestLegacyVersion returns the largest numeric version prefix found in the
// legacy applied_schema_files.filename column. Filenames look like
// "000037_audit_log_perf_indexes.up.sql".
func highestLegacyVersion(ctx context.Context, pool *pgxpool.Pool) (version uint64, found bool, err error) {
	rows, err := pool.Query(ctx, `SELECT filename FROM applied_schema_files`)
	if err != nil {
		return 0, false, fmt.Errorf("query applied_schema_files: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			return 0, false, fmt.Errorf("scan applied_schema_files row: %w", scanErr)
		}
		v, ok := parseMigrationVersion(name)
		if !ok {
			continue
		}
		found = true
		if v > version {
			version = v
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return 0, false, fmt.Errorf("iterate applied_schema_files: %w", rowsErr)
	}
	return version, found, nil
}

func parseMigrationVersion(filename string) (uint64, bool) {
	idx := strings.Index(filename, "_")
	if idx <= 0 {
		return 0, false
	}
	v, err := strconv.ParseUint(filename[:idx], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
