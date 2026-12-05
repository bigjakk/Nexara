package collector

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsJobUPID is a PBS UPID: the worker id is field 8, its colons escaped.
func pbsJobUPID(workerType, workerID string, start int64) string {
	return fmt.Sprintf("UPID:localhost:0000AAAA:0000BBBB:00000001:%08X:%s:%s:root@pam:",
		start, workerType, strings.ReplaceAll(workerID, ":", `\x3a`))
}

// ingestPBSJobTasks records the runs of PBS's own scheduled jobs from one list
// read, in PBS's shape (worker_type, worker_id, user), and skips what Nexara
// started, what is on record and every other worker type.
func TestIngestPBSJobTasks(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	const token = "nexara@pbs!token01"
	task := func(typ, worker, user string, start, end int64, status string) proxmox.PBSTask {
		return proxmox.PBSTask{UPID: pbsJobUPID(typ, worker, start), Type: typ, WorkerID: worker,
			User: user, StartTime: start, EndTime: end, Status: status}
	}
	tests := []struct {
		name        string
		task        proxmox.PBSTask
		recorded    bool
		prevFailed  bool
		wantRow     bool
		wantStatus  string
		wantRoutine bool
		wantDesc    string
	}{
		{name: "a failed scheduled GC is shown", task: task("garbage_collection", "datastore01", "root@pam", now-60, now-30, "tape error"),
			wantRow: true, wantStatus: "failed", wantDesc: "Garbage collection on datastore datastore01"},
		{name: "a failure after a failed run stays routine", task: task("garbage_collection", "datastore01", "root@pam", now-60, now-30, "tape error"),
			prevFailed: true, wantRow: true, wantStatus: "failed", wantRoutine: true, wantDesc: "Garbage collection on datastore datastore01"},
		{name: "an OK verification is routine", task: task("verificationjob", "datastore01:v-01", "root@pam", now-60, now-30, "OK"),
			wantRow: true, wantStatus: "completed", wantRoutine: true, wantDesc: "Verify job v-01"},
		{name: "a running sync job is routine", task: task("syncjob", "remote01:datastore02:datastore01:ns01:s-01", "root@pam", now-60, 0, ""),
			wantRow: true, wantStatus: "running", wantRoutine: true, wantDesc: "Sync job s-01"},
		{name: "a backup is not a job", task: task("backup", "datastore01:vm/100", "root@pam", now-60, now-30, "OK")},
		{name: "Nexara's own token is skipped", task: task("garbage_collection", "datastore01", token, now-60, now-30, "OK")},
		{name: "a recorded UPID is skipped", task: task("garbage_collection", "datastore01", "root@pam", now-60, now-30, "OK"), recorded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mq := &mockQueries{pbsPrevFailed: tt.prevFailed, existingTaskUPIDs: map[string]bool{tt.task.UPID: tt.recorded}}
			s := &Syncer{queries: mq, logger: testLogger()}
			server := db.PbsServer{ID: uuid.New(), TokenID: token}
			s.ingestPBSJobTasks(context.Background(), server, &pbsFakeClient{listed: []proxmox.PBSTask{tt.task}})

			if !tt.wantRow {
				if len(mq.pbsExternal) != 0 || len(mq.auditWithSourceCalls) != 0 {
					t.Fatalf("recorded %v / %v, want nothing", mq.pbsExternal, mq.auditWithSourceCalls)
				}
				return
			}
			if len(mq.pbsExternal) != 1 || len(mq.auditWithSourceCalls) != 1 {
				t.Fatalf("recorded %d rows and %d entries, want one each", len(mq.pbsExternal), len(mq.auditWithSourceCalls))
			}
			row, entry := mq.pbsExternal[0], mq.auditWithSourceCalls[0]
			if row.Status != tt.wantStatus || row.Description != tt.wantDesc || row.PbsServerID.Bytes != server.ID {
				t.Errorf("row = %+v, want %s %q", row, tt.wantStatus, tt.wantDesc)
			}
			if entry.Routine != tt.wantRoutine || entry.Action != "pbs_job_task" || entry.ResourceID != server.ID.String() {
				t.Errorf("entry = %+v, want routine %v", entry, tt.wantRoutine)
			}
		})
	}
}

// The watermark moves only on a read that was recorded: a failed read leaves it
// (the next pass asks again from the same place), a good one advances it to the
// newest start read.
func TestIngestPBSJobTasksWatermark(t *testing.T) {
	t.Parallel()
	start := time.Now().Unix() - 100
	s := &Syncer{queries: &mockQueries{}, logger: testLogger()}
	server := db.PbsServer{ID: uuid.New()}
	listed := []proxmox.PBSTask{{UPID: pbsJobUPID("garbage_collection", "datastore01", start), Type: "garbage_collection",
		WorkerID: "datastore01", User: "root@pam", StartTime: start, EndTime: start + 1, Status: "OK"}}

	s.ingestPBSJobTasks(context.Background(), server, &pbsFakeClient{listed: listed, listErr: errors.New("PBS is down")})
	if _, ok := s.pbsJobTaskSince.Load(server.ID); ok {
		t.Fatal("a failed read advanced the watermark")
	}
	s.ingestPBSJobTasks(context.Background(), server, &pbsFakeClient{listed: listed})
	if got, _ := s.pbsJobTaskSince.Load(server.ID); got != start {
		t.Fatalf("watermark = %v, want %d", got, start)
	}
}
