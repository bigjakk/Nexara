package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

// TestPortalConsoleMint: the portal console token names the machine and its console
// type and nothing a portal user must not see, behind the portal gate, with the
// guest's cluster and VMID on the audit row only.
func TestPortalConsoleMint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		setup     func(m *portaltest.Machine)
		status    int
		wantType  string
		wantMsg   string
		noContent bool // a refusal: no token, no audit row
	}{
		{"a VM", nil, http.StatusOK, "vm_vnc", "", false},
		{"a container", func(m *portaltest.Machine) { m.Row.GuestType, m.VM.Type = "lxc", "lxc" }, http.StatusOK, "ct_vnc", "", false},
		{"a member without control.console", func(m *portaltest.Machine) { m.Row.IsOwner = false }, http.StatusForbidden, "", "", true},
		{"a restore is open", func(m *portaltest.Machine) { m.Restore = openRestoreRow() }, http.StatusConflict, "", "already running", true},
		{"a suspended machine", func(m *portaltest.Machine) {
			m.Row.SuspendedAt = pgtype.Timestamptz{Time: portaltest.T0, Valid: true}
		}, http.StatusConflict, "", "suspended", true},
		{"an unavailable machine", func(m *portaltest.Machine) { m.VM = nil }, http.StatusConflict, "", "not available", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			user := epochUser(t, epochLoginEmail, 0)
			store := newEpochStore(user)
			sess := db.Session{ID: uuid.New(), UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour)}
			store.sessions = append(store.sessions, sess)
			a := newEpochApp(t, store, epochOptions{})

			dir := &portaltest.Directory{On: true}
			id, m := dir.Add()
			if tt.setup != nil {
				tt.setup(m)
			}
			h := NewPortalConsoleHandler(a.auth.queries, a.jwt, nil)
			a.app.Use(func(c fiber.Ctx) error {
				c.Locals(LocalsPortalLoader, PortalLoader(dir))
				return c.Next()
			})
			a.app.Post("/portal/machines/:machine_id/console-token", RequirePortalPermission(portal.ControlConsole),
				func(c fiber.Ctx) error { return h.MintToken(c, nil) })

			resp := a.send(t, http.MethodPost, "/portal/machines/"+id.String()+"/console-token", "{}",
				map[string]string{"X-Test-Acting-User": user.ID.String(), "X-Test-Session": sess.ID.String()}, 5*time.Second)
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tt.status {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, tt.status, raw)
			}
			if tt.noContent {
				if strings.Contains(string(raw), "eyJ") {
					t.Errorf("a refusal carried a token: %s", raw)
				}
				if tt.wantMsg != "" && !strings.Contains(string(raw), tt.wantMsg) {
					t.Errorf("body %s does not say %q", raw, tt.wantMsg)
				}
				if got := store.auditActions(); len(got) != 0 {
					t.Errorf("a refused mint was audited: %v", got)
				}
				return
			}
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if len(body) != 3 || body["expires_in"] != float64(60) || body["ws_path"] != "/ws/vnc?portal_machine_id="+id.String() {
				t.Errorf("body = %s, want exactly token, expires_in 60 and the ws_path", raw)
			}
			claims, err := a.jwt.ValidateAccessToken(body["token"].(string))
			if err != nil {
				t.Fatalf("the token does not validate: %v", err)
			}
			// No cluster, node or VMID, and the credential it is held to.
			sc := claims.ConsoleScope
			if sc == nil || sc.PortalMachineID != id.String() || sc.Type != tt.wantType ||
				sc.ClusterID != "" || sc.Node != "" || sc.VMID != 0 || sc.PBSServerID != "" {
				t.Errorf("scope = %+v, want only portal machine %s and type %s", sc, id, tt.wantType)
			}
			if claims.SessionID != sess.ID {
				t.Errorf("the token names session %v, want %v", claims.SessionID, sess.ID)
			}
			// The row reaches the guest's History: its cluster and VMID, via portal.
			var details map[string]any
			rows := store.named("InsertAuditLog")
			if len(rows) != 1 || json.Unmarshal(rows[0].args[5].(json.RawMessage), &details) != nil {
				t.Fatalf("audit rows = %d, want one console_token_mint", len(rows))
			}
			if c, _ := rows[0].args[0].(pgtype.UUID); !c.Valid || uuid.UUID(c.Bytes) != portaltest.ClusterID ||
				rows[0].args[4] != "console_token_mint" || details["vmid"] != float64(portaltest.Vmid) || details["via"] != "portal" {
				t.Errorf("audit row = %v %v", rows[0].args, details)
			}
		})
	}
}

// TestPortalSocketMint: the portal socket token is the portal scope, held to the
// session that minted it, and the portal off answers 404, which the SPA takes as final.
func TestPortalSocketMint(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{true, false} {
		user := epochUser(t, epochLoginEmail, 0)
		store := newEpochStore(user)
		sess := db.Session{ID: uuid.New(), UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour)}
		store.sessions = append(store.sessions, sess)
		a := newEpochApp(t, store, epochOptions{})
		dir := &portaltest.Directory{On: on}
		h := NewPortalConsoleHandler(a.auth.queries, a.jwt, nil)
		a.app.Use(func(c fiber.Ctx) error {
			c.Locals(LocalsPortalLoader, PortalLoader(dir))
			return c.Next()
		})
		a.app.Post("/portal/ws-token", func(c fiber.Ctx) error { return h.MintSocketToken(c, nil) })

		resp := a.send(t, http.MethodPost, "/portal/ws-token", "{}",
			map[string]string{"X-Test-Acting-User": user.ID.String(), "X-Test-Session": sess.ID.String()}, 5*time.Second)
		raw, _ := io.ReadAll(resp.Body)
		if !on {
			if resp.StatusCode != http.StatusNotFound || strings.Contains(string(raw), "eyJ") {
				t.Errorf("portal off: %d %s, want 404 and no token", resp.StatusCode, raw)
			}
			continue
		}
		var body struct {
			Token     string `json:"token"`
			ExpiresIn int    `json:"expires_in"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &body) != nil || body.ExpiresIn != 60 {
			t.Fatalf("portal on: %d %s, want 200 with a 60 s token", resp.StatusCode, raw)
		}
		claims, err := a.jwt.ValidateAccessToken(body.Token)
		if err != nil {
			t.Fatalf("the token does not validate: %v", err)
		}
		if claims.WSScope != "portal" || claims.ConsoleScope != nil || claims.SessionID != sess.ID || claims.UserID != user.ID {
			t.Errorf("claims = scope %q console %v session %v user %v, want the portal scope held to %v",
				claims.WSScope, claims.ConsoleScope, claims.SessionID, claims.UserID, sess.ID)
		}
	}
}
