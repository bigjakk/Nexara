-- The portal's Activity feed and password reset limit (PORTAL-PLAN 7.6, 7.9).

-- name: ListPortalActivity :many
-- One machine's feed, newest first, from @after (exclusive unless @inclusive; the machine's
-- own people rows from @machine_after, which a move to another cluster leaves alone) up to the
-- cursor (@before and @before_id: rows older than that time, or at it with a smaller id; a
-- NULL @before_id makes the time alone the bound). Three bounded branches: the audit rows
-- of the guest by (cluster_id, vmid) for the actions the caller lists (Nexara's own, and
-- of @native_actions those Proxmox's task ingest filed for work done outside Nexara), the
-- portal people rows of the machine, and the status changes no task explains. The caller
-- passes limit + 1. Silent console previews are left out.
-- via_portal and native say how to name the actor: a row written through the portal is its
-- account's; a native row or any other with an account is the provider's. An account
-- is never joined to a membership, so a deleted owner or a left member changes nothing.
-- restore_state and restore_outcome are the machine's portal restore the row records (details.restore_id), if any.
WITH feed AS (
    (SELECT 'audit'::text AS kind, a.id::text AS id, a.created_at AS at, a.action, a.user_id,
            COALESCE(th.status, ar.status, '')::text AS task_status,
            COALESCE(th.exit_status, ar.exit_status, '')::text AS task_exit_status,
            COALESCE(a.details->>'outcome', '')::text AS recorded_outcome,
            COALESCE(a.details->>'snap_name', '')::text AS snap_name,
            COALESCE(a.details->>'backup_time', '')::text AS backup_time,
            COALESCE(a.details->>'target_user_id', '')::text AS target_user_id,
            (a.details->>'via' = 'portal')::boolean AS via_portal,
            (a.source <> 'nexara')::boolean AS native,
            COALESCE(pr.state, '')::text AS restore_state,
            COALESCE(pr.outcome, '')::text AS restore_outcome
     FROM audit_log a
     LEFT JOIN task_history th ON th.upid = (a.details->>'upid') AND th.cluster_id = a.cluster_id
     LEFT JOIN task_history_archive ar ON ar.upid = (a.details->>'upid') AND ar.cluster_id = a.cluster_id
     LEFT JOIN portal_restores pr ON pr.id::text = (a.details->>'restore_id')
       AND pr.machine_id = sqlc.arg('machine_id')::uuid
     WHERE a.cluster_id = sqlc.arg('cluster_id') AND a.vmid = sqlc.arg('vmid')
       AND a.resource_type <> 'task' -- staff stopping one of the guest's tasks is a 'stop' too, but not of the machine
       AND a.action = ANY(sqlc.arg('actions')::text[])
       AND (a.source = 'nexara' OR a.action = ANY(sqlc.arg('native_actions')::text[]))
       AND COALESCE(a.details->>'silent', '') <> 'true'
       AND (a.created_at > sqlc.arg('after') OR (sqlc.arg('inclusive')::boolean AND a.created_at = sqlc.arg('after')))
       AND (sqlc.narg('before')::timestamptz IS NULL OR (a.created_at <= sqlc.narg('before') AND (a.created_at < sqlc.narg('before')
         OR (sqlc.narg('before_id')::text IS NOT NULL AND a.id::text < sqlc.narg('before_id')))))
     ORDER BY a.created_at DESC, a.id DESC
     LIMIT sqlc.arg('row_limit'))
    UNION ALL
    (SELECT 'audit'::text, a.id::text, a.created_at, a.action, a.user_id,
            ''::text, ''::text,
            COALESCE(a.details->>'outcome', '')::text,
            ''::text,
            ''::text,
            COALESCE(a.details->>'target_user_id', '')::text,
            (a.details->>'via' = 'portal')::boolean,
            false, ''::text, ''::text
     FROM audit_log a
     WHERE a.resource_type = 'portal_machine' AND a.resource_id = (sqlc.arg('machine_id')::uuid)::text
       AND a.action = ANY(sqlc.arg('machine_actions')::text[])
       AND (a.created_at > sqlc.arg('machine_after') OR (sqlc.arg('machine_inclusive')::boolean AND a.created_at = sqlc.arg('machine_after')))
       AND (sqlc.narg('before')::timestamptz IS NULL OR (a.created_at <= sqlc.narg('before') AND (a.created_at < sqlc.narg('before')
         OR (sqlc.narg('before_id')::text IS NOT NULL AND a.id::text < sqlc.narg('before_id')))))
     ORDER BY a.created_at DESC, a.id DESC
     LIMIT sqlc.arg('row_limit'))
    UNION ALL
    (SELECT 'status'::text, s.id::text, s.observed_at, s.to_status, NULL::uuid,
            ''::text, ''::text, ''::text, ''::text, ''::text, ''::text, false, false, ''::text, ''::text
     FROM guest_status_changes s
     WHERE s.cluster_id = sqlc.arg('cluster_id') AND s.vmid = sqlc.arg('vmid') AND s.explained IS FALSE
       AND s.to_status IN ('running', 'stopped', 'suspended', 'paused')
       AND s.observed_at > sqlc.arg('after')
       AND (sqlc.narg('before')::timestamptz IS NULL OR (s.observed_at <= sqlc.narg('before') AND (s.observed_at < sqlc.narg('before')
         OR (sqlc.narg('before_id')::text IS NOT NULL AND s.id::text < sqlc.narg('before_id')))))
     ORDER BY s.observed_at DESC, s.id DESC
     LIMIT sqlc.arg('row_limit'))
)
SELECT f.kind, f.id, f.at, f.action, f.user_id, f.task_status, f.task_exit_status,
       f.recorded_outcome, f.snap_name, f.backup_time, COALESCE(f.via_portal, false)::boolean AS via_portal, f.native,
       f.restore_state, f.restore_outcome,
       COALESCE(u.email, ru.email, '')::text AS actor_email,
       COALESCE(t.email, rt.email, '')::text AS target_email
FROM feed f
LEFT JOIN users u ON u.id = f.user_id
LEFT JOIN removed_users ru ON ru.id = f.user_id
LEFT JOIN users t ON t.id::text = f.target_user_id
LEFT JOIN removed_users rt ON rt.id::text = f.target_user_id
ORDER BY f.at DESC, f.id DESC
LIMIT sqlc.arg('limit');

-- name: LockPortalPasswordResets :exec
-- Serialises one machine's reset reservations across replicas until the transaction ends:
-- the count that follows and the attempt row written after it are one step.
SELECT pg_advisory_xact_lock(hashtextextended('portal-password:' || (sqlc.arg('machine_id')::uuid)::text, 0));

-- name: CountPortalPasswordResets :one
-- A machine's password reset attempts since @since. The attempt row is written before
-- Proxmox is asked, so a failure or a crash is counted too; the audit rows are the
-- count, so it survives a restart and holds across replicas.
SELECT count(*)::bigint
FROM audit_log
WHERE resource_type = 'portal_machine' AND resource_id = (sqlc.arg('machine_id')::uuid)::text
  AND action = 'portal_password_reset_attempt'
  AND created_at >= sqlc.arg('since');
