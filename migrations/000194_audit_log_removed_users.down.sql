-- Drops the trigger and removed_users and puts the four foreign keys back, NOT VALID. A
-- key cannot hold over a row whose account is deleted, so first the tasks of deleted accounts are
-- deleted, as the cascade would have done (task_history.user_id is NOT NULL), and the other
-- rows are detached: user_id becomes NULL, which keeps the row, unnamed, as the release before
-- this one reads it.

DROP TRIGGER IF EXISTS trg_users_record_removed ON users;
DROP FUNCTION IF EXISTS record_removed_user();

DELETE FROM task_history t WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.id = t.user_id);
UPDATE task_history_archive t SET user_id = NULL
WHERE user_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = t.user_id);
UPDATE guest_backups t SET user_id = NULL
WHERE user_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = t.user_id);
UPDATE audit_log t SET user_id = NULL
WHERE user_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = t.user_id);

ALTER TABLE task_history DROP CONSTRAINT IF EXISTS task_history_user_id_fkey;
ALTER TABLE task_history ADD CONSTRAINT task_history_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE NOT VALID;
ALTER TABLE task_history_archive DROP CONSTRAINT IF EXISTS task_history_archive_user_id_fkey;
ALTER TABLE task_history_archive ADD CONSTRAINT task_history_archive_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
ALTER TABLE guest_backups DROP CONSTRAINT IF EXISTS guest_backups_user_id_fkey;
ALTER TABLE guest_backups ADD CONSTRAINT guest_backups_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
ALTER TABLE audit_log DROP CONSTRAINT IF EXISTS audit_log_user_id_fkey;
ALTER TABLE audit_log ADD CONSTRAINT audit_log_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;

DROP TABLE IF EXISTS removed_users;
