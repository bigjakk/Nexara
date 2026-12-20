package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
)

// portalConsoleTokenTTL is the life of a portal console token, as for every
// console token: the SPA mints and connects at once.
const portalConsoleTokenTTL = 60 * time.Second

// PortalConsoleHandler mints the console token of a portal machine.
type PortalConsoleHandler struct {
	queries  *db.Queries
	jwt      *auth.JWTService
	eventPub *events.Publisher
}

// NewPortalConsoleHandler creates the handler. Without a signer it answers 503.
func NewPortalConsoleHandler(queries *db.Queries, jwt *auth.JWTService, eventPub *events.Publisher) *PortalConsoleHandler {
	return &PortalConsoleHandler{queries: queries, jwt: jwt, eventPub: eventPub}
}

type portalConsoleTokenResponse struct {
	Token     string `json:"token"`
	ExpiresIn int    `json:"expires_in"`
	WSPath    string `json:"ws_path"`
}

// MintToken handles POST /api/v1/portal/machines/:machine_id/console-token. The
// gate (RequirePortalPermission control.console) has decided the caller holds
// the permission on a machine that is neither suspended nor unavailable. The
// token names the portal machine and the console type and nothing else: no
// cluster, node or VMID, which the WebSocket gate resolves at open through the
// same portal check. Never an answer that names one.
func (h *PortalConsoleHandler) MintToken(c fiber.Ctx, _ *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	a, ok := c.Locals(LocalsPortalAccess).(portal.Access)
	if !ok {
		slog.Error("portal console: the gate left no access in the request")
		return fiber.NewError(fiber.StatusInternalServerError, "Portal access not resolved")
	}
	if h.jwt == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Console tokens are not available")
	}
	if a.RestoreOpen() {
		return portalRestoreRunning()
	}
	g, err := a.Guest()
	if err != nil {
		return portalConflict("machine_unavailable", "This machine is not available right now")
	}
	consoleType := "vm_vnc"
	if g.Type == "lxc" {
		consoleType = "ct_vnc"
	}
	user, err := h.queries.GetUserByID(c.Context(), userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusUnauthorized, "User not found")
	}
	if err != nil {
		slog.Error("portal console: reading the account failed", "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to mint console token")
	}
	if !user.IsActive {
		return fiber.NewError(fiber.StatusUnauthorized, "Account is disabled")
	}
	// What the console is held to while it is open (internal/ws/console_credential.go).
	cred, err := LiveCredential(c, h.queries)
	if err != nil {
		return err
	}
	token, _, err := h.jwt.GenerateConsoleToken(user.ID, user.Email, user.Role, cred,
		auth.ConsoleScope{PortalMachineID: a.MachineID.String(), Type: consoleType}, portalConsoleTokenTTL)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to mint console token")
	}
	// The row carries the guest's VMID and cluster, so the guest's History shows it;
	// the portal's own responses never do.
	details, _ := json.Marshal(map[string]any{
		"cluster_id": g.ClusterID.String(), "vmid": g.Vmid, "type": consoleType,
		"via": "portal", "portal_machine_id": a.MachineID.String(),
	})
	AuditLogAs(c, h.queries, h.eventPub, userID, ClusterUUID(g.ClusterID), "auth", userID.String(), "console_token_mint", details)
	return c.JSON(portalConsoleTokenResponse{
		Token:     token,
		ExpiresIn: int(portalConsoleTokenTTL.Seconds()),
		WSPath:    "/ws/vnc?portal_machine_id=" + a.MachineID.String(),
	})
}

// MintSocketToken handles POST /api/v1/portal/ws-token: a 60-second token whose only
// use is opening /ws/portal, held to this session while the socket is open. The
// socket's channels name the caller's own id and are authorized when subscribed
// (internal/ws/portal_socket.go), so the token itself grants nothing. Not audited:
// every reconnect mints one, as with the hub token.
func (h *PortalConsoleHandler) MintSocketToken(c fiber.Ctx, _ *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	if err := portalSessionOnly(c); err != nil {
		return err
	}
	if h.jwt == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Socket tokens are not available")
	}
	loader, ok := c.Locals(LocalsPortalLoader).(PortalLoader)
	if !ok || loader == nil {
		slog.Error("portal socket: no loader in the request", "path", c.Path())
		return fiber.NewError(fiber.StatusInternalServerError, "Portal not configured")
	}
	on, err := loader.Enabled(c.Context())
	if err != nil {
		slog.Error("portal socket: reading the portal switch failed", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	if !on {
		return portalNotFound()
	}
	user, err := h.queries.GetUserByID(c.Context(), userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusUnauthorized, "User not found")
	}
	if err != nil {
		slog.Error("portal socket: reading the account failed", "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to mint socket token")
	}
	if !user.IsActive {
		return fiber.NewError(fiber.StatusUnauthorized, "Account is disabled")
	}
	// What the socket is held to while it is open (internal/ws/console_credential.go).
	cred, err := LiveCredential(c, h.queries)
	if err != nil {
		return err
	}
	token, _, err := h.jwt.GeneratePortalSocketToken(user.ID, user.Email, user.Role, cred.SessionID, portalConsoleTokenTTL)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to mint socket token")
	}
	return c.JSON(wsTokenResponse{Token: token, ExpiresIn: int(portalConsoleTokenTTL.Seconds())})
}
