DROP FUNCTION IF EXISTS portal_restore_keeps(uuid);

-- The older version knows no failed_gone. failed_unknown is what it calls a restore whose end nobody knows, and it
-- leaves the machine to staff the same way.
UPDATE portal_restores SET outcome = 'failed_unknown' WHERE outcome = 'failed_gone';
ALTER TABLE portal_restores DROP CONSTRAINT IF EXISTS portal_restores_outcome_check;
ALTER TABLE portal_restores ADD CONSTRAINT portal_restores_outcome_check
    CHECK (outcome IN ('', 'restored', 'failed_unchanged', 'failed_empty', 'failed_locked', 'failed_unknown',
                       'finalize_failed'));
