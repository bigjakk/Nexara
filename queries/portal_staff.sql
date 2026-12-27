-- Self-service portal: the staff side of a handed-over machine (migrations/000177, 000178).

-- name: GetActivePortalMachineByGuest :one
SELECT * FROM portal_machines
WHERE cluster_id = $1 AND vmid = $2 AND detached_at IS NULL;

-- name: LockActivePortalMachineByGuest :one
-- The same row, locked for the transaction: two staff changing one machine queue.
SELECT * FROM portal_machines
WHERE cluster_id = $1 AND vmid = $2 AND detached_at IS NULL
FOR UPDATE;

-- name: InsertPortalMachine :exec
INSERT INTO portal_machines (id, cluster_id, vmid, guest_type, pve_uid, guest_first_seen, owner_id,
                             snapshot_limit, people_limit, memory_snapshots, denied_permissions, display_name, created_by)
VALUES (sqlc.arg(id), sqlc.arg(cluster_id), sqlc.arg(vmid), sqlc.arg(guest_type), sqlc.arg(pve_uid),
        sqlc.arg(guest_first_seen), sqlc.arg(owner_id), sqlc.arg(snapshot_limit), sqlc.arg(people_limit),
        sqlc.arg(memory_snapshots), COALESCE(sqlc.narg(denied_permissions)::text[], '{}'),
        sqlc.arg(display_name), sqlc.arg(created_by));

-- name: UpdatePortalMachineLimits :execrows
-- A NULL argument leaves that limit as it is.
UPDATE portal_machines
SET snapshot_limit = COALESCE(sqlc.narg(snapshot_limit)::int, snapshot_limit),
    people_limit = COALESCE(sqlc.narg(people_limit)::int, people_limit),
    memory_snapshots = COALESCE(sqlc.narg(memory_snapshots)::boolean, memory_snapshots),
    denied_permissions = COALESCE(sqlc.narg(denied_permissions)::text[], denied_permissions)
WHERE id = sqlc.arg(id) AND detached_at IS NULL;

-- name: RemoveAllPortalMachineMembers :execrows
DELETE FROM portal_machine_users WHERE machine_id = $1;

-- name: RemovePortalMachineMember :execrows
DELETE FROM portal_machine_users WHERE machine_id = $1 AND user_id = $2;

-- name: SuspendPortalMachine :execrows
-- Keeps the first suspension time when it is already suspended.
UPDATE portal_machines SET suspended_at = COALESCE(suspended_at, now())
WHERE id = $1 AND detached_at IS NULL;

-- name: ResumePortalMachine :execrows
UPDATE portal_machines SET suspended_at = NULL
WHERE id = $1 AND detached_at IS NULL;

-- name: ConfirmPortalMachineIdentity :execrows
-- Staff's "it is the same machine": the record takes the guest's uid and first-seen time
-- now, and leaves review. Whether it is waiting for this is the caller's decision, made
-- on the locked row from the identity check (the stored review time may not be set yet).
UPDATE portal_machines
SET pve_uid = sqlc.arg(pve_uid), guest_first_seen = sqlc.arg(guest_first_seen), review_needed_at = NULL,
    identity_confirmed_at = now()
WHERE id = sqlc.arg(id) AND detached_at IS NULL;

-- name: DetachPortalMachineByID :execrows
-- Staff's detach: access ends, the record and its history stay.
UPDATE portal_machines SET detached_at = now()
WHERE id = $1 AND detached_at IS NULL;

-- name: DetachPortalMachineByGuest :one
-- The destroy hook: the active record of a guest that was just destroyed. No row when
-- the guest was not handed over, a migration is taking the handover elsewhere (what was
-- destroyed is then the copy left behind), or a restore keeps the record (portal_restore_keeps):
-- staff's own restore of the container, done wrong, is destroyed and made again.
UPDATE portal_machines SET detached_at = now()
WHERE cluster_id = $1 AND vmid = $2 AND detached_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM portal_moves pm WHERE pm.machine_id = portal_machines.id AND pm.state = 'pending')
  AND NOT portal_restore_keeps(portal_machines.id)
RETURNING id;

-- name: ListPortalMachinesOwnedBy :many
-- The active machines an account owns, named as the staff list names them: what the refusal to
-- delete the account lists, and what a delete that detaches them was confirmed for.
SELECT m.id, m.cluster_id, c.name AS cluster_name, m.vmid, m.guest_type, m.display_name,
       COALESCE(v.name, '')::text AS guest_name, v.type AS guest_row_type
FROM portal_machines m
JOIN clusters c ON c.id = m.cluster_id
LEFT JOIN vms v ON v.cluster_id = m.cluster_id AND v.vmid = m.vmid
WHERE m.owner_id = $1 AND m.detached_at IS NULL
ORDER BY c.name, m.vmid;

-- name: DetachPortalMachinesOwnedBy :many
-- The delete of an owner detaches its active machines in its own transaction, as
-- portal_machines_owner_or_detached requires. The records and their history stay.
UPDATE portal_machines SET detached_at = now()
WHERE owner_id = $1 AND detached_at IS NULL
RETURNING id, cluster_id, vmid;

-- name: RemovePortalMembershipsOf :many
-- The delete of an account removes its places on active machines itself, so that each is
-- audited: the cascade would drop them unrecorded. A detached machine's places go with the
-- cascade, as they give no access.
WITH removed AS (
    DELETE FROM portal_machine_users mu
    USING portal_machines m
    WHERE mu.machine_id = m.id AND mu.user_id = $1 AND m.detached_at IS NULL
    RETURNING mu.machine_id
)
SELECT m.id AS machine_id, m.cluster_id, m.vmid
FROM removed r
JOIN portal_machines m ON m.id = r.machine_id
ORDER BY m.cluster_id, m.vmid;

-- name: ListPortalMachineMembersForStaff :many
SELECT mu.user_id, u.email, u.display_name, mu.permissions,
       (u.password_hash = '' AND u.auth_source = 'local')::boolean AS pending
FROM portal_machine_users mu
JOIN users u ON u.id = mu.user_id
WHERE mu.machine_id = $1
ORDER BY mu.created_at, mu.user_id;

-- name: ListPortalAdminMachines :many
-- Every active machine for the staff list, with what the identity check reads from the guest
-- (the state is decided in Go by portal.Decide, which changes nothing). cluster_ids NULL: every
-- cluster; otherwise only those.
SELECT m.id, m.cluster_id, c.name AS cluster_name, m.vmid, m.guest_type, m.pve_uid, m.guest_first_seen,
       m.review_needed_at, m.suspended_at, m.display_name, m.restore_attention_at,
       v.id AS guest_id, COALESCE(v.name, '')::text AS guest_name, v.uid AS guest_uid, v.created_at AS guest_created_at,
       v.type AS guest_row_type, COALESCE(v.lock_state, '')::text AS guest_lock,
       COALESCE(l.state, '')::text AS restore_state, COALESCE(l.outcome, '')::text AS restore_outcome,
       COALESCE(o.email, '')::text AS owner_email,
       COALESCE(o.password_hash = '' AND o.auth_source = 'local', false)::boolean AS owner_pending,
       (SELECT count(*) FROM portal_machine_users mu WHERE mu.machine_id = m.id)::bigint AS people_count
FROM portal_machines m
JOIN clusters c ON c.id = m.cluster_id
LEFT JOIN vms v ON v.cluster_id = m.cluster_id AND v.vmid = m.vmid
LEFT JOIN LATERAL (SELECT r.state, r.outcome FROM portal_restores r WHERE r.machine_id = m.id
                   ORDER BY r.created_at DESC LIMIT 1) l ON true
LEFT JOIN users o ON o.id = m.owner_id
WHERE m.detached_at IS NULL
  AND (sqlc.narg(cluster_ids)::uuid[] IS NULL OR m.cluster_id = ANY(sqlc.narg(cluster_ids)::uuid[]))
ORDER BY c.name, m.vmid;

-- name: CountPortalMachinesByUser :many
-- For the users list: how many active machines each of the listed accounts owns or belongs to,
-- counting only machines in cluster_ids (NULL: every cluster) that the caller may view as their kind:
-- vm_cluster_ids for a VM, container_cluster_ids for a container (NULL: every cluster).
SELECT u.id AS user_id,
       (SELECT count(*) FROM portal_machines m
        WHERE m.detached_at IS NULL
          AND (sqlc.narg(cluster_ids)::uuid[] IS NULL OR m.cluster_id = ANY(sqlc.narg(cluster_ids)::uuid[]))
          AND CASE m.guest_type
                WHEN 'lxc' THEN sqlc.narg(container_cluster_ids)::uuid[] IS NULL OR m.cluster_id = ANY(sqlc.narg(container_cluster_ids)::uuid[])
                ELSE sqlc.narg(vm_cluster_ids)::uuid[] IS NULL OR m.cluster_id = ANY(sqlc.narg(vm_cluster_ids)::uuid[])
              END
          AND (m.owner_id = u.id OR EXISTS (SELECT 1 FROM portal_machine_users mu WHERE mu.machine_id = m.id AND mu.user_id = u.id)))::bigint AS machines
FROM users u
WHERE u.id = ANY(sqlc.arg(user_ids)::uuid[]);

-- name: MarkPortalMemberOpened :execrows
-- The first time a member opens a machine; later opens change nothing.
UPDATE portal_machine_users SET first_opened_at = now()
WHERE machine_id = $1 AND user_id = $2 AND first_opened_at IS NULL;

-- name: DetachPortalMachineOfDestroyedGuest :one
-- The collector's: a destroy task that started at started_at (the caller adds its clock-skew
-- margin) ended the guest, so the active record of that VMID, if handed over before, ends too. A
-- conversion to a template ends it the same way: a template cannot be handed over. Not one a restore
-- keeps (DetachPortalMachineByGuest).
UPDATE portal_machines SET detached_at = now()
WHERE cluster_id = $1 AND vmid = $2 AND detached_at IS NULL
  AND GREATEST(created_at, moved_at) <= sqlc.arg(started_at)::timestamptz
  AND NOT EXISTS (SELECT 1 FROM portal_moves pm WHERE pm.machine_id = portal_machines.id AND pm.state = 'pending')
  AND NOT portal_restore_keeps(portal_machines.id)
RETURNING id;

-- name: MarkPortalMachineRestored :many
-- The collector's: a restore that ended at finished_at (the caller adds its clock-skew margin)
-- replaced what sat on the VMID, so the active record, if handed over before it ended, waits for
-- staff to confirm it. A restore that ended before staff's latest confirmation was seen by that check.
-- A record a migration is still taking to that VMID is marked too: nothing would look again.
UPDATE portal_machines m SET review_needed_at = now()
WHERE m.detached_at IS NULL AND m.review_needed_at IS NULL
  AND ((m.cluster_id = $1 AND m.vmid = $2
        AND GREATEST(m.created_at, m.moved_at) <= sqlc.arg(finished_at)::timestamptz
        AND (m.identity_confirmed_at IS NULL OR m.identity_confirmed_at < sqlc.arg(finished_at)::timestamptz))
    OR EXISTS (SELECT 1 FROM portal_moves pm
               WHERE pm.machine_id = m.id AND pm.state = 'pending' AND pm.target_cluster_id = $1
                 AND pm.target_vmid = $2 AND pm.created_at <= sqlc.arg(finished_at)::timestamptz))
RETURNING id;
