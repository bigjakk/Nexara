-- Automatic in-place upgrade — no manual steps, no operator action required.
-- PBS namespaces in Nexara's PBS inventory, and a sync or verify job's whole configuration.
-- pbs_snapshots gains ns ('' = root), verify_state and crypt_mode, each with a default, so every existing row is a
-- root-namespace snapshot, which is all Nexara ever read. Its unique key gains ns: rows unique under the old key are
-- unique under the new one, so nothing is deduplicated or removed. pve_backup_listings gains namespace.
-- pbs_sync_jobs and pbs_verify_jobs gain config ('{}' until the next PBS pass fills it), last_run_endtime and
-- last_run_upid. record_pbs_job_change now compares config too; a config never filled names nothing, so the first
-- pass after this upgrade records no change.
-- One transaction: an interrupted run leaves the schema as it was. An older replica still running during a rolling
-- update fails its PBS snapshot writes (their conflict target is gone) until it stops; it keeps the rows it could not
-- write, and the next pass of an upgraded collector writes them. Nothing is lost.
-- Down: drops the columns, deletes the snapshot rows outside the root namespace (the old key cannot hold them; the
-- collector would no longer read them), and restores 000126's function and triggers.
--
-- pbs_verify_jobs also gains next_run, which pbs_sync_jobs has had since 000007: PBS answers it for both jobs.

-- ── Snapshots: one row per snapshot per namespace ──────────────────────
-- verify_state is PBS's last verification, ok or failed ('' never verified);
-- crypt_mode is the snapshot's files as PBS's Content view sums them: none,
-- mixed, sign-only or encrypt ('' until the next PBS pass reads it).
ALTER TABLE pbs_snapshots
    ADD COLUMN IF NOT EXISTS ns TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS verify_state TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS crypt_mode TEXT NOT NULL DEFAULT '';

-- 000007's UNIQUE (pbs_server_id, datastore, backup_type, backup_id,
-- backup_time), dropped by its columns: its name is the one PostgreSQL made up.
DO $$
DECLARE
    v_name text;
BEGIN
    FOR v_name IN
        SELECT con.conname
        FROM pg_constraint con
        WHERE con.conrelid = 'pbs_snapshots'::regclass
          AND con.contype = 'u'
          AND cardinality(con.conkey) = 5
          AND ARRAY(SELECT att.attname::text FROM pg_attribute att
                    WHERE att.attrelid = con.conrelid AND att.attnum = ANY(con.conkey))
              @> ARRAY['pbs_server_id', 'datastore', 'backup_type', 'backup_id', 'backup_time']
    LOOP
        EXECUTE format('ALTER TABLE pbs_snapshots DROP CONSTRAINT %I', v_name);
    END LOOP;
END $$;

ALTER TABLE pbs_snapshots
    ADD CONSTRAINT pbs_snapshots_snapshot_key UNIQUE (pbs_server_id, datastore, ns, backup_type, backup_id, backup_time);

COMMENT ON COLUMN pbs_snapshots.ns IS 'The PBS namespace the snapshot is in, its levels joined by /; empty for the root';

-- ── Proxmox VE's pbs storages: the namespace one reads ─────────────────
ALTER TABLE pve_backup_listings
    ADD COLUMN IF NOT EXISTS namespace TEXT NOT NULL DEFAULT '';

-- ── Jobs: their whole configuration and the last run ───────────────────
-- config is the job as PBS answers it on /admin/sync or /admin/verify, less
-- the run state (last-run-state, last-run-upid, last-run-endtime, next-run),
-- in PBS's own key names.
ALTER TABLE pbs_sync_jobs
    ADD COLUMN IF NOT EXISTS config JSONB NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS last_run_endtime BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_run_upid TEXT NOT NULL DEFAULT '';

ALTER TABLE pbs_verify_jobs
    ADD COLUMN IF NOT EXISTS config JSONB NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS last_run_endtime BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_run_upid TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS next_run BIGINT NOT NULL DEFAULT 0;

-- record_pbs_job_change is 000126's, plus config: after the compared columns,
-- a "changed" row names each config key whose value differs, in PBS's
-- spelling, sorted, less the names the compared columns stand for (the same
-- values, already named). A config that is '{}' on either side, the one a row
-- has until a PBS pass fills it, names nothing.
CREATE OR REPLACE FUNCTION record_pbs_job_change()
RETURNS TRIGGER AS $$
DECLARE
    v_type     text := TG_ARGV[0];
    v_old      jsonb;
    v_new      jsonb;
    v_fields   text[];
    v_named    text[];
    v_col      text;
    v_name     text;
    v_last     timestamptz;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        v_old := to_jsonb(OLD);
        v_new := to_jsonb(NEW);
        v_fields := '{}';
        v_named := '{}';
        FOR i IN 1 .. TG_NARGS - 1 LOOP
            v_col := split_part(TG_ARGV[i], '=', 1);
            v_name := COALESCE(NULLIF(split_part(TG_ARGV[i], '=', 2), ''), v_col);
            v_named := v_named || v_name;
            IF v_old->v_col IS DISTINCT FROM v_new->v_col THEN
                v_fields := v_fields || v_name;
            END IF;
        END LOOP;
        IF jsonb_typeof(v_old->'config') = 'object' AND jsonb_typeof(v_new->'config') = 'object'
           AND v_old->'config' <> '{}'::jsonb AND v_new->'config' <> '{}'::jsonb THEN
            v_fields := v_fields || COALESCE((
                SELECT array_agg(k.key ORDER BY k.key)
                FROM (SELECT jsonb_object_keys(v_old->'config') AS key
                      UNION
                      SELECT jsonb_object_keys(v_new->'config')) k
                WHERE v_old->'config'->k.key IS DISTINCT FROM v_new->'config'->k.key
                  AND k.key <> ALL(v_named)), '{}');
        END IF;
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

-- The "changed" triggers fire on config as well; the run state (last_run_*,
-- next_run, last_seen_at) is still never compared.
DROP TRIGGER IF EXISTS trg_pbs_sync_jobs_changed ON pbs_sync_jobs;
CREATE TRIGGER trg_pbs_sync_jobs_changed
    AFTER UPDATE OF store, remote, remote_store, schedule, comment, config ON pbs_sync_jobs
    FOR EACH ROW
    WHEN ((OLD.store, OLD.remote, OLD.remote_store, OLD.schedule, OLD.comment, OLD.config)
          IS DISTINCT FROM (NEW.store, NEW.remote, NEW.remote_store, NEW.schedule, NEW.comment, NEW.config))
    EXECUTE FUNCTION record_pbs_job_change('sync', 'store', 'remote', 'remote_store=remote-store',
                                           'schedule', 'comment');

DROP TRIGGER IF EXISTS trg_pbs_verify_jobs_changed ON pbs_verify_jobs;
CREATE TRIGGER trg_pbs_verify_jobs_changed
    AFTER UPDATE OF store, schedule, comment, config ON pbs_verify_jobs
    FOR EACH ROW
    WHEN ((OLD.store, OLD.schedule, OLD.comment, OLD.config) IS DISTINCT FROM (NEW.store, NEW.schedule, NEW.comment, NEW.config))
    EXECUTE FUNCTION record_pbs_job_change('verify', 'store', 'schedule', 'comment');
