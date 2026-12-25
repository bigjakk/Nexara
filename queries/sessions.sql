-- name: CreateSessionAtEpoch :one
-- Creates a session for a user whose credential check read auth_epoch = epoch,
-- and only while that is still true. 0 rows (pgx.ErrNoRows) means REFUSED: the
-- user's sessions were ended since the check (a sign-out of all devices, a
-- password change, a deactivation), or the account is no longer active, or is gone
-- — so the caller must issue nothing: no token, no cookie, no login audit row.
-- auth.SessionManager.CreateSession turns that into ErrSessionRefused and is the
-- only caller. It is also the ONLY statement that inserts a session — there is no
-- unconditional one for a caller to pick by accident
-- (TestGuard_EverySessionInsertIsConditional).
--
-- It is conditional because the credential check — a password comparison, an LDAP
-- bind, an identity provider's answer, a TOTP code typed minutes after the password
-- — is a separate step from this insert, and nothing else ties the two together.
-- Unconditional, a login that verified the OLD password just before a password
-- change committed still inserted its session after the change had revoked every
-- other one, and that session then refreshed normally: the credential the user had
-- just replaced kept yielding a long-lived session.
--
-- The conditions, all on the user's row, which is read and locked here:
--   auth_epoch  the generation the credential check read. Every revoke-all bumps it
--               (auth.RevokeAllUserSessionsIn), so one that committed since the
--               check leaves a different value and nothing matches. The epoch is
--               the one the CHECK saw, never one read afterwards: a caller that
--               re-read the user after the revoke-all and passed that row's epoch
--               would make this condition vacuous.
--   is_active   an account deactivated since the check cannot sign in. A
--               deactivation through the API bumps the epoch as well; this also
--               covers a path that deactivates without revoking (an LDAP sync).
--   auth_source a service user (migrations/000193) never signs in, whatever sign-in
--               path were to take one for a person.
--   FOR SHARE   the lock that orders this insert against a revoke-all. The insert
--               alone takes only FOR KEY SHARE on the users row, through the
--               foreign key, and that does not conflict with the UPDATE that bumps
--               the epoch (FOR NO KEY UPDATE) — without this lock the two would
--               never wait for each other and could interleave freely. FOR SHARE
--               does conflict with it, and with another sign-in's FOR SHARE not at
--               all, so concurrent logins of one user do not queue.
--
-- What each way of meeting a revoke-all comes to. Postgres runs this at READ
-- COMMITTED, the default, which nothing here changes. A revoke-all is three
-- statements, in this order — bump the epoch, list the live sessions, revoke them
-- (auth.RevokeAllUserSessionsIn) — each with a snapshot of its own:
--   * The bump committed before this statement read the user, or commits while this
--     one waits for the row lock: the WHERE sees the new epoch — directly, or, after
--     the wait, because READ COMMITTED re-evaluates it against the newest version of
--     the row it was waiting for. 0 rows, refused, nothing inserted. If the revoke-all
--     rolls back instead, the wait ends on the unchanged row and the insert goes ahead:
--     nothing was revoked, so nothing was refused.
--   * This statement locks the row first: the bump waits for this transaction to end,
--     which for one autocommit statement is its commit, and only then runs. The list
--     and the revoke start after that, with snapshots that include this session, and
--     revoke it. The session was created, and ends revoked, exactly as if it had
--     existed before the sign-out-everywhere.
-- Why the bump is a statement of its own and runs first. A revoke-all written as ONE
-- statement — a data-modifying CTE that bumps the epoch and revokes the sessions —
-- takes ONE snapshot when it starts: a session this statement inserts and commits
-- while the CTE waits for the row lock is invisible to the CTE's UPDATE of sessions,
-- and survives (the parts of such a CTE also run with no order between them). And
-- "revoke, then bump" leaves a session inserted between the two live, because the
-- epoch it was conditional on has not moved yet. Bump, list, revoke: a session
-- created against the old epoch either committed before the bump could run, so the
-- later statements see it, or is refused.
-- internal/db/session_epoch_db_test.go drives both orders against Postgres.
--
-- The parameters are cast because an INSERT ... SELECT gives sqlc nothing to infer
-- them from; the casts are the types of the columns they are written to.
INSERT INTO sessions (user_id, token_hash, user_agent, ip_address, expires_at, device_name, device_type, device_id, user_role)
SELECT u.id,
       sqlc.arg(token_hash)::text,
       sqlc.arg(user_agent)::text,
       sqlc.arg(ip_address)::text,
       sqlc.arg(expires_at)::timestamptz,
       sqlc.narg(device_name)::text,
       sqlc.narg(device_type)::text,
       sqlc.narg(device_id)::text,
       sqlc.arg(user_role)::text
FROM users u
WHERE u.id = sqlc.arg(user_id)
  AND u.auth_epoch = sqlc.arg(epoch)
  AND u.is_active
  AND u.auth_source <> 'service'
FOR SHARE OF u
RETURNING *;

-- name: GetSessionByID :one
SELECT * FROM sessions WHERE id = $1;

-- name: GetSessionByTokenHash :one
-- The token-issuing lookup: refresh, and the session list's is_current. It
-- matches the session's CURRENT hash only. A token that has been rotated away is
-- in previous_token_hash and must never authenticate a refresh, so nothing here
-- may be loosened to read that column.
SELECT * FROM sessions WHERE token_hash = $1 AND is_revoked = false;

-- name: GetSessionByPreviousTokenHash :one
-- NEVER AUTHENTICATES. Finds the live session whose refresh token was rotated
-- away from the given hash within the last window_seconds. It serves three
-- callers and all of them only DECIDE something: Logout, so that a sign-out sent
-- with a cookie one rotation behind (it left the browser before a refresh's
-- Set-Cookie landed) still reaches the session it was meant for; LogoutAll,
-- through the same lookup (SessionManager.FindSessionForLogout), only to decide
-- whether the caller's refresh cookie is cleared — it is when the cookie names a
-- live session of the caller, one rotation behind included, and left alone when it
-- names someone else's; the sessions LogoutAll ends are the caller's whole set,
-- never the one this finds; and Refresh, to tell a refusal that lost a race to a
-- concurrent refresh from any other. None may use it to decide which session is
-- "current" or to issue anything: GetSessionByTokenHash is the only lookup that
-- may do either.
--
-- "Live" and the window are part of the predicate, here, so that no caller can
-- forget either: a revoked session or an expired one matches nothing, so a caller
-- gets a live session or no row, and a rotated-away token cannot be matched for
-- longer than the window the caller names. A NULL rotated_at compares as unknown
-- and never matches; the same goes for a window of zero or less, so both fail
-- closed.
--
-- The window is measured from rotated_at, which RotateSessionToken stamps with the
-- database clock as the UPDATE runs, to now() here, which for this single
-- autocommit statement is the moment it started. Both are the database's clock,
-- so the application's cannot skew the comparison.
SELECT * FROM sessions
WHERE previous_token_hash = sqlc.arg(token_hash)::text
  AND is_revoked = false
  AND expires_at > now()
  AND rotated_at > now() - make_interval(secs => sqlc.arg(window_seconds)::float);

-- name: RevokeSession :exec
UPDATE sessions SET is_revoked = true WHERE id = $1;

-- name: RevokeAllUserSessions :exec
-- Ends every live session of a user: the third statement of
-- auth.RevokeAllUserSessionsIn, after the epoch bump and the listing, and the
-- only caller of this query (TestGuard_EveryRevokeAllGoesThroughTheBump).
--
-- It writes only the sessions that are still live. Without is_revoked = false it
-- rewrote every session row the user had ever had — the revoked ones included, each
-- time — and two revoke-alls that overlapped (two sign-outs of all devices, which
-- run as separate statements on the pool) could meet each other's rows in different
-- orders, wait on each other's row locks and deadlock (SQLSTATE 40P01), the loser
-- failing its sign-out for nothing. Skipping the rows that are already revoked
-- leaves nothing for the second statement to wait on beyond the first: it re-checks
-- the predicate against the row the first one wrote (READ COMMITTED) and moves on.
-- internal/db/session_epoch_db_test.go drives overlapping revoke-alls against it.
UPDATE sessions SET is_revoked = true WHERE user_id = $1 AND is_revoked = false;

-- name: RotateSessionToken :execrows
-- Rotates a session's refresh token, and reports how many rows it changed. It is
-- the only statement that rotates one, and 0 rows means REFUSED: the session is
-- no longer what the refresh validated, so no token may be issued for it.
-- auth.RotateRefreshToken turns that into an error and is its only caller.
--
-- It is conditional because the validation before it (GetSessionByTokenHash) is
-- a separate statement. Unconditional, a refresh that validated a moment before
-- a sign-out revoked the session still wrote a new hash and went on to mint a
-- 15-minute access token and a refresh cookie for a session that had just been
-- ended; and two refreshes presenting the same cookie both succeeded, each
-- handing back a different new one, of which the browser kept whichever landed
-- last. The conditions:
--   id             the session being rotated
--   old_token_hash the hash this refresh presented. Only the session's CURRENT
--                  hash rotates; one already rotated away by a concurrent
--                  refresh matches nothing, so exactly one of two racing
--                  refreshes wins.
--   is_revoked     a revoke (Logout, LogoutAll, DELETE /auth/sessions/:id, a
--                  password change, an admin deactivation) beats a refresh that
--                  has not yet rotated.
--   expires_at     the session may have expired since it was validated.
--
-- What each way of meeting a revoke or a second refresh comes to. Postgres runs
-- this at READ COMMITTED, the default, which nothing here changes:
--   * The other change is already committed when this statement reads the row, or
--     commits before the row is locked, including while this statement waits on
--     it: the WHERE re-check against the newest row version catches it. 0 rows,
--     refused. This is also what makes exactly one of two refreshes win: the
--     second waits for the first and finds its old hash gone.
--   * This statement locks the row first: a revoke arriving meanwhile waits for
--     this transaction to commit and then sets is_revoked on top of the rotated
--     row. The refresh won, and the session still ends revoked.
-- internal/db/session_rotation_db_test.go drives these against Postgres.
--
-- previous_token_hash = token_hash reads the OLD row: every expression in an
-- UPDATE's SET list sees the row as it was before the statement, which is why
-- the two columns swap rather than both ending up as the new hash.
--
-- rotated_at is what bounds GetSessionByPreviousTokenHash's window, so it is
-- stamped with clock_timestamp(), the database clock as this UPDATE runs, and not
-- with now(), which is the start of the TRANSACTION. Refresh runs this a few
-- statements after it begins, and a transaction that had waited for a connection
-- or a lock would otherwise date the rotation by that wait and eat into windows
-- that are only seconds long. It is still a few milliseconds before the commit,
-- which is as close as a stamp written inside the transaction can be.
--
-- user_role is written on every rotation, and that is load-bearing: it is how a
-- session issued before 000055 recorded the role (until then its role is empty),
-- and Refresh's role-rotation guard accepts an empty role only until this fills
-- it in.
UPDATE sessions
SET previous_token_hash = token_hash,
    rotated_at          = clock_timestamp(),
    token_hash          = sqlc.arg(new_token_hash),
    user_role           = sqlc.arg(user_role),
    last_used_at        = now()
WHERE id = sqlc.arg(id)
  AND token_hash = sqlc.arg(old_token_hash)
  AND is_revoked = false
  AND expires_at > now();

-- name: DeleteExpiredSessions :execrows
-- The scheduler's hourly session retention. Every reader of a session row treats
-- an expired one as absent: the lookups for a refresh, a sign-out and the
-- console's liveness filter on expires_at, and the rest refuse one that has
-- passed it.
DELETE FROM sessions WHERE expires_at < now();

-- name: ListUserSessions :many
SELECT * FROM sessions WHERE user_id = $1 AND is_revoked = false AND expires_at > now()
ORDER BY created_at DESC;

-- name: IsConsoleCredentialLive :one
-- Whether a sign-in is still live: its user is active, and the credential — a
-- session (sessions.id) or an API key (api_keys.id), whichever is named — is
-- still the user's, not revoked and not expired. It decides whether a console may
-- stay open (the credential its console token names), and whether a request may
-- mint something that outlives it: handlers.LiveCredential asks it for the
-- session an access token belongs to, on the console and hub token mints and on
-- the InteractiveOnly routes that are held to a live session.
-- Every way a sign-in ends lands here: a sign-out or a revoke from the session
-- list (is_revoked), every revoke-all (RevokeAllUserSessionsIn), a
-- deactivation, by an admin or LDAP sync (is_active), an expiry, a deleted user
-- (the rows cascade away). A NULL id matches nothing; the caller refuses a
-- credential naming both or neither (internal/ws/console_credential.go).
SELECT EXISTS (
  SELECT 1 FROM users u
  WHERE u.id = sqlc.arg(user_id)
    AND u.is_active
    AND (
      EXISTS (
        SELECT 1 FROM sessions s
        WHERE s.id = sqlc.narg(session_id)::uuid
          AND s.user_id = u.id
          AND NOT s.is_revoked
          AND s.expires_at > now()
      )
      OR EXISTS (
        SELECT 1 FROM api_keys k
        WHERE k.id = sqlc.narg(api_key_id)::uuid
          AND k.user_id = u.id
          AND NOT k.is_revoked
          AND (k.expires_at IS NULL OR k.expires_at > now())
      )
    )
) AS live;

-- name: IsSessionOfUser :one
-- Whether a session id names one of the user's sessions, live or ended. The owner's
-- remedies (Endpoint.AdmitsEndedSession: sign out everywhere, end one session, change
-- the password) admit a session that has ended, so they ask this rather than
-- IsConsoleCredentialLive: an access token naming a session its user never had was
-- not issued by a sign-in here. A revoked session keeps its row until it expires
-- (RevokeSession only flags it), and the hourly retention (DeleteExpiredSessions)
-- deletes only expired ones, so a session cut off by whoever stole it still answers.
SELECT EXISTS (
  SELECT 1 FROM sessions
  WHERE id = sqlc.arg(session_id)
    AND user_id = sqlc.arg(user_id)
);
