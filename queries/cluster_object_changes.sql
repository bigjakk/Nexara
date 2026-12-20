-- Changes to the cluster page's objects that reach no audit row (migrations/000119,
-- 000120): a replication job edited in the Proxmox GUI, an OSD that went down, a
-- pool whose size was changed there. Keyed as audit_log is — cluster_id,
-- resource_type, resource_id — so a History reads both with one selector.

-- MarkClusterObjectBaseline says a cluster's objects of one kind have been read
-- at least once, and when the last pass finished reading them: the replication
-- trigger records an object appearing only after the first, and dates it from
-- the last. Called at the end of every pass that wrote them all.
-- name: MarkClusterObjectBaseline :exec
INSERT INTO cluster_object_baselines (cluster_id, resource_type)
VALUES ($1, $2)
ON CONFLICT (cluster_id, resource_type) DO UPDATE SET last_read_at = now();

-- SaveClusterObjectReading keeps the last reading of a cluster's objects of one
-- kind (the Ceph pass: OSDs, pools) and when it was taken, for the next pass to
-- diff against, a restart included. GetClusterObjectReading hands it back; no row
-- is a kind never read.
-- name: SaveClusterObjectReading :exec
INSERT INTO cluster_object_baselines (cluster_id, resource_type, reading, last_read_at)
VALUES (sqlc.arg('cluster_id'), sqlc.arg('resource_type'), sqlc.arg('reading')::jsonb, sqlc.arg('read_at'))
ON CONFLICT (cluster_id, resource_type) DO UPDATE SET reading = EXCLUDED.reading, last_read_at = EXCLUDED.last_read_at;

-- name: GetClusterObjectReading :one
SELECT reading, last_read_at
FROM cluster_object_baselines
WHERE cluster_id = $1 AND resource_type = $2 AND reading IS NOT NULL;

-- InsertClusterObjectChange records one change a writer saw — the Ceph pass diffing
-- two readings, the observer diffing Proxmox's configuration against Nexara's;
-- the replication trigger writes its own rows. last_seen_at is when the object
-- was last seen as it was; vmid is set for a guest only; fields are the names of
-- the fields that differ (empty for added and removed).
-- name: InsertClusterObjectChange :exec
INSERT INTO cluster_object_changes (cluster_id, resource_type, resource_id, vmid, change, fields, detail, node, observed_by, last_seen_at)
VALUES (sqlc.arg('cluster_id'), sqlc.arg('resource_type'), sqlc.arg('resource_id'), sqlc.narg('vmid')::int,
        sqlc.arg('change'), sqlc.arg('fields')::text[], sqlc.arg('detail')::jsonb, sqlc.arg('node'),
        sqlc.arg('observed_by'), sqlc.arg('last_seen_at'));

-- ClassifyClusterObjectChanges decides, once, whether something on record
-- explains each settled change, and which audit row does (explained_by). A change
-- is explained only by an audit row whose action does what changed, for each
-- thing that changed (the rules below, as ClassifyGuestStatusChanges does with its
-- direction-dependent task lists): an OSD that went down by osd_stop, osd_restart
-- or osd_destroy, or by a reboot or shutdown of its host; one that came up by
-- osd_start, osd_restart or osd_create; in and out by osd_in, osd_out,
-- osd_create, osd_destroy; a pool's settings by an update; an object appearing or
-- going by its create or delete; a replication job's field by an update whose
-- details name that field. An unrelated row (osd_in beside an OSD that crashed,
-- a trigger beside an edit made in the GUI) explains nothing. A change that
-- changed several things needs every one of them explained.
--
-- A task in Proxmox that Nexara ingested files under the same key and counts
-- while it runs: its audit row is made at the start, and an OSD takes minutes to
-- appear. A new OSD cannot be keyed by its number in the task that made it (the
-- cephcreateosd UPID names the device), so osd_create is matched by the host it
-- ran on ("device"). A row that stands for a task must also have a UPID that names
-- the object as Proxmox spells it for that task (osd.12, a pool's name), as its
-- key does: a task of another object explains nothing. A task that failed
-- explains nothing either, where a failed task cannot have made the change: a stop
-- that left the OSD running, a start or a restart that did not bring it up, a
-- create (which is matched by host alone, and whose leftover — an OSD entry that is
-- down and out — is what the History should show). It still explains where a failed
-- task can leave a partial change: a restart that stopped the OSD and could not
-- start it (down), a destroy that got part-way (down, out, gone), and a pool's
-- create, update or delete, which Ceph applies in steps. A create explains an OSD
-- only if the OSD is new, its add on record after the task began: an old OSD coming
-- up while a create ran on its host is not that create's.
--
-- An OSD going down or coming up is also explained by a rolling update that was
-- rebooting its host (the job's own audit row is then explained_by): from the
-- reboot's start, which must be no more than an hour before the window, to the
-- health check that ends it plus 5 minutes for OSDs to start. Draining and
-- upgrading do not take an OSD down, and the restore that follows is hours of VM
-- moves in which an OSD crash is no part of the update; neither explains one. Up
-- and down only, and in and out only as Ceph's own (below): a reboot does not mark
-- an OSD out, an admin does.
--
-- A consequence can come long after its cause, so a rule marked lagged does not ask
-- the cause to reach the object's last sighting, only to have begun within the 30
-- minutes before the change was seen: an OSD comes back up minutes after the reboot
-- that took it down, and Ceph marks a down OSD out once it has been down for
-- mon_osd_down_out_interval (600 s by default). That is the only way a stop or a
-- reboot explains an OSD going out — it must have been down for 9 to 15 minutes,
-- as an earlier change on record says, not up since, and the cluster not under
-- noout when it went out (the change says: the collector reads the flag with the
-- OSDs; a noout set on one OSD alone is not reported by Proxmox, so is not seen) —
-- and the only
-- way a start, a restart or a reboot explains its going back in: as it came up. An
-- OSD marked out by someone while it was up, or in again while it stayed up (no
-- coming up in the same reading or the two minutes before), is not explained by the
-- stop or the start beside it. A replication job's removal is
-- lagged too: Proxmox holds a deleted job until it has cleaned up its replicas.
--
-- The window: the row was made no earlier than the object was last seen as it was
-- (less 2 minutes for how stale that sighting can be) and no later than the
-- change was seen (plus 30 seconds of clock skew) — and never more than 30
-- minutes before it was seen. After an outage the first part spans the whole gap,
-- and an action hours old is not what a change seen now was; 30 minutes covers
-- what a real one takes (a replication job gone is noticed up to 15 minutes late,
-- an OSD appears minutes after its create). A change the cap leaves unexplained
-- is shown: the side to err on.
--
-- The observer's rows (observed_by = 'observer') are not classified here: it
-- decides them itself, with rules per kind of object.
--
-- explained_unnamed keeps, by the row that explained it, each field a row
-- covered without naming it (000124): a row names only the field its rule
-- reads from its fields list (names_field); a task of the object's own, an
-- update its rule does not read so, and a row reaching the object from
-- elsewhere (its host's, its device's, a rolling update's) name none.
--
-- "Settled" is the caller's settled_before: a change seen more recently stays
-- unclassified, and hidden, until the collector has had time to ingest the
-- Proxmox task that may explain it. A change on a node waits for that node's
-- task list (listed_nodes) until give_up_before; an object no node owns has no
-- list to wait for.
-- name: ClassifyClusterObjectChanges :execrows
WITH rules(resource_type, change, field, direction, audit_type, action, match, names_field, upid_id, failed_counts, lagged, cond) AS (VALUES
    ('ceph_osd',    'changed', 'up',       'false', 'ceph_osd',    'osd_stop',     'object', false, 'osd.%s', false, false, ''),
    ('ceph_osd',    'changed', 'up',       'false', 'ceph_osd',    'osd_restart',  'object', false, 'osd.%s', true,  false, ''),
    ('ceph_osd',    'changed', 'up',       'false', 'ceph_osd',    'osd_destroy',  'object', false, 'osd.%s', true,  false, ''),
    ('ceph_osd',    'changed', 'up',       'false', 'ceph_osd',    'osd_bulk_restart', 'host', false, '',   true,  false, ''),
    ('ceph_osd',    'changed', 'up',       'false', 'node',        'reboot',       'host',   false, '',       false, false, ''),
    ('ceph_osd',    'changed', 'up',       'false', 'node',        'shutdown',     'host',   false, '',       false, false, ''),
    ('ceph_osd',    'changed', 'up',       'true',  'ceph_osd',    'osd_start',    'object', false, 'osd.%s', false, false, ''),
    ('ceph_osd',    'changed', 'up',       'true',  'ceph_osd',    'osd_restart',  'object', false, 'osd.%s', false, false, ''),
    ('ceph_osd',    'changed', 'up',       'true',  'ceph_osd',    'osd_create',   'device', false, '',       false, false, ''),
    ('ceph_osd',    'changed', 'up',       'true',  'ceph_osd',    'osd_bulk_restart', 'host', false, '',   false, false, ''),
    ('ceph_osd',    'changed', 'up',       'true',  'node',        'reboot',       'host',   false, '',       false, true,  ''),
    ('ceph_osd',    'changed', 'in',       'false', 'ceph_osd',    'osd_out',      'object', false, '',       false, false, ''),
    ('ceph_osd',    'changed', 'in',       'false', 'ceph_osd',    'osd_destroy',  'object', false, 'osd.%s', true,  false, ''),
    ('ceph_osd',    'changed', 'in',       'false', 'ceph_osd',    'osd_stop',     'object', false, 'osd.%s', false, true,  'auto_out'),
    ('ceph_osd',    'changed', 'in',       'false', 'ceph_osd',    'osd_restart',  'object', false, 'osd.%s', true,  true,  'auto_out'),
    ('ceph_osd',    'changed', 'in',       'false', 'node',        'reboot',       'host',   false, '',       false, true,  'auto_out'),
    ('ceph_osd',    'changed', 'in',       'false', 'node',        'shutdown',     'host',   false, '',       false, true,  'auto_out'),
    ('ceph_osd',    'changed', 'in',       'true',  'ceph_osd',    'osd_in',       'object', false, '',       false, false, ''),
    ('ceph_osd',    'changed', 'in',       'true',  'ceph_osd',    'osd_create',   'device', false, '',       false, false, ''),
    ('ceph_osd',    'changed', 'in',       'true',  'ceph_osd',    'osd_start',    'object', false, 'osd.%s', false, false, 'auto_in'),
    ('ceph_osd',    'changed', 'in',       'true',  'ceph_osd',    'osd_restart',  'object', false, 'osd.%s', false, false, 'auto_in'),
    ('ceph_osd',    'changed', 'in',       'true',  'node',        'reboot',       'host',   false, '',       false, true,  'auto_in'),
    ('ceph_osd',    'added',   '',         '',      'ceph_osd',    'osd_create',   'device', false, '',       false, false, ''),
    ('ceph_osd',    'removed', '',         '',      'ceph_osd',    'osd_destroy',  'object', false, 'osd.%s', true,  false, ''),
    ('ceph_pool',   'changed', 'size',              '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'changed', 'min_size',          '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'changed', 'pg_num',            '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'changed', 'pg_num_min',        '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'changed', 'pg_autoscale_mode', '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'changed', 'crush_rule',        '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'changed', 'target_size',       '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'changed', 'target_size_ratio', '', 'ceph_pool', 'update', 'object', false, '%s', true, false, ''),
    ('ceph_pool',   'added',   '',         '',      'ceph_pool',   'create',       'object', false, '%s', true,  false, ''),
    ('ceph_pool',   'removed', '',         '',      'ceph_pool',   'delete',       'object', false, '%s', true,  false, ''),
    ('replication', 'added',   '',         '',      'replication', 'created',      'object', false, '',       false, false, ''),
    ('replication', 'removed', '',         '',      'replication', 'deleted',      'object', false, '',       false, true,  ''),
    ('replication', 'changed', 'schedule', '',      'replication', 'updated',      'object', true,  '',       false, false, ''),
    ('replication', 'changed', 'rate',     '',      'replication', 'updated',      'object', true,  '',       false, false, ''),
    ('replication', 'changed', 'disable',  '',      'replication', 'updated',      'object', true,  '',       false, false, ''),
    ('replication', 'changed', 'skip-freeze-fs', '', 'replication', 'updated',      'object', true,  '',       false, false, ''),
    ('replication', 'changed', 'comment',  '',      'replication', 'updated',      'object', true,  '',       false, false, '')
), todo AS (
    -- What each pending change needs explained: each field that changed, or the
    -- change itself; an up or in field also by the way it went.
    SELECT c.id, c.cluster_id, c.resource_type, c.resource_id, c.change, c.node, c.observed_at,
           GREATEST(LEAST(c.last_seen_at, c.observed_at) - interval '2 minutes',
                    c.observed_at - interval '30 minutes') AS since,
           p.field,
           CASE WHEN p.field IN ('up', 'in') THEN c.detail->p.field->>'to' ELSE '' END AS direction,
           -- Ceph's own marking out: the OSD went out after it had been down for the
           -- auto-out interval (600 s by default: a recorded down 9 to 15 minutes
           -- before, allowing a minute for the passes and some for a slower setting),
           -- was not up in between, and the cluster did not have noout set, which
           -- stops Ceph marking anything out and which operators set for maintenance.
           (c.resource_type = 'ceph_osd' AND p.field = 'in' AND c.detail->'in'->>'to' = 'false'
            AND c.detail->'in'->>'noout' = 'false'
            AND EXISTS (SELECT 1 FROM cluster_object_changes d
                        WHERE d.cluster_id = c.cluster_id
                          AND d.resource_type = c.resource_type
                          AND d.resource_id = c.resource_id
                          AND d.change = 'changed'
                          AND d.detail->'up'->>'to' = 'false'
                          AND d.observed_at BETWEEN c.observed_at - interval '15 minutes' AND c.observed_at - interval '9 minutes'
                          AND NOT EXISTS (SELECT 1 FROM cluster_object_changes u
                                          WHERE u.cluster_id = d.cluster_id
                                            AND u.resource_type = d.resource_type
                                            AND u.resource_id = d.resource_id
                                            AND u.change = 'changed'
                                            AND u.detail->'up'->>'to' = 'true'
                                            AND u.observed_at > d.observed_at
                                            AND u.observed_at <= c.observed_at))) AS auto_out,
           -- and its marking back in, which comes with the OSD coming up: in the same
           -- reading, or the pass after it (an up recorded within the 2 minutes before).
           (c.resource_type = 'ceph_osd' AND p.field = 'in' AND c.detail->'in'->>'to' = 'true'
            AND (c.detail->'up'->>'to' = 'true'
                 OR EXISTS (SELECT 1 FROM cluster_object_changes u
                            WHERE u.cluster_id = c.cluster_id
                              AND u.resource_type = c.resource_type
                              AND u.resource_id = c.resource_id
                              AND u.change = 'changed'
                              AND u.detail->'up'->>'to' = 'true'
                              AND u.observed_at BETWEEN c.observed_at - interval '2 minutes' AND c.observed_at))) AS auto_in
    FROM cluster_object_changes c
    CROSS JOIN LATERAL (
        SELECT f AS field FROM unnest(c.fields) AS f WHERE c.change = 'changed'
        UNION ALL
        SELECT '' WHERE c.change <> 'changed' OR cardinality(c.fields) = 0
    ) p
    WHERE c.cluster_id = sqlc.arg('cluster_id')::uuid
      AND c.explained IS NULL
      AND c.observed_by <> 'observer'
      AND c.observed_at < sqlc.arg('settled_before')::timestamptz
      AND (c.node = ''
           OR c.node = ANY(sqlc.arg('listed_nodes')::text[])
           OR c.observed_at < sqlc.arg('give_up_before')::timestamptz)
), found AS (
    -- Each field's explaining row, and whether it covered the field without
    -- naming it: a row of the object's own that does not name it, or any row
    -- reaching the object from elsewhere (its host's, its device's, a rolling
    -- update's).
    SELECT t.id, COALESCE(e.audit_id, ru.audit_id) AS audit_id, COALESCE(e.at, ru.at) AS at, t.field,
           COALESCE(e.audit_id, ru.audit_id) IS NOT NULL AND t.field <> ''
               AND NOT (e.audit_id IS NOT NULL AND e.own AND t.field = ANY(e.row_names)) AS unnamed
    FROM todo t
    LEFT JOIN LATERAL (
        SELECT a.id AS audit_id, a.created_at AS at, r.match = 'object' AS own,
               CASE WHEN r.names_field THEN ARRAY[t.field] ELSE '{}'::text[] END AS row_names
        FROM rules r
        JOIN audit_log a ON a.cluster_id = t.cluster_id
                        AND a.resource_type = r.audit_type
                        AND a.action = r.action
        LEFT JOIN task_history th ON th.cluster_id = a.cluster_id AND th.upid = a.details->>'upid'
        WHERE r.resource_type = t.resource_type
          AND r.change = t.change
          AND r.field = t.field
          AND r.direction = t.direction
          AND (CASE r.match
                   WHEN 'object' THEN a.resource_id = t.resource_id
                   WHEN 'host'   THEN t.node <> '' AND a.resource_id = t.node
                   WHEN 'device' THEN t.node <> '' AND a.details->>'node' = t.node
               END)
          AND (NOT r.names_field OR a.details->'fields' ? t.field)
          AND (r.upid_id = '' OR a.details->>'upid' IS NULL
               OR split_part(a.details->>'upid', ':', 7) = format(r.upid_id, t.resource_id))
          AND (r.failed_counts OR th.upid IS NULL OR th.status <> 'failed' OR th.exit_status = 'vanished')
          AND (r.cond = '' OR (r.cond = 'auto_out' AND t.auto_out) OR (r.cond = 'auto_in' AND t.auto_in))
          AND (r.match <> 'device' OR EXISTS (
                   SELECT 1 FROM cluster_object_changes ad
                   WHERE ad.cluster_id = t.cluster_id
                     AND ad.resource_type = t.resource_type
                     AND ad.resource_id = t.resource_id
                     AND ad.change = 'added'
                     AND ad.observed_at BETWEEN COALESCE(th.started_at, a.created_at) - interval '2 minutes' AND t.observed_at))
          AND COALESCE(th.started_at, a.created_at)
              BETWEEN t.observed_at - interval '30 minutes' AND t.observed_at + interval '30 seconds'
          AND (r.lagged OR CASE WHEN th.upid IS NULL THEN a.created_at ELSE COALESCE(th.finished_at, now()) END >= t.since)
        ORDER BY a.created_at DESC
        LIMIT 1
    ) e ON true
    LEFT JOIN LATERAL (
        SELECT a2.id AS audit_id, a2.created_at AS at
        FROM rolling_update_nodes n
        JOIN rolling_update_jobs j ON j.id = n.job_id
        JOIN audit_log a2 ON a2.cluster_id = j.cluster_id
                         AND a2.resource_type = 'rolling_update'
                         AND a2.resource_id = j.id::text
        WHERE j.cluster_id = t.cluster_id
          AND t.node <> ''
          AND n.node_name = t.node
          AND t.resource_type = 'ceph_osd'
          AND t.change = 'changed'
          AND (t.field = 'up'
               OR (t.field = 'in' AND ((t.direction = 'false' AND t.auto_out) OR (t.direction = 'true' AND t.auto_in))))
          AND n.reboot_started_at <= t.observed_at + interval '30 seconds'
          AND n.reboot_started_at >= t.since - interval '1 hour'
          AND COALESCE(n.health_check_at, now()) + interval '5 minutes' >= t.since
        ORDER BY a2.created_at
        LIMIT 1
    ) ru ON true
), verdict AS (
    SELECT f.id,
           bool_and(f.audit_id IS NOT NULL) AS explained,
           (array_agg(f.audit_id ORDER BY f.at DESC) FILTER (WHERE f.audit_id IS NOT NULL))[1] AS explained_by
    FROM found f
    GROUP BY f.id
), unnamed AS (
    -- By explaining row, the fields it covered without naming them
    -- (explained_unnamed, 000124).
    SELECT r.id, jsonb_object_agg(r.audit_id::text, r.fields) AS by_row
    FROM (SELECT id, audit_id, jsonb_agg(DISTINCT field ORDER BY field) AS fields
          FROM found WHERE unnamed GROUP BY id, audit_id) r
    GROUP BY r.id
)
UPDATE cluster_object_changes c
SET explained = v.explained,
    explained_by = CASE WHEN v.explained THEN v.explained_by END,
    explained_unnamed = CASE WHEN v.explained THEN un.by_row END
FROM verdict v
LEFT JOIN unnamed un ON un.id = v.id
WHERE c.id = v.id;

-- ListClusterObjectChanges is the unexplained changes of one cluster's objects of
-- the given kinds, newest first — all of a kind, or one object's when
-- resource_id is set. total is count(*) OVER the filtered set, computed before
-- LIMIT, so the page and its count come from one query.
-- name: ListClusterObjectChanges :many
SELECT c.id, c.cluster_id, c.resource_type, c.resource_id, c.vmid, c.change, c.fields, c.detail, c.node,
       c.observed_by, c.last_seen_at, c.observed_at,
       count(*) OVER ()::bigint AS total
FROM cluster_object_changes c
WHERE c.cluster_id = sqlc.arg('cluster_id')
  AND c.explained = false
  AND c.resource_type = ANY(sqlc.arg('resource_types')::text[])
  AND (sqlc.narg('resource_id')::text IS NULL OR c.resource_id = sqlc.narg('resource_id')::text)
  AND (sqlc.narg('since')::timestamptz IS NULL OR c.observed_at >= sqlc.narg('since')::timestamptz)
  AND (sqlc.narg('until')::timestamptz IS NULL OR c.observed_at < sqlc.narg('until')::timestamptz)
ORDER BY c.observed_at DESC, c.id
LIMIT sqlc.arg('row_limit')::int OFFSET sqlc.arg('row_offset')::int;
