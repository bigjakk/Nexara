package collector

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/backuparchive"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The backup archive inventory (pve_backup_archives, migrations/000161) is
// kept by internal/backuparchive. The collector runs its periodic passes and
// asks for an early one when a task that can change a backup storage ends.

// backupStorageTask reports whether a finished task of this worker type can
// have changed what a backup storage holds: a backup, a prune, or a volume
// delete. The collector then re-lists rather than wait out the interval.
func backupStorageTask(workerType string) bool {
	switch workerType {
	case "vzdump", "prunebackups", "imgdel":
		return true
	}
	return false
}

// noteFinishedTask asks for an early archive pass when a task that can change
// a backup storage has finished, and a storage resync of its cluster when one
// can have removed storages. The type is read from the UPID: task_type can hold
// a Nexara label instead (the scheduler's).
func (s *Syncer) noteFinishedTask(clusterID uuid.UUID, upid string) {
	workerType, _, ok := upidTypeAndID(upid)
	if !ok {
		return
	}
	if backupStorageTask(workerType) {
		s.backupArchiveTrigger.TriggerInventory()
	}
	if storageChangingTask(workerType) {
		s.storageResync.add(clusterID)
		s.storageTrigger.TriggerInventory()
	}
}

// SetBackupArchiveTrigger attaches the trigger the archive loop selects on.
// Call it before the collector's loops start.
func (s *Syncer) SetBackupArchiveTrigger(t *InventoryTrigger) {
	s.backupArchiveTrigger = t
}

// SetBackupArchiveInventory attaches the process's archive inventory, which
// an operator's Refresh shares. Without one SyncAllBackupArchives does nothing.
func (s *Syncer) SetBackupArchiveInventory(inv *backuparchive.Inventory) {
	s.backupArchives = inv
}

// SyncAllBackupArchives runs one archive inventory pass over every active
// cluster. Re-entrancy-guarded like SyncAllGuestSnapshots: a call while a pass
// runs is dropped, and the loop serializes ticks and triggers.
func (s *Syncer) SyncAllBackupArchives(ctx context.Context) {
	if s.backupArchives == nil || !s.backupArchiveSyncInFlight.CompareAndSwap(false, true) {
		return
	}
	defer s.backupArchiveSyncInFlight.Store(false)

	clusters, err := s.queries.ListActiveClusters(ctx)
	if err != nil {
		s.logger.Warn("backup archive sync: failed to list active clusters", "error", err)
		return
	}
	var wg sync.WaitGroup
	for _, cluster := range clusters {
		wg.Add(1)
		go func(cluster db.Cluster) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("backup archive sync panicked", "cluster_id", cluster.ID, "panic", r)
				}
			}()
			client, err := s.proxmoxClient(ctx, cluster)
			if err == nil {
				_, err = s.backupArchives.SyncCluster(ctx, client, cluster.ID)
				// The portal's backup facts: this periodic pass only, so an operator's Refresh never waits on
				// the reads and only the collector's leader makes them.
				s.backupArchives.ReadFacts(ctx, client, cluster.ID)
			}
			if err != nil {
				// Debug, not Warn: the slow loop reports reachability loudly.
				s.logger.Debug("backup archive sync failed", "cluster_id", cluster.ID, "error", err)
			}
		}(cluster)
	}
	wg.Wait()
}
