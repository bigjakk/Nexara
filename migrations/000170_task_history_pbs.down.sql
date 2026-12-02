DROP INDEX IF EXISTS idx_audit_log_pbs_upid;
DROP INDEX IF EXISTS idx_task_history_pbs_running;
ALTER TABLE task_history DROP CONSTRAINT IF EXISTS task_history_cluster_or_pbs_server;
-- A PBS task has no cluster, so NOT NULL cannot be restored with it present; its audit rows stay.
DELETE FROM task_history WHERE cluster_id IS NULL;
ALTER TABLE task_history ALTER COLUMN cluster_id SET NOT NULL;
ALTER TABLE task_history DROP COLUMN IF EXISTS pbs_server_id;
