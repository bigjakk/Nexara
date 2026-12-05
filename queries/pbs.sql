-- name: UpsertPBSSnapshot :one
-- One snapshot of one namespace (ns, '' for the root): a sync between two
-- namespaces of a datastore makes two snapshots with the same type, id and
-- time (migrations/000165).
INSERT INTO pbs_snapshots (pbs_server_id, datastore, ns, backup_type, backup_id, backup_time, size, verified,
                           verify_state, crypt_mode, protected, comment, owner, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now())
ON CONFLICT (pbs_server_id, datastore, ns, backup_type, backup_id, backup_time)
DO UPDATE SET
    size = EXCLUDED.size,
    verified = EXCLUDED.verified,
    verify_state = EXCLUDED.verify_state,
    crypt_mode = EXCLUDED.crypt_mode,
    protected = EXCLUDED.protected,
    comment = EXCLUDED.comment,
    owner = EXCLUDED.owner,
    last_seen_at = now()
RETURNING *;

-- name: UpsertPBSSyncJob :one
-- One sync job as a PBS pass read it: config is the whole job less its run
-- state, in PBS's names (migrations/000165); NULL stores '{}', a config not
-- read, which the "changed" trigger compares with nothing.
INSERT INTO pbs_sync_jobs (pbs_server_id, job_id, store, remote, remote_store, schedule, last_run_state, next_run,
                           comment, config, last_run_endtime, last_run_upid, last_seen_at)
VALUES (@pbs_server_id, @job_id, @store, @remote, @remote_store, @schedule, @last_run_state, @next_run,
        @comment, COALESCE(sqlc.narg('config')::jsonb, '{}'), @last_run_endtime, @last_run_upid, now())
ON CONFLICT (pbs_server_id, job_id)
DO UPDATE SET
    store = EXCLUDED.store,
    remote = EXCLUDED.remote,
    remote_store = EXCLUDED.remote_store,
    schedule = EXCLUDED.schedule,
    last_run_state = EXCLUDED.last_run_state,
    next_run = EXCLUDED.next_run,
    comment = EXCLUDED.comment,
    config = EXCLUDED.config,
    last_run_endtime = EXCLUDED.last_run_endtime,
    last_run_upid = EXCLUDED.last_run_upid,
    last_seen_at = now()
RETURNING *;

-- name: UpsertPBSVerifyJob :one
-- UpsertPBSSyncJob for a verify job.
INSERT INTO pbs_verify_jobs (pbs_server_id, job_id, store, schedule, last_run_state, comment, config,
                             last_run_endtime, last_run_upid, next_run, last_seen_at)
VALUES (@pbs_server_id, @job_id, @store, @schedule, @last_run_state, @comment,
        COALESCE(sqlc.narg('config')::jsonb, '{}'), @last_run_endtime, @last_run_upid, @next_run, now())
ON CONFLICT (pbs_server_id, job_id)
DO UPDATE SET
    store = EXCLUDED.store,
    schedule = EXCLUDED.schedule,
    last_run_state = EXCLUDED.last_run_state,
    comment = EXCLUDED.comment,
    config = EXCLUDED.config,
    last_run_endtime = EXCLUDED.last_run_endtime,
    last_run_upid = EXCLUDED.last_run_upid,
    next_run = EXCLUDED.next_run,
    last_seen_at = now()
RETURNING *;

-- name: SetPBSSyncJobConfig :exec
-- A sync job Nexara just created or changed on the PBS, written as the next
-- PBS pass will read it (config: the job as PBS answers it, read back after
-- the write), so its table shows it at once. Its run state is the pass's: a
-- new job's starts empty, an edited one's is kept. The "added" and "changed"
-- triggers record it as they record a PBS-side edit, and the write's audit row
-- explains it (observedGlobalRules).
INSERT INTO pbs_sync_jobs (pbs_server_id, job_id, store, remote, remote_store, schedule, comment, config, last_seen_at)
VALUES (@pbs_server_id, @job_id, @store, @remote, @remote_store, @schedule, @comment, @config, now())
ON CONFLICT (pbs_server_id, job_id)
DO UPDATE SET
    store = EXCLUDED.store,
    remote = EXCLUDED.remote,
    remote_store = EXCLUDED.remote_store,
    schedule = EXCLUDED.schedule,
    comment = EXCLUDED.comment,
    config = EXCLUDED.config;

-- name: SetPBSVerifyJobConfig :exec
-- SetPBSSyncJobConfig for a verify job.
INSERT INTO pbs_verify_jobs (pbs_server_id, job_id, store, schedule, comment, config, last_seen_at)
VALUES (@pbs_server_id, @job_id, @store, @schedule, @comment, @config, now())
ON CONFLICT (pbs_server_id, job_id)
DO UPDATE SET
    store = EXCLUDED.store,
    schedule = EXCLUDED.schedule,
    comment = EXCLUDED.comment,
    config = EXCLUDED.config;

-- name: DeletePBSSyncJob :exec
-- A sync job Nexara just removed on the PBS, taken out of what the last pass
-- stored so its table stops listing it; the "removed" trigger records it.
DELETE FROM pbs_sync_jobs
WHERE pbs_server_id = @pbs_server_id AND job_id = @job_id;

-- name: DeletePBSVerifyJob :exec
-- DeletePBSSyncJob for a verify job.
DELETE FROM pbs_verify_jobs
WHERE pbs_server_id = @pbs_server_id AND job_id = @job_id;

-- name: ListPBSSnapshotsByServer :many
SELECT * FROM pbs_snapshots
WHERE pbs_server_id = $1
ORDER BY backup_time DESC;

-- name: ListPBSSnapshotsByDatastore :many
SELECT * FROM pbs_snapshots
WHERE pbs_server_id = $1 AND datastore = $2
ORDER BY backup_time DESC;

-- name: ListPBSSyncJobsByServer :many
SELECT * FROM pbs_sync_jobs
WHERE pbs_server_id = $1
ORDER BY job_id;

-- name: ListPBSVerifyJobsByServer :many
SELECT * FROM pbs_verify_jobs
WHERE pbs_server_id = $1
ORDER BY job_id;

-- name: DeleteStalePBSSnapshots :exec
-- Grace-windowed, DB-clock prune (mirrors DeleteStaleVMsForNodes in vms.sql):
-- a momentary non-observation no longer churns PBS inventory rows, and the
-- cutoff is driven from now() so the app and DB clocks aren't mixed. The
-- caller runs it only after the server's datastores were listed. A snapshot
-- a listing showed but failed to write is kept (kept: its datastore, ns, type,
-- id and time), so in a namespace that was listed only what the listing
-- lacked goes, whatever failed to write. A namespace whose snapshots could
-- not be listed (unlistable: its datastore and ns), and every namespace below
-- the root of a datastore whose namespaces could not be listed
-- (namespaces_unlisted: the datastores), keeps its rows, which nothing
-- refreshed, for a day past the last listing that refreshed them, not for
-- ever. A datastore or namespace the PBS no longer lists loses its snapshots.
-- A datastore PBS lists but cannot read now (unavailable: not mounted, or in
-- maintenance offline or unmount) keeps its rows whatever their age.
-- NULL lists spare nothing.
DELETE FROM pbs_snapshots s
WHERE s.pbs_server_id = $1
  AND s.datastore <> ALL(COALESCE(sqlc.arg('unavailable')::text[], '{}'))
  AND s.last_seen_at < now() - make_interval(secs => @grace_seconds::int)
  AND NOT EXISTS (
      SELECT 1
      FROM jsonb_to_recordset(COALESCE(sqlc.arg('kept')::jsonb, '[]'))
           AS k(datastore text, ns text, backup_type text, backup_id text, backup_time bigint)
      WHERE k.datastore = s.datastore AND k.ns = s.ns AND k.backup_type = s.backup_type
        AND k.backup_id = s.backup_id AND k.backup_time = s.backup_time)
  AND (s.last_seen_at < now() - interval '24 hours'
       OR NOT (EXISTS (SELECT 1
                       FROM jsonb_to_recordset(COALESCE(sqlc.arg('unlistable')::jsonb, '[]'))
                            AS u(datastore text, ns text)
                       WHERE u.datastore = s.datastore AND u.ns = s.ns)
               OR (s.ns <> '' AND s.datastore = ANY(COALESCE(sqlc.arg('namespaces_unlisted')::text[], '{}')))));

-- name: DeleteStalePBSSyncJobs :exec
-- Grace-windowed, DB-clock prune (mirrors DeleteStaleVMsForNodes in vms.sql),
-- run after a listing that succeeded: the jobs it showed but failed to write
-- (kept) stay, so only what the listing lacked goes, whatever failed to write.
DELETE FROM pbs_sync_jobs
WHERE pbs_server_id = $1
  AND job_id <> ALL(COALESCE(sqlc.arg('kept')::text[], '{}'))
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: DeleteStalePBSVerifyJobs :exec
-- DeleteStalePBSSyncJobs for the verify jobs.
DELETE FROM pbs_verify_jobs
WHERE pbs_server_id = $1
  AND job_id <> ALL(COALESCE(sqlc.arg('kept')::text[], '{}'))
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int);

-- name: ListPBSSnapshotsByBackupID :many
SELECT * FROM pbs_snapshots
WHERE backup_id = $1
ORDER BY backup_time DESC;

-- name: GetLatestPBSDatastoreMetrics :many
SELECT DISTINCT ON (datastore)
    time, pbs_server_id, datastore, total, used, avail
FROM pbs_datastore_metrics
WHERE pbs_server_id = $1
ORDER BY datastore, time DESC;

-- name: GetPBSDatastoreMetricsHistory :many
-- Downsampled in the database, deliberately. The raw hypertable holds one row
-- per datastore per PBS sync — every METRICS_COLLECT_INTERVAL, but no more
-- often than every 30s — so a 7-day window runs to some twenty thousand rows
-- per datastore. That is megabytes of JSON the
-- browser then parses, formats and lays out on its only thread. The caller
-- derives bucket_seconds from the timeframe so every window comes back at
-- chart resolution (~60-170 points per datastore) instead. Averaging is the
-- right reducer here: these are capacity gauges, not counters.
--
-- The GROUP BY and ORDER BY ordinals are load-bearing — do not "clarify" them
-- to `GROUP BY time`. PostgreSQL resolves an ambiguous GROUP BY name to the
-- INPUT column, so that spelling would group by the raw per-sample timestamp,
-- silently restoring one group per row and the whole 20k-row response, with no
-- error to notice. (ORDER BY resolves the other way, preferring the output
-- alias; the ordinals sidestep the asymmetry.)
SELECT
    time_bucket(make_interval(secs => @bucket_seconds::int), time)::timestamptz AS time,
    pbs_server_id,
    datastore,
    AVG(total)::BIGINT AS total,
    AVG(used)::BIGINT AS used,
    AVG(avail)::BIGINT AS avail
FROM pbs_datastore_metrics
WHERE pbs_server_id = @pbs_server_id
  AND time >= @start_time
  AND time <= @end_time
GROUP BY 1, pbs_server_id, datastore
-- datastore breaks the tie: every datastore shares a bucket key, and the
-- HashAggregate above leaves their relative order unspecified otherwise, so
-- two identical requests could return rows in different orders.
ORDER BY 1 ASC, datastore ASC;

-- MarkPBSJobBaseline says a server's jobs of one type were just listed and
-- written whole (migrations/000126): a job that appears after this is one made
-- on the PBS, and its window starts here. Only syncPBSServer calls it, after a
-- listing whose every row was written.
-- name: MarkPBSJobBaseline :exec
INSERT INTO pbs_job_baselines (pbs_server_id, job_type, last_read_at)
VALUES (sqlc.arg('pbs_server_id'), sqlc.arg('job_type'), now())
ON CONFLICT (pbs_server_id, job_type) DO UPDATE SET last_read_at = now();

-- name: DeletePBSSnapshot :exec
-- A snapshot a delete just removed on the PBS, taken out of what the last sync
-- stored too, so the lists stop offering it before the next sync prunes it (a
-- second delete of it fails on the PBS). Only the namespace it was deleted
-- from: another namespace may hold a snapshot of the same type, id and time.
DELETE FROM pbs_snapshots
WHERE pbs_server_id = sqlc.arg(pbs_server_id)
  AND datastore = sqlc.arg(datastore)
  AND ns = sqlc.arg(ns)
  AND backup_type = sqlc.arg(backup_type)
  AND backup_id = sqlc.arg(backup_id)
  AND backup_time = sqlc.arg(backup_time);

-- name: DeletePBSGroupSnapshots :exec
-- Every snapshot of one backup group the last sync stored, once PBS has
-- removed the group whole (or its namespace, with its groups), so the lists
-- stop offering it before the next sync does. The group of one namespace only.
DELETE FROM pbs_snapshots
WHERE pbs_server_id = sqlc.arg(pbs_server_id)
  AND datastore = sqlc.arg(datastore)
  AND ns = sqlc.arg(ns)
  AND backup_type = sqlc.arg(backup_type)
  AND backup_id = sqlc.arg(backup_id);

-- name: SetPBSGroupOwner :exec
-- A backup group's new owner, written onto the snapshots the last sync stored
-- so the list shows it before the next sync does: the group of one
-- namespace, as a group is one guest's snapshots in one namespace.
UPDATE pbs_snapshots
SET owner = sqlc.arg(owner)
WHERE pbs_server_id = sqlc.arg(pbs_server_id)
  AND datastore = sqlc.arg(datastore)
  AND ns = sqlc.arg(ns)
  AND backup_type = sqlc.arg(backup_type)
  AND backup_id = sqlc.arg(backup_id);
