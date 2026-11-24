package backupjobs

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// stubClient answers a read from jobs and guests, counts the job-list reads,
// and when gate is set holds each one until it is closed, saying so on entered.
type stubClient struct {
	mu      sync.Mutex
	jobs    []proxmox.BackupJob
	guests  map[string][]int
	fail    error
	reads   int
	gate    chan struct{}
	entered chan struct{}
}

func (s *stubClient) ListBackupJobs(context.Context) ([]proxmox.BackupJob, error) {
	s.mu.Lock()
	s.reads++
	gate, entered, fail := s.gate, s.entered, s.fail
	s.mu.Unlock()
	if gate != nil {
		entered <- struct{}{}
		<-gate
	}
	return s.jobs, fail
}

func (s *stubClient) BackupJobGuests(_ context.Context, id string) ([]proxmox.BackupJobGuest, error) {
	out := make([]proxmox.BackupJobGuest, 0, len(s.guests[id]))
	for _, v := range s.guests[id] {
		out = append(out, proxmox.BackupJobGuest{VMID: proxmox.FlexInt(v), Type: "qemu"})
	}
	return out, nil
}

func (s *stubClient) readCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

func job(id string, enabled *int) proxmox.BackupJob {
	return proxmox.BackupJob{ID: id, Enabled: enabled}
}

func threeJobs() *stubClient {
	off, on := 0, 1
	return &stubClient{
		jobs:   []proxmox.BackupJob{job("backup-a", nil), job("backup-b", &off), job("backup-c", &on)},
		guests: map[string][]int{"backup-a": {101}, "backup-b": {102}, "backup-c": {101, 103}},
	}
}

// A job that never set enabled runs, as Proxmox treats it; a guest only a
// disabled job covers is in no job that runs.
func TestMembership(t *testing.T) {
	t.Parallel()
	m, err := Read(context.Background(), threeJobs())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	for _, tc := range []struct {
		vmid    int
		jobs    []string
		enabled bool
	}{
		{101, []string{"backup-a", "backup-c"}, true},
		{102, []string{"backup-b"}, false},
		{103, []string{"backup-c"}, true},
		{104, []string{}, false},
	} {
		jobs := m.JobsOf(tc.vmid)
		got := make([]string, 0, len(jobs))
		for _, j := range jobs {
			got = append(got, j.ID)
		}
		if !slices.Equal(got, tc.jobs) {
			t.Errorf("JobsOf(%d) = %v, want %v", tc.vmid, got, tc.jobs)
		}
		if in := m.InEnabledJob(tc.vmid); in != tc.enabled {
			t.Errorf("InEnabledJob(%d) = %v, want %v", tc.vmid, in, tc.enabled)
		}
	}
}

// A fresh answer is served as it is, an older one while a read replaces it
// (up to maxStale, and past a failed read), none after a Forget; callers asking
// during a read share it, one who stops waiting gets its context's error, and a
// read that began before a Forget is not kept.
func TestCache(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 1, 0, 0, 0, time.UTC)
	cache := NewCache(DefaultTTL)
	cache.now = func() time.Time { return now }
	stored := make(chan struct{}, 8)
	cache.onStore = func() { stored <- struct{}{} }
	cluster := uuid.New()
	client := threeJobs()
	get := func(ctx context.Context) (Membership, error) { return cache.Get(ctx, cluster, client) }
	bg := context.Background()
	hold := func() {
		client.mu.Lock()
		client.gate, client.entered = make(chan struct{}), make(chan struct{}, 1)
		client.mu.Unlock()
	}
	step := func(name string, wantReads int) {
		t.Helper()
		if got := client.readCount(); got != wantReads {
			t.Fatalf("%s: %d reads, want %d", name, got, wantReads)
		}
	}

	_, _ = get(bg)
	<-stored
	_, _ = get(bg)
	step("fresh", 1)

	// Past the TTL the old answer comes at once while a read replaces it (the
	// deadline only turns a caller left waiting into a failure, not a hang).
	hold()
	now = now.Add(DefaultTTL)
	atOnce, stop := context.WithTimeout(bg, 30*time.Second)
	defer stop()
	if m, err := get(atOnce); err != nil || len(m.Jobs) != 3 {
		t.Fatalf("a stale answer: %d jobs, %v; want the old answer at once", len(m.Jobs), err)
	}
	<-client.entered
	close(client.gate)
	<-stored
	_, _ = get(bg)
	step("the read that replaced it is fresh", 2)

	// After a Forget there is no old answer: a caller waits for the read, and
	// one who stops waiting gets its context's error while the read goes on.
	cache.Forget(cluster)
	hold()
	waiting := make(chan error, 1)
	go func() { _, err := get(bg); waiting <- err }()
	<-client.entered
	gone, cancel := context.WithCancel(bg)
	cancel()
	if _, err := get(gone); !errors.Is(err, context.Canceled) {
		t.Fatalf("a caller whose context ended got %v, want context.Canceled", err)
	}
	close(client.gate)
	if err := <-waiting; err != nil {
		t.Fatalf("the waiting caller: %v", err)
	}
	<-stored
	_, _ = get(bg)
	step("callers during a read share it", 3)

	// A read that began before a Forget answers its callers but is not kept.
	hold()
	cache.Forget(cluster)
	go func() { _, err := get(bg); waiting <- err }()
	<-client.entered
	cache.Forget(cluster)
	close(client.gate)
	<-waiting
	<-stored
	client.mu.Lock()
	client.gate = nil
	client.mu.Unlock()
	_, _ = get(bg)
	<-stored
	step("a read from before a Forget is not kept", 5)

	// A failed read stands for failureTTL; the old answer is served past it
	// until maxStale, then the failure is.
	client.mu.Lock()
	client.fail = errors.New("no answer")
	client.mu.Unlock()
	now = now.Add(DefaultTTL)
	if m, _ := get(bg); len(m.Jobs) != 3 {
		t.Fatal("a stale answer was not served while its replacement failed")
	}
	<-stored
	if m, err := get(bg); err != nil || len(m.Jobs) != 3 {
		t.Fatalf("after a failed read: %d jobs, %v; want the old answer", len(m.Jobs), err)
	}
	step("a failure stands for failureTTL", 6)
	now = now.Add(maxStale)
	if _, err := get(bg); err == nil {
		t.Fatal("an answer older than maxStale was served")
	}
	step("past maxStale the cluster is read again", 7)
}
