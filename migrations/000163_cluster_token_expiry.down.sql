-- Reverse 000163_cluster_token_expiry. The value is read from Proxmox, so
-- re-applying it repopulates the column within the collector's next hour.
ALTER TABLE clusters DROP COLUMN IF EXISTS token_expires_at;
