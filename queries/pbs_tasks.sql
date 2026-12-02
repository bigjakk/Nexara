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

-- GetPBSFailedTaskStats is pbs_task_failed's read: per server, how many tasks Nexara
-- started on it failed in a window, and the latest failure. A row whose exit text is one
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
