# Architecture

How Nexara is put together, for people changing it. Operators want the [Administration Guide](admin-guide.md) and the [Installation Guide](installation.md); how to make a change (setup, conventions, recipes, tests) is in [Contributing](contributing.md). Where this page lists what a file holds, the file is the authority: each section names it.

## Contents

- [Overview](#overview)
- [The binary](#the-binary)
- [Package map](#package-map)
- [The request path](#the-request-path)
- [Sign-in, sessions and permissions](#sign-in-sessions-and-permissions)
- [The self-service portal](#the-self-service-portal)
- [Background work](#background-work)
- [Real-time updates](#real-time-updates)
- [Database](#database)
- [Frontend](#frontend)
- [Integrations](#integrations)
- [Secrets at rest](#secrets-at-rest)

## Overview

Nexara ships as three Docker services, normally behind a reverse proxy you provide. All of the application logic is in the `nexara` container: one statically linked Go binary, built from `cmd/nexara/`, that holds the API server, the WebSocket hub, the inventory collector, the background scheduler and the embedded React frontend.

```mermaid
flowchart TB
    subgraph Outside
        U[Browser]
        PVE[Proxmox VE clusters]
        PBS[Proxmox Backup Server]
        VBR[Veeam B&R / NUT servers]
        EXT[CVE feeds:<br/>Debian, CISA KEV, FIRST EPSS]
    end

    C[Reverse proxy<br/>TLS termination]

    subgraph Stack [Docker Compose stack]
        NX[nexara<br/>Go binary]
        DB[(nexara-db<br/>PostgreSQL 16 + TimescaleDB)]
        RD[(nexara-redis<br/>Redis 8)]
    end

    U -->|HTTPS| C
    C -->|HTTP / WS| NX
    NX -->|pgx pool| DB
    NX -->|pub/sub + cache| RD
    NX -->|HTTPS + API token| PVE
    NX -->|HTTPS + API token| PBS
    NX --> VBR
    NX -->|HTTPS| EXT
```

### What runs in the binary

| Part | Where | Notes |
|---|---|---|
| HTTP server | `internal/api` (Fiber v3) | `/api/v1/*`, `/healthz`, the WebSocket upgrades and the embedded SPA |
| WebSocket hub | `internal/ws` | One event loop per replica |
| Redis subscriber | `internal/ws/subscriber.go` | Bridges Redis pub/sub into the hub |
| Collector | `runCollector` in `cmd/nexara/main.go`, work in `internal/collector` | Polls Proxmox VE, PBS, Veeam and NUT servers ([Collector](#collector)) |
| Scheduler | `runScheduler` in `cmd/nexara/main.go`, work in `internal/scheduler` | One ticker per engine ([Scheduler](#scheduler)) |

All of them share one `pgxpool.Pool` and one Redis client. The Proxmox client cache and the domain engines (alerts, DRS, the CVE scanner, rolling updates, reports and the rest) are built once, in `internal/app`, and handed to every consumer. The collector and the scheduler are leader-elected ([Leader election](#leader-election)): only one replica runs each, while every replica serves API and WebSocket traffic.

### Supporting services

- **`nexara-db`**: PostgreSQL 16 with the TimescaleDB extension. It holds the inventory (clusters, nodes, guests, storage, PBS), RBAC, alert rules, the audit log and the metric hypertables ([TimescaleDB](#timescaledb)).
- **`nexara-redis`**: Redis 8, Valkey-compatible. It fans events out across replicas, carries the Proxmox client cache's invalidations, and holds short-lived state: OIDC sign-in state, two-factor pending tokens and cached RBAC lookups. Nexara starts without it. Events, live updates and the caches then degrade until it returns, and two-factor and SSO sign-ins fail, because their pending tokens live there.
- **Reverse proxy**: not part of `docker-compose.yml`. The [Installation Guide](installation.md#reverse-proxy) has examples. `docker-compose.dev.yml` adds a Caddy container (`docker/caddy/Caddyfile.dev`) with a self-signed certificate for development; it is not a production setup.

### Frontend delivery

The SPA is built during the image build and embedded into the binary with `go:embed` (`cmd/nexara/frontend.go`). `RegisterFrontend` (`internal/api/frontend.go`) is registered after the API and WebSocket routes, so real routes match first:

- A path that names an embedded file is served from it. Files under `/assets/` carry a content hash and are cached as immutable; everything else is sent `no-cache`, so an upgrade takes effect on the next load.
- Any other path outside the API gets `index.html`, so client-side routes survive a reload.
- An unmatched `/api/*` path gets the JSON `404` error envelope, not the SPA.

There is no separate web server: the API server serves the static assets itself.

## The binary

`cmd/nexara/` holds `main.go`, `migrate.go` (the `migrate` subcommand), `reset_password*.go` (the `reset-password` subcommand) and `frontend.go` (the `go:embed` of the built SPA). `cmd/nexara/dist/` is the staging directory for the frontend build; Git ignores everything in it except a placeholder `index.html`, so the binary compiles and runs before any frontend build.

### Subcommands

`main()` checks the first argument before it reads any configuration:

| Command | What it does |
|---|---|
| `nexara healthcheck` | `GET 127.0.0.1:$API_PORT/healthz`, exit 0 or 1. The image's `HEALTHCHECK` runs it. |
| `nexara repair-integrity` | The full integrity repair, including a `REINDEX` of the `node_metrics` and `vm_metrics` hypertables. It blocks writes to them while it runs, so it is never part of startup. |
| `nexara migrate status\|up\|down <n>\|force <version>` | Recovery for the automatic migrations ([Schema management](#schema-management)). |
| `nexara reset-password [--disable-2fa] [--activate] [--revoke-api-keys] <email>` | Sets a local account's password, read from standard input (twice, without echo, on a terminal), in one transaction with the end of its sessions and its audit rows (`internal/passwordreset`), then clears its sign-in lock in Redis. It forwards the rows to syslog after the commit, through a forwarder of its own configured as the server's (`api.ConfigureSyslogForwarder`), and reads the server's settings without generating a secret (`config.LoadForCommand`). |

With no argument `main()` starts the server, as the image runs it. `help`, `-h` and `--help` print the usage and exit 0; any other first argument prints it and exits 2.

### Startup

Reading `main()` from the top:

1. **Configuration.** `config.Load()` (`internal/config`) reads the environment, and `DATABASE_URL`, `REDIS_URL`, `JWT_SECRET` and `ENCRYPTION_KEY` from the file `NAME_FILE` names when it is set (`EnvOrFile`, for Docker secrets). `LOG_LEVEL` sets a JSON `slog` logger, whose level can change while it runs (`internal/loglevel`), and which adds the stack to a logged panic (`internal/crashlog`) and writes to stdout and to files on the data volume (`internal/logfile`). A failure that ends the process goes through `fatal`, which waits for those files; `log.Fatalf` would not.
2. **PostgreSQL.** `db.ConnectWithRetry` opens the pool and retries until the database accepts connections. The pool opens up to 10 connections unless `pool_max_conns` says otherwise, closes idle ones after 5 minutes, and names them `nexara/` plus the host name in `pg_stat_activity`. `db.EnsureSchema` reads the recorded version through the pool; only when a migration is pending, or the record is dirty or newer, does it open golang-migrate's own connection (named `nexara-migrate/`, retried like the pool's while the server is full or starting) and apply the embedded `migrations/`. A restart therefore needs one connection, an upgrade two. `db.RepairIntegrity` removes duplicate rows from the inventory tables (`vms`, `storage_pools`, `nodes`), a no-op in normal operation. `db.BuildHistoryIndexes` runs in the background, because on a large install the audit-log indexes take longer to build than the healthcheck waits.
3. **Redis.** The client is built lazily (`redisutil.NewClientLazy`, `pkg/redisutil`) and probed in the background (`redisutil.WaitUntilReady`), so `/healthz` never waits on Redis and a DNS gap during a rolling restart does not stop the process. An empty or unparseable `REDIS_URL` starts the process without Redis and without a session manager: the auth routes are not mounted and nobody can sign in.
4. **pprof.** With `PPROF_ENABLED=true`, `debug.StartPprof` serves `/debug/pprof/*` on `127.0.0.1:$PPROF_PORT` (default `6060`), a listener of its own that the API port never exposes.
5. **Composition root.** `app.New` (`internal/app`) builds every long-lived service once: the JWT service, the session manager, the RBAC engine, the Proxmox client cache, the event publisher, the alert engine, the CVE scanner, the DRS engine and executor, the rolling-update orchestrator, the report generator, the virtio-win and guest-tools engines, the node memory reader, the notification registry and the backup archive inventory. The API server, the scheduler, the collector and the WebSocket server all receive these instances. A guard test (`internal/app/guard_test.go`) fails when a domain-service constructor is called anywhere else.
6. **API server.** `api.New` builds the handlers in `internal/api/handlers/` and mounts the routes declared in `internal/api/registry_*.go`, plus the legacy routes in `internal/api/router.go`. It attaches the syslog forwarder to the process-wide event publisher, so audit rows written by background code are forwarded too. Without Redis there is no publisher, and nothing is forwarded.
7. **WebSocket.** `/ws`, `/ws/console` and `/ws/vnc` are added to the same Fiber app. The WebSocket server shares the API's RBAC engine, so subscribe-time checks use the same cached lookups. The Redis subscriber that feeds the hub starts here when Redis is configured.
8. **Frontend.** The embedded SPA is mounted at `/` after every API and WebSocket route.
9. **Background work.** `runCollector` and `runScheduler` start, each wrapped in `runWithLeaderRetry`.
10. **Listen** on `:$API_PORT`.
11. **Shutdown.** `SIGINT` or `SIGTERM` cancels the root context, stops the hub and calls `srv.Shutdown()`. While DRS is following a migration, it then waits up to 8 seconds, inside the 10 seconds `docker stop` allows, for DRS to record the attempt as `interrupted`. Last, it spends up to one second sending the syslog records still queued; an entry it cannot send by then is in the audit log only.

### Long-lived goroutines

| Goroutine | Source | Leader-elected | Notes |
|---|---|---|---|
| Fiber listener | `srv.Listen` | no | Every replica serves the API and WebSockets |
| Hub event loop | `ws.Hub` | no | Per-replica state |
| Redis subscriber | `ws.RedisSubscriber` | no | Redis to hub |
| Redis ready probe | `redisutil.WaitUntilReady` | no | Background warm-up |
| Client cache subscriber | `proxmox.ClientCache.StartSubscriber` | no | Applies other replicas' credential-change invalidations |
| Collector | `runCollector` | yes, role `collector` | [Collector](#collector) |
| Scheduler | `runScheduler` | yes, role `scheduler` | [Scheduler](#scheduler) |
| Heartbeat | `heartbeatLeader` | n/a | Refreshes the role's `leader_election` row every 5 s while the role is held |

### Leader election

The collector and the scheduler must run at most once across replicas, or metric rows would be written twice and alerts fired twice. Nexara uses a heartbeat row per role (`leader_election`) rather than `pg_try_advisory_lock`: a session-scoped advisory lock is not released for hours when its holder is hard-killed, because the TCP session sits in `CLOSE_WAIT` until kernel keepalives expire.

The tunables are constants in `cmd/nexara/main.go`:

```go
leaderHeartbeatInterval = 5 * time.Second
leaderTakeoverAfter     = 30 * time.Second
leaderRetryInterval     = 10 * time.Second
leaderHeartbeatGrace    = 3 // consecutive heartbeat failures before stepping down
```

`tryBecomeLeader` is an `INSERT ... ON CONFLICT DO UPDATE ... WHERE last_heartbeat < now() - 30s`: a healthy leader cannot be displaced, and a dead one is replaced within 30 seconds of its last heartbeat, plus up to one 10-second retry. On a graceful shutdown the leader also tries to delete its row (the process does not wait for it), so a follower can usually take over at its next retry rather than after the takeover window. When a leader's heartbeat fails three times in a row, or it loses its row to a takeover, its leadership context is cancelled and everything it ran stops; `runWithLeaderRetry` then goes back to contending.

These statements, in `tryBecomeLeader`, `heartbeatLeader` and `releaseLeader`, are an exception to the rule that SQL goes through sqlc: they run on the pool directly.

## Package map

Every package under `internal/` owns one domain. `internal/api` sits at the top of the import graph: no other package under `internal/` imports it, and only `cmd/nexara` does. A package that needs a Proxmox client and the database takes both as constructor arguments rather than reaching into another package. `go list ./internal/...` is the authority for what exists. The test-fake packages `audit/audittest` and `nut/nuttest` have no row of their own.

| Package | Purpose | Key files |
|---|---|---|
| `api` | The endpoint registry, the 17 legacy routes, middleware (authentication, the session check, RBAC, rate limits) and the error envelope. | `registry.go` (`Endpoint`, `Register`, `mountRegistry`), `registry_<domain>.go`, `permissions.go`, `server.go`, `router.go`, `middleware.go`, `errors.go` |
| `api/apischema` | The request-parameter vocabulary (types, formats, patterns, bounds, enums, defaults), its compiler, and the `Params` a handler reads its input through. | `schema.go`, `params.go`, `validate.go`, `format.go`, `catalogue.go`, `stdoption.go` |
| `api/handlers` | The handlers, one file per domain. | `common.go` (`AuditLog`, `TrackTask`), `permission.go` (`requirePerm`, `requireClusterPerm` for routes whose permission is deferred), `list.go` (`RespondItems`, `RespondList`), `api_docs.go` |
| `app` | The composition root: every long-lived service is built and wired here, once. | `app.go` |
| `audit` | The one path an audit entry takes: redact the details, insert the `audit_log` row, publish the `audit_entry` event and hand a copy to the syslog forwarder. | `audit.go` (`Write`, `WriteForKey`, `WriteSourced`) |
| `auditkey` | The one spelling of the keys a cluster-page object is audited under, which its History reads it by. | `auditkey.go` |
| `auth` | JWTs, password hashing, sessions, the RBAC engine, LDAP/AD, OIDC and TOTP. | `jwt.go`, `password.go`, `session.go`, `rbac.go`, `ldap.go`, `oidc.go`, `totp.go` |
| `backuparchive` | The inventory of backup archives Proxmox VE lists on each backup storage, so a guest backed up to an NFS share, a directory or CephFS has its backups shown and counted. | `inventory.go` |
| `backupcoverage` | Whether each guest is backed up, by which provider and how recently; shared by the coverage endpoint and the compliance report. | `coverage.go` |
| `backupjobs` | Which of a cluster's backup jobs cover a guest, by Proxmox's own rule, read live and cached briefly. | `membership.go`, `cache.go` |
| `castore` | The CA certificates imported under Admin > Trusted CAs, and the pool every outbound TLS client sets as its `RootCAs` (`Roots`, or `NewTransport` for a client kept longer than a request). A guard test finds a client that sets neither. | `castore.go` |
| `changelog` | Release notes from GitHub Releases for the in-app What's new dialog. | `service.go`, `parser.go` |
| `collector` | Everything the leader polls: inventory and metrics, guest snapshots, SMBIOS and OS, node pressure, PBS, Veeam, NUT and the object observer. It also ingests and reconciles Proxmox tasks and runs the node health monitor. | `sync.go`, `fast_sync.go`, `metrics.go`, `observer.go`, `task_ingest.go`, `task_reconcile.go`, `veeam_sync.go`, `nut_poller.go` |
| `config` | Environment loading and validation, and the generated secrets. | `config.go`, `secrets.go` |
| `crashlog` | The `slog` handler that adds the stack to every line that holds a `panic`. Each `recover()` in Nexara logs what it caught under that name, which its guard test holds. | `crashlog.go` |
| `cronspec` | Five-field cron parsing and next-run calculation for schedules. | `cron.go` |
| `crypto` | AES-256-GCM for secrets at rest, and HMAC tags derived from the encryption key. | `encrypt.go`, `tag.go` |
| `db` | The pool, the embedded migration runner, integrity repair, and the sqlc-generated `db/generated/` (never edited by hand). | `connect.go`, `schema.go`, `integrity.go` |
| `debug` | pprof (`PPROF_ENABLED`). | `pprof.go` |
| `drs` | The Distributed Resource Scheduler: evaluation, planning, affinity rules and the executor. | `engine.go`, `planner.go`, `rules.go`, `executor.go` |
| `events` | The Redis event publisher and the list of event kinds. | `publisher.go` |
| `guesttools` | The virtio-win drivers and QEMU guest agent inside Windows guests, and staged updates to them. Installing the tools restarts the guest agent, the very channel the install is driven through, which shapes the whole package. | `detect.go`, `engine.go`, `pass.go`, `script.go` |
| `logfile` | The server log and the access log kept on the data volume for Admin > Logs, each as a series of segments, compressed once full. Nothing is deleted unless `LOG_RETENTION` or a nearly full volume says so (`tidy`). Writing never waits: a line goes to a bounded queue, and the log's own goroutine masks its secrets and writes it. A segment is locked (`flock`) while a replica writes it, so replicas can share the volume. The Go runtime writes a crash to the server log itself, so lines that are not JSON are masked when they are read. | `logfile.go`, `kind.go` |
| `loglevel` | How much is logged: `LOG_LEVEL`, and everything while verbose logging is on (Admin > Logs). Every logger holds the one `Level`, so a change needs no restart; the setting `logging.verbose_until` says when it ends, and each replica reads it once a minute. | `loglevel.go` |
| `migration` | Cross-cluster guest migration: pre-flight checks and the orchestrator. | `checks.go`, `orchestrator.go` |
| `netguard` | SSRF guards for outbound connections. The host policy runs when a URL is validated, and `DialControlSSRFGuard` checks the address again at connect time, which closes the DNS-rebinding window. | `netguard.go` |
| `nodemember` | The one definition of "this node name belongs to this cluster", for the API and the background engines. | `nodemember.go` |
| `nodememory` | A node's DIMM layout, read with `dmidecode` over SSH, keeping the last good read. | `reader.go`, `parse.go` |
| `notifications` | The alert engine, the channel dispatchers (email, Slack, Discord, Teams, Telegram, webhook, PagerDuty), message templates, the SSRF-safe HTTP client, per-channel rate limits and retries. | `alert_engine.go`, `dispatcher.go` (`Dispatcher`, `Registry`, `BuildRegistry`), `safenet.go`, `template.go`, one file per channel type |
| `nut` | A client for `upsd`, the Network UPS Tools server; read-only unless dialled with commands enabled. | `client.go`, `commands.go`, `parse.go`, `status.go` |
| `pbstie` | Whether a Proxmox VE storage of type `pbs` reads a PBS server registered in Nexara, from the storage's own settings. | `pbstie.go` |
| `proxmox` | The Proxmox VE and PBS API clients and the client cache. Every Proxmox call in the codebase goes through this package. | `client.go`, `client_<domain>.go`, `api_client.go`, `cache.go`, `transport.go`, `pbs_client.go`, `errors.go` |
| `pvefield` | The canonical form of a Proxmox object's fields, so the change observer and update audit rows compare values the same way, and which fields are secret. | `canon.go`, `kinds.go`, `secret.go` |
| `redact` | What is recorded in place of a secret, and where a URL can carry one. | `redact.go` |
| `reports` | Report generation (HTML and CSV), forecasting and email delivery. | `generator.go`, `renderer.go`, `gen_*.go` |
| `rolling` | The rolling node update orchestrator (drain, upgrade, reboot, restore) with its HA and capacity pre-flight checks. | `orchestrator.go`, `ha_check.go`, `capacity_check.go` |
| `safeconv` | Bounds-clamping `int` to `int32` conversions at the sqlc boundary. | `safeconv.go` |
| `scanner` | The CVE scanner: the Debian Security Tracker, CISA KEV, FIRST EPSS, package changelogs, and risk and SSVC scoring. | `cve.go`, `debian_tracker.go`, `kev.go`, `epss.go`, `changelog.go`, `risk.go`, `ssvc.go` |
| `scheduler` | The `Scheduler` whose `Run*` methods the engine tickers call. | `scheduler.go` |
| `ssh` | SSH command execution on Proxmox nodes, with host-key pinning (rolling updates, DIMM reads, node temperatures, and node maintenance on clusters whose API cannot set it, before Proxmox VE 9.3). | `client.go` |
| `syslog` | The RFC 5424 forwarder that mirrors audit entries to a syslog server. | `forwarder.go` |
| `timings` | How long the collection passes and the API requests take, and the passes left out because the last one had not ended: gathered in memory, and written to the server log once an hour, at shutdown and when a support bundle is made. | `timings.go` |
| `upscontrol` | Which instant commands and writable variables a UPS offers. | `upscontrol.go` |
| `upsfeed` | Which node a `upsmon` login comes from, and whether a node a UPS powers is protected. | `upsfeed.go` |
| `veeam` | The Veeam Backup & Replication REST client (VBR 13.1+). Separate from `proxmox` because VBR uses refreshable OAuth2 bearer tokens, a negotiated `x-api-version` header and plain UUIDs instead of UPIDs. | `client.go`, `auth.go`, `inventory.go`, `control.go` |
| `virtiowin` | virtio-win release discovery upstream and ISO downloads into Proxmox storage. | `client.go`, `engine.go`, `schedule.go` |
| `ws` | The hub, the WebSocket server, the Redis subscriber, the console and VNC relays, and the one watcher that ends a socket whose session has ended. | `hub.go`, `server.go`, `subscriber.go`, `console.go`, `vnc.go`, `console_credential.go` |
| `pkg/redisutil` | Lazy Redis client construction and the readiness probe. | `connect.go` |

Conventions across packages:

- A constructor takes its `*slog.Logger`; no package stores one in a package-level variable. A few call sites still log through `slog`'s default logger.
- The encryption key is passed in as a string wherever it is needed; it comes from `ENCRYPTION_KEY` through `internal/config`.
- `*events.Publisher` is optional and nil-safe, so a unit test need not wire Redis: every publishing method returns early on a nil receiver.
- Tests use fakes and small interfaces. There is no `testcontainers-go`; the database tests in `internal/db/` run against a throwaway Postgres named by `NEXARA_TEST_DB_URL`.

## The request path

```mermaid
sequenceDiagram
    participant B as Browser
    participant A as Fiber app (internal/api)
    participant H as Handler
    participant DB as PostgreSQL
    participant PX as Proxmox API

    B->>A: /api/v1/...
    A->>A: authentication, session check, rate limit, permission, parameter validation
    A->>H: validated parameters
    alt read
        H->>DB: sqlc query
    else change to a Proxmox object
        H->>PX: typed client call (API token)
        PX-->>H: UPID
        H->>DB: audit row + task_history row (TrackTask)
    end
    H-->>B: JSON
```

- **App-wide middleware**, in order: request timing, recover (which logs the panic), security headers, a hook that hands handlers the shared Proxmox client cache (when there is one), request ID, logging, the refusals of ambiguous request framing, of content-coded request bodies and of chunked request bodies, the log of a browser's call from another origin that leaves without CORS headers (once an hour per origin), CORS (only when `CORS_ALLOW_ORIGINS` names origins), the body-size guard, the rate limiters, the refusal of a write to a path with a trailing slash, and compression (when `COMPRESSION_ENABLED` is on). `setupMiddleware` in `internal/api/middleware.go` is the authority.
- **Per route**: authentication, the session check, the route's own rate limiter, the permission check, parameter validation, the check that a node named in the request belongs to the cluster in the path, then the handler. `mountRegistry` (`internal/api/registry.go`) builds this chain.
- **Rate limiters** count in Redis through `sharedLimiter` (`internal/api/ratelimit.go`), so every replica spends one budget; it falls back to counting in the process while Redis fails it. Build a new limiter with it: only the general limiter counts per process. What that one counts is the API, but for `/api/v1/auth/`, and the health check, never the web UI's files (`spendsGeneralBudget`). Two limiters that share a key share a budget in Redis, however many instances there are.
- **No raw database access.** Handlers use the sqlc-generated `*db.Queries`.
- **Proxmox calls are direct.** A handler that changes a guest calls Proxmox itself through `internal/proxmox`; the work is not queued to the scheduler.
- **Long-running work** is a Proxmox task. A handler that gets a UPID back records it with `handlers.TrackTask`, which writes the audit entry, inserts the `task_history` row as `running` and publishes `task_created`. The collector's task passes finish the row when Proxmox reports the task ended, and publish `task_update`.

### The endpoint registry

Routes are declared, not wired by hand. One `Endpoint` holds a route's method, path, parameters and permission, and the registry mounts it. The API documentation at `/api/v1/api-docs` is rendered from the declarations, and so are the route tables of `docs/api-reference.md` (`make api-reference`); there is no OpenAPI spec.

| Path | Holds |
|---|---|
| `internal/api/registry_<domain>.go` | One domain's declarations, in a `register<X>Endpoints` function. `registry_pools.go` is a small, complete example. |
| `internal/api/registry_vms.go` | `buildRegistry`, which calls every domain's `register…` function, and the helpers the others share (`clusterScope`, `clusterCheck`, `clusterParams`, `withParams`). |
| `internal/api/registry.go` | The `Endpoint` type, `Register` and `mountRegistry`. |
| `internal/api/permissions.go` | The `Permissions` type and its middleware. |
| `internal/api/apischema/` | The parameter vocabulary and its compiler. |
| `internal/api/router.go` | The legacy routes the registry cannot express. |

What an `Endpoint` declares:

| Field | Meaning |
|---|---|
| `Method`, `Path` | The verb, and a Fiber path under `/api/v1/`. |
| `Description`, `Group` | A one-line summary and the docs section; both required, because the declaration is the documentation. |
| `Permissions` | How the route is authorized: exactly one of the shapes below. |
| `Parameters` | Every path, query and body parameter, with its type and limits. A request naming an undeclared key gets `400`. |
| `RateLimiter` | An optional limiter, placed after authentication and before the permission check, so an unauthorized flood spends the caller's own bucket. |
| `InteractiveOnly` | A reason. Only an interactive sign-in session passes; an API key gets `403` before the route's limiter, so a refused key never spends the bucket. It is on the routes that change the caller's own credentials or end their sessions, and on those that would let a leaked key reach further than it should (opening a console, minting a hub token, reading the account, its sessions or its second-factor status, changing the display name). A test pins the set. |
| `AdmitsEndedSession` | A reason, only on an `InteractiveOnly` route: it admits a session that has already ended, so the owner can cut off whoever holds a live one, but only a session of the token's own user (`handlers.OwnSession`): a session id its user never had means the token was not issued here. Three routes have it: `POST /auth/logout-all`, `DELETE /auth/sessions/:id` and `POST /auth/change-password`. |
| `NodesCheckedByHandler` | Only on a route whose permission is `Deferred`: the body parameters that hold a node name and are checked against a cluster by the handler itself, each with the reason. Every other node parameter is checked against the path's cluster before the handler runs. |
| `Handler` | Receives the request context and the validated `Params`. It does not parse the request. |

The permission shapes:

| Shape | Meaning |
|---|---|
| `Check` | One `action:resource` permission, checked before the handler, against the cluster in the path or install-wide. |
| `Alternatives` | Passes when any one of several checks holds. |
| `AllOf` | Passes only when every check holds, each in its own scope. |
| `Deferred` | The handler decides, because the permission depends on the body or a lookup; the declaration says why. |
| `Advisory` | The handler filters its result by the permission; there is no gate. |
| `Public` | No session; the declaration says why. |
| `SelfService` | Authenticated, acting only on the caller's own identity. |
| `Portal` | A self-service portal permission on the machine `:machine_id` names, for a member of that machine; no RBAC permission is consulted. Valid only under `/api/v1/portal/machines/:machine_id`, and every route that names a machine there is this kind. Interactive sessions only: an API key gets `403`. |

`Register` panics at startup on a malformed declaration: no description or group, zero or two permission shapes, a cluster-scoped check on a path that names no cluster, a schema that does not compile, a duplicate route. A mistake in a declaration never reaches a request.

`router.go` still registers 17 routes the registry cannot express, among them `/healthz` (outside `/api/v1/`), the settings routes, the OIDC callback and the alert-rule writes. The set is closed: `TestGuard_LegacyRouteSetOnlyShrinks` fails when a route is added there.

### Every request is held to a live session

An access token is a signed JWT that stays valid for `ACCESS_TOKEN_TTL` (15 minutes by default), so a valid signature is not enough. Right after authentication, every authenticated route asks PostgreSQL whether the token's session is still live: the account is active, and the session is neither revoked nor expired. The query is one indexed lookup, runs on every request (polls included) and is never cached. A session ends on sign-out, on a revoke from the user's list of sessions, on **Sign out all devices**, on a password change, on expiry, and when an administrator or a directory sync deactivates the account.

There are two gates, both asking `handlers.LiveCredential`, except on the owner's remedies, where the interactive-session gate asks `handlers.OwnSession` instead (see `AdmitsEndedSession` above). An `InteractiveOnly` route mounts the interactive-session gate, which refuses anything but a session (`403`) and then checks that the session is live; every other authenticated route mounts the live-credential gate. An ended session gets `401` with the message `Session has ended`; a check that cannot answer gets `503` or `500`, never a pass. An API key is checked when it is read, in the same request: not revoked, not expired, and its owner active. A `Public` route has no session check. A test walks the whole route table, registry and legacy routes alike, and fails when an authenticated route lacks one of the two gates right after authentication.

### One path for audit rows

Every audit entry, whoever writes it (a handler, the collector, the scheduler, DRS, a rolling update, a migration, the LDAP sync), goes through `internal/audit`: `audit.Write`, or one of its two variants named below. `audit.Write` inserts the `audit_log` row with secrets redacted from the details, publishes the `audit_entry` event, waiting at most one second for Redis, and hands a copy to the syslog forwarder when forwarding is on. The row is the record: a dropped event or syslog record does not undo it. Handlers reach it through `handlers.AuditLog` (or `TrackTask`), background code calls it with the process-wide publisher, and a row filed from what another system reports (a task the collector found in Proxmox) goes through `audit.WriteSourced`, which keeps the row's own source and time, forwards it to syslog stamped with that time, and leaves announcing the entry to its caller. `internal/audit/guard_test.go` fails on any other insert of an audit row.

The client address reaches a row through the context: the API's middleware marks each request's with it (`audit.WithClientIP`), so every row written on that context or one derived from it carries it, a transaction's included, and a row written on a background context has none. `handlers.RecordRefusals`, inside the access logger and outside the routes, writes the `request_refused` row from the answer rather than from each check, so a new check is covered without asking. A 403 that passes on Proxmox's or PBS's refusal of Nexara's token must be made with `upstreamForbidden`, or it is recorded as the caller's; a refusal with a row of its own sets `audit.LocalRefusalAudited`. The recipe is in [Contributing](contributing.md#recording-an-action-in-the-audit-log).

## Sign-in, sessions and permissions

The flows as a client sees them (sign-in, refresh, the second factor, SSO, ended sessions) are in the [API Reference](api-reference.md#authentication). Underneath:

- **Access tokens** are HS256 JWTs signed with `JWT_SECRET`, with the issuer `nexara`, valid for `ACCESS_TOKEN_TTL`. They carry the user and the session; permissions are not in the token. Two narrower kinds exist: a hub token for `/ws`, and a console token for one console: a cluster and node, plus the guest for a guest console, valid for 60 seconds. Neither is accepted on the API.
- **Refresh tokens** are random values, not JWTs, sent as an HttpOnly cookie. The `sessions` table keeps only their SHA-256 hash, beside the session's expiry and revocation. Because the refresh token is not signed, rotating `JWT_SECRET` invalidates every access token but ends no session.
- **API keys** are random strings with an `nxra_` prefix, stored as a SHA-256 hash and a short visible prefix. A key authenticates as its owner and is checked on every request: not revoked, not expired, its owner active.
- **Service users** are rows of `users` with `auth_source` `service` (`handlers/service_users.go`): the name is in `email`, without an `@`, so no email address matches it, and the check constraint `users_service_no_sign_in` (000193) refuses it a password, a second factor and a directory or SSO link. A sign-in takes its name as an unknown one, and `CreateSessionAtEpoch` gives it no session on any path. An administrator mints its keys, and only for a service user: a key minted for a person would act, and be audited, as them.
- **Two-factor.** TOTP secrets are encrypted at rest and recovery codes are stored hashed. The pending second step of a sign-in and an unfinished enrolment live in Redis with short lifetimes, which is why a two-factor sign-in needs Redis.
- **RBAC** keeps roles, permissions, the permissions of each role and the roles of each user in four tables. An assignment is install-wide or scoped to one cluster. `auth.RBACEngine` loads a user's effective permissions through a Redis cache, cleared when a role or an assignment changes. The API checks each route's declared permission against it, and the WebSocket server uses the same engine when a client subscribes.

## The self-service portal

The portal lets an account that holds no staff role run machines handed to it. Operators read [the admin guide](admin-guide.md#self-service-portal); this is how it is built. The domain logic is `internal/portal`, with no HTTP in it; the handlers are `internal/api/handlers/portal*.go` and the declarations `internal/api/registry_portal*.go`.

- **One kind of account.** A portal user is a row of `users` with no RBAC assignment; staff are the same rows with roles. Which machines an account may use is its rows in `portal_machines` (the record of a handover) and the members of it. What someone holds on a machine has one source, `portal.Held`: every permission for the owner, a stored set for a member (closed under the implied reads and checked against the vocabulary on every read, so an entry the code does not know grants nothing), both less `portal_machines.denied_permissions`, what staff turned off for the machine. `Load`, the people changes' check under the machine's lock and the staff view all go through it, and no check asks whether someone is the owner instead of what they hold. Code that acts for no person asks `portal.Denied` itself: a customer's backup schedule is refused in the engine's claim while making backups is off.
- **The gate.** A route of the `Portal` permission kind runs `RequirePortalPermission` (`handlers/permission_middleware.go`): the interactive-session check, the portal switch, then `portal.Load`, which resolves the person's access to the machine in `:machine_id` and settles the guest's identity. The RBAC engine is not consulted. Everything that is not "this caller is a member of this machine" is one fixed `404`: the portal off, an id that is not canonical, no part in the machine, a detached record. A member who lacks the permission gets `403`; a suspended or unavailable machine is a `409` for anything that is not a read (`portal.Access.Allow`).
- **Machine identity.** A handover is keyed on `(cluster_id, vmid)`, and Proxmox reuses VMIDs, so the record also keeps the guest's `uid` and the time it was first seen. `portal.Decide` compares them with the guest now on the VMID: another type or another `uid` detaches the record, a changed first-seen time puts a record that has no `uid` in review, while with equal `uids` it only re-anchors the time; the `uid` is adopted once when the record had none, and no guest row means unavailable. Another `uid` listed with the `create` lock is unavailable too, no reason to detach: a restore to a free VMID gives the guest a temporary one and the backup's only at its end, so `vms` takes the two from one listing (`SetVMIdentity`, in the metrics pass too, as the resource sync can be off; `UpsertVM` leaves a `create` lock alone). A container's restore can remove it, so while one is open or flagged another guest on the VMID is unavailable instead of a reason to detach, and after a flagged `failed_gone` or `failed_unknown` so is the right one, until staff resolve it. `Load` applies the verdict, with the side effect in a guarded update (`DetachPortalMachine` and its siblings take the values they expected), so two requests cannot both detach or adopt. The request that detaches writes the audit row. The collector backs this with a hook for the destroy, template-conversion and restore tasks (`internal/collector/portal_guest_tasks.go`; a template cannot be handed over, so a conversion ends the handover as a destroy does) that runs in the transaction of the `task_history` write it follows, so a failed hook rolls the task row back and ingest tries again.
- **Tenure.** The record carries when the current owner's tenure began. Usage, activity and snapshot ownership are cut at it, so a new owner never sees the previous owner's history.
- **No staff role, nothing from the admin API.** Every admin route is gated on an RBAC permission the account lacks. The few that are not gated on one answer an account holding no permission at all with nothing: a read of the shared settings is empty (`callerHoldsAnyPermission`, `handlers/settings.go`), and the hub's token is refused with `403`.
- **Live pages.** The list and the machine page take their answers from the portal's live socket and poll only while it is down; see [The portal's live socket](#the-portals-live-socket).
- **Session-only by path.** `mountRegistry` puts the interactive-session gate on every route under `/api/v1/portal/` by its path, ahead of the limiter, and panics at startup on a public route declared there, so a route added tomorrow cannot forget it.
- **The console.** `POST /portal/machines/:machine_id/console-token` mints a 60-second token that names the machine and the console type (`auth.ConsoleScope.PortalMachineID`), never a cluster, node or VMID. `/ws/vnc` claims the token's `jti` in Redis (`claimPortalToken`, `internal/ws/server.go`), so a second open is refused with `403` and an open Redis cannot answer for gets `503`; it then resolves the guest when the socket opens, through `portal.Load` again, and `watchCredential` repeats that check every 5 seconds next to the credential check, so access that ends closes the socket with `3003`. Open consoles are counted in Redis sets scored by time (`portalSlots` in `internal/ws/console_credential.go`): a person per machine, a person overall, a machine overall, and the opens a minute, a person's of a machine and the machine's. The 5-second tick refreshes an entry, so one whose process died ages out; a Redis that cannot answer refuses the console. The relay follows the RFB handshake and blanks the desktop name in ServerInit (`rfbNameFilter`, `internal/ws/rfb_name.go`), as QEMU names an unnamed VM's desktop `QEMU (vm<VMID>)`; a handshake noVNC would not send, which the filter could read differently from the server, ends the console.
- **Staff side.** A handover is `manage:portal` at the guest's cluster plus the guest's view, execute, console, manage and delete, checked in the handler. Every other staff action, and every staff answer that shows a record, also needs view on the record's kind (`requireMachineView`, `requireRecordView`): the kind the staff lists filter by, whatever guest holds the VMID now. `change` checks it before its transaction and then acts only on the record it checked. The portal's settings are four reserved `settings` keys behind `/portal-admin/settings`.
- **Deleting an owner.** `portal_machines_owner_or_detached` refuses to leave an active machine without its owner, so `DELETE /users/:id` answers the `owns_machines` confirm gate with the machines and a confirm value, a digest of the account's id and theirs (`handlers/users_delete.go`). Sent back as `detach_machines`, it detaches them (`DetachPortalMachinesOwnedBy`) and deletes the account in one transaction, only while the detached set equals the confirmed one, and only for a caller with `manage:portal` and view on the kind at each machine's cluster, checked before the transaction opens.
- **Deleting a member.** The delete removes the account's places on active machines itself (`RemovePortalMembershipsOf`), in the same transaction, so each is audited as `portal_person_removed` (reason `account_deleted`); the cascade would drop them unrecorded. Before that it locks the account row (`LockUserForDelete`), so no invite can add the account between the removal and the delete (`FindInviteeAccounts` locks it too). Both paths take the account's machines first (`DetachPortalMachinesOwnedBy`, which a delete sent without `detach_machines` rolls back when it finds any, answering the refusal) and the account after, as an invite takes them. A detached machine's places go with the cascade. The waits are bounded (the connection by `authDBTimeout`, each lock by `lock_timeout`), the cascade is not.
- **Backup facts and the listing.** The backup inventory's leader-only pass also reads `extractconfig` for backups on chosen storages whose VMID has an active record, one read at a time per node, and stores facts (guest uid, type, template flag, a hash of the masked config), never the text; of a container's raw `lxc` lines and environment, which can hold secrets, they say only that there are some. A failed read is retried with backoff. The listing makes no Proxmox call: it joins the archive and PBS snapshot inventories with the facts, and shows a backup only when its uid equals the record's `pve_uid`, so two clusters sharing a datastore cannot see each other's. A backup reaches the customer as an opaque id (the facts row), resolved per machine on every request.
- **Restore checks and claim.** `internal/portal` holds one pure function over the backup's facts, the live guest, its snapshots, HA state and free space; a container's volumes have rules of their own there (`checkVolumes`), since its restore makes every volume anew on one storage; the first refusal wins and its precise reason goes to the staff audit row (`portal_restore_refused`, always for a Restore, for a Check only when it refers the customer to the provider), while the customer gets a fixed code. The claim is one transaction holding the machine's row lock and an advisory lock per cluster, inserting a `checking` row after the open-restore, daily and per-cluster caps; no lock is held across a Proxmox call. After the checks the config is read once more, `before` is recorded, and the guest's digest and record are re-read right before the call.
- **Finalize engine.** A leader-only loop every 5 seconds moves each row whose task has ended from `running` to `finalizing` by compare-and-set, then compares the restored settings with `before`, puts description, tags, a VM's CD-ROM drives with its boot order (`portal.CDROMs`, which the checks leave out of the comparison) and firewall back, and records `done` or a failure outcome with the attention flag. It is idempotent; a `dispatching` row with no UPID after 10 minutes fails without adopting a task. A failed restore can remove a container: the outcome is `failed_gone` only when Proxmox answers that its configuration does not exist and the cluster's guest list, read in full, has the VMID on no node. Anything less is tried again, then recorded as `failed_unknown`.
- **A container that is gone keeps its record and its VMID.** One SQL function says which records a restore keeps, `portal_restore_keeps` (migration 000190): a container's whose restore is open, or ended `failed_gone` or `failed_unknown` and is not resolved. Neither the identity check nor a destroy on the VMID detaches such a record, so a wrong restore can be made again, and its VMID is held: every route that makes a guest, the restore of a VM's backup and the target side of a cross-cluster migration ask `portal.LoadHeldVMIDs` right before the Proxmox call and refuse a held one, a failed read refuses too, and `next-vmid` passes over them. Why it is held is told only to a caller who may see the portal's containers. The restore of a container is not refused, being the way back: its task puts the record in review as every staff restore does, and **Resolve** ends that review with the flag, once the container on the VMID has the record's `uid` both in its live configuration and in `vms`, and staff have accepted the settings that differ from `before`, by name, so that one changed since is asked about again. The question also carries what a handover warns of (`containerRisks`).
- **Customer-made backups.** `internal/portalbackup` is the engine; the handlers are `handlers/portal_backups_made.go` and the declarations `registry_portal_backups_made.go`. Provenance is the `portal_backups` table (migration 000185): a backup is the portal's only through a row in state `present`, of the machine's current tenure, whose facts row is `ok` with the record's `uid`; anything ambiguous reads as not portal-made, so it is never counted, rotated or deleted. States: `starting` (claimed, no UPID) → `running` (UPID) → `present` (matched) or `failed`; `present` → `deleting` → `deleted`, or back to `present` when the delete fails. `failure` holds a staff-only reason code, never Proxmox text. Every vzdump sends `prune-backups=keep-all=1`, so Proxmox prunes nothing and rotation (the oldest `present` rows past `backup_limit`, protected ones skipped) is the only thing that removes a backup. The claim is one transaction under the machine's row lock and a per-cluster advisory lock, which holds the caps (one open backup per machine, no open restore, 3 Back up now a day, `backup_concurrency` per cluster); the backup's own guard failures delete the claim row. Matching a finished backup reads the inventory only, never Proxmox: same storage, node and time window of the task, facts row `ok` with the record's `uid`, and no other row naming it. The last check before the vzdump call asks a container's `feature` route whether it can be snapshotted: if so it is backed up in `snapshot` mode, running or not, as vzdump treats one that is off as stopped. If not, vzdump would copy one that runs to a folder on the node first, so that one is refused, and one that is off is backed up in `stop` mode, which never does that. Started before vzdump's turn it is then shut down for its backup, so a person is asked first (409 `stopped_backup`, sent again with `accept_stopped`). A schedule asks the route when it is turned on. A container's backup can take hours (vzdump reads it file by file, for PBS the holes of a sparse file too), so one owner's never take every slot of a cluster, and the reconcile loop stops one that runs longer than its volumes warrant, counted from the first pass that finds it begun in the task's log (`overrun.go`; in memory, so a restart starts the count again). The nodes' notification is suppressed by `notification-mode` where the node's version is known to take it. Two engines run on the scheduler's leader (`cmd/nexara/main.go`): `portal_backup_schedule` (every minute; starts due runs, a run over 6 hours late is skipped; `backup_next_at` and a `due_at` unique index make a slot run once; `NextRun` and `ScheduleMinute` are pure) and `portal_backup_reconcile` (every 15 seconds; settles `running` rows from `task_history`, matches, rotates, finishes deletes and marks a `present` row whose backup neither inventory lists as gone).
- **Notices to staff.** `internal/portalnotice` runs on the scheduler's leader every 15 seconds (`portal_staff_notices`) and sends one notice a pass, through the channel chosen in the portal's settings, for a machine whose `restore_attention_at` or `review_needed_at` differs from the matching `_notified_at`, which holds the time of the flag that was told (migration 000188). A container that waits for staff's Resolve is told of once, as its restore: the review their own restore sets is not. A sent notice, from the engine or a dead letter's replay, goes through `notifications.SettlePortalNotice`: it marks the machine and closes the notice's open dead letters.
- **A move to another cluster.** `MigrationHandler` decides at Execute whether a cross-cluster job takes the source guest's handover (from the caller's permissions, never the request) and the job's claim writes a pending `portal_moves` row with it. The orchestrator records the VMID it sends the guest to, and `internal/portalmove` (leader, every 15 seconds, and Execute for a guest that is itself the target of a pending move) settles the row once the job is over, by the one table in `decide` (`decide.go`): move, wait, drop, or give up and mark the record for review. It waits an hour (a day while Proxmox still shows the migration going on), counted only once both clusters have been read since the job ended, and seven days at most. A job Proxmox refused, or that was never sent, drops its own row at once (`failJob`), unless its claim replaced an earlier move. Until then nothing detaches or re-anchors the record, staff cannot change its owner or add people, a new migration of the guest to another cluster answers 409 unless the old job failed, and once the job is over the machine reads as unavailable. `portal_machines.moved_at` (the job's end; for a guest that came back after a completed job, its return) bounds what the portal reads by VMID or `vms.id`; backups are bounded by the tenure and matched by uid, not by `moved_at`, and portal backups left on the old cluster stop counting.
- **Hook and lifecycle exemptions.** The collector hook skips the review for a restore UPID on an open `portal_restores` row of the active record, and `ListGuestLifecycleEvents` leaves out audit rows whose `details.upid` is on a row that kept the guest's identity, so History and Activity run across it. Every restore Nexara did not check keeps the review.

## Background work

### Scheduler

The scheduler drives every periodic backend job on the replica that holds the `scheduler` role. `runScheduler` in `cmd/nexara/main.go` owns the engine table, the tickers and the leader-retry wrapper; `internal/scheduler/scheduler.go` owns the work, a `Scheduler` whose `Run*` methods the tickers call. It is built from `scheduler.Deps`: the queries, the encryption key, the task-history retention, the logger, the event publisher, the Proxmox client cache and the engines `internal/app` built (DRS engine and executor, CVE scanner, alert engine, report generator, rolling-update orchestrator, virtio-win and guest-tools engines). The handlers act on the same instances, so a manual rolling-update confirmation, a dead-letter replay or an API-started CVE scan behaves like its scheduled twin.

When leadership is acquired, every row of the `engines` table gets a goroutine of its own, which runs once at once and then on its ticker. The `scheduler started` log line is built from the same table, so it lists every engine's interval.

| Engine | Interval | Method | What it does |
|---|---|---|---|
| `scheduled_tasks` | 60 s, per cluster | `Run` | Claims due rows of `scheduled_tasks` (a 10-minute claim guard stops two ticks or two schedulers taking one row), runs each scheduled snapshot or reboot, and moves `next_run_at` on from the cron expression. |
| `scheduled_tasks_reconcile` | 15 s | `RunScheduledTaskReconcile` | Settles a dispatched run to success or failure from its `task_history` row once the collector has seen the task end. Database only. Publishes `schedule_change`. |
| `drs` | 60 s, per cluster | `RunDRS` | Evaluates each enabled DRS cluster when its evaluation interval has passed (default 300 s), or at once when an evaluation was queued, and hands recommendations to `drs.Executor`. Skips a cluster where Proxmox's native CRS auto-rebalance is active. |
| `cve_scanning` | 1 min | `RunCVEScanning` | Fails scans stuck running or pending, then scans each active cluster whose own schedule is due (24 h unless configured). |
| `kev_refresh` | 1 h | `RunKEVRefresh` | Refreshes the local CISA KEV mirror. |
| `alert_evaluation` | 60 s | `RunAlertEvaluation` | Evaluates every enabled alert rule (respecting maintenance windows), fires, resolves and dispatches, then escalates alerts still unacknowledged. |
| `report_generation` | 60 s | `RunReportGeneration` | Generates the reports whose schedule is due, and emails them when configured. |
| `report_retention` | 24 h | `RunReportRetention` | Deletes scheduled-report runs older than 90 days; on-demand runs are kept. |
| `task_retention` | 1 h | `RunTaskRetention` | Deletes finished `task_history` rows older than `TASK_HISTORY_RETENTION` (default 720 h, 30 days), moving the guest tasks among them into `task_history_archive`, and drops the guest status changes a task explained. Running tasks are never deleted. |
| `session_retention` | 1 h | `RunSessionRetention` | Deletes expired sessions. Nothing reads an expired session as anything but absent, so this only keeps the table small. |
| `cve_scan_retention` | 1 h | `RunCVEScanRetention` | Keeps each cluster's newest 20 CVE scans, plus its latest completed scan and any scan still running or pending, and deletes the rest with their node results and findings. |
| `rolling_updates` | 15 s | `RunRollingUpdates` | Advances every running rolling-update job's state machine. |
| `vm_import_reconcile` | 15 s, per cluster | `RunVMImportReconcile` | Follows the Proxmox task behind each active import and marks the job completed or failed. |
| `migration_job_reconcile` | 60 s | `migration.Orchestrator.ReconcileLapsed` | Ends the cross-cluster migration jobs that no instance follows any more, because their heartbeat stopped. |
| `virtio_win_check` | 1 min | `RunVirtioWinCheck` | Refreshes the upstream virtio-win catalog and brings each cluster whose own `next_check_at` has passed in line with its target version (every 6 h by default, or an operator's cron). |
| `virtio_win_reconcile` | 30 s | `RunVirtioWinReconcile` | Follows the Proxmox download tasks the check started. |
| `guest_tools_pass` | 1 h | `RunGuestToolsPass` | Detects the tools installed in running Windows guests on clusters with the feature on, and stages updates. |
| `guest_tools_reconcile` | 60 s | `RunGuestToolsReconcile` | Follows guests with an update in flight. |
| `ldap_sync` | 1 min | `Server.RunScheduledLDAPSync` | Syncs the enabled LDAP configuration once its **Sync interval** (60 minutes by default, 0 off) has passed. It belongs to the API server, so `cmd/nexara/main.go` passes it in rather than putting it in `scheduler.Deps`. |

Failure isolation:

- **One goroutine per engine**, so a long pass (a rolling drain or a DRS migration waits on Proxmox tasks for many minutes) cannot starve the others, alert evaluation above all.
- **In-flight guard.** A tick that fires while the engine's previous pass is still running is skipped, not queued.
- **Per-cluster engines** (marked "per cluster" above) handle each cluster in a goroutine of their own and leave alone a cluster whose previous pass is still running, so the slowest cluster does not hold the others back. Their tick does not wait for the last pass.
- **Panic recovery** lives inside each `Run*` method and in `ldap_sync`'s handler: a panic is logged and the other engines carry on. The `migration_job_reconcile` row has no recovery of its own.
- **DRS** remembers when it last evaluated each cluster in a field of the `Scheduler`. A cluster this process has never evaluated is evaluated on its first pass, which is how a newly elected leader picks up the whole fleet.
- **DRS history cleanup** runs once when the scheduler starts (`CleanupStaleDRSHistory`): it marks `cancelled` the rows over an hour old that a killed instance left `pending`. A graceful shutdown records `interrupted` instead, and the cleanup leaves those alone.

When leadership moves, a rolling update resumes from its persisted state at the new leader's next tick. An interrupted CVE scan does not resume: `RunCVEScanning` marks it failed once it has been stuck for 2 hours, and the cluster scans again when its schedule next falls due.

The recipe for a new periodic job is in [Contributing](contributing.md#adding-a-periodic-job).

### Collector

The collector turns Proxmox VE, PBS, Veeam and NUT servers into rows, on the replica that holds the `collector` role. It is the only steady poller of those APIs; every other Proxmox call is on a request path or driven by an engine.

The parts, in `internal/collector/`:

| Type | Does |
|---|---|
| `Syncer` (`sync.go`, `fast_sync.go`, `snapshot_sync.go`, `backup_archive_sync.go`, `os_type_sync.go`, `smbios_sync.go`, `node_pressure_sync.go`, `token_expiry_sync.go`, `task_ingest.go`, `task_reconcile.go`) | Discovers nodes, guests, storage and PBS state and upserts them, detects state transitions, and ingests Proxmox tasks into `task_history`. |
| `MetricCollector` (`metrics.go`) | Writes the time-series rows and publishes each cluster's live snapshot to Redis. |
| `HealthMonitor` (`health.go`) | Counts consecutive failures per node. At three it marks the node offline and publishes `node_offline` on `nexara:alerts:<cluster_id>`; a success marks it online again. |
| `Publisher` (`publisher.go`) | Redis pub/sub for metric snapshots and node-offline messages. |
| `Observer` (`observer.go`) | Records edits made directly in Proxmox that ran no task. |
| `VeeamSyncer` (`veeam_sync.go`) | Mirrors Veeam repositories, jobs, backup objects, restore points and sessions. |
| `NutPoller` (`nut_poller.go`) | Reads each NUT server and records every UPS's readings, state and power events. |

Each loop except the resource sync runs one pass as soon as the role is acquired, so a newly promoted replica does not show stale data, then ticks (the resource sync starts at its first tick); each recovers its own panics.

| Loop | Interval (default) | Floor | What it does |
|---|---|---|---|
| Metrics pass | `METRICS_COLLECT_INTERVAL` (`30s`; the shipped `docker-compose.yml` sets `10s`) | none | `SyncAll`: the full per-cluster pass below, then `ProcessResults` writes the metric rows and publishes the snapshot. Clusters sync in parallel, each under its own deadline (four times its `sync_interval_seconds`, at least 2 minutes). |
| Resource sync | `RESOURCE_SYNC_INTERVAL` (`5s`) | 2 s; `0` off | `SyncAllResources`: one `GET /cluster/resources` per cluster, diffed against the database, so a guest's add, remove, move or status change shows within seconds. |
| PBS pass | `METRICS_COLLECT_INTERVAL`, at least 30 s | 30 s | `SyncAllPBS`, on a loop of its own so a slow PBS server cannot stretch the Proxmox VE sampling interval. |
| Guest snapshots | `SNAPSHOT_SYNC_INTERVAL` (`5m`) | 60 s; `0` off | One snapshot listing per guest; feeds the **Snapshots** page and the `snapshot_age_days` alert metric. |
| Guest SMBIOS | `SNAPSHOT_SYNC_INTERVAL` | 60 s; `0` off | Caches each VM's `smbios1` UUID for Veeam guest matching. Idle until a Veeam platform is mapped to a cluster. |
| Guest OS | 1 minute | none | Refreshes each guest's detected OS, on a loop of its own because a guest agent that never answers costs seconds per VM. |
| Backup archives | `BACKUP_ARCHIVE_SYNC_INTERVAL` (`5m`) | 60 s; `0` off | One listing per backup storage (`SyncAllBackupArchives`), feeding the guest Backups tab, the Backup page and backup coverage. Also runs at once when a backup, prune or volume-delete task finishes. |
| API token expiry | 1 hour (fixed) | none | Reads each cluster's own API token for its expiry date, which feeds the `token_expiry` issue. |
| Node pressure | `NODE_PRESSURE_SYNC_INTERVAL` (`5m`) | 60 s; `0` off | Copies each online node's pressure-stall steps from its RRD into `node_pressure`. A Proxmox VE 8 node yields nothing. |
| Memory modules | hourly tick (every `NODE_MEMORY_READ_INTERVAL` when that is shorter, at least 1 minute); a node is read once its last read is older than `NODE_MEMORY_READ_INTERVAL` (`24h`) | `0` off | Runs `dmidecode` over the cluster's SSH credentials. Nodes without credentials are never dialled. |
| Object observer | `OBJECT_OBSERVE_INTERVAL` (`5m`) | held between 60 s and 1 h; `0` off | Starts a pass for every cluster whose last pass has finished, so one slow cluster never delays another, and files what changed without a task into `cluster_object_changes` (field names only). |
| Veeam inventory | `VEEAM_SYNC_INTERVAL` (`5m`) | 60 s; `0` turns off all Veeam collection | Also runs at once when a Veeam server is registered, if the replica that handled the request is the one holding the `collector` role; otherwise the next tick picks it up. |
| Veeam sessions | `VEEAM_SESSION_INTERVAL` (`60s`) | 30 s; `0` uses the inventory interval | One filtered, watermarked listing per server. |
| NUT poller | `NUT_POLL_INTERVAL` (`10s`) | 2 s; `0` off | One goroutine per enabled NUT server, so a slow `upsd` delays neither Proxmox sampling nor another server. It rereads the server list every 30 s, or at once when a server is added, changed or removed. |

The metrics pass, for each active cluster: decrypt the API token, take a client from the cache, then

1. list the nodes, the Proxmox VE version, `GET /cluster/resources` (HA state, pool membership, guest CPU, each guest's `uid` and lock) and the HA manager status;
2. per node, one after another, its status, then its VMs and containers, removing stale rows only for nodes whose listing completed. Then, for up to four nodes side by side, what is slow to read or hardly changes (`syncSlowReads`): a node's storage list, though one that took *t* is not read again for 8*t* (two minutes at most), because Proxmox tries every enabled storage before it answers and a dead one holds it up; and every two minutes its settings (DNS, time zone, subscription), disks, network interfaces and PCI devices;
3. node addresses and quorum, storage replication jobs and Ceph status, once per cluster;
4. detect inventory changes, and publish one `inventory_change` at the end of the pass;
5. ingest tasks (`syncTasks`) and reconcile running ones (`reconcileRunningTasks`);
6. read the logs of finished backup jobs, then settle which guest status changes and observed object changes a task explains.

When the configured `api_url` member is unreachable, the pass fails over to another member ([Proxmox VE client](#proxmox-ve-client)). A failed cluster records a failure for each of its nodes with the health monitor.

Metric rows written:

| Hypertable | Written by | Holds |
|---|---|---|
| `node_metrics` | metrics pass | Per-node CPU, memory, disk and network I/O |
| `vm_metrics` | metrics pass | The same per guest (VMs and containers), plus the guest's pressure-stall columns |
| `node_pressure` | node pressure loop | Per-node CPU, I/O and memory pressure steps |
| `ceph_cluster_metrics`, `ceph_osd_metrics`, `ceph_pool_metrics` | metrics pass | Ceph health, OSDs, capacity and IOPS |
| `pbs_datastore_metrics` | PBS pass | Per-datastore total, used and available |
| `veeam_repository_metrics` | Veeam inventory loop | Per-repository capacity |
| `ups_metrics` | NUT poller | Per-UPS readings |

What the collector records:

- **Audit rows**, through `internal/audit`, so each also reaches syslog: a task that ran in Proxmox without Nexara (filed with the source `proxmox` and the task's own start time), a failed cluster sync, a cluster served through a member other than its `api_url`, a certificate that no longer matches its pin, a node removed from a cluster, and a cluster whose reported name no longer matches the recorded one. A failed sync is reported once it has failed two passes in a row (a certificate mismatch at once), and a failover once it has lasted 2 minutes, each once per outage; an outage that stays clear for 2 minutes files a `sync_restored` or `cluster_endpoint_restored` entry, and the server log repeats a lasting failure every 30 minutes. A state change such as a VM stopping publishes `vm_state_change` and writes no audit row of its own; the task behind it, when there was one, is the row.
- **Events**: `inventory_change` and `vm_state_change` from the metrics pass and the resource sync (`vm_state_change` also from the guest OS loop), `audit_entry` and `task_update` from task ingest, `alert_state_change` when a removed node's alerts are resolved, `pbs_change` from the PBS pass, `snapshot_change` from the snapshot loop, `veeam_change` from Veeam, and `ups_change` from the NUT poller when a UPS changes state or reachability.
- **Tasks**: task ingest inserts `task_history` rows and publishes `task_created`. It then links the tasks Proxmox ran as parts of one action (an HA request and the task the HA manager ran for it, a live migration and its start on the target node) as keys in the audit entries' details. `reconcileRunningTasks` polls each task still `running`, finishes it and publishes `task_update`. A task Proxmox can no longer report on is marked failed with exit status `vanished` after 24 hours.

## Real-time updates

A change made outside the user's own request (the collector finds a new VM, DRS moves a guest, a CVE scan ends) reaches the browser through Redis and the WebSocket hub, not through polling.

```mermaid
flowchart LR
    COL[Collector] --> EP
    SCH[Scheduler] --> EP
    H[API handler] --> EP
    EP[events.Publisher] -->|JSON event| R[(Redis pub/sub)]
    R --> SUB[ws.RedisSubscriber]
    SUB --> HUB[ws.Hub, per replica]
    HUB -->|room fan-out| WS[Browser socket]
    WS --> INV[useEventInvalidation]
    INV -->|invalidate query keys| QC[TanStack Query]
    QC -->|refetch| H
```

The loop closes in the browser: `frontend/src/hooks/useEventInvalidation.ts` maps each event kind to the TanStack Query keys to invalidate, and the next render refetches through the normal request path. Nothing patches cached data; the client always re-reads. Live metric snapshots take a shorter path: the collector publishes each pass's snapshot per cluster, and a page that draws a live chart subscribes to it.

Redis is the seam that lets Nexara run more than one replica. Every replica subscribes to the same channels and fans each message out to its own clients, while the leader-elected collector and scheduler publish once.

### The hub

The hub (`internal/ws/hub.go`) owns every client connection on its replica. All of its state (clients, rooms, each client's rooms, the last message per room) is confined to one goroutine; other code sends it commands over channels, so there is no mutex on the hot path.

- **Slow clients are evicted.** A broadcast is a non-blocking send into each subscriber's buffer (256 messages); a client whose buffer is full is removed at once, so one stuck client cannot hold memory or delay the others. The hub refuses new connections beyond `WS_MAX_CONNECTIONS` (default `1000`).
- **A new subscriber gets the room's last message** at once, so a page that just loaded shows the latest state without waiting for the next tick.
- **Across replicas**, `internal/ws/subscriber.go` pattern-subscribes to `nexara:metrics:*`, `nexara:alerts:*`, `nexara:events:*` and `nexara:audit:*`, maps each channel to its room (`ws.RedisChannelToClient`) and broadcasts locally. A payload that is not valid JSON is dropped. The subscriber reconnects when the subscription drops. The client cache's `nexara:cache:invalidate` channel is not among the patterns and never reaches the hub.
- **Client frames** are JSON control messages (`{"type": "subscribe", "channels": [...]}`), at most 4096 bytes. A channel name must match the pattern in `internal/ws/message.go`, and one client may hold 256 subscriptions.
- **Messages are compressed** when the browser offers it (every current browser does): `/ws` and `/ws/portal` agree to per-message deflate, each message compressed on its own (the library has no context takeover), about a quarter of the bytes for the JSON they carry. `/ws/console` and `/ws/vnc` relay their streams uncompressed.
- **The portal's sockets have a hub of their own** (`NewPortalHub`; see [The portal's live socket](#the-portals-live-socket)), with its own `WS_MAX_CONNECTIONS` cap, so customers never take a staff connection. Nothing the Redis subscriber relays is broadcast into it, and a room there forgets its last message once it empties.

### Who may join a room

A browser does not open `/ws` with its access token. It asks `POST /api/v1/auth/ws-token` for a short-lived token scoped to the hub and passes it in the `Sec-WebSocket-Protocol` header (`nexara.token, nexara.token.<jwt>`), which keeps it out of URLs and logs; a token in the URL (`?token=`) is refused on every WebSocket route, and so is an access token. Only a live interactive session can mint the hub token; an API key gets `403`. Console and VNC upgrades take a separate token, minted for one cluster, node and guest.

Permissions are checked when a client subscribes, not when a message is published. The WebSocket server is given the API's RBAC engine, so each check runs once per subscription and shares its cached lookups. A refused subscribe gets a generic `forbidden`. If RBAC is not wired at startup the server logs a warning and refuses every subscription, `system:events` included. An error in the RBAC check also refuses.

| Client room | Redis channel | Published by | Who may subscribe |
|---|---|---|---|
| `cluster:<id>:metrics` | `nexara:metrics:<cluster_id>` | `collector.Publisher`, once per metrics pass | `view:cluster` on that cluster |
| `cluster:<id>:events` | `nexara:events:<cluster_id>` | `events.Publisher.ClusterEvent` | `view:cluster` on that cluster |
| `cluster:<id>:alerts` | `nexara:alerts:<cluster_id>` | `collector.HealthMonitor`, when a node goes offline | `view:cluster` on that cluster |
| `cluster:<id>:audit` | `nexara:audit:<cluster_id>` | `events.Publisher`, for a cluster's `audit_entry` | `view:audit` on that cluster |
| `system:events` | `nexara:events:system` | `events.Publisher.SystemEvent` | any session whose user holds a permission at any scope |
| `system:audit` | `nexara:events:system-audit` | `events.Publisher`, for an `audit_entry` with no cluster | `view:audit` install-wide |

An empty or all-zero cluster ID counts as no cluster. Audit entries ride rooms of their own because they name who did what to which user, setting or role.

### Sockets are held to the sign-in that opened them

A hub token and a console token name the session or API key that minted them; a token that names neither is refused, and the client asks for a fresh one. One watcher, `watchCredential` in `internal/ws/console_credential.go`, serves `/ws`, `/ws/console` and `/ws/vnc`. A socket whose session has already ended is refused at open, and a staff console also asks for its console permission then, before Proxmox is asked for anything: the mint asked too, but a token outlives the mint by up to its minute. Every 5 seconds the watcher checks that the credential is still live and, for a console, that the user still holds the console permission on that cluster. On the same tick the hub re-checks every subscription with one permission load, and drops one that is no longer allowed with a `forbidden` message naming the channel.

| Close code | Meaning | What the SPA does |
|---|---|---|
| `3000` | The session ended. | Has the app check its session, which signs the user out; a console stops and does not reconnect. |
| `3003` | Console access was removed. | Says so; neither signs out nor reconnects. |
| `1011` | A check kept failing (12 times in a row, about a minute). | May reconnect. |

A failed lookup is never read as "ended" or "removed", and a failed permission load drops nothing.

### The portal's live socket

`/ws/portal` pushes a customer's machine list and machine pages (`internal/ws/portal_socket.go`, `portal_feed.go`). Its token comes from `POST /api/v1/portal/ws-token`: scope `portal`, minted only by an interactive session, held to that session as a hub token is, and taken only from `Sec-WebSocket-Protocol`. Each route refuses the others' tokens. Its channels are `portal:<user-id>:machines` and `portal:<user-id>:machine:<machine-id>`, named with the person's own id, so a room is one person's and its frames carry their permissions. A staff room is not a valid name there, and RBAC is never asked. A frame naming more than 16 channels, or one past the socket's small frame budget, closes the socket with `1008` before any lookup, and a channel naming another person is refused without one. The rest of a frame costs one switch read and one `ListPortalMachinesForUser`: every refusal is the same `forbidden` naming the channel, a channel past the 16 a socket may hold gets `too many subscriptions`, and a lookup that fails refuses nothing (`subscribe check failed`), so the SPA asks again for every channel still unconfirmed at its next 25-second ping. The watcher's 5-second tick re-checks with one switch read and one listing per socket. A person may hold 8 portal sockets per replica; the ninth is closed with `1008`.

A feeder runs on every replica for its own hub's rooms. The Redis subscriber tells it the channel of each message it relays; a message on a cluster's events, metrics or audit marks dirty the rooms whose machines are on that cluster, and any audit entry marks every list room dirty, so a machine handed over or shared shows at once. A room emptied and joined again (`Hub.Rooms` gives each room a generation) is built afresh. Every 500 ms it rebuilds the dirty rooms, four at a time, with the REST routes' builders (`internal/portal/view.go`) after `portal.Load` settles the guest's identity, and sends a room its frame when the bytes changed. Every 30 seconds it rebuilds and sends every room, but only while relayed messages are arriving: with none for a minute (Redis down, no collector) it sends nothing, so the pages fall back to polling. A detach a rebuild makes is audited as the REST gate audits one. The SPA polls only while a page's channel is not live: the socket down, the channel unconfirmed, or no frame for 75 seconds.

The portal mirrors the staff side wherever its isolation and its exposure to the internet allow. Both sockets share the SPA's socket store (`createSocketStore`: connect, back-off from 1 to 30 seconds, re-subscribe and refetch what is on screen after a reconnect), the 25-second ping, the server's ping and pong timeout, the credential watcher (every 5 seconds; `3000` and `1011`), the `Origin` allow-list, a 60-second token in `Sec-WebSocket-Protocol` held to the session that minted it from an interactive-only route, compression, and Redis as the seam between replicas. Where they differ, and why:

| | Staff hub (`/ws`) | Portal socket (`/ws/portal`) | Why |
|---|---|---|---|
| Who may open it | an account holding some permission (the mint answers others `403`, which the store takes as final) | anyone while the portal is on (the mint answers `404` while it is off; the store takes `403` and `404` as final) | each serves its own side |
| Token | scope `hub`, `POST /auth/ws-token` | scope `portal`, `POST /portal/ws-token` | each route refuses the other's token |
| Hub | the staff hub | a hub of its own, with the same cap | customers never take a staff connection |
| Rooms | a cluster's or the install's, shared by everyone allowed | one person's, named with their id | a frame carries the person's own permissions |
| A frame is | an event or a metrics summary; the page refetches what it shows | the page's REST answer itself | an event and a refetch would cost a request per change |
| Who sends frames | publishers send once to Redis; every replica relays | a feeder on each replica rebuilds its own rooms when those messages arrive | the answer is per person |
| Subscribe check | RBAC, per channel | membership, one listing per frame | a customer holds no RBAC permission |
| The 5-second re-check | one load of the user's permissions | one read of the portal switch and one listing | as the subscribe check |
| A refusal | `forbidden` naming no channel at subscribe (a drop at the re-check names it) | `forbidden` naming the channel, both times | the portal store asks again for unconfirmed channels |
| Limits | 256 channels | 16 channels, a subscribe-frame budget and 8 sockets per person per replica (`1008`) | the portal faces the internet |
| The room's last message | replayed to a new subscriber, kept after the room empties | replayed while the room has members, forgotten after | a person's frame must not outlive their room |
| Pages while connected | keep polling at the user's refresh preference; events add refetches | the list and the machine page stop polling while their channel is live, and poll at their fixed rates while it is not; addresses (every 30 s), snapshots and backups (while something runs) keep their polls | the portal's request budget |
| Unconfirmed channels | not asked again | asked again at each ping | a lookup that failed is no refusal |

### Event kinds

Every event carries a `kind`. `internal/events/publisher.go` holds the list; `grep -rn "events.Kind" internal/` shows every producer. The last column is what `useEventInvalidation` refreshes; every kind has a case.

| Kind | Published by | Refreshes |
|---|---|---|
| `task_created` | `handlers.TrackTask`, the task-create handler, the collector's task ingest for tasks started outside Nexara, `drs.Executor`, `migration.Orchestrator`, `rolling.Orchestrator`, the scheduler when it starts a scheduled task | Activity panel, tasks, the cluster's schedules and Histories |
| `task_update` | The collector's task reconcile and link pass, the migration orchestrator, `drs.Executor`, the task clear and status handlers | As `task_created`; a finished task that rewrote a guest's config (a disk move, a resize, a rollback) also re-reads the cluster's storage and cached guest configs |
| `audit_entry` | `audit.Write`, for every audit row, and the collector's task ingest for a task started outside Nexara | Audit log, Activity panel, Histories |
| `vm_state_change` | The collector (resource sync, full pass, guest OS detection), the guest power, config, snapshot and disk handlers, the pool handlers, the task watcher, `migration.Orchestrator` | The cluster's VM and container lists |
| `inventory_change` | The collector, the scheduler when a VM import completes, the guest create, clone and destroy handlers, storage handlers, `drs.Executor`, `migration.Orchestrator` | Clusters, nodes, guests, storage, folders, pools, HA and backup jobs |
| `migration_update` | Guest migrate handlers, the migrations handlers, `migration.Orchestrator` | Migrations page, the cluster's VMs |
| `drs_action` | `drs.Executor` as recommendations are advised and migrations start, finish, fail or are interrupted; the evaluate trigger | DRS history, the cluster's VMs |
| `pbs_change` | The collector's PBS pass, the PBS handlers (garbage collection, snapshot delete, protect, prune, namespaces, backup groups, verify, prune and sync jobs, datastore options) | PBS servers, snapshots, backup coverage, audit log |
| `backup_archive_change` | The backup archive inventory: archives added or removed, a storage readable or not, an archive's notes or protection changed | Backup archives, backup storages and backup coverage |
| `cve_scan` | `RunCVEScanning` and the manual scan handler, on completion or failure | That cluster's posture and scans |
| `alert_fired` | `notifications.Engine` when a rule fires, the dead-letter replay and channel test handlers | Alerts, rules and summary |
| `alert_state_change` | Alert acknowledge and resolve handlers, the collector when it resolves the alerts of a pruned node | Alerts, rules and summary |
| `report_generated` | The scheduler and the on-demand report handler, on success | Report runs |
| `rolling_update` | `rolling.Orchestrator` step transitions, rolling-update handlers | Rolling-update jobs and nodes |
| `ha_change`, `pool_change`, `replication_change`, `acme_change`, `access_change` | The HA, pool, replication, ACME and Proxmox access-control handlers' writes | That cluster's data of the same kind |
| `apt_repo_change` | APT repository handler writes | That node's APT repositories |
| `vm_import` | VM import handlers and the import reconcile | That cluster's VM imports |
| `snapshot_change` | The collector's snapshot pass, the per-guest resync handler | Central snapshots, a guest's snapshots tab |
| `veeam_change` | The collector's Veeam syncer, Veeam control handlers | Veeam servers and guest protection |
| `ups_change` | The NUT poller on a state or reachability change, NUT server and UPS handlers (a system event) | NUT servers, UPS devices and events, a UPS's History |
| `schedule_change` | The scheduler, when it settles a scheduled run from its Proxmox task | The cluster's schedules |

The envelope (`Event` in `internal/events/publisher.go`) is deliberately thin: a kind, the cluster, the resource type and ID, an action, an error and a timestamp. A client refetches the data; the event is a hint to do so, never the data itself. `Error` is empty on success; a task watcher sets it through `ClusterEventWithError` when a Proxmox task ends badly, truncated to 512 bytes before it is broadcast.

`useEventInvalidation` maps kinds to query keys coarsely, because over-invalidating is cheap and a missed invalidation is a bug. It debounces events for 300 ms, so a burst (a bulk action's `inventory_change`s) refetches each key once, and re-reads a History at most once every 5 seconds. The recipe for a new kind is in [Contributing](contributing.md#publishing-a-live-event).

## Database

### Schema management

`migrations/` is the one source of the schema: the same files drive `make migrate-up`/`make migrate-down` (the golang-migrate CLI reading the directory) and the binary's startup (`db.EnsureSchema`, running golang-migrate over the copy `migrations/embed.go` embeds with `//go:embed *.sql`). State lives in golang-migrate's `schema_migrations` table: the current version and a `dirty` flag. A database an older runner tracked in `applied_schema_files` is carried into `schema_migrations` on first boot.

Each migration runs in one transaction (golang-migrate's default, not turned off), so `CREATE INDEX CONCURRENTLY` cannot be used. An index too slow to build inside a migration is built after startup instead, as `db.BuildHistoryIndexes` does for the audit log; until it is built, or on an install where it never builds, the History selectors still answer through the narrower indexes the migrations made, reading more rows. How to write a migration, and when one counts as breaking, is in [Contributing](contributing.md#adding-a-migration).

A failed migration leaves `schema_migrations` dirty, and every later start refuses to boot. Recovery runs from the shipped image, with no golang-migrate install:

```bash
docker compose run --rm nexara migrate status
```

| Subcommand | Does |
|---|---|
| `status` | The applied version, the dirty flag, and the version this binary embeds. |
| `up` | Applies every pending migration without starting the server. |
| `down <n>` | Rolls back exactly `n` migrations with their `.down.sql`. Can drop data. |
| `force <version>` | Overwrites the recorded version and clears the dirty flag without running any SQL. |

The recovery is: inspect the database, `force` the version whose migration is actually fully applied (usually the one before the failure), then `up` or restart. Take a backup before `force` or `down`: `force` changes only the record, so forcing the wrong version leaves the schema and the record disagreeing. The subcommand reads `DATABASE_URL` (or `DATABASE_URL_FILE`, through `config.EnvOrFile`) directly rather than the full configuration, so it works when unrelated settings (`JWT_SECRET`, `ENCRYPTION_KEY`) are missing or wrong. The operator's procedure is in the [Installation Guide](installation.md#recovering-from-a-failed-upgrade).

### sqlc

Go code does not contain SQL. Every query is in `queries/*.sql` with a sqlc annotation, and `make generate` writes the typed Go into `internal/db/generated/`, which is never edited by hand. sqlc reads the schema from `migrations/` (`schema:` in `sqlc.yaml`), so a query against a new table needs its migration first.

`sqlc.yaml` maps `uuid` to `uuid.UUID`, `timestamptz` to `time.Time` and `jsonb` to `json.RawMessage`, and tags the credential columns (encrypted credentials and passwords, user password hashes, session refresh-token hashes, TOTP secrets, notification channel configs) `json:"-"`, so a stray `c.JSON(row)` cannot serialize one. The API-key hash (`api_keys.key_hash`) and the TOTP recovery-code hash (`code_hash`) are not tagged.

The exceptions to "all SQL through sqlc" are few and deliberate: the leader-election statements in `cmd/nexara/main.go`, the schema and integrity code in `internal/db/`, the first-user advisory lock in `internal/api/handlers/auth.go`, and the collector's `COPY` of metric rows (`internal/collector/batch.go`).

### TimescaleDB

Time-series data lives in TimescaleDB hypertables: tables partitioned into chunks by time, so a range query reads only the chunks it needs. To the code they are ordinary tables.

| Hypertable | Created in |
|---|---|
| `node_metrics`, `vm_metrics` | `000002_timescaledb_metrics` (the guest pressure columns in `000113_vm_metrics_pressure`) |
| `ceph_cluster_metrics`, `ceph_osd_metrics`, `ceph_pool_metrics` | `000006_ceph_metrics` |
| `pbs_datastore_metrics` | `000007_pbs_metrics` |
| `veeam_repository_metrics` | `000088_veeam_inventory` |
| `node_pressure` | `000114_node_pressure` |
| `ups_metrics` | `000131_nut_ups` |

Continuous aggregates pre-bucket the raw rows for long-range charts: 5-minute and 1-hour rollups of `node_metrics`, `vm_metrics`, `ceph_cluster_metrics` and `ups_metrics`, and a 5-minute rollup of `pbs_datastore_metrics` and `veeam_repository_metrics`, each refreshed by a policy on its own schedule. The metrics handler (`internal/api/handlers/metrics.go`) picks the source by the requested range: `1h` and `6h` read raw samples, `24h` the 5-minute rollup and `7d` the 1-hour rollup.

A retention policy drops raw rows after 30 days. The rollups have none: they are far smaller and keep long-range charts working.

The extension is created at the top of `000002_timescaledb_metrics.up.sql`. `nexara-db` runs the `timescale/timescaledb:latest-pg16` image, which ships it: a plain `postgres:16` image will not do. `create_hypertable` is not idempotent the way `CREATE TABLE IF NOT EXISTS` is, so a migration that could run twice passes `if_not_exists => TRUE`; converting a table that already holds data needs `migrate_data => true`.

## Frontend

The SPA is React 19 and TypeScript in strict mode, built with Vite. Its entry is `frontend/src/App.tsx`.

### Feature modules and the page kit

The code is organised by feature, not by type. Each top-level concern has a directory under `frontend/src/features/` that owns its pages, components, API hooks, types and pure logic, so a change to alerts stays in `features/alerts/`, each page is a lazily loaded chunk of its own, a test sits beside the code it covers, and a feature can be removed by deleting its directory and its routes. Cross-feature pieces live in `frontend/src/components/`, never under a feature. Some features only supply API hooks to another feature's pages (`pools`, `replication`, `acme`). The module layout and the recipe are in [Contributing](contributing.md#frontend-feature-modules).

Pages and dialogs are built from the page kit in `frontend/src/components/page/`, so every page has the same top, the same flat blocks and the same form fields:

| Piece | Use |
|---|---|
| `PageHeader` | The top of a list or settings page: a title, one sentence and the actions. |
| `DetailHeader`, `Breadcrumbs`, `Fact`, `StatusFact` | The top of a page about one thing (a guest, a node, a cluster, a store): where it sits, its name, its state and what can be done to it. |
| `Panel`, `DefGrid`, `PropertyList`, `PropertyRow` | A titled block with no border or shadow, and the label-and-value layouts inside it. |
| `StatStrip`, `Stat` | A row of headline numbers divided by hairlines, in place of a row of cards. |
| `SettingsSection`, `SettingRow`, `SettingsFooter` | A settings page: one column of sections, each row a setting and its control, and a footer for the buttons. |
| `Field`, `FieldGrid`, `CheckField`, `FormSection`, `NativeSelect`, `TextArea` | The fields of a dialog or form: label over control, small print under it, tied together for screen readers. |
| `Wizard` | A multi-step dialog: the steps down the left, the current step beside them, the buttons along the foot. Below the `sm` width it folds into a step picker. |

### Server state and client state

Anything that lives in the database or comes from Proxmox is **server state**, held by TanStack Query. UI-only state is **client state**, held in Zustand stores. If losing a value on a reload would matter to the user's data, it is server state; if it would only reset a panel, it is client state. Data the pages read from the API never goes into a store; the exceptions are what every page needs, the session's user and permissions, branding and saved preferences.

Query keys are arrays whose first element names the resource, followed by the filters that change the result. A mutation invalidates by key prefix, and the WebSocket hook invalidates the same keys, so a change made by the user and one made by the backend take the same path. The shared `QueryClient` (`lib/query-client.ts`) sets a 5-minute `staleTime`, a 10-minute `gcTime`, no refetch on window focus, and one retry, except that client errors other than 408 and 429 are not retried. A live chart's stored-history query refetches every minute (every 30 seconds for a pressure chart) and refetches as soon as its tab is shown again, since its interval does not run in a hidden tab.

`frontend/src/stores/` holds one store per concern:

| Store | Holds |
|---|---|
| `auth-store.ts` | The signed-in user, their permissions (all, and install-wide), and the sign-in, two-factor-pending and sign-out state. |
| `metric-store.ts` | Live metric snapshots from the WebSocket, keyed by cluster, node and guest. |
| `websocket-store.ts` | The socket, its subscriptions, and the `subscribe()`/`unsubscribe()` actions. |
| `console-store.ts` | Open console sessions, the active console tab, and the floating window's mode, position and size. |
| `task-log-store.ts` | Whether the Activity panel is open, and its height. |
| `branding-store.ts`, `theme-store.ts`, `preferences-store.ts` | Branding; light, dark or system mode; the user's preferences (byte unit, date format, refresh interval, accent colour, language, where a console opens). |
| `sidebar-store.ts` | The inventory tree: shown or hidden, its width, its grouping (**Hosts**, **Folders** or **Storage**), the expanded nodes, and whether Favorites is folded. |
| `vm-context-menu-store.ts`, `create-resource-store.ts`, `history-drawer-store.ts` | The open right-click menu, the open create dialog and its cluster, the object whose History drawer is open. |
| `health-dismiss-store.ts`, `health-mute-store.ts` | Health issues the user dismissed, and issue types they muted. |
| `changelog-store.ts` | The last release the user saw the notes for. |
| `pbs-key-store.ts` | A PBS client encryption key Proxmox generated, held until the user saves it. |

Stores that remember something across a reload write their own `localStorage` keys, each access wrapped so a blocked or full store never stops the app; the metric store keeps only its refresh interval in `localStorage`. `stores/session-reset.ts` clears the query cache and every store that holds what the signed-in user read, on every path that ends a session locally. Signing out does not reload the page, so without it the next person to sign in would see the previous user's data: a new store that holds such data must be added there.

### The request layer

`lib/api-client.ts` is the only code that sends requests. The access token is held in memory there, never in `localStorage`; the refresh token is an HttpOnly cookie sent to `/api/v1/auth/refresh`. `localStorage` holds only cached user metadata, which seeds the first render.

Every API path is built with the `apiPath` tagged template (`lib/api-path.ts`). It encodes each value as one path segment and refuses an empty value, `.` and `..`, because a browser resolves dot segments before the request leaves. `apiClient` accepts only the type `apiPath` returns, so a plain template string does not type-check. `apiClient.list` unwraps the `{items, total}` envelope every collection returns and throws on anything else; `apiClient.page` also returns `total`.

The refresh contract:

- **A `401`** on a request, `Session has ended` included, leads to one refresh and one replay.
- **A refused refresh** (`401` or `403`) ends the session: the token and the stores are cleared, and the user goes to `/login`, which remembers the page they were on.
- **A `409 refresh_superseded`** means another tab won the race for the cookie; it is asked again once, after a fraction of a second. Tabs on HTTPS take turns through a Web Lock, so they rarely race.
- **Anything else** (`429`, a `5xx`, no network) keeps the session, fails that request and backs off before the next refresh: 5 seconds plus up to 1, or the server's `Retry-After` when longer, at most 60 seconds.

Work that outlives a component, such as a loop of requests, takes `sessionScope()` from `lib/api-client.ts` before it starts. It returns a function that reports `true` once the session has ended or changed hands, so the work stops instead of carrying on as whoever signs in next. A request made under an earlier session fails with `StaleSessionError` and never touches the current one.

### Routing and the app shell

`App.tsx` builds a `createBrowserRouter` tree. `/login`, `/register` and `/oidc-callback` are public. Everything else is inside `ProtectedRoute`, which sends a visitor with no session to `/login` and is keyed by the signed-in user, so everything below it remounts when a session changes hands; every tab follows a sign-out or change of user made in another. `/console/session`, a console in a browser tab of its own, is signed in but outside the shell. Every other page renders inside `AppShell`, and a page that needs a permission is wrapped in `RequirePermission`, which shows **Access denied** and names the permission it lacks.

A page load starts with the sign-in pages alone; the shell, the portal and every page are fetched when they are first drawn. Most are `lazy()` imports, which `LazyPage` wraps in a `Suspense` with `PageLoader`. The shell and the dashboard, most of the code there is, are `onDemand()` components instead (`components/on-demand.tsx`), as React keeps a `Suspense` fallback up for 300 ms at least. A browser that has shown them (`lib/staff-app.ts`) asks for them ahead, while the session is resumed or once the sign-in form is there, so staff wait for them once; a customer's browser never loads them.

`loads` in `vite.config.ts` groups what the start, the portal and the staff app each open with into a few chunks, beside the large libraries (React, TanStack, Radix, Recharts, React Flow, xterm, noVNC, i18next) in chunks of their own. It also limits each, and a build over a limit fails: most likely something the sign-in pages or the portal import has begun to import a part of the staff app. A page's own chunks load when it is opened.

`components/layout/AppShell.tsx` is the chrome around every signed-in page:

- **The navigation rail** (`NavRail.tsx`), its destinations declared once in `NAV_SECTIONS` (`nav-items.ts`) in three groups, each entry with the permission it needs. An entry the user lacks is dropped, and so is a group left empty. On a phone the same list is the navigation drawer (`MobileNav.tsx`).
- **The inventory tree** (`TreePanel.tsx`, `TreeView.tsx`): clusters, nodes and guests under the **Hosts**, **Folders** and **Storage** groupings, with a filter and Favorites.
- **The top bar**: the title and version, the search box (the command palette, Ctrl+K), the health pill, the create menu, the theme toggle and the user menu.
- **The Activity panel** (`TaskLogPanel`) along the bottom.
- **The dialogs that outlive a page**: task progress, the History drawer, the guest context-menu dialogs, the create dialogs and the pending PBS key guard.
- **`useLiveUpdates(clusterIds)`**, which opens the WebSocket and runs `useEventInvalidation`: the one place the SPA subscribes to the event rooms (`system:events` and `cluster:<id>:events` for every cluster the user can see, plus the audit rooms when the user holds `view:audit`).

The page itself renders through an `<Outlet />` inside an error boundary keyed by the pathname, so a move to another page, or another ID of the same page, starts that page's state afresh. What a boundary catches, and an error nothing catches, is sent to `POST /api/v1/support/ui-crashes` and logged there (`lib/crash-report.ts`): once for each distinct error, five for each page load. Because the shell stays mounted for the whole session, every page shares one WebSocket.

A page that draws live metrics calls `useClusterMetrics(clusterId)` (`hooks/useMetrics.ts`), which subscribes to `cluster:<id>:metrics` for the page's lifetime; `useDashboardMetrics(clusterIds)` does the same for several clusters. Subscribing is opt-in: reading the metric store does not subscribe, so a page without a chart does not pay for the stream.

## Integrations

### Proxmox VE client

`internal/proxmox` is the only code that speaks the Proxmox API. Handlers, the collector, the scheduler, DRS, rolling updates and the CVE scanner all call typed methods on a `*proxmox.Client`, grouped into `client_<domain>.go` files.

**The client cache.** A client is built from the cluster row: its API URL, token ID, the token secret decrypted with `internal/crypto`, and its TLS fingerprint. `ClientConfig` keeps the secret out of every formatting, logging and JSON path. Most callers take a client from the one `proxmox.ClientCache` (built in `internal/app`), which reuses connections instead of paying a TLS handshake per call:

- Updating or deleting a cluster or PBS server publishes on `nexara:cache:invalidate`, and every replica drops the entry.
- An entry is rebuilt after 10 minutes, or earlier when it was built while an endpoint was held unreachable and that hold lapses. A cluster or PBS server change reaches it only through the invalidation above or that expiry: the credential signature stored on an entry is not compared on `Get`.
- Concurrent misses for one cluster build one client.
- A cached client's `http.Client` has a 5-minute timeout as a floor; the per-call context deadline is the real bound.

**Which member gets the call.** A cluster's `api_url` names one member. Nexara swaps it for another only when it addresses a known member's `pveproxy` directly (port 8006); a virtual IP, a DNS name or a URL behind a reverse proxy is always used as entered. `SelectClusterEndpoint` picks another online member, pinned to that member's own recorded certificate, when the `api_url` node is offline or serves a rotated certificate. A cached client gives a connection 10 seconds to open; when a dial fails, the cache drops that client, holds the host as unreachable for a minute, and builds the next client through `SelectClusterEndpoint` with that host counted offline. This is the one place that decides which member receives the API token; do not add a second. Code that sends a stored secret through the cluster row it has just checked (`clusterRowClient`) builds its own client and stays off the cache, so it does not fail over.

**Authentication.** The client sends an API token: `Authorization: PVEAPIToken=user@realm!tokenname=secret` for Proxmox VE (an `=` before the secret) and `PBSAPIToken=user@realm!tokenname:secret` for PBS (a `:`). The one exception is `BootstrapClient` (`bootstrap.go`), which signs in to a host with a username and password to mint the API token while a cluster is added, because Proxmox does not let a token create a token. It lives inside one request and is the only client that holds a password.

**TLS pinning.** Proxmox nodes usually present self-signed certificates; trusting the system CA pool would trust nothing, and skipping verification would trust everything. With a fingerprint set, the client (`transport.go`) skips Go's default verification, disables session tickets so a resumed session cannot bypass the check, and verifies the SHA-256 of the leaf certificate against the fingerprint, refusing the connection on a mismatch. The fingerprint is compared without colons and in lower case. `POST /api/v1/clusters/fetch-fingerprint` lets a user fetch and confirm a new host's fingerprint before saving it. With no fingerprint, the certificate must verify against the system's CAs and the ones imported under Admin > Trusted CAs (`castore.Roots`); a cached client built before that set changed is rebuilt on its next use.

**Outbound safety.** Every connection the package opens, the console WebSocket dial included, goes through one dialer with the SSRF guard (`netguard.DialControlSSRFGuard`), which refuses cloud-metadata, multicast, broadcast, Class E (240.0.0.0/4) and unspecified addresses even when DNS resolves to one. The client follows no redirects, keeps no cookie jar and reads at most 50 MB of a response. `transport.go`'s builder is the only place the package makes an HTTP client, and a guard test keeps it that way.

**Tasks.** A method that starts a Proxmox task returns its UPID, which the handler records with `handlers.TrackTask`. A task is asked about on the node its UPID names, because that node holds its status and log: `proxmox.TaskNode(upid)` reads it out, and the task calls (`GetTaskStatus`, `GetTaskLog`, `StopNodeTask`, `FindNodeTask`) refuse any other node with `ErrInvalidInput`, which the API answers `400`. Code that takes the node from a UPID first checks that it belongs to the cluster, and never falls back to the row's node: the task routes with `RequireNodesInCluster` (`VMHandler.taskUPID`), the collector's task reconciler and the engines with `nodemember.Require`. This matters for an upload, which Proxmox runs on the node that received the request.

**Ceph reads** go through `cephRead` and `readCephStatus` (`internal/api/handlers/ceph_read.go`). Status comes from `/cluster/ceph/status`, from another member when the API node runs no Ceph; a walk that finds no member running Ceph is remembered for 10 minutes. A read moves on only when something could not be answered: on a member that runs no Ceph ("binary not installed") or a `595` or `596` it asks the next node, and after a failed connection it takes the client from the cache again and repeats the read once. Each read attempt is bounded at 30 seconds. A write to Ceph is sent once and never retried, except that a member without Ceph, which Proxmox refuses before doing anything, makes it ask the next node.

**Errors.** `internal/proxmox/errors.go` defines the sentinels:

| Sentinel | Meaning |
|---|---|
| `ErrNotFound` | Proxmox returned 404. |
| `ErrForbidden` | Proxmox returned 401 or 403, usually a privilege the token lacks. |
| `ErrConnectionFailed` | TCP or TLS failed; the node is unreachable. |
| `ErrInvalidResponse` | The response could not be parsed. |
| `ErrInvalidInput` | The caller passed an argument the client refused to send; nothing reached the network. |
| `ErrRequestTooLarge` | The request body is larger than Proxmox accepts, so it was not sent. |
| `ErrRequestNotSent` | The request never left this process (the dial or TLS handshake failed before it was written), so Proxmox cannot have acted on it. It travels beside the underlying error, usually `ErrConnectionFailed`, and is set only by a call that must tell "never sent" from "sent, answer lost" (starting a vzdump backup job run). |
| `ErrGuestAgentUnavailable` | The QEMU guest agent does not answer. |

Any other error status is an `*APIError` with the status and Proxmox's message. Callers wrap errors with context (`fmt.Errorf("clone VM %d on %s: %w", vmid, node, err)`) so `errors.Is` still finds the sentinel.

**Privileges.** What succeeds depends on the token's privileges. Read-only monitoring works with `PVEAuditor`; writes need more, and some calls that look like reads need privileges `PVEAdmin` lacks (`Sys.Modify` on `/` among them). The admin guide's [API Token Requirements](admin-guide.md#api-token-requirements) has the details.

### Proxmox Backup Server

PBS is reached through the same package, with the same token authentication, pinning and guarded dialer, but through its own `*proxmox.PBSClient` and its own typed methods. Both clients embed the same `apiClient` (`internal/proxmox/api_client.go`), which owns the transport, the pinning, the response cap and the auth header; each adds its own methods, so no method has to branch on which product it talks to. `ClientCache.GetPBS` caches PBS clients as `Get` caches Proxmox VE ones.

PBS servers are objects of their own (`pbs_servers`), attached to one cluster or standalone, with the synced inventory in `pbs_snapshots`, `pbs_sync_jobs` and `pbs_verify_jobs` and capacity over time in `pbs_datastore_metrics`. Permissions follow the attachment: `view:backup` (`view:pbs` for the server's own record) on the server's cluster, or install-wide for a standalone server. Removing a cluster detaches its PBS servers; their rows stay.

Each PBS pass reads the datastores' status (written to `pbs_datastore_metrics`), the sync and verify jobs, and each datastore's snapshots, and upserts them. A row is deleted only when a successful listing lacked it and it has gone unseen for 5 minutes, and a namespace whose snapshots could not be listed (or whose datastore's namespaces could not be listed) keeps its rows for a day past the last listing that refreshed them. The pass ends by publishing `pbs_change`; a pass that reads nothing at all logs a warning to check the token's privileges in PBS. Changes to a server's sync and verify jobs are recorded in its History from the same listings.

A restore goes through the cluster, not the PBS server (`POST /api/v1/clusters/:cluster_id/restore`): the target is a Proxmox node, so the handler calls the Proxmox VE API, which reads the archive through the Proxmox storage that points at the PBS datastore. That storage must exist in Proxmox first. `internal/pbstie` decides which storage reads a given PBS server.

### CVE data sources

The scanner (`internal/scanner/`) keeps no vulnerability database of its own. It combines the list of pending updates Proxmox reports for each node with three outside feeds (the Debian tracker, CISA KEV and FIRST EPSS), each fetched and cached in `internal/scanner/` through a shared HTTP client with the SSRF dial guard, and with the package changelogs it reads from each node through the Proxmox API.

- **Debian Security Tracker** (`debian_tracker.go`): one JSON document listing every package and the CVEs that affect each version. The parsed document is held in memory, and its compressed body is stored in `external_feed_cache`, both for 24 hours, so a restart or a second replica reads the stored copy instead of fetching again. It is fetched only when a scan runs, and capped at 512 MB (it was 105 MB in 2026-12). When a fetch fails, the in-memory copy is reused if it is at most 48 hours old; otherwise the scan records the node's security updates as `SEC-<package>` findings of medium severity, with a message on the node. A node with nothing pending needs no copy. The posture's `incomplete_nodes` counts the nodes with a message, as the Patch status report does. A Debian package is looked up under its source package (`libssl3` under `openssl`), from the tracker's per-release binary list or else the package's changelog; a package Proxmox builds is looked up under its own name, and Debian's kernel source is skipped. The node's Debian release is derived from its Proxmox VE version, and a CVE that does not apply to that release, that Debian marks not affected or fixed with no version, or that the installed version already fixes, is dropped.
- **CISA KEV** (`kev.go`): the known-exploited catalog, mirrored whole into `kev_cache` and refreshed hourly by `RunKEVRefresh`. Capped at 50 MB; a feed that parses but fails a plausibility check (a count mismatch, a missing version, a release date in the future) is rejected, and a failed refresh leaves the previous copy in use.
- **FIRST EPSS** (`epss.go`): each CVE's probability of exploitation in the next 30 days, queried in batches of 100 to keep URLs short, cached per CVE in `epss_cache` for 24 hours, and fetched during a scan only for CVEs without a fresh score. A failed lookup leaves a finding unscored and does not stop the scan.
- **Package changelogs** (`changelog.go`): the tracker does not index every package under the name Proxmox ships it by (the kernel packages are the main case), so the scanner also reads each upgradable package's changelog through `GET /nodes/{node}/apt/changelog` and collects the CVE IDs in the entries newer than the installed version and no newer than the candidate. A CVE found only there is added with severity `unknown` until EPSS and KEV fill in the picture: the changelog adds findings, never removes them. The same changelog gives the package's source package and shows whether the upgrade is an upload to Debian's security archive, which is how a security update is recognised. A changelog that cannot be read is skipped and named in the node's results; it is fetched once per scan and shared across the cluster's nodes.

For each node of the cluster: the pending updates and their changelogs; the tracker's CVEs for each package, filtered to the node's release and installed version (a security update with no tracker entry becomes an `UNKNOWN-<package>` finding of medium severity); the changelog's extra CVEs; EPSS and KEV for every CVE found; then risk and SSVC scoring (`risk.go`, `ssvc.go`), which orders the findings on the security dashboard. A scan starts on each cluster's schedule, from an operator, or after a rolling update finishes. Because each source is cached and fails on its own, the scanner stays useful when one is unreachable. How severity, risk and SSVC are decided, from an operator's side, is in the admin guide's [CVE Scanning](admin-guide.md#cve-scanning).

## Secrets at rest

Secrets are stored encrypted with AES-256-GCM under `ENCRYPTION_KEY`, through `internal/crypto/encrypt.go`:

- `Encrypt(plaintext, hexKey)` and `Decrypt(encoded, hexKey)`. The key is 64 hex characters (32 bytes); anything else returns `ErrInvalidKey`.
- The output is base64 of `nonce || ciphertext`, with a random nonce per call, so encrypting the same value twice gives different ciphertext.
- A wrong key or damaged ciphertext returns `ErrDecryptionFailed`.

`internal/crypto/tag.go` adds `Tag(hexKey, purpose, msg)`: an HMAC-SHA256 under a subkey derived from the encryption key with HKDF and bound to a purpose string, for authenticating a value (a token that pins a form to the read it came from, for example). The raw key is used in exactly two places, as the AES-GCM key and as the HKDF input; anything else that needs a key derives one through `Tag` with a purpose of its own. Compare tags with `hmac.Equal`.

When `ENCRYPTION_KEY` is unset, the binary generates a key on first start and stores it with `JWT_SECRET` in `$DATA_DIR/.secrets.json`; an environment variable (or its `_FILE`) always wins over the stored value, except that the shipped placeholder values (`change-this-to-a-secure-random-string` for `JWT_SECRET`, `change-this-to-a-32-byte-hex-key` for `ENCRYPTION_KEY`) count as unset. A malformed key stops the binary from starting.

What is encrypted:

| Secret | Column |
|---|---|
| Proxmox VE API token secrets | `clusters.token_secret_encrypted` |
| PBS API token secrets | `pbs_servers.token_secret_encrypted` |
| Notification channel configurations (webhook URLs, bot tokens, SMTP credentials) | `notification_channels.config_encrypted` |
| Per-cluster SSH credentials | `cluster_ssh_credentials.encrypted_password`, `encrypted_private_key` |
| OIDC client secrets | `oidc_configs.client_secret_encrypted` |
| LDAP bind passwords | `ldap_configs.bind_password_encrypted` |
| TOTP secrets | `users.totp_secret` |
| Veeam server passwords | `veeam_servers.password_encrypted` |
| NUT server passwords | `nut_servers.password_encrypted` |

There is no rotation tool. Changing the key means decrypting every encrypted column with the old key and re-encrypting it with the new one; until then, keep the key stable, and keep a copy apart from the database backups, because a dump without its key cannot bring the credentials back. The recipe for a new encrypted column is in [Contributing](contributing.md#storing-a-secret).
