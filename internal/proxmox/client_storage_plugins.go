package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

// StoragePluginProperty is one setting of a storage plugin's schema, as
// GET /plugins/storage/plugin answers it (pve-storage API2/Plugins/Storage/Plugin.pm):
// the property's own JSON-schema keys plus the flags Proxmox adds. Sensitive is
// the one that matters here: a sensitive value is handed to the plugin's hooks,
// never stored in storage.cfg, and so can never be read back.
type StoragePluginProperty struct {
	Type        string   `json:"type"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	// Default is the schema's default as text ("120"; a boolean as "1" or "0").
	Default   string   `json:"default,omitempty"`
	Minimum   *float64 `json:"minimum,omitempty"`
	Maximum   *float64 `json:"maximum,omitempty"`
	MinLength *int     `json:"min_length,omitempty"`
	MaxLength *int     `json:"max_length,omitempty"`
	Pattern   string   `json:"pattern,omitempty"`
	Optional  bool     `json:"optional"`
	Fixed     bool     `json:"fixed"`
	Sensitive bool     `json:"sensitive"`
	Advanced  bool     `json:"advanced"`
	Hidden    bool     `json:"hidden"`
}

// UnmarshalJSON reads Proxmox's property, whose flags arrive as 0/1 and whose
// default may be a string, a number or a boolean.
func (p *StoragePluginProperty) UnmarshalJSON(b []byte) error {
	var raw struct {
		Type        string          `json:"type"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Enum        []any           `json:"enum"`
		Default     json.RawMessage `json:"default"`
		Minimum     *float64        `json:"minimum"`
		Maximum     *float64        `json:"maximum"`
		MinLength   *int            `json:"minLength"`
		MaxLength   *int            `json:"maxLength"`
		Pattern     string          `json:"pattern"`
		Optional    FlexBool        `json:"optional"`
		Fixed       FlexBool        `json:"fixed"`
		Sensitive   FlexBool        `json:"sensitive"`
		Advanced    FlexBool        `json:"x-advanced"`
		Hidden      FlexBool        `json:"x-hidden"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*p = StoragePluginProperty{
		Type: raw.Type, Title: raw.Title, Description: raw.Description,
		Default: pluginDefaultText(raw.Default), Minimum: raw.Minimum, Maximum: raw.Maximum,
		MinLength: raw.MinLength, MaxLength: raw.MaxLength, Pattern: raw.Pattern,
		Optional: bool(raw.Optional), Fixed: bool(raw.Fixed), Sensitive: bool(raw.Sensitive),
		Advanced: bool(raw.Advanced), Hidden: bool(raw.Hidden),
	}
	for _, v := range raw.Enum {
		p.Enum = append(p.Enum, fmt.Sprint(v))
	}
	return nil
}

// pluginDefaultText is a schema default as the text a form field holds.
func pluginDefaultText(raw json.RawMessage) string {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	switch d := v.(type) {
	case string:
		return d
	case bool:
		if d {
			return "1"
		}
		return "0"
	case float64:
		return strconv.FormatFloat(d, 'f', -1, 64)
	}
	return ""
}

// StoragePluginContent is the content types a plugin supports and enables by default.
type StoragePluginContent struct {
	Supported []string `json:"supported"`
	Default   []string `json:"default"`
}

// StoragePlugin is one entry of GET /plugins/storage/plugin.
type StoragePlugin struct {
	Type        string                           `json:"type"`
	Origin      string                           `json:"origin"`
	DisplayName string                           `json:"display_name,omitempty"`
	Content     StoragePluginContent             `json:"content"`
	Schema      map[string]StoragePluginProperty `json:"schema"`
}

// UnmarshalJSON reads Proxmox's entry, whose display name is "display-name".
func (p *StoragePlugin) UnmarshalJSON(b []byte) error {
	var raw struct {
		Type        string                           `json:"type"`
		Origin      string                           `json:"origin"`
		DisplayName string                           `json:"display-name"`
		Content     StoragePluginContent             `json:"content"`
		Schema      map[string]StoragePluginProperty `json:"schema"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*p = StoragePlugin(raw)
	return nil
}

// SensitiveProperties is the plugin's sensitive setting names, sorted.
func (p StoragePlugin) SensitiveProperties() []string {
	var names []string
	for name, prop := range p.Schema {
		if prop.Sensitive {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// ListStoragePlugins lists the storage plugins a cluster's API node has and
// their metadata (GET /plugins/storage/plugin, pve-manager 9.2.29; an older node
// answers 501 or 404). origin is "builtin", "custom" or "" for both.
func (c *Client) ListStoragePlugins(ctx context.Context, origin string) ([]StoragePlugin, error) {
	path := "/plugins/storage/plugin"
	switch origin {
	case "":
	case "builtin", "custom":
		path += "?" + url.Values{"origin": {origin}}.Encode()
	default:
		return nil, fmt.Errorf("%w: origin must be builtin or custom", ErrInvalidInput)
	}
	var out []StoragePlugin
	if err := c.do(ctx, path, &out); err != nil {
		return nil, fmt.Errorf("list storage plugins: %w", err)
	}
	// Sent as empty lists and objects, never null.
	for i := range out {
		if out[i].Content.Supported == nil {
			out[i].Content.Supported = []string{}
		}
		if out[i].Content.Default == nil {
			out[i].Content.Default = []string{}
		}
		if out[i].Schema == nil {
			out[i].Schema = map[string]StoragePluginProperty{}
		}
	}
	return out, nil
}

// WithSecretKeys is a client that also treats the values of the named form
// keys as secrets, for the requests it sends: a third-party storage plugin's
// sensitive settings have names no list here could know, and a refusal must
// not repeat what was typed into them.
func (c *Client) WithSecretKeys(keys []string) *Client {
	if len(keys) == 0 {
		return c
	}
	ac := *c.apiClient
	ac.extraSecretKeys = make(map[string]bool, len(c.extraSecretKeys)+len(keys))
	for k := range c.extraSecretKeys {
		ac.extraSecretKeys[k] = true
	}
	for _, k := range keys {
		ac.extraSecretKeys[k] = true
	}
	return &Client{apiClient: &ac}
}

// IsStoragePluginsUnavailable reports whether err is a node that does not have
// the plugin metadata call: 501 (no such method) or 404, which an older
// pveproxy answers for a path it does not route. No Proxmox answers either
// for a call that exists, so neither can be a failure of the listing.
func IsStoragePluginsUnavailable(err error) bool {
	var apiErr *APIError
	return errors.Is(err, ErrNotFound) ||
		(errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotImplemented)
}
