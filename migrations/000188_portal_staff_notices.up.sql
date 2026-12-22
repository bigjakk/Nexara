-- Automatic in-place upgrade — no manual steps, no operator action required.
-- For each flag on a portal machine, the time of the flag that staff were last told about (null:
-- none), not when they were told. Both columns are additive and nullable. A machine already flagged is told once, when a staff channel is first chosen.
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS restore_attention_notified_at TIMESTAMPTZ;
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS review_notified_at TIMESTAMPTZ;
