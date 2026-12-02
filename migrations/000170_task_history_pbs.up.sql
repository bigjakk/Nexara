-- Automatic in-place upgrade — no manual steps, no operator action required.
-- task_history gains the PBS server whose task a row tracks, and cluster_id becomes nullable: a PBS task
-- belongs to a server, which may be standalone. Every existing row has a cluster and no server, so the
-- CHECK holds for all of them and no row is rewritten. A replica older than this release, still running
-- during a rolling restart, reads a NULL cluster_id as the zero UUID and lacks the release's filter, so
-- until it restarts it lists PBS task rows to holders of an instance-wide view:task (a global grant
-- permits any cluster id). Nothing is lost or corrupted and no operator action is needed.
-- Matches no CLAUDE.md "Upgrade safety" trigger: the new FK column is NULL on every existing row, and
-- DROP NOT NULL only loosens. If interrupted, the transaction rolls back and the next start retries.
ALTER TABLE task_history ADD COLUMN IF NOT EXISTS pbs_server_id UUID REFERENCES pbs_servers(id) ON DELETE CASCADE;
ALTER TABLE task_history ALTER COLUMN cluster_id DROP NOT NULL;
ALTER TABLE task_history DROP CONSTRAINT IF EXISTS task_history_cluster_or_pbs_server;
ALTER TABLE task_history ADD CONSTRAINT task_history_cluster_or_pbs_server
    CHECK ((cluster_id IS NULL) <> (pbs_server_id IS NULL));

-- The collector's reconcile reads one server's running rows.
CREATE INDEX IF NOT EXISTS idx_task_history_pbs_running
    ON task_history (pbs_server_id) WHERE pbs_server_id IS NOT NULL AND status = 'running';

-- The Activity feed joins a PBS audit row to its task by details->>'pbs_upid'. One scan of audit_log,
-- as 000060's upid index took.
CREATE INDEX IF NOT EXISTS idx_audit_log_pbs_upid
    ON audit_log ((details->>'pbs_upid')) WHERE (details->>'pbs_upid') IS NOT NULL;
