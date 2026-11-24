-- Reverse 000162_veeam_backups. Collected from Veeam, so re-applying
-- repopulates it on the next inventory pass.
DROP TABLE IF EXISTS veeam_backups;
