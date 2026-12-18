-- The backup storages staff offer to a cluster's handed-over machines (migrations/000183).

-- name: ListPortalBackupStorageChoices :many
-- Every storage of the cluster whose content includes backup, once (storage_pools has a row per
-- node), with whether staff chose it.
SELECT sp.storage::text AS storage,
       max(sp.type)::text AS type,
       bool_or(sp.shared)::boolean AS shared,
       bool_or(pbs.storage IS NOT NULL)::boolean AS chosen
FROM storage_pools sp
LEFT JOIN portal_backup_storages pbs ON pbs.cluster_id = sp.cluster_id AND pbs.storage = sp.storage
WHERE sp.cluster_id = sqlc.arg(cluster_id)::uuid
  AND 'backup' = ANY (string_to_array(replace(sp.content, ' ', ''), ','))
GROUP BY sp.storage
ORDER BY sp.storage;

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
