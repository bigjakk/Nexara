-- Snapshots taken through the self-service portal (migrations/000177, portal_snapshots).
-- A row is the provenance of one snapshot and holds a slot of the machine's limit.

-- name: LockPortalMachineForSnapshot :one
-- The row lock that serializes the limit check and the insert of two requests for one machine.
SELECT id FROM portal_machines
WHERE id = sqlc.arg(machine_id)::uuid AND detached_at IS NULL
FOR UPDATE;

-- name: CountPortalSnapshots :one
-- Only this tenure's rows count: a record from before the owner changed is the previous tenant's.
SELECT count(*) FROM portal_snapshots s
JOIN portal_machines m ON m.id = s.machine_id
WHERE s.machine_id = sqlc.arg(machine_id)::uuid AND s.created_at >= m.tenure_started_at;

-- name: InsertPendingPortalSnapshot :execrows
-- Zero rows: a snapshot of that name is already recorded.
INSERT INTO portal_snapshots (machine_id, name, created_by, state)
VALUES (sqlc.arg(machine_id)::uuid, sqlc.arg(name), sqlc.arg(created_by)::uuid, 'pending')
ON CONFLICT (machine_id, name) DO NOTHING;

-- name: ListPortalSnapshots :many
-- The machine's portal snapshots. created_by_email is the address of the account that took one
-- only while that account is the machine's owner or one of its people; otherwise ''. settling is
-- whether the row changed state within the last minute, by the database's clock: such a row is not
-- dropped on the word of a listing another replica may have kept from before.
SELECT s.name, s.state, s.created_at, s.created_by,
       (now() - s.state_changed_at < interval '60 seconds')::boolean AS settling,
       COALESCE(CASE WHEN m.owner_id = s.created_by OR mu.user_id IS NOT NULL THEN u.email END, '')::text AS created_by_email
FROM portal_snapshots s
JOIN portal_machines m ON m.id = s.machine_id
LEFT JOIN users u ON u.id = s.created_by
LEFT JOIN portal_machine_users mu ON mu.machine_id = s.machine_id AND mu.user_id = s.created_by
WHERE s.machine_id = sqlc.arg(machine_id)::uuid
ORDER BY s.created_at DESC, s.name;

-- name: MarkPortalSnapshotPresent :exec
UPDATE portal_snapshots SET state = 'present', state_changed_at = now()
WHERE machine_id = sqlc.arg(machine_id)::uuid AND name = sqlc.arg(name) AND state = 'pending';

-- name: DeletePortalSnapshot :exec
DELETE FROM portal_snapshots WHERE machine_id = sqlc.arg(machine_id)::uuid AND name = sqlc.arg(name);
