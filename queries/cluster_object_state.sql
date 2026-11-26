-- The observer's readings (migrations/000124) and the classification of what it
-- records (internal/collector/observer.go, observer_explain.go). It files edits
-- made directly in Proxmox into cluster_object_changes (000119) with
-- observed_by 'observer'; ClassifyClusterObjectChanges decides the other
-- writers' rows, ClassifyObservedChanges below decides these.

-- ListClusterObjectState is everything the observer last read of one cluster:
-- one row per object, its fields as tags, never values.
-- name: ListClusterObjectState :many
SELECT kind, object_id, fields, node, signature, last_seen_at
FROM cluster_object_state
WHERE cluster_id = $1;

-- ListClusterObjectPresence is what the observer holds of the objects it
-- compares past a cap, read once a process and kept in memory between passes.
-- name: ListClusterObjectPresence :many
SELECT kind, object_id, node, tag, signature
FROM cluster_object_presence
WHERE cluster_id = $1;

-- ListClusterObjectBaselines is the signature each kind of a cluster was last
-- read whole under, and when (000119, 000124). The replication trigger's own
-- mark has neither.
-- name: ListClusterObjectBaselines :many
SELECT resource_type, signature, last_read_at
FROM cluster_object_baselines
WHERE cluster_id = $1;

-- RecordObservedObjects writes one reading of one kind of a cluster — or one
-- batch of its guests — in a single statement, so a change is never recorded
-- without the reading it came from replacing the stored one, nor a reading
-- stored without its change:
--
--   changes  the rows for cluster_object_changes, each with its window;
--   states   the objects new or changed, or taken as a baseline, to store;
--   removed  the objects gone, whose stored reading is dropped;
--   touched  the objects read unchanged by a reading that marks nothing (a
--            node's, or one that left an object unread): only their
--            last_seen_at moves. A cluster's kind read whole moves its mark
--            instead, whose time is theirs;
--   baseline the signature the kind was read whole under, at seen_at, or ''
--            for a reading that marks nothing (a guest batch, a node's objects);
--   presence the objects past a cap that appeared or changed, their whole tag
--            to keep, and presence_removed those that went;
--   notices  the notice gates (observer_notices) as the reading leaves them, or
--            '' for none moved: a notice filed here goes with its gate.
--
-- The sets are disjoint by construction. cluster_id is never NULL here: only a
-- global kind's trigger writes a row with none (000125).
-- name: RecordObservedObjects :exec
WITH changes AS (
    INSERT INTO cluster_object_changes (id, cluster_id, resource_type, resource_id, vmid, change, fields, detail,
                                        node, members_joined, members_left, observed_by, last_seen_at, observed_at)
    SELECT COALESCE(c.id, gen_random_uuid()), sqlc.arg('cluster_id')::uuid, c.resource_type, c.resource_id, c.vmid,
           c.change, COALESCE(c.fields, '{}'), COALESCE(c.detail, '{}'), COALESCE(c.node, ''),
           COALESCE(c.members_joined, '{}'), COALESCE(c.members_left, '{}'), 'observer',
           c.last_seen_at, c.observed_at
    FROM jsonb_to_recordset(sqlc.arg('changes')::jsonb) AS c(
        id uuid, resource_type text, resource_id text, vmid int, change text, fields text[], detail jsonb, node text,
        members_joined text[], members_left text[], last_seen_at timestamptz, observed_at timestamptz)
), saved AS (
    INSERT INTO cluster_object_state (cluster_id, kind, object_id, fields, node, signature, last_seen_at)
    SELECT sqlc.arg('cluster_id')::uuid, sqlc.arg('kind')::text, s.object_id, s.fields, COALESCE(s.node, ''),
           s.signature, s.last_seen_at
    FROM jsonb_to_recordset(sqlc.arg('states')::jsonb) AS s(
        object_id text, fields jsonb, node text, signature text, last_seen_at timestamptz)
    ON CONFLICT (cluster_id, kind, object_id) DO UPDATE
        SET fields = EXCLUDED.fields, node = EXCLUDED.node, signature = EXCLUDED.signature,
            last_seen_at = EXCLUDED.last_seen_at
), dropped AS (
    DELETE FROM cluster_object_state
    WHERE cluster_id = sqlc.arg('cluster_id')::uuid
      AND kind = sqlc.arg('kind')::text
      AND object_id = ANY(sqlc.arg('removed')::text[])
), marked AS (
    INSERT INTO cluster_object_baselines (cluster_id, resource_type, signature, last_read_at)
    SELECT sqlc.arg('cluster_id')::uuid, sqlc.arg('kind')::text, sqlc.arg('baseline')::text,
           sqlc.arg('seen_at')::timestamptz
    WHERE sqlc.arg('baseline')::text <> ''
    ON CONFLICT (cluster_id, resource_type) DO UPDATE
        SET signature = EXCLUDED.signature, last_read_at = EXCLUDED.last_read_at
), present AS (
    INSERT INTO cluster_object_presence (cluster_id, kind, object_id, node, tag, signature)
    SELECT sqlc.arg('cluster_id')::uuid, sqlc.arg('kind')::text, s.object_id, COALESCE(s.node, ''), s.tag, s.signature
    FROM jsonb_to_recordset(sqlc.arg('presence')::jsonb) AS s(object_id text, node text, tag text, signature text)
    ON CONFLICT (cluster_id, kind, object_id) DO UPDATE
        SET node = EXCLUDED.node, tag = EXCLUDED.tag, signature = EXCLUDED.signature
), absent AS (
    DELETE FROM cluster_object_presence
    WHERE cluster_id = sqlc.arg('cluster_id')::uuid
      AND kind = sqlc.arg('kind')::text
      AND object_id = ANY(sqlc.arg('presence_removed')::text[])
), gated AS (
    INSERT INTO cluster_object_baselines (cluster_id, resource_type, signature, last_read_at)
    SELECT sqlc.arg('cluster_id')::uuid, 'observer_notices', sqlc.arg('notices')::text, sqlc.arg('seen_at')::timestamptz
    WHERE sqlc.arg('notices')::text <> ''
    ON CONFLICT (cluster_id, resource_type) DO UPDATE
        SET signature = EXCLUDED.signature, last_read_at = EXCLUDED.last_read_at
)
UPDATE cluster_object_state
SET last_seen_at = sqlc.arg('seen_at')::timestamptz
WHERE cluster_id = sqlc.arg('cluster_id')::uuid
  AND kind = sqlc.arg('kind')::text
  AND object_id = ANY(sqlc.arg('touched')::text[]);

-- MarkObservedBulk marks a pass's changes of one kind as one bulk, when there
-- were more than a History shows one by one: the guests' are written a batch at
-- a time, so whether they are a bulk is known only once the pass is done. By id,
-- the observer's own rows only.
-- name: MarkObservedBulk :exec
UPDATE cluster_object_changes
SET detail = detail || jsonb_build_object('bulk', sqlc.arg('bulk')::text, 'bulk_size', sqlc.arg('bulk_size')::int)
WHERE id = ANY(sqlc.arg('ids')::uuid[])
  AND observed_by = 'observer';

-- DeleteClusterObjectState drops what the observer holds of a kind's objects —
-- a guest that left the inventory, the HA groups Proxmox VE 9 migrated to
-- rules. Nothing is recorded for them.
-- name: DeleteClusterObjectState :exec
DELETE FROM cluster_object_state
WHERE cluster_id = sqlc.arg('cluster_id')
  AND kind = sqlc.arg('kind')
  AND object_id = ANY(sqlc.arg('object_ids')::text[]);

-- ClassifyObservedChanges decides, once, whether something already on record
-- explains each settled change the observer filed for a cluster, and which
-- audit row does (explained_by: of the latest row explaining each thing it
-- changed, the latest). The window is
-- ClassifyGuestStatusChanges' and ClassifyClusterObjectChanges': an audit row
-- counts when it was made (its task started) no later than the change was seen,
-- plus 30 seconds of clock skew, and not before the object was last seen as it
-- was, less 2 minutes — a task while it runs, until it finishes. Rows the
-- collector ingests from Proxmox tasks are audit rows too, so they count.
--
-- What counts is the caller's rules (observer_explain.go), one JSON object
-- each: the kind and direction of change it applies to, the audit rows it
-- reads — by resource_type (empty: any), and by match_key: 'id' the change's own
-- resource_id, 'node' its node, 'vmid' its guest, 'sid' the guest of an HA
-- sid, 'cluster' any row of the cluster, 'details:<k>' a row whose
-- details-><k> is the change's resource_id — and which of those rows: by
-- action and UPID worker type (anchored patterns, empty: any), never an action
-- matching except_re, only a row with no task when untasked, only a row whose
-- details carry a non-empty detail_key (empty: any; an alias update that renamed
-- it; !<k> only a row whose details carry no <k>, or an empty one: a pool
-- update that added rather than removed), and with detail_value, one where it
-- is that value. object and member_of name what the row is about, as "<source>:<format>"
-- with source upid (the UPID's id), audit (the row's resource_id), vmid (the
-- row's guest) or details.<k> (its details-><k>): with object set, the
-- change's resource_id must be that name (a disk task's storage, the ACL path
-- of the guest a destroy took); with member set, the row explains only that
-- member joining (joined) or leaving (left) a list — an object added or
-- removed, only if every member that came or went with it is one the row
-- names — or the removal of an object whose last members it names (sole).
-- member_of may name several (alternatives joined by |, a details-list.<k>
-- source a comma list, sources joined by +). A member rule with no member_of
-- covers any member going its way; one whose row names nobody (an empty list)
-- covers none, nor an object that came or went with no members to name. A
-- name with a * from the rule's format matches any that begins and ends as it
-- does around it (a realm's users, *@realm); a value holding one names nothing,
-- never a pattern. counts
-- says what the row does to a list's items (listed, below); fields_from keeps
-- it to the fields its details say it set and, with derived, those Proxmox
-- derives from them (fields_named, below); appeared to fields the change
-- names in detail.fields_appeared, absent from the object before; audit_id_is
-- to rows filed under that marker id; log_names to what the row's task logged
-- (task_logs, a realm sync's, by UPID): <what>:<users|groups> — removed,
-- overwritten, added — to the change's own object among those it logged so,
-- !<what>:<list> to one its log, read, does not name so, purged to an ACL's
-- grantee leaving among those whose entries it purged.
--
-- A change is explained when everything it changed is: each member that joined
-- or left a list of ids (members_joined, members_left), each other field in
-- its fields — covered by a rule's field_re (empty: any) and member pin — or, for
-- an object added or removed, the change itself. A disk move explains the disk it
-- moved, not the memory someone changed in the GUI meanwhile; a guest's
-- destroy explains that guest leaving a pool, not another guest leaving it.
-- explained_unnamed keeps, by the row that covered it, each field or list a row
-- covered without naming it (row_names, below): one of the object's own rows
-- ('id', 'vmid') names what its rule reads it to say it set, a row reaching the
-- object from elsewhere names none of it; a row's own count on a list (a rule
-- created, updated, deleted) is its naming of that list.
--
-- The window opens no earlier than lookback_seconds before the change was seen
-- (observedLookback says how long and why): after an outage a change's window
-- would otherwise be the whole gap, and one row from its start would explain
-- everything found at its end. A change filed back under the cap
-- (detail.while_over_cap) happened at some time since its object was last
-- compared, before the crossing, so for its object's own rows ('id', 'vmid')
-- its window opens then (own_from); a row reaching it from elsewhere still
-- counts from the look-back. A task on the object itself is looked for from
-- a day before the window, since a disk move can run for hours; a row that
-- reaches the object from elsewhere (match_key 'cluster') only from an hour
-- before, so a long clone or restore does not cover a whole cluster while it
-- runs.
--
-- A change waits for the pass whose ingest listed every node the cluster calls
-- online (all_nodes_listed), since the task that explains it may have run on
-- any of them — a migration on its source, a destroy on the guest's node — or
-- until give_up_before. Until then, and until it settles, it is not shown.
-- One call decides at most max_rows changes, the oldest first; the caller
-- repeats it while it decides that many (classifyObservedChanges).
-- name: ClassifyObservedChanges :execrows
WITH rules AS MATERIALIZED (
    SELECT e.value->>'kind'                AS kind,
           e.value->>'change'              AS change,
           e.value->>'audit_type'          AS audit_type,
           e.value->>'match_key'           AS match_key,
           (e.value->>'untasked')::bool    AS untasked,
           e.value->>'action_re'           AS action_re,
           e.value->>'except_re'           AS except_re,
           e.value->>'worker_re'           AS worker_re,
           e.value->>'field_re'            AS field_re,
           e.value->>'detail_key'          AS detail_key,
           COALESCE(e.value->>'detail_value', '') AS detail_value,
           e.value->>'object'              AS object,
           e.value->>'member'              AS member,
           e.value->>'member_of'           AS member_of,
           e.value->>'counts'              AS counts,
           e.value->>'fields_from'         AS fields_from,
           e.value->>'audit_id_is'         AS audit_id_is,
           COALESCE(e.value->>'log_names', '') AS log_names,
           COALESCE(e.value->'derived', '{}')  AS derived,
           COALESCE((e.value->>'appeared')::bool, false) AS appeared
    FROM jsonb_array_elements(sqlc.arg('rules')::jsonb) AS e
), pending AS MATERIALIZED (
    SELECT c.id, c.cluster_id, c.resource_type, c.resource_id, c.vmid, c.change, c.fields, c.detail, c.node,
           c.members_joined, c.members_left,
           GREATEST(LEAST(c.last_seen_at, c.observed_at) - interval '2 minutes',
                    c.observed_at - make_interval(secs => sqlc.arg('lookback_seconds')::int)) AS win_from,
           CASE WHEN c.detail @> '{"while_over_cap": true}' THEN LEAST(c.last_seen_at, c.observed_at) - interval '2 minutes'
                ELSE GREATEST(LEAST(c.last_seen_at, c.observed_at) - interval '2 minutes',
                              c.observed_at - make_interval(secs => sqlc.arg('lookback_seconds')::int)) END AS own_from,
           c.observed_at + interval '30 seconds'                                           AS win_to
    FROM cluster_object_changes c
    WHERE c.cluster_id = sqlc.arg('cluster_id')
      AND c.observed_by = 'observer'
      AND c.explained IS NULL
      AND c.observed_at < sqlc.arg('settled_before')::timestamptz
      AND (sqlc.arg('all_nodes_listed')::bool OR c.observed_at < sqlc.arg('give_up_before')::timestamptz)
    ORDER BY c.observed_at, c.id
    LIMIT sqlc.arg('max_rows')::int
), explainable AS (
    -- A notice (detail.notice) is the observer's own word, never an edit: no
    -- row explains it, whatever type it is filed under, and it is shown.
    SELECT * FROM pending WHERE NOT (detail ? 'notice')
), candidates AS (
    -- One arm per match_key, so each reads audit_log through the index its key
    -- can use.
    SELECT p.id, p.cluster_id, p.resource_id, p.own_from AS win_from, p.win_to, r.untasked, r.action_re, r.except_re,
           r.worker_re, r.field_re, r.detail_key, r.object, r.member, r.member_of, r.counts, r.fields_from,
           r.audit_id_is, r.log_names, r.detail_value, r.derived, r.appeared,
           a.id AS audit_id, a.resource_id AS audit_resource_id, a.vmid AS audit_vmid, a.action, a.details,
           a.created_at, r.match_key
    FROM explainable p
    JOIN rules r ON r.kind = p.resource_type AND r.change IN ('', p.change) AND r.match_key = 'id'
    JOIN audit_log a ON a.cluster_id = p.cluster_id AND a.resource_type = r.audit_type
                    AND a.resource_id = p.resource_id
                    AND a.created_at BETWEEN p.own_from - interval '1 day' AND p.win_to + interval '10 minutes'
    UNION ALL
    SELECT p.id, p.cluster_id, p.resource_id, p.win_from, p.win_to, r.untasked, r.action_re, r.except_re,
           r.worker_re, r.field_re, r.detail_key, r.object, r.member, r.member_of, r.counts, r.fields_from,
           r.audit_id_is, r.log_names, r.detail_value, r.derived, r.appeared,
           a.id, a.resource_id, a.vmid, a.action, a.details, a.created_at, r.match_key
    FROM explainable p
    JOIN rules r ON r.kind = p.resource_type AND r.change IN ('', p.change) AND r.match_key = 'node'
    JOIN audit_log a ON a.cluster_id = p.cluster_id AND a.resource_type = r.audit_type
                    AND p.node <> '' AND a.resource_id = p.node
                    AND a.created_at BETWEEN p.win_from - interval '1 day' AND p.win_to + interval '10 minutes'
    UNION ALL
    SELECT p.id, p.cluster_id, p.resource_id, p.own_from, p.win_to, r.untasked, r.action_re, r.except_re,
           r.worker_re, r.field_re, r.detail_key, r.object, r.member, r.member_of, r.counts, r.fields_from,
           r.audit_id_is, r.log_names, r.detail_value, r.derived, r.appeared,
           a.id, a.resource_id, a.vmid, a.action, a.details, a.created_at, r.match_key
    FROM explainable p
    JOIN rules r ON r.kind = p.resource_type AND r.change IN ('', p.change) AND r.match_key = 'vmid'
    JOIN audit_log a ON a.cluster_id = p.cluster_id AND a.vmid = p.vmid
                    AND (r.audit_type = '' OR a.resource_type = r.audit_type)
                    AND a.created_at BETWEEN p.own_from - interval '1 day' AND p.win_to + interval '10 minutes'
    UNION ALL
    SELECT p.id, p.cluster_id, p.resource_id, p.win_from, p.win_to, r.untasked, r.action_re, r.except_re,
           r.worker_re, r.field_re, r.detail_key, r.object, r.member, r.member_of, r.counts, r.fields_from,
           r.audit_id_is, r.log_names, r.detail_value, r.derived, r.appeared,
           a.id, a.resource_id, a.vmid, a.action, a.details, a.created_at, r.match_key
    FROM explainable p
    JOIN rules r ON r.kind = p.resource_type AND r.change IN ('', p.change) AND r.match_key = 'sid'
    JOIN audit_log a ON a.cluster_id = p.cluster_id
                    AND a.vmid = (substring(p.resource_id FROM '^(?:vm|ct):([0-9]{1,9})$'))::int
                    AND (r.audit_type = '' OR a.resource_type = r.audit_type)
                    AND a.created_at BETWEEN p.win_from - interval '1 day' AND p.win_to + interval '10 minutes'
    UNION ALL
    SELECT p.id, p.cluster_id, p.resource_id, p.win_from, p.win_to, r.untasked, r.action_re, r.except_re,
           r.worker_re, r.field_re, r.detail_key, r.object, r.member, r.member_of, r.counts, r.fields_from,
           r.audit_id_is, r.log_names, r.detail_value, r.derived, r.appeared,
           a.id, a.resource_id, a.vmid, a.action, a.details, a.created_at, r.match_key
    FROM explainable p
    JOIN rules r ON r.kind = p.resource_type AND r.change IN ('', p.change) AND r.match_key = 'cluster'
    JOIN audit_log a ON a.cluster_id = p.cluster_id
                    AND (r.audit_type = '' OR a.resource_type = r.audit_type)
                    AND a.created_at BETWEEN p.win_from - interval '1 hour' AND p.win_to + interval '10 minutes'
    UNION ALL
    SELECT p.id, p.cluster_id, p.resource_id, p.win_from, p.win_to, r.untasked, r.action_re, r.except_re,
           r.worker_re, r.field_re, r.detail_key, r.object, r.member, r.member_of, r.counts, r.fields_from,
           r.audit_id_is, r.log_names, r.detail_value, r.derived, r.appeared,
           a.id, a.resource_id, a.vmid, a.action, a.details, a.created_at, r.match_key
    FROM explainable p
    JOIN rules r ON r.kind = p.resource_type AND r.change IN ('', p.change) AND r.match_key LIKE 'details:_%'
    JOIN audit_log a ON a.cluster_id = p.cluster_id AND a.resource_type = r.audit_type
                    AND a.details->>substr(r.match_key, 9) = p.resource_id
                    AND a.created_at BETWEEN p.win_from - interval '1 day' AND p.win_to + interval '10 minutes'
), hits AS (
    SELECT k.id, k.field_re, k.member, k.member_of = '' AS any_member, n.member_names, k.counts, k.fields_from,
           n.fields_named, k.audit_id, k.log_names, k.appeared,
           sqlc.arg('task_logs')::jsonb -> (k.details->>'upid') AS task_log,
           k.created_at, k.match_key IN ('id', 'vmid') AS own, n.row_names
    FROM candidates k
    CROSS JOIN LATERAL (
        -- The value the rule's object takes from the row.
        SELECT CASE
                   WHEN k.object LIKE 'upid:%'  THEN split_part(k.details->>'upid', ':', 7)
                   WHEN k.object LIKE 'audit:%' THEN k.audit_resource_id
                   WHEN k.object LIKE 'vmid:%'  THEN k.audit_vmid::text
                   WHEN k.object LIKE 'details.%' THEN k.details->>substr(split_part(k.object, ':', 1), 9)
               END AS v
    ) ov
    CROSS JOIN LATERAL (
        -- The fields the row says it set, when the rule takes them from it: a
        -- guest config edit's changed keys (a row from before it recorded them:
        -- every key it sent, those it deleted and those it reverted), the
        -- settings and cleared it lists, each key of its details (where an
        -- update records a field it set so), or the names its fields lists.
        -- None when it could not read its object first and so names every one
        -- it sent (fields_unverified).
        SELECT CASE
                   WHEN k.details->'fields_unverified' = 'true' THEN '{}'::text[]
                   WHEN k.fields_from = 'config' AND jsonb_typeof(k.details->'changed') = 'array'
                       THEN ARRAY(SELECT jsonb_array_elements_text(k.details->'changed'))
                   WHEN k.fields_from = 'config' THEN ARRAY(
                       SELECT f FROM jsonb_object_keys(CASE WHEN jsonb_typeof(k.details->'fields') = 'object'
                                                            THEN k.details->'fields' ELSE '{}' END) AS f
                       UNION
                       SELECT f FROM regexp_split_to_table(
                           COALESCE(k.details->'fields'->>'delete', '') || ',' || COALESCE(k.details->'fields'->>'revert', ''),
                           '[,; ]+') AS f WHERE f <> '')
                   WHEN k.fields_from = 'settings' THEN ARRAY(
                       SELECT f FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(k.details->'settings') = 'array'
                                                                    THEN k.details->'settings' ELSE '[]' END) AS f
                       UNION
                       SELECT f FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(k.details->'cleared') = 'array'
                                                                    THEN k.details->'cleared' ELSE '[]' END) AS f)
                   -- A free-text field is recorded as <f>_changed (a comment
                   -- a Viewer may not read), which names <f>.
                   WHEN k.fields_from = 'keys' THEN ARRAY(
                       SELECT regexp_replace(f, '_changed$', '')
                       FROM jsonb_object_keys(CASE WHEN jsonb_typeof(k.details) = 'object' THEN k.details ELSE '{}' END) AS f)
                   WHEN k.fields_from = 'fields' THEN ARRAY(
                       SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(k.details->'fields') = 'array'
                                                             THEN k.details->'fields' ELSE '[]' END))
               END AS said
    ) s
    CROSS JOIN LATERAL (
        -- What the row names, in the form the rule's object and member_of give.
        -- A * is a wildcard only where the rule's format puts one: a value
        -- that holds one (a user id may) names nothing, never a pattern.
        SELECT CASE WHEN strpos(ov.v, '*') = 0 THEN format(substr(k.object, strpos(k.object, ':') + 1), ov.v) END
                   AS object_named,
               ARRAY(SELECT format(alt, v)
                     FROM unnest(string_to_array(k.member_of, '+')) AS src,
                          unnest(string_to_array(substr(src, strpos(src, ':') + 1), '|')) AS alt,
                          unnest(CASE
                              WHEN src LIKE 'upid:%'  THEN ARRAY[split_part(k.details->>'upid', ':', 7)]
                              WHEN src LIKE 'audit:%' THEN ARRAY[k.audit_resource_id]
                              WHEN src LIKE 'vmid:%'  THEN ARRAY[k.audit_vmid::text]
                              WHEN src LIKE 'details-list.%'
                                  THEN array_remove(regexp_split_to_array(
                                      COALESCE(k.details->>substr(split_part(src, ':', 1), 14), ''), '[,; ]+'), '')
                              WHEN src LIKE 'details.%'
                                  THEN ARRAY[k.details->>substr(split_part(src, ':', 1), 9)]
                              -- log.<what>[,<what>…].<list>: the ids the row's task log
                              -- lists under each what (a realm sync's: task_logs).
                              WHEN src LIKE 'log.%' THEN ARRAY(
                                  SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(x.l) = 'array' THEN x.l ELSE '[]' END)
                                  FROM unnest(string_to_array(split_part(split_part(src, ':', 1), '.', 2), ',')) AS w,
                                       LATERAL (SELECT sqlc.arg('task_logs')::jsonb -> (k.details->>'upid') -> w
                                                       -> split_part(split_part(src, ':', 1), '.', 3) AS l) AS x)
                          END) AS v
                     WHERE strpos(v, '*') = 0
                     UNION ALL
                     -- An ACL row's grants, grants.<list>: each of its roles
                     -- for each grantee of the list, with the propagate it
                     -- sent or Proxmox's default, 1, as %1$s, %2$s and %3$s.
                     SELECT format(alt, r, CASE lower(COALESCE(k.details->>'propagate', '1'))
                                               WHEN 'true' THEN '1' WHEN '1' THEN '1'
                                               WHEN 'false' THEN '0' WHEN '0' THEN '0' END, g)
                     FROM unnest(string_to_array(k.member_of, '+')) AS src,
                          unnest(string_to_array(substr(src, strpos(src, ':') + 1), '|')) AS alt,
                          unnest(array_remove(regexp_split_to_array(COALESCE(k.details->>'roles', ''), '[,; ]+'), '')) AS r,
                          unnest(array_remove(regexp_split_to_array(
                              COALESCE(k.details->>substr(split_part(src, ':', 1), 8), ''), '[,; ]+'), '')) AS g
                     WHERE src LIKE 'grants.%' AND strpos(r, '*') = 0 AND strpos(g, '*') = 0) AS member_names,
               -- The fields the row explains, of what it says it set (said): with
               -- the fields rule, those the rule's derived says Proxmox rewrites
               -- with each (and, at *, with any update); with the realm rule, what
               -- the realm its task synced maps (realm_fields).
               CASE k.fields_from
                   WHEN 'realm' THEN ARRAY(
                       SELECT jsonb_array_elements_text(COALESCE(
                           sqlc.arg('realm_fields')::jsonb -> split_part(k.details->>'upid', ':', 7), '[]')))
                   WHEN 'fields' THEN CASE WHEN k.details->'fields_unverified' = 'true' THEN '{}'::text[] ELSE ARRAY(
                       SELECT unnest(s.said)
                       UNION
                       SELECT jsonb_array_elements_text(COALESCE(k.derived->f, '[]')) FROM unnest(s.said) AS f
                       UNION
                       SELECT jsonb_array_elements_text(COALESCE(k.derived->'*', '[]'))) END
                   ELSE s.said
               END AS fields_named,
               -- What the row names of what it covers: what it says it set, as
               -- its rule reads it (said, a flag <f>_changed or <f>_removed being
               -- <f>), not what Proxmox derives nor a realm's mapping; for a rule
               -- that reads none of it, the field of the flag it keys on
               -- (detail_key) and the list it takes members from
               -- (details-list.<key>). A rule that matches by field_re alone
               -- names nothing.
               CASE WHEN k.fields_from = 'realm' THEN '{}'::text[]
                    WHEN k.fields_from <> '' THEN ARRAY(SELECT regexp_replace(f, '_(changed|removed)$', '') FROM unnest(s.said) AS f)
                    ELSE ARRAY(SELECT regexp_replace(k.detail_key, '_(changed|removed)$', '')
                               WHERE k.detail_key <> '' AND left(k.detail_key, 1) <> '!'
                               UNION
                               SELECT split_part(substr(src, 14), ':', 1)
                               FROM unnest(string_to_array(k.member_of, '+')) AS src WHERE src LIKE 'details-list.%')
               END AS row_names
    ) n
    LEFT JOIN task_history th ON th.cluster_id = k.cluster_id AND th.upid = k.details->>'upid'
    WHERE (NOT k.untasked OR k.details->>'upid' IS NULL)
      AND (k.action_re = '' OR k.action ~ k.action_re)
      AND (k.except_re = '' OR k.action !~ k.except_re)
      AND (k.worker_re = '' OR COALESCE(split_part(k.details->>'upid', ':', 6) ~ k.worker_re, false))
      AND (k.detail_key = ''
           OR left(k.detail_key, 1) <> '!' AND COALESCE(k.details->>k.detail_key, '') <> ''
           OR left(k.detail_key, 1) = '!' AND COALESCE(k.details->>substr(k.detail_key, 2), '') = '')
      AND (k.detail_value = '' OR k.details->>k.detail_key = k.detail_value)
      -- A realm sync removes, adds and overwrites only what its log says it
      -- did, and leaves alone what its log, read, says it did not.
      AND (strpos(k.log_names, ':') = 0
           OR left(k.log_names, 1) <> '!' AND COALESCE(
               sqlc.arg('task_logs')::jsonb -> (k.details->>'upid') -> split_part(k.log_names, ':', 1)
                   -> split_part(k.log_names, ':', 2) ? k.resource_id, false)
           OR left(k.log_names, 1) = '!' AND sqlc.arg('task_logs')::jsonb ? (k.details->>'upid') AND NOT COALESCE(
               sqlc.arg('task_logs')::jsonb -> (k.details->>'upid') -> split_part(substr(k.log_names, 2), ':', 1)
                   -> split_part(k.log_names, ':', 2) ? k.resource_id, false))
      -- A marker names no object, so it explains the one change of its kind
      -- and direction whose window holds it, and none when two do: the case
      -- it is written for is a create whose id could not be told apart.
      AND (k.audit_id_is = '' OR k.audit_resource_id = k.audit_id_is
           AND NOT EXISTS (SELECT 1 FROM pending pp
                           JOIN cluster_object_changes o ON o.cluster_id = pp.cluster_id
                                AND o.resource_type = pp.resource_type AND o.change = pp.change
                                AND o.observed_by = 'observer' AND o.id <> pp.id
                           WHERE pp.id = k.id
                             AND k.created_at BETWEEN GREATEST(LEAST(o.last_seen_at, o.observed_at) - interval '2 minutes',
                                                               o.observed_at - make_interval(secs => sqlc.arg('lookback_seconds')::int))
                                                  AND o.observed_at + interval '30 seconds'))
      AND (k.object = '' OR COALESCE(CASE WHEN strpos(n.object_named, '*') = 0 THEN k.resource_id = n.object_named ELSE starts_with(k.resource_id, split_part(n.object_named, '*', 1)) AND right(k.resource_id, length(split_part(n.object_named, '*', 2))) = split_part(n.object_named, '*', 2) AND length(k.resource_id) >= length(n.object_named) END, false))
      AND COALESCE(th.started_at, k.created_at) <= k.win_to
      AND CASE WHEN th.upid IS NULL THEN k.created_at ELSE COALESCE(th.finished_at, now()) END >= k.win_from
), needs AS (
    -- What each change needs explained: each member that joined or left a list
    -- of ids, each other field it names, or, added or removed, itself.
    SELECT p.id, u.field, u.member, u.dir, u.kind
    FROM pending p
    CROSS JOIN LATERAL (
        SELECT split_part(m, ':', 1) AS field, m AS member, 'joined' AS dir, 'member' AS kind
        FROM unnest(p.members_joined) AS m WHERE p.change = 'changed'
        UNION ALL
        SELECT split_part(m, ':', 1), m, 'left', 'member' FROM unnest(p.members_left) AS m WHERE p.change = 'changed'
        UNION ALL
        SELECT f, '', '', CASE WHEN p.detail->'counts' ? f THEN 'list' ELSE 'field' END
        FROM unnest(p.fields) AS f
        WHERE p.change = 'changed'
          AND NOT EXISTS (SELECT 1 FROM unnest(p.members_joined || p.members_left) AS m
                          WHERE split_part(m, ':', 1) = f)
        UNION ALL
        SELECT '', '', '', 'whole' WHERE p.change <> 'changed' OR cardinality(p.fields) = 0
    ) u
), covered AS (
    -- For each but a list, the latest row that explains it, and whether that
    -- row covered a field without naming it: a field the row does not name, or
    -- any field of another object than the row's own (unnamed).
    SELECT n.id, x.audit_id IS NOT NULL AS ok, x.audit_id, x.created_at, n.field,
           x.audit_id IS NOT NULL AND n.field <> '' AND NOT (x.own AND n.field = ANY(x.row_names)) AS unnamed
    FROM needs n
    JOIN pending p ON p.id = n.id
    LEFT JOIN LATERAL (
        SELECT h.audit_id, h.created_at, h.own, h.row_names
        FROM hits h
        WHERE h.id = n.id
          AND (n.field = '' OR h.field_re = '' OR n.field ~ h.field_re)
          AND (NOT h.appeared OR COALESCE(p.detail->'fields_appeared' ? n.field, false))
          AND (h.fields_from = '' OR n.field = ANY(h.fields_named)
               OR (h.fields_from = 'config' AND n.field ~ '^(unused[0-9]+|boot)$'
                   AND EXISTS (SELECT 1 FROM unnest(h.fields_named) AS f
                               WHERE f ~ '^((ide|sata|scsi|virtio)[0-9]+|efidisk0|tpmstate0|rootfs|mp[0-9]+)$')))
          AND CASE h.member
                  WHEN ''       THEN true
                  -- A member joining or leaving a list: the one the row names.
                  WHEN 'joined' THEN n.dir = 'joined' AND (h.any_member OR EXISTS (SELECT 1 FROM unnest(h.member_names) AS nm WHERE CASE WHEN strpos(nm, '*') = 0 THEN n.member = nm ELSE starts_with(n.member, split_part(nm, '*', 1)) AND right(n.member, length(split_part(nm, '*', 2))) = split_part(nm, '*', 2) AND length(n.member) >= length(nm) END))
                                  OR n.dir = '' AND p.change = 'added' AND (h.any_member OR cardinality(p.members_joined) > 0 AND
                                     NOT EXISTS (SELECT 1 FROM unnest(p.members_joined) AS m WHERE NOT EXISTS (SELECT 1 FROM unnest(h.member_names) AS nm WHERE CASE WHEN strpos(nm, '*') = 0 THEN m = nm ELSE starts_with(m, split_part(nm, '*', 1)) AND right(m, length(split_part(nm, '*', 2))) = split_part(nm, '*', 2) AND length(m) >= length(nm) END)))
                  WHEN 'left'   THEN n.dir = 'left' AND (h.log_names <> 'purged' OR COALESCE(h.task_log -> 'purged'
                                     -> CASE split_part(n.member, ':', 1) WHEN 'users' THEN 'users' WHEN 'user_grants' THEN 'users' WHEN 'groups' THEN 'groups' WHEN 'group_grants' THEN 'groups' END
                                     ? substring(n.member from '[^:]*$'), false))
                                 AND (h.any_member OR EXISTS (SELECT 1 FROM unnest(h.member_names) AS nm WHERE CASE WHEN strpos(nm, '*') = 0 THEN n.member = nm ELSE starts_with(n.member, split_part(nm, '*', 1)) AND right(n.member, length(split_part(nm, '*', 2))) = split_part(nm, '*', 2) AND length(n.member) >= length(nm) END))
                                  OR n.dir = '' AND p.change = 'removed' AND (h.any_member OR cardinality(p.members_left) > 0 AND
                                     NOT EXISTS (SELECT 1 FROM unnest(p.members_left) AS m WHERE NOT EXISTS (SELECT 1 FROM unnest(h.member_names) AS nm WHERE CASE WHEN strpos(nm, '*') = 0 THEN m = nm ELSE starts_with(m, split_part(nm, '*', 1)) AND right(m, length(split_part(nm, '*', 2))) = split_part(nm, '*', 2) AND length(m) >= length(nm) END)))
                  -- A member leaving that the row does not name: what a list
                  -- the row replaced whole no longer holds.
                  WHEN 'left_unlisted' THEN n.dir = 'left' AND NOT EXISTS (SELECT 1 FROM unnest(h.member_names) AS nm WHERE CASE WHEN strpos(nm, '*') = 0 THEN n.member = nm ELSE starts_with(n.member, split_part(nm, '*', 1)) AND right(n.member, length(split_part(nm, '*', 2))) = split_part(nm, '*', 2) AND length(n.member) >= length(nm) END)
                  -- An object removed with its last members: every one is named.
                  WHEN 'sole'   THEN n.dir = '' AND p.change = 'removed' AND cardinality(p.members_left) > 0
                                 AND NOT EXISTS (SELECT 1 FROM unnest(p.members_left) AS m WHERE NOT EXISTS (SELECT 1 FROM unnest(h.member_names) AS nm WHERE CASE WHEN strpos(nm, '*') = 0 THEN m = nm ELSE starts_with(m, split_part(nm, '*', 1)) AND right(m, length(split_part(nm, '*', 2))) = split_part(nm, '*', 2) AND length(m) >= length(nm) END))
                                 AND (h.log_names <> 'purged' OR NOT EXISTS (SELECT 1 FROM unnest(p.members_left) AS m WHERE NOT COALESCE(h.task_log -> 'purged'
                                     -> CASE split_part(m, ':', 1) WHEN 'users' THEN 'users' WHEN 'user_grants' THEN 'users' WHEN 'groups' THEN 'groups' WHEN 'group_grants' THEN 'groups' END
                                     ? substring(m from '[^:]*$'), false)))
                  ELSE false
              END
        ORDER BY h.created_at DESC, h.audit_id
        LIMIT 1
    ) x ON true
    WHERE n.kind <> 'list'
), listed AS (
    -- A list's items by what the rows did to it (counts): each create one item
    -- in, each delete one out, each update one in and one out or one moved, a
    -- template any number in, a removal any number out; a rule with no count
    -- covers any change of the list. Every item that came, went or moved needs
    -- a row that did it.
    SELECT n.id,
           COALESCE(agg.free, false) OR (agg.hits > 0 AND
               GREATEST(0,
                        CASE WHEN agg.adds THEN 0 ELSE l.added - agg.creates END,
                        CASE WHEN agg.dels THEN 0 ELSE l.removed - agg.deletes END) + l.moved <= agg.updates) AS ok,
           agg.audit_id, agg.created_at
    FROM needs n
    JOIN pending p ON p.id = n.id
    CROSS JOIN LATERAL (
        SELECT COALESCE((p.detail->'counts'->n.field->>'added')::int, 0)   AS added,
               COALESCE((p.detail->'counts'->n.field->>'removed')::int, 0) AS removed,
               COALESCE((p.detail->'counts'->n.field->>'moved')::int, 0)   AS moved
    ) l
    CROSS JOIN LATERAL (
        SELECT bool_or(h.counts = '')                       AS free,
               count(DISTINCT h.audit_id) FILTER (WHERE h.counts = 'add1')  AS creates,
               count(DISTINCT h.audit_id) FILTER (WHERE h.counts = 'del1')  AS deletes,
               count(DISTINCT h.audit_id) FILTER (WHERE h.counts = 'edit1') AS updates,
               COALESCE(bool_or(h.counts = 'adds'), false)  AS adds,
               COALESCE(bool_or(h.counts = 'dels'), false)  AS dels,
               count(*)                                     AS hits,
               (array_agg(h.audit_id ORDER BY h.created_at DESC, h.audit_id))[1] AS audit_id,
               max(h.created_at)                            AS created_at
        FROM hits h
        WHERE h.id = n.id AND h.member = '' AND NOT h.appeared AND (h.field_re = '' OR n.field ~ h.field_re)
          AND (h.fields_from = '' OR n.field = ANY(h.fields_named))
    ) agg
    WHERE n.kind = 'list'
), listed_unnamed AS (
    -- Each row that counted toward a list, where it did not name it: one of
    -- another object's, or its own that neither names the list nor does to it
    -- what its count says (a create, a delete or an update of one of its items).
    SELECT DISTINCT n.id, h.audit_id, n.field
    FROM needs n
    JOIN hits h ON h.id = n.id AND h.member = '' AND NOT h.appeared AND (h.field_re = '' OR n.field ~ h.field_re)
               AND (h.fields_from = '' OR n.field = ANY(h.fields_named))
    WHERE n.kind = 'list' AND NOT (h.own AND (h.counts <> '' OR n.field = ANY(h.row_names)))
), verdict AS (
    SELECT u.id, bool_and(u.ok) AS explained,
           (array_agg(u.audit_id ORDER BY u.created_at DESC, u.audit_id) FILTER (WHERE u.audit_id IS NOT NULL))[1]
               AS explained_by
    FROM (SELECT id, ok, audit_id, created_at FROM covered
          UNION ALL SELECT id, ok, audit_id, created_at FROM listed) u
    GROUP BY u.id
), unnamed AS (
    -- By explaining row, the fields it covered without naming them.
    SELECT r.id, jsonb_object_agg(r.audit_id::text, r.fields) AS by_row
    FROM (SELECT u.id, u.audit_id, jsonb_agg(DISTINCT u.field ORDER BY u.field) AS fields
          FROM (SELECT id, audit_id, field FROM covered WHERE unnamed
                UNION SELECT id, audit_id, field FROM listed_unnamed) u
          GROUP BY u.id, u.audit_id) r
    GROUP BY r.id
)
UPDATE cluster_object_changes c
SET explained = v.explained,
    explained_by = CASE WHEN v.explained THEN v.explained_by END,
    explained_unnamed = CASE WHEN v.explained THEN un.by_row END
FROM verdict v
LEFT JOIN unnamed un ON un.id = v.id
WHERE c.id = v.id;

-- ClassifyGlobalObjectChanges is ClassifyObservedChanges for the rows of a
-- global kind — a PBS server's jobs (000126), whoever recorded them — which
-- belong to no cluster: their explaining rows are found by resource_type and
-- resource_id ('id' rules, without detail_key or upid_object), and there is no
-- node list to wait for. A 'job' rule asks besides that the row's
-- details.job_id and job_type be the change's job and job_type, and takes the
-- row as the job's own: with fields_from 'fields' it explains, and names, only
-- the fields the row's details.fields lists (none with fields_unverified).
-- name: ClassifyGlobalObjectChanges :execrows
WITH rules AS MATERIALIZED (
    SELECT e.value->>'kind'                AS kind,
           e.value->>'change'              AS change,
           e.value->>'audit_type'          AS audit_type,
           e.value->>'match_key'           AS match_key,
           (e.value->>'untasked')::bool    AS untasked,
           e.value->>'action_re'           AS action_re,
           e.value->>'except_re'           AS except_re,
           e.value->>'worker_re'           AS worker_re,
           e.value->>'field_re'            AS field_re,
           COALESCE(e.value->>'fields_from', '') AS fields_from
    FROM jsonb_array_elements(sqlc.arg('rules')::jsonb) AS e
), pending AS MATERIALIZED (
    SELECT c.id, c.resource_type, c.resource_id, c.change, c.fields, c.detail,
           GREATEST(LEAST(c.last_seen_at, c.observed_at) - interval '2 minutes',
                    c.observed_at - make_interval(secs => sqlc.arg('lookback_seconds')::int)) AS win_from,
           c.observed_at + interval '30 seconds'                                           AS win_to
    FROM cluster_object_changes c
    WHERE c.cluster_id IS NULL
      AND c.explained IS NULL
      AND c.observed_at < sqlc.arg('settled_before')::timestamptz
    ORDER BY c.observed_at, c.id
    LIMIT sqlc.arg('max_rows')::int
), explainable AS (
    SELECT * FROM pending WHERE NOT (detail ? 'notice')
), hits AS (
    SELECT p.id, r.field_re, r.fields_from, r.match_key = 'job' AS own,
           CASE WHEN a.details->'fields_unverified' = 'true' THEN '{}'::text[]
                ELSE ARRAY(SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(a.details->'fields') = 'array'
                                                                 THEN a.details->'fields' ELSE '[]' END))
           END AS fields_named,
           a.id AS audit_id, a.created_at
    FROM explainable p
    JOIN rules r ON r.kind = p.resource_type AND r.change IN ('', p.change) AND r.match_key IN ('id', 'job')
    JOIN audit_log a ON a.resource_type = r.audit_type AND a.resource_id = p.resource_id
                    AND a.created_at BETWEEN p.win_from - interval '1 day' AND p.win_to + interval '10 minutes'
    LEFT JOIN task_history th ON th.upid = a.details->>'upid'
    WHERE (NOT r.untasked OR a.details->>'upid' IS NULL)
      AND (r.match_key <> 'job' OR (a.details->>'job_id' = p.detail->>'job'
                                    AND a.details->>'job_type' = p.detail->>'job_type'))
      AND (r.action_re = '' OR a.action ~ r.action_re)
      AND (r.except_re = '' OR a.action !~ r.except_re)
      AND (r.worker_re = '' OR COALESCE(split_part(a.details->>'upid', ':', 6) ~ r.worker_re, false))
      AND COALESCE(th.started_at, a.created_at) <= p.win_to
      AND CASE WHEN th.upid IS NULL THEN a.created_at ELSE COALESCE(th.finished_at, now()) END >= p.win_from
), needs AS (
    SELECT p.id, f.name
    FROM pending p
    CROSS JOIN LATERAL unnest(CASE WHEN p.change = 'changed' AND cardinality(p.fields) > 0
                                   THEN p.fields ELSE ARRAY['']::text[] END) AS f(name)
), covered AS (
    -- An 'id' rule reads nothing of a row's details (field_re alone), so its
    -- row names none of what it covers; a job's own row names the fields it
    -- lists, the only ones it covers.
    SELECT n.id, x.audit_id, x.created_at, n.name,
           x.audit_id IS NOT NULL AND n.name <> ''
               AND NOT (x.own AND x.fields_from = 'fields' AND n.name = ANY(x.fields_named)) AS unnamed
    FROM needs n
    JOIN pending p ON p.id = n.id
    LEFT JOIN LATERAL (
        SELECT h.audit_id, h.created_at, h.own, h.fields_from, h.fields_named
        FROM hits h
        WHERE h.id = n.id
          AND (p.change <> 'changed'
               OR (h.field_re = '' OR n.name ~ h.field_re) AND (h.fields_from = '' OR n.name = ANY(h.fields_named)))
        ORDER BY h.created_at DESC, h.audit_id
        LIMIT 1
    ) x ON true
), verdict AS (
    SELECT c.id, bool_and(c.audit_id IS NOT NULL) AS explained,
           (array_agg(c.audit_id ORDER BY c.created_at DESC, c.audit_id) FILTER (WHERE c.audit_id IS NOT NULL))[1]
               AS explained_by
    FROM covered c
    GROUP BY c.id
), unnamed AS (
    SELECT r.id, jsonb_object_agg(r.audit_id::text, r.fields) AS by_row
    FROM (SELECT id, audit_id, jsonb_agg(DISTINCT name ORDER BY name) AS fields
          FROM covered WHERE unnamed GROUP BY id, audit_id) r
    GROUP BY r.id
)
UPDATE cluster_object_changes c
SET explained = v.explained,
    explained_by = CASE WHEN v.explained THEN v.explained_by END,
    explained_unnamed = CASE WHEN v.explained THEN un.by_row END
FROM verdict v
LEFT JOIN unnamed un ON un.id = v.id
WHERE c.id = v.id;

-- ShowUnclassifiedObservedChanges shows what could not be classified: a change
-- the observer filed, or a global kind's, still undecided after before — its
-- cluster's ingest never ran, the classification kept failing — is shown, not
-- hidden for good. Nothing explains it, as far as Nexara could tell.
-- name: ShowUnclassifiedObservedChanges :execrows
UPDATE cluster_object_changes
SET explained = false
WHERE explained IS NULL
  AND (observed_by = 'observer' OR cluster_id IS NULL)
  AND observed_at < sqlc.arg('before')::timestamptz;

-- ListRealmSyncTasks is a cluster's realm syncs since a time, newest first,
-- whose logs say what each removed, purged, added and overwrote
-- (readRealmSyncs). Only one an audit row carries — the task ingest's, or
-- Nexara's own dispatch — is a sync: anyone with manage:task may file a task
-- row of any type and UPID (POST /tasks), and rows naming no task Proxmox ran
-- would spend the pass's reads.
-- name: ListRealmSyncTasks :many
SELECT th.upid, th.node, th.status
FROM task_history th
WHERE th.cluster_id = sqlc.arg('cluster_id') AND th.task_type = 'auth-realm-sync'
  AND th.started_at >= sqlc.arg('since')::timestamptz
  AND EXISTS (SELECT 1 FROM audit_log a WHERE a.cluster_id = th.cluster_id AND a.details->>'upid' = th.upid)
ORDER BY th.started_at DESC;
