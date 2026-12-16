-- name: ListPortalVMLatestSamples :many
-- The 12 newest vm_metrics samples of each named guest at or after @since and at or
-- after that guest's own not_before (the record's handover: a guest that reused a
-- VMID inside one sync tick never shows the previous guest's samples). The latest is
-- the usage; the rest let the caller rate the counters (disk and network) from the
-- newest two samples that were really read. Keyed on vms.id, which the collector may
-- re-create; a guest with no sample in the window has no row.
SELECT s.vm_id, s.sample_time, s.cpu_usage, s.mem_used, s.mem_total, s.disk_read, s.disk_write,
       s.net_in, s.net_out, s.disk_unreported
FROM (
    SELECT m.vm_id, m.time AS sample_time, m.cpu_usage, m.mem_used, m.mem_total, m.disk_read, m.disk_write,
           m.net_in, m.net_out, m.disk_unreported,
           row_number() OVER (PARTITION BY m.vm_id ORDER BY m.time DESC) AS rn
    FROM vm_metrics m
    JOIN generate_series(1, cardinality(@vm_ids::uuid[])) AS i(n) ON (@vm_ids::uuid[])[i.n] = m.vm_id
    WHERE m.time >= @since AND m.time >= (@not_before::timestamptz[])[i.n]
) s
WHERE s.rn <= 12
ORDER BY s.vm_id, s.sample_time DESC;

-- name: GetPortalVMHistory :many
-- One guest's CPU and memory since @since, and not before @not_before (the record's
-- handover), in 30 second averages, newest first and at most 120 (an hour). The
-- caller reverses them.
SELECT
    time_bucket('30 seconds'::interval, time)::timestamptz AS bucket_time,
    avg(cpu_usage)::double precision AS cpu,
    avg(mem_used)::double precision AS mem_used
FROM vm_metrics
WHERE vm_id = @vm_id AND time >= @since AND time >= @not_before
GROUP BY 1
ORDER BY 1 DESC
LIMIT 120;

-- name: CountRunningGuestPowerTasks :one
-- Power tasks of one guest still running since @since: a portal power request is
-- refused while one is, so repeats do not each start a Proxmox task and a watcher.
SELECT count(*)::bigint
FROM task_history
WHERE cluster_id = @cluster_id AND vmid = @vmid AND status = 'running' AND started_at >= @since
  AND pbs_server_id IS NULL
  AND task_type = ANY(@task_types::text[]);
