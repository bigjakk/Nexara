-- 000165_pbs_namespaces.down.sql
-- The snapshots outside the root namespace go first: the old key cannot hold
-- one snapshot key twice, and the collector after this no longer reads them.
DELETE FROM pbs_snapshots WHERE ns <> '';
ALTER TABLE pbs_snapshots DROP CONSTRAINT IF EXISTS pbs_snapshots_snapshot_key;
ALTER TABLE pbs_snapshots
    DROP COLUMN IF EXISTS ns,
    DROP COLUMN IF EXISTS verify_state,
    DROP COLUMN IF EXISTS crypt_mode;
ALTER TABLE pbs_snapshots
    ADD UNIQUE (pbs_server_id, datastore, backup_type, backup_id, backup_time);

ALTER TABLE pve_backup_listings DROP COLUMN IF EXISTS namespace;

-- 000126's function and "changed" triggers, before the columns they no longer
-- name are dropped.
CREATE OR REPLACE FUNCTION record_pbs_job_change()
RETURNS TRIGGER AS $$
DECLARE
    v_type     text := TG_ARGV[0];
    v_old      jsonb;
    v_new      jsonb;
    v_fields   text[];
    v_col      text;
    v_name     text;
    v_last     timestamptz;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        v_old := to_jsonb(OLD);
        v_new := to_jsonb(NEW);
        v_fields := '{}';
        FOR i IN 1 .. TG_NARGS - 1 LOOP
            v_col := split_part(TG_ARGV[i], '=', 1);
            v_name := COALESCE(NULLIF(split_part(TG_ARGV[i], '=', 2), ''), v_col);
            IF v_old->v_col IS DISTINCT FROM v_new->v_col THEN
                v_fields := v_fields || v_name;
            END IF;
        END LOOP;
        IF cardinality(v_fields) > 0 THEN
            INSERT INTO cluster_object_changes (cluster_id, resource_type, resource_id, change, fields, detail,
                                                observed_by, last_seen_at)
            VALUES (NULL, 'pbs_server', NEW.pbs_server_id::text, 'changed', v_fields,
                    jsonb_build_object('job_type', v_type, 'job', NEW.job_id, 'datastore', NEW.store)
                        || CASE WHEN OLD.store IS DISTINCT FROM NEW.store
                                THEN jsonb_build_object('from_datastore', OLD.store) ELSE '{}' END,
                    'trigger', OLD.last_seen_at);
        END IF;
        RETURN NULL;
    END IF;

    IF TG_OP = 'INSERT' THEN
        SELECT b.last_read_at INTO v_last
        FROM pbs_job_baselines b
        WHERE b.pbs_server_id = NEW.pbs_server_id AND b.job_type = v_type;
        IF FOUND THEN
            INSERT INTO cluster_object_changes (cluster_id, resource_type, resource_id, change, detail,
                                                observed_by, last_seen_at)
            VALUES (NULL, 'pbs_server', NEW.pbs_server_id::text, 'added',
                    jsonb_build_object('job_type', v_type, 'job', NEW.job_id, 'datastore', NEW.store),
                    'trigger', v_last);
        END IF;
        RETURN NULL;
    END IF;

    IF EXISTS (SELECT 1 FROM pbs_servers s WHERE s.id = OLD.pbs_server_id) THEN
        INSERT INTO cluster_object_changes (cluster_id, resource_type, resource_id, change, detail,
                                            observed_by, last_seen_at)
        VALUES (NULL, 'pbs_server', OLD.pbs_server_id::text, 'removed',
                jsonb_build_object('job_type', v_type, 'job', OLD.job_id, 'datastore', OLD.store),
                'trigger', OLD.last_seen_at);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_pbs_sync_jobs_changed ON pbs_sync_jobs;
CREATE TRIGGER trg_pbs_sync_jobs_changed
    AFTER UPDATE OF store, remote, remote_store, schedule, comment ON pbs_sync_jobs
    FOR EACH ROW
    WHEN ((OLD.store, OLD.remote, OLD.remote_store, OLD.schedule, OLD.comment)
          IS DISTINCT FROM (NEW.store, NEW.remote, NEW.remote_store, NEW.schedule, NEW.comment))
    EXECUTE FUNCTION record_pbs_job_change('sync', 'store', 'remote', 'remote_store=remote-store',
                                           'schedule', 'comment');

DROP TRIGGER IF EXISTS trg_pbs_verify_jobs_changed ON pbs_verify_jobs;
CREATE TRIGGER trg_pbs_verify_jobs_changed
    AFTER UPDATE OF store, schedule, comment ON pbs_verify_jobs
    FOR EACH ROW
    WHEN ((OLD.store, OLD.schedule, OLD.comment) IS DISTINCT FROM (NEW.store, NEW.schedule, NEW.comment))
    EXECUTE FUNCTION record_pbs_job_change('verify', 'store', 'schedule', 'comment');

ALTER TABLE pbs_sync_jobs
    DROP COLUMN IF EXISTS config,
    DROP COLUMN IF EXISTS last_run_endtime,
    DROP COLUMN IF EXISTS last_run_upid;
ALTER TABLE pbs_verify_jobs
    DROP COLUMN IF EXISTS config,
    DROP COLUMN IF EXISTS last_run_endtime,
    DROP COLUMN IF EXISTS last_run_upid,
    DROP COLUMN IF EXISTS next_run;
