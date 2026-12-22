package portal

import (
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// A lost answer read as a refusal lets the customer try again while the first restore or backup runs.
func TestDispatchAmbiguous(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]bool{400: false, 403: false, 500: false, 501: false, 595: false,
		502: true, 503: true, 504: true, 596: true, 597: true, 599: true} {
		if got := DispatchAmbiguous(fmt.Errorf("restore CT 101: %w", &proxmox.APIError{StatusCode: status})); got != want {
			t.Errorf("status %d: ambiguous = %v, want %v", status, got, want)
		}
	}
	for _, tt := range []struct {
		err  error
		want bool
	}{
		{proxmox.ErrConnectionFailed, true}, {proxmox.ErrNoAnswerInTime, true}, {io.ErrUnexpectedEOF, true},
		{&net.OpError{Op: "read", Err: errors.New("connection reset by peer")}, true}, {proxmox.ErrInvalidResponse, true},
		{proxmox.ErrForbidden, false}, {proxmox.ErrInvalidInput, false},
		{&proxmox.APIError{StatusCode: 500, Message: "can't lock file '/var/log/pve/tasks/.active.lock' - got timeout"}, true},
	} {
		if got := DispatchAmbiguous(fmt.Errorf("restore CT 101: %w", tt.err)); got != tt.want {
			t.Errorf("%v: ambiguous = %v, want %v", tt.err, got, tt.want)
		}
	}
}
