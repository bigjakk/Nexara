# Veeam REST API fixtures

Captured 2026-08-25 from a live **Veeam Backup & Replication 13.1.0.411** server
(Windows, NFR EnterprisePlus) with a real Proxmox VE cluster attached — 11
`ProxmoxBackupJob` jobs, 27 Proxmox backup objects, 162 Proxmox restore points.

API revision: **`1.3-rev2`** — the same value as `veeam.DefaultRevision`. If that
constant moves, these need recapturing: the whole point of pinning the revision
is that the schema is allowed to change between them.

These exist so `internal/veeam` can be built and tested against real response
shapes without a live Veeam server. Serve them from an `httptest.Server`; see
`client_test.go` for the harness.

## Redaction

Sanitised before committing. Real hostnames, usernames, org name, bucket names
and repository names were substituted; **access and refresh tokens were replaced
with shape-preserving placeholders** (`eyJREDACTED.…`) and are not valid
credentials. UUIDs were deliberately kept so cross-file references stay intact —
`jobs_states.json` `sessionId` still resolves into `sessions_list.json`, and
`backupobjects_list.json` `backupId` still resolves into `backups_list.json`.

Substitutions applied: `*.ad.<internal>.net` → `*.example.com`, user → `jdoe`,
org → `EXAMPLE`/`ExampleOrg`, repositories → `repo-nas-01` / `example-bucket`,
object-store endpoint → `s3.object-store.example.com`, worker appliances →
`vbr01-worker01..03`, bucket folder → `veeam-repo`, UTC offsets → `+00:00`,
guest names → `linuxNN` / `dc01` / `dc02` / `ca01` / `win01` / `win-tmpl01`,
job names → `Daily-Backup-*` / `Daily-Copy-*` / `Weekly-Backup-*` /
`Weekly-Copy-*` / `Linux Hosts` / `File-Backup-01..03` / `Backup-Copy-01`.

**Treat every job name as an identifier.** Veeam prefills one in the New Job
wizard, but what reaches the config is whatever the operator kept, so a job name
is a person's words. The first pass renamed thirteen and left four on the
reasoning that they read like product defaults. They did not, and they then
survived three further scrubs — because this substitution list did not mention
job names at all. That is the lesson worth keeping: an unlisted category is one
nobody re-checks.

Two neighbouring things *are* product data and must stay. The type enums —
`jobType` and `type` of `"BackupCopy"`, `sessionType` of `"BackupCopyJob"` —
which is why the rule is rename the `name`, never the `type`. And most session
names: the large majority of `sessions_list.json` rows are Veeam's own generated
titles (`Configuration Database Resynchronize`, `Rescan node …`,
`Host Discovery`, `Malware Detection`, `Retention job`), and only the minority
embedding a job or guest name need touching. Substitute the embedded portion,
not the whole string.

Like guest names, a job name is interpolated into those session titles
(`"Backup-Copy-01\\linux13 Backup (Incremental)"`), so re-grep the old name
after substituting rather than trusting a quote-anchored replace.

A guest name is **not** confined to a `"name"` field. It is also interpolated
into session display names (`"linux13 Backup"`,
`"Backup-Copy-01\\linux13 Backup (Incremental)"`), so a quote-anchored
substitution silently leaves those behind. Replace the bare token, then grep the
old name again before believing it is gone. Note too that a guest reporting a
bare hostname stays bare (`linux13`) while one reporting an FQDN keeps the domain
(`linux03.example.com`) — the name-matching code has to cope with both, so the
distinction is deliberate.

Kept on purpose: `home-assistant` in `internal/collector/sync.go` and
`frontend/src/components/OSIcon.tsx` is the **os-release ID a guest agent
reports**, not a guest name — upstream product data, in the same category as the
distro tables. Only the fixture rows where it was a VM's *name* were replaced.

**Timestamps were re-labelled, not shifted.** The capture carried the
operator's local offsets, which locate them as surely as a timezone name would.
They were replaced with `+00:00` and every wall-clock digit left untouched, so
every ordering survives — a session still ends after it begins — and the
offset-less timestamps in `backups_list.json` now sit in the same frame as the
rest. Instants move by a whole number of hours; the single outlier
(`jobs_states.json` `nextRun`, a date eight months from every other timestamp)
moved by its own constant, and the magnitudes are deliberately not repeated
here. The only duration that changes is that row's own `lastRun`→`nextRun`
span, by an hour. Nothing reads it, and the row is eight months from every
other timestamp, so no ordering can flip. Cross-file references are UUIDs rather than times, so
nothing else had to move. On the next recapture, apply the same rule:

```bash
sed -E 's/(T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?)[+-][0-9]{2}:[0-9]{2}"/\1+00:00"/g'
```

Do **not** "properly" convert to UTC by adding the offset to the clock instead.
The decisive reason is that these fixtures carry a **human-rendered local clock
beside the machine timestamp** — `jobs_states.json` `nextRunPolicy` reads
`"8/26/2026 5:00 AM"` and matches its row's `nextRun` wall clock exactly, and
`jobs_list.json` has schedule `localTime` values. Re-labelling keeps those two
agreeing; adding the offset to the machine clock would leave them that many
hours apart and advertise
the very offset the scrub removes. It also buys nothing (no test asserts an
absolute instant) and would trip over `token_password_grant.json`'s seven
fractional digits (`.2300016`), which a datetime round-trip silently truncates
to six.

One offset is deliberately **not** zero: the parser table in
`inventory_test.go` uses `+05:30`. That test exists to prove offsets are honoured
and half-hour ones handled; a `+00:00` input would pass even against a parser
that ignored the offset entirely.

The workers' mixed case (`vbr01-worker01` beside `Vbr01-worker02`) is preserved
deliberately: the guest-resolution tests turn on it, and a substitution that
regularised the case would leave them passing against a case-SENSITIVE match.
When recapturing, a worker name appears in exactly two places — `name` on each
`"type": "PVE"` row of `backupinfrastructure_proxies_states.json`, and each
`Preparing worker …` session name in `sessions_list.json`. Leave the
GeneralPurposeProxy and ViProxy rows in that file alone: their product-default
names are what prove the worker filter keys on `type`, not on the name.

`swagger_index.js` is the server's Swagger UI bootstrap verbatim — it carries no
hostname or identifier, so nothing needed redacting.

## Files

| File | Endpoint |
|---|---|
| `swagger_index.js` | `GET /swagger/index.js` — **unauthenticated**; the revision list |
| `token_password_grant.json` | `POST /api/oauth2/token` (`grant_type=password`) |
| `error_bad_credentials.json` | same, wrong password — **401** |
| `error_bad_api_version.json` | same, unsupported `x-api-version` — **400** |
| `serverinfo.json` | `GET /api/v1/serverInfo` |
| `license.json` | `GET /api/v1/license` — edition gate + per-workload Proxmox list |
| `jobs_list.json` | `GET /api/v1/jobs` — ⚠️ contains **no** Proxmox jobs |
| `jobs_states.json` | `GET /api/v1/jobs/states` — the real Proxmox job source |
| `backups_list.json` | `GET /api/v1/backups` |
| `backupobjects_list.json` | `GET /api/v1/backupObjects` |
| `restorepoints_list.json` | `GET /api/v1/restorePoints` |
| `sessions_list.json` | `GET /api/v1/sessions` |
| `backupinfrastructure_repositories.json` | `GET /api/v1/backupInfrastructure/repositories` |
| `backupinfrastructure_repositories_states.json` | `…/repositories/states` — capacity in float **GB** |
| `backupinfrastructure_managedservers.json` | `…/managedServers` — ⚠️ Proxmox server is **not** listed; the VBR server itself is (`isBackupServer`) |
| `backupinfrastructure_proxies.json` | `…/proxies` — ⚠️ contains **no** Proxmox workers |
| `backupinfrastructure_proxies_states.json` | `…/proxies/states` — the real Proxmox worker source |

Phase 1 exercises the first six. The rest are captured ahead of Phase 2 so the
inventory sync can be written against real shapes on day one — deliberately
committed unused rather than left in a scratch directory to rot.

## Gotchas these fixtures encode

- Veeam's published HTML reference **strips group prefixes**: the real path is
  `/api/v1/backupInfrastructure/repositories`, not `/api/v1/repositories`. Build
  paths from the server's own `swagger.json`, not the docs.
- `jobs_list.json` vs `jobs_states.json` — Proxmox jobs appear only in the
  latter. `GET /jobs/{id}` rejects them outright with
  `400 "Specify job of supported platform type."`
- `backupinfrastructure_proxies.json` vs `…_proxies_states.json` — **the same
  trap again**, and documented nowhere. The plain listing returned 2 rows on
  the live server and none of them were Proxmox; `/states` returned 5,
  including all three `"type": "PVE"` worker appliances. Assume any
  Proxmox-bearing collection has this shape until proven otherwise.
- A `PVE` proxy carries **no smbios uuid and no vmid** — only `name` and the
  Proxmox node in `hostName`. Name is therefore the only key for matching a
  worker to a guest, which is why the match is exact and case-insensitive
  rather than a prefix test: the capture holds `vbr01-worker01` beside
  `Vbr01-worker02`, and a worker's name commonly shares a prefix with the VBR
  server's own guest — here `vbr01`, which a prefix test would collide with.
- Workers report `isOnline: false` in the capture, and that is the **healthy**
  steady state — Veeam powers an appliance on for a job and off afterwards.
- The backup server's identity for guest matching is `managedServers.name`,
  the FQDN. `serverInfo.name` is the short form ("vbr01" against a guest
  named `vbr01.example.com`) and matches nothing.
- `backupobjects_list.json` has duplicate `name` values AND **duplicate `id`
  values**: 27 Proxmox rows carry only 18 distinct ids. `id` is the **guest's**
  identity within Veeam and `backupId` is what differs, so the collector folds
  the listing to one row per guest — summing `restorePointsCount`, which is
  per-backup, and taking `size` as-is because it is identical across a guest's
  rows.
- Restore points come from `/backupObjects/{id}/restorePoints`, **not** the
  bulk `restorepoints_list.json` path: the bulk listing carries no object id,
  so its rows could only be linked back by name — and a rebuilt guest reuses
  its name.
- `sessions_list.json` is dominated by `ConfigurationResynchronize` — filter
  server-side with `typeFilter`, or the poll budget is spent on noise.
- Proxmox sessions are `sessionType: "PlatformBackupJob"` +
  `platformName: "Proxmox"`; there is no Proxmox value in `ESessionType`.
- `swagger_index.js` lists revisions as `V1.3-REV2` (uppercase) in `name` but
  `/swagger/v1.3-rev2/swagger.json` in `url`. The `x-api-version` header takes
  the bare lowercase form with no `v` prefix.

## Inventory browser (hand-built)

`inventory_roots.json` (`POST /api/v1/inventory`) and `inventory_cluster01.json`
(`POST /api/v1/inventory/{hostName}`) are hand-built in the shape VBR 13.1.2
returned on 2026-11-29 with two Proxmox clusters attached, with synthetic ids
and the placeholder names throughout: nothing in them came from a capture. A
Proxmox root's `hostName` is its `clusterId`; a VM's `objectId` is
`<smbios uuid>:<vmid>`; a Node is named by the address or FQDN Veeam registered.
