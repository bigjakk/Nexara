package handlers

import (
	"context"
	"fmt"
	"log/slog"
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

// realmSyncReach is what a sync of realm in scope that removes what vanished would take
// as its own beyond its realm. Proxmox finds the realm's users by their "@<realm>" ending
// and its groups by their "-<realm>" ending, and before libpve-access-control 9.2.4 reads
// a "." in the realm id as any character: with users in scope, every other realm a
// dotted id matches ("p.m" matches pam, root@pam's); with groups in scope, every other
// realm whose groups end the same way ("ldap" reaches test-ldap's), and, for a dotted
// id, every group it matches that is not its own. An empty scope is the defaults': both.
func realmSyncReach(realm, scope string, realms, groups []string) []string {
	var reached []string
	dotted := strings.Contains(realm, ".")
	if scope != "groups" && dotted {
		whole := regexp.MustCompile(`(?i)^` + strings.ReplaceAll(regexp.QuoteMeta(realm), `\.`, ".") + `$`)
		for _, r := range realms {
			if !strings.EqualFold(r, realm) && whole.MatchString(r) {
				reached = append(reached, "realm "+r)
			}
		}
	}
	if scope != "users" {
		pattern, own := realmPattern("-", realm), "-"+strings.ToLower(realm)
		for _, r := range realms {
			if !strings.EqualFold(r, realm) && pattern.MatchString("-"+r) {
				reached = append(reached, "the groups of realm "+r)
			}
		}
		for _, g := range groups {
			if dotted && !strings.HasSuffix(strings.ToLower(g), own) && pattern.MatchString(g) {
				reached = append(reached, "group "+g)
			}
		}
	}
	return reached
}

// guardRealmSyncReach refuses a sync of realm in scope that removes what vanished
// (removes) and would reach another realm's users or groups (realmSyncReach), read from
// the cluster's realms and groups, and one whose lists cannot be read, with the 409 force
// gets past. A sync that removes nothing touches only its own realm's entries.
func guardRealmSyncReach(ctx context.Context, px *proxmox.Client, realm, scope string, removes, force bool) error {
	dotted := strings.Contains(realm, ".")
	needRealms, needGroups := scope != "users" || dotted, scope != "users" && dotted
	if force || !removes || !needRealms {
		return nil
	}
	const why = `Proxmox takes a realm's users and groups by the "@<realm>" and "-<realm>" endings of their names, ` +
		`and before libpve-access-control 9.2.4 reads a "." in the realm name as any character`
	unreadable := func(err error) error {
		slog.Warn("realm sync guard could not read the realms or groups; asking for confirmation", "realm", realm, "error", err)
		return credentialGuardRefusal("Nexara could not read this cluster's realms and groups to check whether the sync of realm " +
			realm + " removes another realm's users or groups (" + why + "). Retry with force=true to proceed anyway.")
	}
	var realms, groups []string
	domains, err := px.GetAccessDomains(ctx)
	if err != nil {
		return unreadable(err)
	}
	for _, d := range domains {
		realms = append(realms, d.Realm)
	}
	if needGroups {
		gs, err := px.GetAccessGroups(ctx)
		if err != nil {
			return unreadable(err)
		}
		for _, g := range gs {
			groups = append(groups, g.GroupID)
		}
	}
	reached := realmSyncReach(realm, scope, realms, groups)
	if len(reached) == 0 {
		return nil
	}
	named := strings.Join(reached[:min(2, len(reached))], " and ")
	if len(reached) > 2 {
		named = fmt.Sprintf("%s and %d more", strings.Join(reached[:2], ", "), len(reached)-2)
	}
	return credentialGuardRefusal("The sync of realm " + realm + " reaches " + named + ": " + why +
		", so what vanished from the directory would be removed from them too. Retry with force=true to proceed anyway.")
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
		if err := guardRealmSyncReach(c.Context(), pxClient, realm, appliedScope, applied != "" && applied != "none", force); err != nil {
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
