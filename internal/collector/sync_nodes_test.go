package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

var errNotRead = errors.New("not answered here")

// nodeReadsClient is a cluster of nodes whose every read of a node is answered as onRead says. The
// rest of what a pass asks is not answered.
type nodeReadsClient struct {
	ProxmoxClient
	nodes  []proxmox.NodeListEntry
	onRead func(node, read string) error
}

func (c nodeReadsClient) GetNodes(context.Context) ([]proxmox.NodeListEntry, error) {
	return c.nodes, nil
}

func (c nodeReadsClient) GetVersion(context.Context) (*proxmox.Version, error) {
	return nil, errNotRead
}

func (c nodeReadsClient) GetClusterResources(context.Context, string) ([]proxmox.ClusterResource, error) {
	return nil, errNotRead
}

func (c nodeReadsClient) GetHAManagerStatus(context.Context) (map[string]json.RawMessage, error) {
	return nil, errNotRead
}

func (c nodeReadsClient) GetClusterStatus(context.Context) ([]proxmox.ClusterStatusEntry, error) {
	return nil, errNotRead
}

func (c nodeReadsClient) GetCephStatus(context.Context, string) (*proxmox.CephStatus, error) {
	return nil, proxmox.ErrNotFound
}

func (c nodeReadsClient) GetNodeTasks(context.Context, string, int64, int) ([]proxmox.NodeTask, error) {
	return nil, nil
}

func (c nodeReadsClient) GetNodeStatus(_ context.Context, node string) (*proxmox.NodeStatus, error) {
	return &proxmox.NodeStatus{}, c.onRead(node, "status")
}

func (c nodeReadsClient) GetVMs(_ context.Context, node string) ([]proxmox.VirtualMachine, error) {
	return nil, c.onRead(node, "qemu")
}

func (c nodeReadsClient) GetContainers(_ context.Context, node string) ([]proxmox.Container, error) {
	return nil, c.onRead(node, "lxc")
}

func (c nodeReadsClient) GetStoragePools(_ context.Context, node string) ([]proxmox.StoragePool, error) {
	return nil, c.onRead(node, "storage")
}

func (c nodeReadsClient) GetNodeDNS(_ context.Context, node string) (*proxmox.NodeDNS, error) {
	return &proxmox.NodeDNS{Search: "example.com", DNS1: "192.0.2.53", DNS3: "192.0.2.54"}, c.onRead(node, "dns")
}

func (c nodeReadsClient) GetNodeTime(_ context.Context, node string) (*proxmox.NodeTime, error) {
	return &proxmox.NodeTime{Timezone: "UTC"}, c.onRead(node, "time")
}

func (c nodeReadsClient) GetNodeSubscription(_ context.Context, node string) (*proxmox.NodeSubscription, error) {
	return &proxmox.NodeSubscription{Status: "active", Level: "c"}, c.onRead(node, "subscription")
}

func (c nodeReadsClient) GetNodeDisks(_ context.Context, node string) ([]proxmox.NodeDisk, error) {
	return nil, c.onRead(node, "disks")
}

func (c nodeReadsClient) GetNetworkInterfaces(_ context.Context, node string) ([]proxmox.NetworkInterface, error) {
	return nil, c.onRead(node, "network")
}

func (c nodeReadsClient) GetNodePCIDevices(_ context.Context, node string) ([]proxmox.NodePCIDevice, error) {
	return nil, c.onRead(node, "pci")
}

// Read in turn, the storage lists of four nodes that wait on a dead server outlasted the pass's
// interval. The nodes' guests are still read in turn, which their rates and the History's moves rest
// on; what is slow comes after them, four nodes side by side, each asked one thing at a time.
func TestSyncCluster_ReadsWhatIsSlowSideBySide(t *testing.T) {
	t.Parallel()
	cluster := makeCluster(t, "https://pve.example.com:8006")
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		asked := map[string]bool{}
		client := nodeReadsClient{onRead: func(node, read string) error {
			mu.Lock()
			if asked[node] {
				t.Errorf("%s was asked for its %s while it answered another read", node, read)
			}
			asked[node] = true
			mu.Unlock()
			time.Sleep(time.Second)
			mu.Lock()
			defer mu.Unlock()
			asked[node] = false
			return nil
		}}
		for i := range 9 {
			client.nodes = append(client.nodes, proxmox.NodeListEntry{Node: fmt.Sprintf("pve-%02d", i+1), Status: "online"})
		}
		s := newTestSyncer(newMockQueries())
		s.clientFactory = func(_, _, _, _ string) (ProxmoxClient, error) { return client, nil }
		start := time.Now()
		if _, err := s.SyncCluster(t.Context(), cluster); err != nil {
			t.Fatalf("SyncCluster: %v", err)
		}
		// At a second a read: three of each of the nine nodes in turn, then seven of each in three rounds.
		if took := time.Since(start); took != 48*time.Second {
			t.Errorf("the pass took %s, want 48s", took)
		}
	})
}

// slowReads runs the slow reads of nodes named names, whose rows have the ids they have in ids.
func slowReads(t *testing.T, s *Syncer, client ProxmoxClient, ids map[string]uuid.UUID, hung bool, names ...string) {
	t.Helper()
	nodes := make([]*nodeCollectionResult, 0, len(names))
	for _, name := range names {
		reads := &nodeClient{ProxmoxClient: client}
		if hung {
			reads.unanswered = 1
		}
		nodes = append(nodes, &nodeCollectionResult{Node: ids[name], Name: name, reads: reads})
	}
	s.syncSlowReads(t.Context(), uuid.Nil, nodes)
}

// Each node's slow reads run in a goroutine of their own, where a panic would end the process. The
// other nodes are read to the end, and the read that panicked is not made again before its turn.
func TestSyncSlowReads_APanicIsItsNodesAlone(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	count := map[string]int{}
	client := nodeReadsClient{onRead: func(node, read string) error {
		mu.Lock()
		defer mu.Unlock()
		count[node+" "+read]++
		if node == "pve-01" && read == "disks" {
			panic("a disk like no other")
		}
		return nil
	}}
	s, ids := newTestSyncer(newMockQueries()), map[string]uuid.UUID{"pve-01": uuid.New(), "pve-02": uuid.New()}
	for range 2 {
		slowReads(t, s, client, ids, false, "pve-01", "pve-02")
	}
	if count["pve-01 disks"] != 1 || count["pve-02 pci"] != 1 {
		t.Errorf("read %v; want pve-01's disks once in two passes, and pve-02 to its last read", count)
	}
}

// A node's details are read every nodeDetailsEvery, and its storage list once storageReadShare times
// what the last one took has passed, nodeDetailsEvery at most: a slow list costs the node no more when
// passes keep their interval.
func TestSyncSlowReads_WhatIsDue(t *testing.T) {
	t.Parallel()
	storage := []string{"storage"}
	details := []string{"dns", "time", "subscription", "disks", "network", "pci"}
	synctest.Test(t, func(t *testing.T) {
		var reads []string
		var listTakes time.Duration
		var listErr error
		client := nodeReadsClient{onRead: func(_, read string) error {
			reads = append(reads, read)
			switch read {
			case "storage":
				time.Sleep(listTakes)
				return listErr
			case "time":
				return errNotRead
			}
			return nil
		}}
		mq, ids := newMockQueries(), map[string]uuid.UUID{"pve-01": uuid.New()}
		s := newTestSyncer(mq)
		start := time.Now()
		for _, pass := range []struct {
			at, listTakes time.Duration // seconds
			listErr       error
			hung          bool
			want          []string
		}{
			{at: 0, hung: true}, // asked nothing, and nothing put off
			{at: 10, listTakes: 2, want: slices.Concat(storage, details)},
			{at: 20}, // the list took 2 s: not before 26
			{at: 30, want: storage},
			{at: 40, listTakes: 60, want: storage}, // a quick one is read every pass
			{at: 110},                              // and a very slow one still every nodeDetailsEvery: at 150
			{at: 130, want: details},
			{at: 150, listTakes: 30, listErr: errNotRead, want: storage},
			{at: 200},
			{at: 210, want: storage}, // but one that failed within a minute
		} {
			time.Sleep(time.Until(start.Add(pass.at * time.Second)))
			reads, listTakes, listErr = nil, pass.listTakes*time.Second, pass.listErr
			slowReads(t, s, client, ids, pass.hung, "pve-01")
			if !slices.Equal(reads, pass.want) {
				t.Errorf("the pass at %d s read %v, want %v", pass.at, reads, pass.want)
			}
		}
		// A read that failed, the time zone's here, is not stored as a blank.
		text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
		want := db.UpdateNodeSettingsParams{Name: "pve-01", DnsServers: text("192.0.2.53, 192.0.2.54"),
			DnsSearch: text("example.com"), SubscriptionStatus: text("active"), SubscriptionLevel: text("c")}
		if !slices.Equal(mq.nodeSettings, []db.UpdateNodeSettingsParams{want, want}) {
			t.Errorf("settings stored: %+v, want twice %+v", mq.nodeSettings, want)
		}
	})
}
