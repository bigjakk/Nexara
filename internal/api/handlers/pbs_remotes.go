package handlers

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A PBS server's remotes (proxmox-backup src/api2/config/remote.rs). The password
// is request-only: it goes to PBS and nowhere else, never into an audit row, a
// response or an error text (proxmox.extraSecretFormKeys scrubs both).

// pbsRemoteText, pbsRemoteCounts and pbsRemoteFlags are the settings a write may
// set, under PBS's names, by the kind of value.
var (
	pbsRemoteText   = []string{"host", "auth-id", "password", "fingerprint", "comment"}
	pbsRemoteCounts = []string{"port"}
	pbsRemoteFlags  = []string{"use-node-proxy"}
)

// pbsRemoteRedirectKeys decide where a remote's stored password is sent, or how
// the connection is vouched for: changing, or clearing, any of them without a new
// password would aim the stored one somewhere the operator never entered it.
var pbsRemoteRedirectKeys = []string{"host", "port", "fingerprint", "use-node-proxy"}

// pbsRemoteInUseSentence is what PBS says when a remote is deleted while a sync
// job uses it (config/remote.rs delete_remote).
const pbsRemoteInUseSentence = "is used by sync job"

// pbsRemoteForm is the form a create or an update sends PBS: each setting the
// caller named. The name, the delete list and the digest are the caller's to add.
func pbsRemoteForm(p *apischema.Params) url.Values {
	form := url.Values{}
	for _, key := range pbsRemoteText {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range pbsRemoteCounts {
		if v, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(v, 10))
		}
	}
	for _, key := range pbsRemoteFlags {
		if v, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(v))
		}
	}
	return form
}

// pbsRemoteRedirected is the redirect keys an update sets or clears.
func pbsRemoteRedirected(form url.Values) []string {
	var keys []string
	for _, key := range pbsRemoteRedirectKeys {
		if form.Has(key) || slices.Contains(form["delete"], key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// pbsRemoteAuditFields are the names of the settings a write sent, the password
// left out.
func pbsRemoteAuditFields(form url.Values) []string {
	return slices.DeleteFunc(auditFieldNames(form), func(name string) bool { return name == "password" })
}

// pbsRemoteView is a remote as a read answers it: PBS's names, no password, and
// the save token of remote.cfg in place of its digest.
type pbsRemoteView struct {
	proxmox.PBSRemote
	SaveToken string `json:"save_token"`
}

// GetPBSRemote handles GET /api/v1/pbs-servers/:pbs_id/remotes/:remote.
func (h *BackupHandler) GetPBSRemote(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	remote, digest, err := client.GetRemote(ctx, p.String("remote"))
	if err != nil {
		return mapPBSHostError(err, "remotes")
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgRemote, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsRemoteView{PBSRemote: *remote, SaveToken: token})
}

// CreatePBSRemote handles POST /api/v1/pbs-servers/:pbs_id/remotes.
func (h *BackupHandler) CreatePBSRemote(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	form := pbsRemoteForm(p)
	name := p.String("name")
	form.Set("name", name)
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.CreateRemote(c.Context(), form); err != nil {
		return mapPBSHostError(err, "remotes-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_remote_created", map[string]any{
		"resource_name": name, "host": auditSafe(form.Get("host"))})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_remote_created")
	return c.JSON(fiber.Map{"status": "created"})
}

// UpdatePBSRemote handles PUT /api/v1/pbs-servers/:pbs_id/remotes/:remote. A key
// left out stays as it is; the save token stands for the remote.cfg the form was
// read from, in place of its digest.
func (h *BackupHandler) UpdatePBSRemote(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	form := pbsRemoteForm(p)
	if err := pbsDeleteList(p, form); err != nil {
		return err
	}
	name := p.String("remote")
	if keys := pbsRemoteRedirected(form); len(keys) > 0 && !form.Has("password") {
		details := pbsRemoteAuditDetails(name, form)
		details["fields"] = keys
		h.auditPBS(c, scope, pbsID, "", "pbs_credential_redirect_refused", details)
		return errCredentialRedirect("remote's host or connection settings", "password")
	}
	// A new password is pinned to the remote.cfg the caller read, so it cannot
	// follow a host that was changed meanwhile.
	if form.Has("password") && optStr(p, "save_token") == "" {
		return fiber.NewError(fiber.StatusBadRequest, "A new password needs the save_token of the read it was entered against.")
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := h.requireRemoteJobsVanishedPerm(c, scope, client, pbsID, name, form); err != nil {
		return err
	}
	digest, err := h.pbsRemoteSaveDigest(c.Context(), client, pbsID, name, optStr(p, "save_token"))
	if err != nil {
		return err
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := client.UpdateRemote(c.Context(), name, form); err != nil {
		return mapPBSConfigWriteError(err, "remotes-write")
	}
	details := pbsRemoteAuditDetails(name, form)
	details["fields"] = pbsRemoteAuditFields(form)
	details["password_changed"] = form.Has("password")
	h.auditPBS(c, scope, pbsID, "", "pbs_remote_updated", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_remote_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// pbsRemoteAuditDetails names the remote and the connection values a write sets
// (never the password), so a redirect can be traced.
func pbsRemoteAuditDetails(name string, form url.Values) map[string]any {
	details := map[string]any{"resource_name": name}
	for _, key := range []string{"host", "port", "auth-id", "use-node-proxy"} {
		if form.Has(key) {
			details[key] = auditSafe(form.Get(key))
		}
	}
	return details
}

// requireRemoteJobsVanishedPerm: repointing a remote (host, port or auth-id set,
// or the port cleared) moves every sync job on it to a new source, and a job
// with remove-vanished then deletes the local groups the new source lacks. So
// it needs delete:backup when any job of this remote removes vanished, or when
// that cannot be told: PBS's live list, else the collected one, else refused.
func (h *BackupHandler) requireRemoteJobsVanishedPerm(c fiber.Ctx, scope pgtype.UUID, client *proxmox.PBSClient, pbsID uuid.UUID,
	name string, form url.Values) error {
	if !form.Has("host") && !form.Has("port") && !form.Has("auth-id") && !slices.Contains(form["delete"], "port") {
		return nil
	}
	ctx := c.Context()
	removes := false
	if jobs, err := client.GetSyncJobs(ctx); err == nil {
		for i := range jobs {
			if jobs[i].Remote != name {
				continue
			}
			on, known := h.syncJobRemovesVanished(ctx, pbsID, jobs[i].ID, &jobs[i])
			removes = removes || on || !known
		}
	} else if rows, err := h.queries.ListPBSSyncJobsByServer(ctx, pbsID); err == nil {
		for _, row := range rows {
			if row.Remote != name {
				continue
			}
			on, known := h.syncJobRemovesVanished(ctx, pbsID, row.JobID, nil)
			removes = removes || on || !known
		}
	} else {
		removes = true
	}
	if !removes {
		return nil
	}
	if err := requirePBSScopePerm(c, scope, "delete", "backup"); err != nil {
		return fiber.NewError(fiber.StatusForbidden,
			"Changing this remote's host, port or auth id moves its sync jobs to a new source, and one removes vanished groups: that needs delete:backup.")
	}
	return nil
}

// pbsRemoteSaveDigest turns a save token into the digest of remote.cfg PBS compares.
func (h *BackupHandler) pbsRemoteSaveDigest(ctx context.Context, client *proxmox.PBSClient, pbsID uuid.UUID,
	name, token string) (string, error) {
	return pbsConfigSaveDigest(ctx, h.encryptionKey, pbsID, pbsCfgRemote, token,
		func(ctx context.Context) (string, error) {
			_, fresh, err := client.GetRemote(ctx, name)
			return fresh, err
		})
}

// DeletePBSRemote handles DELETE /api/v1/pbs-servers/:pbs_id/remotes/:remote.
func (h *BackupHandler) DeletePBSRemote(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	name := p.String("remote")
	digest, err := h.pbsRemoteSaveDigest(c.Context(), client, pbsID, name, optStr(p, "save_token"))
	if err != nil {
		return err
	}
	if err := client.DeleteRemote(c.Context(), name, digest); err != nil {
		var apiErr *proxmox.APIError
		if errors.As(err, &apiErr) && strings.Contains(apiErr.Message, pbsRemoteInUseSentence) {
			return fiber.NewError(fiber.StatusConflict, strings.TrimSpace(apiErr.Message))
		}
		return mapPBSConfigWriteError(err, "remotes-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_remote_deleted", map[string]any{"resource_name": name})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_remote_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}
