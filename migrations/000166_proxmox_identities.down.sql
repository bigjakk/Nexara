-- Reverse 000166_proxmox_identities. The values are read from Proxmox, so
-- re-applying it repopulates the columns on the collector's next pass.
ALTER TABLE vms
    DROP COLUMN IF EXISTS uid,
    DROP COLUMN IF EXISTS rtime;
ALTER TABLE clusters DROP COLUMN IF EXISTS pve_cluster_id;
