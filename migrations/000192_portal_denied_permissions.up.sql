-- Automatic in-place upgrade — no operator action required.
-- Adds what the provider turned off for a portal machine: permissions its owner and people hold in no case.
-- Existing machines get none, so everyone keeps what they have.
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS denied_permissions TEXT[] NOT NULL DEFAULT '{}';
