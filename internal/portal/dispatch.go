package portal

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// DispatchAmbiguous reports whether a failed dispatch may still have reached Proxmox: the
// request timed out, the connection dropped or the answer was lost, as opposed to Proxmox answering no.
func DispatchAmbiguous(err error) bool {
	var api *proxmox.APIError
	if errors.As(err, &api) {
		// fork_worker takes the task list's lock once the worker is released, and dies when it cannot.
		return answerLost(api.StatusCode) || api.StatusCode == http.StatusInternalServerError && strings.Contains(api.Message, "/tasks/.active.lock")
	}
	var ne net.Error
	return errors.Is(err, proxmox.ErrConnectionFailed) || // a reset after the request was sent looks like a dial failure
		errors.Is(err, proxmox.ErrNoAnswerInTime) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &ne) || // cut while the answer was read
		errors.Is(err, proxmox.ErrInvalidResponse) // a success, told in words nobody can read
}

// answerLost reports a status that stands for no answer from the node: a proxy in between gave up on it,
// while the node may go on and start the task. pveproxy does after 30 seconds, with a status its HTTP client
// makes up: 596 to 599 once it was connected, 595 when it never was (a refusal, as every other status is).
func answerLost(status int) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return status >= 596 && status <= 599
}
