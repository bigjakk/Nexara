package handlers

import (
	"net/url"
	"slices"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
)

// GetDatastoreConfig handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/config
func (h *BackupHandler) GetDatastoreConfig(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	store := p.String("store")

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	config, err := client.GetDatastoreConfig(c.Context(), store)
	if err != nil {
		return mapProxmoxError(err)
	}

	return c.JSON(config)
}

// pbsDatastoreTextOptions and pbsDatastoreFlagOptions are the datastore
// options a change may set (registry_pbs_datastore.go declares them), under
// PBS's own names.
var (
	pbsDatastoreTextOptions = []string{"comment", "gc-schedule", "notify", "notify-user", "notification-mode"}
	pbsDatastoreFlagOptions = []string{"verify-new"}
)

// UpdateDatastoreConfig handles PUT /api/v1/pbs-servers/:pbs_id/datastores/:store/config.
// PBS is sent only what the caller named, so a change made from a stale read
// is refused for its digest (409, mapPBSConfigError) rather than overwriting
// what changed since.
func (h *BackupHandler) UpdateDatastoreConfig(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	store := p.String("store")
	form := datastoreOptionsForm(p)

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.UpdateDatastoreConfig(c.Context(), store, form); err != nil {
		return mapPBSConfigError(err)
	}

	// The names, never the comment's text; the schedule, which a History reader
	// wants to see, by value ("" once it is cleared).
	details := map[string]any{"fields": auditFieldNames(form)}
	if schedule, ok := form["gc-schedule"]; ok {
		details["gc_schedule"] = schedule[0]
	} else if slices.Contains(form["delete"], "gc-schedule") {
		details["gc_schedule"] = ""
	}
	h.auditPBS(c, cluster, pbsID, store, "datastore_options_updated", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_options_updated")

	return c.JSON(fiber.Map{"status": "updated"})
}

// datastoreOptionsForm is the form a datastore options change sends PBS: each
// option the caller named, a flag as true or false, the options to clear as repeated
// delete keys, as PBS's GUI sends a list, and the digest.
func datastoreOptionsForm(p *apischema.Params) url.Values {
	form := url.Values{}
	for _, key := range pbsDatastoreTextOptions {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range pbsDatastoreFlagOptions {
		if on, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(on))
		}
	}
	for _, key := range p.Strings("delete") {
		form.Add("delete", key)
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	return form
}

// GetGCStatus handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/gc: the
// datastore's garbage collection status, read live and answered as PBS gives it.
func (h *BackupHandler) GetGCStatus(c fiber.Ctx, p *apischema.Params) error {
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

	status, err := client.GetGCStatus(c.Context(), p.String("store"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(status)
}
