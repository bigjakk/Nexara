-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Purely additive: three partial indexes on task_history for the scans that run
-- on a timer, so their cost follows the rows they want rather than the table,
-- which TASK_HISTORY_RETENTION sizes. Each holds only running or only failed
-- rows, so each stays small. CREATE INDEX takes a write lock on task_history
-- while it builds (CONCURRENTLY cannot run inside a migration's transaction);
-- the table holds one retention window of tasks, so that is a moment.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 176 dirty and every start refuses to boot until that is cleared:
-- `docker compose run --rm nexara migrate force 175`, then start again
-- (docs/installation.md, "Recovering from a failed upgrade").

-- ListRunningTaskHistoryByCluster (queries/tasks.sql): the collector's task
-- reconcile, on every pass for each cluster.
CREATE INDEX IF NOT EXISTS idx_task_history_cluster_running
    ON task_history (cluster_id)
    WHERE status = 'running';

-- GetClusterFailedTaskStats (queries/tasks.sql): every task-failure alert rule,
-- each minute. The expression must stay the query's own,
-- COALESCE(finished_at, started_at), or the planner cannot match it.
CREATE INDEX IF NOT EXISTS idx_task_history_cluster_failed_ended
    ON task_history (cluster_id, (COALESCE(finished_at, started_at)))
    WHERE status = 'failed';

-- GetPBSFailedTaskStats (queries/pbs_tasks.sql): every PBS task-failure rule,
-- each minute. It had no index to use and read the whole table.
CREATE INDEX IF NOT EXISTS idx_task_history_pbs_failed_ended
    ON task_history (pbs_server_id, (COALESCE(finished_at, started_at)))
    WHERE status = 'failed';
