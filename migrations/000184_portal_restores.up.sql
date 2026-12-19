-- Automatic in-place upgrade — no operator action required.
-- The portal's own-backup restore records (PORTAL-BACKUP-RESTORE-PLAN.md §5): a per-machine restore limit (existing
-- machines get 3; staff opt a cluster in by choosing its storages, so nothing changes until then), an attention flag
-- staff clear, and one row per restore. Additive only: a new nullable column, a new column with a default, a new table.
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS restore_limit INT NOT NULL DEFAULT 3 CHECK (restore_limit >= 0);
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS restore_attention_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS portal_restores (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    machine_id    UUID NOT NULL REFERENCES portal_machines(id) ON DELETE CASCADE,
    requested_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    backup_id     UUID NOT NULL,               -- backup_facts.id at request time; no FK, facts are pruned
    backup_time   TIMESTAMPTZ NOT NULL,
    volid         TEXT NOT NULL,               -- staff only; never in a portal answer
    node          TEXT NOT NULL,               -- the node the restore was sent to
    state         TEXT NOT NULL CHECK (state IN ('checking', 'dispatching', 'running', 'finalizing', 'done', 'failed')),
    outcome       TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('', 'restored', 'failed_unchanged', 'failed_empty',
                                                              'failed_locked', 'failed_unknown', 'finalize_failed')),
    upid          TEXT NOT NULL DEFAULT '',
    task_status   TEXT NOT NULL DEFAULT '',
    task_ended_at TIMESTAMPTZ,
    firewall_ok   BOOLEAN NOT NULL DEFAULT false, -- finalize verified the firewall equal to before
    before        JSONB NOT NULL DEFAULT '{}'::jsonb, -- hashes, disk layout, description/tags, firewall; no plain secret
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at   TIMESTAMPTZ,
    resolved_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    resolved_at   TIMESTAMPTZ
);
-- One open restore per machine.
CREATE UNIQUE INDEX IF NOT EXISTS portal_restores_one_open ON portal_restores (machine_id)
    WHERE state IN ('checking', 'dispatching', 'running', 'finalizing');
CREATE INDEX IF NOT EXISTS portal_restores_machine_created ON portal_restores (machine_id, created_at DESC);
CREATE INDEX IF NOT EXISTS portal_restores_upid ON portal_restores (upid) WHERE upid <> '';
CREATE INDEX IF NOT EXISTS portal_restores_open ON portal_restores (state)
    WHERE state IN ('dispatching', 'running', 'finalizing');
