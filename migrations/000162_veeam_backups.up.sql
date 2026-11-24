-- Automatic in-place upgrade — no manual steps, no operator action required.
-- A new table, filled by the next Veeam inventory pass; nothing existing changes.
--
-- Veeam's backups (GET /api/v1/backups): what one job wrote to one repository.
-- A restore point's backup_id resolves here (a backup object's does not), and
-- that is what says which backup a point sits in. A guest in a backup job and
-- in a backup copy of it has two points per run with the same creation time,
-- told apart only by their backup.
--
-- Every backup is kept, whatever its platform: a backup copy job's backup of
-- Proxmox points reports platformName "CustomPlatform".
CREATE TABLE IF NOT EXISTS veeam_backups (
    veeam_server_id  UUID NOT NULL REFERENCES veeam_servers(id) ON DELETE CASCADE,
    veeam_id         UUID NOT NULL,
    name             TEXT NOT NULL,
    repository_name  TEXT NOT NULL DEFAULT '',
    last_seen_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (veeam_server_id, veeam_id)
);
