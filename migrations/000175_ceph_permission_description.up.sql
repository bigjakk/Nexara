-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Broadens the manage:ceph description, which GET /rbac/permissions returns, to what the permission
-- now covers: pools, OSD actions and the cluster-wide OSD flags. The permission itself is unchanged.

UPDATE permissions
SET description = 'Manage Ceph pools, OSDs and global flags'
WHERE action = 'manage' AND resource = 'ceph';
