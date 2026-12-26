-- name: CreateUser :one
INSERT INTO users (email, password_hash, display_name, is_active, totp_secret, role)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: CreateServiceUser :one
-- An account for a program, which signs in with API keys only (migrations/000193): its name
-- is stored as the email, without an @, and it has no password.
INSERT INTO users (email, password_hash, display_name, is_active, role, auth_source)
VALUES (sqlc.arg(name)::text, '', sqlc.arg(display_name)::text, true, 'user', 'service')
RETURNING *;

-- name: GetUserByEmail :one
-- The account an address names, ignoring case: the account spelled exactly so, else
-- the one account whose address differs from it only by case. Two accounts that differ
-- only by case are both kept, unmerged, and each answers to its own exact spelling; a
-- spelling that matches both only by case names neither. idx_users_email_lower serves
-- the case-insensitive half.
--
-- Case is ignored only between plain-ASCII addresses (octet_length = char_length in
-- UTF-8), where lower() and the sign-in lockout's Unicode case folding agree: lower()
-- turns U+0130 into "i" where the fold does not, and a spelling the two fold apart
-- would be counted under a budget of its own. Any other address matches exactly.
SELECT * FROM users
WHERE users.email = sqlc.arg(email)::text
   OR (octet_length(sqlc.arg(email)::text) = char_length(sqlc.arg(email)::text)
       AND octet_length(users.email) = char_length(users.email)
       AND lower(users.email) = lower(sqlc.arg(email)::text)
       AND (SELECT count(*) FROM users y WHERE octet_length(y.email) = char_length(y.email)
              AND lower(y.email) = lower(sqlc.arg(email)::text)) = 1);

-- name: EmailTakenIgnoringCase :one
-- Whether an account already has this address in any case: a new account whose
-- address differs from an existing one only by case is refused as a duplicate. There
-- is no unique index to say so (existing installs may hold such pairs).
-- Ignoring case between plain-ASCII addresses only, as GetUserByEmail.
SELECT EXISTS (SELECT 1 FROM users WHERE email = sqlc.arg(email)::text
    OR (octet_length(sqlc.arg(email)::text) = char_length(sqlc.arg(email)::text)
        AND octet_length(email) = char_length(email)
        AND lower(email) = lower(sqlc.arg(email)::text)));

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: ListUsers :many
SELECT * FROM users ORDER BY created_at DESC;

-- name: UpdateUser :one
UPDATE users
SET email = $2,
    password_hash = $3,
    display_name = $4,
    is_active = $5,
    totp_secret = $6
WHERE id = $1
RETURNING *;

-- name: UpdatePassword :execrows
-- A compare-and-swap on the password hash the caller verified, not a plain
-- overwrite: it sets the new hash only on a row whose current hash is
-- expected_hash, and says how many rows it changed. Two requests that proved the
-- same old password cannot both succeed (the later one matches nothing once the
-- earlier has committed: under READ COMMITTED it waits for the row lock, then
-- re-evaluates the WHERE against the new row), and an account deleted since the
-- check matches nothing either, and so does an account deactivated since the
-- check: a password set on it would outlive the deactivation. The caller treats
-- 0 rows as "nothing was changed" and rolls back.
UPDATE users
SET password_hash = sqlc.arg(password_hash)
WHERE id = sqlc.arg(id)
  AND password_hash = sqlc.arg(expected_hash)
  AND is_active;

-- name: GetPasswordHashForSettle :one
-- Reads the stored password hash the way a caller must when it wants to know
-- whether a transaction that may still be running has changed it: a LOCKING
-- read. A plain SELECT sees the newest COMMITTED version, and a transaction whose
-- COMMIT the server has received but not finished — the commit record not yet
-- flushed, or the wait for a synchronous replica not over — has not committed
-- yet, so a plain read in that window finds the old hash and calls a change that
-- is about to land one that did not. FOR SHARE conflicts with the row lock an
-- UPDATE takes, so it waits for that transaction to end and, under READ
-- COMMITTED, then returns the newest committed version: the new hash if the
-- transaction committed, the old one if it rolled back. The caller bounds the
-- wait with its context; a wait that outlasts it is an answer of "could not
-- tell". Used by ChangePassword, and only to settle a COMMIT whose answer was
-- lost.
SELECT password_hash FROM users WHERE id = sqlc.arg(id) FOR SHARE;

-- name: ResetLocalPassword :execrows
-- The password `nexara reset-password` sets (internal/passwordreset), and with
-- activate the account's reactivation. Conditional like UpdatePassword: it changes
-- only a local account still as the command read it before asking for the new
-- password (expected_hash, was_active), and an inactive one only with activate.
-- 0 rows: the account changed in between (the owner's own change, another reset, a
-- deactivation, a directory or SSO sign-in adopting a pending account), and the
-- command changes nothing. Never the system actor (000013), which is local and
-- inactive with an empty hash: activate would make it an admin that signs in. It
-- ends no session: the caller runs auth.RevokeAllUserSessionsIn after it, in the
-- same transaction.
UPDATE users
SET password_hash = sqlc.arg(password_hash),
    is_active     = is_active OR sqlc.arg(activate)::boolean
WHERE id = sqlc.arg(id)
  AND id <> '00000000-0000-0000-0000-000000000001'
  AND auth_source = 'local'
  AND password_hash = sqlc.arg(expected_hash)
  AND is_active = sqlc.arg(was_active)::boolean
  AND (is_active OR sqlc.arg(activate)::boolean);

-- name: BumpUserAuthEpoch :execrows
-- Moves the user's auth_epoch to its next value and says how many rows it changed
-- (0: there is no such user). It is the FIRST statement of every revoke-all —
-- before the listing of the live sessions and the revoke of them — and a statement
-- of its own, never part of another: the order and the separation are what let a
-- session created by a sign-in whose credential check is older than this revoke-all
-- be refused or revoked, and never survive. The reasoning, for both orders in which
-- an insert and a revoke-all can meet, is on CreateSessionAtEpoch in sessions.sql.
-- auth.RevokeAllUserSessionsIn is the only caller, and every revoke-all goes
-- through it: ChangePassword (inside its transaction), sign-out of all devices, and
-- the deactivation of an account.
--
-- The UPDATE takes the users row's FOR NO KEY UPDATE lock, which waits for any
-- sign-in's FOR SHARE and is waited for by the next one; inside a caller's
-- transaction the lock is held until that transaction ends, so the sign-ins that
-- raced it decide after the whole revoke-all, not between its statements.
UPDATE users SET auth_epoch = auth_epoch + 1 WHERE id = sqlc.arg(id);

-- name: CountUsers :one
-- Counts every account in users, deactivated ones and service users included.
-- Excludes only the well-known system actor seeded by 000013_system_user —
-- that row exists for audit/task attribution and is not a real account, so
-- it must not satisfy the "fresh install" check (otherwise /auth/setup-status
-- always returns needs_setup=false and /register can never bootstrap the
-- first admin). Used by the /auth/register bootstrap gate and
-- /auth/setup-status. Filtering by is_active here would let an admin
-- deactivate every user and inadvertently re-open the anonymous-admin path
-- on the next /auth/register call, so we filter by ID exclusion instead.
SELECT count(*) FROM users WHERE id != '00000000-0000-0000-0000-000000000001';

-- name: UpdateUserDisplayName :one
UPDATE users SET display_name = $2, updated_at = now() WHERE id = $1 RETURNING *;

-- name: LockUserForDelete :one
-- The account a delete is about to remove, locked until the delete commits. An invite or a
-- handover locks the account before it adds it (FindInviteeAccounts), so none can give it a
-- place on a machine between the delete's removal of its places and the delete itself.
SELECT id FROM users WHERE id = $1 FOR UPDATE;

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = $1;

-- name: LockAccountCreation :exec
-- The lock Register holds around its "is this address taken" check and its insert, so a
-- change of address and a new account cannot both pass it.
SELECT pg_advisory_xact_lock(sqlc.arg(key)::bigint);

-- name: SetLocalUserEmail :execrows
-- A local account's new address, unless another account of any source has it in any case
-- (lower() alone, so it over-matches rather than under-matches GetUserByEmail). 0 rows:
-- taken, or not a local account. users.email's unique constraint backs the exact spelling.
UPDATE users SET email = sqlc.arg(email)::text,
  -- an invite and a registration without a name use the address as the name
  display_name = CASE WHEN display_name = email THEN sqlc.arg(email)::text ELSE display_name END
WHERE users.id = sqlc.arg(id) AND users.auth_source = 'local'
  AND users.id <> '00000000-0000-0000-0000-000000000001'
  AND NOT EXISTS (SELECT 1 FROM users y WHERE y.id <> users.id AND lower(y.email) = lower(sqlc.arg(email)::text));

-- name: ListPortalPlacesOf :many
-- The clusters and guest types of the active portal machines an account owns or is a person
-- on: what a change of its address hands to whoever reads the new one.
SELECT DISTINCT m.cluster_id, m.guest_type FROM portal_machines m
WHERE m.detached_at IS NULL
  AND (m.owner_id = sqlc.arg(user_id)::uuid
       OR EXISTS (SELECT 1 FROM portal_machine_users mu WHERE mu.machine_id = m.id AND mu.user_id = sqlc.arg(user_id)::uuid))
ORDER BY m.cluster_id, m.guest_type;

-- name: ListUserNames :many
-- What accounts are or were called: a deleted one is named as it was (000194).
SELECT id, email, display_name FROM users WHERE id = ANY(sqlc.arg(ids)::uuid[])
UNION ALL
SELECT id, email, display_name FROM removed_users WHERE id = ANY(sqlc.arg(ids)::uuid[]);
