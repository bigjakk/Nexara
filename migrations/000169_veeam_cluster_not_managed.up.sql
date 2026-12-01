-- Automatic in-place upgrade — no manual steps, no operator action required.
-- One new column with a default: every existing row reads false, as before.
--
-- A Veeam server can protect a Proxmox cluster this install does not manage
-- (another Nexara's, or none). The operator can say so, which stops the
-- Clusters tab asking for a mapping. The row stays unmapped, so its backups
-- stay visible to global view:veeam holders only, exactly as before.
ALTER TABLE veeam_clusters ADD COLUMN IF NOT EXISTS not_managed BOOLEAN NOT NULL DEFAULT false;

COMMENT ON COLUMN veeam_clusters.not_managed IS 'The operator said this install does not manage this Veeam cluster. Only ever true on an unmapped real row (SetVeeamClusterCluster clears it on a mapping and never sets it on a placeholder); it changes nothing but whether the mapping UI asks for a mapping';
