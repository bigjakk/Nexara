package proxmox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// DownloadStallTimeout is how long a streamed download may go without a byte
// before it is abandoned, as UploadStallTimeout bounds an upload: a download
// has no overall limit, since a large file takes as long as it takes, but a
// Proxmox that sends nothing for this long has gone. It runs from the request's
// start, so it bounds the wait for the answer's head too.
const DownloadStallTimeout = 2 * time.Minute

// ErrDownloadStalled is a streamed download abandoned after DownloadStallTimeout
// with no byte moving.
var ErrDownloadStalled = errors.New("download stalled")

// Stream is a successful answer whose body is read by the caller, who must
// Close it. Size is -1 when Proxmox did not say.
type Stream struct {
	Body        io.ReadCloser
	Size        int64
	ContentType string
}

// downloadBody is a streamed answer's body with the stall watchdog: the timer is
// reset each time bytes move and stopped at the end of the body. Close cancels
// the request, so a reader that goes away (a browser that closed its download)
// ends Proxmox's side too. It has a Read and a Close and nothing else, so no
// io.Copy reads past it through a WriteTo.
type downloadBody struct {
	r       io.ReadCloser
	stall   time.Duration
	timer   uploadTimer
	cancel  context.CancelFunc
	stalled *atomic.Bool
	closed  atomic.Bool
	release func()
}

func (b *downloadBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	switch {
	case err == io.EOF:
		b.timer.Stop()
	case err != nil:
		if b.stalled.Load() {
			return n, fmt.Errorf("%w: no data moved for %s", ErrDownloadStalled, b.stall)
		}
	case n > 0:
		b.timer.Reset(b.stall)
	}
	return n, err
}

func (b *downloadBody) Close() error {
	if !b.closed.CompareAndSwap(false, true) {
		return nil
	}
	b.timer.Stop()
	b.cancel()
	err := b.r.Close()
	b.release()
	return err
}

// doStream is a GET whose success body is handed to the caller unread, never
// held whole. It runs on a clone of the client's hardened transport (pinned
// certificate, refused redirects) with no overall timeout, one connection that
// closes with the stream, and no transparent decompression, so Size is what
// Proxmox sent. An error answer is read and cleaned as every other call's.
func (a *apiClient) doStream(ctx context.Context, path string) (*Stream, error) {
	apiURL := a.baseURL + "/api2/json" + path
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("build request: %w", err)
	}
	a.applyAuth(req)

	transport := a.httpClient.Transport.(*http.Transport).Clone()
	transport.DisableKeepAlives = true
	transport.DisableCompression = true
	client := &http.Client{Transport: transport, Timeout: 0, CheckRedirect: refuseRedirect}

	stall := a.downloadStall
	if stall == 0 {
		stall = DownloadStallTimeout
	}
	// fired is the watchdog having cancelled the request; the body reads it too.
	var fired atomic.Bool
	timer := realAfterFunc(stall, func() {
		fired.Store(true)
		cancel()
	})

	resp, err := client.Do(req)
	if err != nil {
		timer.Stop()
		cancel()
		transport.CloseIdleConnections()
		if fired.Load() {
			return nil, fmt.Errorf("%w: no answer for %s", ErrDownloadStalled, stall)
		}
		return nil, a.connectionFailed(err, nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer func() {
			timer.Stop()
			cancel()
			_ = resp.Body.Close()
		}()
		if _, err := a.readBody(resp, nil); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("proxmox answered %d to a download", resp.StatusCode)
	}
	timer.Reset(stall)
	body := &downloadBody{r: resp.Body, stall: stall, timer: timer, cancel: cancel, stalled: &fired, release: transport.CloseIdleConnections}
	return &Stream{Body: body, Size: resp.ContentLength, ContentType: resp.Header.Get("Content-Type")}, nil
}
