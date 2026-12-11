UPDATE permissions
SET description = 'Manage Ceph pools and OSD lifecycle'
WHERE action = 'manage' AND resource = 'ceph';
