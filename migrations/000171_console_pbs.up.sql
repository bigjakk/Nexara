-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- Adds console:pbs, the permission to open a PBS server's shell (a login
-- prompt on the PBS host, as console:node is on a PVE node). A terminal on
-- the host is a different power from editing PBS's configuration, so it is not
-- implied by manage:pbs or view:pbs.
--
-- Grants are self-resolving: every role that holds console:node (the built-in
-- Admin and Operator and any custom role granted it) receives console:pbs, so
-- the roles that could open a node shell can open a PBS shell and none else.
-- A new permission is cached with the user's others for about 5 minutes, so it
-- reaches a signed-in user within that time.

INSERT INTO permissions (id, action, resource, description) VALUES
    (gen_random_uuid(), 'console', 'pbs', 'Open the PBS host shell (a login prompt on the PBS host)')
ON CONFLICT (action, resource) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT rp.role_id, pbs.id
FROM permissions pbs
JOIN permissions node ON node.action = 'console' AND node.resource = 'node'
JOIN role_permissions rp ON rp.permission_id = node.id
WHERE pbs.action = 'console' AND pbs.resource = 'pbs'
ON CONFLICT DO NOTHING;
