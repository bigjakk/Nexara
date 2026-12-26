-- name: UpsertNode :one
-- What every pass reads of a node. Its settings are not among them (UpdateNodeSettings).
INSERT INTO nodes (cluster_id, name, status, cpu_count, mem_total, disk_total, pve_version, ssl_fingerprint, uptime,
                   cpu_model, cpu_cores, cpu_sockets, cpu_threads, cpu_mhz, kernel_version,
                   swap_total, swap_used, swap_free, load_avg, io_wait, ha_state, rootfs_used, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
        $16, $17, $18, $19, $20, $21, $22, now())
ON CONFLICT (cluster_id, name) DO UPDATE SET
    status = EXCLUDED.status,
    cpu_count = EXCLUDED.cpu_count,
    mem_total = EXCLUDED.mem_total,
    disk_total = EXCLUDED.disk_total,
    pve_version = EXCLUDED.pve_version,
    ssl_fingerprint = EXCLUDED.ssl_fingerprint,
    uptime = EXCLUDED.uptime,
    cpu_model = EXCLUDED.cpu_model,
    cpu_cores = EXCLUDED.cpu_cores,
    cpu_sockets = EXCLUDED.cpu_sockets,
    cpu_threads = EXCLUDED.cpu_threads,
    cpu_mhz = EXCLUDED.cpu_mhz,
    kernel_version = EXCLUDED.kernel_version,
    swap_total = EXCLUDED.swap_total,
    swap_used = EXCLUDED.swap_used,
    swap_free = EXCLUDED.swap_free,
    load_avg = EXCLUDED.load_avg,
    io_wait = EXCLUDED.io_wait,
    ha_state = EXCLUDED.ha_state,
    rootfs_used = EXCLUDED.rootfs_used,
    last_seen_at = now()
RETURNING *;

-- name: UpdateNodeSettings :exec
-- What a node is set to, which hardly changes: the collector reads it now and then
-- (nodeDetailsEvery), and the handler that changed one writes it at once. NULL keeps what is
-- stored, so a read that failed blanks nothing.
UPDATE nodes SET
    dns_servers = COALESCE(sqlc.narg('dns_servers'), dns_servers),
    dns_search = COALESCE(sqlc.narg('dns_search'), dns_search),
    timezone = COALESCE(sqlc.narg('timezone'), timezone),
    subscription_status = COALESCE(sqlc.narg('subscription_status'), subscription_status),
    subscription_level = COALESCE(sqlc.narg('subscription_level'), subscription_level)
WHERE cluster_id = @cluster_id AND name = @name;

-- name: GetNode :one
SELECT * FROM nodes WHERE id = $1;

-- name: GetNodeByClusterAndName :one
SELECT * FROM nodes WHERE cluster_id = $1 AND name = $2;

-- name: ListNodesByCluster :many
SELECT * FROM nodes WHERE cluster_id = $1 ORDER BY name;

-- name: UpdateNodeAddress :exec
UPDATE nodes SET address = $3, updated_at = now()
WHERE cluster_id = $1 AND name = $2 AND address != $3;

-- name: CountNodeStatusesByCluster :many
SELECT cluster_id,
       COUNT(*)::bigint AS total,
       COUNT(*) FILTER (WHERE status = 'online')::bigint AS online
FROM nodes
GROUP BY cluster_id;

-- name: GetNodeAddressByName :one
SELECT address FROM nodes WHERE cluster_id = $1 AND name = $2;

-- name: ListNodeEndpoints :many
-- status is included so callers can prefer a member that is actually up when
-- the configured api_url node is not: the rolling orchestrator and the client
-- cache both fail over to another member rather than losing the whole cluster.
SELECT name, address, ssl_fingerprint, status FROM nodes WHERE cluster_id = $1 AND address != '' ORDER BY name;

-- UpdateNodeStatusFast flips just the status column, and only when it actually
-- differs — the fast resource-sync loop calls this per node every few seconds
-- and uses the row count as its "changed" signal, so unchanged nodes must cost
-- zero writes and report zero rows.
-- name: UpdateNodeStatusFast :execrows
UPDATE nodes SET status = $3, updated_at = now()
WHERE cluster_id = $1 AND name = $2 AND status IS DISTINCT FROM $3;

-- DeleteClusterNodes removes the node rows the collector found the cluster no
-- longer lists as members (Syncer.pruneRemovedNodes), with what cascades from
-- them: the node's guests, storage and hardware rows. Never the cluster's
-- every row: unless a row of the cluster outside @ids remains, the statement
-- deletes nothing, whatever the caller asked.
-- name: DeleteClusterNodes :many
DELETE FROM nodes
WHERE nodes.cluster_id = @cluster_id
  AND nodes.id = ANY(@ids::uuid[])
  AND EXISTS (SELECT 1 FROM nodes kept
              WHERE kept.cluster_id = nodes.cluster_id AND NOT (kept.id = ANY(@ids::uuid[])))
RETURNING id, name;
