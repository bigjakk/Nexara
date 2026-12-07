-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Adds three options a migration job passes to Proxmox: how long a container's
-- restart migration waits for it to shut down (restart_timeout, seconds, 0 = leave
-- Proxmox's 180), skip-config-check, and with-conntrack-state. Additive columns
-- with a DEFAULT, so PostgreSQL fills existing rows itself and an existing job
-- behaves as before. Nothing is deleted or rewritten; an interrupted run leaves
-- nothing behind.
ALTER TABLE migration_jobs
    ADD COLUMN IF NOT EXISTS restart_timeout INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS skip_config_check BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS with_conntrack_state BOOLEAN NOT NULL DEFAULT false;
