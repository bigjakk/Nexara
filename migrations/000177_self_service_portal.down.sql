DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE action = 'manage' AND resource = 'portal');
DELETE FROM permissions WHERE action = 'manage' AND resource = 'portal';

DROP TABLE IF EXISTS account_setup_tokens;
DROP TABLE IF EXISTS portal_snapshots;
DROP TABLE IF EXISTS portal_machine_users;
DROP TABLE IF EXISTS portal_machines;
