package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/handlers"
	// nexapp, not app: Server.app is the Fiber app.
	nexapp "github.com/bigjakk/nexara/internal/app"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/changelog"
	"github.com/bigjakk/nexara/internal/config"
	nexdb "github.com/bigjakk/nexara/internal/db"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/logfile"
	"github.com/bigjakk/nexara/internal/loglevel"
	"github.com/bigjakk/nexara/internal/notifications"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portalmove"
	"github.com/bigjakk/nexara/internal/proxmox"
	proxsyslog "github.com/bigjakk/nexara/internal/syslog"
	"github.com/bigjakk/nexara/internal/timings"
)

// Server is the API server that holds all dependencies.
type Server struct {
	app *fiber.App

	// registry holds the declaratively registered endpoints setupRoutes
	// mounted, bound to this Server's own handlers. See buildRegistry.
	registry *Registry

	// nodeLookup answers whether a node is one of a cluster's, for the
	// registry routes that name a node (Endpoint.checkedNodeParams).
	// setupRoutes hands it to mountRegistry, which refuses to mount such a
	// route without one. Set in New from queries.
	nodeLookup handlers.NodeLookup

	// credentialLiveness answers whether a session is still live, for every
	// authenticated route (liveCredentialGate, the InteractiveOnly gate), and whether
	// it is its user's at all, for the owner's remedies. setupRoutes hands it to
	// mountRegistry, which refuses to mount an authenticated route without one, and
	// to the legacy groups. Set in New from queries, like nodeLookup and for the
	// same reason.
	credentialLiveness handlers.SessionChecks

	// apiKeyLookupTimeout, when set, replaces the bound on authenticateAPIKey's
	// lookup (defaultAPIKeyLookupTimeout); only tests set it.
	apiKeyLookupTimeout time.Duration

	// sharedLimits is what the Redis-backed limiters remember of Redis failing
	// them (sharedLimiter, ratelimit.go).
	sharedLimits sharedLimitState

	// corsRefusals logs a browser's cross-origin call that got no CORS headers
	// (corsRefusalLog, cors.go). setupMiddleware sets it.
	corsRefusals *corsRefusalLog

	// logs are the log files the access log is written to besides stdout; nil keeps none.
	logs *logfile.Logs
	// logLevel says whether verbose logging is on, which the access log follows too.
	logLevel *loglevel.Level
	// timings is told how long each request took; nil records none.
	timings *timings.Recorder

	config                 *config.Config
	db                     *pgxpool.Pool
	queries                *db.Queries
	redis                  *redis.Client
	jwtService             *auth.JWTService
	sessionManager         *auth.SessionManager
	authHandler            *handlers.AuthHandler
	clusterHandler         *handlers.ClusterHandler
	pbsHandler             *handlers.PBSHandler
	veeamHandler           *handlers.VeeamHandler
	nutHandler             *handlers.NutHandler
	nodeHandler            *handlers.NodeHandler
	vmHandler              *handlers.VMHandler
	containerHandler       *handlers.ContainerHandler
	storageHandler         *handlers.StorageHandler
	virtioWinHandler       *handlers.VirtioWinHandler
	guestToolsHandler      *handlers.GuestToolsHandler
	vmImportHandler        *handlers.VMImportHandler
	vmFoldersHandler       *handlers.VMFoldersHandler
	favoritesHandler       *handlers.FavoritesHandler
	metricsHandler         *handlers.MetricsHandler
	cephHandler            *handlers.CephHandler
	backupHandler          *handlers.BackupHandler
	downloadTickets        *handlers.DownloadTickets
	guestSnapshotHandler   *handlers.GuestSnapshotHandler
	taskHandler            *handlers.TaskHandler
	scheduleHandler        *handlers.ScheduleHandler
	auditHandler           *handlers.AuditHandler
	historyHandler         *handlers.HistoryHandler
	drsHandler             *handlers.DRSHandler
	migrationHandler       *handlers.MigrationHandler
	networkHandler         *handlers.NetworkHandler
	rbacHandler            *handlers.RBACHandler
	userHandler            *handlers.UserHandler
	ldapHandler            *handlers.LDAPHandler
	oidcHandler            *handlers.OIDCHandler
	totpHandler            *handlers.TOTPHandler
	cveHandler             *handlers.CVEHandler
	alertHandler           *handlers.AlertHandler
	notificationDLQHandler *handlers.NotificationDLQHandler
	reportHandler          *handlers.ReportHandler
	rollingUpdateHandler   *handlers.RollingUpdateHandler
	settingsHandler        *handlers.SettingsHandler
	supportHandler         *handlers.SupportHandler
	trustedCAHandler       *handlers.TrustedCAHandler
	clusterOptionsHandler  *handlers.ClusterOptionsHandler
	haHandler              *handlers.HAHandler
	poolHandler            *handlers.PoolHandler
	accessHandler          *handlers.AccessHandler
	replicationHandler     *handlers.ReplicationHandler
	acmeHandler            *handlers.ACMEHandler
	aptRepositoryHandler   *handlers.AptRepositoryHandler
	metricServerHandler    *handlers.MetricServerHandler
	notifyHandler          *handlers.NotifyHandler
	searchHandler          *handlers.SearchHandler
	apiKeyHandler          *handlers.APIKeyHandler
	apiDocsHandler         *handlers.APIDocsHandler
	changelogHandler       *handlers.ChangelogHandler
	portalHandler          *handlers.PortalHandler
	portalAdminHandler     *handlers.PortalAdminHandler
	portalStaffHandler     *handlers.PortalStaffHandler
	portalPowerHandler     *handlers.PortalPowerHandler
	portalActivityHandler  *handlers.PortalActivityHandler
	portalPasswordHandler  *handlers.PortalPasswordHandler
	portalSnapshotHandler  *handlers.PortalSnapshotHandler
	portalConsoleHandler   *handlers.PortalConsoleHandler
	portalPeopleHandler    *handlers.PortalPeopleHandler
	portalBackupHandler    *handlers.PortalBackupStorageHandler
	portalBackupList       *handlers.PortalBackupHandler
	portalRestoreStaff     *handlers.PortalRestoreStaffHandler
	portalRestoreHandler   *handlers.PortalRestoreHandler
	portalBackupMade       *handlers.PortalBackupMadeHandler
	passwordSetupHandler   *handlers.PasswordSetupHandler
	portalDirectory        handlers.PortalDirectory
	rbacEngine             *auth.RBACEngine
	eventPub               *events.Publisher
	proxmoxCache           *proxmox.ClientCache
}

// serverDeps captures the resolved dependencies that handler factories
// pull from. Centralising them lets each factory state its requirements
// once via a `has*` helper rather than spelling out the same nil checks
// at every call site (which is what made the pre-5.11 New() body 200
// lines of repetitive `if s.queries != nil && cfg.EncryptionKey != ""`
// blocks).
type serverDeps struct {
	cfg           *config.Config
	pool          *pgxpool.Pool
	queries       *db.Queries
	rdb           *redis.Client
	eventPub      *events.Publisher
	jwt           *auth.JWTService
	sessionMgr    *auth.SessionManager
	rbacEngine    *auth.RBACEngine
	encryptionKey string
	shutdownCtx   context.Context

	// app is the composition root. Handlers that need a domain engine take
	// it from here rather than constructing one — see internal/app for why
	// the per-site construction this replaced was a bug source, not a style
	// issue. Never nil: New requires it.
	app *nexapp.App
}

// hasDB reports whether the queries struct is wired (DB pool present).
func (d *serverDeps) hasDB() bool { return d.queries != nil }

// hasCrypto reports whether handlers that decrypt cluster credentials
// can be safely constructed (queries + EncryptionKey).
func (d *serverDeps) hasCrypto() bool { return d.queries != nil && d.encryptionKey != "" }

// hasRBAC reports whether RBAC-aware handlers (LDAP, OIDC, RBAC admin,
// User admin) can be safely constructed.
func (d *serverDeps) hasRBAC() bool { return d.queries != nil && d.rbacEngine != nil }

// hasFullSecure reports whether OIDC / TOTP can be constructed: those
// require Redis for state-token / replay-attempt storage on top of
// crypto + RBAC.
func (d *serverDeps) hasFullSecure() bool { return d.hasCrypto() && d.rdb != nil }

// New creates a new API server over an already-constructed composition root.
// Every long-lived service (engines, caches, RBAC, JWT, the event publisher)
// comes from a; the server constructs only HTTP handlers. a.ShutdownCtx is the
// per-process context cancelled on SIGTERM, threaded into handlers that launch
// detached goroutines so they abort cleanly instead of orphaning their work.
//
// Construction order matters in two places (call them out so future
// edits don't accidentally reorder past a hidden dependency):
//  1. registerInfra must run before registerAuth so authHandler receives
//     the RBAC engine it calls directly for permission lookups.
//  2. apiDocsHandler.SetApp must run AFTER setupRoutes so app.GetRoutes()
//     returns the populated route table.
//
// Outside those two constraints, the per-domain factory functions
// (registerAuth, registerInventory, …) can be reordered without ill effect.
func New(a *nexapp.App) *Server {
	cfg := a.Cfg
	shutdownCtx := a.ShutdownCtx
	if shutdownCtx == nil {
		shutdownCtx = context.Background()
	}

	d := &serverDeps{
		cfg:           cfg,
		pool:          a.Pool,
		queries:       a.Queries,
		rdb:           a.Redis,
		eventPub:      a.EventPub,
		encryptionKey: cfg.EncryptionKey,
		shutdownCtx:   shutdownCtx,
		app:           a,
	}

	// Apply the refresh-cookie Secure policy (SECURE_COOKIES) once, before serving.
	handlers.SetCookieSecureMode(cfg.SecureCookies)

	s := &Server{config: cfg, db: a.Pool, redis: a.Redis, queries: d.queries, eventPub: d.eventPub, logs: a.Logs, timings: a.Timings,
		logLevel: cmp.Or(a.LogLevel, loglevel.New(cfg.SlogLevel()))}
	// Only a real *db.Queries: a nil one stored in the interface would be a
	// non-nil NodeLookup, and mountRegistry could no longer tell that none was
	// configured. The routes that need it are built only when queries exist
	// (hasCrypto), so leaving it nil never strands one.
	if d.queries != nil {
		s.nodeLookup = d.queries
		s.credentialLiveness = d.queries
	}

	s.registerInfra(d)
	s.registerAuth(d)
	s.registerInventory(d)
	s.registerOps(d)
	s.registerSecurity(d)
	s.registerSettingsAndKeys(d)
	s.wireAuthCompositions()

	s.app = fiber.New(buildFiberConfig(cfg))
	// Outside the middleware chain on purpose: it has to see the answers
	// Fiber gives without running the chain. See closeConnectionsLeftMidBody.
	closeConnectionsLeftMidBody(s.app, bodyReadTimeout)
	// fasthttp builds the error it answers an unreadable request with out of
	// the request itself, and Fiber would send that text back as the error
	// envelope's message — the whole buffered head, Cookie and Authorization
	// included, for some heads. What keeps every byte of the request out of
	// that answer is redactServerErrorBodies, which replaces its body.
	redactServerErrorBodies(s.app)
	// SecureErrorLogMessage is a second layer under it: it keeps the snippet of
	// the buffered request fasthttp would otherwise append to most of those
	// errors (headerErrorMsg) out of the error's text, which Fiber's handler
	// still reads to classify the error — so the request is not in the error
	// for anything that ever does print it. It does not keep out a Host that
	// cannot be parsed; see redactServerErrorBodies.
	s.app.Server().SecureErrorLogMessage = true
	s.setupMiddleware()
	s.setupRoutes()

	// API docs must be wired AFTER setupRoutes — it walks app.GetRoutes()
	// at request time, which is empty before route registration.
	if s.apiDocsHandler != nil {
		s.apiDocsHandler.SetApp(s.app)
	}

	return s
}

// keepAliveIdleTimeout is how long a kept-alive connection may wait between
// requests before the server closes it.
//
// It has to outlast the reverse proxy's own idle timeout on its connections to
// Nexara: a proxy that reuses a connection just as Nexara closes it has sent a
// request nobody answers, and it may not resend one that is not idempotent.
// The proxies the installation guide configures keep an idle upstream connection for:
//
//   - nginx: 60 s — keepalive_timeout, defaulted in
//     ngx_http_upstream_keepalive_init_main_conf
//     (src/http/modules/ngx_http_upstream_keepalive_module.c). That function
//     turns keepalive on, with 32 cached connections, for every explicit
//     upstream{} block that does not configure it, so such a block reuses
//     connections by default; a proxy_pass straight to an address is an
//     implicit upstream, which it skips, and never reuses one;
//   - Traefik: 90 s — idleConnTimeout, ForwardingTimeouts.SetDefaults
//     (pkg/config/dynamic/http_config.go);
//   - Caddy: 2 min — the transport's keepalive idle timeout,
//     HTTPTransport.NewTransport (modules/caddyhttp/reverseproxy/httptransport.go).
//
// Three minutes outlasts the longest. A proxy configured to keep them longer
// than this should be lowered below it.
//
// What it bounds, read off fasthttp v1.83.0's Server.serveConn, is the wait for
// the first byte of a connection's second and later requests, and nothing
// else: serveConn arms it just before that wait, replaces it with ReadTimeout
// (headReadTimeout) the moment a byte arrives, and when it expires closes the
// connection without a response (ErrNothingRead on a request after the
// first). So it cuts neither a streamed upload nor a WebSocket — /ws,
// /ws/console, /ws/vnc, however long the console session.
const keepAliveIdleTimeout = 3 * time.Minute

// headReadTimeout is how long a request's head, and fasthttp's read-ahead of
// its body (the first 8 KiB), may take to arrive — timed from the request's
// first byte, or from the connection opening for its first request. It is
// buildFiberConfig's ReadTimeout.
//
// Without it nothing bounds those waits, and they come before authentication
// and before any rate limiter: a client could hold a connection, and the
// goroutine serving it, for as long as it liked by never finishing a head.
// When it expires, Server.serveConn answers 408 (App.serverErrorHandler, with
// errorHandler's request_timeout) and closes the connection. A minute is far
// more than any client needs to send a head — capped at ReadBufferSize,
// 16 KiB — and 8 KiB.
//
// It bounds nothing after that. serveConn arms it when a request's first byte
// arrives and would leave it armed while the handler reads the rest of the
// body — cutting an ISO upload streamed through the handler a minute after
// its first byte. closeConnectionsLeftMidBody replaces it immediately before
// the handler runs, with bodyReadTimeout or, for a streamed multipart upload
// (isStreamedUpload), with no deadline at all. A hijacked connection — a
// WebSocket — has every deadline cleared again on top of that, by serveConn
// before it starts the hijack handler (c.SetDeadline(zeroTime)); the websocket
// middleware then sets a read deadline already past only to drain what
// fasthttp read ahead of the socket, and clears it (coalescingConn.attach,
// contrib websocket v1.3.4 coalesce.go).
const headReadTimeout = 60 * time.Second

// bodyReadTimeout is how long a handler may spend reading a request's body,
// timed from when the handler starts: after the head and fasthttp's read-ahead
// of the first 8 KiB, which headReadTimeout bounds. closeConnectionsLeftMidBody
// arms it as the connection's read deadline on every request but a streamed
// multipart upload (isStreamedUpload), which streams for as long as it takes.
//
// Without it nothing bounds those reads, and on some routes they come before
// authentication and before any rate limiter: logout and the OIDC token
// exchange read their bodies unauthenticated (c.Bind().Body and bodyValues,
// both through c.Body()), so a client could declare a body, send its first
// 8 KiB and stop, and hold a handler goroutine for as long as it liked. When
// the deadline cuts a read, c.Body() hands the handler the read error's text
// in place of the body, the handler answers as it does a
// malformed body, and the connection is closed after the answer (see
// closeConnectionsLeftMidBody). Five minutes is the operator's choice. Every
// body it bounds is at most 10 MiB (the body-size guard), so it asks of a
// client no more than about 35 KB/s for the largest.
const bodyReadTimeout = 5 * time.Minute

// buildFiberConfig assembles the Fiber-side config struct. TrustProxy=true with
// an empty TrustProxyConfig.Proxies means Fiber IGNORES the proxy header for everyone
// — the safe default for direct-to-internet deployments. When TRUSTED_PROXIES names
// the reverse proxy (e.g. "127.0.0.1,10.0.0.0/8"), c.IP() returns the real client IP
// from X-Forwarded-For, which is what the auth/general/refresh/ws-token rate limiters
// key on (Finding #13). EnableIPValidation makes Fiber walk that header right-to-left
// and return the first entry that is NOT itself a trusted proxy, so a client can't
// prepend a spoofed IP to land in an oddly-keyed bucket — everything it controls sits
// left of the real hop and is skipped. (Fiber v3.5 changed this: it used to return the
// left-most valid IP, which the client could forge.) Since Fiber v3.7 (req.go,
// extractIPFromHeader) an entry that is not a bare IP — "ip:port", "[v6]:port",
// "unknown" — ends that walk: c.IP() is then the leftmost trusted address seen, or
// the remote (the proxy) itself, where v3.6 skipped the entry and read on leftwards.
//
// Fiber v3 rename: EnableTrustedProxyCheck → TrustProxy, and the TrustedProxies list
// moved into TrustProxyConfig.Proxies. The TrustProxyConfig.{Loopback,LinkLocal,
// Private,UnixSocket} auto-trust toggles all default false, so ONLY the explicit
// Proxies list is trusted — preserving the exact v2 semantics (XFF is honored solely
// for remotes on the TRUSTED_PROXIES allowlist).
//
// It sets two read timeouts: IdleTimeout (keepAliveIdleTimeout) bounds the wait
// between a connection's requests, and ReadTimeout (headReadTimeout) the head
// of each request and fasthttp's read-ahead of its body. fasthttp would leave
// ReadTimeout armed through a handler's reads of the rest of a body, so
// closeConnectionsLeftMidBody replaces it before the handler runs: with
// bodyReadTimeout, and with no deadline for a streamed multipart upload
// (isStreamedUpload), whose ISO streams through the handler for as long as it
// takes.
func buildFiberConfig(cfg *config.Config) fiber.Config {
	return fiber.Config{
		ErrorHandler:      errorHandler,
		BodyLimit:         32 * 1024 * 1024, // 32MB — bodies above this are streamed, not buffered
		StreamRequestBody: true,             // Enable streaming for large uploads (ISO/vztmpl)
		ReadBufferSize:    16 * 1024,        // fasthttp default is 4KB for the whole request line + headers; Bearer JWT + long filter query strings (?vmids= from big folders) overflow it into opaque 431s
		IdleTimeout:       keepAliveIdleTimeout,
		ReadTimeout:       headReadTimeout,

		DisablePreParseMultipartForm: true, // Don't buffer multipart bodies; upload handler parses the stream itself
		ProxyHeader:                  cfg.ProxyHeader,
		TrustProxy:                   true,
		TrustProxyConfig:             fiber.TrustProxyConfig{Proxies: cfg.TrustedProxies},
		EnableIPValidation:           true,
	}
}

// registerInfra wires the cross-cutting services that downstream handlers
// depend on. The Proxmox client cache, JWT service, session manager and RBAC
// engine all come from the composition root; the syslog forwarder is the one
// thing still built here, because loading its destination needs the settings
// tables.
func (s *Server) registerInfra(d *serverDeps) {
	// These all come from the composition root — including the Proxmox client
	// cache, whose pub/sub subscriber app.New already started.
	s.proxmoxCache = d.app.ProxmoxCache
	s.jwtService = d.app.JWT
	d.jwt = d.app.JWT
	s.sessionManager = d.app.SessionMgr
	d.sessionMgr = d.app.SessionMgr
	s.rbacEngine = d.app.RBAC
	d.rbacEngine = d.app.RBAC

	// Syslog forwarding is attached here rather than in app.New because
	// loading the destination needs the settings tables. It mutates the
	// process-wide publisher, so the rows background code writes through
	// audit.Write are forwarded too. Best-effort: a config load failure
	// doesn't block the server.
	if s.eventPub != nil {
		fwd := proxsyslog.NewForwarder(slog.Default().With("component", "syslog"))
		s.eventPub.SetSyslogForwarder(fwd)
		if d.hasDB() {
			s.loadSyslogConfig(fwd)
		}
	}
}

// registerAuth builds the user-authentication surface (login / refresh /
// LDAP / OIDC / TOTP). registerInfra must run first.
func (s *Server) registerAuth(d *serverDeps) {
	if d.hasDB() && d.jwt != nil && d.sessionMgr != nil {
		s.authHandler = handlers.NewAuthHandler(d.pool, d.queries, d.jwt, d.sessionMgr, d.rbacEngine, d.eventPub)
		// The change-password attempt counts live in Redis, shared by every replica.
		// sessionMgr exists only with Redis, so d.rdb is set whenever this runs.
		s.authHandler.SetPasswordLockoutStore(d.rdb)
	}
	if d.hasRBAC() && d.encryptionKey != "" {
		s.ldapHandler = handlers.NewLDAPHandler(d.queries, d.encryptionKey, d.rbacEngine, d.eventPub)
		s.ldapHandler.SetRedis(d.rdb)
	}
	if d.hasFullSecure() && d.rbacEngine != nil {
		s.oidcHandler = handlers.NewOIDCHandler(d.queries, d.encryptionKey, d.rbacEngine, d.eventPub, d.rdb)
	}
	if d.hasFullSecure() {
		s.totpHandler = handlers.NewTOTPHandler(d.queries, d.encryptionKey, d.rdb, d.eventPub)
		// An administrator's reset ends the account's sessions in its own transaction.
		s.totpHandler.SetSessionEnding(d.pool, d.sessionMgr)
	}
}

// registerInventory builds the read/write surface for clusters, PBS,
// VMs/containers, nodes, storage, Ceph, and backup snapshots — the
// inventory layer the SPA browses through.
func (s *Server) registerInventory(d *serverDeps) {
	if d.hasCrypto() {
		s.clusterHandler = handlers.NewClusterHandler(d.queries, d.encryptionKey, d.eventPub, d.rbacEngine)
		s.pbsHandler = handlers.NewPBSHandler(d.queries, d.encryptionKey, d.eventPub)
		s.veeamHandler = handlers.NewVeeamHandler(d.queries, d.encryptionKey, d.eventPub)
		s.nutHandler = handlers.NewNutHandler(d.queries, d.encryptionKey, d.eventPub)
		s.nutHandler.SetShutdownContext(d.shutdownCtx)
		s.vmHandler = handlers.NewVMHandler(d.queries, d.encryptionKey, d.eventPub)
		if d.rdb != nil {
			s.vmHandler.SetSendKeyGate(d.rdb)
		}
		s.containerHandler = handlers.NewContainerHandler(d.queries, d.encryptionKey, d.eventPub)
		s.nodeHandler = handlers.NewNodeHandler(d.queries, d.encryptionKey, d.eventPub)
		s.nodeHandler.SetNodeMemoryReader(d.app.NodeMemory)
		s.storageHandler = handlers.NewStorageHandler(d.queries, d.encryptionKey, d.eventPub)
		s.virtioWinHandler = handlers.NewVirtioWinHandler(d.queries, d.eventPub, d.app.VirtioWin)
		s.guestToolsHandler = handlers.NewGuestToolsHandler(d.queries, d.eventPub, d.app.GuestTools)
		s.vmImportHandler = handlers.NewVMImportHandler(d.queries, d.encryptionKey, d.eventPub)
		s.cephHandler = handlers.NewCephHandler(d.queries, d.encryptionKey, d.eventPub)
		s.backupHandler = handlers.NewBackupHandler(d.queries, d.encryptionKey, d.eventPub)
		s.backupHandler.SetBackupArchives(d.app.BackupArchives)
		// Rotating Nexara's own PBS token holds the server's row in a transaction.
		if d.pool != nil {
			s.backupHandler.SetTxPool(d.pool)
		}
		s.backupHandler.UseConsoleTokens(d.app.JWT, d.rdb)
		// Streamed downloads keep their tickets in Redis, so there are none without it.
		if d.rdb != nil && d.hasRBAC() {
			s.downloadTickets = handlers.NewDownloadTickets(d.rdb, d.queries, d.rbacEngine)
			s.backupHandler.UseDownloads(s.downloadTickets)
		}
		s.guestSnapshotHandler = handlers.NewGuestSnapshotHandler(d.queries, d.encryptionKey, d.eventPub)
	}
	if d.hasDB() {
		s.metricsHandler = handlers.NewMetricsHandler(d.queries)
		s.taskHandler = handlers.NewTaskHandler(d.queries, d.eventPub, d.cfg.TaskHistoryRetention).
			WithEncryptionKey(d.cfg.EncryptionKey)
		s.scheduleHandler = handlers.NewScheduleHandler(d.queries, d.eventPub)
		s.auditHandler = handlers.NewAuditHandler(d.queries, d.eventPub)
		s.historyHandler = handlers.NewHistoryHandler(d.pool, d.queries)
		s.vmFoldersHandler = handlers.NewVMFoldersHandler(d.pool, d.queries, d.eventPub)
		s.favoritesHandler = handlers.NewFavoritesHandler(d.queries)
	}
}

// registerOps builds the orchestration surface — DRS, migration jobs,
// network management, and (further below in registerSecurity) rolling
// updates. These handlers spin up detached goroutines that must honour
// shutdownCtx, so they receive it explicitly.
func (s *Server) registerOps(d *serverDeps) {
	if d.hasCrypto() {
		s.drsHandler = handlers.NewDRSHandler(d.queries, d.encryptionKey, d.eventPub, d.app.DRSEngine)
		var moves handlers.PortalMoveSettler
		if d.pool != nil {
			moves = portalmove.New(d.pool, d.queries, d.eventPub, slog.Default())
		}
		s.migrationHandler = handlers.NewMigrationHandler(d.shutdownCtx, d.queries, d.encryptionKey, d.eventPub, moves)
		s.networkHandler = handlers.NewNetworkHandler(d.queries, d.encryptionKey, d.eventPub)
	}
	if d.hasRBAC() {
		s.rbacHandler = handlers.NewRBACHandler(d.queries, d.rbacEngine, d.eventPub)
		s.userHandler = handlers.NewUserHandler(d.pool, d.queries, d.rbacEngine, d.eventPub, d.sessionMgr)
	}
}

// registerSecurity builds the security/automation surface: CVE
// scanning, alert evaluation + DLQ replay, scheduled reports, rolling
// updates, cluster-options/HA/pools/replication/ACME/apt-repo/metric-
// server admin, and global search.
func (s *Server) registerSecurity(d *serverDeps) {
	if !d.hasCrypto() {
		return
	}
	// Engines come from the composition root. The DLQ handler genuinely does
	// share the scheduler's alert engine now, so an operator replay follows
	// the same retry schedule and rate limits as an automatic dispatch; the
	// rolling orchestrator is the fully-wired one, so a reboot failure
	// confirmed over HTTP sends the job's configured notification instead of
	// silently dropping it against a nil registry.
	s.cveHandler = handlers.NewCVEHandler(d.pool, d.queries, d.encryptionKey, d.eventPub, d.app.NotifyRegistry, d.app.CVEScanner)
	s.alertHandler = handlers.NewAlertHandler(d.queries, d.encryptionKey, d.eventPub, d.app.NotifyRegistry)
	s.alertHandler.SetAlertEngine(d.app.AlertEngine)
	if d.pool != nil {
		s.alertHandler.SetTxPool(d.pool)
	}
	s.notificationDLQHandler = handlers.NewNotificationDLQHandler(d.queries, d.app.AlertEngine, d.eventPub)
	s.reportHandler = handlers.NewReportHandler(d.queries, d.encryptionKey, d.eventPub, d.app.ReportGen)
	s.rollingUpdateHandler = handlers.NewRollingUpdateHandler(d.queries, d.encryptionKey, d.eventPub, d.app.RollingOrch)
	s.clusterOptionsHandler = handlers.NewClusterOptionsHandler(d.queries, d.encryptionKey, d.eventPub)
	s.haHandler = handlers.NewHAHandler(d.queries, d.encryptionKey, d.eventPub)
	s.poolHandler = handlers.NewPoolHandler(d.queries, d.encryptionKey, d.eventPub)
	s.accessHandler = handlers.NewAccessHandler(d.queries, d.encryptionKey, d.eventPub)
	s.replicationHandler = handlers.NewReplicationHandler(d.queries, d.encryptionKey, d.eventPub)
	s.acmeHandler = handlers.NewACMEHandler(d.queries, d.encryptionKey, d.eventPub)
	s.aptRepositoryHandler = handlers.NewAptRepositoryHandler(d.queries, d.encryptionKey, d.eventPub)
	s.metricServerHandler = handlers.NewMetricServerHandler(d.queries, d.encryptionKey, d.eventPub)
	s.notifyHandler = handlers.NewNotifyHandler(d.queries, d.encryptionKey, d.eventPub)
	s.searchHandler = handlers.NewSearchHandler(d.queries, d.encryptionKey, d.eventPub)
}

// registerSettingsAndKeys builds the small surface that doesn't fit
// neatly elsewhere: settings, API keys, mobile devices, the
// auto-generated API docs, and the changelog.
func (s *Server) registerSettingsAndKeys(d *serverDeps) {
	if d.hasDB() {
		s.settingsHandler = handlers.NewSettingsHandler(d.queries, d.eventPub, d.cfg.DataDir)
		s.supportHandler = handlers.NewSupportHandler(handlers.SupportDeps{
			Queries: d.queries, Pool: d.pool, Redis: d.rdb, EventPub: d.eventPub, Config: d.cfg, Logs: d.app.Logs, Level: s.logLevel, Timings: d.app.Timings,
			Versions: func(ctx context.Context) (any, error) { return nexdb.ReadVersions(ctx, d.pool) },
			Build:    handlers.SupportBuild{Version: Version, Commit: Commit, BuildTime: BuildTime},
		})
		if s.downloadTickets != nil { // registerInventory made it, when there is Redis
			s.supportHandler.UseDownloads(s.downloadTickets)
		}
		s.trustedCAHandler = handlers.NewTrustedCAHandler(d.queries, d.eventPub)
		s.apiKeyHandler = handlers.NewAPIKeyHandler(d.queries, d.eventPub)
		s.portalDirectory = handlers.NewPortalDirectory(d.queries, d.eventPub)
		s.portalHandler = handlers.NewPortalHandler(s.portalDirectory)
		s.portalActivityHandler = handlers.NewPortalActivityHandler(d.queries)
		if d.hasCrypto() {
			s.portalPowerHandler = handlers.NewPortalPowerHandler(d.queries, d.encryptionKey, d.eventPub)
			s.portalPasswordHandler = handlers.NewPortalPasswordHandler(d.pool, d.queries, d.encryptionKey, d.eventPub)
			s.portalSnapshotHandler = handlers.NewPortalSnapshotHandler(d.pool, d.queries, d.encryptionKey, d.eventPub)
			s.portalRestoreHandler = handlers.NewPortalRestoreHandler(d.pool, d.queries, d.encryptionKey, d.eventPub)
		}
		// The test email needs the channel's decryption key; without one it answers 409.
		// The staff channel's test answers 503.
		var mailer portal.Mailer
		var registry *notifications.Registry
		if d.hasCrypto() {
			mailer, registry = &portal.SMTPMailer{Q: d.queries, EncryptionKey: d.encryptionKey}, d.app.NotifyRegistry
		}
		s.portalAdminHandler = handlers.NewPortalAdminHandler(d.pool, d.queries, d.eventPub, mailer, registry, d.encryptionKey)
		s.portalStaffHandler = handlers.NewPortalStaffHandler(d.pool, d.queries, d.eventPub, mailer, d.encryptionKey)
		s.portalConsoleHandler = handlers.NewPortalConsoleHandler(d.queries, d.jwt, d.eventPub)
		s.portalPeopleHandler = handlers.NewPortalPeopleHandler(d.pool, d.queries, d.eventPub, mailer)
		s.portalBackupHandler = handlers.NewPortalBackupStorageHandler(d.pool, d.queries, d.eventPub)
		s.portalBackupList = handlers.NewPortalBackupHandler(d.queries, d.app.PortalBackups)
		if d.app.PortalBackups != nil { // the engine needs the Proxmox client cache
			s.portalBackupMade = handlers.NewPortalBackupMadeHandler(d.queries, d.app.PortalBackups, d.eventPub)
		}
		s.portalRestoreStaff = handlers.NewPortalRestoreStaffHandler(d.queries, d.eventPub, d.encryptionKey)
		s.passwordSetupHandler = handlers.NewPasswordSetupHandler(d.pool, d.queries, d.eventPub, mailer)
	}
	s.apiDocsHandler = handlers.NewAPIDocsHandler()

	// Changelog service: fetches release notes from GitHub. Repo can be
	// overridden by CHANGELOG_REPO env var; defaults to upstream Nexara.
	s.changelogHandler = handlers.NewChangelogHandler(
		changelog.New(d.cfg.ChangelogRepo, slog.Default().With("component", "changelog")),
	)
}

// wireAuthCompositions hooks the LDAP/OIDC/TOTP handlers into the auth
// handler so login dispatches through them. Each branch is independent
// — partial wiring is fine when a backend isn't configured.
func (s *Server) wireAuthCompositions() {
	if s.authHandler != nil && s.ldapHandler != nil {
		s.authHandler.SetLDAPHandler(s.ldapHandler)
	}
	if s.authHandler != nil && s.oidcHandler != nil {
		s.authHandler.SetOIDCHandler(s.oidcHandler)
	}
	if s.authHandler != nil && s.totpHandler != nil {
		s.authHandler.SetTOTPHandler(s.totpHandler)
		s.totpHandler.SetIssueTokensFn(s.authHandler.IssueTokens)
		// A setup proves a local account's current password in change-password's budget.
		s.totpHandler.SetCurrentPasswordCheck(s.authHandler.ProveCurrentPassword)
		// And a directory account's password by a bind, in the sign-in's budgets.
		s.totpHandler.SetDirectoryPasswordCheck(s.authHandler.ProveDirectoryPassword)
		// And a directory sign-in's binding is written once its second factor passes.
		s.totpHandler.SetDirectorySignInFinish(s.authHandler.FinishDirectorySignInAfterSecondFactor)
	}
	if s.totpHandler != nil && s.oidcHandler != nil {
		// A single sign-on account's setup proves a fresh sign-in at its provider.
		s.totpHandler.SetSSOStepUp(s.oidcHandler.StartStepUp)
		// And an SSO sign-in left for its second factor is finished once the code passes.
		s.totpHandler.SetSSOSignInFinish(s.oidcHandler.FinishSignInAfterSecondFactor)
	}
}

// loadSyslogConfig reads syslog forwarding config from settings and configures the forwarder.
func (s *Server) loadSyslogConfig(fwd *proxsyslog.Forwarder) {
	if err := ConfigureSyslogForwarder(context.Background(), s.queries, fwd); err != nil {
		slog.Warn("syslog: failed to configure forwarder on startup", "error", err)
	}
}

// ConfigureSyslogForwarder points fwd at the forwarding the syslog_forwarding setting
// holds; with none saved, fwd stays off. The server runs it at startup, and
// `nexara reset-password` too, so that the command's audit rows reach the collector
// as the server's do. An error is a setting that could not be read or used, or a
// collector fwd could not connect to, which it tries again with each record.
func ConfigureSyslogForwarder(ctx context.Context, q *db.Queries, fwd *proxsyslog.Forwarder) error {
	setting, err := q.GetSetting(ctx, db.GetSettingParams{
		Key:   "syslog_forwarding",
		Scope: "global",
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // no config saved yet — forwarder stays disabled
	}
	if err != nil {
		return fmt.Errorf("read the forwarding setting: %w", err)
	}

	var cfg proxsyslog.Config
	if err := json.Unmarshal(setting.Value, &cfg); err != nil {
		return fmt.Errorf("invalid config in settings: %w", err)
	}
	return fwd.Configure(cfg)
}

// Listen starts the HTTP server on the given address.
//
// Fiber v3 moved DisableStartupMessage out of fiber.Config and into ListenConfig.
func (s *Server) Listen(addr string) error {
	return s.app.Listen(addr, fiber.ListenConfig{DisableStartupMessage: true})
}

// Shutdown gracefully shuts down the server.
func (s *Server) Shutdown() error {
	return s.app.Shutdown()
}

// App returns the underlying Fiber app for testing.
func (s *Server) App() *fiber.App {
	return s.app
}

// SetVeeamSyncTrigger gives the Veeam handler a way to ask the collector for
// an inventory pass as soon as a server is registered, instead of leaving the
// operator on empty tables until the next tick.
//
// Wired from main after the collector is built, because the API server is
// constructed first. No-op when the Veeam handler is absent (no encryption
// key) — registering a server is impossible in that state anyway.
func (s *Server) SetVeeamSyncTrigger(t handlers.VeeamSyncTrigger) {
	if s.veeamHandler == nil {
		return
	}
	s.veeamHandler.SetSyncTrigger(t)
}

// SetNutReloadTrigger lets the NUT server routes ask the poller to re-read
// its server list at once, and SetNutPollInterval tells the device routes how
// often readings arrive. Wired from main, like SetVeeamSyncTrigger; no-ops
// without the handler (no encryption key).
func (s *Server) SetNutReloadTrigger(t handlers.NutReloadTrigger) {
	if s.nutHandler != nil {
		s.nutHandler.SetReloadTrigger(t)
	}
}

// SetNutPollInterval is the poller's NUT_POLL_INTERVAL, after its floor.
func (s *Server) SetNutPollInterval(d time.Duration) {
	if s.nutHandler != nil {
		s.nutHandler.SetPollInterval(d)
	}
}

// SetNodeSyncInterval is METRICS_COLLECT_INTERVAL: how often a full sync
// refreshes the node rows the UPS routes judge node status by, and the
// cadence the cluster responses report.
func (s *Server) SetNodeSyncInterval(d time.Duration) {
	if s.nutHandler != nil {
		s.nutHandler.SetNodeSyncInterval(d)
	}
	if s.clusterHandler != nil {
		s.clusterHandler.SetFullSyncInterval(d)
	}
}

// RunScheduledLDAPSync runs the LDAP sync when its Sync Interval is due; the scheduler
// ticks it (handlers.LDAPHandler.RunScheduledSync).
func (s *Server) RunScheduledLDAPSync(ctx context.Context) {
	if s.ldapHandler != nil {
		s.ldapHandler.RunScheduledSync(ctx)
	}
}

// RBACEngine returns the API server's RBAC engine so other components
// in the unified binary (e.g. the WebSocket server) can perform their
// own permission checks against the same engine instance. May be nil
// if the API server was constructed without a database or Redis.
//
// The WebSocket server uses this for the subscribe-time view:cluster
// check (security review H1) — without it, any authenticated user
// could subscribe to any cluster channel and stream cross-tenant
// metric / event / alert data.
func (s *Server) RBACEngine() *auth.RBACEngine {
	return s.rbacEngine
}

// ProxmoxCache returns the per-server Proxmox client cache. May be nil
// when the API server was constructed without an encryption key. The WS
// console/VNC handlers and the background collectors/orchestrators read
// this so a single cache instance is shared across every call site.
func (s *Server) ProxmoxCache() *proxmox.ClientCache {
	return s.proxmoxCache
}
