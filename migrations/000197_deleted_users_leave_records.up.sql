-- Automatic in-place upgrade — no manual steps, no operator action required.
-- An account that had created a channel, an alert rule, a maintenance window, a report, a rolling update
-- or an import, or had acknowledged or resolved an alert, could not be deleted: those rows named it and
-- the foreign key refused. Now the delete goes through, the rows stay, and the column that named the
-- account becomes NULL; the audit log still says who did what (000194). No row changes here: the
-- constraints are swapped for ones with ON DELETE SET NULL, which every existing row already satisfies.
-- A report schedule whose run_as is NULL starts no run until someone saves it again, as one whose user
-- is deactivated.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 197 dirty: `docker compose run --rm nexara migrate force 196`, then start
-- again (docs/installation.md, "Recovering from a failed upgrade").
ALTER TABLE notification_channels
  ALTER COLUMN created_by DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS notification_channels_created_by_fkey,
  ADD CONSTRAINT notification_channels_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE alert_rules
  ALTER COLUMN created_by DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS alert_rules_created_by_fkey,
  ADD CONSTRAINT alert_rules_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE alert_history
  DROP CONSTRAINT IF EXISTS alert_history_acknowledged_by_fkey,
  ADD CONSTRAINT alert_history_acknowledged_by_fkey FOREIGN KEY (acknowledged_by) REFERENCES users(id) ON DELETE SET NULL,
  DROP CONSTRAINT IF EXISTS alert_history_resolved_by_fkey,
  ADD CONSTRAINT alert_history_resolved_by_fkey FOREIGN KEY (resolved_by) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE maintenance_windows
  ALTER COLUMN created_by DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS maintenance_windows_created_by_fkey,
  ADD CONSTRAINT maintenance_windows_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE report_schedules
  ALTER COLUMN created_by DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS report_schedules_created_by_fkey,
  ADD CONSTRAINT report_schedules_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  ALTER COLUMN run_as DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS report_schedules_run_as_fkey,
  ADD CONSTRAINT report_schedules_run_as_fkey FOREIGN KEY (run_as) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE report_runs
  ALTER COLUMN created_by DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS report_runs_created_by_fkey,
  ADD CONSTRAINT report_runs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE rolling_update_jobs
  ALTER COLUMN created_by DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS rolling_update_jobs_created_by_fkey,
  ADD CONSTRAINT rolling_update_jobs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE vm_import_jobs
  ALTER COLUMN created_by DROP NOT NULL,
  DROP CONSTRAINT IF EXISTS vm_import_jobs_created_by_fkey,
  ADD CONSTRAINT vm_import_jobs_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL;
COMMENT ON COLUMN report_schedules.run_as IS 'The user whose grants each scheduled run reads under — the last person to save the schedule, never merely its creator. A run also refuses to start when this user is deactivated, or deleted (NULL)';
