-- name: CreateVeeamServer :one
INSERT INTO veeam_servers (
    name, base_url, username, password_encrypted,
    api_revision, product_version, license_edition,
    tls_fingerprint, verify_tls, enabled
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: GetVeeamServer :one
SELECT * FROM veeam_servers WHERE id = $1;

-- name: ListVeeamServers :many
SELECT * FROM veeam_servers ORDER BY created_at DESC;

-- name: UpdateVeeamServer :one
UPDATE veeam_servers
SET name = $2,
    base_url = $3,
    username = $4,
    password_encrypted = $5,
    api_revision = $6,
    product_version = $7,
    license_edition = $8,
    tls_fingerprint = $9,
    verify_tls = $10,
    enabled = $11
WHERE id = $1
RETURNING *;

-- name: DeleteVeeamServer :exec
DELETE FROM veeam_servers WHERE id = $1;

-- name: ListActiveVeeamServers :many
SELECT * FROM veeam_servers WHERE enabled = true ORDER BY created_at ASC;

-- name: SetVeeamServerSyncCompleted :exec
-- Stamps a completed sync and sets the note in one statement.
--
-- The note is usually empty, but a pass can succeed WITH a caveat — it read
-- everything and then refused to prune on an empty listing, say. Clearing the
-- error unconditionally here is what erased that caveat in the same pass that
-- raised it.
UPDATE veeam_servers
SET last_sync_at = now(),
    last_sync_error = $2
WHERE id = $1;

-- name: SetVeeamSessionsSyncedAt :exec
-- Stamps a completed SESSION poll. Separate from SetVeeamServerSyncCompleted,
-- which the inventory pass owns — last_sync_at means "the inventory was last
-- read successfully at" and a session poll cannot speak to that.
--
-- What this exists for is the watermark: see the column comment in 000094.
UPDATE veeam_servers SET sessions_synced_at = now() WHERE id = $1;

-- name: SetVeeamServerSyncError :exec
-- Deliberately does NOT touch last_sync_at. A server that has not synced in a
-- week must not report "last synced: 30 seconds ago" beside its error.
UPDATE veeam_servers
SET last_sync_error = $2
WHERE id = $1;

-- name: RefreshVeeamServerInfo :execrows
-- The inventory pass's re-read of what the connection probe stored at
-- registration. A NULL argument leaves that column as it is.
-- Pinned to the base_url the pass connected to, so a pass still running when
-- the server is re-pointed cannot write the old server's version onto the new
-- one. api_revision is deliberately absent — see its comment in 000087.
UPDATE veeam_servers
SET product_version = COALESCE(sqlc.narg(product_version), product_version),
    license_edition = COALESCE(sqlc.narg(license_edition), license_edition)
WHERE id = @id AND base_url = @base_url;

-- ---------------------------------------------------------------------------
-- Veeam clusters: what every cluster-scoped Veeam row is attributed through.
-- ---------------------------------------------------------------------------
--
-- A Veeam cluster is one Proxmox root of Veeam's inventory browser, keyed by
-- the clusterId Veeam gives it, or a placeholder carrying an old
-- veeam_platforms mapping (000168). Veeam's platformId cannot tell clusters
-- apart: it names the Proxmox plug-in, and every cluster on a server shares it.

-- name: UpsertVeeamCluster :one
-- One Proxmox root, recorded by a pass that listed it.
--
-- cluster_id is written on INSERT only, from @initial_cluster_id, which the
-- collector decides (initialVeeamClusterMapping). The ON CONFLICT branch never
-- touches it: once the row exists the mapping is the operator's, and an unmap
-- must survive every later pass, which is how cluster-scoped access is revoked.
INSERT INTO veeam_clusters (
    veeam_server_id, veeam_ref, name, cluster_id, suggested_cluster_id,
    suggestion_matches, inventory_guests, node_names, last_seen_at
)
VALUES (@veeam_server_id, @veeam_ref, @name, sqlc.narg(initial_cluster_id), sqlc.narg(suggested_cluster_id),
        @suggestion_matches, @inventory_guests, @node_names::text[], now())
ON CONFLICT (veeam_server_id, veeam_ref)
DO UPDATE SET
    name = EXCLUDED.name,
    suggested_cluster_id = EXCLUDED.suggested_cluster_id,
    suggestion_matches = EXCLUDED.suggestion_matches,
    inventory_guests = EXCLUDED.inventory_guests,
    node_names = EXCLUDED.node_names,
    last_seen_at = now()
RETURNING *;

-- name: ListVeeamClustersByServer :many
SELECT * FROM veeam_clusters WHERE veeam_server_id = $1 ORDER BY is_placeholder, name, veeam_ref;

-- name: GetVeeamCluster :one
SELECT * FROM veeam_clusters WHERE veeam_server_id = @veeam_server_id AND id = @id;

-- name: ListVeeamClustersWithCluster :many
-- Feeds the mapping UI: every Veeam cluster of the server with the Nexara
-- cluster it is attributed to and the suggested one. object_count, the guests
-- whose backups it holds, is what makes an unmapped row legible.
SELECT
    vc.id,
    vc.veeam_ref,
    vc.is_placeholder,
    vc.name,
    vc.cluster_id,
    vc.suggested_cluster_id,
    vc.suggestion_matches,
    vc.inventory_guests,
    vc.not_managed,
    vc.last_seen_at,
    c.name  AS cluster_name,
    sc.name AS suggested_cluster_name,
    (SELECT count(*) FROM veeam_backup_objects o WHERE o.veeam_cluster_ref = vc.id) AS object_count
FROM veeam_clusters vc
LEFT JOIN clusters c  ON c.id = vc.cluster_id
LEFT JOIN clusters sc ON sc.id = vc.suggested_cluster_id
WHERE vc.veeam_server_id = $1
ORDER BY vc.is_placeholder, vc.name, vc.veeam_ref;

-- name: SetVeeamClusterCluster :one
-- Attaches (or, with NULL, detaches) a Veeam cluster from a Nexara cluster:
-- the operator-confirmed mapping every cluster-scoped Veeam permission
-- resolves through. @not_managed marks a detached real row as one this
-- install does not manage; it never lands on a mapped row or a placeholder.
UPDATE veeam_clusters
SET cluster_id = sqlc.narg(cluster_id),
    not_managed = @not_managed::boolean AND sqlc.narg(cluster_id)::uuid IS NULL AND NOT is_placeholder
WHERE veeam_server_id = @veeam_server_id AND id = @id
RETURNING *;

-- name: MirrorVeeamPlaceholderMapping :exec
-- A placeholder IS an old veeam_platforms row, so mapping it writes that row
-- too: a rollback to a release that reads veeam_platforms then finds the
-- operator's latest decision, not the one in force at the upgrade.
UPDATE veeam_platforms p
SET cluster_id = vc.cluster_id
FROM veeam_clusters vc
WHERE vc.id = @id
  AND vc.is_placeholder
  AND p.veeam_server_id = vc.veeam_server_id
  AND 'platform:' || p.platform_id::text = vc.veeam_ref;

-- name: IdentifyVeeamCluster :many
-- The active Nexara clusters that may BE this Veeam cluster: the corosync name
-- matches, and every node Veeam lists is one of its nodes — by address, or by
-- an FQDN whose first label is the node's name. by_address says a node matched
-- by its address. Names alone are weak (Proxmox's defaults are "pve" and
-- pve1..3, so two unrelated clusters can share them), and the caller acts only
-- on a single answer that is confirmed by an address or by the guests.
SELECT c.id,
       EXISTS (
           SELECT 1 FROM unnest(@node_names::text[]) AS va(node_name)
           JOIN nodes n ON n.cluster_id = c.id
                       AND n.address <> ''
                       AND lower(n.address) = lower(va.node_name)
       ) AS by_address
FROM clusters c
WHERE c.is_active
  AND c.corosync_name <> ''
  AND lower(c.corosync_name) = lower(@name::text)
  AND cardinality(@node_names::text[]) > 0
  AND NOT EXISTS (
      SELECT 1 FROM unnest(@node_names::text[]) AS vn(node_name)
      WHERE NOT EXISTS (
          SELECT 1 FROM nodes n
          WHERE n.cluster_id = c.id
            AND (
                (n.address <> '' AND lower(n.address) = lower(vn.node_name))
                -- An address's first "label" is an octet, never a node name.
                OR (vn.node_name !~ '^[0-9.:\[\]]+$'
                    AND lower(n.name) = lower(split_part(vn.node_name, '.', 1)))
            )
      )
  )
ORDER BY c.id;

-- name: MatchVeeamInventoryGuests :many
-- How many of a Veeam cluster's inventory VMs each active Nexara cluster
-- holds, matched on (vmid, name). Only ever a suggestion for the operator: a
-- standby cluster mirroring VMIDs and names would win it.
SELECT v.cluster_id, count(DISTINCT g.vmid)::int AS matches
FROM jsonb_to_recordset(@guests::jsonb) AS g(vmid int, name text)
JOIN vms v ON v.vmid = g.vmid AND lower(v.name) = lower(g.name) AND v.type = 'qemu'
JOIN clusters c ON c.id = v.cluster_id AND c.is_active
GROUP BY v.cluster_id
ORDER BY matches DESC, v.cluster_id;

-- name: CountVeeamInventoryVMs :one
SELECT count(*) FROM veeam_inventory_vms WHERE veeam_cluster_ref = $1;

-- name: UpsertVeeamInventoryVMs :exec
-- One root's VMs as this pass listed them. The caller passes each vmid once
-- (an ON CONFLICT DO UPDATE may not touch one row twice), then deletes the
-- rows it did not list with DeleteStaleVeeamInventoryVMs, and refuses both on
-- an empty listing while rows are stored, as every catalog section does.
INSERT INTO veeam_inventory_vms (veeam_cluster_ref, vmid, name, smbios_uuid, last_seen_at)
SELECT @veeam_cluster_ref::uuid, l.vmid, l.name, lower(l.smbios_uuid), now()
FROM jsonb_to_recordset(@vms::jsonb) AS l(vmid int, name text, smbios_uuid text)
ON CONFLICT (veeam_cluster_ref, vmid)
DO UPDATE SET name = EXCLUDED.name, smbios_uuid = EXCLUDED.smbios_uuid, last_seen_at = now();

-- name: DeleteStaleVeeamInventoryVMs :exec
DELETE FROM veeam_inventory_vms
WHERE veeam_cluster_ref = @veeam_cluster_ref::uuid
  AND vmid <> ALL(@vmids::int[]);

-- name: DeleteVeeamInventoryOfUnlistedClusters :execrows
-- Forgets the stored VMs of a real Veeam cluster that Veeam's inventory has
-- stopped listing (the cluster was removed from VBR, or came back under a new
-- clusterId), once a grace window has passed since it was last listed. Kept,
-- a guest migrated off it would carry its name in two inventories forever, and
-- every job that backs it up would read as reaching an unknown cluster. Only
-- run in a pass whose root listing succeeded; a placeholder has no inventory.
DELETE FROM veeam_inventory_vms iv
USING veeam_clusters vc
WHERE iv.veeam_cluster_ref = vc.id
  AND vc.veeam_server_id = @veeam_server_id
  AND NOT vc.is_placeholder
  AND NOT (vc.id = ANY(@listed::uuid[]))
  AND vc.last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: ListVeeamInventorySmbios :many
-- Every smbios uuid this server's stored inventories hold, with the Veeam
-- cluster holding it. Placement uses a uuid only when exactly one does.
SELECT iv.smbios_uuid, iv.veeam_cluster_ref
FROM veeam_inventory_vms iv
JOIN veeam_clusters vc ON vc.id = iv.veeam_cluster_ref
WHERE vc.veeam_server_id = $1
  AND iv.smbios_uuid <> '';

-- name: SetVeeamBackupObjectClusters :exec
-- The Veeam cluster placeVeeamObject chose for each object that moved this
-- pass. Never NULL: placement only ever moves an object onto a cluster.
UPDATE veeam_backup_objects o
SET veeam_cluster_ref = x.ref
FROM jsonb_to_recordset(@placements::jsonb) AS x(id uuid, ref uuid)
WHERE o.veeam_server_id = @veeam_server_id
  AND o.id = x.id
  AND x.ref IS NOT NULL;

-- name: RetireVeeamPlaceholders :execrows
-- Deletes a mapped placeholder nothing points at any more. Unlike a real row
-- this is safe: Veeam never lists a placeholder, so it is never re-inserted
-- and its mapping is never decided again. An UNMAPPED one stays: it records
-- that the server's old mapping was revoked (or never made), which keeps a
-- newly discovered cluster from being mapped automatically.
DELETE FROM veeam_clusters vc
WHERE vc.veeam_server_id = $1
  AND vc.is_placeholder
  AND vc.cluster_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM veeam_backup_objects o WHERE o.veeam_cluster_ref = vc.id)
  AND NOT EXISTS (SELECT 1 FROM veeam_infrastructure i WHERE i.veeam_cluster_ref = vc.id)
  AND NOT EXISTS (SELECT 1 FROM veeam_job_clusters jc WHERE jc.veeam_cluster_ref = vc.id);

-- name: UpsertVeeamRepository :exec
INSERT INTO veeam_repositories (
    veeam_server_id, veeam_id, name, repo_type, host_name, path,
    capacity_bytes, free_bytes, used_bytes, is_online, is_out_of_date, last_seen_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())
ON CONFLICT (veeam_server_id, veeam_id)
DO UPDATE SET
    name = EXCLUDED.name,
    repo_type = EXCLUDED.repo_type,
    host_name = EXCLUDED.host_name,
    path = EXCLUDED.path,
    capacity_bytes = EXCLUDED.capacity_bytes,
    free_bytes = EXCLUDED.free_bytes,
    used_bytes = EXCLUDED.used_bytes,
    is_online = EXCLUDED.is_online,
    is_out_of_date = EXCLUDED.is_out_of_date,
    last_seen_at = now();

-- name: ListVeeamRepositoriesByServer :many
SELECT * FROM veeam_repositories WHERE veeam_server_id = $1 ORDER BY name;

-- name: DeleteStaleVeeamRepositories :exec
-- Grace-windowed, DB-clock prune (mirrors DeleteStalePBSSnapshots).
--
-- Both sides of the comparison come from now(), so a Postgres running even a
-- second behind the Nexara container cannot make rows this very pass wrote
-- look stale. The grace window absorbs a momentary non-observation on top.
DELETE FROM veeam_repositories
WHERE veeam_server_id = $1
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: InsertVeeamRepositoryMetric :exec
INSERT INTO veeam_repository_metrics (
    time, veeam_server_id, repository_veeam_id, capacity_bytes, free_bytes, used_bytes
)
VALUES (now(), $1, $2, $3, $4, $5);

-- name: GetVeeamRepositoryMetrics :many
SELECT bucket::timestamptz AS time, capacity_bytes, free_bytes, used_bytes
FROM veeam_repository_metrics_5m
WHERE veeam_server_id = $1
  AND repository_veeam_id = $2
  AND bucket >= $3
ORDER BY bucket;

-- name: UpsertVeeamJob :one
-- guests_count, guests_session_id and last_run_guests are deliberately absent
-- from the UPDATE below (SetVeeamJobGuests writes them); the run the count came
-- from is returned, so the caller counts each run once.
INSERT INTO veeam_jobs (
    veeam_server_id, veeam_id, name, job_type, workload, description,
    status, last_result, last_run, next_run, next_run_policy,
    repository_veeam_id, repository_name, objects_count, last_session_id,
    progress_percent, bottleneck, duration, processing_rate,
    processed_size, read_size, transferred_size, last_seen_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
        $16, $17, $18, $19, $20, $21, $22, now())
ON CONFLICT (veeam_server_id, veeam_id)
DO UPDATE SET
    name = EXCLUDED.name,
    job_type = EXCLUDED.job_type,
    workload = EXCLUDED.workload,
    description = EXCLUDED.description,
    status = EXCLUDED.status,
    last_result = EXCLUDED.last_result,
    last_run = EXCLUDED.last_run,
    next_run = EXCLUDED.next_run,
    next_run_policy = EXCLUDED.next_run_policy,
    repository_veeam_id = EXCLUDED.repository_veeam_id,
    repository_name = EXCLUDED.repository_name,
    objects_count = EXCLUDED.objects_count,
    last_session_id = EXCLUDED.last_session_id,
    progress_percent = EXCLUDED.progress_percent,
    bottleneck = EXCLUDED.bottleneck,
    duration = EXCLUDED.duration,
    processing_rate = EXCLUDED.processing_rate,
    processed_size = EXCLUDED.processed_size,
    read_size = EXCLUDED.read_size,
    transferred_size = EXCLUDED.transferred_size,
    last_seen_at = now()
RETURNING guests_session_id;

-- name: SetVeeamJobGuests :exec
-- How many guests the job's last finished run processed, and that run
-- (countJobGuests). Only a whole run (Success or Warning) replaces the count: a
-- failed or stopped one lists only the guests it reached, so it fills an empty
-- count if it reached any, and no count (a run Veeam no longer has) keeps the
-- one before.
--
-- last_run_guests are the lower-cased names that run's tasks carried, failed
-- guests included, which DeriveVeeamJobClusters places. A run that listed none
-- keeps the names before it.
UPDATE veeam_jobs
SET guests_count = CASE WHEN sqlc.arg('whole')::boolean THEN sqlc.narg('guests_count')
                        ELSE COALESCE(guests_count, NULLIF(sqlc.narg('guests_count'), 0)) END,
    guests_session_id = sqlc.arg('guests_session_id')::uuid,
    last_run_guests = CASE WHEN cardinality(sqlc.arg('guest_names')::text[]) > 0
                           THEN sqlc.arg('guest_names')::text[] ELSE last_run_guests END
WHERE veeam_server_id = sqlc.arg('veeam_server_id') AND veeam_id = sqlc.arg('veeam_id');

-- name: DeriveVeeamJobClusters :exec
-- Rebuilds each job's Veeam clusters. Job states carry no cluster, so this is
-- the only source, and one statement so no reader sees a job mid-replace.
--
-- @single_root is set when this pass's listing had exactly one Proxmox root:
-- every job can only have run against it. Otherwise a job reached the clusters
-- its backups' restore points belong to, and those its last counted run's
-- guests are placed in by name (the stored inventories, then the backup
-- objects). A name that places in no cluster or in several marks the job
-- clusters_unresolved, which makes controlling it a global-only action. A job
-- whose derivation comes back empty keeps what it had: a job that has not run
-- yet, or whose runs have aged out, must not drop out of a scoped view.
WITH jobs AS (
    SELECT j.veeam_id, j.last_run_guests, j.clusters_unresolved
    FROM veeam_jobs j
    WHERE j.veeam_server_id = @veeam_server_id
),
by_points AS (
    SELECT DISTINCT b.job_veeam_id AS job, o.veeam_cluster_ref AS ref
    FROM veeam_restore_points rp
    JOIN veeam_backups b
      ON b.veeam_server_id = rp.veeam_server_id AND b.veeam_id = rp.backup_id
    JOIN jobs ON jobs.veeam_id = b.job_veeam_id
    JOIN veeam_backup_objects o ON o.id = rp.backup_object_id
    WHERE rp.veeam_server_id = @veeam_server_id
      AND o.veeam_cluster_ref IS NOT NULL
),
guest_places AS (
    SELECT j.veeam_id AS job,
           COALESCE(
               (SELECT array_agg(DISTINCT iv.veeam_cluster_ref)
                  FROM veeam_inventory_vms iv
                  JOIN veeam_clusters vc ON vc.id = iv.veeam_cluster_ref
                 WHERE vc.veeam_server_id = @veeam_server_id
                   AND lower(iv.name) = g.name),
               (SELECT array_agg(DISTINCT o.veeam_cluster_ref)
                  FROM veeam_backup_objects o
                 WHERE o.veeam_server_id = @veeam_server_id
                   AND o.veeam_cluster_ref IS NOT NULL
                   AND lower(o.name) = g.name),
               '{}'::uuid[]) AS refs
    FROM jobs j
    CROSS JOIN LATERAL unnest(COALESCE(j.last_run_guests, '{}'::text[])) AS g(name)
),
evidence AS (
    SELECT jobs.veeam_id AS job, sqlc.narg(single_root)::uuid AS ref
    FROM jobs
    WHERE sqlc.narg(single_root)::uuid IS NOT NULL
    UNION
    SELECT job, ref FROM by_points
    WHERE sqlc.narg(single_root)::uuid IS NULL
    UNION
    SELECT job, refs[1] FROM guest_places
    WHERE sqlc.narg(single_root)::uuid IS NULL AND cardinality(refs) = 1
),
-- A placeholder counts only for a job with no real cluster beside it. Its
-- objects are backups no evidence could place, typically of guests deleted
-- long ago, and kept beside a real cluster they would hand the job to the
-- placeholder's cluster for as long as those restore points are retained.
derived AS (
    SELECT e.job, e.ref
    FROM evidence e
    JOIN veeam_clusters vc ON vc.id = e.ref
    WHERE NOT vc.is_placeholder
       OR NOT EXISTS (
           SELECT 1 FROM evidence e2
           JOIN veeam_clusters r ON r.id = e2.ref AND NOT r.is_placeholder
           WHERE e2.job = e.job
       )
),
unresolved AS (
    SELECT jobs.veeam_id AS job,
           (sqlc.narg(single_root)::uuid IS NULL
            AND EXISTS (SELECT 1 FROM guest_places gp
                         WHERE gp.job = jobs.veeam_id AND cardinality(gp.refs) <> 1)) AS flag,
           jobs.clusters_unresolved AS was
    FROM jobs
),
flagged AS (
    UPDATE veeam_jobs j
    SET clusters_unresolved = u.flag
    FROM unresolved u
    WHERE j.veeam_server_id = @veeam_server_id
      AND j.veeam_id = u.job
      AND u.flag IS DISTINCT FROM u.was
    RETURNING j.veeam_id
),
removed AS (
    DELETE FROM veeam_job_clusters jc
    WHERE jc.veeam_server_id = @veeam_server_id
      AND jc.job_veeam_id IN (SELECT job FROM derived)
      AND NOT EXISTS (SELECT 1 FROM derived d
                       WHERE d.job = jc.job_veeam_id AND d.ref = jc.veeam_cluster_ref)
    RETURNING jc.job_veeam_id
)
INSERT INTO veeam_job_clusters (veeam_server_id, job_veeam_id, veeam_cluster_ref)
SELECT @veeam_server_id, job, ref FROM derived
ON CONFLICT DO NOTHING;

-- name: ListVeeamJobClusterRefs :many
-- The Veeam clusters one job reached. Its runs inherit them.
SELECT veeam_cluster_ref FROM veeam_job_clusters
WHERE veeam_server_id = $1 AND job_veeam_id = $2
ORDER BY veeam_cluster_ref;

-- name: CountVeeamJobsByServer :one
-- How many jobs are stored for this server, for the empty-listing sweep guard.
--
-- Its own query rather than len(ListVeeamJobsByServer): that listing carries a
-- LATERAL join per row to resolve the live run for the API, which is pure
-- waste when the caller only wants a count — and it coupled the collector's
-- refusal-to-prune guard to a presentation concern that has no business
-- influencing it.
SELECT count(*) FROM veeam_jobs WHERE veeam_server_id = $1;

-- name: ListVeeamJobsByServer :many
-- Carries the job's LIVE run alongside its stored state.
--
-- veeam_jobs.status is refreshed by the inventory pass, which runs every few
-- minutes; sessions are polled every 60s and job control writes one the
-- instant an operator starts a job. Reading "is a run in flight" from status
-- alone therefore left a job unstoppable from the jobs table for a whole
-- inventory interval after the operator started it — the button that would
-- undo the thing they just did was the one missing.
--
-- Derived rather than written: veeam_jobs still mirrors exactly what Veeam
-- reports, and this reads Veeam's own session data instead of patching a
-- status the server has not confirmed.
--
-- Non-terminal is anything but Stopped. ESessionState has twelve values and
-- only that one is final — the rest include WaitingRepository, WaitingSlot and
-- Idle, which are precisely the states a stuck run sits in and the ones an
-- operator most wants to kill. A session wedged in one of them after the poll
-- stopped shows a Stop that answers 409 "not currently running", which is a
-- better answer than no button.
--
-- veeam_cluster_refs are the Veeam clusters the job reached, which is what the
-- caller scopes it by.
SELECT j.*,
       COALESCE(s.veeam_id::text, '')::text AS running_session_id,
       COALESCE(s.state, '')::text          AS running_session_state,
       ARRAY(SELECT jc.veeam_cluster_ref FROM veeam_job_clusters jc
              WHERE jc.veeam_server_id = j.veeam_server_id
                AND jc.job_veeam_id = j.veeam_id
              ORDER BY jc.veeam_cluster_ref)::uuid[] AS veeam_cluster_refs
FROM veeam_jobs j
LEFT JOIN LATERAL (
    SELECT veeam_id, state
    FROM veeam_sessions
    WHERE veeam_server_id = j.veeam_server_id
      AND job_veeam_id = j.veeam_id
      AND state <> 'Stopped'
      AND state <> ''
    ORDER BY creation_time DESC
    LIMIT 1
) s ON true
WHERE j.veeam_server_id = $1
ORDER BY j.name;

-- name: DeleteStaleVeeamJobs :exec
-- Grace-windowed, DB-clock prune (mirrors DeleteStalePBSSnapshots).
--
-- Both sides of the comparison come from now(), so a Postgres running even a
-- second behind the Nexara container cannot make rows this very pass wrote
-- look stale. The grace window absorbs a momentary non-observation on top.
DELETE FROM veeam_jobs
WHERE veeam_server_id = $1
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: UpsertVeeamBackupObject :one
INSERT INTO veeam_backup_objects (
    veeam_server_id, veeam_object_id, smbios_uuid, platform_id, name,
    object_type, backup_ref, restore_points_count, size_bytes, last_run_failed, last_seen_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now())
ON CONFLICT (veeam_server_id, veeam_object_id)
DO UPDATE SET
    smbios_uuid = EXCLUDED.smbios_uuid,
    platform_id = EXCLUDED.platform_id,
    name = EXCLUDED.name,
    object_type = EXCLUDED.object_type,
    backup_ref = EXCLUDED.backup_ref,
    restore_points_count = EXCLUDED.restore_points_count,
    size_bytes = EXCLUDED.size_bytes,
    last_run_failed = EXCLUDED.last_run_failed,
    last_seen_at = now()
RETURNING *;

-- name: ListVeeamBackupObjectsByServer :many
SELECT * FROM veeam_backup_objects WHERE veeam_server_id = $1 ORDER BY name;

-- name: DeleteStaleVeeamBackupObjects :exec
-- Grace-windowed, DB-clock prune (mirrors DeleteStalePBSSnapshots).
--
-- Both sides of the comparison come from now(), so a Postgres running even a
-- second behind the Nexara container cannot make rows this very pass wrote
-- look stale. The grace window absorbs a momentary non-observation on top.
DELETE FROM veeam_backup_objects
WHERE veeam_server_id = $1
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: UpsertVeeamBackup :exec
-- One of Veeam's backups, for the name a restore point's backup_id resolves to,
-- and the job that wrote it, which is how a job learns its clusters.
INSERT INTO veeam_backups (veeam_server_id, veeam_id, name, repository_name, job_veeam_id, last_seen_at)
VALUES (@veeam_server_id, @veeam_id, @name, @repository_name, sqlc.narg(job_veeam_id), now())
ON CONFLICT (veeam_server_id, veeam_id)
DO UPDATE SET
    name = EXCLUDED.name,
    repository_name = EXCLUDED.repository_name,
    job_veeam_id = EXCLUDED.job_veeam_id,
    last_seen_at = now();

-- name: CountVeeamBackupsByServer :one
SELECT count(*) FROM veeam_backups WHERE veeam_server_id = $1;

-- name: DeleteStaleVeeamBackups :exec
-- Grace-windowed on the DB clock, as DeleteStaleVeeamBackupObjects.
DELETE FROM veeam_backups
WHERE veeam_server_id = $1
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: UpsertVeeamRestorePoint :exec
INSERT INTO veeam_restore_points (
    veeam_server_id, backup_object_id, veeam_id, name, point_type,
    malware_status, guest_os_family, creation_time, size_bytes,
    backup_id, session_id, backup_file_id, supports_flr, last_seen_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now())
ON CONFLICT (veeam_server_id, veeam_id)
DO UPDATE SET
    backup_object_id = EXCLUDED.backup_object_id,
    name = EXCLUDED.name,
    point_type = EXCLUDED.point_type,
    malware_status = EXCLUDED.malware_status,
    guest_os_family = EXCLUDED.guest_os_family,
    creation_time = EXCLUDED.creation_time,
    size_bytes = EXCLUDED.size_bytes,
    backup_id = EXCLUDED.backup_id,
    session_id = EXCLUDED.session_id,
    backup_file_id = EXCLUDED.backup_file_id,
    supports_flr = EXCLUDED.supports_flr,
    last_seen_at = now();

-- name: ListVeeamRestorePointsByObject :many
SELECT * FROM veeam_restore_points
WHERE backup_object_id = $1
ORDER BY creation_time DESC;

-- name: PruneVeeamRestorePoints :exec
-- Prunes on last_seen_at, NEVER on creation_time: a restore point Veeam still
-- holds must not disappear from Nexara because it is old, or every RPO and
-- coverage figure derived from it silently becomes wrong. This deletes only
-- rows Veeam has stopped reporting.
DELETE FROM veeam_restore_points
WHERE veeam_server_id = $1
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: UpsertVeeamSession :exec
-- nexara_initiated is absent from the UPDATE below: it is set once by the
-- handler that started or stopped the job and must survive every later poll
-- of that session.
INSERT INTO veeam_sessions (
    veeam_server_id, veeam_id, job_veeam_id, name, session_type,
    platform_name, platform_id, state, result, result_message, is_canceled,
    algorithm, bottleneck, duration, processing_rate,
    processed_size, read_size, transferred_size, progress_percent,
    creation_time, end_time, initiated_by, last_seen_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
        $16, $17, $18, $19, $20, $21, $22, now())
ON CONFLICT (veeam_server_id, veeam_id)
DO UPDATE SET
    job_veeam_id = EXCLUDED.job_veeam_id,
    name = EXCLUDED.name,
    session_type = EXCLUDED.session_type,
    platform_name = EXCLUDED.platform_name,
    platform_id = EXCLUDED.platform_id,
    state = EXCLUDED.state,
    result = EXCLUDED.result,
    result_message = EXCLUDED.result_message,
    is_canceled = EXCLUDED.is_canceled,
    algorithm = EXCLUDED.algorithm,
    bottleneck = EXCLUDED.bottleneck,
    duration = EXCLUDED.duration,
    processing_rate = EXCLUDED.processing_rate,
    processed_size = EXCLUDED.processed_size,
    read_size = EXCLUDED.read_size,
    transferred_size = EXCLUDED.transferred_size,
    progress_percent = EXCLUDED.progress_percent,
    creation_time = EXCLUDED.creation_time,
    end_time = EXCLUDED.end_time,
    initiated_by = EXCLUDED.initiated_by,
    last_seen_at = now();

-- name: GetVeeamSessionWatermark :one
-- The newest session already stored, used as the createdAfterFilter for the
-- next poll.
--
-- The newest ROW rather than MAX(creation_time): an aggregate over an empty
-- table is SQL NULL, which sqlc types as interface{} and pgx cannot scan into
-- a time. Reading the row instead returns pgx.ErrNoRows on an empty table,
-- which is an explicit "first sync" the caller handles — and it is served
-- straight off idx_veeam_sessions_server_time.
SELECT creation_time FROM veeam_sessions
WHERE veeam_server_id = $1
ORDER BY creation_time DESC
LIMIT 1;

-- name: ListVeeamUnfinishedSessions :many
-- The stored runs that have not reached a terminal state, newest first.
--
-- Deliberately the SAME predicate as the live-run LATERAL in
-- ListVeeamJobsByServer: these are exactly the rows that paint a job
-- "Running", so re-reading precisely this set is what stops one being painted
-- from a row the poll can no longer reach. If that predicate ever changes,
-- this one changes with it.
--
-- Bounded by the caller. A backlog larger than the limit converges over
-- successive passes, newest first, because a run from ten minutes ago is the
-- one an operator is looking at.
SELECT veeam_id FROM veeam_sessions
WHERE veeam_server_id = $1
  AND state <> 'Stopped'
  AND state <> ''
ORDER BY creation_time DESC
LIMIT $2;

-- name: DeleteVeeamSession :exec
-- Drops one session the upstream server no longer has.
--
-- Only ever called when GET /sessions/{id} ITSELF answered 404. A non-terminal
-- row Veeam has forgotten can never reach a terminal state on its own, and
-- leaving it is what pins a job to "Running" forever — so the mirror drops it.
--
-- Unlike the sweeps beside it this has NO grace window, because it needs none:
-- a sweep infers absence from a row missing out of a listing, where one
-- non-observation is indistinguishable from a hiccup, while this is VBR
-- answering a direct question about one id. What carries the weight instead is
-- the caller's classification — see veeam.ErrSessionNotFound, which exists
-- precisely so a 404 raised anywhere else on the way cannot reach here.
--
-- Nothing references veeam_sessions by foreign key; veeam_jobs.last_session_id
-- and veeam_restore_points.session_id carry Veeam's own UUID, not a row id.
DELETE FROM veeam_sessions
WHERE veeam_server_id = $1 AND veeam_id = $2;

-- name: ListVeeamSessionsByServer :many
-- Scoped in SQL, not in Go, because of the LIMIT: filtering after the limit
-- would take the newest N rows server-wide and then discard the ones the
-- caller cannot see, so a busy cluster's runs would crowd out a quiet
-- cluster's entirely and the caller would see an empty list.
--
-- A NULL veeam_cluster_refs means "no restriction" (a global holder). A
-- non-NULL array keeps a run whose job reached ANY of those Veeam clusters and
-- drops a run whose job reached none at all — an unattributable run could
-- belong to any cluster, so it is global-only. pgx sends a nil slice as NULL
-- and a non-nil empty slice as '{}', and that distinction is what makes both
-- cases work. The run's own refs come back so the caller's re-check after the
-- LIMIT applies this same rule, never a stricter one.
--
-- A job_veeam_id restricts the listing to that job's runs, before the LIMIT for
-- the reason above: a job that runs rarely would otherwise have no run among a
-- busy server's newest few hundred. NULL is every run. It is served by
-- idx_veeam_sessions_job.
SELECT s.*,
       ARRAY(SELECT jc.veeam_cluster_ref FROM veeam_job_clusters jc
              WHERE jc.veeam_server_id = s.veeam_server_id
                AND jc.job_veeam_id = s.job_veeam_id
              ORDER BY jc.veeam_cluster_ref)::uuid[] AS veeam_cluster_refs,
       -- A job Veeam no longer has keeps its clusters but not its flag, so
       -- its runs read as unresolved: their messages stay with global holders.
       COALESCE((SELECT j.clusters_unresolved FROM veeam_jobs j
                  WHERE j.veeam_server_id = s.veeam_server_id
                    AND j.veeam_id = s.job_veeam_id), true)::boolean AS job_clusters_unresolved
FROM veeam_sessions s
WHERE s.veeam_server_id = $1
  AND (
    sqlc.narg(veeam_cluster_refs)::uuid[] IS NULL
    OR EXISTS (
        SELECT 1 FROM veeam_job_clusters jc
        WHERE jc.veeam_server_id = s.veeam_server_id
          AND jc.job_veeam_id = s.job_veeam_id
          AND jc.veeam_cluster_ref = ANY(sqlc.narg(veeam_cluster_refs)::uuid[])
    )
  )
  AND (sqlc.narg(job_veeam_id)::uuid IS NULL OR s.job_veeam_id = sqlc.narg(job_veeam_id)::uuid)
ORDER BY s.creation_time DESC
LIMIT sqlc.arg(row_limit);

-- name: PruneVeeamSessions :exec
-- Sessions are historical events and Veeam keeps tens of thousands of them, so
-- this DOES prune on creation_time: Nexara mirrors a bounded recent window by
-- design rather than the server's full history.
DELETE FROM veeam_sessions
WHERE veeam_server_id = $1 AND creation_time < $2;

-- ---------------------------------------------------------------------------
-- Phase 3: platform mapping and guest correlation.
-- ---------------------------------------------------------------------------

-- CorrelateVeeamBackupObjects resolves every backup object on one server to a
-- (cluster_id, vmid) guest, in one statement.
--
-- One statement, not a reset-then-match sequence, on purpose: clearing every
-- correlation and rebuilding it would leave a window — however brief — in
-- which the coverage view reports every guest unprotected. In a backup product
-- that is the single worst thing a transient state can say, so the new value
-- is computed and written atomically instead.
--
-- Tiers, in order:
--
--   smbios — the guest's smbios1 uuid equals the one Veeam's objectId carries
--            (veeam.BackupObject.SMBIOSUUID). Deterministic.
--   name   — a single QEMU guest in the mapped cluster carries that name AND
--            the collector has affirmatively recorded that the guest has no
--            SMBIOS uuid (a guest_smbios row with an empty smbios_uuid). Low
--            confidence, and flagged as such.
--
--            That second condition is load-bearing, and it is a positive
--            requirement rather than the absence of a row on purpose. Three
--            states have to be told apart:
--
--              guest has a uuid          → the smbios tier is the only tier.
--                A cached uuid the tier did not match is not an unknown, it
--                is a positive MISMATCH — commonly a host rebuilt in place,
--                which keeps its name, gets a new uuid, and leaves Veeam
--                holding the replaced machine's backup under the old one.
--                Name-matching there reports the replacement as protected by
--                a backup of the machine it replaced, the single failure this
--                whole design exists to prevent.
--              guest has no uuid         → nothing deterministic exists, so a
--                flagged name match is the best honest answer.
--              guest not yet scanned     → we do not know which of the two it
--                is, and must say so. Requiring the affirmative record is
--                what stops a platform mapped seconds ago — before the SMBIOS
--                pass has visited its cluster — from name-matching every
--                object it has, orphans included.
--
--            An AMBIGUOUS name (two guests, which the lab already has)
--            resolves to nothing rather than to whichever row sorted first.
--   none   — unresolved. Either the object's Veeam cluster is not mapped to a
--            cluster yet (or the object has none), or the object is orphaned:
--            its guest no longer exists in the form that was backed up. That is
--            a feature, not a gap — see the orphaned-objects listing.
--
-- Rows an operator has mapped by hand (match_method 'manual') are excluded
-- entirely, and the final predicate skips rows whose resolution has not
-- changed so a quiet pass does not churn updated_at on every object.
-- name: CorrelateVeeamBackupObjects :execrows
WITH candidate AS (
    SELECT
        o.id,
        o.name,
        lower(o.smbios_uuid) AS smbios_uuid,
        vc.cluster_id
    FROM veeam_backup_objects o
    -- The object's Veeam cluster is the only place it can belong: one Proxmox
    -- cluster as Veeam's inventory knows it, or a placeholder carrying an old
    -- platform mapping. Correlation never looks outside it.
    LEFT JOIN veeam_clusters vc ON vc.id = o.veeam_cluster_ref
    WHERE o.veeam_server_id = $1
      -- Manual mappings are exempt — that is what makes an operator's
      -- decision stick — EXCEPT when the pin has become a lie. A stale pin
      -- re-enters automatic resolution here, in the same atomic statement, so
      -- there is never a moment where it is neither pinned nor resolved.
      --
      -- Three ways a pin goes stale, and each of them is a wrong answer that
      -- nothing else would ever correct:
      AND (
          o.match_method <> 'manual'
          -- The Veeam cluster is no longer mapped to a cluster. Unmapping is
          -- how an operator REVOKES cluster-scoped visibility of a server's
          -- data, and a pin that kept its cluster_id would go on feeding the
          -- coverage view and the VM detail card of a viewer whose grant was
          -- withdrawn.
          OR vc.cluster_id IS NULL
          -- The pin names a different cluster than the object's Veeam cluster
          -- does. Its objects cannot belong anywhere else; this catches a Veeam
          -- cluster remapped, or an object moved, underneath an existing pin.
          OR o.cluster_id IS DISTINCT FROM vc.cluster_id
          -- The guest holding that VMID is not the guest that was pinned.
          -- Proxmox reuses a VMID once its guest is destroyed, and without
          -- this the replacement silently inherits the old machine's restore
          -- points and reports as protected. Only fires on a genuine identity
          -- change: a churned guest row keeps its guest_smbios entry, and a
          -- rename does not touch the uuid.
          OR EXISTS (
              SELECT 1 FROM guest_smbios g
              WHERE g.cluster_id  = o.cluster_id
                AND g.vmid        = o.vmid
                AND g.smbios_uuid <> ''
                AND o.manual_guest_key <> ''
                AND g.smbios_uuid <> o.manual_guest_key
          )
      )
),
by_smbios AS (
    -- Grouped with the same "exactly one" rule the name tier uses. The uuid is
    -- supposed to be unique within a cluster, but nothing in Proxmox enforces
    -- it — smbios1 is operator-settable, and a guest built by copying another
    -- one's config carries its uuid. Two guests holding the same uuid makes
    -- the deterministic key non-deterministic, and without the HAVING the
    -- UPDATE below would silently pick whichever row the planner handed it.
    -- Resolving to nothing surfaces the object as needing a manual mapping,
    -- which is the honest answer.
    SELECT c.id, c.cluster_id, min(g.vmid) AS vmid
    FROM candidate c
    JOIN guest_smbios g
      ON g.cluster_id  = c.cluster_id
     AND g.smbios_uuid = c.smbios_uuid
    WHERE c.smbios_uuid <> ''
    GROUP BY c.id, c.cluster_id
    HAVING count(*) = 1
),
by_name AS (
    SELECT c.id, c.cluster_id, min(v.vmid) AS vmid
    FROM candidate c
    JOIN vms v
      ON v.cluster_id = c.cluster_id
     AND lower(v.name) = lower(c.name)
     AND v.type = 'qemu'
    -- The affirmative "this guest has no SMBIOS uuid" record. An inner join,
    -- so a guest the collector has never scanned is excluded rather than
    -- treated as uuid-less.
    JOIN guest_smbios gn
      ON gn.cluster_id = v.cluster_id
     AND gn.vmid = v.vmid
     AND gn.smbios_uuid = ''
    WHERE NOT EXISTS (SELECT 1 FROM by_smbios s WHERE s.id = c.id)
    GROUP BY c.id, c.cluster_id
    HAVING count(*) = 1
),
resolved AS (
    SELECT
        c.id,
        COALESCE(s.cluster_id, n.cluster_id) AS cluster_id,
        COALESCE(s.vmid, n.vmid)             AS vmid,
        CASE
            WHEN s.id IS NOT NULL THEN 'smbios'
            WHEN n.id IS NOT NULL THEN 'name'
            ELSE 'none'
        END                                  AS match_method
    FROM candidate c
    LEFT JOIN by_smbios s ON s.id = c.id
    LEFT JOIN by_name   n ON n.id = c.id
)
UPDATE veeam_backup_objects o
SET cluster_id   = r.cluster_id,
    vmid         = r.vmid,
    match_method = r.match_method
FROM resolved r
WHERE o.id = r.id
  AND (o.cluster_id   IS DISTINCT FROM r.cluster_id
    OR o.vmid         IS DISTINCT FROM r.vmid
    OR o.match_method IS DISTINCT FROM r.match_method);

-- ---------------------------------------------------------------------------
-- Veeam's own guests on the cluster.
-- ---------------------------------------------------------------------------

-- name: UpsertVeeamInfrastructure :exec
-- cluster_id and vmid are absent from the UPDATE on purpose: they are resolved
-- by ResolveVeeamInfrastructureGuests and must survive a refresh of the state
-- fields, exactly as veeam_jobs.platform_id does.
INSERT INTO veeam_infrastructure (
    veeam_server_id, veeam_ref, role, name, host_name, is_disabled, is_online, last_seen_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, now())
ON CONFLICT (veeam_server_id, veeam_ref)
DO UPDATE SET
    role         = EXCLUDED.role,
    name         = EXCLUDED.name,
    host_name    = EXCLUDED.host_name,
    is_disabled  = EXCLUDED.is_disabled,
    is_online    = EXCLUDED.is_online,
    last_seen_at = now();

-- name: ListVeeamInfrastructureByServer :many
SELECT
    i.id,
    i.veeam_ref,
    i.role,
    i.name,
    i.host_name,
    i.is_disabled,
    i.is_online,
    i.cluster_id,
    i.vmid,
    i.last_seen_at,
    c.name AS cluster_name,
    v.name AS guest_name
FROM veeam_infrastructure i
LEFT JOIN clusters c ON c.id = i.cluster_id
-- The guest is joined at read time on the stable (cluster_id, vmid) identity,
-- never held as a foreign key: the collector re-mints a guest row's UUID on
-- churn. A NULL guest_name means the row resolved to a guest that is mid-churn
-- or gone, which the UI renders as an unlinked name.
LEFT JOIN vms v ON v.cluster_id = i.cluster_id AND v.vmid = i.vmid
WHERE i.veeam_server_id = $1
ORDER BY i.role, i.name;

-- ListVeeamInfrastructureGuestsForCluster is the eligibility feed: which
-- guests on one cluster belong to the Veeam deployment rather than to the
-- workload it protects.
-- name: ListVeeamInfrastructureGuestsForCluster :many
-- Both casts are for sqlc's benefit, not Postgres's: the columns are nullable
-- on the table, so without them callers would handle a pgtype.UUID argument
-- and a pgtype.Int4 result that the WHERE clause already guarantees are set.
-- ORDER BY role as well as vmid, because DISTINCT is on the PAIR and one
-- guest can legitimately hold both roles — the VBR server fills a proxy role
-- itself, and both rows resolve to the same guest by name. Without the second
-- key the reported reason flips between requests. 'backup_server' sorts first
-- and is the more specific fact, which is the one worth showing.
SELECT DISTINCT i.vmid::int AS vmid, i.role
FROM veeam_infrastructure i
WHERE i.cluster_id = @cluster_id::uuid
  AND i.vmid IS NOT NULL
ORDER BY vmid, role;

-- DeleteStaleVeeamInfrastructure prunes rows Veeam has stopped reporting.
--
-- An ordinary grace-windowed sweep, deliberately WITHOUT the empty-listing
-- refusal the catalog sections use. Those guard against VBR's REST service
-- answering before its backup service has loaded the backup catalog; proxies
-- and managed servers are configuration, not catalog, and are not subject to
-- that window. The trade the refusal would make is also the wrong way round
-- here: a spurious empty read costs one interval of a few worker VMs showing
-- as unprotected, while refusing forever means a decommissioned worker stays
-- excluded from coverage permanently and invisibly.
-- Scoped to the roles whose listing was actually READ this pass. The two
-- roles come from two different endpoints, and a caller whose rights stop at
-- the backup catalog can read one and not the other — without the filter,
-- three consecutive failures of the managed-server listing would age the
-- backup server out of the table and put its guest back into the coverage
-- report as a false alarm, with a clean last_sync_at and nothing to explain
-- it. The list must be non-nil: pgx encodes nil as SQL NULL, and
-- role = ANY(NULL) is NULL, which would delete nothing at all.
-- name: DeleteStaleVeeamInfrastructure :exec
DELETE FROM veeam_infrastructure
WHERE veeam_server_id = $1
  AND role = ANY(@roles::text[])
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: ResolveVeeamInfrastructureClusters :execrows
-- Ties each worker appliance to the Veeam cluster whose inventory lists the
-- node it runs on (a PVE proxy's hostName is a Node name there, as Veeam
-- registered it). Only a unique answer is taken, and nothing is cleared: a
-- worker whose node no root names keeps the reference it had, so one failed
-- listing cannot put Veeam's own guests back into coverage as unprotected or
-- let DRS move them.
WITH candidate AS (
    SELECT i.id,
           (SELECT array_agg(vc.id) FROM veeam_clusters vc
             WHERE vc.veeam_server_id = i.veeam_server_id
               AND NOT vc.is_placeholder
               AND lower(i.host_name) = ANY(vc.node_names)) AS refs
    FROM veeam_infrastructure i
    WHERE i.veeam_server_id = $1
      AND i.role = 'worker'
      AND i.host_name <> ''
)
UPDATE veeam_infrastructure i
SET veeam_cluster_ref = c.refs[1]
FROM candidate c
WHERE i.id = c.id
  AND cardinality(c.refs) = 1
  AND i.veeam_cluster_ref IS DISTINCT FROM c.refs[1];

-- ResolveVeeamInfrastructureGuests matches each row to a Proxmox guest.
--
-- Name is the only key there is: neither the proxy state model nor the
-- managed-server model carries an smbios uuid or a vmid. So the match is
-- exact and case-insensitive (the capture carries "vbr01-worker01" beside
-- "Vbr01-worker02"), never a prefix or substring test — a worker's name
-- commonly shares a prefix with the VBR server's own guest, and would with
-- any unrelated guest an operator happened to name that way.
--
-- A worker tied to a Veeam cluster (ResolveVeeamInfrastructureClusters) is
-- looked for in that cluster's Nexara cluster only, and not at all while it is
-- unmapped. Any other row — the VBR server, or a worker whose node no root
-- names — is looked for across every cluster this server has a mapped Veeam
-- cluster on. Either way the match must be UNIQUE: two guests sharing the
-- name means the key does not identify one, and excluding a guest from
-- coverage on a coin flip would hide a real machine's lack of backups.
-- name: ResolveVeeamInfrastructureGuests :execrows
WITH candidate AS (
    SELECT i.id, lower(i.name) AS name,
           i.veeam_cluster_ref IS NOT NULL AS tied,
           (SELECT vc.cluster_id FROM veeam_clusters vc WHERE vc.id = i.veeam_cluster_ref) AS tied_cluster
    FROM veeam_infrastructure i
    WHERE i.veeam_server_id = $1
      -- vms.name is NOT NULL DEFAULT '', so a blank name here would match
      -- every unnamed guest — and where exactly one exists, silently exclude
      -- a real machine from coverage. The deterministic tier of
      -- CorrelateVeeamBackupObjects guards its key the same way.
      AND i.name <> ''
),
resolved AS (
    -- The aggregate always yields exactly one row, so a bare CROSS JOIN
    -- LATERAL keeps every candidate — including the ones that matched
    -- nothing, whose stale resolution must be cleared rather than left.
    SELECT
        c.id,
        CASE WHEN m.matches = 1 THEN m.cluster_id END AS cluster_id,
        CASE WHEN m.matches = 1 THEN m.vmid       END AS vmid
    FROM candidate c
    CROSS JOIN LATERAL (
        SELECT (array_agg(v.cluster_id))[1] AS cluster_id,
               (array_agg(v.vmid))[1]       AS vmid,
               count(*)                     AS matches
        FROM vms v
        WHERE lower(v.name) = c.name
          AND v.type = 'qemu'
          AND CASE
                WHEN c.tied THEN v.cluster_id = c.tied_cluster
                -- EXISTS rather than a join: a Veeam server can map several
                -- Veeam clusters onto ONE cluster, and joining would then count
                -- the same guest twice and fail the uniqueness test for no reason.
                ELSE EXISTS (
                    SELECT 1 FROM veeam_clusters vc
                    WHERE vc.veeam_server_id = $1 AND vc.cluster_id = v.cluster_id
                )
              END
    ) m
)
UPDATE veeam_infrastructure i
SET cluster_id = r.cluster_id,
    vmid       = r.vmid
FROM resolved r
WHERE i.id = r.id
  AND (i.cluster_id IS DISTINCT FROM r.cluster_id
    OR i.vmid       IS DISTINCT FROM r.vmid);

-- ---------------------------------------------------------------------------
-- Coverage: what Veeam protection a cluster's guests actually have.
-- ---------------------------------------------------------------------------

-- ListVeeamGuestProtectionForCluster is one row per correlated GUEST, not per
-- backup object.
--
-- The collector folds Veeam's (guest × backup) listing to one object per
-- Veeam id, and a guest can still have several: VBR 13.2 files the backups
-- made after an upgrade under a second object, and two Veeam servers protecting
-- the same cluster each contribute their own. Without the GROUP BY the guest
-- is reported twice, each row carrying a fraction of its restore points and a
-- different "latest backup". RPO is MAX(creation_time) across all of them and
-- the count is their sum.
--
-- The restore points themselves DO span every backup the guest appears in:
-- /backupObjects/{id}/restorePoints returns an object's points across all of
-- them, and they hang off its folded object.
-- name: ListVeeamGuestProtectionForCluster :many
WITH obj AS (
    SELECT o.id, o.vmid, o.match_method, o.last_run_failed
    FROM veeam_backup_objects o
    WHERE o.cluster_id = @cluster_id::uuid
      AND o.vmid IS NOT NULL
),
newest AS (
    -- The guest's most recent point across every backup it appears in. Its
    -- malware verdict is the one worth surfacing: an old "Suspicious" that a
    -- later clean backup superseded is history, not a live finding.
    SELECT DISTINCT ON (obj.vmid)
           obj.vmid, rp.creation_time, rp.malware_status
    FROM obj
    JOIN veeam_restore_points rp ON rp.backup_object_id = obj.id
    ORDER BY obj.vmid, rp.creation_time DESC
),
totals AS (
    -- LEFT JOIN, so a guest whose backup object exists but whose points have
    -- all been pruned still appears — with zero. "Veeam knows about this
    -- guest and can restore nothing" is a worse state than never having been
    -- backed up, and it must not be invisible.
    SELECT obj.vmid,
           count(rp.id)                    AS restore_point_count,
           COALESCE(sum(rp.size_bytes), 0) AS restore_point_bytes
    FROM obj
    LEFT JOIN veeam_restore_points rp ON rp.backup_object_id = obj.id
    GROUP BY obj.vmid
)
SELECT
    t.vmid::int                             AS vmid,
    n.creation_time                         AS latest_restore_point,
    COALESCE(n.malware_status, '')::text    AS latest_malware_status,
    t.restore_point_count::bigint           AS restore_point_count,
    t.restore_point_bytes::bigint           AS restore_point_bytes,
    -- The strongest tier that resolved any of this guest's objects: an
    -- operator's own mapping outranks a deterministic match, which outranks a
    -- name guess. Reporting the weakest would flag a guest as low-confidence
    -- on the strength of one stale object.
    (SELECT o2.match_method FROM obj o2
      WHERE o2.vmid = t.vmid
      ORDER BY CASE o2.match_method
                 WHEN 'manual' THEN 0
                 WHEN 'smbios' THEN 1
                 WHEN 'name'   THEN 2
                 ELSE 3
               END
      LIMIT 1)::text                        AS match_method,
    EXISTS (SELECT 1 FROM obj o3 WHERE o3.vmid = t.vmid AND o3.last_run_failed) AS last_run_failed
FROM totals t
LEFT JOIN newest n ON n.vmid = t.vmid
ORDER BY t.vmid;

-- ListVeeamOrphanedObjects returns backup objects whose Veeam cluster IS
-- mapped to a cluster but which resolve to no guest on it.
--
-- Not an edge case, a feature. These are restore points consuming repository
-- space for machines that no longer exist in the form that was backed up — a
-- deleted guest, a template whose name was reused under a new uuid, a host
-- rebuilt in place. The Veeam console does not call them out, and a coverage
-- view built on name matching would instead report the rebuilt host as
-- protected by its predecessor's backup.
--
-- Objects whose Veeam cluster is UNMAPPED are deliberately excluded: nothing
-- is known about where they should live, so calling them orphaned would blame
-- the operator's missing mapping on the data. So are objects whose smbios uuid
-- that cluster's inventory still lists: the guest exists, and Nexara has only
-- not scanned it yet (the SMBIOS pass runs on its own cadence after a mapping).
-- name: ListVeeamOrphanedObjects :many
--
-- The CTEs exist for two reasons. sqlc types a bare scalar subquery as
-- interface{}, and types an AGGREGATE — including through a LATERAL — as NOT
-- NULL, which for max() over an orphan whose restore points have all been
-- pruned means a NULL scanned into a time.Time: a 500 at runtime rather than
-- an error at build time. A plain column reached through a LEFT JOIN to a CTE
-- is typed nullable, correctly.
--
-- They are also CORRELATED to the orphan set rather than to the whole server.
-- Filtering only on veeam_server_id would compute a DISTINCT ON and a GROUP BY
-- over every restore point the server holds — tens of thousands on a real
-- install — before discarding all but the handful of rows this listing
-- typically returns, on every page load.
WITH orphan AS (
    SELECT o.id, o.veeam_object_id, o.smbios_uuid, o.veeam_cluster_ref, o.name,
           o.object_type, o.restore_points_count, o.size_bytes,
           o.last_run_failed, o.last_seen_at, vc.cluster_id,
           vc.name AS veeam_cluster_name
    FROM veeam_backup_objects o
    JOIN veeam_clusters vc
      ON vc.id = o.veeam_cluster_ref
     AND vc.cluster_id IS NOT NULL
    WHERE o.veeam_server_id = $1
      AND o.match_method = 'none'
      AND NOT EXISTS (
          SELECT 1 FROM veeam_inventory_vms iv
          WHERE iv.veeam_cluster_ref = o.veeam_cluster_ref
            AND o.smbios_uuid <> ''
            AND iv.smbios_uuid = lower(o.smbios_uuid)
      )
),
newest AS (
    SELECT DISTINCT ON (rp.backup_object_id)
           rp.backup_object_id, rp.creation_time
    FROM veeam_restore_points rp
    JOIN orphan ON orphan.id = rp.backup_object_id
    ORDER BY rp.backup_object_id, rp.creation_time DESC
),
sizes AS (
    SELECT rp.backup_object_id,
           COALESCE(sum(rp.size_bytes), 0)::bigint AS restore_point_bytes
    FROM veeam_restore_points rp
    JOIN orphan ON orphan.id = rp.backup_object_id
    GROUP BY rp.backup_object_id
)
SELECT
    o.id,
    o.veeam_object_id,
    o.smbios_uuid,
    o.veeam_cluster_ref,
    o.name,
    o.object_type,
    o.restore_points_count,
    o.size_bytes,
    o.last_run_failed,
    o.last_seen_at,
    o.cluster_id,
    o.veeam_cluster_name,
    c.name AS cluster_name,
    n.creation_time                              AS latest_restore_point,
    COALESCE(sz.restore_point_bytes, 0)::bigint  AS restore_point_bytes
FROM orphan o
LEFT JOIN clusters c ON c.id = o.cluster_id
LEFT JOIN newest n   ON n.backup_object_id = o.id
LEFT JOIN sizes sz   ON sz.backup_object_id = o.id
ORDER BY o.name;

-- SetVeeamBackupObjectGuest records an operator's own mapping for one backup
-- object, or clears it back to automatic resolution.
--
-- match_method 'manual' is what makes it stick: CorrelateVeeamBackupObjects
-- exempts those rows, so no sync overwrites a human's decision — unless the
-- pin has gone stale, which that query defines and detects.
--
-- manual_guest_key captures the pinned guest's SMBIOS uuid at pin time, which
-- is what the staleness check compares against later. Taken from guest_smbios
-- here rather than passed in, so a caller cannot supply one that does not
-- match the guest they named.
-- name: SetVeeamBackupObjectGuest :one
UPDATE veeam_backup_objects
SET cluster_id   = $3,
    vmid         = $4,
    match_method = CASE WHEN $3::uuid IS NULL THEN 'none' ELSE 'manual' END,
    manual_guest_key = COALESCE(
        (SELECT g.smbios_uuid FROM guest_smbios g
          WHERE g.cluster_id = $3::uuid AND g.vmid = $4::int), '')
WHERE veeam_server_id = $1
  AND id = $2
RETURNING *;

-- name: GetVeeamBackupObject :one
-- One indexed row, so an override does not read every backup object on the
-- server to find the one it is about to change.
SELECT * FROM veeam_backup_objects WHERE veeam_server_id = $1 AND id = $2;

-- name: GetVeeamGuestProtection :one
--
-- ListVeeamGuestProtectionForCluster narrowed to one guest, for the VM detail
-- page's backup card.
--
-- Shaped as joined CTEs rather than scalar subqueries on purpose. sqlc typed
-- `(SELECT creation_time FROM newest)` as a NON-nullable time.Time, which is
-- wrong the moment a guest has no restore points — the commonest interesting
-- case here — and would have failed the scan at runtime rather than at build
-- time. A LEFT JOIN onto a CTE that may be empty types it correctly.
WITH obj AS (
    SELECT o.id, o.match_method, o.last_run_failed
    FROM veeam_backup_objects o
    WHERE o.cluster_id = @cluster_id::uuid
      AND o.vmid = @vmid::int
),
newest AS (
    -- The guest's most recent point across every backup it appears in. Its
    -- malware verdict is the one worth surfacing: an old "Suspicious" that a
    -- later clean backup superseded is history, not a live finding.
    SELECT rp.creation_time, rp.malware_status
    FROM obj
    JOIN veeam_restore_points rp ON rp.backup_object_id = obj.id
    ORDER BY rp.creation_time DESC
    LIMIT 1
),
totals AS (
    -- LEFT JOIN: a guest whose backup object exists but whose points have all
    -- been pruned must still report, with zero.
    SELECT count(rp.id)                            AS restore_point_count,
           COALESCE(sum(rp.size_bytes), 0)::bigint AS restore_point_bytes
    FROM obj
    LEFT JOIN veeam_restore_points rp ON rp.backup_object_id = obj.id
),
meta AS (
    -- Ranked so the STRONGEST tier that resolved any of the guest's objects
    -- wins: reporting the weakest would flag a guest as a low-confidence name
    -- match on the strength of one stale object.
    SELECT count(*) AS object_count,
           COALESCE(min(CASE obj.match_method
                          WHEN 'manual' THEN 0
                          WHEN 'smbios' THEN 1
                          WHEN 'name'   THEN 2
                          ELSE 3
                        END), 3)                   AS method_rank,
           COALESCE(bool_or(obj.last_run_failed), false)::boolean AS last_run_failed
    FROM obj
)
SELECT
    n.creation_time                       AS latest_restore_point,
    COALESCE(n.malware_status, '')::text  AS latest_malware_status,
    m.object_count::bigint                AS object_count,
    t.restore_point_count::bigint         AS restore_point_count,
    t.restore_point_bytes::bigint         AS restore_point_bytes,
    (CASE m.method_rank
       WHEN 0 THEN 'manual'
       WHEN 1 THEN 'smbios'
       WHEN 2 THEN 'name'
       ELSE 'none'
     END)::text                           AS match_method,
    m.last_run_failed                     AS last_run_failed
FROM meta m
-- Both always yield exactly one row (bare aggregates over a possibly-empty
-- set), so the :one contract holds even for a guest Veeam has never seen.
CROSS JOIN totals t
LEFT JOIN newest n ON true;

-- ListVeeamRestorePointsForGuest is the guest's recovery history across every
-- backup it appears in, newest first, each point with the backup it sits in.
-- A point whose backup is not (yet) listed reads an empty backup_name.
-- name: ListVeeamRestorePointsForGuest :many
SELECT
    rp.id,
    rp.veeam_id,
    rp.name,
    rp.point_type,
    rp.malware_status,
    rp.guest_os_family,
    rp.creation_time,
    rp.size_bytes,
    rp.supports_flr,
    o.name AS object_name,
    COALESCE(b.name, '')::text            AS backup_name,
    COALESCE(b.repository_name, '')::text AS repository_name
FROM veeam_restore_points rp
JOIN veeam_backup_objects o ON o.id = rp.backup_object_id
LEFT JOIN veeam_backups b
  ON b.veeam_server_id = rp.veeam_server_id
 AND b.veeam_id = rp.backup_id
WHERE o.cluster_id = @cluster_id::uuid
  AND o.vmid = @vmid::int
-- A job's point and its copy's share a creation time: the backup's name puts
-- the pair in the same order on every read, and in or out of the LIMIT together.
ORDER BY rp.creation_time DESC, b.name, rp.id
LIMIT @row_limit::int;

-- ---------------------------------------------------------------------------
-- Alerting.
-- ---------------------------------------------------------------------------

-- GetClusterVeeamRPOStats reports the WORST recovery-point age among the
-- guests on one cluster that Veeam actually protects.
--
-- Deliberately scoped to guests Veeam has a backup object for. A guest Veeam
-- was never meant to protect has no RPO, and evaluating one for it would fire
-- this alert for every unrelated VM on the cluster — the coverage report is
-- what answers "should this guest be backed up at all".
--
-- unrecoverable_count is the count of guests Veeam knows about whose restore
-- points have ALL been pruned. That state is worse than any RPO, but it has no
-- age to measure, so it rides on the alert's message rather than its number:
-- inventing an hours value for it would make every notification a lie.
-- name: GetClusterVeeamRPOStats :one
WITH guest AS (
    SELECT o.vmid, max(rp.creation_time) AS newest
    FROM veeam_backup_objects o
    LEFT JOIN veeam_restore_points rp ON rp.backup_object_id = o.id
    WHERE o.cluster_id = @cluster_id::uuid
      AND o.vmid IS NOT NULL
    GROUP BY o.vmid
),
rated AS (
    SELECT vmid, (extract(epoch FROM now() - newest) / 3600.0)::float8 AS rpo_hours
    FROM guest
    WHERE newest IS NOT NULL
)
-- Always exactly one row, so a cluster where every protected guest has lost
-- its restore points still reports rather than vanishing into ErrNoRows.
SELECT
    COALESCE((SELECT vmid FROM rated ORDER BY rpo_hours DESC LIMIT 1), 0)::int          AS worst_vmid,
    COALESCE((SELECT rpo_hours FROM rated ORDER BY rpo_hours DESC LIMIT 1), 0)::float8  AS worst_rpo_hours,
    -- Counted with the rule's own comparison. Hardcoding ">" made a >= rule
    -- on a guest sitting exactly at the threshold fire with a message reading
    -- "0 of 1 guests over threshold", which is the figure an on-call reader
    -- acts on.
    (SELECT count(*) FROM rated
      WHERE CASE WHEN @inclusive::boolean THEN rpo_hours >= @threshold_hours::float8
                 ELSE rpo_hours > @threshold_hours::float8 END)::bigint          AS over_count,
    (SELECT count(*) FROM guest WHERE newest IS NULL)::bigint                           AS unrecoverable_count,
    (SELECT count(*) FROM guest)::bigint                                                AS protected_count;

-- GetGuestVeeamRPO is the vm-scoped counterpart. protected_count is 0 when
-- Veeam has no backup object for the guest at all, which the engine reads as
-- "nothing to evaluate" rather than as an RPO of zero.
-- name: GetGuestVeeamRPO :one
WITH guest AS (
    SELECT o.id, max(rp.creation_time) AS newest
    FROM veeam_backup_objects o
    LEFT JOIN veeam_restore_points rp ON rp.backup_object_id = o.id
    WHERE o.cluster_id = @cluster_id::uuid
      AND o.vmid = @vmid::int
    GROUP BY o.id
)
SELECT
    COALESCE((SELECT (extract(epoch FROM now() - max(newest)) / 3600.0)::float8
                FROM guest WHERE newest IS NOT NULL), 0)::float8 AS rpo_hours,
    EXISTS (SELECT 1 FROM guest WHERE newest IS NOT NULL)        AS has_restore_point,
    (SELECT count(*) FROM guest)::bigint                          AS protected_count;

-- GetClusterVeeamMalwareStats reports the worst malware verdict across the
-- NEWEST restore point of each guest on a cluster.
--
-- Newest only, on purpose. Veeam records a verdict per restore point, and an
-- old "Suspicious" that a later clean backup superseded is history — alerting
-- on it would keep a resolved finding firing forever with no way to clear it.
--
-- The verdict is mapped to a number because alert rules compare numerically:
-- Clean 0, Informative 1, Suspicious 2, Infected 3, anything unrecognised 0.
-- A rule of `>= 2` catches Suspicious and worse. Note that Veeam's inline
-- encryption detection marks a LOT of points Suspicious — 76 of 172 on the
-- lab — so operators watching for confirmed findings will want `>= 3`.
-- name: GetClusterVeeamMalwareStats :one
WITH newest AS (
    SELECT DISTINCT ON (o.vmid) o.vmid, rp.malware_status
    FROM veeam_backup_objects o
    JOIN veeam_restore_points rp ON rp.backup_object_id = o.id
    WHERE o.cluster_id = @cluster_id::uuid
      AND o.vmid IS NOT NULL
    ORDER BY o.vmid, rp.creation_time DESC
),
rated AS (
    SELECT vmid, malware_status,
           CASE malware_status
             WHEN 'Infected'    THEN 3
             WHEN 'Suspicious'  THEN 2
             WHEN 'Informative' THEN 1
             ELSE 0
           END AS severity
    FROM newest
)
SELECT
    COALESCE((SELECT vmid FROM rated ORDER BY severity DESC, vmid LIMIT 1), 0)::int              AS worst_vmid,
    COALESCE((SELECT malware_status FROM rated ORDER BY severity DESC, vmid LIMIT 1), '')::text  AS worst_status,
    COALESCE((SELECT severity FROM rated ORDER BY severity DESC, vmid LIMIT 1), 0)::float8       AS worst_severity,
    (SELECT count(*) FROM rated
      WHERE CASE WHEN @inclusive::boolean THEN severity >= @threshold_severity::float8
                 ELSE severity > @threshold_severity::float8 END)::bigint                     AS over_count,
    (SELECT count(*) FROM rated)::bigint                                                          AS scanned_count;

-- GetGuestVeeamMalware is the vm-scoped counterpart of
-- GetClusterVeeamMalwareStats.
-- name: GetGuestVeeamMalware :one
WITH newest AS (
    SELECT rp.malware_status
    FROM veeam_backup_objects o
    JOIN veeam_restore_points rp ON rp.backup_object_id = o.id
    WHERE o.cluster_id = @cluster_id::uuid
      AND o.vmid = @vmid::int
    ORDER BY rp.creation_time DESC
    LIMIT 1
)
SELECT
    COALESCE((SELECT malware_status FROM newest), '')::text AS status,
    COALESCE((SELECT CASE malware_status
                       WHEN 'Infected'    THEN 3
                       WHEN 'Suspicious'  THEN 2
                       WHEN 'Informative' THEN 1
                       ELSE 0
                     END FROM newest), 0)::float8           AS severity,
    EXISTS (SELECT 1 FROM newest)                           AS scanned;

-- GetVeeamRepositoryUsageStats reports the fullest repository across every
-- Veeam server.
--
-- Global by nature: one repository holds the backups of every cluster its
-- server protects, so there is no cluster to attribute the number to.
--
-- Repositories reporting zero capacity are excluded throughout. Veeam reports
-- that for targets whose size it cannot measure — the lab's object-store
-- repository is one — and dividing by it is both a crash and a meaningless
-- 0%-full reading that would mask a real repository beside it.
-- name: GetVeeamRepositoryUsageStats :one
WITH measured AS (
    SELECT name, (used_bytes::float8 * 100.0 / capacity_bytes) AS used_percent
    FROM veeam_repositories
    WHERE capacity_bytes > 0
)
SELECT
    COALESCE((SELECT name FROM measured ORDER BY used_percent DESC LIMIT 1), '')::text        AS fullest_name,
    COALESCE((SELECT used_percent FROM measured ORDER BY used_percent DESC LIMIT 1), 0)::float8 AS fullest_percent,
    (SELECT count(*) FROM measured
      WHERE CASE WHEN @inclusive::boolean THEN used_percent >= @threshold_percent::float8
                 ELSE used_percent > @threshold_percent::float8 END)::bigint                AS over_count,
    (SELECT count(*) FROM measured)::bigint                                                    AS measured_count;

-- ---------------------------------------------------------------------------
-- Phase 4: job control.
-- ---------------------------------------------------------------------------

-- name: GetVeeamJobByVeeamID :one
-- The job a control call names, looked up by Veeam's own id.
--
-- Job control is authorized against the Veeam clusters the job reached
-- (ListVeeamJobClusterRefs). A job Nexara cannot place is global-only — the
-- same fail-closed posture the read endpoints take.
SELECT * FROM veeam_jobs WHERE veeam_server_id = $1 AND veeam_id = $2;

-- name: GetVeeamSessionByVeeamID :one
SELECT * FROM veeam_sessions WHERE veeam_server_id = $1 AND veeam_id = $2;

-- name: UpsertVeeamControlSession :exec
-- Writes the session a start or stop returned inline, immediately.
--
-- Separate from UpsertVeeamSession because of the two flag columns, which that
-- query deliberately never writes: the poll loop must not clear a flag the
-- control path set. Here they are ORed in rather than assigned, so a session
-- that was started by Nexara and later stopped by Nexara carries both, and a
-- second stop cannot un-record the first.
--
-- @nexara_initiated means Nexara started this run. @nexara_stopped means
-- Nexara asked it to stop, and is the only one veeam_job_failed suppresses
-- on — see the column comments in 000094.
--
-- last_seen_at is set from now() as usual, but nothing here should be read as
-- the session's final state: Veeam answers these calls before it has acted, so
-- state is "Starting"/"Stopping" and result is empty. The poll loop's
-- UpsertVeeamSession is what settles it.
INSERT INTO veeam_sessions (
    veeam_server_id, veeam_id, job_veeam_id, name, session_type,
    platform_name, platform_id, state, result, result_message, is_canceled,
    algorithm, bottleneck, duration, processing_rate,
    processed_size, read_size, transferred_size, progress_percent,
    creation_time, end_time, initiated_by,
    nexara_initiated, nexara_stopped, last_seen_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
        $16, $17, $18, $19, $20, $21, $22,
        @nexara_initiated::boolean, @nexara_stopped::boolean, now())
ON CONFLICT (veeam_server_id, veeam_id)
DO UPDATE SET
    job_veeam_id = EXCLUDED.job_veeam_id,
    name = EXCLUDED.name,
    session_type = EXCLUDED.session_type,
    platform_name = EXCLUDED.platform_name,
    platform_id = EXCLUDED.platform_id,
    state = EXCLUDED.state,
    result = EXCLUDED.result,
    result_message = EXCLUDED.result_message,
    is_canceled = EXCLUDED.is_canceled,
    algorithm = EXCLUDED.algorithm,
    bottleneck = EXCLUDED.bottleneck,
    duration = EXCLUDED.duration,
    processing_rate = EXCLUDED.processing_rate,
    processed_size = EXCLUDED.processed_size,
    read_size = EXCLUDED.read_size,
    transferred_size = EXCLUDED.transferred_size,
    progress_percent = EXCLUDED.progress_percent,
    creation_time = EXCLUDED.creation_time,
    end_time = EXCLUDED.end_time,
    initiated_by = EXCLUDED.initiated_by,
    nexara_initiated = veeam_sessions.nexara_initiated OR EXCLUDED.nexara_initiated,
    nexara_stopped = veeam_sessions.nexara_stopped OR EXCLUDED.nexara_stopped,
    last_seen_at = now();

-- name: MarkVeeamSessionStopped :execrows
-- Records that Nexara asked this session to stop.
--
-- POST /sessions/{id}/stop answers 200 with an empty envelope — no session
-- comes back — so unlike the job stop there is nothing to upsert, only a flag
-- to set on the row the caller named. The caller has already read that row to
-- authorize the request, so a zero rowcount here means it vanished underneath
-- a concurrent prune, not that the id was wrong.
--
-- Set-only, never cleared: this is the record that a "Failed" result may have
-- been an operator's doing, and clearing it would resurrect the false alert it
-- exists to suppress.
UPDATE veeam_sessions
SET nexara_stopped = true
WHERE veeam_server_id = $1 AND veeam_id = $2;

-- name: ResolveVeeamTaskGuests :many
-- Maps the guest NAMES a run's tasks carry to where they belong. A task session
-- carries a name and nothing else — no smbios uuid, no objectId.
--
-- Across the whole server, never just the run's own clusters: a name another
-- cluster also holds must come out ambiguous here, as it does when the job's
-- clusters are derived, or a caller who sees one cluster would be shown the
-- other cluster's guest under their own guest's name.
--
-- veeam_cluster_ref PLACES the name: the stored inventories, then the backup
-- objects. It decides which callers may see the row, so it is answered only
-- when exactly one Veeam cluster claims the name.
--
-- cluster_id/vmid LINK the name to a Nexara guest, inherited from a backup
-- object the correlation already resolved, via smbios where it could. A task
-- row linked this way is as good as the object's own link and no better.
-- Unlinked objects are left out first, so an orphan sharing a live guest's name
-- does not make that name ambiguous, and one guest appearing as several
-- objects still links once.
WITH placed AS (
    SELECT lower(iv.name) AS guest_name, iv.veeam_cluster_ref
    FROM veeam_inventory_vms iv
    JOIN veeam_clusters vc ON vc.id = iv.veeam_cluster_ref
    WHERE vc.veeam_server_id = @veeam_server_id
    UNION
    SELECT lower(o.name), o.veeam_cluster_ref
    FROM veeam_backup_objects o
    WHERE o.veeam_server_id = @veeam_server_id
      AND o.veeam_cluster_ref IS NOT NULL
),
place AS (
    SELECT p1.guest_name, p1.veeam_cluster_ref
    FROM placed p1
    WHERE NOT EXISTS (
        SELECT 1 FROM placed p2
        WHERE p2.guest_name = p1.guest_name
          AND p2.veeam_cluster_ref IS DISTINCT FROM p1.veeam_cluster_ref
    )
),
linked AS (
    SELECT DISTINCT lower(o.name) AS guest_name, o.cluster_id, o.vmid
    FROM veeam_backup_objects o
    WHERE o.veeam_server_id = @veeam_server_id
      AND o.cluster_id IS NOT NULL
      AND o.vmid IS NOT NULL
),
link AS (
    SELECT l1.guest_name, l1.cluster_id, l1.vmid
    FROM linked l1
    WHERE NOT EXISTS (
        SELECT 1 FROM linked l2
        WHERE l2.guest_name = l1.guest_name
          AND (l2.cluster_id IS DISTINCT FROM l1.cluster_id OR l2.vmid IS DISTINCT FROM l1.vmid)
    )
)
SELECT COALESCE(pl.guest_name, lk.guest_name)::text AS guest_name,
       pl.veeam_cluster_ref,
       lk.cluster_id,
       lk.vmid
FROM place pl
FULL JOIN link lk ON lk.guest_name = pl.guest_name;

-- name: GetClusterVeeamJobFailureStats :one
-- veeam_job_failed: how many of a cluster's Veeam jobs last ran badly.
--
-- A job belongs to every cluster its Veeam clusters (veeam_job_clusters) map
-- to: a failed run of a job that backs up this cluster's guests is this
-- cluster's failure, even when the job reaches another cluster too. A job with
-- no session has no last run to judge, so reading from sessions loses nothing.
--
-- "Latest run per job", not "every failed run in the window": a job that
-- failed on Tuesday and succeeded since is not failing, and counting history
-- would leave the alert firing until the failure aged out of retention.
--
-- Sessions Nexara stopped are excluded from the FAILED count but not from the
-- job set. Veeam records a cancelled run as result "Failed" with isCanceled
-- false and an empty log, so without this the alert fires every time an
-- operator stops a job from Nexara. is_canceled is deliberately not consulted
-- — it is false on exactly the rows it would need to be true on.
--
-- A stop made from the Veeam console is still indistinguishable from a
-- failure, which is why the alert copy says "failed or cancelled" rather than
-- claiming more than the data supports.
WITH latest AS (
    SELECT DISTINCT ON (s.veeam_server_id, s.job_veeam_id)
        s.job_veeam_id,
        s.name,
        s.result,
        s.nexara_stopped
    FROM veeam_sessions s
    WHERE s.job_veeam_id IS NOT NULL
      AND EXISTS (
          SELECT 1 FROM veeam_job_clusters jc
          JOIN veeam_clusters vc ON vc.id = jc.veeam_cluster_ref
          WHERE jc.veeam_server_id = s.veeam_server_id
            AND jc.job_veeam_id = s.job_veeam_id
            AND vc.cluster_id = @cluster_id::uuid
      )
    ORDER BY s.veeam_server_id, s.job_veeam_id, s.creation_time DESC
),
failed AS (
    SELECT name FROM latest WHERE result = 'Failed' AND NOT nexara_stopped
)
-- failed_names lists at most three, and SAYS SO when it truncates. A message
-- reading "8 of 12 failed: A, B, C" with no ellipsis reads as the complete
-- list, so an operator works the three named jobs and never learns about the
-- other five. A capped list that does not admit the cap is worse than a count
-- alone.
SELECT
    (SELECT count(*) FROM failed)::bigint                                  AS failed_count,
    (SELECT count(*) FROM latest)::bigint                                  AS job_count,
    COALESCE((SELECT string_agg(name, ', ' ORDER BY name)
              FROM (SELECT name FROM failed ORDER BY name LIMIT 3) AS t), '')::text AS failed_names,
    GREATEST((SELECT count(*) FROM failed) - 3, 0)::bigint                 AS unnamed_count;

-- ---------------------------------------------------------------------------
-- Reports.
-- ---------------------------------------------------------------------------

-- ListVeeamClustersForCluster answers "which Veeam servers protect this
-- cluster": every Veeam cluster mapped to it, with the server it belongs to.
-- The backup compliance report reads repositories and orphaned objects per
-- server from this list, and names the servers in its masthead; Coverage
-- counts Veeam as asked only through a server that is enabled and whose
-- inventory pass has worked lately.
-- name: ListVeeamClustersForCluster :many
SELECT
    vc.veeam_server_id,
    vc.id             AS veeam_cluster_ref,
    vc.name,
    v.name            AS server_name,
    v.product_version AS server_version,
    v.enabled         AS server_enabled,
    v.last_sync_at    AS server_last_sync_at
FROM veeam_clusters vc
JOIN veeam_servers v ON v.id = vc.veeam_server_id
WHERE vc.cluster_id = @cluster_id::uuid
ORDER BY v.name, vc.name, vc.id;

-- ListVeeamSessionsForClusterInWindow is the cluster's Veeam job history for
-- one reporting period, newest first. A run belongs to every cluster its
-- job's Veeam clusters map to, like every other cluster-scoped Veeam read: a
-- run whose job reached no mapped Veeam cluster belongs to no cluster's report.
-- reaches_other_clusters says the run's job may also have reached another
-- cluster: one of its Veeam clusters is mapped elsewhere or not at all, a guest
-- of its last counted run could not be placed, or Veeam no longer has the job.
-- The report then leaves its message out, which can name that cluster's
-- guests; it is the same rule the run listing applies to a caller who cannot
-- see every cluster.
--
-- Windowed on when the run ENDED (falling back to its start while it runs),
-- the same rule the vzdump listing applies, so a job that started before the
-- period and failed inside it is this period's failure.
-- name: ListVeeamSessionsForClusterInWindow :many
SELECT s.*,
       (EXISTS (
            SELECT 1 FROM veeam_job_clusters jc
            LEFT JOIN veeam_clusters vc ON vc.id = jc.veeam_cluster_ref
            WHERE jc.veeam_server_id = s.veeam_server_id
              AND jc.job_veeam_id = s.job_veeam_id
              AND vc.cluster_id IS DISTINCT FROM @cluster_id::uuid
        )
        OR COALESCE((SELECT j.clusters_unresolved FROM veeam_jobs j
                      WHERE j.veeam_server_id = s.veeam_server_id
                        AND j.veeam_id = s.job_veeam_id), true))::boolean AS reaches_other_clusters
FROM veeam_sessions s
WHERE EXISTS (
      SELECT 1 FROM veeam_job_clusters jc
      JOIN veeam_clusters vc ON vc.id = jc.veeam_cluster_ref
      WHERE jc.veeam_server_id = s.veeam_server_id
        AND jc.job_veeam_id = s.job_veeam_id
        AND vc.cluster_id = @cluster_id::uuid
  )
  AND COALESCE(s.end_time, s.creation_time) >= @since::timestamptz
  AND COALESCE(s.end_time, s.creation_time) < @until::timestamptz
ORDER BY COALESCE(s.end_time, s.creation_time) DESC
LIMIT @row_limit::int;
