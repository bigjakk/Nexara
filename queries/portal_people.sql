-- Self-service portal: the people of a machine, as its own people see them.

-- name: GetPortalMachineOwner :one
-- The owner of an active machine (the owner is not in portal_machine_users).
SELECT u.id, u.email
FROM portal_machines m
JOIN users u ON u.id = m.owner_id
WHERE m.id = $1 AND m.detached_at IS NULL;

-- name: ListPortalPeople :many
-- The members of a machine by address. first_opened_at says whether they have opened it yet.
SELECT mu.user_id, u.email, mu.permissions, mu.first_opened_at
FROM portal_machine_users mu
JOIN users u ON u.id = mu.user_id
WHERE mu.machine_id = $1
ORDER BY lower(u.email), mu.user_id;

-- name: GetPortalPerson :one
SELECT mu.user_id, u.email, mu.permissions, mu.first_opened_at
FROM portal_machine_users mu
JOIN users u ON u.id = mu.user_id
WHERE mu.machine_id = $1 AND mu.user_id = $2;

-- name: UpdatePortalMemberPermissions :execrows
UPDATE portal_machine_users SET permissions = sqlc.arg(permissions)::text[]
WHERE machine_id = sqlc.arg(machine_id) AND user_id = sqlc.arg(user_id);

-- name: CountPortalMachineInvitesSince :one
-- The invites the machine's people made on it since the cut-off, from the portal_invite rows each
-- invite writes (via portal; staff's are not counted, so an onboarding leaves the people theirs):
-- the per-machine caps, so one slot cycled through dummy members is bounded too.
SELECT count(*) FROM audit_log
WHERE action = 'portal_invite' AND resource_type = 'portal_machine'
  AND resource_id = sqlc.arg(machine_id)::text AND created_at > sqlc.arg(since)::timestamptz
  AND details->>'via' = 'portal';

-- name: PortalAddressIsOnMachine :one
-- Whether an address names the owner or a member (ignoring case between plain-ASCII addresses,
-- the rule of FindInviteeAccounts). Takes no row lock: it runs before the invite's own locks, so
-- the lock order stays the invite's (inviter, then the account rows).
SELECT EXISTS (
  SELECT 1 FROM users u
  WHERE (u.email = sqlc.arg(email)::text
         OR (octet_length(sqlc.arg(email)::text) = char_length(sqlc.arg(email)::text)
             AND octet_length(u.email) = char_length(u.email)
             AND lower(u.email) = lower(sqlc.arg(email)::text)))
    AND (u.id = (SELECT m.owner_id FROM portal_machines m WHERE m.id = sqlc.arg(machine_id)::uuid)
         OR EXISTS (SELECT 1 FROM portal_machine_users mu WHERE mu.machine_id = sqlc.arg(machine_id)::uuid AND mu.user_id = u.id))
)::boolean;
