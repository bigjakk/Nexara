package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// realmRemoveVanishedPattern is the pattern of the sync-remove-vanished option
// (pve-access-control Auth/Plugin.pm), anchored: a list of acl, properties and
// entry joined by semicolons, or none.
var realmRemoveVanishedPattern = regexp.MustCompile(`^(?:(?:acl|properties|entry);)*(?:acl|properties|entry)$|^none$`)

// SyncAccessRealm starts a realm's user and group sync as a task and returns its
// UPID (worker auth-realm-sync, or auth-realm-sync-test for a dry run). Only an
// LDAP or Active Directory realm can be synced, which Proxmox enforces.
func (c *Client) SyncAccessRealm(ctx context.Context, realm string, p SyncAccessRealmParams) (string, error) {
	if err := validateRealm(realm); err != nil {
		return "", err
	}
	form := url.Values{}
	switch p.Scope {
	case "":
	case "users", "groups", "both":
		form.Set("scope", p.Scope)
	default:
		return "", fmt.Errorf("%w: scope must be users, groups or both", ErrInvalidInput)
	}
	if p.EnableNew != nil {
		form.Set("enable-new", boolToPVE(*p.EnableNew))
	}
	if p.RemoveVanished != "" {
		if !realmRemoveVanishedPattern.MatchString(p.RemoveVanished) {
			return "", fmt.Errorf("%w: remove-vanished must be a semicolon-separated list of acl, properties and entry, or none", ErrInvalidInput)
		}
		form.Set("remove-vanished", p.RemoveVanished)
	}
	if p.DryRun != nil {
		form.Set("dry-run", boolToPVE(*p.DryRun))
	}
	var upid string
	if err := c.doPost(ctx, "/access/domains/"+url.PathEscape(realm)+"/sync", form, &upid); err != nil {
		return "", fmt.Errorf("sync access realm %s: %w", realm, err)
	}
	return upid, nil
}

// RealmDefaultsOption is one option of a realm's sync-defaults-options property
// string ("scope", "enable-new", "remove-vanished"), "" when it is not there.
func RealmDefaultsOption(defaults, key string) string {
	for part := range strings.SplitSeq(defaults, ",") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(part), key+"="); ok {
			return value
		}
	}
	return ""
}

// RealmDefaultsRemoveVanished is the remove-vanished a realm's
// sync-defaults-options names, as Proxmox's sync applies it when none is sent:
// "" when the defaults name none or "none". The read maps the deprecated
// full/purge to remove-vanished (Domains.pm map_sync_default_options).
func RealmDefaultsRemoveVanished(defaults string) string {
	if v := RealmDefaultsOption(defaults, "remove-vanished"); v != "none" {
		return v
	}
	return ""
}

// GetRealmSyncDefaults returns a realm's sync-defaults-options, the options a
// sync that does not send them applies, and nothing else of its configuration,
// which holds secrets (GetAccessDomain). Proxmox's read maps the deprecated
// full and purge to remove-vanished before it answers.
func (c *Client) GetRealmSyncDefaults(ctx context.Context, realm string) (string, error) {
	if err := validateRealm(realm); err != nil {
		return "", err
	}
	var domain struct {
		SyncDefaultsOptions string `json:"sync-defaults-options"`
	}
	if err := c.do(ctx, "/access/domains/"+url.PathEscape(realm), &domain); err != nil {
		return "", fmt.Errorf("get access domain %s: %w", realm, err)
	}
	return domain.SyncDefaultsOptions, nil
}
