-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- Adds the name a portal user sees for a handed-over machine: it is copied from
-- the guest's name at handover (blank when Proxmox gave the guest a default name),
-- so the portal can still name a machine whose guest has gone. NOT NULL DEFAULT ''
-- fills every existing row; nothing is rewritten. Interrupted, the transaction
-- rolls back and the migration runs again from the start.

ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';
