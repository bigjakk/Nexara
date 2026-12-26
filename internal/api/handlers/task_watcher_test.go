package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

type recordingStatusWriter struct{ writes []db.UpdateVMStatusParams }

func (w *recordingStatusWriter) UpdateVMStatus(_ context.Context, a db.UpdateVMStatusParams) error {
	w.writes = append(w.writes, a)
	return nil
}

// An HA-managed guest's power task only asks the HA stack, which acts 10 to 20
// seconds later: the watcher must not write the status the action expects.
func TestWatcherLeavesAnHAManagedGuestsStatusToTheCollector(t *testing.T) {
	t.Parallel()
	const (
		qmstart = "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:qmstart:100:root@pam:"
		hastart = "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:hastart:100:root@pam:"
	)
	tests := []struct {
		name      string
		upid      string
		haManaged bool
		wantWrite bool
	}{
		{"not HA-managed", qmstart, false, true},
		{"HA-managed guest", qmstart, true, false},
		{"an HA task for a row not yet marked", hastart, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &recordingStatusWriter{}
			if err := recordWatchedOutcome(context.Background(), w, uuid.New(), tc.upid, "start", "running", tc.haManaged); err != nil {
				t.Fatal(err)
			}
			if got := len(w.writes) == 1; got != tc.wantWrite {
				t.Errorf("wrote the expected status = %v (%v), want %v", got, w.writes, tc.wantWrite)
			}
		})
	}
}

type endedTask struct {
	exit string
	err  error
}

func (e endedTask) GetTaskStatus(context.Context, string, string) (*proxmox.TaskStatus, error) {
	return &proxmox.TaskStatus{Status: "stopped", ExitStatus: e.exit}, e.err
}

// A guest that started with a warning has started: its task is no failure.
func TestWatchedTaskFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		task endedTask
		want string
	}{
		{endedTask{exit: "OK"}, ""},
		{endedTask{exit: "WARNINGS: 1"}, ""},
		{endedTask{exit: "CT is locked (backup)"}, ErrTaskFailed},
		{endedTask{err: errors.New("no answer")}, ErrTaskQueryFailed},
	} {
		if got := watchedTaskFailure(context.Background(), tc.task, "pve-01", "UPID:x"); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.task, got, tc.want)
		}
	}
}
