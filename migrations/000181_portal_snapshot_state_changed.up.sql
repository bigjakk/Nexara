-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- Adds the time a portal snapshot's record last changed state (pending to present), so a listing
-- another replica read before that change cannot drop the row. Existing rows start from their
-- created_at, which is when they were last written. Interrupted, the transaction rolls back and
-- the migration runs again from the start.

ALTER TABLE portal_snapshots ADD COLUMN IF NOT EXISTS state_changed_at TIMESTAMPTZ NOT NULL DEFAULT now();
UPDATE portal_snapshots SET state_changed_at = created_at;
