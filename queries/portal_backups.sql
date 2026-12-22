-- The backup storages staff offer to a cluster's handed-over machines (migrations/000183).

-- name: ListPortalBackupStorageChoices :many
-- Every storage of the cluster whose content includes backup, once (storage_pools has a row per
-- node), with whether staff chose it; then each chosen storage that is no longer one (gone, its
-- content lost backup, or enabled on no node), flagged missing, so staff can see and drop it.
-- Enabled: Proxmox lists a storage on every node, disabled on those its nodes setting leaves out.
WITH live AS (
    SELECT sp.storage::text AS storage,
           max(sp.type)::text AS type,
           bool_or(sp.shared)::boolean AS shared,
           bool_or(pbs.storage IS NOT NULL)::boolean AS chosen,
           bool_or(COALESCE(pbs.portal_target, false))::boolean AS target
    FROM storage_pools sp
    LEFT JOIN portal_backup_storages pbs ON pbs.cluster_id = sp.cluster_id AND pbs.storage = sp.storage
    WHERE sp.cluster_id = sqlc.arg(cluster_id)::uuid AND sp.enabled
      AND 'backup' = ANY (string_to_array(replace(sp.content, ' ', ''), ','))
    GROUP BY sp.storage
)
SELECT live.storage, live.type, live.shared, live.chosen, live.target, false::boolean AS missing FROM live
UNION ALL
SELECT pbs.storage::text, ''::text, false::boolean, true::boolean, pbs.portal_target, true::boolean
FROM portal_backup_storages pbs
WHERE pbs.cluster_id = sqlc.arg(cluster_id)::uuid
  AND NOT EXISTS (SELECT 1 FROM live WHERE live.storage = pbs.storage)
ORDER BY 1;

-- name: LockPortalBackupStorages :exec
-- Serializes two changes of one cluster's set (released at commit).
SELECT pg_advisory_xact_lock(hashtextextended('portal_backup_storages:' || sqlc.arg(cluster_id)::text, 0));

-- name: ListChosenPortalBackupStorages :many
SELECT storage FROM portal_backup_storages
WHERE cluster_id = sqlc.arg(cluster_id)::uuid
ORDER BY storage;

-- name: DeletePortalBackupStoragesNotIn :many
-- Drops the chosen storages the new set no longer holds, and answers which.
DELETE FROM portal_backup_storages
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND NOT (storage = ANY (sqlc.arg(keep)::text[]))
RETURNING storage;

-- name: InsertPortalBackupStorages :many
-- Adds the storages not yet chosen, and answers which.
INSERT INTO portal_backup_storages (cluster_id, storage, created_by)
SELECT sqlc.arg(cluster_id)::uuid, s, sqlc.arg(created_by)::uuid
FROM unnest(sqlc.arg(storages)::text[]) AS s
ON CONFLICT (cluster_id, storage) DO NOTHING
RETURNING storage;

-- The facts pass and the listing (internal/backuparchive/facts.go, handlers/portal_backups.go).

-- name: ListPortalBackupRecords :many
-- The guests of a cluster with an active portal record that knows its uid, and when each tenure began: the
-- guests whose backups the facts pass reads.
SELECT vmid, guest_type, tenure_started_at FROM portal_machines
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND detached_at IS NULL AND pve_uid <> ''
ORDER BY vmid;

-- name: GetPortalMachineBackupScope :one
-- What the listing needs of one active record. No row for a detached one.
SELECT cluster_id, vmid, guest_type, pve_uid, tenure_started_at, moved_at
FROM portal_machines
WHERE id = sqlc.arg(machine_id)::uuid AND detached_at IS NULL;

-- name: ListPortalBackupArchiveCandidates :many
-- Candidates A: archives of these guests (scopes: [{vmid, since}], the unix time each tenure's backups start at) on
-- chosen storages whose listing succeeded. node is empty for a
-- shared storage.
SELECT a.vmid::int AS vmid, a.storage, a.node, a.volid, a.guest_type, a.size, a.ctime, a.verify_state,
       l.read_node AS listed_through
FROM pve_backup_archives a
JOIN jsonb_to_recordset(sqlc.arg(scopes)::jsonb) AS t(vmid int, since bigint) ON t.vmid = a.vmid
JOIN pve_backup_listings l ON l.cluster_id = a.cluster_id AND l.storage = a.storage AND l.node = a.node
WHERE a.cluster_id = sqlc.arg(cluster_id)::uuid
  AND l.state = 'listed'
  AND a.ctime >= t.since
  AND a.storage = ANY (sqlc.arg(storages)::text[])
ORDER BY a.ctime DESC, a.volid;

-- name: ListPortalBackupPBSCandidates :many
-- Candidates B: snapshots of these guests (scopes: [{vmid, guest_type, since}]), of each one's own kind, on a
-- datastore and namespace a chosen pbs storage of the cluster reads (its listing is registered_pbs), of the
-- server that listing is tied to.
SELECT l.storage, l.datastore, l.namespace, s.pbs_server_id, s.backup_id, s.backup_time, s.size, s.verify_state
FROM pve_backup_listings l
JOIN pbs_snapshots s ON s.pbs_server_id = l.pbs_server_id AND s.datastore = l.datastore AND s.ns = l.namespace
JOIN jsonb_to_recordset(sqlc.arg(scopes)::jsonb) AS t(vmid int, guest_type text, since bigint) ON s.backup_id = t.vmid::text
WHERE l.cluster_id = sqlc.arg(cluster_id)::uuid
  AND l.state = 'registered_pbs' AND l.storage_type = 'pbs'
  AND l.storage = ANY (sqlc.arg(storages)::text[])
  AND s.backup_type = CASE t.guest_type WHEN 'lxc' THEN 'ct' ELSE 'vm' END AND s.backup_time >= t.since
ORDER BY s.backup_time DESC, l.storage;

-- name: ListBackupFactsByVolids :many
SELECT * FROM backup_facts
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND volid = ANY (sqlc.arg(volids)::text[]);

-- name: UpsertBackupFacts :exec
-- A read's outcome. attempts is the caller's count (0 for ok), next_try_at its backoff.
INSERT INTO backup_facts (cluster_id, node, storage, volid, ctime, size, storage_digest, state, uid, guest_type,
                          template, facts, attempts, checked_at, next_try_at)
VALUES (sqlc.arg(cluster_id)::uuid, sqlc.arg(node), sqlc.arg(storage), sqlc.arg(volid), sqlc.arg(ctime), sqlc.arg(size),
        sqlc.arg(storage_digest), sqlc.arg(state), sqlc.arg(uid), sqlc.arg(guest_type), sqlc.arg(template),
        sqlc.arg(facts)::jsonb, sqlc.arg(attempts)::int, now(), sqlc.narg(next_try_at)::timestamptz)
ON CONFLICT (cluster_id, node, volid, ctime, size) DO UPDATE SET
    storage = EXCLUDED.storage, storage_digest = EXCLUDED.storage_digest, state = EXCLUDED.state,
    uid = EXCLUDED.uid, guest_type = EXCLUDED.guest_type, template = EXCLUDED.template, facts = EXCLUDED.facts,
    attempts = EXCLUDED.attempts, checked_at = EXCLUDED.checked_at, next_try_at = EXCLUDED.next_try_at;

-- name: DeleteBackupFactsOfChangedStorage :execrows
-- Drops what was read through a storage that now points elsewhere.
DELETE FROM backup_facts
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND storage = sqlc.arg(storage) AND storage_digest <> sqlc.arg(digest);

-- name: ListBackupFactsInArchives :many
-- The facts rows of a cluster whose backup an archive row still names.
SELECT f.id FROM backup_facts f
JOIN pve_backup_archives a ON a.cluster_id = f.cluster_id AND a.storage = f.storage AND a.node = f.node
                          AND a.volid = f.volid AND a.ctime = f.ctime AND a.size = f.size
WHERE f.cluster_id = sqlc.arg(cluster_id)::uuid;

-- name: ListBackupFactsCandidatesInPBS :many
-- PBS snapshots a facts row of the cluster may stand for (same storage, time and size); the caller builds
-- the volume id and matches it.
SELECT f.id, f.volid, s.backup_type, s.backup_id, s.backup_time
FROM backup_facts f
JOIN pve_backup_listings l ON l.cluster_id = f.cluster_id AND l.storage = f.storage AND l.state = 'registered_pbs'
JOIN pbs_snapshots s ON s.pbs_server_id = l.pbs_server_id AND s.datastore = l.datastore AND s.ns = l.namespace
                    AND s.backup_type IN ('vm', 'ct')
                    AND s.backup_time = f.ctime AND s.size = f.size
WHERE f.cluster_id = sqlc.arg(cluster_id)::uuid AND f.node = '';

-- name: ListBackupFactsIDs :many
SELECT id FROM backup_facts WHERE cluster_id = sqlc.arg(cluster_id)::uuid;

-- name: DeleteBackupFactsByIDs :execrows
DELETE FROM backup_facts WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND id = ANY (sqlc.arg(ids)::uuid[]);
