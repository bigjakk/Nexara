package collector

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

type storageListClient struct {
	ProxmoxClient
	listed []proxmox.StoragePool
	err    error
}

func (c *storageListClient) GetStoragePools(context.Context, string) ([]proxmox.StoragePool, error) {
	return c.listed, c.err
}

// A finished Ceph pool destroy asks for the storage resync, and the resync drops
// only the rows its node no longer lists.
func TestFinishedPoolDestroyResyncsStorageRows(t *testing.T) {
	t.Parallel()
	cluster, node := uuid.New(), uuid.New()
	gone, kept := uuid.New(), uuid.New()
	mq := newMockQueries()
	mq.nodes = map[string]db.Node{"pve-01": {ID: node, ClusterID: cluster, Name: "pve-01"}}
	mq.storagePools = map[string]db.StoragePool{
		"gone": {ID: gone, ClusterID: cluster, NodeID: node, Storage: "store01"},
		"kept": {ID: kept, ClusterID: cluster, NodeID: node, Storage: "store02"},
	}
	s := newTestSyncer(mq)
	trigger := NewInventoryTrigger()
	s.SetStorageTrigger(trigger)
	s.finalizeTask(context.Background(), db.Cluster{ID: cluster},
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:cephdestroypool:pool01:alice@pve:", "completed", "OK", time.Now())
	select {
	case <-trigger.C():
	default:
		t.Fatal("the finished pool destroy did not ask for a storage resync")
	}
	if !storageChangingTask("cephdestroyfs") {
		t.Error("a CephFS destroy can remove storages too")
	}
	// The resync reads the task's cluster alone, once.
	secret, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	mq.clusters = []db.Cluster{{ID: cluster, ApiUrl: "https://192.0.2.10:8006", TokenSecretEncrypted: secret},
		{ID: uuid.New(), ApiUrl: "https://192.0.2.11:8006", TokenSecretEncrypted: secret}}
	var asked []string
	s.clientFactory = func(apiURL, _, _, _ string) (ProxmoxClient, error) {
		asked = append(asked, apiURL)
		return &storageListClient{listed: []proxmox.StoragePool{{Storage: "store01"}, {Storage: "store02"}}}, nil
	}
	s.SyncPendingStorageRows(context.Background())
	s.SyncPendingStorageRows(context.Background())
	if len(asked) != 1 || asked[0] != "https://192.0.2.10:8006" {
		t.Errorf("resynced through %v, want the pool's own cluster once", asked)
	}
	s.resyncStorageRows(context.Background(), &storageListClient{listed: []proxmox.StoragePool{{Storage: "store02"}}}, cluster)
	if len(mq.deletedStoragePools) != 1 || mq.deletedStoragePools[0] != gone {
		t.Errorf("dropped %v, want only the row the node no longer lists", mq.deletedStoragePools)
	}
	// A node whose list cannot be read keeps its rows.
	mq.deletedStoragePools = nil
	s.resyncStorageRows(context.Background(), &storageListClient{err: errors.New("595 no route to host")}, cluster)
	if len(mq.deletedStoragePools) != 0 {
		t.Errorf("dropped %v after a failed list, want none", mq.deletedStoragePools)
	}
}
