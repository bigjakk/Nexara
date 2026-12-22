-- Telling staff that a customer's machine needs them (internal/portalnotice; migration 000188).

-- name: ListPortalNoticesDue :many
-- The active machines with a flag staff were not told of: a restore left it needing them, or its
-- identity check put it in review. The notified column holds the time of the flag that was told.
SELECT m.id, m.cluster_id, c.name AS cluster_name, m.vmid, m.guest_type, m.display_name,
       COALESCE(v.name, '')::text AS guest_name, v.type AS guest_row_type, m.tenure_started_at,
       m.restore_attention_at, m.restore_attention_notified_at, m.review_needed_at, m.review_notified_at,
       COALESCE((SELECT l.outcome FROM portal_restores l
                 WHERE l.machine_id = m.id AND l.state IN ('done', 'failed') AND l.finished_at <= m.restore_attention_at
                 ORDER BY l.finished_at DESC, l.id DESC LIMIT 1), '')::text AS restore_outcome
FROM portal_machines m
JOIN clusters c ON c.id = m.cluster_id
LEFT JOIN vms v ON v.cluster_id = m.cluster_id AND v.vmid = m.vmid
WHERE m.detached_at IS NULL
  AND ((m.restore_attention_at IS NOT NULL
        AND m.restore_attention_notified_at IS DISTINCT FROM m.restore_attention_at)
    OR (m.review_needed_at IS NOT NULL
        AND m.review_notified_at IS DISTINCT FROM m.review_needed_at))
ORDER BY c.name, m.vmid;

-- name: MarkPortalRestoreNotified :execrows
-- Compare-and-set on the flag that was told, so a newer one is told too.
UPDATE portal_machines SET restore_attention_notified_at = restore_attention_at
WHERE id = sqlc.arg(id)::uuid AND restore_attention_at = sqlc.arg(flag_at)::timestamptz AND detached_at IS NULL;

-- name: MarkPortalReviewNotified :execrows
UPDATE portal_machines SET review_notified_at = review_needed_at
WHERE id = sqlc.arg(id)::uuid AND review_needed_at = sqlc.arg(flag_at)::timestamptz AND detached_at IS NULL;
