-- UpsertPVEBackupArchives writes the archives of one listing (one storage read
-- through one node, see migrations/000161) that are new or changed since the
-- stored copy; the caller diffs first, so an unchanged archive costs no write. The batch arrives as one jsonb array because sqlc
-- cannot parse multi-argument unnest(...), and DISTINCT ON keeps Postgres from
-- refusing a batch that names a volid twice.
-- name: UpsertPVEBackupArchives :exec
INSERT INTO pve_backup_archives (cluster_id, storage, node, volid, vmid, guest_type, format, size, ctime,
                                 notes, protected, verify_state, encrypted)
SELECT DISTINCT ON (k.volid)
       @cluster_id::uuid, @storage::text, @node::text, k.volid, k.vmid, k.guest_type, k.format, k.size,
       k.ctime, k.notes, k.protected, k.verify_state, k.encrypted
FROM jsonb_to_recordset(@archives::jsonb) AS k(
        volid text, vmid int, guest_type text, format text, size bigint, ctime bigint,
        notes text, protected boolean, verify_state text, encrypted boolean
     )
ORDER BY k.volid
ON CONFLICT (cluster_id, storage, node, volid) DO UPDATE SET
    vmid = EXCLUDED.vmid,
    guest_type = EXCLUDED.guest_type,
    format = EXCLUDED.format,
    size = EXCLUDED.size,
    ctime = EXCLUDED.ctime,
    notes = EXCLUDED.notes,
    protected = EXCLUDED.protected,
    verify_state = EXCLUDED.verify_state,
    encrypted = EXCLUDED.encrypted;

-- name: ListPVEBackupArchivesForListing :many
SELECT * FROM pve_backup_archives
WHERE cluster_id = @cluster_id AND storage = @storage AND node = @node;

-- GetPVEBackupArchive is one archive with what an action on it checks first:
-- its listing's state and the node that listing was read through.
-- name: GetPVEBackupArchive :one
SELECT
    a.cluster_id, a.storage, a.node, a.volid, a.vmid, a.guest_type, a.format,
    a.size, a.ctime, a.notes, a.protected,
    COALESCE(l.state, '')::text     AS listing_state,
    COALESCE(l.read_node, '')::text AS listing_read_node
FROM pve_backup_archives a
LEFT JOIN pve_backup_listings l
  ON l.cluster_id = a.cluster_id AND l.storage = a.storage AND l.node = a.node
WHERE a.cluster_id = @cluster_id AND a.storage = @storage AND a.node = @node AND a.volid = @volid;

-- UpdatePVEBackupArchiveAttributes writes the notes or protection an operator
-- just set through Nexara, as the next listing will read them, so the
-- inventory shows the change at once. A NULL leaves its value as it is.
-- name: UpdatePVEBackupArchiveAttributes :execrows
UPDATE pve_backup_archives
SET notes     = COALESCE(sqlc.narg('notes'), notes),
    protected = COALESCE(sqlc.narg('protected'), protected)
WHERE cluster_id = @cluster_id AND storage = @storage AND node = @node AND volid = @volid;

-- DeletePVEBackupArchivesNotInSet removes the archives of one listing that the
-- listing no longer names. Call it only after that listing SUCCEEDED: a failed
-- read says nothing about what is on the storage. volids must be a non-nil
-- slice: pgx sends nil as NULL, and NOT (x = ANY(NULL)) deletes nothing.
-- name: DeletePVEBackupArchivesNotInSet :execrows
DELETE FROM pve_backup_archives
WHERE cluster_id = @cluster_id
  AND storage = @storage
  AND node = @node
  AND NOT (volid = ANY(@volids::text[]));

-- DeletePVEBackupArchivesOutsidePlan removes the archives of every listing the
-- cluster no longer has: the storage was removed or no longer holds backups,
-- or its node left the cluster. keys is a jsonb array of {storage, node}. Call
-- it only after the cluster's storage configuration was read.
-- name: DeletePVEBackupArchivesOutsidePlan :execrows
DELETE FROM pve_backup_archives a
WHERE a.cluster_id = @cluster_id
  AND NOT EXISTS (
      SELECT 1 FROM jsonb_to_recordset(@keys::jsonb) AS k(storage text, node text)
      WHERE k.storage = a.storage AND k.node = a.node
  );

-- name: DeletePVEBackupListingsOutsidePlan :execrows
DELETE FROM pve_backup_listings l
WHERE l.cluster_id = @cluster_id
  AND NOT EXISTS (
      SELECT 1 FROM jsonb_to_recordset(@keys::jsonb) AS k(storage text, node text)
      WHERE k.storage = l.storage AND k.node = l.node
  );

-- UpsertPVEBackupListing records one listing's outcome. listed_at moves only
-- on a successful listing, so an unreadable storage keeps the time of the
-- list its archives come from. keep_visibility leaves the stored visibility as
-- it was, for a pass that could not read the token's permissions. namespace is
-- a pbs storage's (migrations/000165), the one namespace it reads.
-- name: UpsertPVEBackupListing :exec
INSERT INTO pve_backup_listings (cluster_id, storage, node, storage_type, datastore, namespace, state, visibility,
                                 read_node, error, pbs_server_id, listed_at, checked_at)
VALUES (@cluster_id, @storage, @node, @storage_type, @datastore, @namespace, @state, @visibility, @read_node, @error,
        sqlc.narg('pbs_server_id')::uuid, CASE WHEN @state::text = 'listed' THEN now() END, now())
ON CONFLICT (cluster_id, storage, node) DO UPDATE SET
    storage_type = EXCLUDED.storage_type,
    datastore = EXCLUDED.datastore,
    namespace = EXCLUDED.namespace,
    state = EXCLUDED.state,
    visibility = CASE WHEN @keep_visibility::boolean THEN pve_backup_listings.visibility
                      ELSE EXCLUDED.visibility END,
    read_node = EXCLUDED.read_node,
    error = EXCLUDED.error,
    pbs_server_id = EXCLUDED.pbs_server_id,
    listed_at = CASE WHEN EXCLUDED.state = 'listed' THEN now() ELSE pve_backup_listings.listed_at END,
    checked_at = now();

-- name: ListPVEBackupListingsByCluster :many
SELECT * FROM pve_backup_listings
WHERE cluster_id = $1
ORDER BY storage, node;

-- ListPVEBackupArchivesByGuest is one guest's archives for its Backups tab,
-- newest first, with the type of the storage each is on.
-- name: ListPVEBackupArchivesByGuest :many
SELECT a.cluster_id, a.storage, a.node, a.volid, a.vmid, a.guest_type, a.format, a.size, a.ctime, a.notes,
       a.protected, a.verify_state, a.encrypted, a.first_seen_at,
       COALESCE(l.storage_type, '')::text AS storage_type
FROM pve_backup_archives a
LEFT JOIN pve_backup_listings l
       ON l.cluster_id = a.cluster_id AND l.storage = a.storage AND l.node = a.node
WHERE a.cluster_id = @cluster_id AND a.vmid = @vmid::int
ORDER BY a.ctime DESC, a.volid;

-- ListAllPVEBackupArchives feeds the Backup page's archive list. The guest is
-- joined on the stable (cluster_id, vmid) identity, so guest_name is NULL for
-- an archive whose VMID no guest holds. accessible_cluster_ids is the caller's
-- view:backup scope: NULL means every cluster, '{}' none.
-- name: ListAllPVEBackupArchives :many
SELECT a.cluster_id, a.storage, a.node, a.volid, a.vmid, a.guest_type, a.format, a.size, a.ctime, a.notes,
       a.protected, a.verify_state, a.encrypted, a.first_seen_at,
       c.name AS cluster_name,
       COALESCE(l.storage_type, '')::text AS storage_type,
       v.name AS guest_name
FROM pve_backup_archives a
JOIN clusters c ON c.id = a.cluster_id
LEFT JOIN pve_backup_listings l
       ON l.cluster_id = a.cluster_id AND l.storage = a.storage AND l.node = a.node
LEFT JOIN vms v ON v.cluster_id = a.cluster_id AND v.vmid = a.vmid
WHERE (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
       OR a.cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))
  AND (sqlc.narg('cluster_id')::uuid IS NULL OR a.cluster_id = sqlc.narg('cluster_id'))
ORDER BY a.ctime DESC, a.cluster_id, a.storage, a.node, a.volid;

-- ListPVEBackupStorages feeds the Backup page's storage list: every listing
-- with what it holds. Scoped as ListAllPVEBackupArchives is.
-- name: ListPVEBackupStorages :many
SELECT l.cluster_id, l.storage, l.node, l.storage_type, l.state, l.visibility, l.read_node, l.error,
       l.listed_at, l.checked_at,
       c.name AS cluster_name,
       COUNT(a.volid)::bigint AS archive_count,
       COUNT(DISTINCT a.vmid)::bigint AS guest_count,
       COALESCE(SUM(a.size), 0)::bigint AS total_size,
       COALESCE(MAX(a.ctime), 0)::bigint AS newest_ctime
FROM pve_backup_listings l
JOIN clusters c ON c.id = l.cluster_id
LEFT JOIN pve_backup_archives a
       ON a.cluster_id = l.cluster_id AND a.storage = l.storage AND a.node = l.node
WHERE (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
       OR l.cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))
GROUP BY l.cluster_id, l.storage, l.node, c.name
ORDER BY c.name, l.storage, l.node;

-- ListPVEBackupArchiveSummaryForCluster is each guest's archives in one line,
-- for backup coverage (internal/backupcoverage).
-- name: ListPVEBackupArchiveSummaryForCluster :many
SELECT a.vmid::int AS vmid,
       COUNT(*)::bigint AS archive_count,
       MAX(a.ctime)::bigint AS latest_ctime,
       COALESCE(SUM(a.size), 0)::bigint AS archive_bytes,
       array_agg(DISTINCT a.storage ORDER BY a.storage)::text[] AS storages
FROM pve_backup_archives a
WHERE a.cluster_id = $1 AND a.vmid IS NOT NULL
GROUP BY a.vmid
ORDER BY a.vmid;

-- ListPBSSnapshotDatastores is every datastore and namespace Nexara holds PBS
-- snapshots of, per registered server: the collector leaves a pbs storage to
-- pbs_snapshots only when its datastore and namespace are among them.
-- name: ListPBSSnapshotDatastores :many
SELECT DISTINCT pbs_server_id, datastore, ns FROM pbs_snapshots;

-- ListGuestBackupRuns is each guest's newest backup runs that ended, newest
-- first, at most 10 a guest and none older than @since. A run is a vzdump task
-- of that one guest (task_history, or task_history_archive once it has been
-- pruned to there; the move is one statement, so a task is never in both), or
-- the guest's part of a backup job's task that backed up several
-- (guest_backups). A filed row is someone's claim, not a run, and a task the
-- collector saw vanish says nothing of how it went, so neither counts. A NULL
-- vmid reads every guest of the clusters.
-- name: ListGuestBackupRuns :many
SELECT ranked.cluster_id, ranked.vmid, ranked.status, ranked.finished_at
FROM (
    SELECT r.cluster_id, r.vmid, r.status, r.finished_at,
           row_number() OVER (PARTITION BY r.cluster_id, r.vmid ORDER BY r.finished_at DESC) AS rn
    FROM (
        SELECT th.cluster_id, th.vmid::int AS vmid, th.status, th.finished_at::timestamptz AS finished_at
        FROM task_history th
        WHERE th.cluster_id = ANY(sqlc.arg('cluster_ids')::uuid[])
          AND th.vmid IS NOT NULL
          AND split_part(th.upid, ':', 6) = 'vzdump'
          AND th.status IN ('completed', 'failed')
          AND th.exit_status <> 'vanished'
          AND th.source <> 'filed'
          AND th.finished_at >= sqlc.arg('since')::timestamptz
          AND (sqlc.narg('vmid')::int IS NULL OR th.vmid = sqlc.narg('vmid')::int)
        UNION ALL
        SELECT ar.cluster_id, ar.vmid, ar.status, ar.finished_at::timestamptz
        FROM task_history_archive ar
        WHERE ar.cluster_id = ANY(sqlc.arg('cluster_ids')::uuid[])
          AND split_part(ar.upid, ':', 6) = 'vzdump'
          AND ar.status IN ('completed', 'failed')
          AND ar.exit_status <> 'vanished'
          AND ar.source <> 'filed'
          AND ar.finished_at >= sqlc.arg('since')::timestamptz
          AND (sqlc.narg('vmid')::int IS NULL OR ar.vmid = sqlc.narg('vmid')::int)
        UNION ALL
        SELECT gb.cluster_id, gb.vmid, gb.status, gb.finished_at
        FROM guest_backups gb
        WHERE gb.cluster_id = ANY(sqlc.arg('cluster_ids')::uuid[])
          AND gb.finished_at >= sqlc.arg('since')::timestamptz
          AND (sqlc.narg('vmid')::int IS NULL OR gb.vmid = sqlc.narg('vmid')::int)
    ) r
) ranked
WHERE ranked.rn <= 10
ORDER BY ranked.cluster_id, ranked.vmid, ranked.finished_at DESC;

-- name: ListPVEStoragesOfPBSServer :many
-- The Proxmox VE storages that read a PBS server, as the last archive pass tied them (a registered pbs
-- listing), with their cluster's name: what a power action on the server takes away from Proxmox VE.
SELECT DISTINCT l.cluster_id, c.name AS cluster_name, l.storage
FROM pve_backup_listings l
JOIN clusters c ON c.id = l.cluster_id
WHERE l.pbs_server_id = sqlc.arg(pbs_server_id)::uuid AND l.state = 'registered_pbs'
ORDER BY c.name, l.storage;
