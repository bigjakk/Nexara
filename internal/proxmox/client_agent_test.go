package proxmox

import (
	"fmt"
	"net/http"
	"testing"
)

// An action that got no answer may still be running (freeze and fstrim outlast pveproxy's
// 30 s; a suspend that worked is never answered). A refusal did nothing.
func TestIsAgentNoAnswer(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"transport timeout", fmt.Errorf("%w: %w: i/o timeout", ErrConnectionFailed, ErrNoAnswerInTime), true},
		{"pveproxy's 596", &APIError{StatusCode: 596, Message: "timeout"}, true},
		{"QMP got timeout", &APIError{StatusCode: http.StatusInternalServerError, Message: "qmp command failed - got timeout"}, true},
		{"the agent refused", &AgentRefusedError{Command: "fstrim", Desc: "disabled"}, false},
		{"a plain 500", &APIError{StatusCode: http.StatusInternalServerError, Message: "QEMU guest agent is not running"}, false},
		{"a dial failure", fmt.Errorf("%w: dial tcp: connection refused", ErrConnectionFailed), false},
	} {
		if got := IsAgentNoAnswer(tt.err); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
