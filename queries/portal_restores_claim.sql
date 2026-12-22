-- Portal own-backup restore: the request side (migrations/000184, PORTAL-BACKUP-RESTORE-PLAN.md §8.3).
-- "Open" is checking, dispatching, running or finalizing; a checking row nobody promoted for 10 minutes
-- belongs to a request that died, and is neither open nor counted.

-- name: GetPortalRestoreState :one
-- A machine's open restore, else its latest. The identity check asks whoever owned the machine then; the
-- portal's pages leave out one that ended before this owner's tenure (former_owners).
SELECT id, state, outcome, backup_time, created_at, firewall_ok,
       (state IN ('dispatching', 'running', 'finalizing')
        OR (state = 'checking' AND updated_at >= now() - interval '10 minutes'))::boolean AS is_open,
       (created_at < (SELECT m.tenure_started_at FROM portal_machines m WHERE m.id = portal_restores.machine_id)
        AND state NOT IN ('checking', 'dispatching', 'running', 'finalizing'))::boolean AS former_owners
FROM portal_restores
WHERE machine_id = sqlc.arg(machine_id)::uuid
ORDER BY (state IN ('dispatching', 'running', 'finalizing')
          OR (state = 'checking' AND updated_at >= now() - interval '10 minutes')) DESC,
         created_at DESC
LIMIT 1;

-- name: CountPortalRestoresToday :one
-- Restores of the machine that reached running in the last 24 hours (a refused request never does).
SELECT count(*)::int FROM portal_restores
WHERE machine_id = sqlc.arg(machine_id)::uuid AND upid <> '' AND created_at > now() - interval '24 hours'
  AND created_at >= (SELECT m.tenure_started_at FROM portal_machines m WHERE m.id = portal_restores.machine_id);

-- name: LockPortalMachineForRestore :one
-- The claim's first step: the active record, locked until the claim commits.
SELECT id, cluster_id, vmid, owner_id, restore_limit,
       (restore_attention_at IS NOT NULL AND NOT COALESCE((
            SELECT l.outcome = 'failed_empty' AND l.firewall_ok FROM portal_restores l
            WHERE l.machine_id = portal_machines.id AND l.state IN ('done', 'failed')
            ORDER BY l.created_at DESC, l.id DESC LIMIT 1), false))::boolean AS needs_provider
FROM portal_machines
WHERE id = sqlc.arg(machine_id)::uuid AND detached_at IS NULL
FOR UPDATE;

-- name: GetPortalRestoreNeedsProvider :one
-- Whether the machine waits for staff: flagged, unless the newest finished restore left only the
-- placeholder with the firewall verified (the customer may retry). The last look asks it again.
SELECT (restore_attention_at IS NOT NULL AND NOT COALESCE((
            SELECT l.outcome = 'failed_empty' AND l.firewall_ok FROM portal_restores l
            WHERE l.machine_id = portal_machines.id AND l.state IN ('done', 'failed')
            ORDER BY l.created_at DESC, l.id DESC LIMIT 1), false))::boolean
FROM portal_machines WHERE id = sqlc.arg(machine_id)::uuid;

-- name: LockPortalRestoreCluster :exec
-- Serializes the claims of one cluster (released at commit), so its concurrency cap holds across replicas.
SELECT pg_advisory_xact_lock(hashtextextended('portal_restores:cluster:' || sqlc.arg(cluster_id)::text, 0));

-- name: LockPortalRestoreOwner :exec
-- Serializes the claims of one owner across clusters, so one open restore per owner holds across replicas.
SELECT pg_advisory_xact_lock(hashtextextended('portal_restores:owner:' || sqlc.arg(owner_id)::text, 0));

-- name: DeleteStalePortalRestoreClaims :execrows
-- Claims of this cluster whose request died before it dispatched (still checking after 10 minutes).
DELETE FROM portal_restores r
USING portal_machines m
WHERE m.id = r.machine_id AND m.cluster_id = sqlc.arg(cluster_id)::uuid
  AND r.state = 'checking' AND r.updated_at < now() - interval '10 minutes';

-- name: CountPortalRestoreSlots :one
-- The caps a claim reads under its locks: open restores of this machine, of its owner (any machine, any
-- cluster) and of its cluster, and this machine's restores that reached running in the last 24 hours.
SELECT
    (count(*) FILTER (WHERE r.machine_id = sqlc.arg(machine_id)::uuid AND (r.state IN ('dispatching', 'running', 'finalizing')
        OR (r.state = 'checking' AND r.updated_at >= now() - interval '10 minutes'))))::int AS machine_open,
    (count(*) FILTER (WHERE m.owner_id = sqlc.arg(owner_id)::uuid AND (r.state IN ('dispatching', 'running', 'finalizing')
        OR (r.state = 'checking' AND r.updated_at >= now() - interval '10 minutes'))))::int AS owner_open,
    (count(*) FILTER (WHERE m.cluster_id = sqlc.arg(cluster_id)::uuid AND (r.state IN ('dispatching', 'running', 'finalizing')
        OR (r.state = 'checking' AND r.updated_at >= now() - interval '10 minutes'))))::int AS cluster_open,
    (count(*) FILTER (WHERE r.machine_id = sqlc.arg(machine_id)::uuid AND r.upid <> ''
        AND r.created_at > now() - interval '24 hours' AND r.created_at >= m.tenure_started_at))::int AS today
FROM portal_restores r
JOIN portal_machines m ON m.id = r.machine_id
WHERE r.machine_id = sqlc.arg(machine_id)::uuid OR m.owner_id = sqlc.arg(owner_id)::uuid OR m.cluster_id = sqlc.arg(cluster_id)::uuid;

-- name: InsertPortalRestoreClaim :one
INSERT INTO portal_restores (machine_id, requested_by, backup_id, backup_time, volid, node, state)
VALUES (sqlc.arg(machine_id)::uuid, sqlc.arg(requested_by)::uuid, sqlc.arg(backup_id)::uuid,
        sqlc.arg(backup_time)::timestamptz, sqlc.arg(volid), sqlc.arg(node), 'checking')
RETURNING id;

-- name: SetPortalRestoreDispatching :execrows
-- The row owns the call from here: the engine settles it if this request never records the outcome.
UPDATE portal_restores SET state = 'dispatching', before = sqlc.arg(before)::jsonb, updated_at = now()
WHERE id = sqlc.arg(id)::uuid AND state = 'checking';

-- name: SetPortalRestoreRunning :execrows
UPDATE portal_restores SET state = 'running', upid = sqlc.arg(upid), updated_at = now()
WHERE id = sqlc.arg(id)::uuid AND state = 'dispatching' AND upid = '';

-- name: DeletePortalRestoreClaim :execrows
-- A claim that came to nothing (a refusal, or Proxmox said no): never a row that holds a task.
DELETE FROM portal_restores WHERE id = sqlc.arg(id)::uuid AND state IN ('checking', 'dispatching') AND upid = '';

-- name: GetLatestFinishedPortalRestore :one
-- The newest restore of the machine that ended, for the retry over a failed restore's placeholder.
SELECT outcome, before FROM portal_restores
WHERE machine_id = sqlc.arg(machine_id)::uuid AND state IN ('done', 'failed')
ORDER BY created_at DESC
LIMIT 1;

-- name: MarkBackupFactsForReread :execrows
-- A backup whose configuration no longer matches its facts: hidden until the facts pass reads it again.
UPDATE backup_facts SET state = 'unreadable', next_try_at = now()
WHERE id = sqlc.arg(id)::uuid AND cluster_id = sqlc.arg(cluster_id)::uuid;

-- name: HasOpenPortalRestore :one
SELECT EXISTS (
    SELECT 1 FROM portal_restores
    WHERE machine_id = sqlc.arg(machine_id)::uuid
      AND (state IN ('dispatching', 'running', 'finalizing')
           OR (state = 'checking' AND updated_at >= now() - interval '10 minutes'))
)::boolean;

-- name: SetPortalMachineRestoreLimit :execrows
UPDATE portal_machines SET restore_limit = sqlc.arg(restore_limit)::int
WHERE id = sqlc.arg(id)::uuid AND detached_at IS NULL;

-- name: ListRecentPortalRestores :many
-- A machine's newest restores for the staff view (volid is staff data). container_storage is where a
-- container was before, which a restore of a gone one goes back to.
SELECT id, state, outcome, backup_time, created_at, finished_at, volid,
       COALESCE(before->'facts'->'disks'->'rootfs'->>'storage', '')::text AS container_storage
FROM portal_restores
WHERE machine_id = sqlc.arg(machine_id)::uuid
ORDER BY created_at DESC
LIMIT sqlc.arg(max_rows)::int;
