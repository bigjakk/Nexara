-- Self-service portal (migrations/000177). A machine is keyed on (cluster_id,
-- vmid), not on a vms row: the sync drops and re-inserts those.

-- name: GetPortalAccess :one
-- One machine as one user sees it: the owner, or a member (permissions is NULL
-- for an owner who is not also a member). No row for a detached machine or a
-- user with no part in it, so the caller cannot tell the two apart.
SELECT m.*, COALESCE(m.owner_id = sqlc.arg(user_id)::uuid, false)::boolean AS is_owner, mu.permissions AS member_permissions,
       -- The job of a pending move to another cluster, '' when there is none.
       -- A running job whose instance has stopped beating reads as failed already.
       COALESCE((SELECT CASE WHEN j.status = 'migrating' AND j.heartbeat_at < now() - interval '2 minutes'
                             THEN 'failed' ELSE j.status END
                 FROM portal_moves pm JOIN migration_jobs j ON j.id = pm.job_id
                 WHERE pm.machine_id = m.id AND pm.state = 'pending'), '')::text AS move_job_status
FROM portal_machines m
LEFT JOIN portal_machine_users mu ON mu.machine_id = m.id AND mu.user_id = sqlc.arg(user_id)::uuid
WHERE m.id = sqlc.arg(machine_id)::uuid
  AND m.detached_at IS NULL
  AND (m.owner_id = sqlc.arg(user_id)::uuid OR mu.user_id IS NOT NULL);

-- name: ListPortalMachinesForUser :many
SELECT m.*, COALESCE(m.owner_id = sqlc.arg(user_id)::uuid, false)::boolean AS is_owner, mu.permissions AS member_permissions
FROM portal_machines m
LEFT JOIN portal_machine_users mu ON mu.machine_id = m.id AND mu.user_id = sqlc.arg(user_id)::uuid
WHERE m.detached_at IS NULL
  AND (m.owner_id = sqlc.arg(user_id)::uuid OR mu.user_id IS NOT NULL)
ORDER BY m.created_at, m.id;

-- name: CountPortalMachinesForUser :one
SELECT count(*)
FROM portal_machines m
LEFT JOIN portal_machine_users mu ON mu.machine_id = m.id AND mu.user_id = sqlc.arg(user_id)::uuid
WHERE m.detached_at IS NULL
  AND (m.owner_id = sqlc.arg(user_id)::uuid OR mu.user_id IS NOT NULL);

-- name: AdoptPortalMachineUID :execrows
-- Once: only a record that has no uid yet takes one, and only if it still
-- holds the guest_first_seen that Decide compared.
UPDATE portal_machines SET pve_uid = sqlc.arg(pve_uid)
WHERE id = sqlc.arg(id) AND pve_uid = '' AND guest_first_seen = sqlc.arg(expected_first_seen)
  AND detached_at IS NULL;

-- name: ReanchorPortalMachineFirstSeen :execrows
UPDATE portal_machines SET guest_first_seen = sqlc.arg(guest_first_seen)
WHERE id = sqlc.arg(id) AND pve_uid = sqlc.arg(expected_pve_uid) AND detached_at IS NULL;

-- name: DetachPortalMachine :execrows
-- The identity check's detach: only the record Load read, still holding the
-- uid and first-seen time it compared, so a staff confirm-identity that
-- re-anchored it in between is not undone by a stale request, and not one a
-- restore keeps, which may have ended since Load read the record.
UPDATE portal_machines m SET detached_at = now()
WHERE m.id = sqlc.arg(id) AND m.detached_at IS NULL
  AND m.pve_uid = sqlc.arg(expected_pve_uid) AND m.guest_first_seen = sqlc.arg(expected_first_seen)
  AND NOT EXISTS (SELECT 1 FROM portal_moves pm WHERE pm.machine_id = m.id AND pm.state = 'pending')
  AND NOT portal_restore_keeps(m.id);

-- name: MarkPortalMachineReviewNeeded :execrows
-- Conditional on what Load read, like DetachPortalMachine.
UPDATE portal_machines SET review_needed_at = now()
WHERE id = sqlc.arg(id) AND review_needed_at IS NULL AND detached_at IS NULL
  AND pve_uid = sqlc.arg(expected_pve_uid) AND guest_first_seen = sqlc.arg(expected_first_seen);

-- name: FillBlankPortalMachineNames :execrows
-- The inventory pass: a machine handed over while its guest still had Proxmox's default name
-- (before the first sync had the real one) has no stored name, so its invites say "your
-- machine". It takes the guest's first real name, once: the stored name is what staff compare
-- in a review ("Handed over as"), so it never follows a later rename. Only from the guest
-- portal.Decide finds Available (same kind, and the same uid, or the same age for a record
-- without one), never in review, and never a default name (default_name, portal.DefaultNamePattern).
UPDATE portal_machines m SET display_name = v.name
FROM vms v
WHERE m.cluster_id = sqlc.arg(cluster_id) AND m.detached_at IS NULL AND m.review_needed_at IS NULL
  AND m.display_name = '' AND v.cluster_id = m.cluster_id AND v.vmid = m.vmid AND v.type = m.guest_type
  AND ((m.pve_uid <> '' AND v.uid = m.pve_uid) OR (m.pve_uid = '' AND v.created_at = m.guest_first_seen))
  AND v.name <> '' AND v.name !~ sqlc.arg(default_name)::text;
