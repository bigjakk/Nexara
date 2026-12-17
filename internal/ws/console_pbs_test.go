package ws

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	gorillaws "github.com/gorilla/websocket"

	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// pbsShellSession opens a PBS shell session against pve (the stand-in PBS) on a
// standalone server, re-checking the credential every checkEvery.
func pbsShellSession(t *testing.T, pve *fakeProxmox, checkEvery time.Duration) (*gorillaws.Conn, *sessionDB) {
	t.Helper()
	scope, sdb := newPBSShellSessionDB(t, pve.srv.URL)
	return openSessionWith(t, "console", scope, sdb, checkEvery, "", testLogger()), sdb
}

// newPBSShellSessionDB holds a standalone PBS server whose API is at apiURL, and
// returns the scope of its shell.
func newPBSShellSessionDB(t *testing.T, apiURL string) (auth.ConsoleScope, *sessionDB) {
	t.Helper()
	secret, err := crypto.Encrypt("fake-token-secret", sessionKey)
	if err != nil {
		t.Fatal(err)
	}
	server := db.PbsServer{ID: uuid.New(), Name: "pbs01", ApiUrl: apiURL, TokenID: "nexara@pbs!token01", TokenSecretEncrypted: secret}
	scope := auth.ConsoleScope{Node: "localhost", Type: "pbs_shell", PBSServerID: server.ID.String()}
	sdb := newSessionDB(t, scope, apiURL)
	sdb.pbs = &server
	return scope, sdb
}

// A PBS shell asks the server for a ticket on PBS's paths, answers its
// "user:ticket" line, relays terminal output, and closes (3003) when the user
// loses console:pbs, asked where the server is: instance-wide when standalone.
func TestConsolePBSShell_RelaysAndIsHeldToItsPermission(t *testing.T) {
	t.Parallel()
	pve := newFakeProxmox(t, func(c *gorillaws.Conn) {
		if _, _, err := c.ReadMessage(); err != nil { // user:ticket
			return
		}
		_ = c.WriteMessage(gorillaws.TextMessage, []byte("OK"))
		_ = c.WriteMessage(gorillaws.BinaryMessage, []byte("0:login: "))
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
	browser, sdb := pbsShellSession(t, pve, 10*time.Millisecond)
	readConnected(t, browser)
	_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, msg, err := browser.ReadMessage(); err != nil || string(msg) != "login: " {
		t.Fatalf("terminal output = %q (%v), want the login prompt", msg, err)
	}
	want := []string{"POST /api2/json/nodes/localhost/termproxy", "GET /api2/json/nodes/localhost/vncwebsocket"}
	if got := pve.requests(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the stand-in PBS was sent %q, want %q", got, want)
	}

	sdb.revoked.Store(true)

	for {
		if _, _, err := browser.ReadMessage(); err != nil {
			if !gorillaws.IsCloseError(err, closeAccessRemoved) {
				t.Fatalf("after console:pbs was removed: %v, want a Close %d", err, closeAccessRemoved)
			}
			break
		}
	}
	for _, got := range sdb.permissionsAsked() {
		if got.action != "console" || got.resource != "pbs" || got.scopeType != "global" {
			t.Fatalf("the checker was asked %+v, want console:pbs globally", got)
		}
	}
}

// PBS's refusal of the ticket closes the shell with 3003 and a sentence: the
// missing privilege for PBS's usual one, PBS's own for any other.
func TestConsolePBSShell_PBSRefusal(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, pbsSays, want string
		status              int
	}{
		{"the usual refusal", "permission check failed.", "PBS refused the shell: Nexara's token lacks Sys.Console on /system.", 0},
		{"another sentence", "api tokens cannot open a shell", "PBS refused the shell: api tokens cannot open a shell.", 0},
		{"a 400, as PBS before 4.0.20 answers a token", "api tokens cannot open a shell", "PBS refused the shell: api tokens cannot open a shell.", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := newFakeProxmox(t, func(*gorillaws.Conn) {})
			pve.refuseTicket, pve.refuseStatus = tt.pbsSays, tt.status
			browser, _ := pbsShellSession(t, pve, time.Hour)
			_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
			for {
				_, _, err := browser.ReadMessage()
				if err == nil {
					continue
				}
				ce, ok := err.(*gorillaws.CloseError)
				if !ok || ce.Code != closeAccessRemoved || ce.Text != tt.want {
					t.Fatalf("closed with %v, want %d %q", err, closeAccessRemoved, tt.want)
				}
				return
			}
		})
	}
}

// A PBS shell token opens only /ws/console, for the server it names, with no
// cluster or guest parameter.
func TestValidatePBSShellScopeFields(t *testing.T) {
	t.Parallel()
	id := uuid.NewString()
	scope := &auth.ConsoleScope{Node: "localhost", Type: "pbs_shell", PBSServerID: id}
	for _, tt := range []struct {
		name                                string
		path, pbs, cluster, node, vmid, typ string
		wantErr                             bool
	}{
		{"the server it names", "/ws/console", id, "", "localhost", "", "pbs_shell", false},
		{"another server", "/ws/console", uuid.NewString(), "", "localhost", "", "pbs_shell", true},
		{"a cluster named too", "/ws/console", id, uuid.NewString(), "localhost", "", "pbs_shell", true},
		{"the VNC route", "/ws/vnc", id, "", "localhost", "", "pbs_shell", true},
		{"another type", "/ws/console", id, "", "localhost", "", "node_shell", true},
	} {
		err := validatePBSShellScopeFields(tt.path, tt.pbs, tt.cluster, tt.node, tt.vmid, tt.typ, scope)
		if (err != nil) != tt.wantErr {
			t.Errorf("%s: err = %v, want error %v", tt.name, err, tt.wantErr)
		}
	}
}
