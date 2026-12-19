DROP TABLE IF EXISTS portal_backups;
DROP INDEX IF EXISTS idx_portal_backup_storages_target;
ALTER TABLE portal_backup_storages DROP COLUMN IF EXISTS portal_target;
DROP INDEX IF EXISTS idx_portal_machines_backup_due;
ALTER TABLE portal_machines DROP COLUMN IF EXISTS backup_next_at;
ALTER TABLE portal_machines DROP COLUMN IF EXISTS backup_hour;
ALTER TABLE portal_machines DROP COLUMN IF EXISTS backup_weekday;
ALTER TABLE portal_machines DROP COLUMN IF EXISTS backup_schedule;
ALTER TABLE portal_machines DROP COLUMN IF EXISTS backup_limit;
