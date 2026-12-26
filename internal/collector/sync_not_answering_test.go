package collector

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// A read the endpoint could not get answered — pveproxy's 595/596, or one sent
// and timed out, in the client's real shape — counts against the node; an
// error answer, a failed dial of the endpoint, or a pass already ending does not.
func TestReadUnanswered(t *testing.T) {
	t.Parallel()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"596 during the request", context.Background(), &proxmox.APIError{StatusCode: 596}, true},
		{"595 while connecting", context.Background(), &proxmox.APIError{StatusCode: 595}, true},
		{"sent and timed out", context.Background(),
			fmt.Errorf("%w: %w: %s", proxmox.ErrConnectionFailed, proxmox.ErrNoAnswerInTime, "context deadline exceeded"), true},
		{"an error answer", context.Background(), &proxmox.APIError{StatusCode: 500}, false},
		{"the endpoint's dial failed", context.Background(), fmt.Errorf("%w: %s", proxmox.ErrConnectionFailed, "dial tcp"), false},
		{"the pass is ending", ended, &proxmox.APIError{StatusCode: 596}, false},
	} {
		if got := readUnanswered(c.ctx, c.err); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// A node is read no further once its first read goes unanswered, or a second
// does after it answered; one slow read of a node that answers is waited for.
func TestNodeClientStopsReadingAHungNode(t *testing.T) {
	t.Parallel()
	hung, answer := &proxmox.APIError{StatusCode: 596}, &proxmox.APIError{StatusCode: 500}
	for _, c := range []struct {
		name    string
		reads   []error
		stopped bool
	}{
		{"its first read unanswered", []error{hung}, true},
		{"one slow read after an answer", []error{nil, hung}, false},
		{"a second unanswered read", []error{nil, hung, nil, hung}, true},
		{"an error answer is an answer", []error{answer, hung}, false},
	} {
		nc := &nodeClient{}
		for _, err := range c.reads {
			_, _ = nodeRead(context.Background(), nc, func() (int, error) { return 0, err })
		}
		sent := false
		_, err := nodeRead(context.Background(), nc, func() (int, error) { sent = true; return 0, nil })
		if sent == c.stopped || errors.Is(err, errNodeNotAnswering) != c.stopped {
			t.Errorf("%s: next read sent %v (%v), want stopped %v", c.name, sent, err, c.stopped)
		}
	}
}

// A pass reads a hung node once and asks it nothing more — not its other
// reads, its tasks, Ceph or replication — and holds the task watermark back
// as for a node that failed to list. One that answers for its guests and hangs
// after them (pve3) is given up on its second unanswered read.
func TestSyncClusterAsksANodeThatStopsAnsweringNothingMore(t *testing.T) {
	t.Parallel()
	var hungReads, lateReads atomic.Int32
	now := time.Now()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{{Node: "pve1", Status: "online"}, {Node: "pve2", Status: "online"},
				{Node: "pve3", Status: "online"}})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, proxmox.NodeStatus{}) },
		"/api2/json/nodes/pve1/qemu":   func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.VirtualMachine{}) },
		"/api2/json/nodes/pve1/lxc":    func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.Container{}) },
		// Ceph's walk goes on past pve1, so only the pass's own skip keeps it off pve2.
		"/api2/json/nodes/pve1/ceph/status": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"data":null,"message":"binary not installed: /usr/bin/ceph-mon"}`))
		},
		"/api2/json/nodes/pve1/tasks": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeTask{{UPID: "UPID:pve1:0000A1B3:00C3D4E6:6742A1B1:qmstart:108:alice@pve:",
				Type: "qmstart", ID: "108", Status: "OK", StartTime: now.Add(-time.Minute).Unix(), EndTime: now.Unix()}})
		},
		"/api2/json/cluster/replication": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []map[string]any{{"id": "100-0", "type": "local", "guest": 100, "target": "pve1"}})
		},
		"/api2/json/nodes/pve2/": func(w http.ResponseWriter, _ *http.Request) {
			hungReads.Add(1)
			w.WriteHeader(596)
		},
		"/api2/json/nodes/pve3/status": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, proxmox.NodeStatus{}) },
		"/api2/json/nodes/pve3/qemu":   func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.VirtualMachine{}) },
		"/api2/json/nodes/pve3/lxc":    func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.Container{}) },
		"/api2/json/nodes/pve3/": func(w http.ResponseWriter, _ *http.Request) {
			lateReads.Add(1)
			w.WriteHeader(596)
		},
	})
	defer srv.Close()
	mq := newMockQueries()
	if _, err := newTestSyncer(mq).SyncCluster(context.Background(), makeCluster(t, srv.URL)); err != nil {
		t.Fatalf("SyncCluster: %v", err)
	}
	if n := hungReads.Load(); n != 1 {
		t.Errorf("the hung node was read %d times in the pass, want once", n)
	}
	if n := lateReads.Load(); n != 2 {
		t.Errorf("the node that hung after its guests was read %d more times in the pass, want twice", n)
	}
	if len(mq.upsertTaskSyncCalls) != 0 {
		t.Errorf("the task watermark advanced past a node not listed: %+v", mq.upsertTaskSyncCalls)
	}
	if len(mq.classifyCalls) != 1 || !slices.Equal(mq.classifyCalls[0].ListedNodes, []string{"pve1"}) {
		t.Errorf("classification calls = %+v, want one listing pve1 only", mq.classifyCalls)
	}
}
