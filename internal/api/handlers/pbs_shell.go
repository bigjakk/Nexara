package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
)

// pbsShellTokenTTL is the life of a PBS shell token: the SPA mints and
// connects at once, as for a node shell (AuthHandler.ConsoleToken).
const pbsShellTokenTTL = 60 * time.Second

type pbsShellTokenResponse struct {
	Token     string `json:"token"`
	ExpiresIn int    `json:"expires_in"`
}

// UseConsoleTokens gives the handler the signer of its PBS shell tokens. Without
// it the route answers 503.
// rdb keeps the window of the refusals' audit rows; nil audits every one.
func (h *BackupHandler) UseConsoleTokens(j *auth.JWTService, rdb *redis.Client) {
	h.consoleJWT, h.consoleRDB = j, rdb
}

// firstShellRefusal reports whether this refusal is the first for the user and
// server in a minute, so a loop of refused mints writes one row. Without Redis,
// or when it does not answer, every one is audited.
func (h *BackupHandler) firstShellRefusal(c fiber.Ctx, userID, pbsID uuid.UUID) bool {
	if h.consoleRDB == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(c.Context(), loginLockoutWait)
	defer cancel()
	key := "console:refused-audit:" + userID.String() + ":pbs:" + pbsID.String()
	first, err := boundedByContext(ctx, func(ctx context.Context) (bool, error) {
		return h.consoleRDB.SetNX(ctx, key, "1", time.Minute).Result()
	})
	return err != nil || first
}

// MintPBSShellToken handles POST /api/v1/pbs-servers/:pbs_id/console-token: a
// 60-second token locked to the shell of this one PBS server, signed for the
// sign-in that asks (so the shell ends with it), and carried only in the
// response. Requires console:pbs on the server's cluster, or instance-wide
// when it is standalone; view:pbs is deliberately not enough. The route is
// InteractiveOnly.
func (h *BackupHandler) MintPBSShellToken(c fiber.Ctx, p *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "console")
	if err != nil {
		if fe := (*fiber.Error)(nil); errors.As(err, &fe) && fe.Code == fiber.StatusForbidden {
			c.Locals(audit.LocalRefusalAudited, true)
			if h.firstShellRefusal(c, userID, pbsID) {
				h.auditPBS(c, scope, pbsID, "", "pbs_shell_refused", map[string]any{"reason": "permission"})
			}
		}
		return err
	}
	if h.consoleJWT == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Console tokens are not available")
	}
	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "User not found")
	}
	if !user.IsActive {
		return fiber.NewError(fiber.StatusUnauthorized, "Account is disabled")
	}
	// What the shell is held to while it is open (internal/ws/console_credential.go).
	cred, err := LiveCredential(c, h.queries)
	if err != nil {
		return err
	}
	token, _, err := h.consoleJWT.GenerateConsoleToken(user.ID, user.Email, user.Role, cred,
		auth.ConsoleScope{Node: "localhost", Type: "pbs_shell", PBSServerID: pbsID.String()}, pbsShellTokenTTL)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to mint console token")
	}
	extra := map[string]any{}
	if server, err := h.queries.GetPBSServer(c.Context(), pbsID); err == nil {
		extra["resource_name"] = server.Name
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_shell_opened", extra)
	return c.JSON(pbsShellTokenResponse{Token: token, ExpiresIn: int(pbsShellTokenTTL.Seconds())})
}
