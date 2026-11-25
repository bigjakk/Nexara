-- name: InsertRollingUpdateJob :one
INSERT INTO rolling_update_jobs (cluster_id, parallelism, reboot_after_update, auto_restore_guests, package_excludes, ha_policy, ha_warnings, auto_upgrade, created_by, notify_channel_id, drain_guests, ceph_wait, ceph_noout, ceph_present, with_local_disks)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
RETURNING *;

-- name: GetRollingUpdateJob :one
SELECT * FROM rolling_update_jobs WHERE id = $1;

-- name: ListRollingUpdateJobs :many
SELECT * FROM rolling_update_jobs
WHERE cluster_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: UpdateRollingUpdateJobStatus :exec
UPDATE rolling_update_jobs
SET status = $2, updated_at = now()
WHERE id = $1;

-- name: StartRollingUpdateJob :exec
UPDATE rolling_update_jobs
SET status = 'running', started_at = now(), updated_at = now()
WHERE id = $1 AND status = 'pending';

-- Terminal transitions set cleanup_pending: the job may still hold cluster
-- state (DRS pause, native CRS pause, disabled HA rules, stopped passthrough
-- guests). The orchestrator's cleanup sweep re-checks flagged jobs until
-- every held resource is confirmed released, then clears the flag.

-- name: CompleteRollingUpdateJob :execrows
UPDATE rolling_update_jobs
SET status = 'completed', cleanup_pending = true, completed_at = now(), updated_at = now()
WHERE id = $1 AND status IN ('pending', 'running', 'paused');

-- name: FailRollingUpdateJob :execrows
UPDATE rolling_update_jobs
SET status = 'failed', failure_reason = $2, cleanup_pending = true, completed_at = now(), updated_at = now()
WHERE id = $1 AND status IN ('pending', 'running', 'paused');

-- name: CancelRollingUpdateJob :execrows
UPDATE rolling_update_jobs
SET status = 'cancelled', cleanup_pending = true, completed_at = now(), updated_at = now()
WHERE id = $1 AND status IN ('pending', 'running', 'paused');

-- name: PauseRollingUpdateJob :exec
UPDATE rolling_update_jobs
SET status = 'paused', pause_reason = '', updated_at = now()
WHERE id = $1 AND status = 'running';

-- The engine pauses a job itself when a node has waited too long for Ceph; the
-- reason is what the job view shows, and a resume clears it.
-- name: PauseRollingUpdateJobWithReason :execrows
UPDATE rolling_update_jobs
SET status = 'paused', pause_reason = sqlc.arg(pause_reason), updated_at = now()
WHERE id = sqlc.arg(id) AND status = 'running';

-- resumed_at restarts the step timeouts of the nodes in flight; see stepElapsed.
-- name: ResumeRollingUpdateJob :exec
UPDATE rolling_update_jobs
SET status = 'running', resumed_at = now(), pause_reason = '', updated_at = now()
WHERE id = $1 AND status = 'paused';

-- A job that was created and never started holds nothing on the cluster (DRS,
-- the rebalancer and HA rules are first touched on its first running tick), but
-- it counts as active, so it blocks every later job on its cluster, and the
-- cluster's delete, until someone starts or cancels it. The orchestrator cancels
-- one created before created_before. Not cleanup_pending: there is nothing to
-- release.
-- name: ExpireUnstartedRollingUpdateJobs :many
UPDATE rolling_update_jobs
SET status = 'cancelled', failure_reason = sqlc.arg(reason), completed_at = now(), updated_at = now()
WHERE status = 'pending' AND created_at < sqlc.arg(created_before)
RETURNING id, cluster_id;

-- name: HasRunningJobForCluster :one
SELECT EXISTS(
    SELECT 1 FROM rolling_update_jobs
    WHERE cluster_id = $1 AND status IN ('pending', 'running', 'paused')
) AS has_running;

-- name: ListRunningRollingUpdateJobs :many
SELECT * FROM rolling_update_jobs
WHERE status = 'running'
ORDER BY created_at;

-- name: InsertRollingUpdateNode :one
INSERT INTO rolling_update_nodes (job_id, node_name, node_order, packages_json)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetRollingUpdateNode :one
SELECT * FROM rolling_update_nodes WHERE id = $1;

-- name: ListRollingUpdateNodes :many
SELECT * FROM rolling_update_nodes
WHERE job_id = $1
ORDER BY node_order;

-- name: UpdateRollingUpdateNodeStep :exec
UPDATE rolling_update_nodes
SET step = $2, updated_at = now()
WHERE id = $1;

-- name: FailRollingUpdateNode :execrows
UPDATE rolling_update_nodes
SET step = 'failed', failure_reason = $2, updated_at = now()
WHERE id = $1 AND step NOT IN ('completed', 'failed', 'skipped');

-- name: SkipRollingUpdateNode :execrows
UPDATE rolling_update_nodes
SET step = 'skipped', skip_reason = $2, updated_at = now()
WHERE id = $1 AND step = 'pending';

-- name: SkipRollingUpdateNodeAny :exec
UPDATE rolling_update_nodes
SET step = 'skipped', skip_reason = $2, updated_at = now()
WHERE id = $1;

-- name: SetNodeDrainStarted :exec
UPDATE rolling_update_nodes
SET step = 'draining', drain_started_at = now(), updated_at = now()
WHERE id = $1;

-- name: SetNodeDrainCompletedManual :exec
UPDATE rolling_update_nodes
SET drain_completed_at = now(), step = 'awaiting_upgrade', updated_at = now()
WHERE id = $1;

-- name: SetNodeDrainCompletedAuto :exec
UPDATE rolling_update_nodes
SET drain_completed_at = now(), step = 'upgrading', updated_at = now()
WHERE id = $1;

-- An in-place node was never drained, so it has no drain timestamps to set.
-- Writing drain_completed_at without drain_started_at — which is what the
-- drained queries above would do here — makes the progress panel render
-- "Drain done: <time>" and light the draining step green for a node whose
-- guests never moved.
-- name: SetNodeInPlaceUpgradeAuto :exec
UPDATE rolling_update_nodes
SET step = 'upgrading', updated_at = now()
WHERE id = $1;

-- name: SetNodeInPlaceUpgradeManual :exec
UPDATE rolling_update_nodes
SET step = 'awaiting_upgrade', updated_at = now()
WHERE id = $1;

-- name: SetNodePackagesJSON :exec
UPDATE rolling_update_nodes
SET packages_json = $2, updated_at = now()
WHERE id = $1;

-- name: SetNodeGuestsJSON :exec
UPDATE rolling_update_nodes
SET guests_json = $2, updated_at = now()
WHERE id = $1;

-- The job's status is checked here as well as the node's step. ConfirmUpgrade
-- refuses a job that is not running before it starts, but the drain check it
-- runs before this write calls Proxmox and can take a while, and a cancel that
-- lands meanwhile must not be followed by a reboot. Zero rows means nothing is
-- confirmed, and the caller sends nothing.
-- name: ConfirmNodeUpgrade :execrows
UPDATE rolling_update_nodes
SET upgrade_confirmed_at = now(), updated_at = now()
WHERE rolling_update_nodes.id = $1 AND rolling_update_nodes.step = 'awaiting_upgrade'
  AND EXISTS (
      SELECT 1 FROM rolling_update_jobs j
      WHERE j.id = rolling_update_nodes.job_id AND j.status = 'running'
  );

-- name: SetNodeUpgradeStarted :exec
-- COALESCE preserves the original upgrade_started_at on a resume re-launch
-- (after a Swarm reschedule or K8s rolling restart killed the previous
-- SSH goroutine) so the absolute upgrade timeout in advanceUpgrading
-- measures from the first launch attempt, not the most recent.
UPDATE rolling_update_nodes
SET upgrade_started_at = COALESCE(upgrade_started_at, now()), updated_at = now()
WHERE id = $1;

-- name: SetNodeUpgradeCompleted :exec
UPDATE rolling_update_nodes
SET step = 'rebooting', upgrade_completed_at = now(), upgrade_confirmed_at = now(), reboot_started_at = now(), updated_at = now()
WHERE id = $1;

-- name: SetNodeUpgradeCompletedNoReboot :exec
UPDATE rolling_update_nodes
SET step = 'health_check', upgrade_completed_at = now(), upgrade_confirmed_at = now(), health_check_at = now(), updated_at = now()
WHERE id = $1;

-- SetNodeUpgradeCompletedRebootPending finishes a node whose upgrade succeeded
-- but which could not be rebooted because guests are running on it.
--
-- Only reachable for an in-place job (drain_guests = false), where those guests
-- are running because the operator asked for that. Lands on 'health_check' like
-- the no-reboot path — with guests_json empty for an in-place job, health check
-- falls straight through to 'completed' — and records reboot_required so the UI
-- can say "updates applied, reboot pending" instead of the node reading as
-- cleanly finished.
-- name: SetNodeUpgradeCompletedRebootPending :exec
UPDATE rolling_update_nodes
SET step = 'health_check', upgrade_completed_at = now(), upgrade_confirmed_at = now(),
    health_check_at = now(), reboot_required = true, updated_at = now()
WHERE id = $1;

-- name: SetNodeUpgradeOutput :exec
UPDATE rolling_update_nodes
SET upgrade_output = $2, updated_at = now()
WHERE id = $1;

-- name: SetNodeRebootStarted :exec
UPDATE rolling_update_nodes
SET step = 'rebooting', reboot_started_at = now(), updated_at = now()
WHERE id = $1;

-- name: SetNodeRebootCompleted :exec
UPDATE rolling_update_nodes
SET reboot_completed_at = now(), updated_at = now()
WHERE id = $1;

-- name: SetNodeHealthCheckPassed :exec
UPDATE rolling_update_nodes
SET step = 'health_check', health_check_at = now(), updated_at = now()
WHERE id = $1;

-- name: SetNodeRestoreStarted :exec
UPDATE rolling_update_nodes
SET step = 'restoring', restore_started_at = now(), updated_at = now()
WHERE id = $1;

-- name: SetNodeRestoreCompleted :exec
UPDATE rolling_update_nodes
SET step = 'completed', restore_completed_at = now(), updated_at = now()
WHERE id = $1;

-- name: CountActiveNodes :one
SELECT COUNT(*) AS active_count
FROM rolling_update_nodes
WHERE job_id = $1 AND step IN ('draining', 'awaiting_upgrade', 'upgrading', 'rebooting', 'health_check', 'restoring');

-- name: CountCompletedNodes :one
SELECT
    COUNT(*) FILTER (WHERE step = 'completed') AS completed,
    COUNT(*) FILTER (WHERE step = 'failed') AS failed,
    COUNT(*) FILTER (WHERE step = 'skipped') AS skipped,
    COUNT(*) AS total
FROM rolling_update_nodes
WHERE job_id = $1;

-- Legacy: new code records disabled HA rules at job scope (see
-- SetJobDisabledHARules); this remains only so the release path can clear
-- per-node records written by pre-000073 versions.
-- name: SetNodeDisabledHARules :exec
UPDATE rolling_update_nodes
SET disabled_ha_rules = $2, updated_at = now()
WHERE id = $1;

-- name: SetJobDisabledHARules :exec
UPDATE rolling_update_jobs
SET disabled_ha_rules = $2, updated_at = now()
WHERE id = $1;

-- name: ClearJobNativeCRSPaused :exec
UPDATE rolling_update_jobs
SET native_crs_paused = false, updated_at = now()
WHERE id = $1;

-- name: SetNodeStoppedPassthrough :exec
UPDATE rolling_update_nodes
SET stopped_passthrough_json = $2, updated_at = now()
WHERE id = $1;

-- ClearJobCleanupPending is self-guarding: the flag only clears when no
-- job-level marker and no node-level record still holds state, so a release
-- racing a concurrent record-write cannot retire the job from the sweep
-- while something is still held. (Node columns left NULL by pre-000073
-- versions don't block the clear — the release path materializes them to
-- explicit lists on its first pass.)
-- name: ClearJobCleanupPending :exec
UPDATE rolling_update_jobs
SET cleanup_pending = false, updated_at = now()
WHERE rolling_update_jobs.id = $1
  AND rolling_update_jobs.drs_was_enabled = false
  AND rolling_update_jobs.native_crs_paused = false
  AND rolling_update_jobs.ceph_noout_state <> 'held'
  AND (rolling_update_jobs.disabled_ha_rules IS NULL OR rolling_update_jobs.disabled_ha_rules::text IN ('null', '[]'))
  AND NOT EXISTS (
      SELECT 1 FROM rolling_update_nodes n
      WHERE n.job_id = rolling_update_jobs.id
        AND ((n.disabled_ha_rules IS NOT NULL AND n.disabled_ha_rules::text NOT IN ('null', '[]'))
          OR (n.stopped_passthrough_json IS NOT NULL AND n.stopped_passthrough_json::text NOT IN ('null', '[]')))
  );

-- ArmJobCleanupPending re-arms the sweep when held state is recorded onto a
-- job that already reached a terminal status (the startNode cancel race);
-- a no-op for active jobs, whose terminal transition sets the flag itself.
-- name: ArmJobCleanupPending :exec
UPDATE rolling_update_jobs
SET cleanup_pending = true, updated_at = now()
WHERE id = $1 AND status IN ('completed', 'failed', 'cancelled');

-- name: IncrementJobCleanupAttempts :one
UPDATE rolling_update_jobs
SET cleanup_attempts = cleanup_attempts + 1, updated_at = now()
WHERE id = $1
RETURNING cleanup_attempts;

-- name: ListRollingUpdateJobsNeedingCleanup :many
SELECT * FROM rolling_update_jobs
WHERE cleanup_pending = true
  AND status IN ('completed', 'failed', 'cancelled')
ORDER BY updated_at
LIMIT 20;

-- name: ListCleanupPendingJobsForCluster :many
SELECT * FROM rolling_update_jobs
WHERE cluster_id = $1
  AND cleanup_pending = true
  AND status IN ('completed', 'failed', 'cancelled')
ORDER BY updated_at;

-- name: SetJobDRSWasEnabled :exec
UPDATE rolling_update_jobs
SET drs_was_enabled = $2, updated_at = now()
WHERE id = $1;

-- name: SetJobNativeCRSPaused :exec
UPDATE rolling_update_jobs
SET native_crs_paused = true, saved_crs_config = $2, updated_at = now()
WHERE id = $1;

-- name: TouchRollingUpdateNode :exec
UPDATE rolling_update_nodes
SET updated_at = now()
WHERE id = $1;

-- name: GetNextPendingNode :one
SELECT * FROM rolling_update_nodes
WHERE job_id = $1 AND step = 'pending'
ORDER BY node_order
LIMIT 1;

-- Whether the job's cluster runs Ceph, decided once per job; see cephPresent.
-- name: SetJobCephPresent :exec
UPDATE rolling_update_jobs
SET ceph_present = sqlc.arg(ceph_present), updated_at = now()
WHERE id = sqlc.arg(id);

-- name: SetJobCephOSDBaseline :exec
UPDATE rolling_update_jobs
SET ceph_osds_baseline = sqlc.arg(ceph_osds_baseline), updated_at = now()
WHERE id = sqlc.arg(id);

-- 'held' is written before noout is set, as the HA rules are recorded before
-- they are disabled; see holdNoout.
-- name: SetJobCephNooutState :exec
UPDATE rolling_update_jobs
SET ceph_noout_state = sqlc.arg(ceph_noout_state), ceph_noout_reason = sqlc.arg(ceph_noout_reason), updated_at = now()
WHERE id = sqlc.arg(id);

-- The wait's start is kept across ticks (COALESCE) for the time limit.
-- name: SetNodeCephWait :exec
UPDATE rolling_update_nodes
SET ceph_wait_reason = sqlc.arg(ceph_wait_reason),
    ceph_wait_started_at = COALESCE(ceph_wait_started_at, now())
WHERE id = sqlc.arg(id);

-- name: ClearNodeCephWait :exec
UPDATE rolling_update_nodes
SET ceph_wait_reason = '', ceph_wait_started_at = NULL
WHERE id = $1;
