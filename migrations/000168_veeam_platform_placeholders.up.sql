-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Carries every existing Veeam attribution over unchanged; nothing is deleted.
--
-- Each veeam_platforms row becomes a placeholder veeam_clusters row with the
-- same mapping (an unmapped platform stays unmapped), and every backup object,
-- worker appliance and job that was attributed through that platform now points
-- at its placeholder. So on the first start after the upgrade every read,
-- correlation, coverage figure, alert and report is exactly what it was.
--
-- The inventory pass then moves rows onto the Veeam clusters it reads from
-- Veeam's inventory, on evidence only (the licence names the guest's cluster,
-- or exactly one cluster's inventory holds its smbios uuid), and deletes a
-- placeholder once nothing points at it. A guest no evidence places — the
-- backup of a machine deleted long ago — stays on its placeholder, attributed
-- as before. A server whose inventory cannot be read keeps working as it did.
--
-- Interrupted: the whole migration is one transaction, so it either ran or did
-- not, and it is safe to run again (ON CONFLICT and IS NULL guards).

INSERT INTO veeam_clusters (veeam_server_id, veeam_ref, is_placeholder, name, cluster_id, last_seen_at)
SELECT p.veeam_server_id, 'platform:' || p.platform_id::text, true, p.display_name, p.cluster_id, p.last_seen_at
FROM veeam_platforms p
ON CONFLICT (veeam_server_id, veeam_ref) DO NOTHING;

UPDATE veeam_backup_objects o
SET veeam_cluster_ref = vc.id
FROM veeam_clusters vc
WHERE vc.veeam_server_id = o.veeam_server_id
  AND vc.veeam_ref = 'platform:' || o.platform_id::text
  AND o.veeam_cluster_ref IS NULL;

-- Workers were matched against every cluster the server had mapped, not one
-- platform's, so they take the placeholder only where it is the server's only
-- one (a single Proxmox plug-in, which is every server observed). The VBR
-- server's own row keeps its across-clusters rule and needs no reference.
UPDATE veeam_infrastructure i
SET veeam_cluster_ref = vc.id
FROM veeam_clusters vc
WHERE vc.veeam_server_id = i.veeam_server_id
  AND vc.is_placeholder
  AND i.role = 'worker'
  AND i.veeam_cluster_ref IS NULL
  AND (SELECT count(*) FROM veeam_clusters x
        WHERE x.veeam_server_id = i.veeam_server_id AND x.is_placeholder) = 1;

INSERT INTO veeam_job_clusters (veeam_server_id, job_veeam_id, veeam_cluster_ref)
SELECT j.veeam_server_id, j.veeam_id, vc.id
FROM veeam_jobs j
JOIN veeam_clusters vc
  ON vc.veeam_server_id = j.veeam_server_id
 AND vc.veeam_ref = 'platform:' || j.platform_id::text
WHERE j.platform_id IS NOT NULL
ON CONFLICT DO NOTHING;
