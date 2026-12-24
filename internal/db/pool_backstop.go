package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// The server-side backstops on every connection of the app's pool, for work
// that has no deadline of its own. Nothing the app does legitimately comes
// near them: its transactions are a handful of statements with nothing slow
// between them (the longest gap is Register's bcrypt, well under a second), and
// its lock waits are row and advisory locks held by those transactions, or a
// read queued behind a retention drop_chunks for as long as one chart or report
// query runs. A wedged lock or an abandoned transaction surfaces in a minute or
// two instead of holding connections until the pool is gone.
//
// A value set anywhere else wins: DATABASE_URL (?lock_timeout=…), PGOPTIONS,
// ALTER ROLE / ALTER DATABASE, or postgresql.conf. golang-migrate's connection
// never gets these (toPgx5URL strips the two keys from its URL too): a
// migration may wait for a lock or run long.
const (
	defaultLockTimeout                     = "2min"
	defaultIdleInTransactionSessionTimeout = "1min"
)

// The pool's size and idle time when DATABASE_URL does not set them
// (pool_max_conns, pool_max_conn_idle_time). pgx's own defaults, the larger of 4
// and the CPU count and 30 minutes, size each replica's pool by its host rather
// than by the server they share (three replicas on 12-CPU hosts open 36), and keep
// a reconnect burst's connections half an hour. Ten covers the scheduler leader's
// per-minute burst of about 8 queries. All replicas' pools plus 2 must fit in
// max_connections (docs/admin-guide.md).
const (
	defaultMaxConns        = 10
	defaultMaxConnIdleTime = 5 * time.Minute
)

// newAppPool opens the app's pool with the backstops. lastFull is the tracer's
// once-a-minute clock (see backstopTracer); ConnectWithRetry shares one across
// the pools its retries build.
func newAppPool(ctx context.Context, databaseURL string, logger *slog.Logger, lastFull *atomic.Int64) (*pgxpool.Pool, error) {
	cfg, err := newAppPoolConfig(databaseURL, logger, lastFull)
	if err != nil {
		return nil, err
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}

// newAppPoolConfig parses databaseURL for the app's pool and adds the pool's
// size and idle defaults, its application_name, the backstops and the tracer
// that logs them firing. A nil lastFull gives the tracer a clock of its own.
func newAppPoolConfig(databaseURL string, logger *slog.Logger, lastFull *atomic.Int64) (*pgxpool.Config, error) {
	databaseURL, err := canonicalURL(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	// ParseConfig removes the pool keys it reads, so whether DATABASE_URL gave one
	// is asked of the same parser without the pool's layer, spelling for spelling.
	given, err := pgconn.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	if _, set := given.RuntimeParams["pool_max_conns"]; !set {
		cfg.MaxConns = max(defaultMaxConns, cfg.MinConns, cfg.MinIdleConns)
	}
	if _, set := given.RuntimeParams["pool_max_conn_idle_time"]; !set {
		cfg.MaxConnIdleTime = defaultMaxConnIdleTime
	}
	// Kept when DATABASE_URL or PGAPPNAME names one.
	if cfg.ConnConfig.RuntimeParams["application_name"] == "" {
		cfg.ConnConfig.RuntimeParams["application_name"] = applicationName("nexara")
	}
	cfg.AfterConnect = applySessionBackstops
	if cfg.ConnConfig.Tracer == nil {
		if lastFull == nil {
			lastFull = new(atomic.Int64)
		}
		cfg.ConnConfig.Tracer = &backstopTracer{logger: logger, maxConns: cfg.MaxConns, lastFull: lastFull}
	}
	return cfg, nil
}

// applicationName is the name pg_stat_activity shows for this process's
// connections: prefix and the host name (a container's id, a pod's name), so
// the connections can be counted per replica.
func applicationName(prefix string) string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return prefix
	}
	return prefix + "/" + host
}

func applySessionBackstops(ctx context.Context, conn *pgx.Conn) error {
	if err := gen.New(conn).ApplySessionTimeoutDefaults(ctx, gen.ApplySessionTimeoutDefaultsParams{
		LockTimeout:                     defaultLockTimeout,
		IdleInTransactionSessionTimeout: defaultIdleInTransactionSessionTimeout,
	}); err != nil {
		return fmt.Errorf("set the session timeouts: %w", err)
	}
	return nil
}

// backstopTracer logs a statement the backstops ended, once, by its sqlc
// query name (or the head of its text) and never its arguments. The caller
// still gets the error, wrapped as usual: a 503 from a handler that classifies
// database errors (isTransientDBError), a 500 from one that does not. The WARN
// line names the query either way.
//
// It also logs, at most once a minute, a new connection the server refused for
// want of a free slot (53300: max_connections, or a role's or database's
// CONNECTION LIMIT), with the rule that sizes the pools.
type backstopTracer struct {
	logger   *slog.Logger
	maxConns int32
	lastFull *atomic.Int64 // unix nanoseconds of the last "no free slot" line
}

type tracedSQLKey struct{}

// pgx traces a batch's statements, a COPY (the collector's metric writes) and
// a prepare (a COPY's column lookup) only through a tracer that is also these.
var (
	_ pgx.BatchTracer    = (*backstopTracer)(nil)
	_ pgx.CopyFromTracer = (*backstopTracer)(nil)
	_ pgx.PrepareTracer  = (*backstopTracer)(nil)
)

func (*backstopTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedSQLKey{}, data.SQL)
}

// batchLog is one batch's: its first statement, which names an error that only
// TraceBatchEnd reports (pgx's pipeline mode, a statement new to the
// connection), and whether one was logged, as pgx can report an error both to
// TraceBatchQuery and TraceBatchEnd, or to TraceBatchEnd twice.
type batchLog struct {
	first  string
	logged bool
}

type batchLogKey struct{}

// copyLabelKey carries a COPY's label to the column lookup it may prepare
// first: an error there is reported to no TraceCopyFromEnd (copy_from.go).
type copyLabelKey struct{}

func (*backstopTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	bl := &batchLog{}
	if data.Batch != nil && len(data.Batch.QueuedQueries) > 0 {
		bl.first = data.Batch.QueuedQueries[0].SQL
	}
	return context.WithValue(ctx, batchLogKey{}, bl)
}

func (t *backstopTracer) TraceBatchQuery(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	if bl, ok := ctx.Value(batchLogKey{}).(*batchLog); ok && !bl.logged {
		bl.logged = t.logBackstop(data.SQL, data.Err)
	}
}

func (t *backstopTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchEndData) {
	if bl, ok := ctx.Value(batchLogKey{}).(*batchLog); ok && !bl.logged {
		bl.logged = t.logBackstop(bl.first, data.Err)
	}
}

func (*backstopTracer) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceCopyFromStartData) context.Context {
	label := "COPY " + data.TableName.Sanitize()
	return context.WithValue(context.WithValue(ctx, tracedSQLKey{}, label), copyLabelKey{}, label)
}

func (t *backstopTracer) TraceCopyFromEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceCopyFromEndData) {
	sql, _ := ctx.Value(tracedSQLKey{}).(string)
	t.logBackstop(sql, data.Err)
}

func (*backstopTracer) TracePrepareStart(ctx context.Context, _ *pgx.Conn, _ pgx.TracePrepareStartData) context.Context {
	return ctx
}

// TracePrepareEnd logs a COPY's column lookup only: a query's own prepare
// reports its error to TraceQueryEnd as well.
func (t *backstopTracer) TracePrepareEnd(ctx context.Context, _ *pgx.Conn, data pgx.TracePrepareEndData) {
	if label, ok := ctx.Value(copyLabelKey{}).(string); ok {
		t.logBackstop(label, data.Err)
	}
}

func (*backstopTracer) TraceConnectStart(ctx context.Context, _ pgx.TraceConnectStartData) context.Context {
	return ctx
}

func (t *backstopTracer) TraceConnectEnd(_ context.Context, data pgx.TraceConnectEndData) {
	var pgErr *pgconn.PgError
	if data.Err == nil || !errors.As(data.Err, &pgErr) || pgErr.Code != "53300" {
		return
	}
	now := time.Now().UnixNano()
	last := t.lastFull.Load()
	if (last != 0 && now-last < int64(time.Minute)) || !t.lastFull.CompareAndSwap(last, now) {
		return
	}
	t.logger.Warn("database: the server has no free connection slot; every replica's pool plus 2 must fit in its max_connections",
		"pool_max_conns", t.maxConns, "error", pgErr.Message)
}

func (t *backstopTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(tracedSQLKey{}).(string)
	t.logBackstop(sql, data.Err)
}

// logBackstop logs err, and reports so, when a backstop ended the statement sql.
func (t *backstopTracer) logBackstop(sql string, err error) bool {
	var pgErr *pgconn.PgError
	if err == nil || !errors.As(err, &pgErr) {
		return false
	}
	var msg string
	switch pgErr.Code {
	case "55P03":
		msg = "database: a statement waited past lock_timeout for a lock and was cancelled"
	case "25P03":
		// Reported by the transaction's next statement, which is the one named.
		msg = "database: the server ended a transaction left idle past idle_in_transaction_session_timeout"
	default:
		return false
	}
	t.logger.Warn(msg, "statement", statementLabel(sql), "error", pgErr.Message)
	return true
}

// statementLabel names a statement for a log line: an sqlc query's
// "-- name: X" header, otherwise its first line cut to 120 bytes.
func statementLabel(sql string) string {
	sql = strings.TrimSpace(sql)
	first, _, _ := strings.Cut(sql, "\n")
	if name, ok := strings.CutPrefix(first, "-- name: "); ok {
		name, _, _ = strings.Cut(name, " ")
		return name
	}
	if len(first) > 120 {
		first = first[:120]
	}
	return first
}
