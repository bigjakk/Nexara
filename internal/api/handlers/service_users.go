package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A service user is an account for a program: auth_source 'service', no password, no second
// factor, no sign-in (migrations/000193). It holds roles as any account does and acts through
// API keys, which an administrator mints for it since it cannot sign in to do so itself. The
// users list, its edits and its delete are the ones of any account (users.go).

// authSourceService marks a service user in users.auth_source.
const authSourceService = "service"

const (
	serviceUserNotFoundMessage    = "Service user not found"
	serviceUserTakenMessage       = "An account with this name already exists"
	serviceUserNotDoneMessage     = "Failed to create the service user; nothing was changed."
	serviceUserUnconfirmedMessage = "The service user may or may not have been created. Reload the list to see."
	serviceKeyForbiddenMessage    = "This service user holds a role other than Viewer, and a key acts with it: " +
		"creating one needs permission to manage roles."
)

// CreateServiceUser handles POST /api/v1/service-users. The account, its role and the check
// that no account has the name are one transaction, under Register's lock. An account a first
// directory or SSO sign-in creates takes no lock: the unique constraint decides that race.
func (h *UserHandler) CreateServiceUser(c fiber.Ctx, p *apischema.Params) error {
	if h.pool == nil {
		return fiber.NewError(fiber.StatusInternalServerError, serviceUserNotDoneMessage)
	}
	name, role := p.String("name"), p.String("rbac_role")
	displayName := p.String("display_name")
	if displayName == "" {
		displayName = name
	}

	d := h.dbTimeout
	if d <= 0 {
		d = authDBTimeout
	}
	ctx, cancel := context.WithTimeout(c.Context(), d)
	defer cancel()
	notDone := func(step string, err error) error {
		return dbFailure(err, serviceUserNotDoneMessage, "create service user: could not "+step+"; nothing was changed")
	}

	tx, err := h.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return notDone("start the transaction", err)
	}
	defer releaseTx(tx, "create service user")()
	qx := h.queries.WithTx(tx)

	if err := qx.LockAccountCreation(ctx, firstUserAdvisoryLockKey); err != nil {
		return notDone("take the registration lock", err)
	}
	taken, err := qx.EmailTakenIgnoringCase(ctx, name)
	if err != nil {
		return notDone("check the name", err)
	}
	if taken {
		return fiber.NewError(fiber.StatusConflict, serviceUserTakenMessage)
	}
	user, err := qx.CreateServiceUser(ctx, db.CreateServiceUserParams{Name: name, DisplayName: displayName})
	if isDuplicateKeyError(err) {
		return fiber.NewError(fiber.StatusConflict, serviceUserTakenMessage)
	}
	if err != nil {
		return notDone("create the account", err)
	}
	roles := []string{}
	if role == "viewer" {
		if _, err := qx.AssignUserRole(ctx, db.AssignUserRoleParams{
			UserID: user.ID, RoleID: viewerRoleID, ScopeType: "global",
		}); err != nil {
			return notDone("assign the role", err)
		}
		roles = append(roles, "Viewer")
	}
	details := map[string]string{"name": user.Email, "rbac_role": role}
	audited := func() {
		raw, _ := json.Marshal(details)
		h.withFollowUp(c, func() {
			AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, "user", user.ID.String(), "service_user_created", raw)
		})
	}
	if err := tx.Commit(ctx); err != nil {
		if commitOutcomeUnknown(err) {
			details["outcome"] = "unconfirmed"
			audited()
			if isTransientDBError(err) {
				slog.Error("create service user: the commit's outcome is UNCONFIRMED", "error", err)
				return fiber.NewError(fiber.StatusServiceUnavailable, serviceUserUnconfirmedMessage)
			}
			return InternalError(fmt.Errorf("the commit's outcome is UNCONFIRMED: %w", err), serviceUserUnconfirmedMessage)
		}
		return notDone("commit", err)
	}

	audited()
	return c.Status(fiber.StatusCreated).JSON(userListResponse{
		ID:          user.ID,
		Email:       user.Email,
		DisplayName: user.DisplayName,
		Role:        user.Role,
		Roles:       roles,
		IsActive:    user.IsActive,
		AuthSource:  user.AuthSource,
		APIKeyCount: new(int64),
		CreatedAt:   user.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:   user.UpdatedAt.Format(time.RFC3339Nano),
	})
}

// serviceUser reads the account of a service user's key route. Any other account is a 404:
// a key minted for a person would act, and be audited, as that person.
func (h *APIKeyHandler) serviceUser(c fiber.Ctx, p *apischema.Params) (db.User, error) {
	id, err := parseParamUUID(p.String("id"))
	if err != nil {
		return db.User{}, err
	}
	user, err := h.queries.GetUserByID(c.Context(), id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, InternalError(err, "Failed to get the service user")
	}
	if err != nil || user.AuthSource != authSourceService {
		return db.User{}, fiber.NewError(fiber.StatusNotFound, serviceUserNotFoundMessage)
	}
	return user, nil
}

// ListForServiceUser handles GET /api/v1/service-users/:id/api-keys.
func (h *APIKeyHandler) ListForServiceUser(c fiber.Ctx, p *apischema.Params) error {
	user, err := h.serviceUser(c, p)
	if err != nil {
		return err
	}
	return h.listKeysOf(c, user.ID)
}

// CreateForServiceUser handles POST /api/v1/service-users/:id/api-keys. Whoever holds the
// key acts as the service user, so a key of one with a role beyond what manage:user can hand
// out already (Viewer, at account creation) needs manage:role, as giving that role does.
func (h *APIKeyHandler) CreateForServiceUser(c fiber.Ctx, p *apischema.Params) error {
	if err := requirePerm(c, "manage", "user"); err != nil {
		return err
	}
	user, err := h.serviceUser(c, p)
	if err != nil {
		return err
	}
	roles, err := h.queries.ListUserRoles(c.Context(), user.ID)
	if err != nil {
		return InternalError(err, "Failed to read the service user's roles")
	}
	if holdsMoreThanViewer(roles) {
		if err := requirePerm(c, "manage", "role"); err != nil {
			var fe *fiber.Error
			if errors.As(err, &fe) && fe.Code == fiber.StatusForbidden {
				return fiber.NewError(fiber.StatusForbidden, serviceKeyForbiddenMessage)
			}
			return err
		}
	}
	return h.mintKey(c, p, user.ID, func(key db.ApiKey) json.RawMessage {
		details, _ := json.Marshal(map[string]string{"key_owner_id": user.ID.String(), "key_name": key.Name})
		return details
	})
}

func holdsMoreThanViewer(roles []db.ListUserRolesRow) bool {
	for _, r := range roles {
		if r.RoleID != viewerRoleID {
			return true
		}
	}
	return false
}
