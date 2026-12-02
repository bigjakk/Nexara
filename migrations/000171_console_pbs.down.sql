DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE action = 'console' AND resource = 'pbs');
DELETE FROM permissions WHERE action = 'console' AND resource = 'pbs';
