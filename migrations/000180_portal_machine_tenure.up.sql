-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- Adds the time the current owner's tenure of a handed-over machine began. The
-- portal's activity feed and usage history start there, so a new owner never
-- sees the previous owner's. Existing rows are backfilled from created_at (the
-- handover), the best the database knows: an owner changed before this release
-- keeps the handover as its start. New rows take now() from the column default,
-- and the owner-change query sets it. The backfill only touches rows still NULL,
-- so a second run leaves later values alone. Interrupted, the transaction rolls
-- back and the migration runs again from the start.

ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS tenure_started_at TIMESTAMPTZ;

UPDATE portal_machines SET tenure_started_at = created_at WHERE tenure_started_at IS NULL;

ALTER TABLE portal_machines ALTER COLUMN tenure_started_at SET DEFAULT now();
ALTER TABLE portal_machines ALTER COLUMN tenure_started_at SET NOT NULL;
