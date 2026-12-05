-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Additive: one nullable column on replication_jobs, and the 000120 function and
-- UPDATE trigger recreated to watch it. Existing rows keep NULL, which means "not
-- read yet": the collector fills it on its next pass and the trigger treats a NULL
-- old value as the first reading, never as a change. Nothing is deleted or
-- rewritten. One transaction; an interrupted run leaves nothing behind.
--
-- skip-freeze-fs (libpve-guest-common-perl 6.0.6) replicates a running guest
-- without freezing its filesystems; 0 or 1, an unset key being 0.
ALTER TABLE replication_jobs
    ADD COLUMN IF NOT EXISTS skip_freeze_fs INT;

CREATE OR REPLACE FUNCTION record_replication_job_change()
RETURNS TRIGGER AS $$
DECLARE
    detail    jsonb  := '{}'::jsonb;
    changed   text[] := '{}';
    prev_read timestamptz;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.schedule IS NOT NULL AND OLD.schedule IS DISTINCT FROM NEW.schedule THEN
            detail  := detail || jsonb_build_object('schedule', jsonb_build_object('from', OLD.schedule, 'to', NEW.schedule));
            changed := array_append(changed, 'schedule');
        END IF;
        IF OLD.rate IS NOT NULL AND OLD.rate IS DISTINCT FROM NEW.rate THEN
            detail  := detail || jsonb_build_object('rate', jsonb_build_object('from', OLD.rate, 'to', NEW.rate));
            changed := array_append(changed, 'rate');
        END IF;
        IF OLD.disable IS NOT NULL AND OLD.disable IS DISTINCT FROM NEW.disable THEN
            detail  := detail || jsonb_build_object('disable', jsonb_build_object('from', OLD.disable, 'to', NEW.disable));
            changed := array_append(changed, 'disable');
        END IF;
        IF OLD.skip_freeze_fs IS NOT NULL AND OLD.skip_freeze_fs IS DISTINCT FROM NEW.skip_freeze_fs THEN
            detail  := detail || jsonb_build_object('skip-freeze-fs', jsonb_build_object('from', OLD.skip_freeze_fs, 'to', NEW.skip_freeze_fs));
            changed := array_append(changed, 'skip-freeze-fs');
        END IF;
        IF OLD.comment IS NOT NULL AND OLD.comment IS DISTINCT FROM NEW.comment THEN
            detail  := detail || jsonb_build_object('comment',
                jsonb_build_object('from', left(OLD.comment, 200), 'to', left(NEW.comment, 200)));
            changed := array_append(changed, 'comment');
        END IF;
        IF cardinality(changed) > 0 THEN
            INSERT INTO cluster_object_changes (cluster_id, resource_type, resource_id, change, fields, detail, observed_by, last_seen_at)
            VALUES (NEW.cluster_id, 'replication', NEW.job_id, 'changed', changed, detail, 'trigger', OLD.last_seen_at);
        END IF;
        RETURN NULL;
    END IF;

    -- No baseline, no change. The baseline's last_read_at is the end of the last
    -- pass, which has not yet written this one's rows: when a job appeared, it was
    -- absent then.
    SELECT b.last_read_at INTO prev_read
    FROM cluster_object_baselines b
    WHERE b.cluster_id = COALESCE(NEW.cluster_id, OLD.cluster_id) AND b.resource_type = 'replication';
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;

    IF TG_OP = 'INSERT' THEN
        INSERT INTO cluster_object_changes (cluster_id, resource_type, resource_id, change, detail, observed_by, last_seen_at)
        VALUES (NEW.cluster_id, 'replication', NEW.job_id, 'added',
                jsonb_build_object('guest', NEW.guest, 'target', NEW.target, 'schedule', NEW.schedule,
                                   'rate', NEW.rate, 'disable', NEW.disable, 'comment', left(NEW.comment, 200)),
                'trigger', prev_read);
    ELSE
        INSERT INTO cluster_object_changes (cluster_id, resource_type, resource_id, change, detail, observed_by, last_seen_at)
        VALUES (OLD.cluster_id, 'replication', OLD.job_id, 'removed',
                jsonb_build_object('guest', OLD.guest, 'target', OLD.target, 'schedule', OLD.schedule,
                                   'rate', OLD.rate, 'disable', OLD.disable, 'comment', left(OLD.comment, 200)),
                'trigger', OLD.last_seen_at);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_replication_jobs_changed ON replication_jobs;
CREATE TRIGGER trg_replication_jobs_changed
    AFTER UPDATE OF schedule, rate, disable, comment, skip_freeze_fs ON replication_jobs
    FOR EACH ROW
    WHEN ((OLD.schedule IS NOT NULL AND OLD.schedule IS DISTINCT FROM NEW.schedule)
       OR (OLD.rate IS NOT NULL AND OLD.rate IS DISTINCT FROM NEW.rate)
       OR (OLD.disable IS NOT NULL AND OLD.disable IS DISTINCT FROM NEW.disable)
       OR (OLD.skip_freeze_fs IS NOT NULL AND OLD.skip_freeze_fs IS DISTINCT FROM NEW.skip_freeze_fs)
       OR (OLD.comment IS NOT NULL AND OLD.comment IS DISTINCT FROM NEW.comment))
    EXECUTE FUNCTION record_replication_job_change();
