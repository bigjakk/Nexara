-- Automatic in-place upgrade — no manual steps, no operator action required.
-- A cluster or PBS server whose certificate a trusted CA vouches for is no longer pinned when it is
-- added, so what its pin told Nexara is recorded by the collector instead. '' for every row today; the
-- next pass over each fills in what applies.
ALTER TABLE pbs_servers ADD COLUMN IF NOT EXISTS served_fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE clusters ADD COLUMN IF NOT EXISTS certificate_error TEXT NOT NULL DEFAULT '';
COMMENT ON COLUMN pbs_servers.served_fingerprint IS 'SHA-256 of the certificate the server presented on the last verified connection; ties a Proxmox storage to it';
COMMENT ON COLUMN clusters.certificate_error IS 'Why the certificate at api_url is refused, as last seen; '''' while it is accepted';
