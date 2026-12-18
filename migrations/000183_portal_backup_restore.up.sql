-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- Purely additive: two new tables for the portal's own-backup restore, and one nullable column on
-- pve_backup_listings (pbs_server_id: the PBS server a registered_pbs listing is tied to; NULL until the
-- next archive pass fills it, which only delays the listing of such backups by one pass).
-- portal_backup_storages is the backup storages staff offer to a cluster's
-- handed-over machines (none until staff choose, so nothing shows).
-- backup_facts caches what Nexara read from a backup's own config: no
-- plaintext secret is kept, only hashes and sizes (the config itself is never
-- stored). Only the staff storage choice reads portal_backup_storages yet; nothing
-- reads backup_facts until the facts pass and the listing ship.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 183 dirty: `docker compose run --rm nexara migrate force 182`, then start
-- again (docs/installation.md, "Recovering from a failed upgrade").

CREATE TABLE IF NOT EXISTS portal_backup_storages (
    cluster_id UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    storage    TEXT NOT NULL,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (cluster_id, storage)
);

CREATE TABLE IF NOT EXISTS backup_facts (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cluster_id     UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    node           TEXT NOT NULL DEFAULT '',
    storage        TEXT NOT NULL,
    volid          TEXT NOT NULL,
    ctime          BIGINT NOT NULL,
    size           BIGINT NOT NULL,
    storage_digest TEXT NOT NULL DEFAULT '',
    state          TEXT NOT NULL CHECK (state IN ('ok', 'unreadable', 'timed_out')),
    uid            TEXT NOT NULL DEFAULT '',
    guest_type     TEXT NOT NULL DEFAULT '' CHECK (guest_type IN ('', 'qemu', 'lxc')),
    template       BOOLEAN NOT NULL DEFAULT false,
    facts          JSONB NOT NULL DEFAULT '{}',
    attempts       INT NOT NULL DEFAULT 0,
    checked_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_try_at    TIMESTAMPTZ,
    UNIQUE (cluster_id, node, volid, ctime, size)
);

CREATE INDEX IF NOT EXISTS idx_backup_facts_cluster_storage
    ON backup_facts (cluster_id, storage);
CREATE INDEX IF NOT EXISTS idx_backup_facts_cluster_volid
    ON backup_facts (cluster_id, volid);

ALTER TABLE pve_backup_listings
    ADD COLUMN IF NOT EXISTS pbs_server_id UUID REFERENCES pbs_servers(id) ON DELETE SET NULL;
