-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Adds audit_log.routine with a DEFAULT and sets it on the rows that exist when
-- this runs (review trigger 7, a backfill), in the same transaction.
--
-- A routine entry is one a background job files for a run nobody needs to hear
-- of: a scheduled LDAP sync that disabled and re-enabled nobody, or that failed
-- the way the sync before it did, and a node's daily memory-module read that
-- succeeded. It stays in the audit log, which is the record. The Activity feed
-- (ListRecentAuditLogEnriched) leaves it out, so an hourly sync no longer fills
-- the feed. From now on the writers set it (scheduledSyncRoutine in
-- internal/api/handlers/ldap.go, and internal/nodememory).
--
-- The backfill marks the existing successful entries the writers would have
-- marked, reading each row's own details, so the feed drops them at the upgrade
-- instead of once 50 newer entries have pushed them out. It changes no other
-- column and no details. A failed sync ("outcome" set), a Sync Now (written under
-- the person who asked) and a Read now are not marked.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 158 dirty and every start refuses to boot until that is cleared:
-- `docker compose run --rm nexara migrate force 157`, then start again
-- (docs/installation.md, "Recovering from a failed upgrade").
ALTER TABLE audit_log ADD COLUMN IF NOT EXISTS routine BOOLEAN NOT NULL DEFAULT false;

UPDATE audit_log SET routine = true
WHERE user_id = '00000000-0000-0000-0000-000000000001'
  AND ((action = 'ldap_sync'
        AND details->>'outcome' IS NULL
        AND details->>'disabled' = '0'
        AND details->>'re_enabled' = '0')
    OR (action = 'read_memory_modules'
        AND details->>'trigger' = 'daily'
        AND details->>'status' = 'ok'));
