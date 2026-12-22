-- A write that changes status also records the change in guest_status_changes,
-- by trigger (trg_vms_status_change, migrations/000115), for the guest's
-- History; so does UpdateVMStatus. run_state is QEMU's halted state beside a
-- "running" status (migrations/000143); a change to it alone is not a status
-- change and records nothing there.
-- name: UpsertVM :one
INSERT INTO vms (cluster_id, node_id, vmid, name, type, status, cpu_count, mem_total, disk_total, uptime, template, tags, ha_state, pool, lock_state, run_state, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, now())
ON CONFLICT (cluster_id, vmid) DO UPDATE SET
    node_id = EXCLUDED.node_id,
    name = EXCLUDED.name,
    type = EXCLUDED.type,
    -- Proxmox lists a suspended container as stopped: pct suspend checkpoints it
    -- to its node's disk and stops it (lxc-checkpoint -s), and no status, lock
    -- or config key says so. Its "suspended" is the task watcher's, and holds
    -- while it is listed stopped on that node; a start or resume ends it, a
    -- move leaves the checkpoint behind, and a node out long enough for the
    -- fast pass to write "unknown" (UpdateUnreportedVM) forgets it.
    status = CASE
        WHEN vms.type = 'lxc' AND EXCLUDED.type = 'lxc' AND vms.status = 'suspended'
            AND EXCLUDED.status = 'stopped' AND vms.node_id = EXCLUDED.node_id THEN vms.status
        ELSE EXCLUDED.status
    END,
    cpu_count = EXCLUDED.cpu_count,
    mem_total = EXCLUDED.mem_total,
    disk_total = EXCLUDED.disk_total,
    uptime = EXCLUDED.uptime,
    template = EXCLUDED.template,
    tags = EXCLUDED.tags,
    ha_state = EXCLUDED.ha_state,
    pool = EXCLUDED.pool,
    -- The create lock of a guest being restored says that its uid is a temporary
    -- one, so it ends with that uid, in SetVMIdentity.
    lock_state = CASE
        WHEN vms.lock_state = 'create' AND vms.uid <> '' AND EXCLUDED.lock_state = '' THEN vms.lock_state
        ELSE EXCLUDED.lock_state
    END,
    run_state = EXCLUDED.run_state,
    last_seen_at = now()
RETURNING *;

-- DISCLOSURE, DELIBERATE FOR NOW: the vms table holds both guest kinds, so
-- this returns container rows to a caller holding only view:vm, which is
-- what GET /clusters/:cluster_id/vms is gated on. Not narrowed with
-- `AND type = 'qemu'` because the inventory UI reads this one list and
-- renders both kinds; splitting it is a bigger change than a WHERE clause.
-- MUTATING a container through a /vms/ route is separate and IS gated —
-- see requireGuestKindPerm in internal/api/handlers/vms.go.
-- name: ListVMsByCluster :many
SELECT * FROM vms WHERE cluster_id = $1 ORDER BY vmid;

-- name: ListVMsByNode :many
SELECT * FROM vms WHERE node_id = $1 ORDER BY vmid;

-- name: GetVM :one
SELECT * FROM vms WHERE id = $1;

-- name: GetVMByClusterAndVmid :one
SELECT * FROM vms WHERE cluster_id = $1 AND vmid = $2;

-- name: ListContainersByCluster :many
SELECT * FROM vms WHERE cluster_id = $1 AND type = 'lxc' ORDER BY vmid;

-- name: GetContainer :one
SELECT * FROM vms WHERE id = $1 AND type = 'lxc';

-- Records the change in guest_status_changes too, by trigger (see UpsertVM).
-- The task watcher writes it when a power task ends, which leaves no halted
-- QEMU state behind that it knows of, so it clears run_state; the collector
-- writes the state again if the guest is still halted.
-- name: UpdateVMStatus :exec
UPDATE vms SET status = $2, run_state = '', updated_at = now() WHERE id = $1;

-- UpdateUnreportedVM is the fast sync's UpsertVM for a guest /cluster/resources
-- lists as "unknown": one pvestatd has not reported, as on a node that is down.
-- That entry still carries the node, pool, tags and HA state, which Proxmox
-- reads from the cluster's configuration, but no name, sizes, uptime or
-- template flag, which come only from pvestatd's report (extract_vm_stats in
-- PVE/API2Tools.pm). So the row keeps its name, sizes and template flag. Not
-- its uptime: that is a reading, and it stops being true, so writing "unknown"
-- clears it. A write that carries the row's own status (the fast sync keeps it
-- while the listing repeats itself) keeps the uptime that went with it. Sets
-- last_seen_at as UpsertVM does, and records the change in
-- guest_status_changes too, by trigger. The lock is written like the tags: it
-- comes from the guest's configuration, not from pvestatd.
-- name: UpdateUnreportedVM :exec
-- type too: the listing names the kind even for a guest it cannot report, and a
-- VMID recreated as the other kind must not keep the old one.
UPDATE vms SET node_id = $2, status = $3, tags = $4, ha_state = $5, pool = $6, lock_state = $7, run_state = $8,
    type = $9, uptime = CASE WHEN $3 = 'unknown' THEN 0 ELSE uptime END, last_seen_at = now()
WHERE id = $1;

-- name: SetVMOSType :exec
UPDATE vms SET ostype = $2, updated_at = now() WHERE id = $1;

-- name: SetVMConfigOSType :exec
UPDATE vms SET config_ostype = $2, updated_at = now() WHERE id = $1;

-- ListVMStatusesByCluster feeds the collector's pre/post-sync inventory diff.
-- Every column here is compared across a sync pass to decide whether to
-- publish an inventory_change event, so external edits (Proxmox UI, qm/pct)
-- become visible to the frontend within one tick.
-- name: ListVMStatusesByCluster :many
SELECT id, vmid, node_id, status, name, template, pool, ha_state, tags, lock_state, run_state, type, uid, rtime
FROM vms WHERE cluster_id = $1;

-- SetVMIdentity records a guest's uid and rtime as /cluster/resources lists
-- them (Proxmox VE 9.3's guest identity, the members of its config's meta),
-- none included: a node older than pve-manager 9.2.33 drops meta on its next
-- write of the config (PVE/GuestIdentity.pm). Only on a change, as the
-- updated_at trigger fires on any write. UpsertVM never writes them: a node's
-- guest list carries no uid. The lock listed beside them goes with them: with
-- create, the uid is not the guest's own yet (portal.Decide).
-- name: SetVMIdentity :execrows
UPDATE vms SET uid = $3, rtime = $4, lock_state = $5
WHERE cluster_id = $1 AND vmid = $2 AND (uid, rtime, lock_state) IS DISTINCT FROM ($3, $4, $5);

-- name: ListAllVMs :many
SELECT v.*, c.name AS cluster_name
FROM vms v
JOIN clusters c ON c.id = v.cluster_id
WHERE v.template = false
ORDER BY v.name;

-- name: UpdateVMPool :exec
UPDATE vms SET pool = $2 WHERE id = $1;

-- name: DeleteStaleVMs :exec
DELETE FROM vms WHERE cluster_id = $1 AND last_seen_at < $2;

-- name: DeleteStaleVMsForNodes :execrows
-- Prunes VMs only on nodes that synced successfully this cycle, and only once a
-- VM has been unseen for longer than the grace window. Both guards matter:
--   * node scoping stops a transient per-node Proxmox API failure from wiping
--     that node's inventory;
--   * the grace window (evaluated entirely on the DB clock via now()) stops a
--     momentary non-observation — e.g. the cutover instant of a live migration,
--     when Proxmox briefly lists the guest on neither source nor destination —
--     from deleting and re-inserting the row. That churn would mint a fresh
--     vms.id and, before migration 000068, silently dropped folder memberships.
--     Driving both sides from now() also avoids mixing the app and DB clocks.
DELETE FROM vms
WHERE cluster_id = $1
  AND last_seen_at < now() - make_interval(secs => @grace_seconds::int)
  AND node_id = ANY(@node_ids::uuid[]);

-- DeleteVMsAbsentFromCluster removes guests that are no longer present in the
-- cluster configuration. The fast resource-sync loop feeds this from
-- GET /cluster/resources, which is config-authoritative: a guest stays listed
-- there throughout live migrations and HA recovery and disappears only when it
-- is actually destroyed — so unlike the per-node listing path there is no
-- transient-blip churn risk and no grace window is needed. An empty vmid list
-- is valid (a genuinely empty cluster prunes everything); callers must verify
-- the resources payload was well-formed before treating it as authoritative.
-- name: DeleteVMsAbsentFromCluster :execrows
DELETE FROM vms
WHERE cluster_id = $1
  AND NOT (vmid = ANY(@vmids::int[]));
