-- Automatic in-place upgrade — no manual steps, no operator action required.
--
-- What a customer did to a machine's people (added, changed or removed one, left, sent an invite again) was filed
-- without the guest's VMID, so the guest's History and the audit log's VMID filter left those rows out. New rows carry
-- it. This gives the old ones the VMID of the machine they name, while that machine is still on the row's cluster (one
-- that has since moved to another cluster has another VMID there). Nothing else in a row changes, none is removed.
--
-- Interrupted, the transaction rolls back, but golang-migrate has already marked
-- 191 dirty: `docker compose run --rm nexara migrate force 190`, then start
-- again (docs/installation.md, "Recovering from a failed upgrade").
UPDATE audit_log a
SET vmid = m.vmid
FROM portal_machines m
WHERE a.resource_type = 'portal_machine' AND a.vmid IS NULL
  AND a.action IN ('portal_member_add', 'portal_member_update', 'portal_member_remove', 'portal_member_leave',
                   'portal_invite_resend')
  AND a.resource_id = m.id::text AND a.cluster_id = m.cluster_id;
