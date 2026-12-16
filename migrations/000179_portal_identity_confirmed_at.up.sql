-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- Adds the time staff last confirmed a handed-over machine's identity, so the
-- collector does not put a machine back in review for a restore that finished
-- before that confirmation. Nullable with no default: every existing row reads
-- "never confirmed", which keeps today's behaviour. Interrupted, the
-- transaction rolls back and the migration runs again from the start.

ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS identity_confirmed_at TIMESTAMPTZ;
