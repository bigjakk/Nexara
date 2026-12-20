package handlers

import (
	"context"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// realmPattern matches an id that ends in sep+realm the way Proxmox's sync does
// (Domains.pm update_users and update_groups put the realm into a regex
// unescaped, so a "." in it matches any character), without case like the other
// guards.
func realmPattern(sep, realm string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)` + sep + strings.ReplaceAll(regexp.QuoteMeta(realm), `\.`, ".") + `$`)
}

// realmSyncRemovesOwn is the credential guard of a real sync: the reason, or "",
// that it touches the token Nexara authenticates with. A sync with users in scope
// rewrites the users of the realm, enable and expire included, from the directory,
// and with groups in scope replaces the member list of every group of the realm,
// and removes or purges what remove-vanished names, whatever it is set to. So the
// token's user in the realm, or one of its groups in it, is touched. scope is the
// one the sync applies; userGroups the groups of the token's user, read only when
// groups are in scope.
func realmSyncRemovesOwn(o ownCredential, realm, scope string, userGroups []string) string {
	// Whatever the scope: users in scope are rewritten, and with groups alone
	// the directory can still add the token's user to a group, a NoAccess one
	// say (access.go's join rule counts that).
	if realmPattern("@", realm).MatchString(o.user) {
		return "the sync of realm " + realm + " reaches the token's user " + o.user + ", who is in that realm"
	}
	if scope == "users" || !o.userEntriesCount() {
		return ""
	}
	pattern := realmPattern("-", realm)
	for _, g := range userGroups {
		if pattern.MatchString(g) {
			return "the sync replaces the groups of realm " + realm + ", and group " + g + " is one the token's user is in"
		}
	}
	return ""
}

// realmSyncReachesRootPam reports whether a sync of realm in scope would treat root@pam
// as one of the realm's users, rewriting its enable and expire from the directory:
// Proxmox reads the realm id in a pattern where "." is any character, so "p.m" matches
// "pam". A groups-only sync rewrites no user.
func realmSyncReachesRootPam(realm, scope string) bool {
	return scope != "groups" && !strings.EqualFold(realm, "pam") && realmPattern("@", realm).MatchString("root@pam")
}

// rootPamSyncRefusal is the 409 of a sync, or of a sync job, that reaches root@pam
// (realmSyncReachesRootPam), which force gets past.
func rootPamSyncRefusal(realm string) error {
	return credentialGuardRefusal("The sync of realm " + realm + " reaches root@pam: Proxmox reads a \".\" in " +
		"a realm name as any character, so the sync would treat root@pam as one of the realm's users. " +
		"Retry with force=true to proceed anyway.")
}

// syncGroupsInScope reports whether a scope reaches groups.
func syncGroupsInScope(scope string) bool { return scope == "groups" || scope == "both" }

// SyncDomain handles POST /clusters/:cluster_id/access/domains/:realm/sync.
//
// What a sync removes is what it applies, which is remove_vanished when sent and
// otherwise the realm's own sync defaults: those are read first, and a realm that
// cannot be read refuses the sync, since nothing then says it removes nothing. What
// was gated is then sent, so a change of the defaults in between cannot widen it.
// A removal is the manage:access permission the route carries, which is the one that
// deletes a PVE user (DeleteUser).
func (h *AccessHandler) SyncDomain(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	realm := p.String("realm")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	dryRun, dryRunSet := p.OptBool("dry_run")
	enableNew, enableNewSet := p.OptBool("enable_new")
	scope, _ := p.OptString("scope")
	sent, _ := p.OptString("remove_vanished")
	force := p.Bool("force")

	req := proxmox.SyncAccessRealmParams{
		Scope:          scope,
		EnableNew:      optBoolPtr(enableNew, enableNewSet),
		RemoveVanished: sent,
		DryRun:         optBoolPtr(dryRun, dryRunSet),
	}
	applied, fromDefaults := sent, false
	appliedScope := scope
	appliedEnableNew := "1"
	if enableNewSet {
		appliedEnableNew = boolToPVEString(enableNew)
	}
	if !dryRun {
		// Read what the sync would apply when not told. A realm that cannot be
		// read refuses the sync: nothing then says what it would do.
		defaults, err := pxClient.GetRealmSyncDefaults(c.Context(), realm)
		if err != nil {
			return mapProxmoxError(err)
		}
		if sent == "" {
			applied = proxmox.RealmDefaultsRemoveVanished(defaults)
			fromDefaults = applied != ""
			// Pin what was gated: "none" when the defaults name nothing.
			req.RemoveVanished = applied
			if applied == "" {
				req.RemoveVanished = "none"
			}
		}
		if appliedScope == "" {
			appliedScope = proxmox.RealmDefaultsOption(defaults, "scope")
			req.Scope = appliedScope
		}
		if appliedScope == "" {
			// Proxmox refuses this sync too; what it would apply is not known here.
			return fiber.NewError(fiber.StatusBadRequest, "Scope is not set: name one, or set it in the realm's sync defaults")
		}
		if !enableNewSet {
			if v := proxmox.RealmDefaultsOption(defaults, "enable-new"); v == "0" || v == "false" {
				appliedEnableNew = "0"
			}
			applied := appliedEnableNew == "1"
			req.EnableNew = &applied
		}
		if !force && realmSyncReachesRootPam(realm, appliedScope) {
			return rootPamSyncRefusal(realm)
		}
		if err := h.guardCredentialDependency(c, clusterID, force, func(ctx context.Context, o ownCredential) (string, error) {
			var groups []string
			if syncGroupsInScope(appliedScope) && o.userEntriesCount() {
				var err error
				if groups, err = userGroupsOf(ctx, pxClient, o); err != nil {
					return "", err
				}
			}
			return realmSyncRemovesOwn(o, realm, appliedScope, groups), nil
		}); err != nil {
			return err
		}
	}

	upid, err := pxClient.SyncAccessRealm(c.Context(), realm, req)
	if err != nil {
		return mapProxmoxError(err)
	}
	action, description := "sync", "Sync realm "+realm
	if dryRun {
		action, description = "sync_preview", "Preview sync of realm "+realm
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         extractNodeFromUPID(upid),
		ResourceType: "pve_realm",
		ResourceID:   realm,
		Action:       action,
		UPID:         upid,
		Description:  description,
		Extra: map[string]any{
			"realm":                         realm,
			"scope":                         appliedScope,
			"enable_new":                    appliedEnableNew,
			"dry_run":                       dryRun,
			"remove_vanished":               applied,
			"remove_vanished_from_defaults": fromDefaults,
			"forced":                        force,
		},
	})
	h.publishAccessChange(c.Context(), clusterID, "pve_realm", realm, action)
	return c.JSON(fiber.Map{"upid": upid})
}

func boolToPVEString(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
