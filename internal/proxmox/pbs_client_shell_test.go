package proxmox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A PBS client opens the shell as PVE's node shell does, on PBS's own paths
// and with PBS's token scheme: mint on /nodes/localhost/termproxy, dial
// /nodes/localhost/vncwebsocket, answer "user:ticket" with "OK".
func TestPBSClient_TermProxyAndDial(t *testing.T) {
	t.Parallel()
	const ticket = "PBS:alice@pbs!token01:6FC0FFEE::Zm9v"
	upgrader := websocket.Upgrader{Subprotocols: []string{"binary"}}
	var minted, authOK bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/nodes/localhost/termproxy":
			minted = r.Method == http.MethodPost
			_, _ = w.Write([]byte(`{"data":{"port":5900,"ticket":"` + ticket + `","upid":"UPID:x","user":"alice@pbs!token01"}}`))
		case "/api2/json/nodes/localhost/vncwebsocket":
			if r.URL.Query().Get("port") != "5900" || r.URL.Query().Get("vncticket") != ticket ||
				!strings.HasPrefix(r.Header.Get("Authorization"), "PBSAPIToken=") {
				http.Error(w, "bad", http.StatusForbidden)
				return
			}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_, msg, _ := conn.ReadMessage()
			authOK = string(msg) == "alice@pbs!token01:"+ticket+"\n"
			_ = conn.WriteMessage(websocket.TextMessage, []byte("OK"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := NewPBSClient(ClientConfig{BaseURL: srv.URL, TokenID: "alice@pbs!token01", TokenSecret: "s3cret-value-0001", TLSFingerprint: ""})
	if err != nil {
		t.Fatal(err)
	}
	c.httpClient = srv.Client()
	c.tlsCfg = srv.Client().Transport.(*http.Transport).TLSClientConfig
	tp, err := c.TermProxy(context.Background())
	if err != nil {
		t.Fatalf("TermProxy: %v", err)
	}
	conn, err := c.DialTerminal(context.Background(), "localhost", tp.Ticket, int(tp.Port), "", tp.User)
	if err != nil {
		t.Fatalf("DialTerminal: %v", err)
	}
	conn.Close()
	if !minted || !authOK {
		t.Errorf("minted=%v authOK=%v, want both", minted, authOK)
	}
}

// Once a session is open, a frame from the far side over sessionReadLimit ends
// the read with the limit's error rather than being buffered whole, on both dials.
func TestConsoleDials_CapFramesFromTheFarSide(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"DialTerminal", "DialVNCWebSocket"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := newConsoleStandIn(t, func(conn *websocket.Conn) {
				if name == "DialTerminal" {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
					_ = conn.WriteMessage(websocket.TextMessage, []byte("OK"))
				}
				_ = conn.WriteMessage(websocket.BinaryMessage, make([]byte, sessionReadLimit+1))
				_, _, _ = conn.ReadMessage()
			})
			conn, err := consoleDials[name](consoleClient(t, srv.URL), "PVEVNC:cap")
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			if _, _, err := conn.ReadMessage(); !errors.Is(err, websocket.ErrReadLimit) {
				t.Fatalf("an oversized frame: %v, want the read limit's error", err)
			}
		})
	}
}
