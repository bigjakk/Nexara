-- The guest kind's own SQL: what only a guest's History needs beyond the
-- shared timeline (queries/history.sql, ListHistory) — where its timeline
-- starts (ListGuestLifecycleEvents), and the collector's two records of what
-- no task row says: the status changes no task explains, and each guest's
-- part of a backup job, read from the job's log.
--
-- A guest is (cluster_id, vmid), never a vms.id: the collector re-issues those
-- (000068/000084), and a VMID is only unique within its cluster — the other
-- cluster's VM 100 is a different guest.

-- ClassifyGuestStatusChanges decides, once, whether a task explains each
-- settled status change on a cluster: one that started (allowing 30s of clock
-- skew between Nexara and the node) before the change was seen, and had not
-- ended before the guest was last seen in its old state, less 2 minutes for
-- how stale that sighting can be (pvestatd's 10s cycle, then the fast sync's
-- interval). last_seen_at rather than observed_at is what keeps a gap honest:
-- after Nexara or the node was unreachable, a change is first seen when it is
-- reachable again, long after the task that made it.
--
-- "Settled" is the caller's settled_before: a change seen more recently stays
-- unclassified, and hidden, until the collector has had time to ingest the
-- Proxmox task that may explain it. A stop from the Proxmox GUI reaches the
-- inventory before its qmstop task reaches task_history; classifying it at once
-- would show it as a stop no task explains, and then never take that back.
--
-- Which task types explain which change is the direction-specific list below,
-- because a task is evidence only for what it can do: an HA restart that begins
-- seconds after a crash does not explain the crash. The "any" set changes a
-- guest's state in either direction as part of its work (a reboot, a restore,
-- a backup in stop or suspend mode or of a stopped VM, which runs it in
-- prelaunch). An unknown type explains nothing — the change stays visible,
-- which is the side to err on for a list whose point is to show the stops a
-- task did not cause. A suspend is in the stopped list too: a hibernating VM
-- stops, and a container's suspend checkpoints it and stops it, after the task
-- watcher's predicted "suspended".
--
-- The last arms are a backup JOB: a vzdump that backs up several guests
-- carries no VMID (UPID worker id empty), so which guests it touched is known
-- only once the collector has read its log (backup_job_logs, 000116). Read in
-- full, a job explains a change only on a guest it backed up, while that
-- guest's own backup ran (guest_backups, a stop or suspend mode backup's stop
-- and start among them). Read only in part — its log too long or too slow to
-- read, or never finished in the day it is given — it explains every change
-- on the node it ran on while it ran, as every job did before its log was
-- read, and a real crash of another guest on that node in the window is
-- hidden by it; up to when its log was read, though, not to its finished_at,
-- which PUT /api/v1/tasks/:upid could set to any time before this release —
-- such rows remain. Not read at
-- all — its log gone, the read refused, a task Proxmox has no log for — it
-- explains nothing, as nothing would without the job: the side this list
-- errs on. A change on a listed node that a job with no mark yet might
-- explain is not decided until the job has one — a running job's guests are
-- not known until it ends — or until give_up_before, and an unmarked job
-- explains nothing then either.
--
-- Only the changes on listed_nodes — the nodes whose tasks this pass's ingest
-- listed (syncTasks) — are decided; one whose node could not list waits, and
-- may then wait past TASK_HISTORY_RETENTION, which is why the search covers
-- task_history_archive too. On an offline_nodes member only a change to or
-- from 'unknown' is decided — no task explains one — while its others wait
-- for the tasks it has not handed over (a node rebooting shuts its guests down
-- just before it goes). The archive holds guest tasks only, so a backup JOB
-- explains nothing once pruned but through guest_backups, which is kept. A
-- change older than give_up_before is decided whatever its node: a node the
-- cluster calls online whose task list never loads would otherwise hide its
-- guests' changes for good, and deciding without its tasks errs on the side
-- this list exists for — the change shows. Once made, the decision is stored
-- and does not depend on the task rows surviving.
--
-- The archive and guest_backups branches are bounded to the guest and to
-- tasks that finished after the window opened, which (cluster_id, vmid,
-- finished_at) serves on both: everything in the archive is older than the
-- retention, so a recent change reads none of it.
-- name: ClassifyGuestStatusChanges :execrows
UPDATE guest_status_changes sc
SET explained = EXISTS (
    SELECT 1
    FROM (SELECT th.cluster_id, th.vmid, th.upid, th.node, th.started_at, th.finished_at
          FROM task_history th
          UNION ALL
          SELECT ar.cluster_id, ar.vmid, ar.upid, ar.node, ar.started_at, ar.finished_at
          FROM task_history_archive ar
          WHERE ar.cluster_id = sc.cluster_id AND ar.vmid = sc.vmid
            AND ar.finished_at >= LEAST(sc.last_seen_at, sc.observed_at) - interval '2 minutes') t
    WHERE t.cluster_id = sc.cluster_id
      AND t.started_at <= sc.observed_at + interval '30 seconds'
      AND COALESCE(t.finished_at, now()) >= LEAST(sc.last_seen_at, sc.observed_at) - interval '2 minutes'
      AND (
            (t.vmid = sc.vmid AND is_guest_upid(t.upid) AND (
                    split_part(t.upid, ':', 6) LIKE 'ha%'
                 OR split_part(t.upid, ':', 6) IN ('qmreboot', 'vzreboot', 'qmreset', 'qmrollback',
                                                   'vzrollback', 'qmrestore', 'vzrestore', 'qmigrate',
                                                   'vzmigrate', 'vzdump', 'qmsnapshot', 'vzsnapshot')
                 OR (sc.to_status = 'running'
                     AND split_part(t.upid, ':', 6) IN ('qmstart', 'vzstart', 'qmresume', 'vzresume'))
                 OR (sc.to_status = 'stopped'
                     AND split_part(t.upid, ':', 6) IN ('qmstop', 'qmshutdown', 'vzstop', 'vzshutdown',
                                                       'qmdestroy', 'vzdestroy', 'qmsuspend', 'vzsuspend'))
                 OR (sc.to_status NOT IN ('running', 'stopped')
                     AND split_part(t.upid, ':', 6) IN ('qmsuspend', 'qmpause', 'vzsuspend'))
            ))
         OR (t.vmid IS NULL AND split_part(t.upid, ':', 6) = 'vzdump' AND t.node = sc.node
             AND EXISTS (SELECT 1 FROM backup_job_logs l
                         WHERE l.upid = t.upid AND l.log_read = 'partial'
                           AND l.recorded_at >= LEAST(sc.last_seen_at, sc.observed_at) - interval '2 minutes'))
      )
) OR EXISTS (
    SELECT 1
    FROM guest_backups gb
    WHERE gb.cluster_id = sc.cluster_id AND gb.vmid = sc.vmid
      AND gb.started_at <= sc.observed_at + interval '30 seconds'
      AND gb.finished_at >= LEAST(sc.last_seen_at, sc.observed_at) - interval '2 minutes'
)
WHERE sc.cluster_id = sqlc.arg('cluster_id')
  AND sc.explained IS NULL
  AND sc.observed_at < sqlc.arg('settled_before')::timestamptz
  AND (sc.observed_at < sqlc.arg('give_up_before')::timestamptz
       OR (sc.node = ANY(sqlc.arg('offline_nodes')::text[]) AND 'unknown' IN (sc.from_status, sc.to_status))
       OR (sc.node = ANY(sqlc.arg('listed_nodes')::text[])
           AND NOT EXISTS (
               SELECT 1
               FROM task_history j
               WHERE j.cluster_id = sc.cluster_id
                 AND j.vmid IS NULL AND split_part(j.upid, ':', 6) = 'vzdump' AND j.node = sc.node
                 AND j.started_at <= sc.observed_at + interval '30 seconds'
                 AND COALESCE(j.finished_at, now()) >= LEAST(sc.last_seen_at, sc.observed_at) - interval '2 minutes'
                 AND NOT EXISTS (SELECT 1 FROM backup_job_logs l WHERE l.upid = j.upid))));

-- The collector's reading of backup JOB logs (internal/collector/
-- backup_job_log.go): the finished jobs still to read, the ones it can no
-- longer read, and the write of one job's result.
--
-- A job is a finished vzdump in task_history whose UPID names no guest (vmid
-- NULL) and that has no backup_job_logs mark yet. Its log is on the node its
-- UPID names, and only a row filed under that node is read: the collector
-- asks the row's node, as the reconciler does. Every writer files a task under
-- the node its UPID names — POST /api/v1/tasks refuses any other, though it
-- takes no node at all — so a row that does not is never read, only
-- abandoned.
--
-- give_up_before bounds how long a job is tried for, counted from when its
-- row last changed: updated_at, which the row's trigger sets on every write —
-- when the collector saw the job finish, or ingested it finished already,
-- which for a job that ran while Nexara was down is once Nexara is back, so
-- it gets its full time from then rather than none. Not finished_at, which
-- PUT /api/v1/tasks/:upid could set to any time before this release — such
-- rows remain. Past it, a job on a
-- listed node is read one last time and recorded with whatever its log gave
-- (last_try); one whose node is not listed this pass is marked unread.
--
-- Last tries come first, so they cannot be starved by newer jobs whose reads
-- keep failing; then newest first, so a job that just ended is read in the
-- pass after it ends.
-- name: ListUnreadBackupJobs :many
SELECT th.upid, th.node, th.started_at, th.finished_at,
       COALESCE(n.timezone, '')::text AS timezone,
       (th.updated_at < sqlc.arg('give_up_before')::timestamptz)::bool AS last_try
FROM task_history th
LEFT JOIN nodes n ON n.cluster_id = th.cluster_id AND n.name = th.node
WHERE th.cluster_id = sqlc.arg('cluster_id')
  AND th.vmid IS NULL
  AND split_part(th.upid, ':', 6) = 'vzdump'
  AND th.status <> 'running'
  AND th.source <> 'filed' -- read once whoever ran it takes the row over
  AND th.node = split_part(th.upid, ':', 2)
  AND th.node = ANY(sqlc.arg('listed_nodes')::text[])
  AND NOT EXISTS (SELECT 1 FROM backup_job_logs l WHERE l.upid = th.upid)
ORDER BY last_try DESC, th.started_at DESC
LIMIT sqlc.arg('max_jobs')::int;

-- name: AbandonUnreadBackupJobs :execrows
INSERT INTO backup_job_logs (upid, log_read)
SELECT th.upid, 'none'
FROM task_history th
WHERE th.cluster_id = sqlc.arg('cluster_id')
  AND th.vmid IS NULL
  AND split_part(th.upid, ':', 6) = 'vzdump'
  AND th.status <> 'running'
  AND th.updated_at < sqlc.arg('give_up_before')::timestamptz
  AND NOT (th.node = split_part(th.upid, ':', 2) AND th.node = ANY(sqlc.arg('listed_nodes')::text[]))
  AND NOT EXISTS (SELECT 1 FROM backup_job_logs l WHERE l.upid = th.upid)
ON CONFLICT (upid) DO NOTHING;

-- RecordBackupJobLog writes one job's guests and its mark in one statement,
-- so a job is never marked without its guests, nor its guests written and the
-- job left to be read again. Each guest's node, source and user are the job's
-- own, from its task row, which the cluster_id must match: the write lands
-- only on the cluster whose collector read the log.
-- name: RecordBackupJobLog :exec
WITH job AS (
    SELECT th.upid, th.cluster_id, th.node, th.source, th.user_id
    FROM task_history th
    WHERE th.upid = sqlc.arg('upid') AND th.cluster_id = sqlc.arg('cluster_id')
), guests AS (
    INSERT INTO guest_backups (upid, vmid, cluster_id, node, source, user_id, status, exit_status,
                               started_at, finished_at, log_start, log_end)
    SELECT job.upid, g.vmid, job.cluster_id, job.node, job.source, job.user_id, g.status,
           g.exit_status, g.started_at, g.finished_at, g.log_start, g.log_end
    FROM job
    CROSS JOIN jsonb_to_recordset(sqlc.arg('guests')::jsonb) AS g(
        vmid int, status text, exit_status text, started_at timestamptz,
        finished_at timestamptz, log_start int, log_end int)
    ON CONFLICT (cluster_id, upid, vmid) DO NOTHING
)
INSERT INTO backup_job_logs (upid, log_read)
SELECT job.upid, sqlc.arg('log_read')::text
FROM job
ON CONFLICT (upid) DO NOTHING;

-- ListGuestLifecycleEvents returns the audit rows that begin or end a guest's
-- occupancy of a VMID, newest first, for the handler to pick where the
-- timeline starts (guestHistoryCutoff). Proxmox hands out the lowest free
-- VMID, so VM 105 today may be the third guest to hold that number, and
-- without a cutoff the first two guests' history would read as this one's.
--
-- A birth is a create or restore of the VMID — by the UPID's worker type,
-- which both Nexara's handlers and the collector's ingest record — or a clone
-- INTO it. A clone's UPID names its SOURCE, so the target is read from the
-- new_id the clone handlers record; a clone made in Proxmox's own GUI records
-- no target and is no birth here, which leaves the previous occupant's destroy
-- as the cutoff instead.
--
-- A restore Nexara ran for the portal (a portal_restores row of that UPID, open or
-- finished with the guest's identity kept) is no birth: the portal's own-backup restore
-- leaves the guest the same one. The NOT EXISTS is only a filter on the rows the lifecycle
-- index already yields in order, one portal_restores_upid probe per candidate restore row.
--
-- Each event comes back with its outcome, because a FAILED one did nothing: a
-- failed destroy ended no guest, a failed create, restore or clone made none.
-- The handler decides with proxmox.TaskSucceeded rather than a SQL copy of
-- that rule. recorded_status is the status the collector stored when it
-- ingested a task, for a task whose row has since been pruned. The archive's
-- verdict comes first: it is what the collector settled before the prune
-- moved the task, and a task_history row of the same UPID filed since then is
-- not (POST /api/v1/tasks refuses a UPID on record; this holds a row that
-- predates that).
--
-- For several guests at once — a folder's — each guest's events together,
-- newest first, each guest's read on its own as one guest's would be. Bounded
-- per guest: the handler only needs the newest birth and the newest destroy
-- that did not fail, and a guest restored nightly would otherwise drag in a
-- year of restores. Each half reads its own partial index newest first
-- (db.EnsureHistoryIndexes: idx_audit_log_lifecycle, idx_audit_log_clones),
-- so a guest's events cost the same however long its history: as one OR, the
-- read took every row of the guest to find them.
-- name: ListGuestLifecycleEvents :many
SELECT v.vmid::int AS vmid, e.created_at, e.is_destroy, e.task_status, e.task_exit_status, e.recorded_status
FROM unnest(sqlc.arg('vmids')::int[]) AS v(vmid)
CROSS JOIN LATERAL (
    SELECT a.id, a.created_at,
           COALESCE(split_part(a.details->>'upid', ':', 6) IN ('qmdestroy', 'vzdestroy'), false)::bool AS is_destroy,
           COALESCE(ar.status, th.status, '')::text                                   AS task_status,
           COALESCE(ar.exit_status, th.exit_status, '')::text                         AS task_exit_status,
           COALESCE(a.details->>'status', '')::text                                   AS recorded_status
    FROM (
        (SELECT l.id FROM audit_log l
         WHERE l.cluster_id = sqlc.arg('cluster_id') AND l.vmid = v.vmid
           AND split_part(l.details->>'upid', ':', 6) IN ('qmcreate', 'vzcreate', 'qmrestore',
                                                          'vzrestore', 'qmdestroy', 'vzdestroy')
           AND NOT EXISTS (SELECT 1 FROM portal_restores pr
                           WHERE pr.upid = l.details->>'upid' AND pr.upid <> ''
                             AND pr.outcome NOT IN ('finalize_failed', 'failed_unknown'))
         ORDER BY l.created_at DESC, l.id
         LIMIT 50)
        UNION ALL
        (SELECT l.id FROM audit_log l
         WHERE l.cluster_id = sqlc.arg('cluster_id') AND l.action IN ('clone', 'clone-to-template')
           AND l.details->>'new_id' = v.vmid::text
         ORDER BY l.created_at DESC, l.id
         LIMIT 50)
    ) pick
    JOIN audit_log a ON a.id = pick.id
    LEFT JOIN task_history th
           ON th.upid = a.details->>'upid' AND th.cluster_id = a.cluster_id
    LEFT JOIN task_history_archive ar
           ON ar.upid = a.details->>'upid' AND ar.cluster_id = a.cluster_id
    ORDER BY a.created_at DESC, a.id
    LIMIT 50
) e
ORDER BY v.vmid, e.created_at DESC, e.id;
