package collector

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// replFakeClient implements the runtime interface syncReplication asserts on.
type replFakeClient struct {
	ProxmoxClient
	jobs []proxmox.ReplicationJob
	err  error
}

func (c *replFakeClient) ReplicationJobsWithStatus(context.Context, []string) ([]proxmox.ReplicationJob, error) {
	return c.jobs, c.err
}

// Proxmox's /cluster/replication lists configuration only; a job's run state
// (fail_count, error) is reported by the node holding its guest.
func TestSyncReplication(t *testing.T) {
	clusterID := uuid.New()
	mq := &mockQueries{}
	s := &Syncer{queries: mq, logger: testLogger()}

	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/cluster/replication": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []map[string]any{
				{"id": "100-0", "type": "local", "guest": 100, "target": "pve-02"},
				{"id": "101-0", "type": "local", "guest": 101, "target": "pve-03"},
			})
		},
		"/api2/json/nodes/pve-01/replication": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []map[string]any{
				{"id": "100-0", "type": "local", "guest": 100, "source": "pve-01", "fail_count": 3, "error": "connection refused"},
			})
		},
	})
	defer srv.Close()
	client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!t", TokenSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}

	s.syncReplication(context.Background(), client, clusterID, []string{"pve-01"})

	if len(mq.replicationUpserts) != 2 {
		t.Fatalf("got %d upserts, want 2", len(mq.replicationUpserts))
	}
	got := mq.replicationUpserts[0]
	if got.ClusterID != clusterID || got.JobID != "100-0" || got.Guest != 100 ||
		got.FailCount != 3 || got.Error != "connection refused" || got.Node != "pve-01" || !got.StatusKnown {
		t.Errorf("unexpected upsert: %+v", got)
	}
	if unread := mq.replicationUpserts[1]; unread.StatusKnown {
		t.Errorf("a job no node reported must not be written as known: %+v", unread)
	}
	if mq.deleteStaleReplicationCalls != 1 {
		t.Errorf("delete-stale called %d times, want 1", mq.deleteStaleReplicationCalls)
	}
}

func TestSyncReplicationUnsupportedClient(t *testing.T) {
	// A client that doesn't implement ReplicationJobsWithStatus is a safe no-op.
	mq := &mockQueries{}
	s := &Syncer{queries: mq, logger: testLogger()}
	s.syncReplication(context.Background(), &fakeProxmoxClient{}, uuid.New(), nil)
	if len(mq.replicationUpserts) != 0 || mq.deleteStaleReplicationCalls != 0 {
		t.Errorf("expected no-op for a client without ReplicationJobsWithStatus")
	}
}
