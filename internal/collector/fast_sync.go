package collector

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"sync"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// fastSyncTimeout bounds one cluster's resource pass — a single HTTP call
// plus a handful of small queries. Generous; the point is that a wedged
// connection can't pin the goroutine across many ticks.
const fastSyncTimeout = 30 * time.Second

// unknownStatusGrace is how long a guest must be listed "unknown", on a node
// that is not offline, before the fast sync writes it (see
// syncClusterResources): a few of pvestatd's 10-second cycles.
const unknownStatusGrace = time.Minute

// SyncAllResources runs one lightweight inventory pass over every active
// cluster: a single GET /cluster/resources per cluster, diffed against the
// DB, with the same events the full sync publishes. It is the fast half of
// the fast/slow collector split — guest existence, placement, status, and
// identity converge within one fast tick (seconds), while the heavy
// per-node enrichment (metrics, hardware, Ceph, tasks) stays on the slow
// SyncAll cadence and OS detection on its own loop (SyncAllGuestOSTypes).
//
// Re-entrancy-guarded per cluster: a cluster whose last pass is still running
// is skipped, the others are not, so the caller can start a pass every tick
// without waiting for this one and a cluster that hangs holds back only itself.
func (s *Syncer) SyncAllResources(ctx context.Context) {
	// Callers run it in a goroutine of its own, so nothing above would catch it.
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("fast sync pass panicked", "panic", r)
		}
	}()
	clusters, err := s.queries.ListActiveClusters(ctx)
	if err != nil {
		s.logger.Warn("fast sync: failed to list active clusters", "error", err)
		return
	}

	var wg sync.WaitGroup
	for _, cluster := range clusters {
		if _, running := s.fastSyncInFlight.LoadOrStore(cluster.ID, struct{}{}); running {
			s.timings.Skipped(fastSyncWork, cluster.Name)
			continue
		}
		wg.Add(1)
		go func(cluster db.Cluster) {
			defer wg.Done()
			defer s.fastSyncInFlight.Delete(cluster.ID)
			started, failed := time.Now(), true
			defer func() { s.timings.Pass(fastSyncWork, cluster.Name, time.Since(started), failed) }()
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("fast sync panicked",
						"cluster_id", cluster.ID, "panic", r)
				}
			}()
			syncCtx, cancel := context.WithTimeout(ctx, fastSyncTimeout)
			defer cancel()
			if err := s.syncClusterResources(syncCtx, cluster); err != nil {
				// Debug, not Warn: this fires every few seconds and the slow
				// loop already reports cluster reachability problems loudly.
				s.logger.Debug("fast sync failed",
					"cluster_id", cluster.ID, "error", err)
				return
			}
			failed = false
		}(cluster)
	}
	wg.Wait()
}

// syncClusterResources diffs one cluster's config-level inventory against
// the DB and converges it: guests are upserted only when a visible field
// changed, guests absent from the cluster configuration are deleted
// immediately (no grace — /cluster/resources has no migration-cutover blind
// spot), and node status flips are applied. Publishes the same event kinds
// the full sync does, so the frontend needs nothing new.
func (s *Syncer) syncClusterResources(ctx context.Context, cluster db.Cluster) error {
	client, err := s.proxmoxClient(ctx, cluster)
	if err != nil {
		return fmt.Errorf("build client: %w", err)
	}

	resources, err := client.GetClusterResources(ctx, "")
	if err != nil {
		// This pass runs the most often, so it meets a refused certificate first, and the
		// client cache keeps the next ones off the endpoint for a minute.
		s.noteCertificate(ctx, cluster, err)
		return fmt.Errorf("get cluster resources: %w", err)
	}

	guests := make(map[int32]proxmox.ClusterResource)
	nodeStatus := make(map[string]string)
	for _, r := range resources {
		switch r.Type {
		case "qemu", "lxc":
			if r.VMID > 0 {
				guests[safeconv.Int32(r.VMID)] = r
			}
		case "node":
			nodeStatus[r.Node] = r.Status
		}
	}
	// A resources payload that lists no nodes is malformed or truncated — a
	// healthy cluster always reports its members. Bail before treating it as
	// authoritative; acting on it could wipe the guest inventory.
	if len(nodeStatus) == 0 {
		return fmt.Errorf("cluster resources returned no node entries")
	}

	inventoryChanged := false

	// Node status flips. Rowcount-guarded UPDATE: unchanged nodes cost no
	// write and report no change.
	for name, status := range nodeStatus {
		changed, updErr := s.queries.UpdateNodeStatusFast(ctx, db.UpdateNodeStatusFastParams{
			ClusterID: cluster.ID,
			Name:      name,
			Status:    status,
		})
		if updErr != nil {
			s.logger.Warn("fast sync: node status update failed",
				"cluster_id", cluster.ID, "node", name, "error", updErr)
			continue
		}
		if changed > 0 {
			s.logger.Info("node status changed (fast sync)",
				"cluster_id", cluster.ID, "node", name, "new_status", status)
			inventoryChanged = true
		}
	}

	// Guest diff. Upsert only rows with a visible change so a quiet tick
	// costs three SELECTs and nothing else.
	known := make(map[int32]db.ListVMStatusesByClusterRow)
	if rows, listErr := s.queries.ListVMStatusesByCluster(ctx, cluster.ID); listErr == nil {
		for _, r := range rows {
			known[r.Vmid] = r
		}
	} else {
		return fmt.Errorf("snapshot vms: %w", listErr)
	}

	nodeIDByName := make(map[string]uuid.UUID)
	if nodes, listErr := s.queries.ListNodesByCluster(ctx, cluster.ID); listErr == nil {
		for _, n := range nodes {
			nodeIDByName[n.Name] = n.ID
		}
	} else {
		return fmt.Errorf("snapshot nodes: %w", listErr)
	}

	// What /cluster/resources said about each guest's status on the previous
	// tick. That listing is pvestatd's view, refreshed every 10 seconds, while
	// the slow pass reads the node's own live guest list and the task watcher
	// writes the state a finished task leaves — both newer. So a row that
	// differs from the listing while the listing says what it said last tick
	// holds the newer reading, and writing the listing back would flip the
	// guest to a state it has already left: on screen for a few seconds, and
	// for good in its History (guest_status_changes, migrations/000115). The
	// listing's status is adopted only when it CHANGED, or on the first tick,
	// which has nothing to compare; the slow pass corrects anything else
	// within one pass. The listing's raw status is what is remembered: it is
	// a VM's QEMU run state, so the rule covers vms.run_state too, and a VM
	// whose halted state the slow pass saw first keeps it while the listing
	// still says "running".
	lastStatus, _ := s.resourceStatus.Load(cluster.ID)
	prevStatus, _ := lastStatus.(map[int32]string)
	seenStatus := make(map[int32]string, len(guests))
	defer s.resourceStatus.Store(cluster.ID, seenStatus)
	lastUnknown, _ := s.resourceUnknownSince.Load(cluster.ID)
	prevUnknownSince, _ := lastUnknown.(map[int32]time.Time)
	unknownSince := make(map[int32]time.Time)
	defer s.resourceUnknownSince.Store(cluster.ID, unknownSince)
	now := time.Now()
	if s.syncGuestIdentities(ctx, cluster.ID, guests, maps.Values(known)) {
		inventoryChanged = true
	}

	for vmid, r := range guests {
		old, exists := known[vmid]
		status, runState := r.GuestStatus(), r.RunState()
		// Remembered once the row agrees with it, below: a write that fails
		// must see the change again next tick, or it is never retried.
		listedStatus := r.Status
		if was, seen := prevStatus[vmid]; seen {
			seenStatus[vmid] = was
		}
		// A guest pvestatd has not reported yet — one just created, cloned,
		// restored or imported — is listed "unknown", with no name and no sizes
		// (extract_vm_stats in PVE/API2Tools.pm), and so is every guest for a
		// cycle after pve-cluster restarts on the node asked. Neither is a
		// state of the guest's: written, it would record a change to "unknown"
		// and back that never happened. So "unknown" is written only once it
		// has lasted unknownStatusGrace — when nothing has reported the guest
		// for that long, which is the truth — or at once on a node the listing
		// calls offline.
		if status == "unknown" && nodeStatus[r.Node] != "offline" {
			since, listed := prevUnknownSince[vmid]
			if !listed {
				since = now
			}
			unknownSince[vmid] = since
			if now.Sub(since) < unknownStatusGrace {
				continue
			}
		}
		nodeID, nodeKnown := nodeIDByName[r.Node]
		if !nodeKnown {
			// Brand-new node the slow loop hasn't registered yet; it owns
			// node-row creation (full hardware detail). Skip until then.
			continue
		}
		name, isTemplate := r.Name, r.Template > 0
		// The "unknown" entry has no uptime or template flag either: all of
		// that comes from pvestatd's report. Its node, pool, tags and HA state
		// come from the cluster's configuration and stay right while the node
		// is down, when an HA guest's state goes on to "fence" and "recovery".
		// So a row keeps its name, sizes and template flag from its last
		// report (UpdateUnreportedVM), though not its uptime, a reading that
		// stops being true. The check below compares what that write leaves,
		// or every tick would write the row again. A guest first listed this
		// way has nothing to keep and is inserted as listed: it is in the
		// cluster's configuration, and leaving it out would hide what a down
		// node holds.
		unreported := exists && listedStatus == "unknown"
		if unreported {
			name, isTemplate = old.Name, old.Template
		}
		if was, seen := prevStatus[vmid]; exists && seen && was == listedStatus {
			status, runState = old.Status, old.RunState
		}
		if exists &&
			old.Status == status &&
			old.NodeID == nodeID &&
			old.Name == name &&
			old.Template == isTemplate &&
			old.Type == r.Type && // a VMID recreated as the other kind
			old.Pool == r.Pool &&
			old.HaState == r.HAState &&
			old.Tags == r.Tags &&
			old.LockState == r.Lock &&
			old.RunState == runState {
			seenStatus[vmid] = listedStatus
			continue
		}
		var writeErr error
		if unreported {
			writeErr = s.queries.UpdateUnreportedVM(ctx, db.UpdateUnreportedVMParams{
				ID:      old.ID,
				NodeID:  nodeID,
				Status:  status,
				Tags:    r.Tags,
				HaState: r.HAState,
				Pool:    r.Pool,
				// The lock is the guest's config lock, which the listing
				// reads from pmxcfs (get_guest_config_properties), as the
				// slow pass's node list does.
				LockState: r.Lock,
				RunState:  runState,
				Type:      r.Type,
			})
		} else {
			var written db.Vm
			written, writeErr = s.queries.UpsertVM(ctx, db.UpsertVMParams{
				ClusterID: cluster.ID,
				NodeID:    nodeID,
				Vmid:      vmid,
				Name:      r.Name,
				Type:      r.Type,
				Status:    status,
				CpuCount:  safeconv.Int32(int(r.MaxCPU)),
				MemTotal:  r.MaxMem,
				DiskTotal: r.MaxDisk,
				Uptime:    r.Uptime,
				Template:  isTemplate,
				Tags:      r.Tags,
				HaState:   r.HAState,
				Pool:      r.Pool,
				LockState: r.Lock,
				RunState:  runState,
			})
			// What the row holds now: a suspended container listed stopped
			// keeps "suspended" (UpsertVM), which is no change.
			if writeErr == nil {
				status = written.Status
			}
		}
		if writeErr != nil {
			s.logger.Warn("fast sync: guest write failed",
				"cluster_id", cluster.ID, "vmid", vmid, "error", writeErr)
			continue
		}
		seenStatus[vmid] = listedStatus
		inventoryChanged = true
		if exists && (old.Status != status || old.RunState != runState) && s.eventPub != nil {
			s.logger.Info("VM status changed (fast sync)",
				"vmid", vmid,
				"old_status", old.Status,
				"new_status", status,
				"run_state", runState,
				"cluster_id", cluster.ID,
			)
			s.eventPub.ClusterEvent(ctx, cluster.ID.String(),
				events.KindVMStateChange, "vm", old.ID.String(), "status_sync")
		}
	}

	// Deletions: anything the cluster configuration no longer lists is gone
	// for real — destroyed guests leave the tree within one fast tick
	// instead of after the slow loop's grace window.
	vmids := make([]int32, 0, len(guests))
	for vmid := range guests {
		vmids = append(vmids, vmid)
	}
	removed, delErr := s.queries.DeleteVMsAbsentFromCluster(ctx, db.DeleteVMsAbsentFromClusterParams{
		ClusterID: cluster.ID,
		Vmids:     vmids,
	})
	if delErr != nil {
		s.logger.Warn("fast sync: stale guest delete failed",
			"cluster_id", cluster.ID, "error", delErr)
	} else if removed > 0 {
		s.logger.Info("guests removed from cluster config (fast sync)",
			"cluster_id", cluster.ID, "count", removed)
		inventoryChanged = true
	}

	if inventoryChanged && s.eventPub != nil {
		s.eventPub.ClusterEvent(ctx, cluster.ID.String(),
			events.KindInventoryChange, "cluster", cluster.ID.String(), "resource_sync")
	}
	return nil
}

// syncGuestIdentities writes the uid, rtime and lock of each guest as one listing of the cluster has
// them, and reports whether a row changed. Both passes call it: the fast one can be off.
//
// They come from the guest's config, as its tags do, so a guest the listing cannot report has them too.
// None is written as well, from a listing that carries some guest's uid: an older node's config write
// drops them (GuestIdentity.pm). A listing without any says nothing of the identities, and clears none: a
// node older than pve-manager 9.2.33 lists no uid, be it the API URL's in a half-upgraded cluster or one
// failed over to. A guest first listed now has no row yet and gets them next time.
func (s *Syncer) syncGuestIdentities(ctx context.Context, clusterID uuid.UUID, guests map[int32]proxmox.ClusterResource, known iter.Seq[db.ListVMStatusesByClusterRow]) (changed bool) {
	listsIdentities := false
	for _, r := range guests {
		listsIdentities = listsIdentities || r.UID != ""
	}
	for old := range known {
		r, listed := guests[old.Vmid]
		uid, rtime := r.UID, r.RTime
		if uid == "" && !listsIdentities {
			uid, rtime = old.Uid, old.Rtime
		}
		if !listed || old.Uid == uid && old.Rtime == rtime && old.LockState == r.Lock {
			continue
		}
		written, err := s.queries.SetVMIdentity(ctx, db.SetVMIdentityParams{
			ClusterID: clusterID, Vmid: old.Vmid, Uid: uid, Rtime: rtime, LockState: r.Lock,
		})
		if err != nil {
			s.logger.Warn("guest identity write failed", "cluster_id", clusterID, "vmid", old.Vmid, "error", err)
		} else if written > 0 {
			changed = true
		}
	}
	return changed
}
