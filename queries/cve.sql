-- name: InsertCVEScan :one
INSERT INTO cve_scans (cluster_id, status, total_nodes)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetCVEScan :one
SELECT * FROM cve_scans WHERE id = $1;

-- name: UpdateCVEScanStatus :exec
UPDATE cve_scans
SET status = $2, error_message = $3, completed_at = $4
WHERE id = $1;

-- name: UpdateCVEScanCounts :exec
UPDATE cve_scans
SET scanned_nodes = $2, total_vulns = $3,
    critical_count = $4, high_count = $5, medium_count = $6, low_count = $7,
    unknown_count = $8, kev_count = $9,
    act_count = $10, attend_count = $11, track_star_count = $12, track_count = $13
WHERE id = $1;

-- name: UpdateCVEScanTotalNodes :exec
UPDATE cve_scans
SET total_nodes = $2
WHERE id = $1;

-- name: ListCVEScans :many
SELECT * FROM cve_scans
WHERE cluster_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: DeleteCVEScan :exec
DELETE FROM cve_scans WHERE id = $1;

-- name: InsertCVEScanNode :one
INSERT INTO cve_scan_nodes (scan_id, node_id, node_name, status)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpdateCVEScanNode :exec
UPDATE cve_scan_nodes
SET status = $2, packages_total = $3, vulns_found = $4,
    posture_score = $5, error_message = $6, scanned_at = $7
WHERE id = $1;

-- name: ListCVEScanNodes :many
SELECT * FROM cve_scan_nodes
WHERE scan_id = $1
ORDER BY node_name;

-- name: InsertCVEScanVuln :one
INSERT INTO cve_scan_vulns (
    scan_id, scan_node_id, cve_id, package_name, current_version, fixed_version,
    severity, cvss_score, description, risk_score, risk_severity, epss, epss_percentile, kev, ssvc_label
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
RETURNING *;

-- name: ListCVEScanVulns :many
-- Highest risk first: the order of the Risk column the vulnerability table
-- shows, which risk_severity buckets risk_score into. severity is the Debian
-- urgency, one input to the score.
SELECT * FROM cve_scan_vulns
WHERE scan_id = $1
ORDER BY risk_score DESC, cve_id, package_name;

-- name: ListCVEScanVulnsBySeverity :many
SELECT * FROM cve_scan_vulns
WHERE scan_id = $1 AND severity = $2
ORDER BY package_name;

-- name: ListCVEScanVulnsKEV :many
SELECT * FROM cve_scan_vulns
WHERE scan_id = $1 AND kev = true
ORDER BY risk_score DESC, cve_id, package_name;

-- name: ListCVEScanVulnsByNode :many
-- Vulnerabilities on one node OF ONE SCAN.
--
-- scan_id is in the filter as well as scan_node_id, and it is what makes this
-- read SAFE rather than what makes it tidy. The route authorizes the CLUSTER
-- in its path and then checks that the scan in its path belongs to it;
-- scan_node_id, by contrast, comes from a ?node_id= the caller chooses freely.
-- With scan_node_id alone, a caller holding view:cve_scan on one cluster could
-- name a scan-node row from another cluster's scan and read its
-- vulnerabilities. Every sibling listing here filters on scan_id for the same
-- reason, and TestCVEVulnReadsAreScanScoped holds all five of them to it.
-- Ordered as ListCVEScanVulns is.
SELECT * FROM cve_scan_vulns
WHERE scan_id = $1 AND scan_node_id = $2
ORDER BY risk_score DESC, cve_id, package_name;

-- name: UpsertCVECache :exec
INSERT INTO cve_cache (cve_id, severity, cvss_score, description, published_at, fetched_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (cve_id) DO UPDATE SET
    severity = EXCLUDED.severity,
    cvss_score = EXCLUDED.cvss_score,
    description = EXCLUDED.description,
    published_at = EXCLUDED.published_at,
    fetched_at = now();

-- name: GetCVECacheByID :one
SELECT * FROM cve_cache WHERE cve_id = $1;

-- name: GetCVECacheAge :one
SELECT MIN(fetched_at) AS oldest_fetch FROM cve_cache;

-- name: GetLatestCVEScan :one
SELECT * FROM cve_scans
WHERE cluster_id = $1
ORDER BY created_at DESC
LIMIT 1;

-- name: GetCVEScanSchedule :one
SELECT * FROM cve_scan_schedules WHERE cluster_id = $1;

-- name: UpsertCVEScanSchedule :one
INSERT INTO cve_scan_schedules (cluster_id, enabled, interval_hours, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (cluster_id) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    interval_hours = EXCLUDED.interval_hours,
    updated_at = now()
RETURNING *;

-- name: ListEnabledCVEScanSchedules :many
SELECT * FROM cve_scan_schedules WHERE enabled = true;

-- name: GetClusterSecuritySummary :one
SELECT
    s.id AS scan_id,
    s.status,
    s.total_vulns,
    s.critical_count,
    s.high_count,
    s.medium_count,
    s.low_count,
    s.unknown_count,
    s.kev_count,
    s.act_count,
    s.attend_count,
    s.track_star_count,
    s.track_count,
    s.total_nodes,
    s.scanned_nodes,
    -- Nodes with a message: the scan failed on them, or could not read everything it needed.
    (SELECT count(*) FROM cve_scan_nodes n
     WHERE n.scan_id = s.id AND n.error_message IS NOT NULL)::int AS incomplete_nodes,
    s.started_at,
    s.completed_at
FROM cve_scans s
WHERE s.cluster_id = $1 AND s.status = 'completed'
ORDER BY s.created_at DESC
LIMIT 1;

-- name: UpsertKEVEntry :exec
INSERT INTO kev_cache (
    cve_id, date_added, vendor_project, product, vulnerability_name,
    short_description, required_action, due_date, ransomware_use, fetched_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
ON CONFLICT (cve_id) DO UPDATE SET
    date_added = EXCLUDED.date_added,
    vendor_project = EXCLUDED.vendor_project,
    product = EXCLUDED.product,
    vulnerability_name = EXCLUDED.vulnerability_name,
    short_description = EXCLUDED.short_description,
    required_action = EXCLUDED.required_action,
    due_date = EXCLUDED.due_date,
    ransomware_use = EXCLUDED.ransomware_use,
    fetched_at = now();

-- name: GetKEVEntry :one
SELECT * FROM kev_cache WHERE cve_id = $1;

-- name: ListKEVCVEIDs :many
SELECT cve_id FROM kev_cache;

-- name: GetKEVCacheAge :one
SELECT MAX(fetched_at)::timestamptz AS newest_fetch FROM kev_cache;

-- name: UpsertEPSSEntry :exec
INSERT INTO epss_cache (cve_id, score, percentile, fetched_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (cve_id) DO UPDATE SET
    score = EXCLUDED.score,
    percentile = EXCLUDED.percentile,
    fetched_at = now();

-- name: GetEPSSEntry :one
SELECT * FROM epss_cache WHERE cve_id = $1;

-- name: GetEPSSEntries :many
SELECT * FROM epss_cache WHERE cve_id = ANY($1::text[]);

-- name: GetCVENotificationConfig :one
SELECT * FROM cve_notification_configs WHERE cluster_id = $1;

-- name: UpsertCVENotificationConfig :one
-- 4.8c: channel_ids array dropped; the join table
-- cve_notification_config_channels is now the single source of truth.
-- The handler dual-writes the join table inside the same transaction
-- as this upsert.
INSERT INTO cve_notification_configs (
    cluster_id, enabled, notify_on_act, notify_on_attend,
    cooldown_minutes, updated_at
)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (cluster_id) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    notify_on_act = EXCLUDED.notify_on_act,
    notify_on_attend = EXCLUDED.notify_on_attend,
    cooldown_minutes = EXCLUDED.cooldown_minutes,
    updated_at = now()
RETURNING *;

-- name: UpdateCVENotificationSent :exec
UPDATE cve_notification_configs
SET last_notified_at = now(),
    last_notified_signature = $2
WHERE cluster_id = $1;

-- name: DeleteCVENotificationConfigChannels :exec
DELETE FROM cve_notification_config_channels WHERE config_id = $1;

-- name: InsertCVENotificationConfigChannel :exec
INSERT INTO cve_notification_config_channels (config_id, channel_id)
VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: ListCVENotificationConfigChannels :many
SELECT channel_id
FROM cve_notification_config_channels
WHERE config_id = $1
ORDER BY channel_id;

-- name: ListVulnsBySSVCInScan :many
SELECT cve_id, package_name, risk_score
FROM cve_scan_vulns
WHERE scan_id = $1 AND ssvc_label = ANY($2::text[])
ORDER BY risk_score DESC, cve_id;


-- FailStaleCVEScans abandons scans stuck in running/pending — a panic, hard
-- crash, or restart mid-scan otherwise leaves the row blocking every future
-- manual trigger forever (the 409 concurrent-scan guard keys off the latest
-- scan row) and suppressing post-rolling-update rescans.
-- name: FailStaleCVEScans :execrows
UPDATE cve_scans
SET status = 'failed',
    error_message = 'scan abandoned (interrupted by restart or stuck >2h)',
    completed_at = now()
WHERE status IN ('running', 'pending')
  AND started_at < now() - interval '2 hours';

-- PruneCVEScanHistory deletes each cluster's scans beyond its newest keep,
-- counted in the created_at order ListCVEScans and GetLatestCVEScan read. A
-- scan's node rows and vulnerabilities go with it by cascade (000020; 000139
-- indexes the step from node to vulnerability). Older scans stay, whatever
-- their age, in two cases. The latest completed one: GetClusterSecuritySummary
-- reads it for the security dashboard and the posture score, which answers
-- "no scans" and a score of 100 without it, so a run of failed scans must not
-- push it out. And any still running or pending, whose rows the scanner is
-- still writing.
-- name: PruneCVEScanHistory :execrows
DELETE FROM cve_scans
WHERE id IN (
    SELECT id FROM (
        SELECT id, status,
               row_number() OVER (PARTITION BY cluster_id ORDER BY created_at DESC, id DESC) AS newest,
               row_number() OVER (PARTITION BY cluster_id, status ORDER BY created_at DESC, id DESC) AS newest_of_status
        FROM cve_scans
    ) ranked
    WHERE newest > sqlc.arg('keep')::int
      AND status NOT IN ('running', 'pending')
      AND NOT (status = 'completed' AND newest_of_status = 1)
);
