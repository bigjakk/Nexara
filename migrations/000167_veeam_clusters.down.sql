-- Reverse 000167_veeam_clusters. Everything here is derived from Veeam or from
-- veeam_platforms, which this release leaves in place, so the previous release
-- reads its old mapping again.
ALTER TABLE veeam_jobs DROP COLUMN IF EXISTS clusters_unresolved;
ALTER TABLE veeam_jobs DROP COLUMN IF EXISTS last_run_guests;
ALTER TABLE veeam_backups DROP COLUMN IF EXISTS job_veeam_id;
ALTER TABLE veeam_infrastructure DROP COLUMN IF EXISTS veeam_cluster_ref;
DROP INDEX IF EXISTS idx_veeam_backup_objects_veeam_cluster;
ALTER TABLE veeam_backup_objects DROP COLUMN IF EXISTS veeam_cluster_ref;
DROP TABLE IF EXISTS veeam_job_clusters;
DROP TABLE IF EXISTS veeam_inventory_vms;
DROP TABLE IF EXISTS veeam_clusters;
