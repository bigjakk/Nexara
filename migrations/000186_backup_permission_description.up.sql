-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Says in the manage:backup description, which GET /rbac/permissions and /rbac/roles/:id return,
-- that a restore over an existing guest also needs delete on the guest's kind (delete:vm or
-- delete:container), as Nexara has required since v1.18.0. The permission itself is unchanged.

UPDATE permissions
SET description = 'Create, restore, manage backup jobs (restoring over an existing guest also needs delete on its kind)'
WHERE action = 'manage' AND resource = 'backup';
