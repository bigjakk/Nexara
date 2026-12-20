package handlers

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The access control of a PBS server: users, API tokens, ACL entries, roles and
// two-factor entries, read and changed on the server itself. Each route gates
// through requirePBSHostPerm (resource pbs) and, for a write, also on
// manage:access through requirePBSScopePerm, on the scope the first returned.
//
// Secrets: a password is a request field and goes to PBS only; a token's secret
// is in a mutation's answer only (pbs_access_token.go). Neither is audited, and
// this file joins identitySecretFiles for that reason.

// pbsOwnTokenID is the id of the API token Nexara uses on this server, as its
// row holds it, for the guards that refuse to cut Nexara off.
func (h *BackupHandler) pbsOwnTokenID(c fiber.Ctx, pbsID uuid.UUID) (string, error) {
	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}
	return server.TokenID, nil
}

// pbsSelfCredentialRefusal is the 409 of a change that would cut Nexara off
// from the server: it deletes, disables or expires the user that owns Nexara's
// token (tokenid empty), or deletes, disables, expires or regenerates the token
// itself. force goes ahead, as the PVE guard's does (selfCredentialSubject).
func pbsSelfCredentialRefusal(force bool, ownTokenID, userid, tokenid string) error {
	if force {
		return nil
	}
	subject, conflict := selfCredentialSubject(ownTokenID, userid, tokenid)
	if !conflict {
		return nil
	}
	return credentialGuardRefusal("This is the " + subject + " Nexara uses to reach this PBS server. " +
		"Continuing can cut Nexara off until its token is replaced in Nexara. Retry with force=true to proceed anyway.")
}

// pbsAccessWriteScope is the second gate of a write on a PBS server's access
// control, manage:access, on the scope the host gate returned. The host gate
// stays in each handler, where its literal action is what the route guard reads.
func (h *BackupHandler) pbsAccessWriteScope(c fiber.Ctx, scope pgtype.UUID) error {
	return requirePBSScopePerm(c, scope, "manage", "access")
}

// ListPBSUsers handles GET /api/v1/pbs-servers/:pbs_id/access/users.
func (h *BackupHandler) ListPBSUsers(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	withTokens, _ := p.OptBool("include_tokens")
	users, _, err := client.ListUsers(c.Context(), withTokens)
	if err != nil {
		return mapPBSHostError(err, "users")
	}
	return RespondItems(c, users)
}

// GetPBSUser handles GET /api/v1/pbs-servers/:pbs_id/access/users/:userid.
func (h *BackupHandler) GetPBSUser(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	user, _, err := client.GetUser(c.Context(), userid)
	if err != nil {
		return mapPBSHostError(err, "users")
	}
	return c.JSON(user)
}

// ListPBSRealms handles GET /api/v1/pbs-servers/:pbs_id/access/domains.
func (h *BackupHandler) ListPBSRealms(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	realms, err := client.ListRealms(c.Context())
	if err != nil {
		return mapPBSHostError(err, "")
	}
	return RespondItems(c, realms)
}

// pbsUserTextFields are the text properties of a user.
var pbsUserTextFields = []string{"comment", "email", "firstname", "lastname"}

// pbsUserForm is the form a user create or change sends PBS: each property the
// caller named, an enable flag as true or false, the properties to clear as
// repeated delete keys, and the digest.
func pbsUserForm(p *apischema.Params) url.Values {
	form := url.Values{}
	for _, key := range pbsUserTextFields {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	if on, ok := p.OptBool("enable"); ok {
		form.Set("enable", strconv.FormatBool(on))
	}
	if n, ok := p.OptInt("expire"); ok {
		form.Set("expire", strconv.FormatInt(n, 10))
	}
	return form
}

// CreatePBSUser handles POST /api/v1/pbs-servers/:pbs_id/access/users.
func (h *BackupHandler) CreatePBSUser(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	userid := p.String("userid")
	form := pbsUserForm(p)
	form.Set("userid", userid)
	password, hasPassword := p.OptString("password")
	if hasPassword {
		form.Set("password", password)
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	details := map[string]any{"resource_name": userid, "userid": userid, "password_set": hasPassword}
	// Whether the user exists before the create, so a refusal of a user that
	// already exists is not taken for a refused password on one just created.
	existed := false
	if hasPassword {
		_, _, readErr := client.GetUser(c.Context(), userid)
		existed = readErr == nil
	}
	if err := client.CreateUser(c.Context(), form); err != nil {
		// PBS saves the user before it sets the password: a refused password
		// leaves the user created, which History must say, with no password.
		if hasPassword && !existed {
			if _, _, readErr := client.GetUser(c.Context(), userid); readErr == nil {
				details["password_set"] = false
				details["fields"] = pbsFormFields(form)
				h.auditPBS(c, scope, pbsID, "", "pbs_user_created", details)
				return pbsWithNote(mapPBSHostError(err, "users-act"), "The user was created without a password.")
			}
		}
		return mapPBSHostError(err, "users-act")
	}
	details["fields"] = pbsFormFields(form)
	h.auditPBS(c, scope, pbsID, "", "pbs_user_created", details)
	return c.JSON(fiber.Map{"status": "created", "userid": userid})
}

// pbsFormFields are the names of what a form sends, with the credential keys
// left out: a History reader may see which properties a change set, never a value.
func pbsFormFields(form url.Values) []string {
	out := form.Clone()
	for _, key := range []string{"password", "userid", "digest"} {
		out.Del(key)
	}
	if names := auditFieldNames(out); names != nil {
		return names
	}
	return []string{}
}

// pbsWithNote adds a sentence to a mapped error's message, keeping its status
// (the error is the mapper's own, made for this request).
func pbsWithNote(err error, note string) error {
	var fe *fiber.Error
	if errors.As(err, &fe) {
		fe.Message += " " + note
	}
	return err
}

// UpdatePBSUser handles PUT /api/v1/pbs-servers/:pbs_id/access/users/:userid.
func (h *BackupHandler) UpdatePBSUser(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	form := pbsUserForm(p)
	for _, key := range p.Strings("delete") {
		form.Add("delete", key)
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	// Disabling or expiring the user takes its token's access with it.
	if disables := form.Get("enable") == "false" || form.Get("expire") != "" && form.Get("expire") != "0"; disables {
		own, err := h.pbsOwnTokenID(c, pbsID)
		if err != nil {
			return err
		}
		if err := pbsSelfCredentialRefusal(p.Bool("force"), own, userid, ""); err != nil {
			return err
		}
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.UpdateUser(c.Context(), userid, form); err != nil {
		return mapPBSWriteError(err, "users-act")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_user_updated", map[string]any{
		"resource_name": userid, "userid": userid, "fields": auditFieldNames(form),
	})
	return c.JSON(fiber.Map{"status": "updated"})
}

// UnlockPBSUserTFA handles PUT /api/v1/pbs-servers/:pbs_id/access/users/:userid/unlock-tfa.
func (h *BackupHandler) UnlockPBSUserTFA(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	wasLocked, err := client.UnlockUserTFA(c.Context(), userid)
	if err != nil {
		// PBS's unlock (proxmox-tfa) says "no such user" for a user with no second-factor entry:
		// nothing was locked, which is not a missing PBS user. Only the user read tells the two
		// apart, as for Proxmox VE (UnlockAccessUserTFA).
		if !strings.Contains(err.Error(), "no such user") {
			return mapPBSHostError(err, "users-act")
		}
		if _, _, uerr := client.GetUser(c.Context(), userid); uerr != nil {
			return pbsUserReadError(uerr)
		}
		wasLocked = false
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_user_tfa_unlocked", map[string]any{
		"resource_name": userid, "userid": userid, "was_locked": wasLocked,
	})
	return c.JSON(fiber.Map{"status": "unlocked", "was_locked": wasLocked})
}

// pbsUserReadError answers a failed read of one PBS user: PBS's "no such user" is 404.
func pbsUserReadError(err error) error {
	if errors.Is(err, proxmox.ErrNotFound) || strings.Contains(err.Error(), "no such user") {
		return fiber.NewError(fiber.StatusNotFound, "No such user")
	}
	return mapPBSHostError(err, "users")
}

// DeletePBSUser handles DELETE /api/v1/pbs-servers/:pbs_id/access/users/:userid.
func (h *BackupHandler) DeletePBSUser(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	own, err := h.pbsOwnTokenID(c, pbsID)
	if err != nil {
		return err
	}
	if err := pbsSelfCredentialRefusal(p.Bool("force"), own, userid, ""); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	digest, _ := p.OptString("digest")
	if err := client.DeleteUser(c.Context(), userid, digest); err != nil {
		return mapPBSWriteError(err, "users-act")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_user_deleted", map[string]any{"resource_name": userid, "userid": userid})
	return c.JSON(fiber.Map{"status": "deleted"})
}

// mapPBSWriteError answers a failed write that sent a digest: PBS's refusal of
// the caller keeps its sentence and the privilege the screen needs
// (mapPBSHostError), a stale digest is 409 and anything else mapProxmoxError's
// (mapPBSConfigError).
func mapPBSWriteError(err error, needID string) error {
	if errors.Is(err, proxmox.ErrForbidden) {
		return mapPBSHostError(err, needID)
	}
	return mapPBSConfigError(err)
}
