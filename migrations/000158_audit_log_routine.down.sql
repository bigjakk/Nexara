-- Removes audit_log.routine: every entry is in the Activity feed again.
ALTER TABLE audit_log DROP COLUMN IF EXISTS routine;
