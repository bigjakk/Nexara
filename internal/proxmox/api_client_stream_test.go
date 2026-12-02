package proxmox

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// doStream hands a success body over unread, cuts a stream that stops moving,
// ends Proxmox's side when the reader closes, and answers an error as any call.
func TestDoStream(t *testing.T) {
	t.Parallel()
	t.Run("a stream that stalls is cut", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { close(release) })
		c := newTestClient(t, srv.URL)
		c.downloadStall = 100 * time.Millisecond
		s, err := c.doStream(context.Background(), "/x")
		if err != nil {
			t.Fatalf("doStream: %v", err)
		}
		defer func() { _ = s.Body.Close() }()
		_, err = io.ReadAll(s.Body)
		if !errors.Is(err, ErrDownloadStalled) {
			t.Errorf("err = %v, want ErrDownloadStalled", err)
		}
	})
	t.Run("closing the body cancels the request", func(t *testing.T) {
		t.Parallel()
		gone := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(gone)
		}))
		t.Cleanup(srv.Close)
		s, err := newTestClient(t, srv.URL).doStream(context.Background(), "/x")
		if err != nil {
			t.Fatalf("doStream: %v", err)
		}
		_ = s.Body.Close()
		select {
		case <-gone:
		case <-time.After(30 * time.Second): // only a Close that cancels nothing gets here
			t.Fatal("Proxmox's request was not cancelled by Close")
		}
	})
	t.Run("a refusal is an error and a body is not buffered", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api2/json/denied" {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Length", "5")
			_, _ = w.Write([]byte("hello"))
		}))
		t.Cleanup(srv.Close)
		c := newTestClient(t, srv.URL)
		if _, err := c.doStream(context.Background(), "/denied"); !errors.Is(err, ErrForbidden) {
			t.Errorf("err = %v, want ErrForbidden", err)
		}
		s, err := c.doStream(context.Background(), "/ok")
		if err != nil {
			t.Fatalf("doStream: %v", err)
		}
		defer func() { _ = s.Body.Close() }()
		got, _ := io.ReadAll(s.Body)
		if string(got) != "hello" || s.Size != 5 {
			t.Errorf("body %q size %d, want hello and 5", got, s.Size)
		}
	})
}
