ALTER TABLE clusters DROP COLUMN IF EXISTS certificate_error;
ALTER TABLE pbs_servers DROP COLUMN IF EXISTS served_fingerprint;
