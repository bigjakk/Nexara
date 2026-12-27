-- The columns take NOT NULL again: a row whose account has been deleted goes to the system account, which
-- is deactivated, so a report schedule that ran as a deleted user still starts no run.
UPDATE notification_channels SET created_by = '00000000-0000-0000-0000-000000000001' WHERE created_by IS NULL;
ALTER TABLE notification_channels
  ALTER COLUMN created_by SET NOT NULL,
  DROP CONSTRAINT IF EXISTS notification_channels_created_by_fkey,
  ADD CONSTRAINT notification_channels_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);
UPDATE alert_rules SET created_by = '00000000-0000-0000-0000-000000000001' WHERE created_by IS NULL;
ALTER TABLE alert_rules
  ALTER COLUMN created_by SET NOT NULL,
  DROP CONSTRAINT IF EXISTS alert_rules_created_by_fkey,
  ADD CONSTRAINT alert_rules_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);
ALTER TABLE alert_history
  DROP CONSTRAINT IF EXISTS alert_history_acknowledged_by_fkey,
  ADD CONSTRAINT alert_history_acknowledged_by_fkey FOREIGN KEY (acknowledged_by) REFERENCES users(id),
  DROP CONSTRAINT IF EXISTS alert_history_resolved_by_fkey,
  ADD CONSTRAINT alert_history_resolved_by_fkey FOREIGN KEY (resolved_by) REFERENCES users(id);
UPDATE maintenance_windows SET created_by = '00000000-0000-0000-0000-000000000001' WHERE created_by IS NULL;
ALTER TABLE maintenance_windows
  ALTER COLUMN created_by SET NOT NULL,
  DROP CONSTRAINT IF EXISTS maintenance_windows_created_by_fkey,
  ADD CONSTRAINT maintenance_windows_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);
UPDATE report_schedules SET created_by = '00000000-0000-0000-0000-000000000001' WHERE created_by IS NULL;
UPDATE report_schedules SET run_as = '00000000-0000-0000-0000-000000000001' WHERE run_as IS NULL;
ALTER TABLE report_schedules
  ALTER COLUMN created_by SET NOT NULL,
  DROP CONSTRAINT IF EXISTS report_schedules_created_by_fkey,
  ADD CONSTRAINT report_schedules_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id),
  ALTER COLUMN run_as SET NOT NULL,
  DROP CONSTRAINT IF EXISTS report_schedules_run_as_fkey,
  ADD CONSTRAINT report_schedules_run_as_fkey FOREIGN KEY (run_as) REFERENCES users(id);
UPDATE report_runs SET created_by = '00000000-0000-0000-0000-000000000001' WHERE created_by IS NULL;
ALTER TABLE report_runs
  ALTER COLUMN created_by SET NOT NULL,
  DROP CONSTRAINT IF EXISTS report_runs_created_by_fkey,
  ADD CONSTRAINT report_runs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);
UPDATE rolling_update_jobs SET created_by = '00000000-0000-0000-0000-000000000001' WHERE created_by IS NULL;
ALTER TABLE rolling_update_jobs
  ALTER COLUMN created_by SET NOT NULL,
  DROP CONSTRAINT IF EXISTS rolling_update_jobs_created_by_fkey,
  ADD CONSTRAINT rolling_update_jobs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);
UPDATE vm_import_jobs SET created_by = '00000000-0000-0000-0000-000000000001' WHERE created_by IS NULL;
ALTER TABLE vm_import_jobs
  ALTER COLUMN created_by SET NOT NULL,
  DROP CONSTRAINT IF EXISTS vm_import_jobs_created_by_fkey,
  ADD CONSTRAINT vm_import_jobs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);
COMMENT ON COLUMN report_schedules.run_as IS 'The user whose grants each scheduled run reads under — the last person to save the schedule, never merely its creator. A run also refuses to start when this user is deactivated';
