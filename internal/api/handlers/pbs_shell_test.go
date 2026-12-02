package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The shell token needs console:pbs (view and manage:pbs are not enough), is
// locked to this server and to the minting session, and every mint or refusal
// is audited against the server.
func TestMintPBSShellToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		grants []string
		status int
		audit  string
	}{
		{"view and manage only", []string{"view:pbs", "manage:pbs"}, http.StatusForbidden, "pbs_shell_refused"},
		{"console:pbs", []string{"console:pbs"}, http.StatusOK, "pbs_shell_opened"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.engine = newGrantEngine(tt.grants...)
			jwt := auth.NewJWTService("pbs-shell-test-secret", 15*time.Minute, time.Hour)
			h.handler.UseConsoleTokens(jwt, nil)
			sessionID := uuid.New()
			h.dbtx.allow("GetUserByID", db.User{ID: uuid.New(), Email: "alice@example.com", IsActive: true, Role: "user"})
			h.dbtx.allow("IsConsoleCredentialLive", struct{ Live bool }{true})
			h.mount(http.MethodPost, "/console-token", nil, func(c fiber.Ctx, p *apischema.Params) error {
				c.Locals(LocalsSessionID, sessionID)
				return h.handler.MintPBSShellToken(c, p)
			})

			status, body := h.call(t, http.MethodPost, "/console-token", `{}`)
			if status != tt.status {
				t.Fatalf("status %d, want %d: %s", status, tt.status, body)
			}
			if audits := h.dbtx.auditInserts(t); len(audits) != 1 || audits[0].Action != tt.audit ||
				audits[0].ResourceID != h.pbsID.String() {
				t.Errorf("audit = %+v, want one %s on the server", audits, tt.audit)
			}
			if status != http.StatusOK {
				return
			}
			var resp pbsShellTokenResponse
			if err := json.Unmarshal([]byte(body), &resp); err != nil {
				t.Fatal(err)
			}
			claims, err := jwt.ValidateAccessToken(resp.Token)
			if err != nil {
				t.Fatalf("the token does not validate: %v", err)
			}
			want := auth.ConsoleScope{Node: "localhost", Type: "pbs_shell", PBSServerID: h.pbsID.String()}
			if claims.ConsoleScope == nil || *claims.ConsoleScope != want || claims.ConsoleCredential().SessionID != sessionID {
				t.Errorf("scope %+v, credential %+v, want %+v for session %s", claims.ConsoleScope, claims.ConsoleCredential(), want, sessionID)
			}
		})
	}
}

// Refused mints write one audit row a minute for the user and server.
func TestMintPBSShellToken_RefusalsAuditOncePerMinute(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.engine = newGrantEngine("view:pbs")
	h.handler.UseConsoleTokens(auth.NewJWTService("pbs-shell-test-secret", 15*time.Minute, time.Hour), h.rdb)
	user := uuid.New() // the harness gives every request a new one
	h.mount(http.MethodPost, "/console-token", nil, func(c fiber.Ctx, p *apischema.Params) error {
		c.Locals("user_id", user)
		return h.handler.MintPBSShellToken(c, p)
	})
	for range 3 {
		if status, _ := h.call(t, http.MethodPost, "/console-token", `{}`); status != http.StatusForbidden {
			t.Fatalf("status %d, want 403", status)
		}
	}
	if audits := h.dbtx.auditInserts(t); len(audits) != 1 {
		t.Errorf("%d audit rows for 3 refusals, want 1", len(audits))
	}
}
