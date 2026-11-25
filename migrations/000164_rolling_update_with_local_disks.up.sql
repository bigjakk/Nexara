-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Adds one column with a default, so PostgreSQL fills every existing row itself
-- and nothing is rewritten by hand.
--
-- with_local_disks: a drained job's migrations of VMs send with-local-disks, so
-- a running VM whose disks are on local storage moves them to the target node,
-- as Proxmox's bulk migrate does with "Allow local disk migration" ticked.
-- Without it Proxmox refuses to live-migrate such a VM ("can't live migrate
-- attached local disks without with-local-disks option"), which failed the node.
-- Off, such a VM fails as before and the job's pre-flight names it.
--
-- A job pending or running across this upgrade gets true, so a node it drains
-- from then on moves its VMs' local disks instead of failing on the first one.
ALTER TABLE rolling_update_jobs
    ADD COLUMN IF NOT EXISTS with_local_disks BOOLEAN NOT NULL DEFAULT true;
