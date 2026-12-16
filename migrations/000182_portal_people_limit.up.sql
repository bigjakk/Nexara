-- Automatic in-place upgrade — no operator action required.
-- Adds the most people a portal machine may hold besides its owner (was fixed at 20 in code); existing machines get 5.
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS people_limit INT NOT NULL DEFAULT 5 CHECK (people_limit >= 0);
