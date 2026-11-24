-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Purely additive: two new tables. Nothing existing is read or rewritten, so an
-- interrupted run leaves nothing behind (the migration is one transaction). The
-- collector fills both tables from its first pass after the upgrade.
--
-- An inventory of the backups Proxmox VE itself lists on the cluster's backup
-- storages (GET /nodes/{node}/storage/{storage}/content?content=backup): vzdump
-- archives on NFS, SMB, directory and CephFS storage, and the snapshots of a PBS
-- storage whose server Nexara does not already read. Until now Nexara knew only
-- the backups on registered PBS servers and in Veeam, so a guest Proxmox VE
-- backed up to an NFS share read as having none.
--
-- Keyed on Proxmox's own names, never on vms.id or storage_pools.id: the
-- collector mints both anew when it churns a row (see 000068, 000080). node is
-- '' for a shared storage, which every node lists alike, and the node's name for
-- a storage local to one node, which only that node can read or restore from.
-- Cleanup rides ON DELETE CASCADE from clusters.

CREATE TABLE IF NOT EXISTS pve_backup_archives (
    cluster_id    UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    storage       TEXT NOT NULL,
    node          TEXT NOT NULL DEFAULT '',
    volid         TEXT NOT NULL,
    vmid          INT,
    guest_type    TEXT NOT NULL DEFAULT '' CHECK (guest_type IN ('qemu', 'lxc', '')),
    format        TEXT NOT NULL DEFAULT '',
    size          BIGINT NOT NULL DEFAULT 0,
    ctime         BIGINT NOT NULL DEFAULT 0,
    notes         TEXT NOT NULL DEFAULT '',
    protected     BOOLEAN NOT NULL DEFAULT false,
    verify_state  TEXT NOT NULL DEFAULT '',
    encrypted     BOOLEAN NOT NULL DEFAULT false,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (cluster_id, storage, node, volid)
);

CREATE INDEX IF NOT EXISTS idx_pve_backup_archives_guest
    ON pve_backup_archives (cluster_id, vmid);

COMMENT ON COLUMN pve_backup_archives.vmid IS 'The guest Proxmox read from the archive name; NULL when it named none';
COMMENT ON COLUMN pve_backup_archives.ctime IS 'Backup time as unix seconds; 0 = Proxmox gave none';
COMMENT ON COLUMN pve_backup_archives.verify_state IS 'PBS storages only: the last verification, ok or failed; empty otherwise';

-- pve_backup_listings is one row per listing the collector makes: a shared
-- storage once per cluster (node ''), a local storage once per node. It says
-- whether the listing worked, so a storage that could not be read is shown as
-- that and never as a storage with no backups:
--
--   listed          the last listing succeeded at listed_at;
--   unreadable      the last attempt failed (error says why); the archives
--                   from the last good listing are kept and shown as such;
--   registered_pbs  a PBS storage whose server Nexara reads directly, so its
--                   snapshots come from pbs_snapshots and are not listed here.
--
-- visibility is what Nexara's API token may see there. Proxmox leaves out,
-- without an error, every backup the token may not read: it needs
-- Datastore.Allocate on the storage, or Datastore.AllocateSpace there and
-- VM.Backup on the guest. 'unknown' until the token's permissions were read.
--
-- datastore is a pbs storage's datastore on its server, which need not be the
-- storage's own name: backup coverage matches a registered_pbs listing's PBS
-- snapshots by it. Empty for every other type.
CREATE TABLE IF NOT EXISTS pve_backup_listings (
    cluster_id   UUID NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
    storage      TEXT NOT NULL,
    node         TEXT NOT NULL DEFAULT '',
    storage_type TEXT NOT NULL DEFAULT '',
    datastore    TEXT NOT NULL DEFAULT '',
    state        TEXT NOT NULL CHECK (state IN ('listed', 'unreadable', 'registered_pbs')),
    visibility   TEXT NOT NULL DEFAULT 'unknown' CHECK (visibility IN ('all', 'partial', 'none', 'unknown')),
    read_node    TEXT NOT NULL DEFAULT '',
    error        TEXT NOT NULL DEFAULT '',
    listed_at    TIMESTAMPTZ,
    checked_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (cluster_id, storage, node)
);
