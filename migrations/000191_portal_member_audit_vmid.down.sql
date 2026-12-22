-- The version this returns to lists a machine's people rows in the customer's Activity only while they have no VMID.
UPDATE audit_log
SET vmid = NULL
WHERE resource_type = 'portal_machine' AND vmid IS NOT NULL
  AND action IN ('portal_member_add', 'portal_member_update', 'portal_member_remove', 'portal_member_leave',
                 'portal_invite_resend');
