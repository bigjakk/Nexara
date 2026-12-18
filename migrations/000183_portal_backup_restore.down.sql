ALTER TABLE pve_backup_listings DROP COLUMN IF EXISTS pbs_server_id;
DROP TABLE IF EXISTS backup_facts;
DROP TABLE IF EXISTS portal_backup_storages;
