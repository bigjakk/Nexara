package proxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestGetReplicationJobsReadsRateAsNumberOrString: Proxmox's section config
// returns the number-typed rate as a JSON number, and one job with a rate limit
// used to fail the decode of the whole list.
func TestGetReplicationJobsReadsRateAsNumberOrString(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[
			{"id":"100-0","type":"local","guest":100,"target":"pve-02","rate":10.5},
			{"id":"101-0","type":"local","guest":101,"target":"pve-02","rate":"20"},
			{"id":"102-0","type":"local","guest":102,"target":"pve-02"}]}`))
	}))
	t.Cleanup(srv.Close)

	jobs, err := newTestClient(t, srv.URL).GetReplicationJobs(context.Background())
	if err != nil {
		t.Fatalf("GetReplicationJobs: %v", err)
	}
	got := make([]string, 0, len(jobs))
	for _, j := range jobs {
		got = append(got, j.ID+"="+j.Rate.String())
	}
	if want := []string{"100-0=10.5", "101-0=20", "102-0="}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("jobs = %v, want %v", got, want)
	}
}

// A job's status read answers its run state as the node list does. The shape is
// PVE/API2/Replication.pm's $job_status_properties: the job's config section,
// extract_job_status's state keys and pid, and ReplicationState.pm's vmtype and
// next_sync.
func TestGetReplicationStatusReadsTheRunState(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/nodes/pve-01/replication/100-1/status" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":"100-1","type":"local","guest":100,"jobnum":1,"target":"pve-02",
			"source":"pve-01","schedule":"*/15","rate":10,"skip-freeze-fs":1,"vmtype":"qemu",
			"last_sync":1764199800,"last_try":1764200700,"fail_count":1,"error":"command 'zfs snapshot' failed",
			"duration":2.546,"next_sync":1764201000,"pid":4242}}`))
	}))
	t.Cleanup(srv.Close)

	got, err := newTestClient(t, srv.URL).GetReplicationStatus(context.Background(), "pve-01", "100-1")
	if err != nil {
		t.Fatalf("GetReplicationStatus: %v", err)
	}
	if !got.StatusKnown || got.PID != 4242 || got.NextSync != 1764201000 || got.Duration != 2.546 ||
		got.VMType != "qemu" || got.JobNum != 1 || got.FailCount != 1 || got.LastTry != 1764200700 ||
		got.Rate.String() != "10" || got.SkipFreezeFS == nil || !bool(*got.SkipFreezeFS) {
		t.Errorf("status = %+v, want Proxmox's run state with status_known", got)
	}
}

func TestMergeReplicationStatus(t *testing.T) {
	t.Parallel()
	cfg := []ReplicationJob{
		{ID: "100-0", Guest: 100, Target: "pve-02"},
		{ID: "101-0", Guest: 101, Target: "pve-02"},
	}
	tests := []struct {
		name      string
		perNode   [][]ReplicationJob
		wantKnown []bool
		wantFails []int
	}{
		{"reported by its node", [][]ReplicationJob{{{ID: "100-0", FailCount: 3, Error: "x", Source: "pve-01"}}, nil}, []bool{true, false}, []int{3, 0}},
		{"node unreadable", [][]ReplicationJob{nil, nil}, []bool{false, false}, []int{0, 0}},
		{"reported by no node", [][]ReplicationJob{{{ID: "999-0", FailCount: 5}}}, []bool{false, false}, []int{0, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := mergeReplicationStatus(cfg, tc.perNode)
			for i, j := range got {
				if j.StatusKnown != tc.wantKnown[i] || j.FailCount != tc.wantFails[i] {
					t.Errorf("job %s: known=%v fails=%d, want known=%v fails=%d", j.ID, j.StatusKnown, j.FailCount, tc.wantKnown[i], tc.wantFails[i])
				}
			}
		})
	}
}

// With no job configured the nodes are not asked: each read takes the cluster's
// replication.cfg lock.
func TestReplicationJobsWithStatusSkipsNodesWithoutJobs(t *testing.T) {
	t.Parallel()
	var nodeReads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api2/json/nodes/") {
			nodeReads.Add(1)
		}
		jsonResponse(w, []ReplicationJob{})
	}))
	t.Cleanup(srv.Close)
	if _, err := newTestClient(t, srv.URL).ReplicationJobsWithStatus(context.Background(), []string{"pve-01"}); err != nil {
		t.Fatal(err)
	}
	if n := nodeReads.Load(); n != 0 {
		t.Errorf("%d node reads with no jobs configured, want 0", n)
	}
}
