package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// accessRealmSyncRemoveVanishedPattern is proxmox's sync-remove-vanished pattern,
// anchored (pve-access-control Auth/Plugin.pm).
const accessRealmSyncRemoveVanishedPattern = `^(?:(?:acl|properties|entry);)*(?:acl|properties|entry)$|^none$`

// registerAccessRealmEndpoints declares the realm routes beyond the read-only
// ones, called from registerAccessEndpoints so that its tally counts them.
func registerAccessRealmEndpoints(reg *Registry, h *handlers.AccessHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   accessScope + "/domains/:realm/sync",
		Description: "Sync an LDAP or Active Directory realm's users and groups into Proxmox, as a task whose UPID is " +
			"answered. With dry_run nothing is written and the task log says what would be. Options not sent " +
			"come from the realm's sync defaults. A sync that is not a dry run and removes anything " +
			"(remove_vanished naming acl, entry or properties, sent or applied from the realm's defaults, which " +
			"Nexara reads first; a realm it cannot read refuses the sync) deletes PVE users, groups or their ACL " +
			"entries, which is the manage:access permission this route needs, as deleting a user is. A " +
			"real sync of the realm of the token Nexara authenticates with, or a groups sync of a realm one of whose groups " +
			"its user is in, is refused with 409 unless force=true, whatever remove_vanished says: the sync overwrites enable " +
			"and expire and replaces group members. A sync with no scope, sent or in the realm's defaults, is refused with 400. Scope and remove_vanished not sent " +
			"are read from the realm's defaults and sent. Proxmox asks Realm.AllocateUser on the realm and User.Modify on /access/groups. " +
			"Audited as pve_realm sync, or sync_preview for a dry run.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"realm": {
				Type:        apischema.String,
				Pattern:     accessRealmPattern,
				MaxLength:   apischema.Ptr(32),
				Typetext:    "<realm>",
				Description: "Authentication realm id, as GET .../access/domains reports it.",
			},
			"scope": {
				Type: apischema.String, Optional: true, Enum: []string{"users", "groups", "both"},
				Typetext:    "<users|groups|both>",
				Description: "What to sync. Proxmox refuses a sync that names none when the realm's defaults name none.",
			},
			"enable_new": optTristateBool("Enable newly synced users immediately (Proxmox's default is yes)."),
			"remove_vanished": {
				Type: apischema.String, Optional: true, Pattern: accessRealmSyncRemoveVanishedPattern,
				MaxLength: apischema.Ptr(32), Typetext: "([acl;]properties;entry)|none",
				Description: "What to remove when it vanishes from the directory, joined by \";\": acl, properties, " +
					"entry; or none. Not sent: the realm's own default applies.",
			},
			"dry_run": optTristateBool("Only report what a sync would do: nothing is written."),
			"force":   accessForceParam("the realm's users"),
		}),
		Handler: h.SyncDomain,
	})
}
