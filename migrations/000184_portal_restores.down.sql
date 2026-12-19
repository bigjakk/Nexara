DROP TABLE IF EXISTS portal_restores;
ALTER TABLE portal_machines DROP COLUMN IF EXISTS restore_attention_at;
ALTER TABLE portal_machines DROP COLUMN IF EXISTS restore_limit;
