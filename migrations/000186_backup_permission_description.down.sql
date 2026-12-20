UPDATE permissions
SET description = 'Create, restore, manage backup jobs'
WHERE action = 'manage' AND resource = 'backup';
