package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// TestConsoleToken_BindsTheCallersCredential: a console token names the session or
// API key it was asked for with, which its console is held to while it is open
// (internal/ws/console_credential.go). A session that has ended, or an access token
// naming none, is given no token — the 401 sends the SPA to the refresh that ends,
// or names, its session.
func TestConsoleToken_BindsTheCallersCredential(t *testing.T) {
	t.Parallel()
	keyID := uuid.New()
	tests := []struct {
		name    string
		caller  func(live, revoked db.Session) map[string]string
		fail    error // the liveness check fails with it
		status  int
		want    func(live db.Session) auth.ConsoleCredential // the token's credential, on 200
		checked bool                                         // whether the session was checked
	}{
		{"a live session", func(live, _ db.Session) map[string]string {
			return map[string]string{"X-Test-Session": live.ID.String()}
		}, nil, http.StatusOK, func(live db.Session) auth.ConsoleCredential {
			return auth.ConsoleCredential{SessionID: live.ID}
		}, true},
		{"a revoked session", func(_, revoked db.Session) map[string]string {
			return map[string]string{"X-Test-Session": revoked.ID.String()}
		}, nil, http.StatusUnauthorized, nil, true},
		{"an access token that names no session", func(db.Session, db.Session) map[string]string {
			return map[string]string{"X-Test-Session": "none"}
		}, nil, http.StatusUnauthorized, nil, false},
		// authenticateAPIKey checked the key in this same request.
		{"an API key", func(db.Session, db.Session) map[string]string {
			return map[string]string{"X-Test-API-Key": keyID.String()}
		}, nil, http.StatusOK, func(db.Session) auth.ConsoleCredential {
			return auth.ConsoleCredential{APIKeyID: keyID}
		}, false},
		{"a session that could not be checked", func(live, _ db.Session) map[string]string {
			return map[string]string{"X-Test-Session": live.ID.String()}
		}, context.DeadlineExceeded, http.StatusServiceUnavailable, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			user := epochUser(t, epochLoginEmail, 0)
			store := newEpochStore(user)
			live := db.Session{ID: uuid.New(), UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour)}
			revoked := db.Session{ID: uuid.New(), UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour), IsRevoked: true}
			store.sessions = append(store.sessions, live, revoked)
			if tt.fail != nil {
				store.failOn["IsConsoleCredentialLive"] = tt.fail
			}
			a := newEpochApp(t, store, epochOptions{})

			headers := tt.caller(live, revoked)
			headers["X-Test-Acting-User"] = user.ID.String()
			resp := a.send(t, http.MethodPost, "/auth/console-token",
				fmt.Sprintf(`{"cluster_id":%q,"node":"pve-01","type":"node_shell"}`, uuid.New()), headers, 5*time.Second)

			if resp.StatusCode != tt.status {
				t.Fatalf("status %d, want %d", resp.StatusCode, tt.status)
			}
			if checked := len(store.named("IsConsoleCredentialLive")) > 0; checked != tt.checked {
				t.Errorf("session checked: %v, want %v", checked, tt.checked)
			}
			minted := slices.Contains(store.auditActions(), "console_token_mint")
			if minted != (tt.want != nil) {
				t.Errorf("console_token_mint audited: %v, want %v", minted, tt.want != nil)
			}
			if tt.want == nil {
				return
			}
			var body consoleTokenResponse
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			claims, err := a.jwt.ValidateAccessToken(body.Token)
			if err != nil {
				t.Fatalf("the minted token does not validate: %v", err)
			}
			if got := claims.ConsoleCredential(); got != tt.want(live) {
				t.Errorf("the token names %+v, want %+v", got, tt.want(live))
			}
		})
	}
}

// TestWSToken_RefusesASessionThatHasEnded is ws-token's own check, behind the
// InteractiveOnly gate (which this harness does not mount, so a key reaches it): an
// access token outlives its session, and a hub socket opened with a token minted from
// it would stream the account's events after the account was cut off. An ended
// session is the gate's 401, so the two cannot disagree. A minted token names the
// session or key, which the hub socket is held to.
func TestWSToken_RefusesASessionThatHasEnded(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		revoked bool
		caller  string // the header that says how the caller authenticated
		session string // what it names, when not the session the store holds
		role    string // the account's role; the stub engine grants nothing to any but admin
		status  int
	}{
		{"a live session", false, "X-Test-Session", "", "", http.StatusOK},
		{"an account holding no permission", false, "X-Test-Session", "", "customer", http.StatusForbidden},
		{"a session that has ended", true, "X-Test-Session", "", "", http.StatusUnauthorized},
		{"an access token that names no session", false, "X-Test-Session", "none", "", http.StatusUnauthorized},
		{"an API key", true, "X-Test-API-Key", "", "", http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			user := epochUser(t, epochLoginEmail, 0)
			store := newEpochStore(user)
			sess := db.Session{ID: uuid.New(), UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour), IsRevoked: tt.revoked}
			store.sessions = append(store.sessions, sess)
			a := newEpochApp(t, store, epochOptions{})

			named := sess.ID.String()
			if tt.session != "" {
				named = tt.session
			}
			headers := map[string]string{"X-Test-Acting-User": user.ID.String(), tt.caller: named}
			if tt.role != "" {
				headers["X-Test-Acting-Role"] = tt.role
			}
			resp := a.send(t, http.MethodPost, "/auth/ws-token", "{}", headers, 5*time.Second)
			if resp.StatusCode != tt.status {
				t.Fatalf("status %d, want %d", resp.StatusCode, tt.status)
			}
			if tt.status != http.StatusOK {
				return
			}
			// The hub socket is held to what minted it (internal/ws/server.go, handleWS).
			var body wsTokenResponse
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			claims, err := a.jwt.ValidateAccessToken(body.Token)
			if err != nil {
				t.Fatalf("the minted token does not validate: %v", err)
			}
			want := auth.ConsoleCredential{SessionID: sess.ID}
			if tt.caller == "X-Test-API-Key" {
				want = auth.ConsoleCredential{APIKeyID: sess.ID}
			}
			if got := claims.ConsoleCredential(); got != want {
				t.Errorf("the token names %+v, want %+v", got, want)
			}
		})
	}
}

// TestConsoleToken_ASilentMintIsAuditedOncePerGuestAndWindow: the VM page's preview
// mints silently every few seconds, and any console holder can ask for silent, so it
// is audited once per user and guest every silentMintAuditedEvery — never not at all.
func TestConsoleToken_ASilentMintIsAuditedOncePerGuestAndWindow(t *testing.T) {
	t.Parallel()
	user := epochUser(t, epochLoginEmail, 0)
	store := newEpochStore(user)
	live := db.Session{ID: uuid.New(), UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour)}
	store.sessions = append(store.sessions, live)
	a := newEpochApp(t, store, epochOptions{})
	a.auth.SetPasswordLockoutStore(a.rdb)
	cluster := uuid.New()
	mint := func(vmid int) {
		t.Helper()
		resp := a.send(t, http.MethodPost, "/auth/console-token",
			fmt.Sprintf(`{"cluster_id":%q,"node":"pve-01","type":"vm_vnc","vmid":%d,"silent":true}`, cluster, vmid),
			map[string]string{"X-Test-Acting-User": user.ID.String(), "X-Test-Session": live.ID.String()}, 5*time.Second)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("silent mint for %d = %d, want 200", vmid, resp.StatusCode)
		}
	}
	mint(100)
	mint(100)
	mint(101)
	a.redis.FastForward(silentMintAuditedEvery + time.Second)
	mint(100)
	var rows []string
	for i, action := range store.auditActions() {
		if action == "console_token_mint" {
			rows = append(rows, store.auditDetailsWritten()[i])
		}
	}
	if len(rows) != 3 {
		t.Fatalf("console_token_mint rows %v, want 3: guest 100, guest 101, guest 100 after the window", rows)
	}
	for _, d := range rows {
		if !strings.Contains(d, `"silent":true`) {
			t.Errorf("row %s does not say the mint was silent", d)
		}
	}
}
