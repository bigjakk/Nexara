package collector

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// reconcilePBSTasks settles the tasks Nexara started on a PBS server from PBS's
// own status: running stays, a stopped one takes its exit text and PBS's end
// time, and a task PBS no longer holds answers "unknown", stored failed with that
// text. A server that stops answering keeps its tasks running and ends the pass;
// only a refused certificate pin ends one as outcome unknown. "vanished" comes
// only from a read that is refused or malformed, once the task is a day old.
func TestReconcilePBSTasks(t *testing.T) {
	t.Parallel()
	started := time.Now().Add(-time.Hour)
	end := started.Add(10 * time.Minute)
	stopped := func(exit string, endtime int64) pbsFakeTask {
		return pbsFakeTask{status: &proxmox.PBSTaskStatus{Status: "stopped", ExitStatus: exit, EndTime: endtime}}
	}
	type settled struct{ upid, status, exit string }
	// A scheduled job's run: its UPID names the job, as PBS's does.
	job := pbsJobUPID("garbage_collection", "datastore01", started.Unix())
	tests := []struct {
		name       string
		rows       []db.TaskHistory
		tasks      map[string]pbsFakeTask
		want       []settled
		end        time.Time // the first settled row's finish time, when set
		prevFailed bool      // the job's previous run failed
		wantShown  int       // entries put back in Activity
	}{
		{name: "a failed job run is shown in Activity", rows: []db.TaskHistory{{Upid: job, TaskType: "garbage_collection", StartedAt: started}},
			tasks: map[string]pbsFakeTask{job: stopped("tape error", end.Unix())},
			want:  []settled{{job, "failed", "tape error"}}, wantShown: 1},
		{name: "a failed run after a failed run stays routine", rows: []db.TaskHistory{{Upid: job, TaskType: "garbage_collection", StartedAt: started}},
			tasks: map[string]pbsFakeTask{job: stopped("tape error", end.Unix())}, prevFailed: true,
			want: []settled{{job, "failed", "tape error"}}},
		{name: "unknown stays routine", rows: []db.TaskHistory{{Upid: job, TaskType: "garbage_collection", StartedAt: started}},
			tasks: map[string]pbsFakeTask{job: stopped("unknown", 0)},
			want:  []settled{{job, "failed", "unknown"}}},
		{name: "running stays running", rows: []db.TaskHistory{{Upid: "UPID:a", StartedAt: started}},
			tasks: map[string]pbsFakeTask{"UPID:a": {status: &proxmox.PBSTaskStatus{Status: "running"}}}},
		{name: "OK at PBS's own end time", rows: []db.TaskHistory{{Upid: "UPID:a", StartedAt: started}},
			tasks: map[string]pbsFakeTask{"UPID:a": stopped("OK", end.Unix())},
			want:  []settled{{"UPID:a", "completed", "OK"}}, end: end.Truncate(time.Second)},
		{name: "unknown is failed with that text", rows: []db.TaskHistory{{Upid: "UPID:a", StartedAt: started}},
			tasks: map[string]pbsFakeTask{"UPID:a": stopped("unknown", 0)},
			want:  []settled{{"UPID:a", "failed", "unknown"}}},
		{name: "unreadable past the grace is vanished", rows: []db.TaskHistory{{Upid: "UPID:a", StartedAt: time.Now().Add(-25 * time.Hour)}},
			want: []settled{{"UPID:a", "failed", vanishedExitStatus}}},
		{name: "unreadable within the grace waits", rows: []db.TaskHistory{{Upid: "UPID:a", StartedAt: started}}},
		{name: "a server that stopped answering keeps its tasks running, and the pass stops",
			rows: []db.TaskHistory{{Upid: "UPID:a", StartedAt: started}, {Upid: "UPID:b", StartedAt: started}},
			tasks: map[string]pbsFakeTask{
				"UPID:a": {err: fmt.Errorf("%w: dial tcp", proxmox.ErrConnectionFailed)},
				"UPID:b": stopped("OK", 0)}},
		{name: "a refused certificate pin is outcome unknown, and the pass stops",
			rows: []db.TaskHistory{{Upid: "UPID:a", StartedAt: started}, {Upid: "UPID:b", StartedAt: started}},
			tasks: map[string]pbsFakeTask{
				"UPID:a": {err: fmt.Errorf("%w: proxmox: TLS fingerprint mismatch: got AA, want BB", proxmox.ErrConnectionFailed)},
				"UPID:b": stopped("OK", 0)},
			want: []settled{{"UPID:a", "failed", proxmox.PBSOutcomeUnknownExit}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mq := &mockQueries{runningPBS: tt.rows, pbsPrevFailed: tt.prevFailed}
			s := &Syncer{queries: mq, logger: testLogger()}
			s.reconcilePBSTasks(context.Background(), db.PbsServer{ID: uuid.New()}, &pbsFakeClient{tasks: tt.tasks})

			var got []settled
			for _, c := range mq.reconcileCalls {
				got = append(got, settled{c.Upid, c.Status, c.ExitStatus})
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Fatalf("settled %v, want %v", got, tt.want)
			}
			if len(mq.pbsShowFailed) != tt.wantShown {
				t.Errorf("showed %v in Activity, want %d", mq.pbsShowFailed, tt.wantShown)
			}
			if !tt.end.IsZero() && !mq.reconcileCalls[0].FinishedAt.Time.Equal(tt.end) {
				t.Errorf("finished at %v, want PBS's %v", mq.reconcileCalls[0].FinishedAt.Time, tt.end)
			}
		})
	}
}

// A pass that fails never reaches the reconcile. On a certificate that no longer
// matches the pin its running tasks end there as outcome unknown; any other
// failure leaves them running, for PBS's own verdict once it answers, until the
// server's passes have failed for a day in a row (it used to be forever). A task's
// own age counts for nothing: a short drop must not end a long verify.
func TestFailedPassSettlesPBSTasks(t *testing.T) {
	t.Parallel()
	refused := fmt.Errorf("%w: connection refused", proxmox.ErrConnectionFailed)
	for _, tt := range []struct {
		err      error
		down     time.Duration // how long ago the server's first failed pass was
		clean    bool          // and a clean pass came a minute ago
		wantExit string        // "" when the task stays running
	}{
		{fmt.Errorf("%w: proxmox: TLS fingerprint mismatch: got AA, want BB", proxmox.ErrConnectionFailed), 0, false, proxmox.PBSOutcomeUnknownExit},
		{refused, time.Minute, false, ""},
		{errors.New("sync PBS: no answer"), time.Minute, false, ""},
		{refused, 25 * time.Hour, false, vanishedExitStatus},
		{refused, 25 * time.Hour, true, ""},
	} {
		now := time.Now()
		mq := &mockQueries{runningPBS: []db.TaskHistory{{Upid: "UPID:a", StartedAt: now.Add(-30 * time.Hour)}}}
		s := &Syncer{queries: mq, logger: testLogger()}
		server := db.PbsServer{ID: uuid.New()}
		clock := now.Add(-tt.down)
		s.pbsOutages.now = func() time.Time { return clock }
		s.pbsOutages.fail(server.ID)
		s.pbsOutages.told(server.ID, "failed", true) // as pbsSyncFailed does: a clean pass keeps it open
		if tt.clean {
			clock = now.Add(-time.Minute)
			s.pbsOutages.cleared(server.ID)
		}
		clock = now
		s.pbsOutages.fail(server.ID)
		s.settleTasksOfFailedPass(context.Background(), server, tt.err)
		got := ""
		if len(mq.reconcileCalls) == 1 {
			got = mq.reconcileCalls[0].ExitStatus
		}
		if len(mq.reconcileCalls) > 1 || got != tt.wantExit {
			t.Errorf("%v, failing since %s (clean pass between: %v): settled %v, want %q",
				tt.err, tt.down, tt.clean, mq.reconcileCalls, tt.wantExit)
		}
	}
}
