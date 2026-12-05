-- InsertPBSTaskHistory records a task Nexara started on a PBS server (trackPBSTask).
-- A PBS row carries pbs_server_id and no cluster_id (migrations/000170); its UPID has
-- no VMID field a guest could own, so vmid stays NULL. ON CONFLICT: a second dispatch
-- of the same UPID, or the collector, never replaces a row already on record.
-- name: InsertPBSTaskHistory :exec
INSERT INTO task_history (pbs_server_id, user_id, upid, description, status, node, task_type)
VALUES ($1, $2, $3, $4, 'running', $5, $6)
ON CONFLICT (upid) DO NOTHING;

-- ListRunningPBSTaskHistory is one PBS server's tasks the collector still has to settle,
-- oldest first so a backlog drains in order.
-- name: ListRunningPBSTaskHistory :many
SELECT * FROM task_history
WHERE pbs_server_id = $1 AND status = 'running'
ORDER BY started_at, id
LIMIT sqlc.arg('row_limit')::int;

-- GetPBSFailedTaskStats is pbs_task_failed's read: per server, how many tasks on record
-- (Nexara's and the server's own scheduled runs) failed in a window, and the latest failure. A row whose exit text is one
-- of excluded_exits is not a failure: PBS's "unknown", Nexara's "outcome unknown, check
-- the server" (neither says the task failed) and "vanished" (a read PBS refused). The Go
-- caller owns that list (pbsTaskNotFailureExits). Windowed on when the task ENDED, as
-- GetClusterFailedTaskStats is. A server with no failure has no row.
-- name: GetPBSFailedTaskStats :many
SELECT pbs_server_id,
       count(*)::bigint AS failed_count,
       max(COALESCE(finished_at, started_at))::timestamptz AS latest_at,
       (array_agg(task_type ORDER BY COALESCE(finished_at, started_at) DESC))[1]::text AS latest_type,
       (array_agg(exit_status ORDER BY COALESCE(finished_at, started_at) DESC))[1]::text AS latest_exit
FROM task_history
WHERE pbs_server_id = ANY(@pbs_server_ids::uuid[])
  AND status = 'failed'
  AND exit_status <> ALL(@excluded_exits::text[])
  AND COALESCE(finished_at, started_at) >= @since::timestamptz
GROUP BY pbs_server_id;

-- InsertExternalPBSTaskHistory records a task the PBS ran on its own (a scheduled garbage
-- collection, sync, verification or prune job), found in its task list by the collector.
-- Attributed to the system user, stored fully formed when it already ended. ON CONFLICT
-- keeps it idempotent across passes and across two registrations of one PBS, and never
-- replaces a row Nexara dispatched: :execrows is 0 for those, so the caller files no
-- second audit entry.
-- name: InsertExternalPBSTaskHistory :execrows
INSERT INTO task_history (
    pbs_server_id, user_id, upid, description, status, exit_status,
    node, task_type, started_at, finished_at, source
)
VALUES ($1, $2, $3, $4, $5, $6, 'localhost', $7, $8, $9, 'proxmox')
ON CONFLICT (upid) DO NOTHING;

-- PreviousPBSJobRunFailed says whether the run of the same PBS job before the one that
-- started at started_at ended in a failure: the server's newest earlier task_history row of
-- that task_type and worker id (field 8 of a PBS UPID, which names the job), whoever started
-- it. A failure is an exit outside excluded_exits (the Go caller owns that list, as for
-- GetPBSFailedTaskStats). No earlier run, or one still running, is false.
-- name: PreviousPBSJobRunFailed :one
SELECT COALESCE((
    SELECT t.status = 'failed' AND t.exit_status <> ALL(@excluded_exits::text[])
    FROM task_history t
    WHERE t.pbs_server_id = @pbs_server_id::uuid
      AND t.task_type = @task_type::text
      AND split_part(t.upid, ':', 8) = @worker_id::text
      AND t.started_at < @started_at::timestamptz
    ORDER BY t.started_at DESC
    LIMIT 1
), false)::boolean AS failed;

-- ShowFailedRoutinePBSTask puts the routine entry of a PBS task that failed back in the
-- Activity feed, as ShowFailedRoutineTask does for PVE's. idx_audit_log_pbs_upid serves it.
-- name: ShowFailedRoutinePBSTask :exec
UPDATE audit_log SET routine = false
WHERE resource_type = 'pbs_server'
  AND resource_id = sqlc.arg('pbs_server_id')::text
  AND details->>'pbs_upid' = sqlc.arg('upid')::text
  AND routine;
