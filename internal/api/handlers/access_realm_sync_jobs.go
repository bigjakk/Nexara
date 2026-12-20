package handlers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Realm sync jobs (Datacenter > Permissions > Realms > Realm Sync Jobs): a
// scheduled sync of an LDAP or AD realm. A read is view:access; a change is
// manage:access, which is what a sync that removes users needs.
//
// A job that is enabled runs unattended, so it is held to what a real sync is
// (realmSyncRemovesOwn, guardRealmSyncReach): one that reaches the token Nexara
// authenticates with, or users of another realm, is refused with 409 unless force. A disabled job is
// held to it when run.

// syncJobFields are the names of what a job write sent, never a value.
func syncJobFields(p proxmox.RealmSyncJobParams) []string {
	var names []string
	for key, set := range map[string]bool{
		"schedule": p.Schedule != "", "scope": p.Scope != "", "comment": p.Comment != "",
		"remove-vanished": p.RemoveVanished != "", "enabled": p.Enabled != nil, "enable-new": p.EnableNew != nil,
	} {
		if set {
			names = append(names, key)
		}
	}
	slices.Sort(names)
	return names
}

func syncJobParams(p *apischema.Params) proxmox.RealmSyncJobParams {
	return proxmox.RealmSyncJobParams{
		Schedule:       p.String("schedule"),
		Scope:          p.String("scope"),
		Comment:        p.String("comment"),
		RemoveVanished: p.String("remove-vanished"),
		Enabled:        optBoolPtr(p.OptBool("enabled")),
		EnableNew:      optBoolPtr(p.OptBool("enable-new")),
	}
}

// guardRealmSyncJob holds a job that will run on its own to the guards of a real
// sync of its realm and scope. A scope left empty is the realm's defaults' when the
// job runs, which may reach users: guardRealmSyncReach counts it as reaching them.
func (h *AccessHandler) guardRealmSyncJob(c fiber.Ctx, clusterID uuid.UUID, px *proxmox.Client, realm, scope, removal string, force bool) error {
	if err := h.guardCredentialDependency(c, clusterID, force, func(ctx context.Context, o ownCredential) (string, error) {
		var groups []string
		if (syncGroupsInScope(scope) || scope == "") && o.userEntriesCount() { // "": the defaults may sync groups
			var err error
			if groups, err = userGroupsOf(ctx, px, o); err != nil {
				return "", err
			}
		}
		return realmSyncRemovesOwn(o, realm, scope, groups), nil
	}); err != nil {
		return err
	}
	// A removal left empty is the realm's defaults' when the job runs: it may remove.
	return guardRealmSyncReach(c.Context(), px, realm, scope, removal != "none", force)
}

func (h *AccessHandler) syncJobAudit(c fiber.Ctx, clusterID uuid.UUID, id, action string, details map[string]any) {
	details["resource_name"] = id
	raw, _ := json.Marshal(details)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_realm_sync_job", id, action, raw)
	h.publishAccessChange(c.Context(), clusterID, "pve_realm_sync_job", id, action)
}

// ListRealmSyncJobs handles GET /clusters/:cluster_id/access/realm-sync-jobs.
func (h *AccessHandler) ListRealmSyncJobs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	jobs, err := px.GetRealmSyncJobs(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, jobs)
}

// GetRealmSyncJob handles GET /clusters/:cluster_id/access/realm-sync-jobs/:job_id.
func (h *AccessHandler) GetRealmSyncJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	job, err := px.GetRealmSyncJob(c.Context(), p.String("job_id"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(job)
}

// CreateRealmSyncJob handles POST /clusters/:cluster_id/access/realm-sync-jobs.
func (h *AccessHandler) CreateRealmSyncJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	id, req, force := p.String("job_id"), syncJobParams(p), p.Bool("force")
	req.Realm = p.String("realm")
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if req.Enabled == nil || *req.Enabled {
		if err := h.guardRealmSyncJob(c, clusterID, px, req.Realm, req.Scope, req.RemoveVanished, force); err != nil {
			return err
		}
	}
	if err := px.CreateRealmSyncJob(c.Context(), id, req); err != nil {
		return mapProxmoxError(err)
	}
	h.syncJobAudit(c, clusterID, id, "created", map[string]any{
		"realm": req.Realm, "scope": req.Scope, "fields": syncJobFields(req), "forced": force,
	})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok", "job_id": id})
}

// UpdateRealmSyncJob handles PUT /clusters/:cluster_id/access/realm-sync-jobs/:job_id.
// The job is read first: its realm is fixed, and what it will be (enabled, scope)
// is what the guard looks at.
func (h *AccessHandler) UpdateRealmSyncJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	id, req, force := p.String("job_id"), syncJobParams(p), p.Bool("force")
	req.Delete = p.Strings("delete")
	for _, key := range req.Delete {
		if !slices.Contains(proxmox.DeletableRealmSyncJobKeys, key) {
			return fiber.NewError(fiber.StatusBadRequest, key+" cannot be cleared on a realm sync job")
		}
	}
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	stored, err := px.GetRealmSyncJob(c.Context(), id)
	if err != nil {
		return mapProxmoxError(err)
	}
	enabled := stored.IsEnabled()
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if slices.Contains(req.Delete, "enabled") {
		enabled = true
	}
	scope, removal := stored.Scope, stored.RemoveVanished
	if req.Scope != "" {
		scope = req.Scope
	}
	if req.RemoveVanished != "" {
		removal = req.RemoveVanished
	}
	if slices.Contains(req.Delete, "remove-vanished") {
		removal = ""
	}
	if enabled {
		if err := h.guardRealmSyncJob(c, clusterID, px, stored.Realm, scope, removal, force); err != nil {
			return err
		}
	}
	if err := px.UpdateRealmSyncJob(c.Context(), id, req); err != nil {
		return mapProxmoxError(err)
	}
	h.syncJobAudit(c, clusterID, id, "updated", map[string]any{
		"realm": stored.Realm, "fields": syncJobFields(req), "cleared": req.Delete, "forced": force,
	})
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteRealmSyncJob handles DELETE /clusters/:cluster_id/access/realm-sync-jobs/:job_id.
func (h *AccessHandler) DeleteRealmSyncJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	id := strings.TrimSpace(p.String("job_id"))
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := px.DeleteRealmSyncJob(c.Context(), id); err != nil {
		return mapProxmoxError(err)
	}
	h.syncJobAudit(c, clusterID, id, "deleted", map[string]any{})
	return c.SendStatus(fiber.StatusNoContent)
}
