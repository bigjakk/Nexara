-- Reverse 000168_veeam_platform_placeholders. Deleting the placeholders clears
-- the references to them (ON DELETE SET NULL / CASCADE); veeam_platforms, which
-- they were copied from, was never changed.
DELETE FROM veeam_clusters WHERE is_placeholder;
