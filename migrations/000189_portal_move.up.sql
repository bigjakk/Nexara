-- Automatic in-place upgrade — no manual steps, no operator action required.
-- A customer's handover follows a guest that a migration takes to another cluster.
-- portal_moves is what was decided when such a job started, kept apart from the job so that
-- nothing a job's reader sees shows a handover; moved_at bounds what a moved machine shows
-- of its new place.
CREATE TABLE IF NOT EXISTS portal_moves (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id            UUID NOT NULL UNIQUE REFERENCES migration_jobs(id) ON DELETE CASCADE,
    machine_id        UUID NOT NULL REFERENCES portal_machines(id) ON DELETE CASCADE,
    owner_id          UUID NOT NULL,   -- as decided on
    pve_uid           TEXT NOT NULL,   -- as decided on
    target_cluster_id UUID NOT NULL,
    target_vmid       INTEGER,         -- what Nexara sent; NULL until then
    decided_by        UUID NOT NULL,
    state             TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'moved', 'failed', 'dropped')),
    reason            TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    settled_at        TIMESTAMPTZ
);
-- One pending move a machine; also what the pass and the machine's readers look up.
CREATE UNIQUE INDEX IF NOT EXISTS portal_moves_one_pending ON portal_moves (machine_id) WHERE state = 'pending';
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS moved_at TIMESTAMPTZ;
