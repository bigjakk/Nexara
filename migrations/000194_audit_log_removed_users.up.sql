-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Keeps the name of a deleted account on what it did, and the tasks it started.
--
-- 000051 kept an account's audit entries when the account is deleted, but as ON DELETE
-- SET NULL: an entry then says what was done and not who did it. Its header says the
-- entry's details still name the account; those of most actions do not.
-- task_history.user_id was ON DELETE CASCADE, so deleting an account deleted the record of
-- every task it had started, the running ones included.
--
-- As 000122 did for clusters: the keys are dropped, a row keeps the user_id it was
-- written with, and a BEFORE DELETE trigger on users records the account's address and name
-- in removed_users, whichever way it is deleted. The readers that name an entry's account
-- fall back to it. Deleting an account no longer rewrites or deletes any of these rows.
-- task_history_archive and guest_backups copy user_id from task_history, so theirs go too: a
-- task that outlives its account would otherwise fail the sweep that archives it.
--
-- An invited account that never set a password never signed in: it is not recorded, and its
-- address goes with it when the hourly cleanup deletes it, as before.
--
-- What the keys also refused, a user_id that never existed, is accepted now, as for clusters.
--
-- Upgrade: the accounts deleted so far are read back from their user_deleted entries (the
-- address; their display name is gone), and named again on the sign-ins, refusals and other
-- entries only the account itself writes, whose resource is that account. An entry of theirs
-- about anything else, a VM they started, no longer says who made it and stays as it is. Tasks
-- deleted with an account are gone and cannot be recovered.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 194 dirty: `docker compose run --rm nexara migrate force 193`, then start
-- Nexara again and it runs once more.
--
-- Down: drops the trigger and removed_users, deletes the tasks of deleted accounts as the
-- cascade would have, detaches the other rows (user_id becomes NULL: kept, unnamed), and
-- puts the four keys back, NOT VALID.

CREATE TABLE IF NOT EXISTS removed_users (
    id           UUID PRIMARY KEY,
    email        TEXT NOT NULL,
    display_name TEXT NOT NULL,
    removed_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE OR REPLACE FUNCTION record_removed_user() RETURNS trigger AS $$
BEGIN
    INSERT INTO removed_users (id, email, display_name)
    VALUES (OLD.id, OLD.email, OLD.display_name) ON CONFLICT DO NOTHING;
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_users_record_removed ON users;
CREATE TRIGGER trg_users_record_removed
    BEFORE DELETE ON users
    FOR EACH ROW WHEN (OLD.auth_source <> 'local' OR OLD.password_hash <> '')
    EXECUTE FUNCTION record_removed_user();

ALTER TABLE audit_log DROP CONSTRAINT IF EXISTS audit_log_user_id_fkey;
ALTER TABLE task_history DROP CONSTRAINT IF EXISTS task_history_user_id_fkey;
ALTER TABLE task_history_archive DROP CONSTRAINT IF EXISTS task_history_archive_user_id_fkey;
ALTER TABLE guest_backups DROP CONSTRAINT IF EXISTS guest_backups_user_id_fkey;

INSERT INTO removed_users (id, email, display_name, removed_at)
SELECT DISTINCT ON (a.resource_id) a.resource_id::uuid, a.details->>'email', '', a.created_at
FROM audit_log a
WHERE a.resource_type = 'user' AND a.action = 'user_deleted'
  AND a.resource_id ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
  AND COALESCE(a.details->>'email', '') <> ''
  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id::text = a.resource_id)
ORDER BY a.resource_id, a.created_at DESC
ON CONFLICT DO NOTHING;

UPDATE audit_log a
SET user_id = r.id
FROM removed_users r
WHERE a.user_id IS NULL AND a.resource_type = 'auth' AND a.resource_id = r.id::text
  AND a.action IN ('login', 'ldap_login', 'oidc_login', 'oidc_callback', 'login_failed', 'login_locked',
                   'logout', 'logout_all', 'session_replaced', 'request_refused', 'console_token_mint',
                   'console_open_refused', 'profile_updated', 'password_setup', 'password_changed',
                   'password_change_locked', 'password_reset', 'totp_enabled', 'totp_disabled',
                   'totp_recovery_codes_regenerated', 'totp_step_up_confirmed');
