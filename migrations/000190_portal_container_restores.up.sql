-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- A container's portal restore can end with the container gone: Proxmox removes it when the restore fails after its
-- old volumes went. The outcome's CHECK takes one more value, failed_gone, and a function says which records such a
-- restore keeps. No row changes.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 190 dirty: `docker compose run --rm nexara migrate force 189`, then start
-- again (docs/installation.md, "Recovering from a failed upgrade").
ALTER TABLE portal_restores DROP CONSTRAINT IF EXISTS portal_restores_outcome_check;
ALTER TABLE portal_restores ADD CONSTRAINT portal_restores_outcome_check
    CHECK (outcome IN ('', 'restored', 'failed_unchanged', 'failed_empty', 'failed_locked', 'failed_gone',
                       'failed_unknown', 'finalize_failed'));

-- Whether a restore keeps the record of its machine, and the machine's VMID, whatever becomes of the guest there: a
-- container's, while it runs, and once it has removed the container or may have, until staff resolve it.
CREATE OR REPLACE FUNCTION portal_restore_keeps(machine uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM portal_restores r JOIN portal_machines m ON m.id = r.machine_id
        WHERE r.machine_id = machine AND m.guest_type = 'lxc'
          AND (r.state IN ('dispatching', 'running', 'finalizing')
               OR (r.outcome IN ('failed_gone', 'failed_unknown') AND r.resolved_at IS NULL)))
$$;
