<p align="center">
  <h1 align="center">Nexara</h1>
  <p align="center">
    <strong>Centralized management for Proxmox VE & PBS — like vCenter, but open-source.</strong>
  </p>
  <p align="center">
    <a href="https://github.com/bigjakk/Nexara/stargazers"><img src="https://img.shields.io/github/stars/bigjakk/Nexara?style=flat&logo=github" alt="GitHub Stars"></a>
    <a href="https://github.com/bigjakk/Nexara/releases"><img src="https://img.shields.io/github/v/release/bigjakk/Nexara?include_prereleases&label=Release" alt="Release"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-AGPL%20v3-blue.svg" alt="License: AGPL v3"></a>
    <a href="https://ghcr.io/bigjakk/nexara"><img src="https://img.shields.io/badge/Container-ghcr.io-2496ED.svg?logo=docker&logoColor=white" alt="Container Image"></a>
    <br>
    <a href="https://go.dev"><img src="https://img.shields.io/badge/Go-1.27-00ADD8.svg?logo=go&logoColor=white" alt="Go 1.27"></a>
    <a href="https://www.typescriptlang.org"><img src="https://img.shields.io/badge/TypeScript-6-3178C6.svg?logo=typescript&logoColor=white" alt="TypeScript 6"></a>
    <a href="#features"><img src="https://img.shields.io/badge/UI-Responsive-38BDF8.svg?logo=tailwindcss&logoColor=white" alt="Responsive UI"></a>
    <a href="https://github.com/bigjakk/Nexara/issues"><img src="https://img.shields.io/github/issues/bigjakk/Nexara" alt="Open Issues"></a>
    <a href="https://github.com/bigjakk/Nexara/commits/master"><img src="https://img.shields.io/github/last-commit/bigjakk/Nexara" alt="Last Commit"></a>
  </p>
</p>

Manage multiple Proxmox clusters from a single pane of glass. Real-time dashboards, a full history of every object, granular RBAC, a self-service portal for your customers, automated operations and enterprise security — all from one Docker Compose stack.

<p align="center">
  <img src="docs/screenshots/dashboard.png" alt="Dashboard" width="80%">
</p>

<details>
<summary><strong>More screenshots</strong></summary>
<br>
<table>
  <tr>
    <td><img src="docs/screenshots/cluster-overview.png" alt="Cluster Overview"></td>
    <td><img src="docs/screenshots/vm-management.png" alt="VM Management"></td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/topology.png" alt="Topology Map"></td>
    <td><img src="docs/screenshots/alerts.png" alt="Alert Engine"></td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/security-dashboard.png" alt="Security Dashboard"></td>
    <td><img src="docs/screenshots/rbac.png" alt="RBAC Management"></td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/power.png" alt="UPS Power Monitoring"></td>
    <td><img src="docs/screenshots/history.png" alt="Object History"></td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/ceph-storage.png" alt="Ceph Storage Dashboard"></td>
  </tr>
</table>
<p align="center"><em>Fully responsive — the whole app works on phones and tablets, not just desktop</em></p>
<p align="center">
  <img src="docs/screenshots/mobile.png" alt="Mobile dashboard" width="232">
  &nbsp;&nbsp;&nbsp;
  <img src="docs/screenshots/mobile-nav.png" alt="Mobile navigation" width="232">
</p>
</details>

---

## Quick Start

> **Requirements:** Docker and Docker Compose

### One-command install

```bash
curl -fsSL https://raw.githubusercontent.com/bigjakk/Nexara/master/scripts/install.sh | bash
```

### Manual setup

```bash
git clone https://github.com/bigjakk/Nexara.git && cd Nexara
cp .env.example .env && chmod 600 .env   # then edit POSTGRES_PASSWORD at minimum
docker compose up -d
```

Once `docker compose ps` shows Nexara healthy (about 15 seconds), open **http://localhost** (from another machine, the host's address) and create your admin account. That's it.

### Connecting your first cluster

**Add cluster** → enter the API URL (`https://your-proxmox:8006`) and pick how Nexara gets its credential:

**Create a token for me (the default tab).** Supply a privileged Proxmox login once — `root@pam` and its password, plus a TOTP code if the account has 2FA. Nexara logs in, creates a dedicated `nexara@pve` user, grants it an ACL, mints a token and verifies it works. The password is used for that one request and is never stored, logged or audited; only the minted token's ciphertext is kept.

> The `pve` realm is deliberate — a PVE-realm account has no shell, no home directory and no `/etc/passwd` entry, so it cannot be used to log into a node.
>
> Over plain HTTP the UI warns before accepting a password, since it belongs to a privileged human account that is probably reused elsewhere. Pasting a token instead is no worse over HTTP than it already was.

**I have a token.** In the Proxmox web UI: **Datacenter** → **Permissions** → **API Tokens** → **Add**, create a token for an admin user (uncheck "Privilege Separation" for full access), then copy the **Token ID** (e.g. `root@pam!nexara`) and **Secret**.

Either way, Proxmox's default self-signed certificate means you'll be shown its SHA-256 fingerprint to verify and accept before the cluster is saved.

---

## Features

<table>
<tr>
<td width="50%">

### Infrastructure
- Multi-cluster management (unlimited clusters)
- Real-time CPU, memory, disk, network metrics, with 1-hour and 6-hour charts drawn sample by sample, so a one-minute stall shows instead of being averaged away, and Proxmox's own history of nodes, guests and storage from an hour to a year
- **Pressure** — CPU, memory and IO pressure stall (PSI) charts for nodes and guests on Proxmox VE 9
- VM/CT lifecycle — create, migrate, snapshot, clone, destroy, and bulk start, shut down, suspend or migrate the guests of a node or a cluster in one Proxmox task
- **VM import** — bring VMs over from ESXi/vCenter or OVA/OVF appliances (browser upload or URL), or import one disk image into an existing VM
- Disk management — resize, attach/detach, move between storages with format conversion (raw/qcow2/vmdk) and a bandwidth limit, or reassign a disk to another guest on the node
- **Guest agent** — a VM's filesystems, logged-in users and time zone, with freeze, thaw, trim, shutdown, suspend and set-password through the QEMU guest agent
- Template management and resource pools
- **VM folders** — vCenter-style folder tree with a per-folder detail page (summary, guests, History, alerts)
- **Favorites** — star clusters, nodes and guests to pin them above the inventory tree
- **USB and PCI passthrough** — through Proxmox resource mappings, which Nexara builds from the node's own report of the device, so it works with an API token; the cluster's Resource mappings, under Configure, show Proxmox's check of each mapping on each node, and directory mappings give VMs VirtioFS shares
- Live migration with pre-flight checks — within a cluster or across clusters, running VMs together with their local disks, with per-disk storage placement and network mapping, and each node Proxmox refuses shown with its reason
- **Node evacuation** — bulk migrate a node's running guests off it
- **Health rollup** — Ceph, disk S.M.A.R.T., quorum, storage, and task failures aggregated into one health indicator in the top bar, each issue dismissible
- **UPS monitoring** — the UPSes your Network UPS Tools (NUT) servers report: status, charge, runtime, load, power events and alerts; which nodes each UPS powers, with a warning for any node that has no `upsmon` to shut it down before the battery runs out; instant commands and settings through an account you give it, with the UPS's name typed for anything that cuts its power

</td>
<td width="50%">

### Node Management
- **Options and notes** — start-on-boot delay, ballooning target, Wake-on-LAN, location and notes, with a save that refuses to overwrite a change made since you opened the dialog
- **DNS & timezone** — edit directly from the UI
- **Memory modules** — every DIMM slot and the room left to grow, read with `dmidecode` over SSH
- **Temperatures** — the node's hardware sensors
- **Updates** — pending packages, the update history with each transaction's changelogs and terminal log (Proxmox VE 9.2.31+), and a one-node update in place without draining its guests
- **Access log** — the node's API access log, live and filterable, with statistics of the top clients, users, paths and statuses (Proxmox VE 9.2.31+)
- **Support bundle** — download a node's `pvereport`
- **Disks** — S.M.A.R.T. data, ZFS/LVM/LVM-Thin/Directory creation with Proxmox-populated disk selectors, a ZFS pool's device tree and errors, init GPT, wipe
- **Services** — view status, start/stop/restart node daemons
- **APT repositories** — list, enable/disable and add the standard Proxmox repositories per node
- **Firewall** — node-level rules and options, with log viewer
- **Syslog** — real-time system log viewer with service filtering
- **Network** — create, edit, delete interfaces; apply/revert config; the hosts file
- **Wake-on-LAN** — wake a node that is off from its header
- **Power** — shutdown, reboot with confirmation dialogs
- **Maintenance** — per-node HA enter/exit and cluster-wide HA arm/disarm (PVE 9.2+), with maintenance indicators in the tree and node views

### Consoles
- **Floating console** — detachable, draggable iLO/iDRAC-style window with power controls, keyboard macros, screenshots, and virtual-media (ISO) mounting — or a browser tab of its own per console, with fullscreen
- **VNC** — browser-based graphical console (noVNC) for VMs, and a container's terminal
- **Node shell** — a node's or a PBS server's login prompt, in xterm.js
- **QEMU monitor** — run QEMU monitor commands on a VM, as Proxmox's Monitor tab does

### Storage & Backup
- **Storage management** — add, edit and remove datastores across 15 storage types (Directory, BTRFS, NFS, CIFS/SMB, GlusterFS, LVM, LVM-Thin, ZFS, ZFS over iSCSI, iSCSI, iSCSI Direct, NVMe over Fabrics, RBD, CephFS, PBS; NVMe over Fabrics once every node runs Proxmox VE 9.2.38, GlusterFS only before 9.0) and installed storage plugins (9.2.29+), with iSCSI target discovery and scans for NFS exports, SMB shares, LVM groups, thin pools and ZFS pools instead of hand-typed values
- **Content management** — ISO/template upload, download-from-URL, OCI pulls, and the Proxmox appliance browser
- **Proxmox VE backups** — the vzdump archives Proxmox VE keeps on NFS, SMB, directory and CephFS storage, listed per guest and per storage, restored, deleted, protected, opened to read the configuration they hold, and pruned after a preview
- PBS integration with datastore monitoring, **namespaces** (every namespace's snapshots listed and acted on where they are) and PBS's **sync, verify and prune jobs**, with retention read from prune jobs rather than `datastore.cfg` alone
- **PBS server administration** — a page per PBS server: dashboard, tasks, services, updates and repositories, syslog, network and time, certificates and ACME, users, API tokens, permissions, realms and second factors, remotes, encryption keys, S3 endpoints, metric servers, traffic control, notifications and disks; local, removable and S3 datastores added and removed; and a shell on the PBS host
- **File restore** — browse a PBS backup's files and download one file, or a directory as a zip
- Scheduled backups — target all guests, all-except-a-list, a resource pool, or a picked set of guests, on a schedule built from hourly/daily/weekly/monthly presets or a raw calendar string
- Restore to any cluster and node whose Proxmox has a storage set up for that PBS server
- **Snapshot inventory** — every guest snapshot across all clusters on one page, with age filters, snapshot-age alerts, and a scheduled snapshot report
- **Veeam Backup & Replication** (VBR 13.1+) — inventory collection, job and session control, per-guest protection, and orphaned-restore-point detection. Backup objects are correlated to Proxmox guests on the **SMBIOS UUID**, not the name, so a rebuilt VM is never reported as protected by a backup of the machine it replaced
- **Unified backup coverage** — one report across Proxmox VE, PBS *and* Veeam, with eligibility so Veeam's own worker appliances aren't counted as unprotected guests
- Ceph management — health, OSD, pool and CephFS monitoring, with health checks muted for a time (Proxmox VE 9.2.12+); pool create/delete; OSD details, scrubs, mark in/out and the global flags; create and destroy monitors, managers and metadata servers, and create a CephFS; start/stop/restart of every daemon with a redundancy pre-flight, and a rolling restart with a dry run (9.2.5+); each node's daemons and their versions; `ceph.conf`, the configuration database, the CRUSH map and the Ceph log

</td>
</tr>
<tr>
<td>

### Automation
- **DRS** — automatic workload balancing with affinity rules; coexists with Proxmox 9.2's native CRS dynamic balancer (defers automatic moves to it), and keeps off the guests Veeam owns so a worker isn't migrated mid-backup
- **Rolling updates** — drain/upgrade/reboot/restore pipeline that sends each guest only to a node with free memory for it (pauses native CRS auto-rebalance while running)
- **Alert engine** — threshold alerts, escalation chains, 7 notification channels (SMTP, Slack, Discord, Teams, Telegram, Webhook, PagerDuty); Proxmox's own notification targets and matchers are managed per cluster and per PBS server
- **CVE scanning** — each node's pending updates checked against the Debian Security Tracker on a schedule, ranked with EPSS and CISA's known-exploited list
- **Scheduled tasks** — cron-based guest snapshots and reboots
- **Windows guest tools** — track virtio-win driver and QEMU guest agent versions per guest, stage updates that apply on reboot, and pull virtio-win ISOs into Proxmox storage on a schedule you set (or from your own mirror, for air-gapped networks)

</td>
<td>

### Security & Enterprise
- **RBAC** — granular roles and permissions
- **Proxmox access control** — manage a cluster's own PVE users, API tokens, groups, roles, ACLs and realms (with sync and sync jobs), and the permissions on a guest, storage, pool or SDN zone; see each user's second factors and unlock a locked one
- **LDAP/AD** — JIT provisioning, group-to-role mapping
- **OIDC/SSO** — Google, Okta, Keycloak, etc.
- **2FA** — TOTP with recovery codes
- **Sessions and API keys** — see and revoke your own sign-ins; API keys that act with their owner's permissions and cannot change the owner's credentials
- **Self-service portal** — hand a VM or container to a customer by email: they sign in to their own page to start and stop it, open its console, take snapshots and invite others, within limits you set and without seeing a node, cluster or storage; on Proxmox VE 9.2.33 or later they can also back up a VM and restore it from its own backups, on storages you choose
- **Account recovery** — portal customers reset a forgotten password themselves or from a link staff send; any local account, an administrator's included, gets a new password from the container's `reset-password` command
- **Firewall** — cluster and node rules, templates, SDN

</td>
</tr>
<tr>
<td>

### History & Audit
- **History for every object** — guests, nodes, clusters, folders, storage, backup servers and jobs, UPSes, and a cluster's Ceph tab and almost every setting under Configure: what happened, who did it and how it ended, whether done in Nexara or in Proxmox
- **Edits made directly in Proxmox** — a background pass compares each cluster's guest configurations and objects with its last reading and records which fields changed, never their values
- **Task tracking** — every Proxmox task, started in Nexara or outside it, with live status, logs and an Activity panel
- **Audit log** — the full trail, exported as JSON, CSV or syslog and forwarded to a SIEM over RFC 5424

</td>
<td>

### Reports
- **Nine report types** — cluster digest, backup compliance across PBS and Veeam, resource utilisation, VM resource usage, rightsizing, capacity forecast, snapshot inventory, patch status and uptime
- **Findings first** — the things to act on, ranked in plain language, above the evidence
- Print or save as PDF, download as HTML or CSV, or schedule them to email with a digest in the body

</td>
</tr>
<tr>
<td>

### Networking
- Firewall management — rules at cluster, node, guest and VNet level in a rule editor at parity with Proxmox's, firewall options for guests and nodes, the cluster's security groups, IP sets and aliases (a guest's too), reusable templates, and the firewall log of each node and guest
- SDN — zones, VNets, subnets, controllers, IPAM, DNS plugins, DHCP mappings, and a simple zone's dedicated VRF and static routes (Proxmox VE 9.2.34+); a Status view of every node's zones (EVPN's IP-VRF and MAC-VRF from 9.1); Revert (9.0+) and a dry run of Apply (9.1.9+)
- Network interfaces — bridges, bonds, VLANs, OVS; create/edit dialogs at parity with Proxmox's own per-type options; inline edit, apply/revert
- Certificates — ACME and custom certificates for nodes and PBS servers

</td>
<td>

### User Experience
- **Responsive design** — full functionality on phones and tablets, not just desktop
- **Installable PWA** — add Nexara to your phone's home screen as an app
- **Topology map** — interactive React Flow infrastructure view
- **Command palette** — press Ctrl+K to search and jump anywhere
- **One search for the lists** — Inventory, Storage and Backup filter by typing a value and picking its field, each filter a chip, with a panel of every field and its counts
- **Built-in docs** — the Administration and Installation guides as the running version shipped them, with search; a page's **?** opens its section
- **Markdown notes** — node, datacenter and guest notes render as Markdown, with raw HTML shown as text and remote images not loaded
- **Theming** — dark/light mode, 9 accent colors
- **Custom branding** — logo, favicon, app title
- **Localization** — i18n framework with a language selector (English ships today; translations welcome)

</td>
</tr>
</table>

---

## Architecture

Nexara runs as a **single Go binary** serving the API, WebSocket, embedded React SPA, metric collector, and task scheduler — all in one process.

```
                         ┌──────────────────────────────────────┐
   Browser ──────────▶   │        Nexara  (port 8080)           │
   (React SPA)           │                                      │
                         │   REST API    /api/v1/*              │
                         │   WebSocket   /ws/*                  │   ┌─────────────────┐
                         │   Frontend    /*  (embedded SPA)     │──▶│  PostgreSQL 16   │
                         │                                      │   │  + TimescaleDB   │
   Proxmox VE  ◀────▶   │   Collector   (goroutine)            │   └─────────────────┘
   clusters              │   Scheduler   (goroutine)            │
                         │                                      │──▶  Redis 8
                         └──────────────────────────────────────┘
```

| Container | Image | Port | Purpose |
|-----------|-------|------|---------|
| `nexara` | `ghcr.io/bigjakk/nexara` | 80 → 8080 | API + WS + SPA + collector + scheduler |
| `nexara-db` | `timescale/timescaledb:latest-pg16` | 5432 (internal) | Database with time-series |
| `nexara-redis` | `redis:8-alpine` | 6379 (internal) | Pub/sub, cache, short-lived sign-in state |

> **Running more than one replica?** Every instance serves API, WebSocket, and SPA traffic, but the collector and scheduler are each guarded by a Postgres heartbeat lease — exactly one instance runs each role at a time, and a hard-killed leader is taken over within ~40 s (a 30 s lease expiry plus the follower's 10 s retry interval). Each instance opens up to 10 database connections (`pool_max_conns` in `DATABASE_URL` changes that), and all instances' connections plus 2 must fit in PostgreSQL's `max_connections` (`SHOW max_connections;`): the bundled database allows 100, set with `POSTGRES_MAX_CONNECTIONS` in `.env`. Note that the bundled `docker-compose.yml` pins `container_name` and the host port `80:8080`, so scaling out means an orchestrator (Swarm/Kubernetes) or a compose override that drops both.

How the pieces work inside, from the request path to live updates, is in [docs/architecture.md](docs/architecture.md).

---

## Configuration

All settings are environment variables. `docker-compose.yml` injects a curated subset of `.env` into the container — variables it does not name in the `nexara` service's `environment:` block must be added there, or to a `docker-compose.override.yml`, before they take effect. Secrets are auto-generated on first start and persisted as `.secrets.json` under `DATA_DIR`.

| Variable | Default | Description |
|----------|---------|-------------|
| `NEXARA_VERSION` | `latest` | Image tag to run. Pin it (e.g. `1.17.0`, no leading `v`) to choose when you upgrade. An older image will not start on a newer schema, so rolling back also needs the backup from before the upgrade |
| `POSTGRES_PASSWORD` | `changeme` | Database password (**change this**) |
| `POSTGRES_MAX_CONNECTIONS` | `100` | The bundled database's `max_connections`. Each Nexara replica opens up to 10 connections, and all of them plus 2 must fit |
| `JWT_SECRET` | auto-generated | JWT signing key |
| `ENCRYPTION_KEY` | auto-generated | AES-256-GCM key for secrets at rest |
| `API_PORT` | `8080` | Listen port *inside* the container. Compose maps host `80` → `8080`; to move the port, change the compose mapping, not this (unless you run the binary directly) |
| `METRICS_COLLECT_INTERVAL` | `30s` | How often to poll Proxmox for metrics (Docker deployments set `10s`) |
| `SNAPSHOT_SYNC_INTERVAL` | `5m` | How often the guest snapshot inventory (central Snapshots page + snapshot-age alerts) refreshes. One Proxmox call per guest per pass; floored at `60s`, `0` disables |
| `BACKUP_ARCHIVE_SYNC_INTERVAL` | `5m` | How often each backup storage is listed for the backups Proxmox VE keeps there (a guest's Backups tab, the Backup page, backup coverage). A finished backup, prune or volume delete also starts a pass; floored at `60s`, `0` disables |
| `NODE_MEMORY_READ_INTERVAL` | `24h` | How often each node's memory DIMM layout is re-read with `dmidecode` over the cluster's SSH credentials (as root). Clusters without SSH credentials are never dialed; `0` disables the background read |
| `NODE_PRESSURE_SYNC_INTERVAL` | `5m` | How often each online node's pressure stall history (Proxmox VE 9) is copied from its RRD. Floored at `1m`; `0` disables it |
| `NUT_POLL_INTERVAL` | `10s` | How often each NUT server is read for its UPSes' state (Power page + UPS alerts). Floored at `2s`; `0` disables, and every UPS then reads as unreachable |
| `OBJECT_OBSERVE_INTERVAL` | `5m` | How often Nexara looks for edits made directly in Proxmox that ran no task — a guest's options, an HA resource, a firewall rule, a pool, a storage definition, a node's settings — and records the names of the fields that changed in the object's History. One Proxmox call per guest per pass, at most ten a second per cluster. Held between `1m` and `1h`; `0` disables it |
| `LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `LOG_RETENTION` | `all` | How long the server and access logs are kept on the data volume for **Admin > Logs**: `all`, or a duration such as `2160h`; `0` writes no log files |
| `PUID` / `PGID` | `1000` | Container user/group ID |
| `DATA_DIR` | Docker volume | Custom data path (e.g. NFS mount) |
| `TRUSTED_PROXIES` | empty | Comma-separated IPs/CIDRs whose `X-Forwarded-For` is trusted. **Set this when behind a reverse proxy** so rate limiters key on the real client IP. |
| `PROXY_HEADER` | `X-Forwarded-For` | Header consulted for the client IP when the remote is on `TRUSTED_PROXIES`. |
| `WS_ALLOWED_ORIGINS` | empty (allow all) | Comma-separated exact origins allowed to open WebSocket connections. **Set to your public origin in production** (CSRF defence). |
| `SECURE_COOKIES` | `auto` | `auto` / `always` / `never` — `Secure` flag on the refresh-token cookie. `auto` infers HTTPS from `X-Forwarded-Proto`, but only from a `TRUSTED_PROXIES` upstream. **Set `always`** when TLS terminates at a reverse proxy. |
| `HSTS_MAX_AGE` | `0` (off) | Seconds for `Strict-Transport-Security`. Enable only on HTTPS with a trusted certificate — over a self-signed origin it pins HTTPS and makes cert errors unbypassable. Otherwise emit HSTS at the proxy. |
| `COMPRESSION_ENABLED` | `true` | brotli, zstd or gzip on API and SPA responses, as the client's `Accept-Encoding` allows (`/api/v1/api-docs` drops ~710 KB → ~81 KB). Set `false` only when a reverse proxy already compresses, to save the duplicated CPU. |

See [`.env.example`](.env.example) and the [Installation Guide](docs/installation.md#configuration-reference) for the full reference.

---

## Reverse Proxy

Nexara serves the UI, the API and its WebSockets on one port, so a proxy needs a single route. Behind one:

- Set `TRUSTED_PROXIES` to the proxy's IP or CIDR as Nexara sees it ([not `127.0.0.1`](docs/installation.md#client-addresses) for one on the Docker host), or every client shares the proxy's rate-limit bucket.
- Forward WebSocket upgrades over HTTP/1.1 with a long read timeout, and allow unbuffered uploads as large as your biggest ISO.
- Pass `/api/` paths through exactly as sent: no trailing-slash stripping or redirects, and no rewrite that changes the path.
- Terminating TLS at the proxy: set `SECURE_COOKIES=always` and `WS_ALLOWED_ORIGINS=https://nexara.example.com`, and send HSTS from the proxy.

Example configs for nginx, Traefik and Caddy, and why each point matters: [Installation Guide → Reverse Proxy](docs/installation.md#reverse-proxy).

---

## Tech Stack

| Layer | Technology |
|-------|-----------|
| Backend | Go 1.27, Fiber v3, sqlc + pgx, gorilla/websocket |
| Frontend | React 19, TypeScript 6, Vite 8, Tailwind CSS v4, Shadcn/ui, TanStack Query/Table, Zustand, Recharts, xterm.js, noVNC, React Flow |
| Database | PostgreSQL 16 + TimescaleDB |
| Cache | Redis 8 (Valkey compatible) |
| Deploy | Docker Compose (3 containers) |

---

## Documentation

| | |
|--|--|
| [Installation Guide](docs/installation.md) | Setup, configuration, reverse proxy, updating, backup and restore, troubleshooting |
| [Admin Guide](docs/admin-guide.md) | Clusters, guests, consoles, migration, storage, backup, networking, UPS monitoring, RBAC and auth, alerts, DRS, HA, rolling updates, History, reports. A running install carries this guide and the installation guide under **Docs** in the navigation rail, as that version shipped them |
| [API Reference](docs/api-reference.md) | Auth, errors, rate limits, WebSocket protocol and every endpoint group. A running install also has a live catalog: **API keys** in the user menu, then **API reference** |
| [Architecture](docs/architecture.md) | How Nexara is built: the binary and its leader-elected collector and scheduler, the request path, live updates, the database, the frontend and the Proxmox client |
| [Contributing](docs/contributing.md) | Dev environment, project layout, conventions, recipes (endpoint, migration, frontend feature, audit log, periodic job, live event, notification channel, stored secret), testing, PR process |

---

## License

Copyright (C) 2026 bigjakk

[GNU Affero General Public License v3.0](LICENSE)

---

## Trademarks

Proxmox and Proxmox Backup Server are registered trademarks of Proxmox Server
Solutions GmbH. Veeam and Veeam Backup & Replication are registered trademarks
of Veeam Software Group GmbH. VMware and ESXi are registered trademarks of
Broadcom Inc.

Nexara is an independent project and is not affiliated with, sponsored by, or
endorsed by any of them. Those names are used solely to identify the software
Nexara interoperates with. No vendor logo or brand asset is distributed with
this project — the in-app provider marks and colours are Nexara's own.
