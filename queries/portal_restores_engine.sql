-- The portal own-backup restore's finalize engine, the collector's hook and staff Resolve
-- (PORTAL-BACKUP-RESTORE-PLAN.md §8.4, §8.9; migration 000184).

-- name: ListOpenPortalRestores :many
-- Every restore that still needs the engine's eye, oldest first, with the machine's guest. A
-- 'checking' row belongs to a request in flight: the engine only sweeps one a crash left behind.
SELECT r.id, r.machine_id, r.state, r.outcome, r.upid, r.node, r.volid, r.backup_time, r.task_status,
       r.task_ended_at, r.before, r.created_at, r.updated_at,
       m.cluster_id, m.vmid, m.guest_type, m.pve_uid, m.detached_at
FROM portal_restores r
JOIN portal_machines m ON m.id = r.machine_id
WHERE r.state IN ('checking', 'dispatching', 'running', 'finalizing')
ORDER BY r.created_at, r.id
LIMIT 500;

-- name: AdvancePortalRestore :one
-- Moves a restore from one open state to the next. The compare-and-set on state is what lets
-- several replicas run the engine: the loser gets no row.
UPDATE portal_restores SET state = sqlc.arg('to_state')::text, updated_at = now()
WHERE id = sqlc.arg('id') AND state = sqlc.arg('from_state')::text
RETURNING id;

-- name: SettlePortalRestore :one
-- Ends a restore: its final state ('done' or 'failed') and outcome, by the same compare-and-set.
UPDATE portal_restores
SET state = sqlc.arg('to_state')::text, outcome = sqlc.arg('outcome')::text, firewall_ok = sqlc.arg('firewall_ok')::boolean,
    finished_at = now(), updated_at = now()
WHERE id = sqlc.arg('id') AND state = sqlc.arg('from_state')::text
RETURNING id;

-- name: DeleteStalePortalRestoreClaim :execrows
-- A claim a crashed request left in 'checking': it holds the machine's one open slot and no
-- request is working on it any more.
DELETE FROM portal_restores
WHERE id = sqlc.arg('id') AND state = 'checking' AND created_at < sqlc.arg('before')::timestamptz;

-- name: RecordPortalRestoreTaskEnd :one
-- The collector's hook (in the transaction of the task_history write): the restore task of this
-- UPID ended, whatever its status. The row is matched in any state (the engine may have settled
-- it already, polling a long restore); the end is recorded only while it is open, and the first
-- recorded end stands. The outcome tells the hook whether the guest kept its identity. No row
-- means the UPID is not a portal restore's, so the hook keeps today's path (review).
UPDATE portal_restores r
SET task_ended_at = CASE WHEN r.state IN ('running', 'finalizing')
                         THEN COALESCE(r.task_ended_at, sqlc.arg('ended_at')::timestamptz) ELSE r.task_ended_at END,
    task_status = CASE WHEN r.state IN ('running', 'finalizing') THEN sqlc.arg('task_status')::text ELSE r.task_status END,
    updated_at = CASE WHEN r.state IN ('running', 'finalizing') THEN now() ELSE r.updated_at END
FROM portal_machines m
WHERE r.machine_id = m.id AND m.cluster_id = sqlc.arg('cluster_id') AND m.vmid = sqlc.arg('vmid')
  AND m.detached_at IS NULL
  AND r.upid = sqlc.arg('upid')::text AND r.upid <> '' AND r.state IN ('running', 'finalizing', 'done', 'failed')
RETURNING r.id, r.outcome;

-- name: RecordPortalRestoreTaskEndByID :one
-- The engine's own poll of a task the hook did not see end (a stale or detached row).
UPDATE portal_restores
SET task_ended_at = sqlc.arg('ended_at')::timestamptz, task_status = sqlc.arg('task_status')::text, updated_at = now()
WHERE id = sqlc.arg('id') AND state = 'running' AND task_ended_at IS NULL
RETURNING id;

-- name: SettlePortalRestoreFlagged :one
-- SettlePortalRestore and the machine's flag in one statement, so nothing can lose the flag between them.
-- A later failure dates the flag anew, so staff are told of it too (internal/portalnotice).
WITH s AS (
    UPDATE portal_restores
    SET state = sqlc.arg('to_state')::text, outcome = sqlc.arg('outcome')::text, firewall_ok = sqlc.arg('firewall_ok')::boolean,
        finished_at = now(), updated_at = now()
    WHERE portal_restores.id = sqlc.arg('id') AND portal_restores.state = sqlc.arg('from_state')::text
    RETURNING machine_id
)
UPDATE portal_machines m SET restore_attention_at = now()
FROM s WHERE m.id = s.machine_id
RETURNING m.id;

-- name: CountGuestFirewallChangesSince :one
-- Firewall edits staff made on the guest through Nexara after @since: the audit rows of its
-- rules, options, aliases, IP sets and entries (filed under vm/<vmid>, or vm/<vmid>/<name>).
SELECT count(*)::bigint
FROM audit_log a
WHERE a.cluster_id = sqlc.arg('cluster_id')
  AND a.resource_type IN ('firewall_rule', 'firewall_options', 'firewall_alias', 'firewall_ipset', 'firewall_ipset_entry')
  AND (a.resource_id = 'vm/' || sqlc.arg('vmid')::int::text
       OR starts_with(a.resource_id, 'vm/' || sqlc.arg('vmid')::int::text || '/'))
  AND a.created_at > sqlc.arg('since')::timestamptz;

-- name: ListHeldPortalVMIDs :many
-- The VMIDs of a cluster no new guest may take (portal.HeldVMIDs): those of the containers whose restore
-- keeps their record (portal_restore_keeps). One being restored now is among them, as Proxmox may have
-- removed it before the engine has seen the task fail.
SELECT m.vmid, EXISTS (SELECT 1 FROM portal_restores r WHERE r.machine_id = m.id
                       AND r.state IN ('dispatching', 'running', 'finalizing'))::boolean AS restoring
FROM portal_machines m
WHERE m.cluster_id = sqlc.arg('cluster_id')::uuid AND m.detached_at IS NULL AND portal_restore_keeps(m.id)
ORDER BY m.vmid;

-- name: GetPortalRestoreForResolve :one
-- A restore of a machine, with whether it is the machine's newest.
SELECT r.id, r.machine_id, r.state, r.outcome, r.before,
       (r.id = (SELECT l.id FROM portal_restores l WHERE l.machine_id = r.machine_id
                ORDER BY l.created_at DESC, l.id DESC LIMIT 1))::boolean AS is_latest
FROM portal_restores r
WHERE r.id = sqlc.arg('id') AND r.machine_id = sqlc.arg('machine_id');

-- name: ResolvePortalRestore :one
-- Staff resolve a flagged restore: it records who and when, and clears the machine's flag. With
-- confirmed it also ends the review staff's own restore of the container put the record in.
WITH resolved AS (
    UPDATE portal_restores SET resolved_by = sqlc.arg('user_id'), resolved_at = now(), updated_at = now()
    WHERE portal_restores.id = sqlc.arg('id') AND portal_restores.machine_id = sqlc.arg('machine_id')
      AND portal_restores.resolved_at IS NULL AND portal_restores.state IN ('done', 'failed')
      AND portal_restores.id = (SELECT l.id FROM portal_restores l WHERE l.machine_id = portal_restores.machine_id
                                ORDER BY l.created_at DESC, l.id DESC LIMIT 1)
    RETURNING machine_id
)
UPDATE portal_machines m
SET restore_attention_at = NULL,
    review_needed_at = CASE WHEN sqlc.arg('confirmed')::boolean THEN NULL ELSE m.review_needed_at END,
    identity_confirmed_at = CASE WHEN sqlc.arg('confirmed')::boolean THEN now() ELSE m.identity_confirmed_at END
FROM resolved WHERE m.id = resolved.machine_id
RETURNING m.id;
