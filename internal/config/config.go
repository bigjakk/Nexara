package config

import (
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/kelseyhightower/envconfig"
)

// defaultTaskHistoryRetention mirrors the `default:` tag on
// Config.TaskHistoryRetention. Named so the tag and the clamp fallback in
// Validate cannot drift apart — they did, back when both were 24h literals.
const defaultTaskHistoryRetention = 30 * 24 * time.Hour

// Config holds all configuration for the application.
type Config struct {
	APIPort  int    `envconfig:"API_PORT" default:"8080"`
	LogLevel string `envconfig:"LOG_LEVEL" default:"info"`
	// LogRetention is how long the log files in DATA_DIR/logs (internal/logfile, Admin >
	// Logs) keep a line: "all" for good, a duration, or "0" for no files. See LogFiles.
	LogRetention        string        `envconfig:"LOG_RETENTION" default:"all"`
	DatabaseURL         string        `envconfig:"DATABASE_URL"` // or DATABASE_URL_FILE; required (validate)
	RedisURL            string        `envconfig:"REDIS_URL" default:"redis://localhost:6379"`
	JWTSecret           string        `envconfig:"JWT_SECRET"`
	EncryptionKey       string        `envconfig:"ENCRYPTION_KEY"`
	AccessTokenTTL      time.Duration `envconfig:"ACCESS_TOKEN_TTL" default:"15m"`
	RefreshTokenTTL     time.Duration `envconfig:"REFRESH_TOKEN_TTL" default:"168h"`
	RateLimitMax        int           `envconfig:"RATE_LIMIT_MAX" default:"600"`
	RateLimitExpiration time.Duration `envconfig:"RATE_LIMIT_EXPIRATION" default:"1m"`
	// TrustedProxies is a comma-separated list of IPs/CIDRs whose
	// X-Forwarded-For header may be trusted. Leave empty in deployments
	// where Nexara is exposed directly; set to the reverse-proxy network
	// (e.g. "127.0.0.1,10.0.0.0/8") when fronted by nginx/Traefik so the
	// auth/general rate limiters key on the real client IP rather than the
	// proxy. Untrusted sources have their XFF header ignored — a spoofed
	// header will not pivot the limiter to a different bucket.
	TrustedProxies []string `envconfig:"TRUSTED_PROXIES"`
	// ProxyHeader is the request header consulted for the client IP when
	// the remote address is on the TrustedProxies list. Override only if
	// the upstream proxy uses a non-standard header.
	ProxyHeader string `envconfig:"PROXY_HEADER" default:"X-Forwarded-For"`
	// CORSAllowOrigins is the comma-separated list of `Origin:` values the
	// browser API will accept (and echo back in Access-Control-Allow-Origin).
	// Empty default — cross-origin browsers (separately-served SPAs, Docker
	// deployments where the SPA lives on a different host)
	// MUST set CORS_ALLOW_ORIGINS explicitly to the public origin
	// (e.g. "https://nexara.example.com"). The Vite dev server at
	// http://localhost:3000 proxies /api and /ws to the backend, so dev
	// frontends are same-origin and do NOT require CORS to be set. A
	// literal "*" (alone or among others) allows any origin, and a startup
	// warning says so; empty sends no CORS headers at all.
	CORSAllowOrigins       string        `envconfig:"CORS_ALLOW_ORIGINS"`
	MetricsCollectInterval time.Duration `envconfig:"METRICS_COLLECT_INTERVAL" default:"30s"`
	// ResourceSyncInterval drives the fast inventory loop: one cheap
	// GET /cluster/resources per cluster per tick, so guest add/remove/move,
	// status flips, renames, and node status converge in seconds. Floored at
	// 2s in the collector; 0 disables the fast loop entirely (the slow
	// MetricsCollectInterval pass then owns all freshness, as before).
	ResourceSyncInterval time.Duration `envconfig:"RESOURCE_SYNC_INTERVAL" default:"5s"`
	// SnapshotSyncInterval drives the guest snapshot inventory loop feeding
	// the central snapshots page and the snapshot_age_days alert metric.
	// Proxmox has no bulk snapshot endpoint — each pass issues one listing
	// per guest — so this runs well below the metrics cadence. Floored at
	// 60s in the collector; 0 disables collection entirely (the central
	// page then only refreshes via per-guest resyncs).
	SnapshotSyncInterval time.Duration `envconfig:"SNAPSHOT_SYNC_INTERVAL" default:"5m"`
	// BackupArchiveSyncInterval drives the backup archive inventory loop:
	// one listing of each backup storage (a shared one per cluster, a local
	// one per node) feeding a guest's Backups tab, the Backup page and backup
	// coverage. A finished backup, prune or volume delete also starts a pass,
	// so this is the fallback for changes made outside a task Nexara sees.
	// Floored at 60s in the collector; 0 disables the inventory.
	BackupArchiveSyncInterval time.Duration `envconfig:"BACKUP_ARCHIVE_SYNC_INTERVAL" default:"5m"`
	// NodeMemoryReadInterval is how old a node's memory DIMM read may get
	// before the background pass reads it again with dmidecode over the
	// cluster's SSH credentials (as root); a read that failed after reaching
	// the node waits as long. 0 turns the pass off, and a node page's Read now
	// still works. Clusters without SSH credentials are never dialed.
	NodeMemoryReadInterval time.Duration `envconfig:"NODE_MEMORY_READ_INTERVAL" default:"24h"`
	// NodePressureSyncInterval drives the pass that copies each online node's
	// pressure stall steps from its RRD (Proxmox VE 9 keeps a day of them at
	// one-minute steps): one read per node per pass, of the last hour, or the
	// day after a gap. Floored at 60s in the collector; 0 turns it off.
	NodePressureSyncInterval time.Duration `envconfig:"NODE_PRESSURE_SYNC_INTERVAL" default:"5m"`
	// ObjectObserveInterval drives the pass that records edits made directly in
	// Proxmox, which run no task and so reach no audit row: each pass reads every
	// cluster's guest configurations and the objects Nexara shows (HA, pools,
	// SDN, the firewall, access, ACME, storage, backup jobs, mappings, metric
	// servers, options, nodes' settings) and files what changed since the last,
	// field names only. One read per
	// guest per pass, spread over the interval and never more than ten a second
	// per cluster. Held between 60s and 1h in the collector; 0 turns it off, and
	// a negative value is refused (validate), as an unreadable one is.
	ObjectObserveInterval time.Duration `envconfig:"OBJECT_OBSERVE_INTERVAL" default:"5m"`
	// VeeamSyncInterval drives the Veeam inventory pass — repositories and
	// their capacity sample, job states, backup objects and the restore
	// points of any object whose point count moved. Floored at 60s in the
	// collector; 0 disables Veeam collection entirely.
	VeeamSyncInterval time.Duration `envconfig:"VEEAM_SYNC_INTERVAL" default:"5m"`
	// VeeamSessionInterval drives the much cheaper session poll: one
	// watermarked, server-side-filtered listing per server, so a running job's
	// progress is visible without paying for a full inventory pass. Floored at
	// 30s; 0 falls back to the inventory cadence.
	VeeamSessionInterval time.Duration `envconfig:"VEEAM_SESSION_INTERVAL" default:"60s"`
	// VeeamRestorePointRetention bounds how long a restore point Veeam has
	// STOPPED reporting is kept. It is measured against last_seen_at, never
	// against the point's own age — a restore point Veeam still holds must
	// never be pruned, or every RPO and coverage figure derived from it
	// silently becomes wrong.
	VeeamRestorePointRetention time.Duration `envconfig:"VEEAM_RESTORE_POINT_RETENTION" default:"720h"`
	// VeeamSessionRetention bounds the window of job runs Nexara mirrors.
	// Unlike restore points this IS measured against the session's own age:
	// a real server holds tens of thousands of them and Nexara deliberately
	// keeps a recent window rather than the full history.
	VeeamSessionRetention time.Duration `envconfig:"VEEAM_SESSION_RETENTION" default:"720h"`
	// NutPollInterval is how often each NUT server is read for its UPS state
	// and readings. Floored at 2s in the collector; 0 turns UPS polling off,
	// and a negative value is refused (validate).
	NutPollInterval time.Duration `envconfig:"NUT_POLL_INTERVAL" default:"10s"`
	// TaskHistoryRetention bounds how far back /api/v1/tasks can answer. The
	// hourly sweep deletes terminal rows older than this.
	//
	// 30 days: an incident is often looked into weeks later, and a swept node
	// task can lose its outcome (a guest's moves to task_history_archive). At
	// some 100 tasks a day that is 3,000 rows, a few MB. The Tasks list walks the
	// started_at index at any size; its total and the per-cluster scans for
	// running and failed tasks grow with the table.
	TaskHistoryRetention time.Duration `envconfig:"TASK_HISTORY_RETENTION" default:"720h"`
	WSPingInterval       time.Duration `envconfig:"WS_PING_INTERVAL" default:"25s"`
	WSPongTimeout        time.Duration `envconfig:"WS_PONG_TIMEOUT" default:"30s"`
	// WSAllowedOrigins is a comma-separated list of origins (scheme +
	// host + optional port, e.g. "https://nexara.example.com") that the
	// /ws, /ws/console, and /ws/vnc upgrade endpoints accept the
	// `Origin:` request header from. A literal `*` or an empty value
	// accepts all origins — appropriate for self-hosted dev/lab installs
	// but logged at startup so production operators see the gap. Match
	// is exact (no wildcard subdomain support) per
	// gofiber/contrib/v3/websocket's Origins field.
	WSAllowedOrigins string `envconfig:"WS_ALLOWED_ORIGINS"`
	DataDir          string `envconfig:"DATA_DIR" default:"/data/nexara"`
	WSMaxConnections int    `envconfig:"WS_MAX_CONNECTIONS" default:"1000"`
	PprofEnabled     bool   `envconfig:"PPROF_ENABLED" default:"false"`
	PprofPort        string `envconfig:"PPROF_PORT" default:"6060"`
	ChangelogRepo    string `envconfig:"CHANGELOG_REPO" default:"bigjakk/Nexara"`
	// SecureCookies controls the Secure flag on the refresh-token cookie:
	//   auto   (default) — Secure when the request is HTTPS (honors
	//                      X-Forwarded-Proto only from a TRUSTED_PROXIES upstream)
	//   always           — always Secure; use for TLS deployments behind a
	//                      reverse proxy where scheme detection is unreliable
	//   never            — never Secure; explicit opt-in for plain-HTTP lab use
	SecureCookies string `envconfig:"SECURE_COOKIES" default:"auto"`
	// HSTSMaxAge enables the Strict-Transport-Security header (in seconds) when
	// > 0. Off by default — enabling it over a self-signed/plain-HTTP origin
	// would pin HTTPS and make cert errors unbypassable. Set it (e.g. 31536000)
	// only for an HTTPS deployment with a trusted certificate. HSTS is otherwise
	// best emitted at the TLS-terminating reverse proxy.
	HSTSMaxAge int `envconfig:"HSTS_MAX_AGE" default:"0"`
	// CompressionEnabled turns HTTP response compression (brotli / gzip /
	// deflate, negotiated from Accept-Encoding) on or off. On by default: the
	// API's largest payload, GET /api/v1/api-docs, is ~710 KB of JSON that
	// ships at ~81 KB gzipped and ~70 KB under brotli, and every client already
	// opts in or out through Accept-Encoding, so no client can be broken by it.
	//
	// The off switch exists for one real deployment, not as a general dial:
	// Nexara is commonly fronted by nginx/Traefik/Caddy (see TrustedProxies),
	// and a proxy already configured to compress makes Nexara's pass pure
	// wasted CPU — the proxy would just forward the bytes Nexara spent CPU
	// shrinking. There is deliberately no compression-LEVEL knob; Fiber's
	// default level is the balanced one and nothing here would tune it.
	CompressionEnabled bool `envconfig:"COMPRESSION_ENABLED" default:"true"`
}

// NewMetricsTicker creates a time.Ticker using the configured metrics collection interval.
func (c *Config) NewMetricsTicker() *time.Ticker {
	return time.NewTicker(c.MetricsCollectInterval)
}

// LogFiles is what LOG_RETENTION asks for: whether log files are kept, and for how long,
// where 0 is for good.
func (c *Config) LogFiles() (keep bool, keepFor time.Duration, err error) {
	switch v := strings.ToLower(strings.TrimSpace(c.LogRetention)); v {
	case "", "all":
		return true, 0, nil
	case "0":
		return false, 0, nil
	default:
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Hour {
			return false, 0, fmt.Errorf("LOG_RETENTION must be all, a duration of an hour or more such as 720h, or 0 for no log files")
		}
		return true, d, nil
	}
}

// SlogLevel parses the configured LOG_LEVEL string into a slog.Level.
// Supported values: debug, info, warn, error. Defaults to info.
func (c *Config) SlogLevel() slog.Level {
	switch strings.ToLower(c.LogLevel) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// Load reads configuration from environment variables, and the secrets that name a
// file from it (secret_files.go), auto-generates any missing secrets, and validates
// the result.
func Load() (*Config, error) {
	cfg, err := loadEnvironment()
	if err != nil {
		return nil, err
	}
	if err := cfg.ResolveSecrets(slog.Default()); err != nil {
		return nil, fmt.Errorf("secrets not resolved: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// LoadForCommand is Load for a command run beside the server, such as
// `nexara reset-password`: the same environment, NAME_FILE secrets and secrets file,
// but it never generates or writes a secret (a secret it made would not be the
// server's, and as root, docker exec's user, it would leave a file the server cannot
// read), so one the server has not resolved stays empty. It validates nothing more.
func LoadForCommand() (*Config, error) {
	cfg, err := loadEnvironment()
	if err != nil {
		return nil, err
	}
	if err := cfg.resolveSecrets(slog.New(slog.DiscardHandler), false); err != nil {
		return nil, fmt.Errorf("secrets not resolved: %w", err)
	}
	return cfg, nil
}

// loadEnvironment reads the environment and the secrets that name a file.
func loadEnvironment() (*Config, error) {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		return nil, err
	}
	if err := cfg.applySecretFiles(); err != nil {
		return nil, err
	}
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("required key DATABASE_URL missing value (set DATABASE_URL or DATABASE_URL_FILE)")
	}
	return &cfg, nil
}

func (c *Config) validate() error {
	if c.JWTSecret == "" {
		return fmt.Errorf("JWT_SECRET is empty (should have been resolved by ResolveSecrets)")
	}
	if len(c.JWTSecret) < 16 {
		return fmt.Errorf("JWT_SECRET must be at least 16 characters")
	}
	for _, origin := range strings.Split(c.CORSAllowOrigins, ",") {
		if strings.TrimSpace(origin) == "*" {
			slog.Warn("CORS_ALLOW_ORIGINS is set to wildcard '*' — this is insecure for production deployments")
			break
		}
	}
	if c.EncryptionKey == "" {
		return fmt.Errorf("ENCRYPTION_KEY is empty (should have been resolved by ResolveSecrets)")
	}
	if _, err := hex.DecodeString(c.EncryptionKey); err != nil || len(c.EncryptionKey) != 64 {
		return fmt.Errorf("ENCRYPTION_KEY must be exactly 64 hex characters (32 bytes). Generate with: openssl rand -hex 32")
	}
	// A non-positive retention would make the hourly sweep's cutoff (now-retention)
	// land at or after now, deleting every finished task_history row each tick.
	// Warn and clamp to the default rather than silently wiping task history.
	if c.TaskHistoryRetention <= 0 {
		slog.Warn("TASK_HISTORY_RETENTION must be positive — clamping to the default to avoid purging all finished task history",
			"configured", c.TaskHistoryRetention, "default", defaultTaskHistoryRetention)
		c.TaskHistoryRetention = defaultTaskHistoryRetention
	}
	// A negative interval would read as "off" to the loop's > 0 check, turning
	// the observer off without a word. 0 is the off switch.
	if c.ObjectObserveInterval < 0 {
		return fmt.Errorf("OBJECT_OBSERVE_INTERVAL must not be negative (0 turns the observer off)")
	}
	if _, _, err := c.LogFiles(); err != nil {
		return err
	}
	if c.NutPollInterval < 0 {
		return fmt.Errorf("NUT_POLL_INTERVAL must not be negative (0 turns UPS polling off)")
	}
	switch strings.ToLower(strings.TrimSpace(c.SecureCookies)) {
	case "auto", "always", "never":
		c.SecureCookies = strings.ToLower(strings.TrimSpace(c.SecureCookies))
	default:
		slog.Warn("SECURE_COOKIES must be auto|always|never — falling back to auto", "configured", c.SecureCookies)
		c.SecureCookies = "auto"
	}
	if c.SecureCookies == "auto" && len(c.TrustedProxies) == 0 {
		slog.Warn("SECURE_COOKIES=auto with no TRUSTED_PROXIES: behind a TLS-terminating proxy the refresh cookie will NOT get the Secure flag (scheme is detected as http). Set SECURE_COOKIES=always for HTTPS deployments, or set TRUSTED_PROXIES to the proxy so X-Forwarded-Proto is honored.")
	}
	return nil
}
