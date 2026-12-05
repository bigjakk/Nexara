package handlers

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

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
	pbsDatastoreTextOptions = []string{
		"comment", "gc-schedule", "notify", "notify-user", "notification-mode", "maintenance-mode", "tuning",
		"max-snapshot-time-skew", "notification-thresholds", "counter-reset-schedule",
	}
	pbsDatastoreFlagOptions = []string{"verify-new", "gc-on-unmount"}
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
	// PBS sets its other maintenance types itself (delete, unmount,
	// s3-refresh), and refuses to clear one set any other way.
	if mode, ok := form["maintenance-mode"]; ok && !settableMaintenance[maintenanceType(mode[0])] {
		return fiber.NewError(fiber.StatusBadRequest,
			"maintenance-mode: only read-only and offline can be set; delete ends a maintenance")
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.UpdateDatastoreConfig(c.Context(), store, form); err != nil {
		return mapPBSConfigError(err)
	}

	// The names, never the comment's text; the schedule and the maintenance
	// type, which a History reader wants to see, by value ("" once cleared).
	details := map[string]any{"fields": auditFieldNames(form)}
	auditOptionValue(details, form, "gc-schedule", "gc_schedule", func(v string) string { return v })
	auditOptionValue(details, form, "maintenance-mode", "maintenance_type", maintenanceType)
	h.auditPBS(c, cluster, pbsID, store, "datastore_options_updated", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_options_updated")

	return c.JSON(fiber.Map{"status": "updated"})
}

// auditOptionValue records under detail what the change set option key to,
// read through value, or "" when it clears the option.
func auditOptionValue(details map[string]any, form url.Values, key, detail string, value func(string) string) {
	if set, ok := form[key]; ok {
		details[detail] = value(set[0])
	} else if slices.Contains(form["delete"], key) {
		details[detail] = ""
	}
}

// settableMaintenance are the maintenance types an operator sets, the ones
// PBS's editor offers (www/window/MaintenanceOptions.js).
var settableMaintenance = map[string]bool{"read-only": true, "offline": true}

// maintenanceType is the type a maintenance-mode property string names: its
// type key, or the default key's bare segment. It splits at the commas outside
// quotes, as proxmox-schema's parser does, so a message holding ",type=…"
// names no type.
func maintenanceType(mode string) string {
	var segment strings.Builder
	quoted, escaped := false, false
	for _, r := range mode + "," {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			key, value, keyed := strings.Cut(segment.String(), "=")
			key = strings.TrimSpace(key)
			if !keyed && key != "" {
				return key
			}
			if keyed && key == "type" {
				return strings.TrimSpace(value)
			}
			segment.Reset()
			continue
		}
		segment.WriteRune(r)
	}
	return ""
}

// datastoreSettingsForm is the options of a datastore the caller named, under
// PBS's names, a flag as true or false: what a create and a change both send.
func datastoreSettingsForm(p *apischema.Params) url.Values {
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
	return form
}

// datastoreOptionsForm is the form a datastore options change sends PBS: each
// option the caller named, the options to clear as repeated delete keys, as
// PBS's GUI sends a list, and the digest.
func datastoreOptionsForm(p *apischema.Params) url.Values {
	form := datastoreSettingsForm(p)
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
