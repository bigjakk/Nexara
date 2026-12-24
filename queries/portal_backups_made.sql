-- Backups customers make through the portal (migration 000185, portal_backups): the claim's caps, the
-- engine's reconcile, rotation, delete and the scheduler (internal/portalbackup).

-- name: LockPortalMachineForBackup :one
-- The row lock that serializes the caps of one machine, with what the claim and the delete need of it.
SELECT id, cluster_id, vmid, guest_type, pve_uid, tenure_started_at, backup_limit, owner_id,
       suspended_at, review_needed_at, detached_at, backup_schedule, backup_weekday, backup_hour, backup_next_at,
       restore_attention_at, denied_permissions
FROM portal_machines
WHERE id = sqlc.arg(machine_id)::uuid
FOR UPDATE;

-- name: GetPortalMachineBackupState :one
-- The same, read without the lock.
SELECT id, cluster_id, vmid, guest_type, pve_uid, tenure_started_at, backup_limit, owner_id,
       suspended_at, review_needed_at, detached_at, backup_schedule, backup_weekday, backup_hour, backup_next_at,
       restore_attention_at, denied_permissions
FROM portal_machines
WHERE id = sqlc.arg(machine_id)::uuid;

-- name: LockPortalBackupCluster :exec
-- Serializes the concurrency check of one cluster's claims (released at commit).
SELECT pg_advisory_xact_lock(hashtextextended('portal_backups:' || sqlc.arg(cluster_id)::text, 0));

-- name: GetPortalBackupTarget :one
-- The storage staff chose for customer backups on the cluster, even one that left it; no row: none
-- chosen. A run reads this one, so it waits for a storage that went missing (target_space, which
-- a node back within six hours still runs) instead of moving on; the tab reads GetLivePortalBackupTarget.
SELECT storage FROM portal_backup_storages
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND portal_target;

-- name: GetLivePortalBackupTarget :one
-- The target as the Backups tab offers it: only while it is still a backup storage of the cluster
-- (as ListPortalBackupStorageChoices finds one) on the guest's node, where a run writes to it: a
-- storage on one node serves only that node's guests. While it is not, the tab offers neither Back up
-- now nor a schedule, and a schedule can't be turned on. Enabled: Proxmox lists a storage on every
-- node, disabled on those its nodes setting leaves out.
SELECT pbs.storage FROM portal_backup_storages pbs
WHERE pbs.cluster_id = sqlc.arg(cluster_id)::uuid AND pbs.portal_target
  AND EXISTS (SELECT 1 FROM storage_pools sp
              WHERE sp.cluster_id = pbs.cluster_id AND sp.storage = pbs.storage
                AND sp.node_id = sqlc.arg(node_id)::uuid AND sp.enabled
                AND 'backup' = ANY (string_to_array(replace(sp.content, ' ', ''), ',')));

-- name: CountOpenPortalRestoresOfMachine :one
-- As HasOpenPortalRestore: a 'checking' claim a crashed request left behind (10 minutes) is not open.
SELECT count(*) FROM portal_restores
WHERE machine_id = sqlc.arg(machine_id)::uuid
  AND (state IN ('dispatching', 'running', 'finalizing')
       OR (state = 'checking' AND updated_at >= now() - interval '10 minutes'));

-- name: CountOpenPortalBackupsOfMachine :one
SELECT count(*) FROM portal_backups
WHERE machine_id = sqlc.arg(machine_id)::uuid AND state IN ('starting', 'running');

-- name: CountManualPortalBackupsSince :one
-- Back up now's daily cap: the requests of the last day, whatever became of them.
SELECT count(*) FROM portal_backups
WHERE machine_id = sqlc.arg(machine_id)::uuid AND NOT scheduled AND created_at >= sqlc.arg(since)::timestamptz;

-- name: CountOpenPortalBackupsOfCluster :one
SELECT count(*) FROM portal_backups
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND state IN ('starting', 'running');

-- name: CountOpenContainerBackupsOfOwner :one
-- The backups of containers an owner has open in the cluster, on any of their machines.
SELECT count(*) FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
WHERE b.cluster_id = sqlc.arg(cluster_id)::uuid AND b.state IN ('starting', 'running')
  AND m.guest_type = 'lxc' AND m.owner_id = sqlc.arg(owner_id);

-- name: InsertPortalBackupClaim :one
-- The claim: a 'starting' row holding the machine's one open slot until the call is made.
INSERT INTO portal_backups (machine_id, cluster_id, vmid, node, storage, scheduled, due_at, created_by, state)
VALUES (sqlc.arg(machine_id)::uuid, sqlc.arg(cluster_id)::uuid, sqlc.arg(vmid)::int, sqlc.arg(node), sqlc.arg(storage),
        sqlc.arg(scheduled)::boolean, sqlc.narg(due_at)::timestamptz, sqlc.narg(created_by)::uuid, 'starting')
RETURNING *;

-- name: DeletePortalBackupClaim :execrows
-- Gives a claim back when the call was refused or never made. Only a claim with no task.
DELETE FROM portal_backups
WHERE id = sqlc.arg(id)::uuid AND state = 'starting' AND upid = '';

-- name: SetPortalBackupRunning :one
UPDATE portal_backups SET state = 'running', upid = sqlc.arg(upid)::text
WHERE id = sqlc.arg(id)::uuid AND state = 'starting' AND upid = ''
RETURNING id;

-- name: GetStoragePoolOnNode :one
-- The storage's row on one node: what the free-space floor reads.
SELECT * FROM storage_pools
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND node_id = sqlc.arg(node_id)::uuid AND storage = sqlc.arg(storage);

-- name: ListOpenPortalBackups :many
-- Every backup that still needs the engine's eye, oldest first, with the machine it belongs to.
SELECT b.id, b.machine_id, b.cluster_id, b.vmid, b.node, b.storage, b.key_node, b.volid, b.ctime, b.size, b.scheduled,
       b.created_by, b.state, b.upid, b.delete_upid, b.deleted_by, b.created_at, b.updated_at,
       m.pve_uid, m.guest_type, m.tenure_started_at, m.detached_at
FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
WHERE b.state IN ('starting', 'running', 'deleting')
ORDER BY b.created_at, b.id
LIMIT 500;

-- name: FailPortalBackup :one
-- Ends a backup that will not be present: compare-and-set on its state.
UPDATE portal_backups
SET state = 'failed', failure = sqlc.arg(failure)::text,
    task_ended_at = COALESCE(sqlc.narg(task_ended_at)::timestamptz, task_ended_at)
WHERE id = sqlc.arg(id)::uuid AND state = sqlc.arg(from_state)::text
RETURNING id;

-- name: MarkPortalBackupPresent :one
-- A finished backup, matched to its volume in the inventory.
UPDATE portal_backups
SET state = 'present', key_node = sqlc.arg(key_node)::text, volid = sqlc.arg(volid)::text, ctime = sqlc.arg(ctime)::bigint,
    size = sqlc.arg(size)::bigint, task_ended_at = sqlc.narg(task_ended_at)::timestamptz, present_at = now(), rotated = false
WHERE id = sqlc.arg(id)::uuid AND state = 'running'
RETURNING id;

-- name: ListPortalBackupVolumesInUse :many
-- The volumes of a storage that a present or deleting row already names: a backup is one row's at a time.
SELECT key_node, volid FROM portal_backups
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND storage = sqlc.arg(storage) AND state IN ('present', 'deleting');

-- name: ListPortalBackupsOfMachine :many
-- The machine's current-tenure backups in the given states whose facts say what the row claims: read
-- ok, the record's uid, its kind of guest. A row the facts cannot vouch for is not portal-made as far as the count,
-- rotation, delete and the listing's marks are concerned. Oldest first.
SELECT b.id, b.storage, b.key_node, b.volid, b.ctime, b.size, b.scheduled, b.created_by, b.state, b.node, b.rotated, b.created_at, b.failure
FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
JOIN backup_facts f ON f.cluster_id = b.cluster_id AND f.node = b.key_node AND f.volid = b.volid
                   AND f.ctime = b.ctime AND f.size = b.size
WHERE b.machine_id = sqlc.arg(machine_id)::uuid AND b.cluster_id = m.cluster_id
  AND b.state = ANY (sqlc.arg(states)::text[])
  AND b.created_at >= m.tenure_started_at
  AND m.pve_uid <> '' AND f.state = 'ok' AND f.uid = m.pve_uid AND f.guest_type = m.guest_type
ORDER BY b.ctime, b.id;

-- name: ListUnrotatedPortalBackups :many
-- The present backups whose rotation has not finished, with their machine's limit. The facts check of
-- ListPortalBackupsOfMachine applies to the row itself too: an unverified one is never rotated for.
SELECT b.id, b.machine_id, b.cluster_id, b.present_at, m.backup_limit, m.detached_at
FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
WHERE b.state = 'present' AND NOT b.rotated AND b.cluster_id = m.cluster_id AND b.created_at >= m.tenure_started_at
ORDER BY b.present_at, b.id
LIMIT 200;

-- name: SetPortalBackupRotated :execrows
UPDATE portal_backups SET rotated = true WHERE id = sqlc.arg(id)::uuid AND state = 'present' AND NOT rotated;

-- name: CountDeletingPortalBackupsOfMachine :one
SELECT count(*) FROM portal_backups
WHERE machine_id = sqlc.arg(machine_id)::uuid AND state = 'deleting';

-- name: GetPortalBackupForDelete :one
-- One row of a machine with whether its facts vouch for it (as ListPortalBackupsOfMachine reads them)
-- and whether it is of the machine's current tenure.
SELECT b.id, b.machine_id, b.cluster_id, b.vmid, b.node, b.storage, b.key_node, b.volid, b.ctime, b.size, b.state,
       (b.created_at >= m.tenure_started_at)::boolean AS current_tenure,
       (m.pve_uid <> '' AND EXISTS (
            SELECT 1 FROM backup_facts f
            WHERE f.cluster_id = b.cluster_id AND f.node = b.key_node AND f.volid = b.volid AND f.ctime = b.ctime
              AND f.size = b.size AND f.state = 'ok' AND f.uid = m.pve_uid AND f.guest_type = m.guest_type))::boolean AS verified
FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
WHERE b.id = sqlc.arg(id)::uuid AND b.machine_id = sqlc.arg(machine_id)::uuid AND b.cluster_id = m.cluster_id;

-- name: ClaimPortalBackupDelete :one
-- present -> deleting, for the machine's current tenure only. No row: it is not present any more.
UPDATE portal_backups b
SET state = 'deleting', deleted_by = sqlc.narg(deleted_by)::uuid
FROM portal_machines m
WHERE b.id = sqlc.arg(id)::uuid AND b.machine_id = sqlc.arg(machine_id)::uuid AND m.id = b.machine_id
  AND b.cluster_id = m.cluster_id AND b.state = 'present' AND b.created_at >= m.tenure_started_at
RETURNING b.id;

-- name: RevertPortalBackupDelete :execrows
-- A delete that did not happen: back to present.
UPDATE portal_backups SET state = 'present', deleted_by = NULL, delete_upid = ''
WHERE id = sqlc.arg(id)::uuid AND state = 'deleting';

-- name: SetPortalBackupDeleteUPID :execrows
UPDATE portal_backups SET delete_upid = sqlc.arg(upid)::text
WHERE id = sqlc.arg(id)::uuid AND state = 'deleting' AND delete_upid = '';

-- name: SettlePortalBackupDeleted :execrows
-- deleting -> deleted: its task finished, or the backup is gone (failure 'gone').
UPDATE portal_backups
SET state = 'deleted', failure = sqlc.arg(failure)::text, deleted_at = now()
WHERE id = sqlc.arg(id)::uuid AND state = 'deleting';

-- name: FindPortalBackupByVolume :one
-- The current-tenure present or deleting row of the machine that names the volume, for a route that
-- resolved the listing's backup to its place. No row: not made in the portal.
SELECT b.id, b.state FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
WHERE b.machine_id = sqlc.arg(machine_id)::uuid AND b.cluster_id = m.cluster_id
  AND b.storage = sqlc.arg(storage) AND b.key_node = sqlc.arg(key_node) AND b.volid = sqlc.arg(volid)
  AND b.state IN ('present', 'deleting') AND b.created_at >= m.tenure_started_at;

-- name: ListGonePortalBackups :many
-- Present rows unchanged since `before` whose backup neither inventory lists any more, on a storage whose
-- listing is healthy (a listing that failed keeps its archive rows, and one that is missing proves nothing).
SELECT b.id FROM portal_backups b
WHERE b.state = 'present' AND b.updated_at < sqlc.arg(before)::timestamptz
  AND EXISTS (SELECT 1 FROM pve_backup_listings l
              WHERE l.cluster_id = b.cluster_id AND l.storage = b.storage AND l.node = b.key_node
                AND l.state IN ('listed', 'registered_pbs'))
  AND NOT EXISTS (SELECT 1 FROM pve_backup_archives a
                  WHERE a.cluster_id = b.cluster_id AND a.storage = b.storage AND a.node = b.key_node AND a.volid = b.volid)
  AND NOT EXISTS (SELECT 1 FROM pve_backup_listings l
                  JOIN pbs_snapshots s ON s.pbs_server_id = l.pbs_server_id AND s.datastore = l.datastore AND s.ns = l.namespace
                  WHERE l.cluster_id = b.cluster_id AND l.storage = b.storage AND l.state = 'registered_pbs'
                    AND s.backup_type = (SELECT CASE m.guest_type WHEN 'lxc' THEN 'ct' ELSE 'vm' END FROM portal_machines m WHERE m.id = b.machine_id)
                    AND s.backup_id = b.vmid::text AND s.backup_time = b.ctime)
ORDER BY b.updated_at, b.id
LIMIT 100;

-- name: MarkPortalBackupGone :execrows
UPDATE portal_backups SET state = 'deleted', failure = 'gone', deleted_at = now()
WHERE id = sqlc.arg(id)::uuid AND state = 'present';

-- name: ListDuePortalBackupMachines :many
-- The machines whose schedule has a run due, oldest first.
SELECT id, cluster_id, vmid, guest_type, backup_schedule, backup_weekday, backup_hour, backup_next_at
FROM portal_machines
WHERE backup_next_at IS NOT NULL AND backup_next_at <= sqlc.arg(now)::timestamptz AND detached_at IS NULL
ORDER BY backup_next_at, id
LIMIT 200;

-- name: AdvancePortalBackupNext :execrows
-- Moves a schedule on from the slot that was due, NULL when it is off now. Compare-and-set on the slot:
-- another replica, or a staff or customer change of the schedule, that moved it first wins.
UPDATE portal_machines SET backup_next_at = sqlc.narg(next_at)::timestamptz
WHERE id = sqlc.arg(id)::uuid AND backup_next_at = sqlc.arg(expected)::timestamptz;

-- name: GetOpenPortalBackupOfMachine :one
-- The machine's open backup, for the listing's summary.
SELECT created_at, scheduled FROM portal_backups
WHERE machine_id = sqlc.arg(machine_id)::uuid AND state IN ('starting', 'running');

-- name: SetMachinePortalBackupsRotated :execrows
-- Gives up the rotation of every present backup of the machine (a rotation delete's task failed).
UPDATE portal_backups SET rotated = true WHERE machine_id = sqlc.arg(machine_id)::uuid AND state = 'present' AND NOT rotated;

-- name: ListPortalBackupNotedVolumes :many
-- The backups of one guest on one storage whose notes are exactly what the portal's vzdump writes: the
-- only ones that can be the portal's. An archive answers node and volid; a snapshot of a registered PBS
-- storage (its comment is the notes' first line) answers backup_id and backup_time, and the caller
-- builds the volume id.
SELECT a.node::text AS node, a.volid::text AS volid, ''::text AS backup_id, 0::bigint AS backup_time
FROM pve_backup_archives a
WHERE a.cluster_id = sqlc.arg(cluster_id)::uuid AND a.storage = sqlc.arg(storage) AND a.vmid = sqlc.arg(vmid)::int
  AND a.ctime >= sqlc.arg(since)::bigint AND a.notes = 'portal backup'
UNION ALL
SELECT ''::text, ''::text, s.backup_id::text, s.backup_time
FROM pve_backup_listings l
JOIN pbs_snapshots s ON s.pbs_server_id = l.pbs_server_id AND s.datastore = l.datastore AND s.ns = l.namespace
WHERE l.cluster_id = sqlc.arg(cluster_id)::uuid AND l.storage = sqlc.arg(storage) AND l.state = 'registered_pbs'
  AND s.backup_type = sqlc.arg(backup_type)::text AND s.backup_id = sqlc.arg(vmid)::int::text AND s.backup_time >= sqlc.arg(since)::bigint
  AND s.comment = 'portal backup';

-- name: SetPortalMachineBackupLimit :execrows
UPDATE portal_machines SET backup_limit = sqlc.arg(backup_limit)::int
WHERE id = sqlc.arg(id)::uuid AND detached_at IS NULL;

-- name: SetPortalMachineBackupSchedule :execrows
-- The customer's schedule and its next run (NULL when off).
UPDATE portal_machines
SET backup_schedule = sqlc.arg(schedule)::text, backup_weekday = sqlc.arg(weekday)::smallint,
    backup_hour = sqlc.arg(hour)::smallint, backup_next_at = sqlc.narg(next_at)::timestamptz
WHERE id = sqlc.arg(id)::uuid AND detached_at IS NULL;

-- name: ClearPortalBackupTarget :exec
-- First half of a change of target: the unique index allows one target a cluster and is checked row by row,
-- so the old one goes before the new one is set.
UPDATE portal_backup_storages SET portal_target = false WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND portal_target;

-- name: SetPortalBackupTarget :exec
-- The one chosen storage customer backups go to ('' sets none), after ClearPortalBackupTarget.
UPDATE portal_backup_storages SET portal_target = true
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND storage = sqlc.arg(target)::text;

-- name: GetPortalBackupBlocksRestore :one
-- What of the machine's own backups a restore claim must wait for: a portal backup open on the machine,
-- and whether the chosen backup is itself being deleted.
SELECT
    EXISTS (SELECT 1 FROM portal_backups o WHERE o.machine_id = sqlc.arg(machine_id)::uuid AND o.state IN ('starting', 'running'))::boolean AS backup_open,
    -- Deleting, or deleted by the portal (not found gone) while the inventory may still list it.
    EXISTS (SELECT 1 FROM portal_backups d WHERE d.machine_id = sqlc.arg(machine_id)::uuid
            AND (d.state = 'deleting' OR (d.state = 'deleted' AND d.failure <> 'gone'))
            AND d.storage = sqlc.arg(storage)::text AND d.key_node = sqlc.arg(key_node)::text AND d.volid = sqlc.arg(volid)::text)::boolean AS backup_deleting;

-- name: GetLastScheduledPortalBackupDue :one
-- The slot the machine's newest scheduled backup row of the current tenure answered (any state that still exists): slot to slot,
-- so a run claimed late (queued behind the cluster's cap) does not shorten the next gap.
SELECT COALESCE(b.due_at, b.created_at)::timestamptz AS due FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
WHERE b.machine_id = sqlc.arg(machine_id)::uuid AND b.cluster_id = m.cluster_id AND b.scheduled
  AND b.created_at >= m.tenure_started_at
ORDER BY COALESCE(b.due_at, b.created_at) DESC LIMIT 1;

-- name: GetNewestPortalBackupOfMachine :one
-- The machine's newest backup row of the current tenure, whatever became of it.
SELECT b.state, b.scheduled, b.created_at FROM portal_backups b
JOIN portal_machines m ON m.id = b.machine_id
WHERE b.machine_id = sqlc.arg(machine_id)::uuid AND b.created_at >= m.tenure_started_at
ORDER BY b.created_at DESC, b.id DESC
LIMIT 1;
