package handlers

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The ACL, the roles and the second factors of a PBS server, and Show
// Permissions. An ACL write also needs manage:access, as every write of the
// access area does (pbs_access.go), and delete:pbs when it removes an entry.

// pbsTFAPasswordRefusal is what a non-root token gets for a second-factor edit:
// PBS asks the password of the token's user, and Nexara holds none.
const pbsTFAPasswordRefusal = "PBS asks for the password of the token's user for this change, and Nexara holds " +
	"none. Use PBS's own interface, or a root@pam token."

// pbsAuthIDParts splits an auth id as PBS does: a token id is user@realm!name,
// split at the last "!" after the last "@" (a user's name may hold a "!", a
// realm and a token name cannot). A user's id has no token.
func pbsAuthIDParts(authID string) (user, token string) {
	at := strings.LastIndex(authID, "@")
	bang := strings.LastIndex(authID, "!")
	if at < 0 || bang < at {
		return authID, ""
	}
	return authID[:bang], authID[bang+1:]
}

// pbsACLNarrowingRefusal is the 409 of an ACL write, a grant or a removal, that
// names Nexara's own token or its user, as PVE's guard is: a role on a deeper
// path replaces the one inherited, and a grant that does not propagate narrows
// the same way, so no write for them is safe to judge from its fields. force
// goes ahead.
func pbsACLNarrowingRefusal(force bool, ownTokenID, authID string) error {
	if force || authID == "" {
		return nil
	}
	user, token := pbsAuthIDParts(authID)
	if _, conflict := selfCredentialSubject(ownTokenID, user, token); !conflict {
		return nil
	}
	return credentialGuardRefusal("This changes the permissions of the token Nexara uses for this PBS server, " +
		"or of its user, and may narrow what Nexara can do. Retry with force=true to proceed anyway.")
}

// ListPBSACL handles GET /api/v1/pbs-servers/:pbs_id/access/acl.
func (h *BackupHandler) ListPBSACL(c fiber.Ctx, p *apischema.Params) error {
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
	exact, _ := p.OptBool("exact")
	entries, _, err := client.ListACL(c.Context(), p.String("path"), exact)
	if err != nil {
		return mapPBSHostError(err, "acl")
	}
	return RespondItems(c, entries)
}

// ListPBSRoles handles GET /api/v1/pbs-servers/:pbs_id/access/roles.
func (h *BackupHandler) ListPBSRoles(c fiber.Ctx, p *apischema.Params) error {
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
	roles, err := client.ListRoles(c.Context())
	if err != nil {
		return mapPBSHostError(err, "")
	}
	return RespondItems(c, roles)
}

// ListPBSTFA handles GET /api/v1/pbs-servers/:pbs_id/access/tfa.
func (h *BackupHandler) ListPBSTFA(c fiber.Ctx, p *apischema.Params) error {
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
	users, err := client.ListTFA(c.Context())
	if err != nil {
		return mapPBSHostError(err, "users")
	}
	return RespondItems(c, users)
}

// GetPBSAccessPermissions handles GET /api/v1/pbs-servers/:pbs_id/access/permissions:
// PBS's own map of ACL path to privilege to propagate bit, for the token's own
// auth id, or for auth_id (PBS asks Sys.Audit on /access for another's), on path
// or on every path holding an ACL.
func (h *BackupHandler) GetPBSAccessPermissions(c fiber.Ctx, p *apischema.Params) error {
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
	perms, err := client.ListPermissions(c.Context(), p.String("auth_id"), p.String("path"))
	if err != nil {
		// PBS answers a 400 ("not allowed to list permissions of …") to a caller
		// without Sys.Audit on /access: a refusal, worded as the others are.
		if sentence := err.Error(); strings.Contains(sentence, "not allowed to list permissions") {
			return mapPBSHostError(fmt.Errorf("%w: not allowed to list permissions of %s", proxmox.ErrForbidden,
				p.String("auth_id")), "access")
		}
		return mapPBSHostError(err, "access")
	}
	return c.JSON(perms)
}

// UpdatePBSACL handles PUT /api/v1/pbs-servers/:pbs_id/access/acl.
func (h *BackupHandler) UpdatePBSACL(c fiber.Ctx, p *apischema.Params) error {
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
	remove := p.Bool("delete")
	if remove {
		if err := requirePBSScopePerm(c, scope, "delete", "pbs"); err != nil {
			return err
		}
	}
	path, role, authID := p.String("path"), p.String("role"), p.String("auth-id")
	own, err := h.pbsOwnTokenID(c, pbsID)
	if err != nil {
		return err
	}
	if err := pbsACLNarrowingRefusal(p.Bool("force"), own, authID); err != nil {
		return err
	}
	form := url.Values{"path": {path}, "role": {role}, "auth-id": {authID}}
	if propagate, ok := p.OptBool("propagate"); ok {
		form.Set("propagate", strconv.FormatBool(propagate))
	}
	if remove {
		form.Set("delete", "true")
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.UpdateACL(c.Context(), form); err != nil {
		return mapPBSWriteError(err, "acl-act")
	}
	action := "pbs_acl_granted"
	if remove {
		action = "pbs_acl_removed"
	}
	h.auditPBS(c, scope, pbsID, "", action, map[string]any{
		"resource_name": authID, "path": path, "auth_id": authID, "role": role,
	})
	return c.JSON(fiber.Map{"status": "updated"})
}

// pbsTFAWriteError answers a failed second-factor change: PBS's 401 for a
// caller that is not root@pam is its own sentence, "missing password", which
// says nothing of what to do.
func pbsTFAWriteError(err error) error {
	if strings.Contains(pbsRefusalSentence(err), "missing password") {
		return fiber.NewError(fiber.StatusForbidden, pbsTFAPasswordRefusal)
	}
	return mapPBSWriteError(err, "users-act")
}

// UpdatePBSTFAEntry handles PUT /api/v1/pbs-servers/:pbs_id/access/tfa/:userid/:entry_id.
func (h *BackupHandler) UpdatePBSTFAEntry(c fiber.Ctx, p *apischema.Params) error {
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
	id, err := accessParam(p.String("entry_id"), "entry_id")
	if err != nil {
		return err
	}
	form := url.Values{}
	if v, ok := p.OptString("description"); ok {
		form.Set("description", v)
	}
	if on, ok := p.OptBool("enable"); ok {
		form.Set("enable", strconv.FormatBool(on))
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.UpdateTFAEntry(c.Context(), userid, id, form); err != nil {
		return pbsTFAWriteError(err)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_tfa_updated", map[string]any{
		"resource_name": userid, "userid": userid, "entry_id": id, "fields": auditFieldNames(form),
	})
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeletePBSTFAEntry handles DELETE /api/v1/pbs-servers/:pbs_id/access/tfa/:userid/:entry_id.
func (h *BackupHandler) DeletePBSTFAEntry(c fiber.Ctx, p *apischema.Params) error {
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
	id, err := accessParam(p.String("entry_id"), "entry_id")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.DeleteTFAEntry(c.Context(), userid, id); err != nil {
		return pbsTFAWriteError(err)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_tfa_deleted", map[string]any{
		"resource_name": userid, "userid": userid, "entry_id": id,
	})
	return c.JSON(fiber.Map{"status": "deleted"})
}
