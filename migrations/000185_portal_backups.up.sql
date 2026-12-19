-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- The portal's customer-made backups (PORTAL-BACKUP-RESTORE-PLAN.md §19): a per-machine backup limit (existing
-- machines get 3) and schedule (off), the one storage staff pick per cluster for them (none until staff choose, so no
-- customer can make a backup anywhere), and one provenance row per backup the portal made. Additive only: new
-- columns with defaults or NULL, a new table. Nothing existing changes, and nothing reads any of it until staff
-- choose a target storage.
--
-- portal_backups.updated_at is kept by the set_updated_at trigger like the other portal tables: the engine's
-- "unchanged for 10 minutes" tests read it, and every UPDATE of a row bumps it.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 185 dirty: `docker compose run --rm nexara migrate force 184`, then start
-- again (docs/installation.md, "Recovering from a failed upgrade").

ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS backup_limit INT NOT NULL DEFAULT 3 CHECK (backup_limit >= 0);
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS backup_schedule TEXT NOT NULL DEFAULT ''
    CHECK (backup_schedule IN ('', 'daily', 'weekly'));
-- UTC; 0 is Sunday (Go's time.Weekday).
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS backup_weekday SMALLINT NOT NULL DEFAULT 0
    CHECK (backup_weekday BETWEEN 0 AND 6);
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS backup_hour SMALLINT NOT NULL DEFAULT 0
    CHECK (backup_hour BETWEEN 0 AND 23);
-- The next due run; NULL when the schedule is off.
ALTER TABLE portal_machines ADD COLUMN IF NOT EXISTS backup_next_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_portal_machines_backup_due
    ON portal_machines (backup_next_at) WHERE backup_next_at IS NOT NULL AND detached_at IS NULL;

-- The storage customer backups go to, one per cluster; it is also one of the cluster's chosen (restore) storages.
ALTER TABLE portal_backup_storages ADD COLUMN IF NOT EXISTS portal_target BOOLEAN NOT NULL DEFAULT false;
CREATE UNIQUE INDEX IF NOT EXISTS idx_portal_backup_storages_target
    ON portal_backup_storages (cluster_id) WHERE portal_target;

CREATE TABLE IF NOT EXISTS portal_backups (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    machine_id    UUID NOT NULL REFERENCES portal_machines(id) ON DELETE CASCADE,
    cluster_id    UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    vmid          INT NOT NULL,
    node          TEXT NOT NULL,                  -- the node vzdump was sent to
    storage       TEXT NOT NULL,
    key_node      TEXT NOT NULL DEFAULT '',       -- the inventory's node key: '' for a shared storage
    volid         TEXT NOT NULL DEFAULT '',       -- set when the backup is matched
    ctime         BIGINT NOT NULL DEFAULT 0,
    size          BIGINT NOT NULL DEFAULT 0,
    scheduled     BOOLEAN NOT NULL DEFAULT false,
    due_at        TIMESTAMPTZ,                    -- the slot a scheduled run answers
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    state         TEXT NOT NULL CHECK (state IN ('starting', 'running', 'present', 'failed', 'deleting', 'deleted')),
    failure       TEXT NOT NULL DEFAULT '',       -- a staff-only reason code, never Proxmox text
    rotated       BOOLEAN NOT NULL DEFAULT false, -- rotation of this row's machine has run for it
    upid          TEXT NOT NULL DEFAULT '',
    delete_upid   TEXT NOT NULL DEFAULT '',
    deleted_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    task_ended_at TIMESTAMPTZ,
    present_at    TIMESTAMPTZ,                    -- when it was matched; bounds rotation's retries
    deleted_at    TIMESTAMPTZ
);

-- One open backup per machine.
CREATE UNIQUE INDEX IF NOT EXISTS idx_portal_backups_one_open ON portal_backups (machine_id)
    WHERE state IN ('starting', 'running');
-- One run per scheduled slot.
CREATE UNIQUE INDEX IF NOT EXISTS idx_portal_backups_slot ON portal_backups (machine_id, due_at)
    WHERE due_at IS NOT NULL;
-- A backup is one row's at a time.
CREATE UNIQUE INDEX IF NOT EXISTS idx_portal_backups_volume ON portal_backups (cluster_id, storage, key_node, volid)
    WHERE volid <> '' AND state IN ('present', 'deleting');
CREATE INDEX IF NOT EXISTS idx_portal_backups_open ON portal_backups (state)
    WHERE state IN ('starting', 'running', 'deleting');
CREATE INDEX IF NOT EXISTS idx_portal_backups_machine_created ON portal_backups (machine_id, created_at DESC);

CREATE TRIGGER trg_portal_backups_updated_at
    BEFORE UPDATE ON portal_backups
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
