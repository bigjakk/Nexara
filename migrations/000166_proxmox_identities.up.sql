-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Proxmox VE 9.3's identities: a cluster's random ID (cluster-id on /cluster/status) and each guest's uid and
-- rtime (/cluster/resources). clusters gains pve_cluster_id; vms gains uid and rtime. Each has a default
-- ('' and 0, "not reported"), so every existing row reads as not reported until the next collector pass.
-- Nothing is rewritten, deduplicated or removed, and no constraint is added. One transaction: an interrupted
-- run leaves the schema as it was. An older replica keeps running during a rolling update; it never reads
-- the new columns. Down: drops the three columns.
--
-- The cluster ID is pmxcfs's /etc/pve/cluster-id (pve-cluster 9.1.13): on the cluster entry, or on the node
-- entry of a standalone node. A guest's uid and rtime are the identity members of its config's meta
-- (pve-guest-common, PVE/GuestIdentity.pm): 20 characters of lowercase base32 that Proxmox keeps across
-- restores and migrations, and when the guest got it in this cluster, in milliseconds since the epoch.
-- Stored and shown; nothing in Nexara is keyed on them.

ALTER TABLE clusters ADD COLUMN IF NOT EXISTS pve_cluster_id TEXT NOT NULL DEFAULT '';
COMMENT ON COLUMN clusters.pve_cluster_id IS 'Proxmox VE''s random cluster ID (cluster-id on /cluster/status); '''' until reported';

ALTER TABLE vms
    ADD COLUMN IF NOT EXISTS uid TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS rtime BIGINT NOT NULL DEFAULT 0;
COMMENT ON COLUMN vms.uid IS 'The guest''s uid in its config''s meta (Proxmox VE 9.3); '''' when not reported';
COMMENT ON COLUMN vms.rtime IS 'When the guest got its uid in this cluster, ms since the epoch; 0 when not reported';
