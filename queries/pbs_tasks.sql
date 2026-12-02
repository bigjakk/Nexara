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
