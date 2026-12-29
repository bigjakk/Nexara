# Contributing to Nexara

Thank you for your interest in contributing to Nexara! This guide covers the development environment setup, coding conventions, and contribution process.

## Development Environment

### Prerequisites

- **Go** 1.27+ — [install](https://go.dev/doc/install)
- **Node.js** 26 — [install](https://nodejs.org/) (CI builds on 26; the hard floor is `^22.22.2 || ^24.15.0 || >=26.0.0`, set by jsdom 31)
- **PostgreSQL** 16 with TimescaleDB — or use Docker
- **Redis** 8 — or use Docker
- **sqlc** — `go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest`
- **golang-migrate** — `go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest`
- **golangci-lint** v2 — `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0` (the `/v2` path matters: `.golangci.yml` is a v2-schema config and a v1 binary rejects it; CI pins v2.16.0)
- **govulncheck** (only for `make audit`) — `go install golang.org/x/vuln/cmd/govulncheck@latest`

### Quick Start

```bash
# Clone the repo
git clone https://github.com/bigjakk/Nexara.git
cd Nexara

# Start dependencies (DB + Redis).
# docker-compose.yml deliberately publishes no host ports for them (only the app
# maps 80:8080), so add a local override — docker-compose.override.yml is gitignored:
cat > docker-compose.override.yml <<'YAML'
services:
  nexara-db:
    ports: ["5432:5432"]
  nexara-redis:
    ports: ["6379:6379"]
YAML
docker compose up -d nexara-db nexara-redis

# Apply migrations. Optional — the binary applies pending migrations from its
# embedded copy on startup — but useful for stepping through them. Pass the URL
# explicitly: the Makefile default is nexara:nexara, compose defaults to nexara:changeme.
make migrate-up DATABASE_URL="postgres://nexara:changeme@localhost:5432/nexara?sslmode=disable"

# Build the unified binary
make build

# Generate the dev encryption key ONCE and reuse it. It decrypts the Proxmox
# token secrets stored in the database, so a fresh `openssl rand -hex 32` on
# every start leaves every cluster you already added undecryptable. Must be
# exactly 64 hex characters; JWT_SECRET must be at least 16.
export NEXARA_DEV_KEY=$(openssl rand -hex 32)   # save this somewhere

# Start the server
DATABASE_URL="postgres://nexara:changeme@localhost:5432/nexara?sslmode=disable" \
REDIS_URL="redis://localhost:6379/0" \
JWT_SECRET="dev-secret-change-me-1234567890" \
ENCRYPTION_KEY="$NEXARA_DEV_KEY" \
./bin/nexara

# (Alternative: leave JWT_SECRET and ENCRYPTION_KEY unset and point DATA_DIR at
# a writable directory — the binary then generates both once and persists them
# to $DATA_DIR/.secrets.json. Env vars always win over the stored values.)

# In another terminal — start the frontend
cd frontend
npm install
npm run dev
```

The frontend dev server runs at `http://localhost:3000` with hot reload and proxies the API and WebSockets to `localhost:8080` (configured in `frontend/vite.config.ts`).

To run the whole stack from source instead, build the image locally. `docker-compose.dev.yml` also puts Caddy in front with a self-signed certificate, so features that need a secure context work at `https://localhost`. Behind a proxy of your own, name that proxy in `CADDY_TRUSTED_PROXIES` (space-separated) and in `TRUSTED_PROXIES` in `.env`, or every client has the proxy's address:

```bash
docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d --build
```

## Project Structure

How these pieces fit together, and what each package under `internal/` owns, is in [Architecture](architecture.md).

```
nexara/
├── cmd/
│   └── nexara/             # Unified entry point (API + WS + collector + scheduler + embedded frontend)
├── internal/               # Private Go packages, one per domain: see the package map in docs/architecture.md
├── pkg/
│   └── redisutil/          # Shared Redis connection helpers
├── frontend/               # React SPA
│   └── src/
│       ├── components/     # Shared UI components
│       ├── features/       # Feature modules (pages, components, api, types, lib)
│       ├── hooks/          # Shared hooks
│       ├── lib/            # Utilities
│       ├── locales/        # i18n namespace JSON (en/) — translators start at locales/CONTRIBUTING.md
│       ├── stores/         # Zustand stores
│       ├── test/           # Vitest setup + render helpers
│       └── types/          # Shared TypeScript types
├── queries/                # sqlc SQL queries
├── migrations/             # Database migrations
├── docker/                 # Dockerfile, test stack and dev Caddy config
├── scripts/                # Install, env setup and release-note scripts
├── tests/load/             # k6 load tests for the API and WebSockets
└── docs/                   # Documentation
```

## Code Conventions

### Go

- **Error handling:** wrap errors with context: `fmt.Errorf("doing X: %w", err)`
- **Answering a 500:** a handler that fails on Nexara's side returns `InternalError(err, "Failed to …")`, not `fiber.NewError(500, …)`. The caller is told the message alone, and `err` goes to the server log as `cause`, on the one `a request failed` line `errorHandler` writes for the request, so the handler does not log it too. What the message leaves out goes into the cause (`fmt.Errorf`) or after the message as `slog` keys and values. A request that failed elsewhere (a 502, 503 or 504, or Proxmox refusing Nexara's token) leaves the same line as a warning, except a read told that the cluster has no Ceph; give it the reason with `withCause(err, fiber.NewError(502, …))`, as `mapProxmoxError` and its siblings do, or log it there with what the request was about.
- **Naming:** unexported by default; only export what's needed by other packages
- **Tests:** table-driven tests. Redis-backed code fakes Redis with `miniredis` (`github.com/alicebob/miniredis/v2`); DB-backed tests in `internal/db/` run against a real *throwaway* Postgres named by `NEXARA_TEST_DB_URL` — see [Database-backed tests](#database-backed-tests). There is no `testcontainers-go` in this repo.
- **Imports:** standard library first, then third-party, then internal
- **Linting:** `golangci-lint` with config at `.golangci.yml`
- **Logging:** `log/slog`. Engines and services take a `*slog.Logger` in their constructors and narrow it with `logger.With("component", "…")`; request handlers log through `slog`'s default logger, which `cmd/nexara` sets at startup. Never log a secret, and keep `fmt.Println` to `cmd/`. A `recover()` logs what it caught as `"panic", r`: the logger adds the stack to that line.
- **Work a handler starts in the background** runs on a context detached from the request, recovers its own panics, and marks its row failed when it dies, so the row does not read as running forever. Periodic work belongs in the scheduler instead ([Adding a Periodic Job](#adding-a-periodic-job)).
- **Lint findings you will meet:** gosec G115 on an `int` to `int32` conversion at the sqlc boundary takes `safeconv.Int32`; errcheck wants every error handled or dropped explicitly with `_ =` and a comment (a `.Close()` call is exempt); bodyclose wants every `http.Response.Body` closed.

### No real identifiers

The repository is public. Never commit a name or address from a real environment, in code, tests, fixtures, screenshots or docs: no host, guest, node, cluster, storage, backup job or share names, IPs, MACs, domains, usernames or certificate fingerprints. Use the placeholders: domain `example.com`, nodes `pve-01`..`pve-03`, clusters `cluster01`/`cluster02`, guests `linuxNN`/`winNN`, roles `dc01`/`ca01`/`nas01`/`vbr01`, IPs `192.0.2.x`, MACs `02:00:00:00:00:xx`, storage pools `storeNN`, PBS datastores `datastoreNN`, fingerprints in synthetic hex (`AA:BB:CC:…`), shares `\\192.0.2.x\backups` and `/export/backups`, UPS devices `upsNN`, NUT servers `nut01`. Scrub a captured API response the moment it lands. Tests in `internal/netguard/` and `url_policy_test.go` keep their `192.168.x` literals on purpose: they prove RFC 1918 addresses are blocked, which TEST-NET-1 would not.

### TypeScript

- **Strict mode** — `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes` enabled
- **No `any` types** — use `unknown` and narrow with type guards
- **Components:** functional with hooks; no class components
- **State:** TanStack Query for server state, Zustand for client state
- **Styling:** Tailwind CSS v4 utility classes via Shadcn/ui components — CSS-first configuration (no `tailwind.config.js`; the theme lives in CSS)
- **Icons:** Lucide React exclusively
- **Linting:** ESLint strict-type-checked + Prettier (flat config at `frontend/eslint.config.js`)
- **Formatting:** Prettier with `frontend/.prettierrc` (semicolons, double quotes, two spaces, trailing commas, 80 columns). Run it on the files you changed only: older files were not all formatted this way, and a whole-directory run buries your change.

Some rules fail `npm test` or `npm run lint` when broken, so do not work around them:

- **API paths** are built with the `apiPath` tagged template (`lib/api-path.ts`), which encodes each value as one path segment and refuses an empty value, `.` and `..`. Only `lib/api-client.ts` sends requests: ESLint refuses `fetch`, `XMLHttpRequest` and the other request sinks anywhere else, tests excepted (`lib/api-path.guard.test.ts`, `request-sinks.lint.test.ts`).
- **A failed mutation is reported once.** Put `onError` on the mutation hook, or spread `errorsHandledLocally` and settle the save through `useSaveOutcome` (`hooks/useSaveOutcome.ts`). Never pass `onError` to a call of `mutate`: TanStack Query v5 keeps it on the observer, so the global handler in `lib/query-client.ts` toasts as well (`lib/query-client.guard.test.ts`).
- **Dates** are formatted only through `lib/format.ts` or the `DateTime` component, so the user's date preference applies everywhere (`lib/date-format.guard.test.ts`).

Two rules no test checks. UI text is sentence case: labels, buttons, titles and headings capitalise the first word and proper names only. Kept as they are on purpose: keyboard-layout names, the About dialog's credits, the API catalog's group names and the docs' headings, Proxmox's own names quoted in prose, key names, and the "Rolling Update" rule name in notifications, which a channel may filter on. And a list or status query takes its `refetchInterval` from `useRefreshInterval(<designed ms>)` (`lib/refresh-interval.ts`), which scales it by the user's refresh setting. A poll whose rate is part of how a feature works (a running task's progress, a live chart) keeps its own interval.

### Frontend Feature Modules

Each feature lives in `frontend/src/features/<name>/` with:

```
features/<name>/
├── pages/          # Route-level page components
├── components/     # Feature-specific UI components
├── api/            # TanStack Query hooks & API functions
├── types/          # TypeScript interfaces
├── lib/            # Pure logic (parsers, transforms) — the easiest thing to unit-test
└── hooks/          # Custom hooks (optional)
```

Tests live next to the code they cover — `components/Foo.test.tsx`, `lib/foo.test.ts` — not in a separate tree.

To add a feature:

1. **Types** in `types/`, mirroring what the API returns, field names included: existing features keep the backend's snake_case.
2. **API hooks** in `api/`, through `apiClient` with an `apiPath` path. `apiClient.list` unwraps the `{items, total}` envelope every collection returns; `apiClient.page` also gives `total`. Query keys are arrays, broadest first (`["clusters", clusterId, "pools"]`), because a mutation and a live event invalidate by key prefix.
3. **Permissions:** `usePermissions()` hides what the user may not do (`canView`, `canManage`, `hasGlobalPermission`, …). The server's declared permission is still the gate; hiding a button is a convenience.
4. **Text** goes through `useTranslation("<namespace>")`. A new namespace is a JSON file in `frontend/src/locales/en/`, imported and added to `resources` in `lib/i18n.ts`.
5. **Route:** a `lazy()` import in `App.tsx`, placed under the `AppShell` route and wrapped in `LazyPage` and, when the page needs a permission, `RequirePermission` (with `global` when its API accepts only an install-wide grant).
6. **Navigation:** an entry in `NAV_SECTIONS` (`components/layout/nav-items.ts`) with its label key, path, Lucide icon and `requiredPermission` (`global: true` for an install-wide grant). The rail and the phone's drawer read the same list. A page about one cluster, node or guest is reached from the inventory tree instead.
7. **Page:** built from the page kit in `components/page/` (`PageHeader`, `Panel`, `StatStrip`; `DetailHeader` for an object's own page) and the Shadcn primitives in `components/ui/`.
8. **Live updates:** when the backend publishes a new event kind, add it to `EventKind` in `types/ws.ts` and give it a case in `hooks/useEventInvalidation.ts` that names the query keys it refreshes ([Publishing a Live Event](#publishing-a-live-event)).

## Adding an API Endpoint

Routes are declared, not wired by hand. One `Endpoint` holds the path, the parameters and the permission; `/api/v1/api-docs` and the in-app catalog are rendered from those declarations, and there is no OpenAPI spec. `internal/api/registry_pools.go` is a small, complete example.

1. Write the handler in `internal/api/handlers/<resource>.go`. It receives its validated request as `*apischema.Params`. Read every input through that (`p.String`, `p.OptInt`, `p.Has`): going back to Fiber's context skips the validation and loses the difference between "not sent" and "sent empty".
2. Add an `Endpoint` to the domain's `register<X>Endpoints` in `internal/api/registry_<domain>.go`, which `buildRegistry` (top of `registry_vms.go`) calls. Not in `router.go`: that file holds a closed set of 17 legacy routes the registry cannot express, and `TestGuard_LegacyRouteSetOnlyShrinks` fails an 18th. Then update the route tallies, or `TestVMRoutesDeclareACheck` and `TestRegistryDomainCountsAreIndividuallyRight` fail: the domain's `<domain>RouteCount` constant, and for a new `register<X>Endpoints` an entry in `registryDomainRouteCounts` and a block in that test (`internal/api/registry_vms_test.go`). A route that is not a plain `clusterCheck`, `globalCheck` included, also needs its reason in `routesOutsideTheClusterCheckShape`. Wire the handler in two places: a field on `Server` (`internal/api/server.go`), built in the matching `register*` method from what `internal/app` provides, with the gated call in `buildRegistry`; and the stub server the guard tests build (`newRouteStubServer` in `internal/api/api_docs_drift_test.go`), or `requireAllHandlersStubbed` fails.
3. Declare every parameter, path, query and body alike, in `Parameters` with the `apischema` vocabulary. A node name declared with `apischema.StdOption("node-name")` is checked against the cluster's nodes before your handler runs. A node in the body of a `Deferred` route is the handler's to check: list it in `NodesCheckedByHandler` with the reason.
4. Declare the permission in `Permissions`, and don't call `require*Perm` in the handler. Use `Deferred`, with its reason, only when the permission really depends on the body or a lookup. A new `action:resource` pair needs a migration that seeds it, or the route answers 403 to everyone. A route that can start or stop a guest as a side effect (a restore that starts it, an import that boots it) also needs `execute` on the guest's kind, checked in the handler before any Proxmox call (`requireGuestPowerPerm` in `handlers/backup.go`). A route that changes the caller's own credentials or ends their sessions sets `InteractiveOnly` with its reason and joins `interactiveOnlyRoutes` in `registry_interactive_only_test.go`.
5. Return errors in the envelope `{"error": "...", "message": "...", "details": {}}` and collections through `handlers.RespondItems` or `RespondList`.
6. Audit through `handlers.AuditLog`; a literal NULL cluster needs an `auditClusterExempt` entry with its reason. A Proxmox call that returns a UPID is recorded with `handlers.TrackTask` instead: that one call writes the audit row and the task history row and publishes the event (`MoveDisk` in `handlers/vms.go` is the reference). A new `(string, error)` method on `proxmox.Client` must be classified in `upidMethods` or `nonUPIDStringMethods` (`handlers/tracktask_guard_test.go`).
7. Run `make api-reference` and commit `docs/api-reference.md`. Its route tables are generated from the declarations, so the route's row says what its `Description`, `Permissions` and `Parameters` say, and `TestAPIReference_RouteTablesAreGenerated` fails while a table is stale. A route in a new `Group` also needs a place in the file: the test names the two marker comments to put where its section belongs.

## Adding a Portal Permission

The self-service portal has its own permission vocabulary, apart from RBAC: it is stored per member as text and never seeded by a migration. How the gate uses it is in [Architecture](architecture.md#the-self-service-portal).

1. Add the constant to `internal/portal/permission.go` and to the `checkbox` slice, which fixes the order the pages show. If it only reads, add it to `IsRead`, so it stays available on a suspended or unavailable machine. If another permission needs it, add the pair to `implied`. `Normalize` and the stored-set reader then close every set over it; nothing else needs to know.
2. Gate the route with `Permissions{Portal: "<name>"}` in `internal/api/registry_portal*.go`. `validatePortal` refuses a name outside the vocabulary and a path outside `/api/v1/portal/machines/:machine_id`, and the person-editing routes name the list in their description, so update that text and run `make api-reference`.
3. Add it to `PERMISSION_GROUPS` and, when it implies another, to `IMPLIED` in `frontend/src/features/portal/lib/permissions.ts`, and give it a name under `perm.names` in `frontend/src/locales/en/portal.json`. Show or hide the control with the machine's own `permissions` list, never with a staff permission.
4. Update the tests that count the vocabulary (`TestNormalize` in `internal/portal/portal_test.go` pins its size) and add the route's wiring case beside its neighbours. `TestGuard_PortalDeclarationsNameAPortalPermission` and `TestGuard_PortalRoutesAreExactlyThePortalAndSelfServiceKinds` need no edit and fail if the gate is missing.
5. In the [admin guide](admin-guide.md#people-and-permissions), add it to the table of permissions. Write a portal permission there as "portal control.start", never `control:start`, so it is not read as an RBAC permission.

## Database Workflow

Nexara uses **sqlc** for type-safe SQL. Never write raw SQL in Go code.

### Adding a Query

1. Write SQL in `queries/<resource>.sql`:
   ```sql
   -- name: GetWidget :one
   SELECT * FROM widgets WHERE id = $1;

   -- name: ListWidgets :many
   SELECT * FROM widgets ORDER BY created_at DESC LIMIT $1 OFFSET $2;
   ```

2. Regenerate Go code:
   ```bash
   make generate
   ```

3. Use the generated functions in your handler:
   ```go
   widget, err := s.queries.GetWidget(ctx, id)
   ```

The annotation decides the generated signature: `:one` returns one row (`pgx.ErrNoRows` when there is none), `:many` a slice, `:exec` only an error, `:execrows` the number of rows affected and `:execresult` the command tag. Use numbered placeholders (`$1`), never `?`. `sqlc.yaml` maps `uuid` to `uuid.UUID`, `timestamptz` to `time.Time` and `jsonb` to `json.RawMessage`; a nullable column becomes a `pgtype` value (`handlers.ClusterUUID` builds the commonest). A column that holds a credential gets a `go_struct_tag: 'json:"-"'` override in `sqlc.yaml`, so a stray `c.JSON(row)` cannot serialize it. Name queries `Get…`, `List…`, `Insert…` or `Create…`, `Update…`, `Upsert…` (only for `INSERT … ON CONFLICT DO UPDATE`) and `Delete…`.

### Adding a Migration

1. Create migration files in `migrations/`:
   ```
   migrations/000138_add_widgets.up.sql   # next free number — check `ls migrations/ | tail`
   migrations/000138_add_widgets.down.sql
   ```

2. The up migration creates the schema; the down migration reverses it

3. Apply (same credential caveat as the Quick Start — the Makefile default is `nexara:nexara`, compose defaults to `nexara:changeme`):
   ```bash
   make migrate-up DATABASE_URL="postgres://nexara:changeme@localhost:5432/nexara?sslmode=disable"
   ```

4. Never modify existing migrations that have been released. Create a new migration instead.

5. Migrations are applied **automatically against existing user databases** on container startup — the binary reads its own `go:embed`ed copy of `migrations/` and runs the same chain the CLI does. The default expectation is therefore that a new migration upgrades an existing install **unattended**. Always safe: `CREATE TABLE IF NOT EXISTS`, `ADD COLUMN IF NOT EXISTS … NOT NULL DEFAULT X`, `CREATE INDEX IF NOT EXISTS`, lookup-table inserts with `ON CONFLICT DO NOTHING`. Renames, drops, `ALTER COLUMN … TYPE`, new `UNIQUE`/`NOT NULL` constraints and derived backfills need the migration to resolve the problem *itself* (dedupe before adding the constraint, backfill before setting `NOT NULL`) — `migrations/000075_settings_null_scope_unique.up.sql` is the worked example. A change is breaking **only if the operator must do something**; then the `.up.sql` opens with a `⚠️ BREAKING UPGRADE` header documenting the full procedure and the commit carries a `BREAKING:` prefix. When in doubt, make the change additive: write the new column or table alongside the old one, ship a release that dual-writes, and drop the old one later.

6. Each migration runs inside a single transaction (golang-migrate's default), so non-transactional statements such as `CREATE INDEX CONCURRENTLY` are not supported. A migration that back-fills or rewrites rows runs over an existing install's whole table at startup, and one cut off leaves the database dirty: run its statements with `EXPLAIN ANALYZE` on a table of about a million rows before shipping it.

7. If a startup migration fails, operators recover with `nexara migrate status|up|down|force`, which acts on the exact migration set baked into that binary.

## Recording an Action in the Audit Log

Every action that changes state, by a user or by Nexara itself, is recorded. A handler calls one of the helpers in `internal/api/handlers/common.go` once the change has committed:

- `AuditLog(c, queries, eventPub, clusterID, resourceType, resourceID, action, details)` for an action a request made. The user comes from the request, and a request authenticated with an API key also gets the key's id in `details` as `api_key_id`. It returns nothing: the action has already happened, so a failed insert is logged.
- `TrackTask(...)` instead when the action returned a Proxmox UPID: one call writes the audit row and the `task_history` row and publishes `task_created`.
- `AuditLogAs(...)` where the request has no signed-in user yet (a sign-in, a refused refresh), with the actor passed in.

Call them directly: a per-handler `auditLog` wrapper fails `handlers/tracktask_guard_test.go`.

| Argument | Notes |
|---|---|
| `clusterID` | `ClusterUUID(id)` for anything that belongs to a cluster. `pgtype.UUID{}` only for a genuinely install-wide action (users, roles, settings): a NULL cluster is visible only to holders of an install-wide `view:audit`, and `handlers/audit_cluster_guard_test.go` lists each call site allowed one, with its reason. |
| `resourceType`, `resourceID` | A singular noun (`vm`, `alert_rule`, `cluster_options`) and the key the object is known by in its cluster. An object's History reads its rows by cluster, type and key, so one object files under one key whichever route changed it; `internal/auditkey` spells the keys of the cluster page's objects. |
| `action` | Past tense or verb-like, as the neighbouring handlers write them (`created`, `updated`, `deleted`, `snapshot_create`). |
| `details` | A small JSON object holding what a reviewer needs: before and after values, and `vmid` and `resource_name` for a guest (the feed and syslog read those two). Never a whole request body and never a secret: every Viewer can read details, and they are forwarded to syslog. `AuditLog` redacts what it recognises, as a backstop. |

Background code (the scheduler, the collector, DRS, rolling updates, migrations, the LDAP sync) calls `audit.Write` with the system user (`auth.SystemUserID`) and the process-wide publisher (`app.EventPub`), so its rows reach the live feed and syslog like a handler's. Only `internal/audit` inserts audit rows (`internal/audit/guard_test.go`). Test the row your handler writes (cluster, type, key, action) with the package's existing fake queries. How the path works: [Architecture](architecture.md#one-path-for-audit-rows).

## Adding a Periodic Job

Periodic backend work runs in the scheduler, never in a goroutine a handler starts.

1. Add a `Run<Thing>(ctx)` method on `*Scheduler` (`internal/scheduler/scheduler.go`). Recover panics inside it, as every `Run*` does, and check `ctx.Err()` between expensive steps, so a shutdown or a lost leadership stops it cleanly.
2. Add a row to the `engines` table in `runScheduler` (`cmd/nexara/main.go`): a `name`, an `every` interval and `run: sched.Run<Thing>`. Set `note` when the interval alone would mislead in the startup log, and `perCluster` only when the method handles each cluster in a goroutine of its own and leaves alone a cluster whose last pass is still running. An engine the job needs is built in `internal/app` and passed in `scheduler.Deps`.
3. Keep state between ticks in a field of `Scheduler`, not in a package variable.
4. Audit what the job changes with `audit.Write`, and publish a live event when it changes something a page shows ([Publishing a Live Event](#publishing-a-live-event)).
5. Test one tick against a controlled fixture.

## Publishing a Live Event

A page stays current because the backend announces a change and the browser refetches. An event is a hint to refetch, never the data.

1. Add a `Kind…` constant in `internal/events/publisher.go`, in lower snake case.
2. Publish it once the change is durable, after the transaction commits: `eventPub.ClusterEvent(ctx, clusterID, kind, resourceType, resourceID, action)` for an object of a cluster, `eventPub.SystemEvent(ctx, kind, action)` for anything else. A nil publisher does nothing, so a test needs no Redis. Do not publish `audit_entry` yourself: `AuditLog` and `audit.Write` do.
3. Add the kind to the `EventKind` union in `frontend/src/types/ws.ts` and give it a case in `frontend/src/hooks/useEventInvalidation.ts` that names the query keys it refreshes.
4. Keep personal data and request bodies out: the envelope is a kind, ids and an action. The rooms, who may join them and the envelope are in [Architecture](architecture.md#real-time-updates).

## Adding a Notification Channel Type

A channel type is a dispatcher in `internal/notifications/`.

1. Implement `Dispatcher` (`dispatcher.go`): `Type()` returns the `channel_type` stored in the database, and `Send(ctx, config, payload)` receives the channel's decrypted configuration and the `AlertPayload`.
2. Send through the SSRF-safe pieces in `safenet.go`: validate the URL with `validateExternalURL(ctx, url)` and send with `targetHTTPClient(ctx, timeout)`, passing on the `ctx` you were given, which carries the channel's private-address confirmation. `postJSON` (`slack.go`) does both for a JSON webhook. Wrap a request error with `targetErr`, which leaves out the URL: a webhook URL can carry a secret, and error text reaches the dead-letter queue and the logs. Never build your own HTTP client. A type whose settings hold a URL or host the owner chooses also needs a case in `channelTargetHost` (`safenet.go`): that is how a private address is caught, and confirmed by the operator, when the channel is saved.
3. Register it in `BuildRegistry` (`dispatcher.go`), the one registration point.
4. Allow the type in three places: a migration that widens the `channel_type` CHECK constraint on `notification_channels` (`000023_notification_channels_expand` is the model), `NotificationChannelTypes` in `internal/api/handlers/alerts.go`, and the `channel_type` descriptions in `internal/api/registry_alerts.go`.
5. Frontend: the `ChannelType` union (`frontend/src/types/api.ts`), the form fields and the `buildConfig` case in `features/alerts/components/ChannelForm.tsx`, the label in `ChannelsTable.tsx`, and their strings in `locales/en/alerts.json`.
6. Test the body and config logic with a table-driven test (`pagerduty_test.go`). The SSRF guard refuses loopback, so `Send` cannot be pointed at an `httptest.Server`; `safenet_test.go` shows how to drive it. Then **Test** on a channel of the new type sends a sample alert end to end.

## Storing a Secret

A new credential is stored encrypted with `crypto.Encrypt` and read with `crypto.Decrypt` (`internal/crypto`), using the encryption key passed into your constructor.

- Name the column `<thing>_encrypted`; the ciphertext is base64 text.
- Tag it in `sqlc.yaml` (`go_struct_tag: 'json:"-"'`), so a stray `c.JSON(row)` cannot serialize it.
- Never return it in an API response, an audit row or a log line. An API says only whether it is set.
- Decrypt it where it is used, and keep the plaintext off long-lived structs.
- A value to be authenticated rather than hidden, such as a token that ties a form to the read it came from, takes `crypto.Tag` with a purpose of its own. Nothing new uses the raw key.
- An update that keeps a stored secret while the caller changes the address it is sent to checks `credentialRedirected` first (`handlers/credential_redirect_guard_test.go`).

Which secrets are encrypted today, and why there is no key rotation: [Architecture](architecture.md#secrets-at-rest).

## Testing

### Keeping tests proportionate

Tests are a cost as well as a guard, so these are the rules a review holds a change to:

- **A bug fix ships one regression test** that fails without the fix, plus a case per genuinely distinct edge condition. More than about 3 test lines per production line needs a reason.
- **Test logic once, where it lives.** Pure logic gets a table-driven unit test. Each consumer (dialog, card, handler) gets one wiring test showing it uses that logic, not a re-run of the matrix through the UI or the router.
- **Tables over near-duplicates.** Go table tests, `it.each`/`describe.each`. Mirrored features (USB/PCI, create/edit/delete of one kind) share one parameterised suite.
- **Reuse the scaffolding.** Frontend: `src/test/` (`renderWithProviders`, the mock factories in `mocks.ts`, `fake-server`). Go: the package's existing fakes and harnesses. Extend the shared one rather than writing a second fake of the same thing.
- **No fixed sleeps and no tight wall-clock ceilings.** Express ordering with channels, hooks or a fake clock.
- **Pay for expensive primitives once:** bcrypt, source parsing and registry builds run once per test binary, or at their cheapest setting (`auth.SetBcryptCostForTesting`).
- **Parallel by default.** New hermetic Go tests call `t.Parallel()`. A test that changes process-wide state does not, and its comment says why.
- **Prove a new guard bites** by breaking what it protects, in review, and say so in the PR. Commit at most one anti-vacuity test per guard family.

### Go Tests

```bash
# While iterating: no race, no coverage, -short, test cache on
make test-quick

# Run tests for a specific package
go test ./internal/drs/...

# Run a specific test
go test -run TestEvaluate ./internal/drs/...

# The gate, once, before you commit: race detector and coverage
make test
```

#### Database-backed tests

The migration round-trip and query-scoping tests in `internal/db/` **skip themselves** unless `NEXARA_TEST_DB_URL` is set. The package still reports `ok`, so a broken migration chain looks green locally:

```
--- SKIP: TestMigrationChain_FullUpDownUp (0.00s)
    migration_helpers_test.go:35: NEXARA_TEST_DB_URL not set; skipping migration test
```

These tests migrate the schema all the way up and back down, destroying every row, so the URL **must** name a throwaway database — the helper hard-fails (not skips) on anything else. A name counts as disposable when some `_`/`-` separated segment is or ends in `test` (`nexara_chaintest`, `nexara_test`):

```bash
docker compose exec nexara-db createdb -U nexara nexara_chaintest

NEXARA_TEST_DB_URL="postgres://nexara:changeme@localhost:5432/nexara_chaintest?sslmode=disable" \
  go test -race ./internal/db/...
```

Never point it at `nexara`, `nexara_dev`, or anything else you care about. Two runs that migrate the same database fail each other, so give each concurrent run (a full gate, a reviewer's narrow run) a throwaway database of its own. CI sets it against a TimescaleDB service container for every pull request, every `v*` tag, and every direct push to `master`, so the round-trip always runs there. A push to a feature branch runs nothing until you open the PR — that is deliberate, so a branch with a PR open does not burn two identical runs per push.

Use table-driven tests:

```go
func TestCalculate(t *testing.T) {
    tests := []struct {
        name     string
        input    int
        expected int
    }{
        {"zero", 0, 0},
        {"positive", 5, 25},
    }
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            got := Calculate(tt.input)
            if got != tt.expected {
                t.Errorf("Calculate(%d) = %d, want %d", tt.input, got, tt.expected)
            }
        })
    }
}
```

### Frontend Tests

Tests run on **Vitest** with Testing Library — config in `frontend/vitest.config.ts` (note: separate from `vite.config.ts`), global setup in `src/test/setup.ts`. Test files live next to the code they cover. A `*.test.ts` under a `lib/` folder runs in node, which spares it building jsdom; one that needs a DOM (`window`, `localStorage`, a hook's render) goes in the config's `DOM_LIB_TESTS`. Everything else runs in jsdom.

```bash
cd frontend

# Run all tests
npm test

# Run tests in watch mode
npx vitest

# Run tests for a specific file
npx vitest run src/features/topology/lib/topology-transform.test.ts

# While iterating: only tests related to uncommitted changes (add `-- <ref>` to diff against a commit)
npm run test:changed
```

### Testing against a disposable stack

Unit tests cannot reach the things that only break against a real hypervisor with
real data — credential minting, cluster deletion, revocation. Both bugs found in
the cluster-onboarding work surfaced only this way, and neither was reachable
from a test suite.

**Never test cluster deletion against your dev stack.** `clusters.id` is the
target of nearly 50 `ON DELETE CASCADE` foreign keys: deleting one row takes its
nodes, VMs, task history and every metric sample with it (its audit entries
stay, labelled as removed). Re-adding the cluster gives you an empty shell.

Instead, run a second Nexara seeded from a dump of your dev database.

#### 1. Back up, and prove the backup

TimescaleDB dumps need the pre/post-restore dance. A plain `pg_restore` produces
a database that looks fine and is not:

```bash
mkdir -p ~/nexara-backups
docker exec nexara-db pg_dump -U nexara -d nexara -Fc --no-owner --no-acl \
  > ~/nexara-backups/nexara-$(date +%Y%m%d-%H%M%S).dump
```

The `pg_dump` warning about circular foreign keys on TimescaleDB's own tables is expected.

```bash
# A dump has to go back onto the TimescaleDB version it was taken on. A new database
# would otherwise take whatever version template1 has, which an update does not move.
V=$(docker exec nexara-db psql -U nexara -d nexara -tAc "SELECT extversion FROM pg_extension WHERE extname = 'timescaledb'")
docker exec nexara-db psql -U nexara -d postgres -c "CREATE DATABASE nexara_test TEMPLATE template0;"
docker exec nexara-db psql -U nexara -d nexara_test \
  -c "CREATE EXTENSION timescaledb VERSION '$V';" \
  -c "SELECT timescaledb_pre_restore();"

cat ~/nexara-backups/nexara-*.dump | docker exec -i nexara-db \
  pg_restore -U nexara -d nexara_test --no-owner --no-acl

docker exec nexara-db psql -U nexara -d nexara_test -c "SELECT timescaledb_post_restore();"
```

Verify it actually restored — an untested backup is not a backup:

```bash
docker exec nexara-db psql -U nexara -d nexara_test -c \
  "SELECT (SELECT count(*) FROM clusters) clusters, (SELECT count(*) FROM vms) vms,
          (SELECT count(*) FROM timescaledb_information.hypertables) hypertables;"
```

#### 2. Apply the safety cutouts — before first boot

The restored rows point at your **real** Proxmox hosts, so the test stack runs a
second collector, scheduler and DRS engine against live infrastructure. If DRS is
on `automatic` in dev, two engines will plan migrations on the same cluster and
fight each other.

```sql
UPDATE drs_configs SET enabled = false, mode = 'disabled';
UPDATE notification_channels SET enabled = false;
UPDATE alert_rules SET enabled = false;
```

Also confirm nothing is mid-flight — the cleanup sweep mutates the real cluster
(CRS pause, HA rules):

```sql
SELECT count(*) FROM rolling_update_jobs WHERE cleanup_pending OR status IN ('running','pending');
```

#### 3. Bring it up

```bash
TEST_HOST_IP=<this-box-ip> docker compose --env-file .env \
  -f docker/test/docker-compose.test.yml up -d
```

Reach it at **`https://<this-box-ip>:8443`** and click through the self-signed
warning. Points worth knowing:

- **Use the IP, not your dev hostname.** If a reverse proxy fronts your dev stack,
  that hostname resolves to the proxy, which routes only 80/443 and knows nothing
  about 8443. `ERR_CONNECTION_REFUSED` there is a routing fact, not a firewall.
- **HTTPS is required.** The onboarding password field is gated on
  `window.isSecureContext`. An accepted self-signed cert still counts as one;
  plain HTTP does not.
- **`ENCRYPTION_KEY` and `JWT_SECRET` must match dev**, or the restored token
  secrets will not decrypt and every cluster fails to connect.
- The stack shares the dev **Postgres server** but uses its own database, and gets
  its **own Redis** — Redis pub/sub channels are global across DB indexes, so a
  shared instance cross-wires cache invalidation and WS events between the apps.

Confirm the cutouts held: `docker logs nexara-test | grep -c drs-engine` → `0`.

#### 4. Test, then tear down

```bash
docker compose -f docker/test/docker-compose.test.yml down
docker exec nexara-db psql -U nexara -d postgres -c "DROP DATABASE nexara_test;"
```

#### Verifying Proxmox-side effects

For anything that mutates Proxmox access control, capture a baseline **before**
and diff **after**, rather than eyeballing the UI:

```bash
# users / tokens / ACL / groups, via Configure → Access control or the API
GET /api/v1/clusters/:id/access/users
GET /api/v1/clusters/:id/access/acl
```

Read the "after" state using the **credential under test** where you can. If a
change was supposed to leave a grant intact, a successful read through a
`privsep=0` token proves it — that token inherits its owner's privileges, so a
revoked grant turns the same call into a 403.

### Reading a Web UI Crash

A page that crashed is a `the web UI crashed` line in the server log, and so in a support bundle's `nexara.log`. The scripts of a release are minified, so its stack names only their chunks. The same source always builds the same scripts, byte for byte, so the source maps are made again when they are needed:

```bash
git worktree add ../nexara-crash vX.Y.Z    # the version the bundle's about.txt names
cd ../nexara-crash/frontend && npm ci
npm run decode-stack < crash.txt           # the log line, or its stack alone
```

Each position comes back as a file, line and column of the source. One that stays as it was is from another version: a tab opened before an upgrade keeps running the old scripts.

### Linting

```bash
# Go
make lint

# Frontend (uses frontend/eslint.config.js; budget a few minutes and give it the machine to itself)
cd frontend && npm run lint
```

## Pull Request Process

> **Where the code lives.** GitHub is the upstream repository. Fork it, push your branch to your fork, and open the pull request there — a maintainer merges it in place onto `master` like any other project, and nothing gets replayed elsewhere. A private Gitea instance keeps a read-only mirror that pulls *from* GitHub for internal use; it never pushes back and needs nothing from contributors.
>
> This reverses the arrangement in place before 2026-09-14, when Gitea was upstream and GitHub was a push mirror. Each sync force-pruned any branch GitHub had and Gitea did not, so same-repo PR branches were deleted under their pull requests — which is why older PRs, Dependabot's in particular, show as closed rather than merged.

### Branch Naming

```
feat/phase-X-task-Y-description
fix/short-description
refactor/short-description
```

### Commit Messages

Use [Conventional Commits](https://www.conventionalcommits.org/), one line each, saying what changed. No body and no bullet list: the rationale belongs in a code comment beside the thing it explains, an upgrade procedure in the migration's `.up.sql` header, and user-visible changes in the release notes.

```
feat: add widget management API
fix: resolve race condition in DRS evaluation
refactor: extract common auth middleware
test: add integration tests for backup handler
docs: update API reference for CVE endpoints
chore: upgrade Go dependencies
```

The one exception is a migration that needs the operator to act: its commit keeps a `BREAKING:` prefix and an explicit "Existing installs must …" line.

### PR Checklist

- [ ] Code follows the project's style guidelines
- [ ] `make test` passes
- [ ] `make lint` passes
- [ ] Frontend changes pass `npx tsc --noEmit`, `npm run lint`, and `npm test`; new pure logic under `features/<name>/lib/` has a colocated `*.test.ts`
- [ ] New SQL queries added to `queries/` and regenerated with `make generate`
- [ ] New migrations include both up and down files
- [ ] New API endpoints have RBAC permission checks
- [ ] New features have corresponding audit log entries
- [ ] Sensitive data is encrypted at rest (AES-256-GCM via `ENCRYPTION_KEY`)
- [ ] No secrets in code or config files, and no real identifiers anywhere ([placeholders](#no-real-identifiers))
- [ ] Tests are proportionate to the change ([rules](#keeping-tests-proportionate))
- [ ] User-visible changes are in the docs; a new setting is in `.env.example` and `docs/installation.md`

Several of those items are enforced mechanically: a violation fails `make test`, not review. Most of these are static-analysis tests (`go/ast`, no database, no running server), so they run in the normal `go test ./...`. The `*_guard_test.go` files state their reasoning at the top.

**Routes and the registry** (`internal/api/`)

| Guard | Enforces |
|-------|----------|
| `legacy_route_ratchet_test.go` | the legacy routes in `router.go` only shrink: a new route must be declared in the registry |
| `rbac_route_guard_test.go`, `registry_rbac_guard_test.go` | every route resolves to a handler that can reach a permission check, the permission the docs advertise matches the one enforced, and each self-service route has been reviewed |
| `registry_permission_catalogue_test.go` | every permission a route declares is one a migration seeds |
| `registry_paramkey_guard_test.go` | a handler reads only the parameters its endpoint declares; reading another panics at run time |
| `registry_order_guard_test.go`, `registry_shadow_guard_test.go` | no route is left unreachable behind an earlier `:param` route or a legacy path |
| `registry_group_guard_test.go` | each route's `Group`, which is a section of the API docs, comes from the agreed vocabulary |
| `registry_history_guard_test.go` | a change to a cluster page's object files its audit row under the type its History reads |
| `api_docs_drift_test.go` | the docs overlay in `handlers/api_docs.go`, which now only covers legacy routes, matches the routes registered |
| `api_reference_routes_test.go` | the route tables of `docs/api-reference.md` are the ones `make api-reference` generates from the declarations, one block per docs group |
| `docs_reference_guard_test.go` | every endpoint row in `docs/api-reference.md` names a real route, every permission it mentions is seeded, and its list of error slugs matches `errors.go` |
| `middleware_ratelimit_guard_test.go` | the paths the auth limiters select are real routes, and credential routes keep their limit |
| `body_framing_guard_test.go` | nothing detaches a request body before it is read, which is what keeps connections from being desynchronised |

**Handlers** (`internal/api/handlers/`)

| Guard | Enforces |
|-------|----------|
| `tracktask_guard_test.go` | every handler that captures a UPID from a Proxmox client call records it via `handlers.TrackTask`, and no handler defines its own `auditLog` wrapper instead of the shared `handlers.AuditLog` |
| `list_envelope_guard_test.go` | every collection response goes out as `handlers.ListResponse[T]` via `RespondItems`/`RespondList`, never a bare JSON array — the shape external clients depend on since v1.10.0 |
| `credential_redirect_guard_test.go` | an `Update` handler that carries a stored secret forward while letting the caller change the address must consult `credentialRedirected` before the write, so a saved credential is never re-pointed at a new host |
| `confirm_gate_guard_test.go` | a confirm gate *returns* its refusal instead of writing the response itself — a gate that writes and returns `nil` leaves `err != nil` false, and the handler runs on and performs the action it just "refused" |
| `scope_params_guard_test.go` | every RBAC-scoped list query is built with `AccessibleClusterIds` set — a nil reaches SQL as NULL and lifts the filter |
| `guest_cluster_scope_guard_test.go`, `rolling_job_scope_guard_test.go`, `schedule_scope_guard_test.go` | an object loaded by uuid under a cluster-scoped route is checked to belong to the path's cluster |
| `metrics_authz_guard_test.go`, `cve_node_filter_guard_test.go` | historical metrics and per-node CVE reads stay inside the cluster or scan the caller was authorized for |
| `audit_cluster_guard_test.go`, `audit_identity_guard_test.go`, `detach_audit_guard_test.go` | an audit row names the resource's cluster and the identity its History finds it by, and a detach records what the slot held before it went |
| `identity_secret_guard_test.go`, `credential_render_guard_test.go`, `metric_servers_audit_guard_test.go` | credentials stay out of audit details, and a type that holds a credential cannot print it through `%v`, a log attribute or `json.Marshal` |
| `session_rotation_guard_test.go`, `auth_epoch_guard_test.go`, `password_lockout_guard_test.go` | refresh tokens rotate only through the conditional path, a revoke-all bumps the epoch first, and only the routes that check a password touch the lockout |
| `internal_error_guard_test.go` | a 500 made where an error is in hand carries it to the server log through `InternalError`, and the handler does not log it a second time |
| `missing_object_guard_test.go`, `ha_rule_delete_guard_test.go` | Proxmox's bare error for an object that is gone is mapped to 404 or 409, and an HA rule delete records what really happened |

**Everywhere else**

| Guard | Enforces |
|-------|----------|
| `internal/app/guard_test.go` | each domain-service constructor is called exactly once, from the composition root. Before `internal/app` existed each was called at two to four sites with differing dependencies, and the differences were silent bugs — a rolling orchestrator with a nil notification registry dropped job-failure notifications, per-request DRS engines raced the scheduler's leader lock |
| `internal/proxmox/transport_guard_test.go`, `internal/veeam/transport_guard_test.go` | nothing in those packages builds its own `http.Transport`/`http.Client` — `buildHTTPClient` is the sole owner of the SSRF dial guard, TLS fingerprint pinning and redirect refusal. A second constructor silently forks that hardening, and the fork is the one talking to a user-supplied URL |
| `internal/proxmox/upid_signature_guard_test.go`, `internal/proxmox/snapshot_name_guard_test.go` | a client method for a worker endpoint surfaces its UPID, and every snapshot create validates the name first |
| `internal/castore/guard_test.go` | every outbound TLS client trusts the CAs imported under Admin > Trusted CAs: a `tls.Config` sets `RootCAs`, an `http.Transport` and a `websocket.Dialer` a `TLSClientConfig`, an `http.Client` a `Transport`. A client that forgets works against every public server and fails only for an operator with a private CA |
| `internal/crashlog/crashlog_test.go` | every `recover()` logs what it caught as `panic`, the attribute the logger adds the stack to |
| `internal/rolling/ha_listing_guard_test.go` | an error from reading HA state is never discarded |
| `internal/db/scope_sql_guard_test.go`, `internal/db/cve_scope_sql_guard_test.go`, `internal/db/drs_rule_scope_sql_guard_test.go` | scoped reads in `queries/*.sql` carry their exact cluster or scan scope clause |
| `internal/db/session_insert_guard_test.go`, `internal/db/gated_upsert_guard_test.go` | every session insert is the conditional one, and the column lists of the inventory upserts agree |
| `internal/db/testdb_guard_test.go` | migration tests obtain `NEXARA_TEST_DB_URL` through the throwaway-database guard, never `os.Getenv` directly |

**What the guards do not see.** `TestGuard_EveryBodyNodeIsCheckedOrAccountedFor` reads a body's top-level parameters, so a node name nested in an object parameter is not checked. The frontend's source scans (`import.meta.glob`) skip dot-files, files reached through a Vite query suffix, and symlinks. `accessAuditBuilders` lists the audit-detail builders, whose comments name the tests that pin them, but nothing checks that those tests still exist. The route sweep refuses outbound name lookups, so a dial to a literal address goes unseen.

### Merge Strategy

`master` is the only long-lived branch — there is no `develop` and no `main`. Branch off `master`, squash merge back into `master`, and delete the branch. Releases are cut from `master` by pushing a tag (see [Releases](#releases)).

## Releases

There is no `VERSION` file — a release **is** a tag:

```bash
git tag -a vX.Y.Z -m "vX.Y.Z"
git push --atomic origin master vX.Y.Z
```

The version the binary reports comes from `git describe --tags`, injected via ldflags into `internal/api.Version` (see `LDFLAGS` in the Makefile). Pick the bump from the commits since the last tag: `fix:`/`docs:`/`chore:` → patch, `feat:` → minor, a `BREAKING:` commit → major.

Pushing a `v*` tag fires `.github/workflows/release.yml` on GitHub Actions. It re-runs the full CI suite (including the Postgres-backed migration round-trip — a `v*` tag does *not* match `ci.yml`'s `push: branches` trigger, which is why that block is duplicated there), builds and pushes the image to `ghcr.io`, and creates the GitHub Release as a **draft**, its body the generated commit list. Put the curated notes in and publish it: the in-app changelog popup reads only published releases, and a browser already running the new version waits for the release rather than marking the version seen.

`.gitea/workflows/` holds a second copy of both workflows, kept as the record of how the Gitea runner was wired. It is **dormant** — Gitea does not fire Actions on a mirror sync, and the Gitea repository is a pull mirror now — so edit `.github/workflows/` alone; there is no second set to keep in step. Read the old copy as a reference rather than an equivalent: `ci.yml` differs in runner shape (it ran the job in a container, so it addressed the Postgres service by name and waited for it explicitly, where the GitHub job maps the port onto localhost) and in its push trigger (it still carries the old `branches: ["*"]`, where the live copy triggers on `master`), while `release.yml` differs substantially — it pushed to the Gitea registry rather than `ghcr.io`, logged in with a raw `docker login`, and created the release by `curl`ing the Gitea API instead of using `softprops/action-gh-release`.

## Common Commands

```bash
make build          # Build unified Go binary
make test           # Run Go tests with race detection and coverage: the gate before committing
make test-quick     # Dev loop: no race, no coverage, -short, test cache on
make lint           # Run golangci-lint
make generate       # Run sqlc generate
make migrate-up     # Apply pending migrations
make migrate-down   # Rollback last migration
make docker-build   # Build the image docker-compose.yml runs, tagged ghcr.io/bigjakk/nexara:${NEXARA_VERSION:-latest}
make docker-up      # Start full stack from the published image
make docker-down    # Stop full stack
make frontend-build # npm ci + vite build, then copy dist/ into cmd/nexara/ for go:embed
make coverage-html  # Run tests with coverage and write coverage.html
make audit          # govulncheck + npm audit (or audit-go / audit-npm individually)
make help           # List every target
make clean          # Remove build artifacts
cd frontend && npm test              # Frontend tests
cd frontend && npm run test:changed  # Dev loop: tests related to uncommitted changes
cd frontend && npm run lint          # Frontend ESLint
```

## Getting Help

- Open an issue on [GitHub](https://github.com/bigjakk/Nexara/issues)
- Check existing documentation in `docs/`
- Read the `*_guard_test.go` files under `internal/api/` and `internal/db/` — they encode, and enforce, the conventions this guide describes
