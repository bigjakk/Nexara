package portal

import (
	"context"
	"errors"
	"io"
	"net"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// DispatchAmbiguous reports whether a failed dispatch may still have reached Proxmox: the
// request timed out or the connection dropped, as opposed to Proxmox answering no.
func DispatchAmbiguous(err error) bool {
	var ne net.Error
	return errors.Is(err, proxmox.ErrConnectionFailed) || // a reset after the request was sent looks like a dial failure
		errors.Is(err, proxmox.ErrNoAnswerInTime) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &ne) && ne.Timeout()
}
