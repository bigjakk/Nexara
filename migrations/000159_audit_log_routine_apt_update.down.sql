-- Puts every package-list refresh recorded from Proxmox back in the Activity feed.
UPDATE audit_log SET routine = false
WHERE source = 'proxmox'
  AND action = 'apt_update'
  AND details->>'task_type' = 'aptupdate'
  AND routine;
