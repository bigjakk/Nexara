package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api"
	"github.com/bigjakk/nexara/internal/app"
	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/collector"
	"github.com/bigjakk/nexara/internal/config"
	"github.com/bigjakk/nexara/internal/crashlog"
	"github.com/bigjakk/nexara/internal/db"
	"github.com/bigjakk/nexara/internal/debug"
	"github.com/bigjakk/nexara/internal/logfile"
	"github.com/bigjakk/nexara/internal/loglevel"
	"github.com/bigjakk/nexara/internal/migration"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portalmove"
	"github.com/bigjakk/nexara/internal/portalnotice"
	"github.com/bigjakk/nexara/internal/portalrestore"
	"github.com/bigjakk/nexara/internal/scheduler"
	"github.com/bigjakk/nexara/internal/ws"
	"github.com/bigjakk/nexara/pkg/redisutil"
)

func main() {
	// No argument starts the server, as the image runs it; a first argument names a
	// subcommand, and one that names none is refused rather than starting a second server.
	if len(os.Args) > 1 {
		if code := runSubcommand(os.Args[1], os.Args[2:], os.Stdout, os.Stderr); code != 0 {
			os.Exit(code)
		}
		return
	}

	// Load configuration first so we can apply LOG_LEVEL to the logger.
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	// Everything logged goes to stdout, and to files on the data volume that outlive
	// the container (Admin > Logs). What goes wrong with those is told on stdout alone.
	level := loglevel.New(cfg.SlogLevel())
	logOptions := &slog.HandlerOptions{Level: level}
	var logs *logfile.Logs
	if keep, keepFor, _ := cfg.LogFiles(); keep { // config.Load has refused a bad value
		logs = logfile.Open(filepath.Join(cfg.DataDir, "logs"), logfile.Options{
			KeepFor:     keepFor,
			Logger:      slog.New(slog.NewJSONHandler(os.Stdout, logOptions)),
			CrashOutput: true,
		})
	}
	logger := slog.New(crashlog.WithStacks(slog.NewJSONHandler(logfile.Tee(os.Stdout, logs.Server()), logOptions)))
	slog.SetDefault(logger)
	// fatal ends the process. Its line is often the one a support bundle is read for,
	// so it waits for the log file, which os.Exit would not.
	fatal := func(what string, err error) {
		logger.Error(what, "error", err)
		closeLogs(logs)
		os.Exit(1)
	}
	logger.Info("Nexara starting", "version", api.Version, "commit", api.Commit)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Connect to PostgreSQL with retry.
	pool, err := db.ConnectWithRetry(ctx, cfg.DatabaseURL, logger)
	if err != nil {
		fatal("failed to connect to database", err)
	}
	defer pool.Close()
	logger.Info("connected to database")

	// Run embedded schema migrations.
	if err := db.EnsureSchema(ctx, pool, cfg.DatabaseURL, logger); err != nil {
		fatal("failed to ensure database schema", err)
	}

	// Detect and remove duplicate inventory rows (cheap, no-op in normal
	// operation). The hypertable REINDEX is intentionally NOT run here —
	// it holds AccessExclusiveLock and can take hours. Operators must invoke
	// `nexara repair-integrity` explicitly to run that path.
	if err := db.RepairIntegrity(ctx, pool, logger, db.RepairOptions{}); err != nil {
		logger.Error("integrity repair failed", "error", err)
	}

	// The History's audit indexes are built after startup, not by a migration:
	// on a large install they outlast the healthcheck (migrations/000117).
	go db.BuildHistoryIndexes(ctx, pool, logger)

	// Construct the Redis client without blocking on connectivity. We probe
	// the connection in a background goroutine so the HTTP listener (and
	// `/healthz`, which only depends on the DB) can come up immediately.
	//
	// This makes Nexara tolerate transient orchestrator-side DNS gaps —
	// notably the Docker Swarm libnetwork resolver desync that can occur
	// during rolling updates — instead of failing healthchecks while
	// stuck inside Redis's own retry budget. go-redis v9 dials lazily on
	// the first command, so handlers and the WS subscriber will start
	// working as soon as the Redis name resolves.
	var rdb *redis.Client
	if cfg.RedisURL != "" {
		client, parseErr := redisutil.NewClientLazy(cfg.RedisURL)
		if parseErr != nil {
			logger.Warn("invalid Redis URL, continuing without Redis", "error", parseErr)
		} else {
			rdb = client
			defer rdb.Close()
			go func() {
				if err := redisutil.WaitUntilReady(ctx, rdb, logger); err != nil {
					logger.Warn("Redis not reachable; events and pub/sub will resume when it returns", "error", err)
				}
			}()
		}
	}

	// Start pprof if enabled.
	if cfg.PprofEnabled {
		debug.StartPprof(cfg.PprofPort, logger)
	}

	// ---- Composition root ----
	// Every long-lived domain service is constructed once, here, and handed
	// to the API server, the scheduler, the collector, and the WS server.
	// See internal/app for the bugs the previous per-site construction caused.
	// ctx is the process shutdown context: engines root their detached
	// goroutines in it so a graceful SIGTERM cancels in-flight Proxmox/SSH
	// calls instead of orphaning them.
	application := app.New(ctx, cfg, pool, rdb, logger)
	// Tear down the Proxmox client cache's pub/sub goroutine on shutdown.
	// Belt-and-braces: ctx cancellation already exits the runSubscriber loop,
	// but Close also handles paths where ctx might be reused.
	defer application.Close()
	application.Logs = logs
	application.LogLevel = level
	level.Follow(ctx, application.Queries, logger)
	go application.Timings.Run(ctx)

	// ---- API server (registers /api/v1/* and /healthz) ----
	srv := api.New(application)

	// ---- WebSocket server (registers /ws/* on the API's Fiber app) ----
	queries := application.Queries
	jwtSvc := application.JWT

	hub := ws.NewHub(logger.With("component", "ws-hub"), cfg.WSMaxConnections)
	hub.Run()
	// The portal's live sockets (/ws/portal) get a hub of their own, with a cap of the
	// same size, so customers never take a staff connection.
	portalHub := ws.NewPortalHub(logger.With("component", "ws-portal-hub"), cfg.WSMaxConnections)
	portalHub.Run()

	var consoleHandler *ws.ConsoleHandler
	var vncHandler *ws.VNCHandler
	if cfg.EncryptionKey != "" {
		consoleHandler = ws.NewConsoleHandler(queries, cfg.EncryptionKey, jwtSvc, logger.With("component", "console"))
		vncHandler = ws.NewVNCHandler(queries, cfg.EncryptionKey, jwtSvc, logger.With("component", "vnc"))
		// Share the process-wide Proxmox client cache so WS console/VNC
		// connections reuse the same cached *Client instance that the
		// HTTP handlers do — avoids a fresh TLS handshake every time a
		// user opens a node shell or VM console.
		if cache := application.ProxmoxCache; cache != nil {
			consoleHandler.SetProxmoxCache(cache)
			vncHandler.SetProxmoxCache(cache)
		}
	}

	wsServer, err := ws.NewServer(hub, jwtSvc, logger.With("component", "ws"), cfg.WSPingInterval, cfg.WSPongTimeout, ws.ServerConfig{
		ConsoleHandler: consoleHandler,
		VNCHandler:     vncHandler,
		// RBAC engine comes from the composition root, so view:cluster
		// permission lookups go through the same Redis-cached engine
		// instance the HTTP handlers use. The WS subscribe path uses it to
		// enforce per-cluster view permissions on metric / alert / event
		// channels (security review H1). If application.RBAC is nil here,
		// the WS server warns at startup and fails closed on cluster channels.
		RBACEngine: application.RBAC,
		// Origin allow-list for /ws, /ws/console, /ws/vnc upgrades.
		// Empty/wildcard preserves the legacy "accept any origin"
		// behaviour and triggers a startup warning; explicit values
		// enforce CSRF defence-in-depth at the upgrade boundary.
		AllowedOrigins: ws.ParseAllowedOrigins(cfg.WSAllowedOrigins),
		// Holds each /ws hub socket to the session or key that minted its token.
		Queries: queries,
		// The process publisher, which the API server gives the syslog forwarder:
		// the gate's audit rows reach syslog and the live stream like any other.
		EventPub: application.EventPub,
		Redis:    rdb,
		// The portal's live socket: its own hub; channels checked against the portal records.
		PortalHub: portalHub,
	})
	if err != nil {
		fatal("failed to build the WebSocket server", err)
	}
	wsServer.RegisterRoutes(srv.App())

	// The portal feed builds the portal hub's frames on this replica, woken by the
	// cluster messages the Redis subscriber relays.
	portalFeed := ws.NewPortalFeed(portalHub, portal.DB{Q: queries}, queries, application.EventPub,
		logger.With("component", "ws-portal-feed"))
	go portalFeed.Run(ctx)

	// Redis subscriber for WS fan-out.
	if rdb != nil {
		subscriber := ws.NewRedisSubscriber(rdb, hub, logger.With("component", "ws-redis"))
		subscriber.SetObserver(portalFeed.Observe)
		go subscriber.Run(ctx)
	}

	// ---- Embedded frontend (catch-all /*) ----
	// Registered last, after the API and WS routes, so real routes match
	// first. RegisterFrontend serves the SPA shell only for non-API paths;
	// unmatched /api/* requests get a JSON 404 instead of the HTML shell.
	distFS, err := fs.Sub(frontendDist, "dist")
	if err != nil {
		fatal("failed to load embedded frontend", err)
	}
	srv.RegisterFrontend(distFS)

	// ---- Collector goroutine ----
	// Built here rather than inside runCollector so the API handler and the
	// collector loop can share it without a cross-goroutine write to the
	// handler: this runs before srv starts serving.
	//
	// LIMITATION: process-local. The inventory loop that reads this trigger is
	// leader-gated (see runWithLeaderRetry below), so it only shortens the wait
	// when the replica that served POST /veeam-servers is also the collector
	// leader. On a multi-replica deployment a registration handled by any other
	// replica falls back to the next tick, exactly as before — no worse, but no
	// better. Making it cross-instance needs a real transport (Redis pub/sub, or
	// the leader polling for servers with last_sync_at IS NULL).
	veeamTrigger := collector.NewInventoryTrigger()
	srv.SetVeeamSyncTrigger(veeamTrigger)
	// Fired when a NUT server is added, changed or removed, so the poller does
	// not wait out its 30 s reconcile. Created here for the reason
	// InventoryTrigger's comment gives.
	nutTrigger := collector.NewInventoryTrigger()
	srv.SetNutReloadTrigger(nutTrigger)
	if cfg.NutPollInterval > 0 {
		// The same floor runCollector applies, so the device routes judge a
		// reading stale against the interval the poller really uses.
		srv.SetNutPollInterval(max(cfg.NutPollInterval, 2*time.Second))
	}
	srv.SetNodeSyncInterval(cfg.MetricsCollectInterval)
	go runCollector(ctx, cfg, application, veeamTrigger, nutTrigger, logger.With("component", "collector"))

	// ---- Scheduler goroutine ----
	go runScheduler(ctx, cfg, application, srv.RunScheduledLDAPSync, logger.With("component", "scheduler"))

	// ---- Start server ----
	addr := fmt.Sprintf(":%d", cfg.APIPort)
	go func() {
		logger.Info("Nexara unified server starting", "addr", addr)
		if listenErr := srv.Listen(addr); listenErr != nil {
			fatal("server error", listenErr)
		}
	}()

	// Graceful shutdown on SIGINT/SIGTERM.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit

	logger.Info("received signal, shutting down", "signal", sig)
	cancel()
	hub.Stop()
	portalHub.Stop()
	if shutdownErr := srv.Shutdown(); shutdownErr != nil {
		logger.Error("server shutdown error", "error", shutdownErr)
	}
	// 8 s stays inside the 10 s `docker stop` allows before its SIGKILL.
	if executor := application.DRSExecutor; executor != nil && !executor.Drain(8*time.Second) {
		logger.Warn("stopping before DRS recorded how a migration it was following ended")
	}
	// Last, after the writers above: send what the syslog forwarder has queued,
	// within the 1 s left of docker stop's 10. An entry written after this is
	// counted as dropped and logged; audit_log holds it either way.
	if fwd := application.EventPub.SyslogForwarder(); fwd != nil {
		fwdCtx, fwdCancel := context.WithTimeout(context.Background(), time.Second)
		if !fwd.Shutdown(fwdCtx) {
			logger.Warn("stopping before every queued audit record reached the syslog collector; audit_log has them")
		}
		fwdCancel()
	}
	application.Timings.Log()
	logger.Info("Nexara stopped")
	closeLogs(logs)
}

// closeLogs writes out what the log files still have queued: a moment's work, bounded
// for a volume that hangs.
func closeLogs(logs *logfile.Logs) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	logs.Close(ctx)
}

const usage = `Usage: nexara [command]

Without a command, nexara starts the server.

Commands:
  healthcheck                   Exit 0 when the local server's /healthz answers 200 (the image's HEALTHCHECK).
  migrate <subcommand>          Inspect or repair the schema migrations; "nexara migrate" lists the subcommands.
  repair-integrity              The full integrity repair, with the REINDEX that blocks metric writes.
  reset-password [flags] <email>
                                Set a new password on a local account; "nexara reset-password -h" for the flags.
`

// runSubcommand runs the subcommand name with args and returns the exit status: 2, with
// the usage, for a name that is no subcommand.
func runSubcommand(name string, args []string, stdout, stderr io.Writer) int {
	switch name {
	case "healthcheck":
		runHealthcheck()
	case "repair-integrity":
		// Long-running and AccessExclusiveLock-blocking — never invoked from the
		// normal startup path.
		runRepairIntegrity()
	case "migrate":
		// Operator recovery for the automatic startup migrations. See
		// docs/installation.md ("Recovering from a failed upgrade").
		runMigrateCLI(args)
	case "reset-password":
		return runResetPasswordCLI(args, stdout, stderr)
	case "help", "-h", "--help":
		printf(stdout, "%s", usage)
	default:
		printf(stderr, "nexara: unknown command %q\n\n%s", name, usage)
		return 2
	}
	return 0
}

// printf writes the command's own output, to the terminal or the pipe it was given:
// a failed write has nowhere better to be reported.
func printf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func runHealthcheck() {
	port := os.Getenv("API_PORT")
	if port == "" {
		port = "8080"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%s/healthz", port)) //nolint:gosec // localhost health check
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck failed: status %d\n", resp.StatusCode)
		os.Exit(1)
	}
	fmt.Println("ok")
}

// runRepairIntegrity executes the full integrity repair, including the
// hypertable REINDEX that the normal startup path skips. Intended for
// operator-triggered maintenance windows: invoke via
// `docker exec <nexara-container> /nexara repair-integrity`.
//
// The hypertable REINDEX holds AccessExclusiveLock for the duration and
// blocks all writes to node_metrics / vm_metrics — collector ingest will
// stall until it completes.
func runRepairIntegrity() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "repair-integrity: failed to load config: %v\n", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.SlogLevel(),
	}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Surface SIGINT/SIGTERM so an operator can abort a long-running REINDEX.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig, ok := <-quit
		if !ok {
			return
		}
		logger.Warn("repair-integrity received signal, cancelling", "signal", sig)
		cancel()
	}()

	pool, err := db.ConnectWithRetry(ctx, cfg.DatabaseURL, logger)
	if err != nil {
		fmt.Fprintf(os.Stderr, "repair-integrity: failed to connect to database: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	logger.Info("starting full integrity repair (hypertable REINDEX will block writes)")
	if err := db.RepairIntegrity(ctx, pool, logger, db.RepairOptions{ReindexHypertables: true}); err != nil {
		logger.Error("integrity repair failed", "error", err)
		os.Exit(1)
	}
	logger.Info("integrity repair completed")
}

// Heartbeat-based leader election. Only one instance across the cluster
// runs the collector or scheduler at any given time; all instances serve
// API traffic. We replaced session-scoped pg_try_advisory_lock with a
// heartbeat row because a hard-killed leader's TCP session can survive on
// the Postgres side until kernel keepalives expire (~2h default), leaving
// followers unable to take over for hours. With a heartbeat row, takeover
// happens within leaderTakeoverAfter regardless of TCP state.
const (
	leaderHeartbeatInterval = 5 * time.Second
	leaderTakeoverAfter     = 30 * time.Second
	leaderRetryInterval     = 10 * time.Second
	leaderHeartbeatGrace    = 3 // consecutive heartbeat failures before stepping down
)

// tryBecomeLeader attempts to insert (or steal a stale row) the
// leader_election row for the given role. Returns true iff our holder_id
// is the current owner after the upsert. The takeover branch only fires
// when the existing row is older than leaderTakeoverAfter, so a healthy
// leader can't be displaced.
func tryBecomeLeader(ctx context.Context, pool *pgxpool.Pool, role string, holderID uuid.UUID) (bool, error) {
	var owner uuid.UUID
	err := pool.QueryRow(ctx,
		`INSERT INTO leader_election (role, holder_id, last_heartbeat)
         VALUES ($1, $2, now())
         ON CONFLICT (role) DO UPDATE
            SET holder_id = $2, last_heartbeat = now()
            WHERE leader_election.holder_id = $2
               OR leader_election.last_heartbeat < now() - make_interval(secs => $3)
         RETURNING holder_id`,
		role, holderID, int(leaderTakeoverAfter.Seconds()),
	).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		// Existing leader is fresh — we don't own it.
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return owner == holderID, nil
}

// heartbeatLeader keeps the leader_election row fresh for as long as we
// hold the role. Returns when ctx is cancelled, when a heartbeat reports
// 0 rows (we were stolen), or after leaderHeartbeatGrace consecutive
// transient failures.
func heartbeatLeader(ctx context.Context, pool *pgxpool.Pool, role string, holderID uuid.UUID, logger *slog.Logger) {
	ticker := time.NewTicker(leaderHeartbeatInterval)
	defer ticker.Stop()
	consecutiveFailures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tag, err := pool.Exec(ctx,
				`UPDATE leader_election SET last_heartbeat = now()
                 WHERE role = $1 AND holder_id = $2`,
				role, holderID,
			)
			if err != nil {
				consecutiveFailures++
				logger.Warn("leader heartbeat failed", "role", role, "consecutive_failures", consecutiveFailures, "error", err)
				if consecutiveFailures >= leaderHeartbeatGrace {
					logger.Warn("leader stepping down after repeated heartbeat failures", "role", role)
					return
				}
				continue
			}
			consecutiveFailures = 0
			if tag.RowsAffected() == 0 {
				logger.Warn("leader role lost (taken over by another instance)", "role", role)
				return
			}
		}
	}
}

// releaseLeader removes our leader row so another instance can take over
// immediately on graceful shutdown, instead of waiting leaderTakeoverAfter.
func releaseLeader(ctx context.Context, pool *pgxpool.Pool, role string, holderID uuid.UUID, logger *slog.Logger) {
	if _, err := pool.Exec(ctx,
		`DELETE FROM leader_election WHERE role = $1 AND holder_id = $2`,
		role, holderID,
	); err != nil {
		logger.Warn("leader release failed", "role", role, "error", err)
	}
}

// runWithLeaderRetry continuously attempts to become leader for a role.
// Once acquired, it runs `run` and a heartbeat goroutine concurrently;
// when either exits, both exit and the function loops back to retry.
func runWithLeaderRetry(ctx context.Context, pool *pgxpool.Pool, role string, logger *slog.Logger, run func(ctx context.Context)) {
	holderID := uuid.New()
	logger = logger.With("holder_id", holderID.String())

	for ctx.Err() == nil {
		acquired, err := tryBecomeLeader(ctx, pool, role, holderID)
		if err != nil {
			logger.Warn("leader acquire query failed", "role", role, "error", err)
		}
		if !acquired {
			select {
			case <-ctx.Done():
				return
			case <-time.After(leaderRetryInterval):
				continue
			}
		}

		logger.Info("acquired leader role", "role", role)

		runCtx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()
			defer cancel()
			run(runCtx)
		}()

		go func() {
			defer wg.Done()
			defer cancel()
			heartbeatLeader(runCtx, pool, role, holderID, logger)
		}()

		wg.Wait()

		// Release with a fresh context so a cancelled parent ctx
		// doesn't stop us from clearing the row on shutdown.
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 5*time.Second)
		releaseLeader(releaseCtx, pool, role, holderID, logger)
		releaseCancel()

		logger.Info("released leader role", "role", role)
	}
}

// runCollector runs the metric collection loop. Uses leader election so only
// one instance across the Swarm cluster runs the collector at any time.
func runCollector(ctx context.Context, cfg *config.Config, application *app.App, veeamTrigger, nutTrigger *collector.InventoryTrigger, logger *slog.Logger) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("collector panic", "panic", r)
		}
	}()

	queries := application.Queries
	syncer := collector.NewSyncer(queries, cfg.EncryptionKey, logger)
	syncer.SetProxmoxCache(application.ProxmoxCache)
	if application.Pool != nil {
		syncer.SetTransactions(application.Pool, queries)
	}
	if application.AlertEngine != nil {
		syncer.SetAlertResolveNotifier(application.AlertEngine)
	}

	// The process-wide publisher — the API server attached the syslog
	// forwarder to it, so the syncer's audit entries — sync failures through
	// audit.Write, the tasks it observes on Proxmox through audit.WriteSourced —
	// reach a configured SIEM.
	if application.EventPub != nil {
		syncer.SetEventPublisher(application.EventPub)
	}

	publisher := collector.NewPublisher(application.Redis, logger)
	health := collector.NewHealthMonitor(queries, publisher, logger)
	syncer.SetHealthMonitor(health)
	syncer.SetTimings(application.Timings)

	mc := collector.NewMetricCollector(application.Pool, publisher, logger)

	// PBS servers sync on a loop of their own (below), floored at 30s.
	pbsInterval := max(cfg.MetricsCollectInterval, 30*time.Second)
	syncer.SetPBSInterval(pbsInterval)

	// Fired by the syncer itself when a backup, prune or volume delete
	// finishes, so it is set before any loop starts and needs no handler
	// wiring (InventoryTrigger's comment says why that matters elsewhere).
	backupArchiveTrigger := collector.NewInventoryTrigger()
	syncer.SetBackupArchiveTrigger(backupArchiveTrigger)
	storageTrigger := collector.NewInventoryTrigger()
	syncer.SetStorageTrigger(storageTrigger)
	// The inventory an operator's Refresh shares, so a pass the trigger asks
	// for never overlaps one a Refresh in this process is making. Another
	// replica's Refresh can still overlap it; the next pass heals that.
	syncer.SetBackupArchiveInventory(application.BackupArchives)

	runWithLeaderRetry(ctx, application.Pool, "collector", logger, func(ctx context.Context) {
		syncer.ForgetOutages()
		logger.Info("collector started",
			"metrics_interval", cfg.MetricsCollectInterval,
			"pbs_interval", pbsInterval,
			"resource_sync_interval", cfg.ResourceSyncInterval,
			"snapshot_sync_interval", cfg.SnapshotSyncInterval,
			"backup_archive_sync_interval", cfg.BackupArchiveSyncInterval,
			"object_observe_interval", cfg.ObjectObserveInterval)

		ticker := cfg.NewMetricsTicker()
		defer ticker.Stop()

		// Fast inventory loop: one GET /cluster/resources per cluster per
		// tick, so the tree converges in seconds while the heavy per-node
		// enrichment stays on the slow ticker below. Tied to the leader ctx,
		// so losing leadership stops it with the rest of the collector.
		if cfg.ResourceSyncInterval > 0 {
			fastInterval := cfg.ResourceSyncInterval
			if fastInterval < 2*time.Second {
				fastInterval = 2 * time.Second
			}
			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("fast resource sync loop panicked", "panic", r)
					}
				}()
				fastTicker := time.NewTicker(fastInterval)
				defer fastTicker.Stop()
				for {
					select {
					case <-fastTicker.C:
						// Not waited for: a cluster still in its last pass is
						// skipped, so one that hangs delays no other cluster.
						go syncer.SyncAllResources(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// Guest snapshot inventory loop: one snapshot listing per guest per
		// pass (no bulk endpoint exists), so it gets its own slow cadence
		// instead of riding the metrics tick. Floored at 60s; 0 disables.
		// Same leader-ctx lifetime as the fast loop above.
		if cfg.SnapshotSyncInterval > 0 {
			snapInterval := cfg.SnapshotSyncInterval
			if snapInterval < time.Minute {
				snapInterval = time.Minute
			}
			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("guest snapshot sync loop panicked", "panic", r)
					}
				}()
				// One immediate pass so the central page has data shortly
				// after boot instead of after the first full interval.
				syncer.SyncAllGuestSnapshots(ctx)
				snapTicker := time.NewTicker(snapInterval)
				defer snapTicker.Stop()
				for {
					select {
					case <-snapTicker.C:
						syncer.SyncAllGuestSnapshots(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// Storage resync: drops the storage rows a destroyed Ceph pool took with
		// it as soon as its task ends, without waiting for the stale prune.
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error("storage resync loop panicked", "panic", r)
				}
			}()
			for {
				select {
				case <-storageTrigger.C():
					syncer.SyncPendingStorageRows(ctx)
				case <-ctx.Done():
					return
				}
			}
		}()

		// Backup archive inventory loop: one listing per backup storage per
		// pass, on its own cadence, and an early pass when a backup, prune or
		// volume delete finishes (the trigger). Floored at 60s; 0 disables.
		if cfg.BackupArchiveSyncInterval > 0 {
			archiveInterval := max(cfg.BackupArchiveSyncInterval, time.Minute)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("backup archive sync loop panicked", "panic", r)
					}
				}()
				syncer.SyncAllBackupArchives(ctx)
				ticker := time.NewTicker(archiveInterval)
				defer ticker.Stop()
				for {
					select {
					case <-ticker.C:
						syncer.SyncAllBackupArchives(ctx)
					case <-backupArchiveTrigger.C():
						syncer.SyncAllBackupArchives(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// Guest SMBIOS loop: caches the smbios1 uuid that makes Veeam guest
		// correlation deterministic. Rides the snapshot cadence because it has
		// the same shape — a per-guest config read with no bulk endpoint — but
		// it is far cheaper in the steady state, since a cached uuid is only
		// re-read once a day. Does nothing at all until an operator maps a
		// Veeam platform to a cluster.
		if cfg.SnapshotSyncInterval > 0 {
			smbiosInterval := cfg.SnapshotSyncInterval
			if smbiosInterval < time.Minute {
				smbiosInterval = time.Minute
			}
			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("guest smbios sync loop panicked", "panic", r)
					}
				}()
				syncer.SyncAllGuestSmbios(ctx)
				smbiosTicker := time.NewTicker(smbiosInterval)
				defer smbiosTicker.Stop()
				for {
					select {
					case <-smbiosTicker.C:
						syncer.SyncAllGuestSmbios(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// Guest OS loop: refreshes each guest's detected OS once a minute, off
		// the metrics pass, which a guest agent that never answers used to hold
		// up for 3 s per VM (see collector.OSTypeSyncInterval).
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error("guest os type sync loop panicked", "panic", r)
				}
			}()
			syncer.SyncAllGuestOSTypes(ctx)
			osTypeTicker := time.NewTicker(collector.OSTypeSyncInterval)
			defer osTypeTicker.Stop()
			for {
				select {
				case <-osTypeTicker.C:
					syncer.SyncAllGuestOSTypes(ctx)
				case <-ctx.Done():
					return
				}
			}
		}()

		// API token expiry loop: reads each cluster's own token once an hour
		// for the token_expiry issue (see collector.TokenExpirySyncInterval).
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error("token expiry sync loop panicked", "panic", r)
				}
			}()
			syncer.SyncAllTokenExpiries(ctx)
			tokenTicker := time.NewTicker(collector.TokenExpirySyncInterval)
			defer tokenTicker.Stop()
			for {
				select {
				case <-tokenTicker.C:
					syncer.SyncAllTokenExpiries(ctx)
				case <-ctx.Done():
					return
				}
			}
		}()

		// Node memory DIMM loop: reads each online node's layout with dmidecode
		// over its cluster's SSH credentials once NODE_MEMORY_READ_INTERVAL has
		// passed. Ticks hourly so credentials added later are picked up within
		// the hour; nodes without credentials are never dialed. Leader-gated
		// like the loops above, and each read's write uses this ctx, so a lost
		// leadership cannot land a late result.
		if application.NodeMemory != nil && cfg.NodeMemoryReadInterval > 0 {
			memoryTick := min(cfg.NodeMemoryReadInterval, time.Hour)
			if memoryTick < time.Minute {
				memoryTick = time.Minute
			}
			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("node memory loop panicked", "panic", r)
					}
				}()
				application.NodeMemory.RunDue(ctx)
				memoryTicker := time.NewTicker(memoryTick)
				defer memoryTicker.Stop()
				for {
					select {
					case <-memoryTicker.C:
						application.NodeMemory.RunDue(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// Node pressure loop: copies each online node's pressure stall steps
		// from its RRD, which keeps a day of them, so the pass can run well
		// below the metrics cadence and a restart loses nothing. Leader-gated
		// like the loops above. Floored at 60s; 0 disables.
		if cfg.NodePressureSyncInterval > 0 {
			pressureInterval := max(cfg.NodePressureSyncInterval, time.Minute)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("node pressure loop panicked", "panic", r)
					}
				}()
				syncer.SyncAllNodePressure(ctx)
				pressureTicker := time.NewTicker(pressureInterval)
				defer pressureTicker.Stop()
				for {
					select {
					case <-pressureTicker.C:
						syncer.SyncAllNodePressure(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// Object observer loop: records the edits made directly in Proxmox that
		// ran no task (collector/observer.go). Leader-gated like the loops
		// above. Each tick starts a pass for every cluster whose previous pass
		// has finished, so one slow cluster never holds up another, nor gets a
		// second pass stacked on its first. Floored at 60s; 0 disables.
		if cfg.ObjectObserveInterval > 0 {
			observer, err := collector.NewObserver(queries, cfg.EncryptionKey,
				collector.CachedObserverClients(application.ProxmoxCache), cfg.ObjectObserveInterval, logger)
			if err != nil {
				logger.Warn("object observer disabled", "error", err)
			} else {
				syncer.SetObjectObserveInterval(observer.Interval())
				go func() {
					defer func() {
						if r := recover(); r != nil {
							logger.Error("object observer loop panicked", "panic", r)
						}
					}()
					observer.ObserveAll(ctx)
					observeTicker := time.NewTicker(observer.Interval())
					defer observeTicker.Stop()
					for {
						select {
						case <-observeTicker.C:
							observer.ObserveAll(ctx)
						case <-ctx.Done():
							return
						}
					}
				}()
			}
		}

		// Veeam inventory + session loops. Leader-gated on the same ctx as the
		// loops above, so a follower never polls a VBR server and a lost
		// leadership tears both down with everything else.
		//
		// Two cadences because the two passes cost very different things: the
		// inventory pass fans out a restore-point listing per changed backup
		// object, while a session poll is one filtered, watermarked request.
		if cfg.VeeamSyncInterval > 0 {
			veeamSyncer := collector.NewVeeamSyncer(queries, cfg.EncryptionKey, collector.VeeamSyncConfig{
				RestorePointRetention: cfg.VeeamRestorePointRetention,
				SessionRetention:      cfg.VeeamSessionRetention,
			}, logger)
			if application.EventPub != nil {
				veeamSyncer.SetEventPublisher(application.EventPub)
			}

			veeamInterval := cfg.VeeamSyncInterval
			if veeamInterval < time.Minute {
				veeamInterval = time.Minute
			}
			sessionInterval := cfg.VeeamSessionInterval
			if sessionInterval <= 0 {
				sessionInterval = veeamInterval
			}
			if sessionInterval < 30*time.Second {
				sessionInterval = 30 * time.Second
			}

			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("veeam inventory loop panicked", "panic", r)
					}
				}()
				// One pass immediately, so servers registered before this
				// process started show data without waiting out a full
				// interval. A server added while we are already running is
				// covered by the trigger below, not by this.
				veeamSyncer.SyncInventory(ctx)
				ticker := time.NewTicker(veeamInterval)
				defer ticker.Stop()
				for {
					select {
					case <-ticker.C:
						veeamSyncer.SyncInventory(ctx)
					case <-veeamTrigger.C():
						// POST /veeam-servers asking not to wait out the tick.
						veeamSyncer.SyncInventory(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()

			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("veeam session loop panicked", "panic", r)
					}
				}()
				veeamSyncer.SyncSessions(ctx)
				ticker := time.NewTicker(sessionInterval)
				defer ticker.Stop()
				for {
					select {
					case <-ticker.C:
						veeamSyncer.SyncSessions(ctx)
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// NUT poller. Leader-gated like the loops above, with a goroutine per
		// server inside, so a slow upsd delays neither the PVE sampling nor
		// another server. Floored at 2s: upsd is cheap, but every poll writes a
		// reading per UPS.
		if cfg.NutPollInterval > 0 {
			nutPoller := collector.NewNutPoller(queries, cfg.EncryptionKey, collector.NutPollerConfig{
				Interval: max(cfg.NutPollInterval, 2*time.Second),
			}, logger)
			if application.EventPub != nil {
				nutPoller.SetEventPublisher(application.EventPub)
			}
			go func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("nut poller panicked", "panic", r)
					}
				}()
				nutPoller.Run(ctx, nutTrigger.C())
			}()
		}

		// PBS loop. Leader-gated like the loops above, and apart from the
		// metrics tick so a slow or unreachable PBS server — each failing call
		// waits out its dial — cannot stretch the interval between PVE samples.
		// Floored at 30s: every pass upserts each datastore's snapshot rows and
		// publishes a pbs_change event that every open tab refetches on, and
		// datastore usage moves far slower than guest I/O. Each tick starts a
		// pass without waiting for the last, as the full sync's do: SyncAllPBS
		// skips a server still in its last pass, so one that hangs delays no
		// other server, and each server's metrics are written as it finishes.
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.Error("PBS sync loop panicked", "panic", r)
				}
			}()
			pbsSync := func() {
				syncer.SyncAllPBS(ctx, func(r *collector.PBSMetricResult) {
					mc.ProcessPBSResults(ctx, []*collector.PBSMetricResult{r})
				})
			}
			go pbsSync() // the initial sync, at once
			pbsTicker := time.NewTicker(pbsInterval)
			defer pbsTicker.Stop()
			for {
				select {
				case <-pbsTicker.C:
					go pbsSync()
				case <-ctx.Done():
					return
				}
			}
		}()

		// Each tick starts a pass without waiting for the last: SyncAll skips a
		// cluster still in its last pass, so one that hangs delays no other
		// cluster, and each cluster's metrics are written as it finishes.
		fullSync := func() {
			syncer.SyncAll(ctx, func(r *collector.ClusterMetricResult) {
				mc.ProcessResults(ctx, []*collector.ClusterMetricResult{r})
			})
		}
		go fullSync() // the initial sync, at once

		for {
			select {
			case <-ticker.C:
				go fullSync()
			case <-ctx.Done():
				logger.Info("collector stopped")
				return
			}
		}
	})
}

// runScheduler runs all scheduler tickers (mirrors cmd/scheduler logic).
func runScheduler(ctx context.Context, cfg *config.Config, application *app.App, ldapSync func(context.Context), logger *slog.Logger) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("scheduler panic", "panic", r)
		}
	}()

	queries := application.Queries

	// Every engine here is the same instance the HTTP handlers act on, so a
	// manual rolling-update confirmation, an alert-DLQ replay, or an
	// API-triggered CVE scan behaves identically to its scheduled twin.
	sched := scheduler.New(scheduler.Deps{
		Queries:       queries,
		Pool:          application.Pool,
		EncryptionKey: cfg.EncryptionKey,
		TaskRetention: cfg.TaskHistoryRetention,
		Logger:        logger,
		EventPub:      application.EventPub,
		Cache:         application.ProxmoxCache,
		DRSEngine:     application.DRSEngine,
		DRSExecutor:   application.DRSExecutor,
		CVEScanner:    application.CVEScanner,
		AlertEngine:   application.AlertEngine,
		ReportGen:     application.ReportGen,
		RollingOrch:   application.RollingOrch,
		VirtioWin:     application.VirtioWin,
		GuestTools:    application.GuestTools,
	})

	runWithLeaderRetry(ctx, application.Pool, "scheduler", logger, func(ctx context.Context) {
		// Ends the migration jobs no instance follows any more (their heartbeat
		// stopped). Built afresh each term: its first looks must not outlive one.
		migrationSweep := migration.NewOrchestrator(queries, cfg.EncryptionKey, logger, application.EventPub)

		// One row per engine: the name its in-flight guard logs, how often it
		// ticks, and what it runs. This replaced four lists that had to be
		// edited together — a constructor, an initial-pass call, a ticker and a
		// select arm — plus a hand-written startup log beside them. The log is
		// derived from these rows now, which is what stops it drifting: it had
		// gone to naming eleven intervals for fourteen engines, silently
		// missing all three reconcile loops.
		// The portal's own-backup restores: finishes each one once its task has ended (puts the
		// provider's description, tags and firewall back, flags what needs staff). Every 5s, as
		// plan §8.4 says; a pass with no open restore is one indexed query.
		var restorePub audit.Publisher
		if application.EventPub != nil { // a nil *events.Publisher in the interface would not compare equal to nil
			restorePub = application.EventPub
		}
		restoreEngine := portalrestore.New(queries, func(ctx context.Context, id uuid.UUID) (portalrestore.Client, error) {
			c, err := application.ProxmoxCache.Get(ctx, id)
			if err != nil {
				return nil, err
			}
			return c, nil
		}, restorePub, logger)

		engines := []struct {
			name  string
			every time.Duration
			run   func(context.Context)
			// perCluster marks an engine that handles each cluster in a
			// goroutine of its own and leaves alone a cluster whose last pass
			// is still running. Its tick does not wait for the last pass:
			// waiting would hold every cluster back for the slowest again.
			perCluster bool
			// note annotates the startup log where the interval alone is
			// misleading.
			note string
		}{
			{name: "scheduled_tasks", every: 60 * time.Second, run: sched.Run, perCluster: true},
			// The run's other half: a dispatched snapshot or reboot is settled
			// from its task_history row once the collector has seen the task
			// end. Database only, so it can tick faster than the dispatch.
			{name: "scheduled_tasks_reconcile", every: 15 * time.Second, run: sched.RunScheduledTaskReconcile},
			{name: "drs", every: 60 * time.Second, run: sched.RunDRS, perCluster: true},
			{
				name: "cve_scanning", every: scheduler.CVEScanTick, run: sched.RunCVEScanning,
				note: "per-cluster schedule, default 24h",
			},
			{name: "kev_refresh", every: 1 * time.Hour, run: sched.RunKEVRefresh},
			{name: "alert_evaluation", every: 60 * time.Second, run: sched.RunAlertEvaluation},
			{name: "report_generation", every: 60 * time.Second, run: sched.RunReportGeneration},
			{name: "report_retention", every: 24 * time.Hour, run: sched.RunReportRetention},
			{name: "task_retention", every: 1 * time.Hour, run: sched.RunTaskRetention},
			{name: "session_retention", every: 1 * time.Hour, run: sched.RunSessionRetention},
			{name: "pending_account_cleanup", every: 1 * time.Hour, run: sched.RunPendingAccountCleanup},
			// Hourly, as scans can be: each pass then has a scan or so per
			// cluster to delete, not a day's worth.
			{name: "cve_scan_retention", every: 1 * time.Hour, run: sched.RunCVEScanRetention},
			{name: "rolling_updates", every: 15 * time.Second, run: sched.RunRollingUpdates},
			{name: "vm_import_reconcile", every: 15 * time.Second, run: sched.RunVMImportReconcile, perCluster: true},
			{name: "portal_restore_finalize", every: 5 * time.Second, run: restoreEngine.Run},
			// A customer's handover follows a guest a migration took to another cluster.
			{name: "portal_move", every: 15 * time.Second, run: portalmove.New(application.Pool, queries, restorePub, logger).Run},
			{name: "migration_job_reconcile", every: 60 * time.Second, run: func(ctx context.Context) {
				if err := migrationSweep.ReconcileLapsed(ctx); err != nil {
					logger.Warn("migration: could not end the jobs no instance follows", "error", err)
				}
			}},

			// Minutely, but not a minutely upstream fetch: each cluster carries
			// its own next_check_at (default six-hourly, or a cron an operator
			// aimed at a maintenance window), so a tick with nothing due is one
			// indexed query. The poll has to be this fine-grained for "daily at
			// 03:00" to mean 03:00.
			{
				name: "virtio_win_check", every: 1 * time.Minute, run: sched.RunVirtioWinCheck,
				note: "per-cluster schedule, default 6h",
			},
			// The reconcile half runs on its own faster tick: an 837 MiB fetch
			// needs following minute by minute, not once every six hours.
			{name: "virtio_win_reconcile", every: 30 * time.Second, run: sched.RunVirtioWinReconcile},
			// Detection reaches into every running Windows guest, so it runs on
			// a human timescale rather than a machine one.
			{name: "guest_tools_pass", every: 1 * time.Hour, run: sched.RunGuestToolsPass},
			// The reconcile half is frequent: a staged install fires on the
			// guest's own reboot, which nothing here triggers or observes.
			{name: "guest_tools_reconcile", every: 60 * time.Second, run: sched.RunGuestToolsReconcile},
			{name: "ldap_sync", every: 1 * time.Minute, run: ldapSync, note: "the config's Sync Interval, default 60m"},
		}
		// Tells staff when a customer's machine needs them (a flagged restore, a review). Without an
		// ENCRYPTION_KEY there is no channel to read.
		if application.AlertEngine != nil {
			engines = append(engines, struct {
				name       string
				every      time.Duration
				run        func(context.Context)
				perCluster bool
				note       string
			}{name: "portal_staff_notices", every: 15 * time.Second,
				run: portalnotice.New(queries, application.AlertEngine, restorePub, logger).Run})
		}
		// The portal's customer-made backups: the schedule starts what is due (a minute apart is the
		// resolution of the schedule), and the reconcile settles what was started, from the database.
		if pb := application.PortalBackups; pb != nil {
			engines = append(engines,
				struct {
					name       string
					every      time.Duration
					run        func(context.Context)
					perCluster bool
					note       string
				}{name: "portal_backup_schedule", every: 60 * time.Second, run: pb.RunSchedules},
				struct {
					name       string
					every      time.Duration
					run        func(context.Context)
					perCluster bool
					note       string
				}{name: "portal_backup_reconcile", every: 15 * time.Second, run: pb.RunReconcile},
			)
		}

		intervals := make([]any, 0, 2*len(engines))
		for _, e := range engines {
			interval := e.every.String()
			if e.note != "" {
				interval += " (" + e.note + ")"
			}
			intervals = append(intervals, e.name+"_interval", interval)
		}
		logger.Info("scheduler started", intervals...)

		// Clean up stale DRS history entries from previous interrupted runs.
		if err := queries.CleanupStaleDRSHistory(ctx); err != nil {
			logger.Warn("failed to cleanup stale DRS history", "error", err)
		}

		// Each engine ticks in its own goroutine so one long pass (a rolling
		// drain or DRS migration can block ~30 min per task wait) cannot
		// starve the others — most critically alert evaluation, which matters
		// most during exactly those windows. The per-engine in-flight guard
		// makes overlapping ticks skip, not queue. A perCluster engine has
		// that guard per cluster instead, inside the engine, so its tick
		// starts a pass whatever the last one is doing. Panic recovery lives
		// inside each Run* method.
		engine := func(name string, perCluster bool, run func(context.Context)) func() {
			if perCluster {
				return func() { go run(ctx) }
			}
			var inFlight atomic.Bool
			return func() {
				if !inFlight.CompareAndSwap(false, true) {
					logger.Debug("scheduler tick skipped: previous run still in flight", "engine", name)
					return
				}
				go func() {
					defer inFlight.Store(false)
					run(ctx)
				}()
			}
		}

		for _, e := range engines {
			run := engine(e.name, e.perCluster, e.run)
			run() // initial pass, before the first tick comes round
			go func() {
				ticker := time.NewTicker(e.every)
				defer ticker.Stop()
				for {
					select {
					case <-ticker.C:
						run()
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		// ctx is leadership-scoped (see runWithLeaderRetry), so this returns
		// both on shutdown and when the heartbeat loses the role — and every
		// engine goroutine above is watching the same ctx.
		<-ctx.Done()
		logger.Info("scheduler stopped")
	})
}
