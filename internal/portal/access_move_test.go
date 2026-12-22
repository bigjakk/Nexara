package portal_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

// While a move is pending the record is not settled against the old place: nothing is detached,
// and once the job is over whatever is listed there is not the customer's.
func TestLoadWithAPendingMove(t *testing.T) {
	t.Parallel()
	same := func(*portaltest.Machine) {}
	replaced := func(m *portaltest.Machine) { m.VM.Uid = "uid-2" }
	for name, tt := range map[string]struct {
		job   string
		guest func(*portaltest.Machine)
		state portal.State
		err   error
	}{
		"no move, another guest":   {"", replaced, "", portal.ErrNoAccess},
		"running, the guest":       {"migrating", same, portal.Available, nil},
		"running, another guest":   {"migrating", replaced, portal.Unavailable, nil},
		"completed, the guest":     {"completed", same, portal.Unavailable, nil},
		"failed, another guest":    {"failed", replaced, portal.Unavailable, nil},
		"cancelled, the guest":     {"cancelled", same, portal.Available, nil},
		"completed, nothing there": {"completed", func(m *portaltest.Machine) { m.VM = nil }, portal.Unavailable, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := &portaltest.Directory{On: true}
			id, m := d.Add()
			m.Row.MoveJobStatus = tt.job
			tt.guest(m)
			a, err := d.Load(context.Background(), uuid.New(), id)
			if !errors.Is(err, tt.err) || a.State != tt.state {
				t.Errorf("state %q, %v; want %q, %v", a.State, err, tt.state, tt.err)
			}
		})
	}
}
