package handlers

import (
	"context"
	"net/url"
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Storage plugin metadata (see registerStoragePluginEndpoints). The list holds
// schemas, never a storage's values. A third-party plugin's sensitive settings
// are named by that schema; a create carries their values to Proxmox and no
// further: not into the response, an audit row (which names the storage and its
// type alone) or an error text (customStorageClient).

// ListStoragePlugins handles GET /clusters/:cluster_id/plugins/storage. A node
// that does not have the call (before Proxmox VE 9.2.29) answers an empty
// list, which the dialogs read as "use the built-in tables".
func (h *StorageHandler) ListStoragePlugins(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	origin, _ := p.OptString("origin")
	plugins, err := px.ListStoragePlugins(c.Context(), origin)
	if err != nil {
		if proxmox.IsStoragePluginsUnavailable(err) {
			return RespondItems(c, []proxmox.StoragePlugin{})
		}
		return mapProxmoxError(err)
	}
	return RespondItems(c, plugins)
}

// storageWriteUnscrubbed are the form keys of a third-party plugin's write that
// hold nothing secret: every other value of it is scrubbed from an error text.
var storageWriteUnscrubbed = map[string]bool{
	"storage": true, "type": true, "content": true, "nodes": true, "disable": true,
}

// storageWriteClient is the client a storage create or update sends with. It
// asks Proxmox for its plugins and, for a type it lists, treats that plugin's
// sensitive settings as secrets, so a refusal that repeats one is scrubbed like a
// password is (the built-in types' own lists apply regardless).
//
// A third-party plugin is held to more, because its schema is only as honest as
// the plugin: every value of its write except those named in
// storageWriteUnscrubbed is scrubbed, whatever the schema calls sensitive.
//
// A create of a type that is not a built-in one must name a plugin Proxmox
// lists as installed separately (origin custom), else 400: the schema's pattern
// only bounds the spelling, and an unknown name would reach Proxmox as a
// parameter error that repeats the settings.
func storageWriteClient(ctx context.Context, px *proxmox.Client, storageType string, form url.Values, create bool) (*proxmox.Client, error) {
	builtin := slices.Contains(StorageTypes, storageType)
	plugins, err := px.ListStoragePlugins(ctx, "")
	switch {
	case err != nil && builtin:
		// An older node, or a read that failed: the built-in secret lists apply.
		return px, nil
	case err != nil && create && !proxmox.IsStoragePluginsUnavailable(err):
		return nil, mapProxmoxError(err)
	case err != nil && create:
		return nil, fiber.NewError(fiber.StatusBadRequest, "Unknown storage type")
	}
	var plugin *proxmox.StoragePlugin
	for i := range plugins {
		if plugins[i].Type == storageType {
			plugin = &plugins[i]
		}
	}
	if create && !builtin && (plugin == nil || plugin.Origin != "custom") {
		return nil, fiber.NewError(fiber.StatusBadRequest, "Unknown storage type")
	}
	var keys []string
	if plugin != nil {
		keys = plugin.SensitiveProperties()
	}
	// A type that is not built in, listed or not (an update whose listing failed),
	// has every value of its write scrubbed.
	if !builtin {
		for key := range form {
			if !storageWriteUnscrubbed[key] {
				keys = append(keys, key)
			}
		}
	}
	return px.WithSecretKeys(keys), nil
}
