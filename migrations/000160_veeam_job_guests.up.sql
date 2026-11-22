-- How many guests a Proxmox job's last finished run processed, which Nexara
-- counts from that run's task sessions (countJobGuests in
-- internal/collector/veeam_sync.go). Veeam's own objectsCount, kept in
-- objects_count, counts what the job includes, so a job that backs up a
-- resource pool reads 1 whatever the pool holds. NULL until a run is counted;
-- guests_session_id is the run last looked at.
ALTER TABLE veeam_jobs ADD COLUMN IF NOT EXISTS guests_count INTEGER;
ALTER TABLE veeam_jobs ADD COLUMN IF NOT EXISTS guests_session_id UUID;
