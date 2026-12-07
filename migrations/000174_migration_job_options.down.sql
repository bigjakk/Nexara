ALTER TABLE migration_jobs
    DROP COLUMN IF EXISTS restart_timeout,
    DROP COLUMN IF EXISTS skip_config_check,
    DROP COLUMN IF EXISTS with_conntrack_state;
