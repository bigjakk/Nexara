-- A customer's handover follows a guest that a migration takes to another cluster
-- (internal/portalmove). A portal_moves row is written with the job's claim (ClaimMigrationJob).

-- name: ListPendingPortalMoves :many
SELECT id FROM portal_moves WHERE state = 'pending' ORDER BY created_at, id;

-- name: ListPendingPortalMovesFor :many
-- The pending moves into this guest, and the own one of the machine handed over there.
SELECT pm.id FROM portal_moves pm
WHERE pm.state = 'pending'
  AND (pm.target_cluster_id = sqlc.arg(cluster_id)::uuid AND pm.target_vmid = sqlc.arg(vmid)::int
    OR EXISTS (SELECT 1 FROM portal_machines m WHERE m.id = pm.machine_id AND m.detached_at IS NULL
               AND m.cluster_id = sqlc.arg(cluster_id)::uuid AND m.vmid = sqlc.arg(vmid)::int));

-- name: HasHeldPortalMove :one
-- Whether a pending move stands in the way of planning another for this guest: one bringing
-- its identity here, or the own one of the machine here while its job has not failed (a
-- failed one gives way to the next claim).
SELECT EXISTS (
    SELECT 1 FROM portal_moves pm JOIN migration_jobs j ON j.id = pm.job_id
    WHERE pm.state = 'pending'
      AND (pm.target_cluster_id = sqlc.arg(cluster_id)::uuid AND pm.target_vmid = sqlc.arg(vmid)::int
             AND EXISTS (SELECT 1 FROM vms v WHERE v.cluster_id = pm.target_cluster_id AND v.vmid = pm.target_vmid
                         -- A row with no identity yet may be it only if it is newer than the move.
                         AND (v.uid = pm.pve_uid OR v.uid = '' AND v.created_at > pm.created_at))
        OR j.status NOT IN ('failed', 'cancelled')
             AND EXISTS (SELECT 1 FROM portal_machines m WHERE m.id = pm.machine_id AND m.detached_at IS NULL
                         AND m.cluster_id = sqlc.arg(cluster_id)::uuid AND m.vmid = sqlc.arg(vmid)::int)
             -- Not a guest that has since taken the freed VMID.
             AND NOT EXISTS (SELECT 1 FROM vms v WHERE v.cluster_id = sqlc.arg(cluster_id)::uuid
                             AND v.vmid = sqlc.arg(vmid)::int AND v.uid <> '' AND v.uid <> pm.pve_uid)));

-- name: LockPendingPortalMove :one
-- The move with its job, locked for the settling transaction; no row once another pass did it.
SELECT pm.id, pm.job_id, pm.machine_id, pm.owner_id, pm.pve_uid, pm.target_cluster_id, pm.target_vmid, pm.decided_by,
       j.status AS job_status, j.completed_at, j.source_cluster_id, j.vmid AS source_vmid
FROM portal_moves pm
JOIN migration_jobs j ON j.id = pm.job_id
WHERE pm.id = $1 AND pm.state = 'pending'
FOR UPDATE OF pm;

-- name: LockPortalMoveMachine :one
SELECT * FROM portal_machines WHERE id = $1 FOR UPDATE;

-- name: SettlePortalMove :exec
UPDATE portal_moves SET state = sqlc.arg(state)::text, reason = sqlc.arg(reason)::text, settled_at = now()
WHERE id = sqlc.arg(id)::uuid AND state = 'pending';

-- name: DropPortalMoveOfJob :exec
-- For a job Proxmox never started: the machine is where it was. Kept when this job's claim took the
-- place of an earlier move (both times are the claim's now()): that one's transfer may be what runs.
UPDATE portal_moves pm SET state = 'dropped', reason = 'not_started', settled_at = now()
WHERE pm.job_id = $1 AND pm.state = 'pending'
  AND NOT EXISTS (SELECT 1 FROM portal_moves old WHERE old.machine_id = pm.machine_id
                  AND old.reason = 'superseded' AND old.settled_at = pm.created_at);

-- name: HasPendingPortalMove :one
SELECT EXISTS (SELECT 1 FROM portal_moves WHERE machine_id = $1 AND state = 'pending');

-- name: ListGuestsByUID :many
-- A cluster's guests of one kind with a Proxmox identity.
SELECT * FROM vms
WHERE cluster_id = sqlc.arg(cluster_id)::uuid AND uid = sqlc.arg(uid)::text AND uid <> '' AND type = sqlc.arg(type)::text
ORDER BY vmid;

-- name: MovePortalMachine :execrows
-- Takes the record to the guest's new place. People, limits, schedule, tenure and notes stay.
UPDATE portal_machines
SET cluster_id = sqlc.arg(cluster_id)::uuid, vmid = sqlc.arg(vmid)::int,
    guest_first_seen = sqlc.arg(guest_first_seen)::timestamptz, moved_at = sqlc.arg(moved_at)::timestamptz
WHERE id = sqlc.arg(id)::uuid AND detached_at IS NULL;

-- name: MarkPortalMoveFailed :exec
-- A handover that could not follow its guest waits for staff.
UPDATE portal_machines SET review_needed_at = COALESCE(review_needed_at, now()) WHERE id = $1 AND detached_at IS NULL;

-- name: SetPortalMoveTargetVMID :exec
-- The VMID the job sends the guest to, recorded before the call.
UPDATE portal_moves SET target_vmid = sqlc.arg(vmid)::int WHERE job_id = sqlc.arg(job_id)::uuid AND state = 'pending';

-- name: HasClusterBeenReadSince :one
-- Whether the cluster's guests have been read since then; a cluster with none, its nodes. The
-- guests of an offline node do not count: their rows are no longer stamped.
SELECT (EXISTS (SELECT 1 FROM vms v WHERE v.cluster_id = sqlc.arg(cluster_id)::uuid AND v.last_seen_at > sqlc.arg(since)::timestamptz)
    OR NOT EXISTS (SELECT 1 FROM vms v JOIN nodes o ON o.id = v.node_id AND o.status <> 'offline'
                   WHERE v.cluster_id = sqlc.arg(cluster_id)::uuid)
       AND EXISTS (SELECT 1 FROM nodes n WHERE n.cluster_id = sqlc.arg(cluster_id)::uuid AND n.last_seen_at > sqlc.arg(since)::timestamptz))::boolean;

-- name: SetPortalMachineMovedAt :exec
-- The guest is back where it was: what the portal reads by VMID starts again from its return,
-- since another guest may have held the VMID meanwhile.
UPDATE portal_machines SET moved_at = sqlc.arg(moved_at)::timestamptz WHERE id = sqlc.arg(id)::uuid AND detached_at IS NULL;
