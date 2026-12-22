-- Self-service portal accounts and invites (migrations/000177). Tokens are
-- stored as their SHA-256 only (auth.HashToken) and are never selected back.

-- name: LockPortalInviter :exec
-- Serialises one inviter's invites for the transaction, so the hourly cap that
-- follows counts every invite already committed.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(inviter)::text, 0));

-- name: CountPortalInvitesSince :one
-- The inviter's invites since the cut-off, read from the audit rows each
-- invite writes (portal_invite): the count survives restarts and replicas.
SELECT count(*) FROM audit_log
WHERE user_id = sqlc.arg(user_id)::uuid AND action = 'portal_invite' AND created_at > sqlc.arg(since)::timestamptz;

-- name: CountPortalAddressInvitesSince :one
-- The invite mails the accounts an address names were sent since the cut-off, from the
-- portal_invite rows each invite and resend writes (details.invitee_id), whoever sent them and on
-- whatever machine: the per-address cap. The address matches ignoring case for any script (a cap may over-match, unlike the account rule); no row
-- lock, the advisory lock on the address serialises the callers.
SELECT count(*) FROM audit_log a
WHERE a.action = 'portal_invite' AND a.created_at > sqlc.arg(since)::timestamptz
  AND a.details->>'invitee_id' IN (
    SELECT u.id::text FROM users u WHERE lower(u.email) = lower(sqlc.arg(email)::text));

-- name: GetPortalMachineForInvite :one
-- The machine an invite is for, locked for the transaction so the people cap
-- cannot be passed by two invites at once. display_name is the name stored at
-- handover (blank while the guest has only a default Proxmox name: the inventory pass
-- fills it, FillBlankPortalMachineNames); no row for a detached or unknown machine.
SELECT m.id, m.cluster_id, m.vmid, m.owner_id, m.display_name, m.people_limit
FROM portal_machines m
WHERE m.id = sqlc.arg(machine_id)::uuid AND m.detached_at IS NULL
FOR UPDATE OF m;

-- name: CountPortalMachineMembers :one
SELECT count(*) FROM portal_machine_users WHERE machine_id = $1;

-- name: FindInviteeAccounts :many
-- The accounts an address names, ignoring case between plain-ASCII addresses
-- (the rule of EmailTakenIgnoringCase), the exactly spelled one first. The rows
-- are locked FOR UPDATE: the cleanup job selects its candidates FOR UPDATE SKIP
-- LOCKED, so it skips an account an invite is working on. (The lock alone does
-- not stop a DELETE that already holds its own snapshot; the cleanup's second
-- statement re-checks everything after the locks are held.)
SELECT id, email, auth_source, is_active, (password_hash = '')::boolean AS pending
FROM users
WHERE email = sqlc.arg(email)::text
   OR (octet_length(sqlc.arg(email)::text) = char_length(sqlc.arg(email)::text)
       AND octet_length(email) = char_length(email)
       AND lower(email) = lower(sqlc.arg(email)::text))
ORDER BY (email = sqlc.arg(email)::text) DESC, created_at
LIMIT 2
FOR UPDATE;

-- name: SupersedePendingSetupTokens :exec
-- Spends every unused link of the account: a new link replaces them.
UPDATE account_setup_tokens SET used_at = now() WHERE user_id = $1 AND used_at IS NULL;

-- name: InsertAccountSetupToken :exec
INSERT INTO account_setup_tokens (user_id, token_hash, purpose, expires_at, created_by)
VALUES ($1, $2, 'invite', $3, $4);

-- name: SetPortalMachineOwner :execrows
-- A different owner starts a new tenure: activity and usage history begin there.
UPDATE portal_machines
SET owner_id = $2,
    tenure_started_at = CASE WHEN owner_id IS DISTINCT FROM $2 THEN now() ELSE tenure_started_at END,
    -- the previous owner's schedule does not carry over to the new one
    backup_schedule = CASE WHEN owner_id IS DISTINCT FROM $2 THEN '' ELSE backup_schedule END,
    backup_next_at = CASE WHEN owner_id IS DISTINCT FROM $2 THEN NULL ELSE backup_next_at END
WHERE id = $1 AND detached_at IS NULL;

-- name: AddPortalMachineMember :execrows
-- An existing member keeps what they hold: an invite never edits a person.
INSERT INTO portal_machine_users (machine_id, user_id, permissions, added_by)
VALUES ($1, $2, $3, $4)
ON CONFLICT (machine_id, user_id) DO NOTHING;

-- name: CheckAccountSetupToken :one
-- The address a set-password link is for, without spending it. No row when the
-- link is unknown, used or expired, or its account is not waiting for a password,
-- is deactivated or holds no place on an active machine (the setup would refuse
-- it, so the page must not show it).
SELECT u.email
FROM account_setup_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.token_hash = $1 AND t.purpose = 'invite' AND t.used_at IS NULL AND t.expires_at > now()
  AND u.password_hash = '' AND u.auth_source = 'local' AND u.is_active
  AND (EXISTS (SELECT 1 FROM portal_machines m WHERE m.owner_id = u.id AND m.detached_at IS NULL)
       OR EXISTS (SELECT 1 FROM portal_machine_users mu
                  JOIN portal_machines m ON m.id = mu.machine_id AND m.detached_at IS NULL
                  WHERE mu.user_id = u.id));

-- name: SpendAccountSetupToken :one
-- The one statement that spends a link: of two requests presenting it, one
-- gets the row and the other none. A reset link is not a set-password link.
-- The account is locked before the link, the order every change of an account
-- takes: the other way round, the two deadlock.
WITH account AS (
  SELECT u.id FROM users u JOIN account_setup_tokens t ON t.user_id = u.id
  WHERE t.token_hash = $1 FOR NO KEY UPDATE OF u
)
UPDATE account_setup_tokens s SET used_at = now() FROM account
WHERE s.token_hash = $1 AND s.user_id = account.id AND s.purpose = 'invite' AND s.used_at IS NULL AND s.expires_at > now()
RETURNING s.user_id;

-- name: SetInvitedAccountPassword :execrows
-- Compare-and-set on the empty hash: an account that already has a password
-- is never overwritten by a link, and a deactivated one gets none. Nor does one
-- that holds no place on an active machine: a link works only while its account
-- is an owner or a person somewhere, so an owner change, a removal or a detach
-- that took the last place ends it in the same commit, on whatever path, and a
-- place left on another machine keeps it working there.
UPDATE users SET password_hash = sqlc.arg(password_hash)
WHERE users.id = sqlc.arg(id) AND users.password_hash = '' AND users.auth_source = 'local' AND users.is_active
  AND (EXISTS (SELECT 1 FROM portal_machines m WHERE m.owner_id = users.id AND m.detached_at IS NULL)
       OR EXISTS (SELECT 1 FROM portal_machine_users mu
                  JOIN portal_machines m ON m.id = mu.machine_id AND m.detached_at IS NULL
                  WHERE mu.user_id = users.id));

-- A customer account, the one a password-reset link is for (migrations/000187): a local
-- account (not a directory's or an SSO's) with a password already (an invited one
-- uses its invite), active, holding no role assignment (nor the legacy admin role,
-- nor the system account), and an owner or a person on a machine that is not
-- detached. A link also carries the account's auth_epoch when it was issued, and
-- works only while that has not moved (a password change, a sign-out everywhere, a
-- deactivation or an earlier reset moves it). The three statements below each state
-- the rule in full; internal/db's TestPasswordResetQueries holds them to one matrix.

-- name: GetPasswordResetAccount :one
-- Whether an account may be sent a reset link: pending when it has no password yet,
-- customer when it meets the rule above but for the password. Locked, so two links
-- issued at once are serialised and the later one supersedes the earlier.
SELECT u.id, u.email, u.auth_epoch, (u.password_hash = '')::boolean AS pending,
  (u.auth_source = 'local' AND u.is_active AND u.role <> 'admin'
   AND u.id <> '00000000-0000-0000-0000-000000000001'
   AND NOT EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id)
   AND (EXISTS (SELECT 1 FROM portal_machines m WHERE m.owner_id = u.id AND m.detached_at IS NULL)
        OR EXISTS (SELECT 1 FROM portal_machine_users mu
                   JOIN portal_machines m ON m.id = mu.machine_id AND m.detached_at IS NULL
                   WHERE mu.user_id = u.id)))::boolean AS customer
FROM users u
WHERE u.id = $1
FOR NO KEY UPDATE OF u;

-- name: CountPasswordResetLinksSince :one
-- The reset links issued for the account in the last hour, replaced or used ones
-- included, by staff (created_by set) or by the person's own requests (none): the cap
-- on reset mails to one account, read under the account's lock. Two buckets, so a
-- flood of anonymous requests cannot use up staff's; the database's clock on both sides.
SELECT count(*) FROM account_setup_tokens
WHERE user_id = sqlc.arg(user_id)::uuid AND purpose = 'reset' AND created_at > now() - interval '1 hour'
  AND (created_by IS NOT NULL) = sqlc.arg(by_staff)::boolean;

-- name: CountPasswordResetRequests :one
-- The requests for a reset link audited under the account (password_reset_requested)
-- in the last hour and the last day: the bound on those rows, an address's own budget.
SELECT count(*) FILTER (WHERE created_at > now() - interval '1 hour') AS last_hour,
       count(*) AS last_day
FROM audit_log
WHERE user_id = sqlc.arg(user_id)::uuid AND action = 'password_reset_requested'
  AND created_at > now() - interval '1 day';

-- name: FindPasswordResetAccounts :many
-- The accounts an address names, by the rule of FindInviteeAccounts, for a request for
-- a reset link. Locked FOR NO KEY UPDATE, not FOR UPDATE: two requests for one account
-- still wait for each other, but a foreign-key check on the account (a failed
-- sign-in's audit row) does not wait on a request, so its timing says nothing.
SELECT id, email
FROM users
WHERE email = sqlc.arg(email)::text
   OR (octet_length(sqlc.arg(email)::text) = char_length(sqlc.arg(email)::text)
       AND octet_length(email) = char_length(email)
       AND lower(email) = lower(sqlc.arg(email)::text))
ORDER BY (email = sqlc.arg(email)::text) DESC, created_at
LIMIT 2
FOR NO KEY UPDATE;

-- name: SupersedePasswordResetTokens :exec
-- Spends every unused reset link of the account: a new one replaces them.
UPDATE account_setup_tokens SET used_at = now()
WHERE user_id = $1 AND purpose = 'reset' AND used_at IS NULL;

-- name: InsertPasswordResetToken :exec
INSERT INTO account_setup_tokens (user_id, token_hash, purpose, expires_at, created_by, auth_epoch)
VALUES ($1, $2, 'reset', $3, $4, $5);

-- name: CheckPasswordResetToken :one
-- The address a reset link is for, without spending it. No row when the link is
-- unknown, used, expired or an invite's, or its account is not a customer account or
-- its epoch moved (the reset would refuse it, so the page must not show it).
SELECT u.email
FROM account_setup_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.token_hash = $1 AND t.purpose = 'reset' AND t.used_at IS NULL AND t.expires_at > now()
  AND u.auth_epoch = t.auth_epoch AND u.password_hash <> '' AND u.auth_source = 'local' AND u.is_active AND u.role <> 'admin'
  AND u.id <> '00000000-0000-0000-0000-000000000001'
  AND NOT EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id)
  AND (EXISTS (SELECT 1 FROM portal_machines m WHERE m.owner_id = u.id AND m.detached_at IS NULL)
       OR EXISTS (SELECT 1 FROM portal_machine_users mu
                  JOIN portal_machines m ON m.id = mu.machine_id AND m.detached_at IS NULL
                  WHERE mu.user_id = u.id));

-- name: SpendPasswordResetToken :one
-- The one statement that spends a reset link: of two requests presenting it, one
-- gets the row and the other none.
WITH account AS (
  SELECT u.id FROM users u JOIN account_setup_tokens t ON t.user_id = u.id
  WHERE t.token_hash = $1 FOR NO KEY UPDATE OF u
)
UPDATE account_setup_tokens s SET used_at = now() FROM account
WHERE s.token_hash = $1 AND s.user_id = account.id AND s.purpose = 'reset' AND s.used_at IS NULL AND s.expires_at > now()
RETURNING s.user_id, s.auth_epoch;

-- name: SetPasswordFromResetLink :execrows
-- The password a reset link sets, on a customer account whose epoch is the link's
-- only: a role given, a deactivation, the last place lost or a credential change
-- committed since the link was sent refuses it here. (A role or a place change that
-- commits while this statement runs is not waited for: that is a reset a moment
-- before it.)
UPDATE users SET password_hash = sqlc.arg(password_hash)
WHERE users.id = sqlc.arg(id) AND users.auth_epoch = sqlc.arg(auth_epoch) AND users.password_hash <> '' AND users.auth_source = 'local'
  AND users.is_active AND users.role <> 'admin'
  AND users.id <> '00000000-0000-0000-0000-000000000001'
  AND NOT EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = users.id)
  AND (EXISTS (SELECT 1 FROM portal_machines m WHERE m.owner_id = users.id AND m.detached_at IS NULL)
       OR EXISTS (SELECT 1 FROM portal_machine_users mu
                  JOIN portal_machines m ON m.id = mu.machine_id AND m.detached_at IS NULL
                  WHERE mu.user_id = users.id));

-- name: ListStalePendingAccountCandidates :many
-- Step one of the cleanup: local accounts an invite once created (they have had a
-- link) that never got a password, hold no role, have no live link and no part in
-- an active machine, locked so a concurrent invite is skipped, not raced. The
-- caller deletes in a second statement of the same transaction.
SELECT u.id FROM users u
WHERE u.password_hash = '' AND u.auth_source = 'local' AND u.role <> 'admin'
  AND u.id <> '00000000-0000-0000-0000-000000000001'
  AND EXISTS (SELECT 1 FROM account_setup_tokens t WHERE t.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM account_setup_tokens t
                  WHERE t.user_id = u.id AND t.used_at IS NULL AND t.expires_at > now())
  AND NOT EXISTS (SELECT 1 FROM portal_machines m WHERE m.owner_id = u.id AND m.detached_at IS NULL)
  AND NOT EXISTS (SELECT 1 FROM portal_machine_users mu
                  JOIN portal_machines m ON m.id = mu.machine_id AND m.detached_at IS NULL
                  WHERE mu.user_id = u.id)
FOR UPDATE OF u SKIP LOCKED;

-- name: DeleteStalePendingAccounts :many
-- Step two: the candidates' rows are locked by this transaction, and this new
-- statement takes a new snapshot, so a link or a membership an invite committed
-- since step one is seen and the account is kept. Every condition is checked again.
DELETE FROM users u
WHERE u.id = ANY(sqlc.arg(ids)::uuid[])
  AND u.password_hash = '' AND u.auth_source = 'local' AND u.role <> 'admin'
  AND u.id <> '00000000-0000-0000-0000-000000000001'
  AND EXISTS (SELECT 1 FROM account_setup_tokens t WHERE t.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM account_setup_tokens t
                  WHERE t.user_id = u.id AND t.used_at IS NULL AND t.expires_at > now())
  AND NOT EXISTS (SELECT 1 FROM portal_machines m WHERE m.owner_id = u.id AND m.detached_at IS NULL)
  AND NOT EXISTS (SELECT 1 FROM portal_machine_users mu
                  JOIN portal_machines m ON m.id = mu.machine_id AND m.detached_at IS NULL
                  WHERE mu.user_id = u.id)
RETURNING u.id;

-- name: CountUserRoleAssignments :one
-- The role assignments an account holds at any scope, for the portal-account
-- acknowledgement. Only real user_roles rows count: the legacy users.role column
-- grants nothing by itself.
SELECT count(*) FROM user_roles WHERE user_id = $1;

-- name: AdoptPendingLocalAccount :one
-- The one account an address names (the rule of EmailTakenIgnoringCase), when it is
-- an invite's local account still waiting for its password, becomes the directory or
-- SSO account (auth_source) of the first sign-in with that address. Every condition
-- is checked on the row it changes: a password set meanwhile, a deactivation, the
-- legacy admin role, a role an administrator gave it, the system account or a second
-- account with the address leave everything as it is (no row). An SSO sign-in binds
-- its identity (oidc_issuer, oidc_subject) in this same statement, so the account is
-- never an unbound SSO account that a sign-in of the address could link
-- (users_oidc_identity_key refuses an identity another account holds); a directory
-- sign-in passes none and links its entry afterwards.
UPDATE users SET auth_source = sqlc.arg(auth_source)::text,
  oidc_issuer = CASE WHEN sqlc.arg(oidc_issuer)::text <> '' THEN sqlc.arg(oidc_issuer)::text ELSE oidc_issuer END,
  oidc_subject = CASE WHEN sqlc.arg(oidc_subject)::text <> '' THEN sqlc.arg(oidc_subject)::text ELSE oidc_subject END
WHERE (email = sqlc.arg(email)::text
       OR (octet_length(sqlc.arg(email)::text) = char_length(sqlc.arg(email)::text)
           AND octet_length(email) = char_length(email)
           AND lower(email) = lower(sqlc.arg(email)::text)))
  AND auth_source = 'local' AND password_hash = '' AND is_active AND role <> 'admin'
  AND id <> '00000000-0000-0000-0000-000000000001'
  AND (sqlc.arg(auth_source)::text <> 'oidc' OR (sqlc.arg(oidc_issuer)::text <> '' AND sqlc.arg(oidc_subject)::text <> ''))
  AND NOT EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = users.id)
  AND (SELECT count(*) FROM users y
       WHERE y.email = sqlc.arg(email)::text
          OR (octet_length(sqlc.arg(email)::text) = char_length(sqlc.arg(email)::text)
              AND octet_length(y.email) = char_length(y.email)
              AND lower(y.email) = lower(sqlc.arg(email)::text))) = 1
RETURNING *;
