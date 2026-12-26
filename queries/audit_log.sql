-- Both insert queries derive vmid from the entry itself so app code cannot
-- forget it (the same reasoning as queries/tasks.sql). Resolution order,
-- most-authoritative first:
--
--   1. details.vmid, where the handler recorded it explicitly;
--   2. the UPID id field (field 7 of
--      UPID:<node>:<pid>:<pstart>:<starttime>:<type>:<id>:<user@realm>:),
--      which every TrackTask entry carries — but ONLY for task types whose
--      worker id is a VMID, per is_guest_upid(). That field is a plain integer
--      for other task types too: cephdestroyosd's is the OSD number, and
--      ceph_osd.go dispatches exactly that through TrackTask. Ungated, "destroy
--      OSD 113" would be stamped vmid=113 and answer a ?vmids=113 query as a
--      guest action;
--   3. resource_id, for the handlers that record the VMID there (VM create);
--   4. the vms row resource_id points at — resolved now, while the UUID is
--      still live, because that is the whole point: vms.id churns on collector
--      resync and this freezes the guest identity before it does. Only for the
--      resource types whose handlers record a vms.id (a guest's own rows and
--      its folder membership): the id of any other object is a name somebody
--      chose — a pool, an alias — and one spelled like a guest's UUID would
--      otherwise land in that guest's History. The sourced insert does it only
--      for source 'nexara': what the collector files from Proxmox is keyed by a
--      name or number Proxmox chose, never by a vms.id.
--
-- Non-guest entries (settings, logins, node actions) resolve to NULL and stay
-- NULL. {1,9} digits bounds the ::int cast, as in 000076.
--
-- routine ($7) marks a background run nobody needs to hear of (000158): kept
-- here, left out of the Activity feed.
-- name: InsertAuditLog :exec
INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action, details, vmid, routine)
VALUES ($1, $2, $3, $4, $5, $6,
    CASE
        WHEN $6::jsonb->>'vmid' ~ '^[0-9]{1,9}$'
            THEN ($6::jsonb->>'vmid')::int
        WHEN is_guest_upid($6::jsonb->>'upid')
            THEN split_part($6::jsonb->>'upid', ':', 7)::int
        WHEN $3 IN ('vm', 'container') AND $4 ~ '^[0-9]{1,9}$'
            THEN $4::int
        WHEN $3 IN ('vm', 'container', 'vm_folder_membership')
            THEN (SELECT v.vmid FROM vms v WHERE v.id::text = $4)
    END,
    $7);

-- routine ($9) as in InsertAuditLog.
-- name: InsertAuditLogWithSource :exec
INSERT INTO audit_log (cluster_id, user_id, resource_type, resource_id, action, details, source, created_at, vmid, routine)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8,
    CASE
        WHEN $6::jsonb->>'vmid' ~ '^[0-9]{1,9}$'
            THEN ($6::jsonb->>'vmid')::int
        WHEN is_guest_upid($6::jsonb->>'upid')
            THEN split_part($6::jsonb->>'upid', ':', 7)::int
        WHEN $3 IN ('vm', 'container') AND $4 ~ '^[0-9]{1,9}$'
            THEN $4::int
        WHEN $7 = 'nexara' AND $3 IN ('vm', 'container', 'vm_folder_membership')
            THEN (SELECT v.vmid FROM vms v WHERE v.id::text = $4)
    END,
    $9);

-- ShowFailedRoutineTask puts the routine entry of a task that failed back in the
-- Activity feed: a task is filed routine while it runs (the collector's
-- routineTask), and stays so unless it fails. idx_audit_log_upid serves it.
-- name: ShowFailedRoutineTask :exec
UPDATE audit_log SET routine = false
WHERE cluster_id = sqlc.arg('cluster_id')::uuid AND details->>'upid' = sqlc.arg('upid')::text AND routine;

-- GetLastLDAPSyncFailure is how a directory's last sync ended, scheduled or Sync
-- Now, from its newest ldap_sync entry: the failure class ('' for a success or no
-- entry). Read from the log rather than kept in memory, so a Sync Now, another
-- replica's sync and a restart all count (scheduledSyncRoutine).
-- idx_audit_log_resource_created serves it.
-- name: GetLastLDAPSyncFailure :one
SELECT COALESCE((
    SELECT CASE WHEN a.details->>'outcome' = 'failed'
                THEN COALESCE(NULLIF(a.details->>'reason', ''), 'other')
                ELSE '' END
    FROM audit_log a
    WHERE a.resource_type = 'ldap' AND a.resource_id = sqlc.arg('config_id')::text AND a.action = 'ldap_sync'
    ORDER BY a.created_at DESC
    LIMIT 1), '')::text AS failure;

-- ListRecentAuditLogEnriched backs the dashboard activity feed. It takes the
-- caller's view:audit scope (see the accessible_cluster_ids note on
-- ListAuditLogAdvanced) rather than trimming afterwards: LIMIT 50 applied
-- before the scope would hand a cluster-scoped user whatever survives of the
-- newest 50 global rows — usually far fewer than 50, sometimes none. The
-- cluster label and the cluster_removed flag are explained there too.
--
-- The feed is the newest 50 entries plus up to 50 task entries they would miss.
-- A task writes its entry once, when it starts, so without the second arm a long
-- disk move leaves the feed while still running as soon as 50 newer entries have
-- been written. That arm takes tasks still running first, then those finished in
-- the last hour, so a long task that fails can still be read there. It leaves out
-- a "running" task on an offline node: nothing can say it is still running, and
-- the SPA polls every running row, which ties up seconds per poll on a dead node.
-- The 7 days are for a cross-cluster migration's row a hard kill left 'running':
-- ListRunningTaskHistoryByCluster withholds it from the reconciler and
-- DeleteCompletedTasks never prunes it, so it would otherwise stay in the feed
-- for good. A task_history row goes with its cluster, so this arm needs the scope
-- but not the check that the cluster exists.
--
-- A routine entry (000158: a scheduled LDAP sync or a daily memory read nobody
-- needs to hear of, 000159: a package-list refresh that has not failed) is left
-- out before the LIMIT, so an hourly sync takes none of the 50 places, and out of
-- the task arm, which would show a refresh while it runs. The audit log keeps it.
-- name: ListRecentAuditLogEnriched :many
WITH feed AS (
  (SELECT a.id
   FROM audit_log a
   LEFT JOIN clusters c ON c.id = a.cluster_id
   WHERE NOT a.routine
     AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
          OR a.cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))
     AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL OR c.id IS NOT NULL)
   ORDER BY a.created_at DESC
   LIMIT 50)
  UNION
  (SELECT a.id
   FROM task_history th
   JOIN audit_log a ON (a.details->>'upid') = th.upid AND a.cluster_id = th.cluster_id
   WHERE NOT a.routine
     AND th.started_at > now() - interval '7 days'
     AND ((th.status = 'running'
           AND NOT EXISTS (SELECT 1 FROM nodes n
                           WHERE n.cluster_id = th.cluster_id AND n.name = th.node AND n.status = 'offline'))
          OR th.finished_at > now() - interval '1 hour')
     AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
          OR a.cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))
   ORDER BY (th.status = 'running') DESC, COALESCE(th.finished_at, th.started_at) DESC
   LIMIT 50)
  UNION
  -- A PBS task (000170): its audit entry names it as pbs_upid, under the server. It has no
  -- node row to be offline, and an entry of a standalone server has no cluster, so only a
  -- global reader reaches it, as arm 1 already decides.
  (SELECT a.id
   FROM task_history th
   JOIN audit_log a ON (a.details->>'pbs_upid') = th.upid
                   AND a.resource_type = 'pbs_server' AND a.resource_id = th.pbs_server_id::text
   WHERE th.pbs_server_id IS NOT NULL AND NOT a.routine
     AND th.started_at > now() - interval '7 days'
     AND (th.status = 'running' OR th.finished_at > now() - interval '1 hour')
     AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
          OR a.cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))
     AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
          OR EXISTS (SELECT 1 FROM clusters c WHERE c.id = a.cluster_id))
   ORDER BY (th.status = 'running') DESC, COALESCE(th.finished_at, th.started_at) DESC
   LIMIT 50)
)
SELECT
  a.id,
  a.cluster_id,
  a.user_id,
  a.resource_type,
  a.resource_id,
  a.action,
  a.details,
  a.created_at,
  a.source,
  COALESCE(u.email, ru.email, '')::text AS user_email,
  COALESCE(u.display_name, ru.display_name, '')::text AS user_display_name,
  (ru.id IS NOT NULL)::boolean AS user_removed,
  COALESCE(c.name, rc.name, '') AS cluster_name,
  (a.cluster_id IS NOT NULL AND c.id IS NULL)::boolean AS cluster_removed,
  COALESCE(a.vmid, v.vmid, 0) AS resource_vmid,
  COALESCE(NULLIF(a.details->>'resource_name', ''), NULLIF(v.name, ''), NULLIF(gv.name, ''), '')::text AS resource_name,
  COALESCE(th.status, pt.status, ar.status, '') AS task_status,
  COALESCE(th.exit_status, pt.exit_status, ar.exit_status, '') AS task_exit_status,
  COALESCE(th.progress, pt.progress) AS task_progress,
  COALESCE(ft.source, fa.source, '')::text AS recorded_task_source
FROM feed
JOIN audit_log a ON a.id = feed.id
LEFT JOIN users u ON u.id = a.user_id
LEFT JOIN removed_users ru ON ru.id = a.user_id
LEFT JOIN clusters c ON c.id = a.cluster_id
LEFT JOIN removed_clusters rc ON rc.id = a.cluster_id
LEFT JOIN vms v ON v.id::text = a.resource_id
-- A row that names its guest by VMID only (a backup, a restore over an existing
-- guest, a console token, a guest-tools policy): the cluster's guest with that
-- VMID now, if Nexara already knew it when the row was written. A guest first
-- seen later may have taken the VMID afterwards (Proxmox reuses them), so a row
-- written before its guest was stored, a create or a restore to a new VMID,
-- shows only a name it recorded. Not a guest's own row that recorded its vms.id:
-- once that id is gone the guest may be too (000084). (cluster_id, vmid) is
-- unique, so this join adds no rows.
LEFT JOIN vms gv ON v.id IS NULL
  AND NOT (a.resource_type IN ('vm', 'container', 'vm_folder_membership') AND a.resource_id !~ '^[0-9]{1,9}$')
  AND gv.cluster_id = a.cluster_id AND gv.vmid = a.vmid
  AND gv.created_at <= a.created_at
LEFT JOIN task_history th ON th.upid = (a.details->>'upid') AND th.cluster_id = a.cluster_id
-- A PBS task's row: the entry names it as pbs_upid, under the server it ran on. One row at
-- most (upid is unique), so this adds none.
LEFT JOIN task_history pt ON pt.upid = (a.details->>'pbs_upid')
  AND a.resource_type = 'pbs_server' AND pt.pbs_server_id::text = a.resource_id
-- A task row the retention sweep archived still says how the task ended
-- (ListAuditTaskOutcomes reads it the same way): without it, an old entry has
-- no outcome at all.
LEFT JOIN task_history_archive ar ON ar.upid = (a.details->>'upid') AND ar.cluster_id = a.cluster_id
-- A filed task's entry (task_recorded) names its task as recorded_upid, not upid, so as not
-- to count as the task itself. Its row's source says whether whoever ran the task has taken
-- the row over from the filing ('filed' until then). One row at most, so this adds none.
LEFT JOIN task_history ft ON a.action = 'task_recorded'
  AND ft.upid = (a.details->>'recorded_upid') AND ft.cluster_id = a.cluster_id
-- Or the row the retention sweep archived, which keeps its source.
LEFT JOIN task_history_archive fa ON a.action = 'task_recorded'
  AND fa.upid = (a.details->>'recorded_upid') AND fa.cluster_id = a.cluster_id
ORDER BY a.created_at DESC;

-- ListAuditLogAdvanced backs the audit log page and the CSV/JSON/syslog export:
-- the optional cluster/type/user/action/source/time filters plus offset
-- pagination. accessible_cluster_ids carries the caller's view:audit RBAC
-- scope: NULL means global access (no restriction); an array restricts rows —
-- and the Total that CountAuditLogAdvanced feeds into pagination — to those
-- clusters ('{}' matches nothing).
--
-- audit_log.cluster_id is NULLABLE, as task_history's now is (a PBS task's, 000170). A NULL cluster_id
-- marks a global entry (a settings change, a login) that only a holder of
-- global view:audit may read. `cluster_id = ANY(array)` yields NULL — not true
-- — for a NULL cluster_id, so this one clause already excludes those rows from
-- a scoped caller. Do NOT "repair" it into
-- `(a.cluster_id IS NULL OR a.cluster_id = ANY(...))`: that hands every global
-- entry to every cluster-scoped user. TestScopeSQL_ScopedClausesExcludeNullCluster
-- pins the shape, and TestAuditScope_NullClusterRowsAreGlobal the behaviour.
--
-- An entry outlives the cluster it was recorded against (000122 dropped the
-- foreign key): it keeps its cluster_id, which then names no clusters row. The
-- cluster's name was kept in removed_clusters by a trigger on its removal, and
-- cluster_name falls back to it, with cluster_removed set; it is empty only for an
-- entry with no cluster, or whose cluster's name was not kept, and saying "removed"
-- is the reader's to write. Such an entry stays readable by a holder of GLOBAL
-- view:audit only, as one with no cluster is. A role assignment scoped to a cluster
-- is deleted with it (000123), so none names one that is gone; the second
-- accessible_cluster_ids conjunct requires the cluster to exist all the same, because
-- a cached permission set (the cache lives five minutes) still holds the grant after
-- its row is gone, and its id would otherwise match `cluster_id = ANY(array)`. The
-- conjunct is kept apart from the pinned clause above, which it must not change,
-- and TestAuditScope_NullClusterRowsAreGlobal holds it.
--
-- An entry outlives its account the same way (000194): user_id stays, the account's name
-- comes from removed_users, and user_removed says it is gone.
--
-- vmids filters on the denormalized audit_log.vmid (000084), mirroring the
-- same narg on ListTaskHistoryAdvanced. It deliberately reads the column and
-- not the vms join: the column is the guest identity frozen at insert, so the
-- filter keeps working for destroyed guests and across the collector's vms.id
-- churn — which is the whole reason the column exists.
--
-- severity is the SPA's deriveSeverity (frontend/src/components/layout/
-- activity-columns.ts) transcribed: keep the two in step. hidden_setting_keys
-- are the reserved setting keys whose details the caller may not read; their
-- details do not count, as the SPA only ever sees them redacted.
-- name: ListAuditLogAdvanced :many
SELECT
  a.id,
  a.cluster_id,
  a.user_id,
  a.resource_type,
  a.resource_id,
  a.action,
  a.details,
  a.created_at,
  a.source,
  COALESCE(u.email, ru.email, '')::text AS user_email,
  COALESCE(u.display_name, ru.display_name, '')::text AS user_display_name,
  (ru.id IS NOT NULL)::boolean AS user_removed,
  COALESCE(c.name, rc.name, '') AS cluster_name,
  (a.cluster_id IS NOT NULL AND c.id IS NULL)::boolean AS cluster_removed,
  COALESCE(a.vmid, v.vmid, 0) AS resource_vmid,
  COALESCE(NULLIF(a.details->>'resource_name', ''), NULLIF(v.name, ''), NULLIF(gv.name, ''), '')::text AS resource_name
FROM audit_log a
LEFT JOIN users u ON u.id = a.user_id
LEFT JOIN removed_users ru ON ru.id = a.user_id
LEFT JOIN clusters c ON c.id = a.cluster_id
LEFT JOIN removed_clusters rc ON rc.id = a.cluster_id
LEFT JOIN vms v ON v.id::text = a.resource_id
-- A row that names its guest by VMID only (a backup, a restore over an existing
-- guest, a console token, a guest-tools policy): the cluster's guest with that
-- VMID now, if Nexara already knew it when the row was written. A guest first
-- seen later may have taken the VMID afterwards (Proxmox reuses them), so a row
-- written before its guest was stored, a create or a restore to a new VMID,
-- shows only a name it recorded. Not a guest's own row that recorded its vms.id:
-- once that id is gone the guest may be too (000084). (cluster_id, vmid) is
-- unique, so this join adds no rows.
LEFT JOIN vms gv ON v.id IS NULL
  AND NOT (a.resource_type IN ('vm', 'container', 'vm_folder_membership') AND a.resource_id !~ '^[0-9]{1,9}$')
  AND gv.cluster_id = a.cluster_id AND gv.vmid = a.vmid
  AND gv.created_at <= a.created_at
WHERE (sqlc.narg('cluster_id')::uuid IS NULL OR a.cluster_id = sqlc.narg('cluster_id'))
  AND (sqlc.narg('resource_type')::text IS NULL OR a.resource_type = sqlc.narg('resource_type'))
  AND (sqlc.narg('user_id')::uuid IS NULL OR a.user_id = sqlc.narg('user_id'))
  AND (sqlc.narg('action')::text IS NULL OR a.action = sqlc.narg('action'))
  AND (sqlc.narg('source')::text IS NULL OR a.source = sqlc.narg('source'))
  AND (sqlc.narg('start_time')::timestamptz IS NULL OR a.created_at >= sqlc.narg('start_time'))
  AND (sqlc.narg('end_time')::timestamptz IS NULL OR a.created_at <= sqlc.narg('end_time'))
  AND (sqlc.narg('vmids')::int[] IS NULL OR a.vmid = ANY(sqlc.narg('vmids')::int[]))
  AND (sqlc.narg('severity')::text IS NULL OR sqlc.narg('severity')::text = CASE
         WHEN NOT (a.resource_type = 'setting'
                   AND a.resource_id = ANY(COALESCE(sqlc.narg('hidden_setting_keys')::text[], '{}')))
              AND ((jsonb_typeof(a.details->'error') = 'string' AND a.details->>'error' <> '')
                   OR (jsonb_typeof(a.details->'status') = 'string' AND a.details->>'status' IN ('failed', 'error'))
                   OR (jsonb_typeof(a.details->'outcome') = 'string' AND a.details->>'outcome' = 'failed'))
           THEN 'error'
         WHEN lower(a.action) LIKE '%error%' OR lower(a.action) LIKE '%fail%' THEN 'error'
         WHEN lower(a.action) ~ '(delete|destroy|disable|revoke|reset|stop|shutdown|suspend|cancel|refused)' THEN 'warning'
         ELSE 'info'
       END)
  AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
       OR a.cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))
  AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL OR c.id IS NOT NULL)
ORDER BY a.created_at DESC
LIMIT $1 OFFSET $2;

-- ListAuditTaskOutcomes is the task outcome of each entry on an audit page that
-- carries a UPID: its task row's status, or the archive's once the row has been
-- archived. It is read for the page's own entries, by id, after the page is
-- listed, and never joined into ListAuditLogAdvanced's filter: audit_log is
-- large, and a join there would run for every row the filter scans. Each id is
-- a primary-key probe, and each UPID one on task_history's unique index or the
-- archive's primary key. An entry with no task row is not returned.
-- name: ListAuditTaskOutcomes :many
SELECT a.id,
       COALESCE(th.status, pt.status, ar.status)::text AS task_status,
       COALESCE(th.exit_status, pt.exit_status, ar.exit_status)::text AS task_exit_status
FROM audit_log a
LEFT JOIN task_history th ON th.upid = (a.details->>'upid') AND th.cluster_id = a.cluster_id
LEFT JOIN task_history pt ON pt.upid = (a.details->>'pbs_upid')
  AND a.resource_type = 'pbs_server' AND pt.pbs_server_id::text = a.resource_id
LEFT JOIN task_history_archive ar ON ar.upid = (a.details->>'upid') AND ar.cluster_id = a.cluster_id
WHERE a.id = ANY(sqlc.arg('ids')::uuid[])
  AND (th.upid IS NOT NULL OR pt.upid IS NOT NULL OR ar.upid IS NOT NULL);

-- CountAuditLogAdvanced returns the total matching the same filters, for the
-- audit page pagination. Must stay filter-for-filter in sync with
-- ListAuditLogAdvanced — in particular accessible_cluster_ids, with the
-- existence conjunct beside it, or the Total leaks how many entries the
-- caller's inaccessible clusters hold.
-- name: CountAuditLogAdvanced :one
SELECT count(*) FROM audit_log
WHERE (sqlc.narg('cluster_id')::uuid IS NULL OR cluster_id = sqlc.narg('cluster_id'))
  AND (sqlc.narg('resource_type')::text IS NULL OR resource_type = sqlc.narg('resource_type'))
  AND (sqlc.narg('user_id')::uuid IS NULL OR user_id = sqlc.narg('user_id'))
  AND (sqlc.narg('action')::text IS NULL OR action = sqlc.narg('action'))
  AND (sqlc.narg('source')::text IS NULL OR source = sqlc.narg('source'))
  AND (sqlc.narg('start_time')::timestamptz IS NULL OR created_at >= sqlc.narg('start_time'))
  AND (sqlc.narg('end_time')::timestamptz IS NULL OR created_at <= sqlc.narg('end_time'))
  AND (sqlc.narg('vmids')::int[] IS NULL OR vmid = ANY(sqlc.narg('vmids')::int[]))
  AND (sqlc.narg('severity')::text IS NULL OR sqlc.narg('severity')::text = CASE
         WHEN NOT (audit_log.resource_type = 'setting'
                   AND audit_log.resource_id = ANY(COALESCE(sqlc.narg('hidden_setting_keys')::text[], '{}')))
              AND ((jsonb_typeof(audit_log.details->'error') = 'string' AND audit_log.details->>'error' <> '')
                   OR (jsonb_typeof(audit_log.details->'status') = 'string' AND audit_log.details->>'status' IN ('failed', 'error'))
                   OR (jsonb_typeof(audit_log.details->'outcome') = 'string' AND audit_log.details->>'outcome' = 'failed'))
           THEN 'error'
         WHEN lower(audit_log.action) LIKE '%error%' OR lower(audit_log.action) LIKE '%fail%' THEN 'error'
         WHEN lower(audit_log.action) ~ '(delete|destroy|disable|revoke|reset|stop|shutdown|suspend|cancel|refused)' THEN 'warning'
         ELSE 'info'
       END)
  AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
       OR cluster_id = ANY(sqlc.narg('accessible_cluster_ids')::uuid[]))
  AND (sqlc.narg('accessible_cluster_ids')::uuid[] IS NULL
       OR EXISTS (SELECT 1 FROM clusters c WHERE c.id = audit_log.cluster_id));

-- name: ListDistinctAuditActions :many
SELECT DISTINCT action FROM audit_log ORDER BY action;

-- The accounts that made an entry, the deleted ones (removed) included.
-- name: ListDistinctAuditUsers :many
SELECT u.id, u.email, u.display_name, u.removed
FROM (SELECT id, email, display_name, false AS removed FROM users
      UNION ALL
      SELECT id, email, display_name, true FROM removed_users) u
WHERE EXISTS (SELECT 1 FROM audit_log a WHERE a.user_id = u.id)
ORDER BY u.display_name;

-- The latest take or release of a cluster's SDN lock, whose user is the likely
-- holder when the answer is a take (sdn_lock_acquired).
-- name: GetLatestSDNLockAction :one
SELECT action, user_id
FROM audit_log
WHERE cluster_id = $1
  AND resource_type = 'sdn'
  AND action IN ('sdn_lock_acquired', 'sdn_lock_released')
ORDER BY created_at DESC
LIMIT 1;
