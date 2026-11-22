-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Marks the package-list refreshes already recorded from Proxmox routine
-- (audit_log.routine, 000158), in this one transaction (review trigger 7, a
-- backfill). It changes no other column and no details.
--
-- A refresh (the aptupdate task: Proxmox's daily one, a rolling update's, a
-- Refresh) is routine unless it failed. The collector files one routine from now
-- on (routineTask in internal/collector/task_ingest.go) and shows it again if the
-- task fails. This marks the ones recorded before, so the Activity feed drops them
-- at the upgrade. Their task row decides: one that failed is not marked, unless
-- it only vanished (Nexara lost track of it, which the failed-task alerts skip
-- too). A row the retention sweep removed leaves the status recorded when the
-- task was seen: a success (proxmox.TaskSucceeded, transcribed) is marked, and
-- so is one seen running, whose ending nothing kept.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 159 dirty and every start refuses to boot until that is cleared:
-- `docker compose run --rm nexara migrate force 158`, then start again
-- (docs/installation.md, "Recovering from a failed upgrade").
UPDATE audit_log a SET routine = true
WHERE a.source = 'proxmox'
  AND a.action = 'apt_update'
  AND a.details->>'task_type' = 'aptupdate'
  AND NOT a.routine
  AND COALESCE(
        (SELECT NOT (th.status = 'failed' AND th.exit_status <> 'vanished')
         FROM task_history th
         WHERE th.upid = a.details->>'upid' AND th.cluster_id = a.cluster_id),
        upper(COALESCE(a.details->>'status', '')) ~ '^\s*(OK|OK .*|WARNINGS.*|RUNNING)?\s*$');
