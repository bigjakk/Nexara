package collector

import (
	"context"
	"sync"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// A destroyed Ceph pool can take its storages with it (remove_storages), which
// the stale prune only notices after staleInventoryGrace. When the task ends, the
// loop in cmd/nexara runs SyncPendingStorageRows through this trigger instead,
// for the task's own cluster.

// storageResyncQueue is the clusters whose finished tasks asked for a resync.
type storageResyncQueue struct {
	mu      sync.Mutex
	pending map[uuid.UUID]bool
}

func (q *storageResyncQueue) add(clusterID uuid.UUID) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		q.pending = map[uuid.UUID]bool{}
	}
	q.pending[clusterID] = true
}

func (q *storageResyncQueue) take() map[uuid.UUID]bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	pending := q.pending
	q.pending = nil
	return pending
}

// SetStorageTrigger attaches the trigger the storage loop selects on. Call it
// before the collector's loops start.
func (s *Syncer) SetStorageTrigger(t *InventoryTrigger) {
	s.storageTrigger = t
}

// storageChangingTask reports whether a finished task of this worker type can
// have removed storages on its own.
func storageChangingTask(workerType string) bool {
	return workerType == "cephdestroypool" || workerType == "cephdestroyfs"
}

// SyncPendingStorageRows drops, on each active cluster a finished task asked for
// (noteFinishedTask), the storage rows a node no longer lists. It reads only the
// storage lists, and a node that does not answer keeps its rows for the stale
// prune.
func (s *Syncer) SyncPendingStorageRows(ctx context.Context) {
	pending := s.storageResync.take()
	if len(pending) == 0 {
		return
	}
	clusters, err := s.queries.ListActiveClusters(ctx)
	if err != nil {
		s.logger.Warn("storage resync: failed to list active clusters", "error", err)
		return
	}
	var wg sync.WaitGroup
	for _, cluster := range clusters {
		if !pending[cluster.ID] {
			continue
		}
		wg.Add(1)
		go func(cluster db.Cluster) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("storage resync panicked", "cluster_id", cluster.ID, "panic", r)
				}
			}()
			client, err := s.proxmoxClient(ctx, cluster)
			if err != nil {
				s.logger.Debug("storage resync failed", "cluster_id", cluster.ID, "error", err)
				return
			}
			s.resyncStorageRows(ctx, client, cluster.ID)
		}(cluster)
	}
	wg.Wait()
}

// resyncStorageRows deletes the cluster's storage rows that the node they belong
// to no longer lists, and tells the browsers when it did.
func (s *Syncer) resyncStorageRows(ctx context.Context, client ProxmoxClient, clusterID uuid.UUID) {
	nodes, err := s.queries.ListNodesByCluster(ctx, clusterID)
	if err != nil {
		return
	}
	pools, err := s.queries.ListStoragePoolsByCluster(ctx, clusterID)
	if err != nil {
		return
	}
	removed := false
	for _, n := range nodes {
		listed, err := client.GetStoragePools(ctx, n.Name)
		if err != nil {
			continue
		}
		present := make(map[string]bool, len(listed))
		for _, p := range listed {
			present[p.Storage] = true
		}
		for _, row := range pools {
			if row.NodeID != n.ID || present[row.Storage] {
				continue
			}
			if err := s.queries.DeleteStoragePool(ctx, row.ID); err != nil {
				s.logger.Warn("storage resync: failed to drop a storage row", "cluster_id", clusterID, "storage", row.Storage, "error", err)
				continue
			}
			removed = true
		}
	}
	if removed && s.eventPub != nil {
		s.eventPub.ClusterEvent(ctx, clusterID.String(), events.KindInventoryChange, "cluster", clusterID.String(), "storage_resync")
	}
}
