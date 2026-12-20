package api

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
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
			"and expire and replaces group members. So is one that removes what vanished and would reach another realm: Proxmox " +
			"takes a realm's users and groups by the @<realm> and -<realm> endings of their names, and before libpve-access-control " +
			"9.2.4 reads a \".\" in the realm id as any character, so a dotted id can match another realm's users (with users in " +
			"scope; p.m matches pam) and an id can match another realm's groups (with groups in scope; ldap reaches test-ldap's). A sync with no scope, sent or in the realm's defaults, is refused with 400. Scope, remove_vanished and enable_new not sent " +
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
			"force":   realmSyncForceParam(),
		}),
		Handler: h.SyncDomain,
	})

	registerAccessRealmWriteEndpoints(reg, h)
	registerAccessRealmSyncJobEndpoints(reg, h)
}

// accessRealmIDParam is the realm path parameter.
var accessRealmIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     accessRealmPattern,
	MaxLength:   apischema.Ptr(32),
	Typetext:    "<realm>",
	Description: "Authentication realm id, as GET .../access/domains reports it.",
}

// accessRealmSettings are the settings of every kind of realm, under Proxmox's names. The
// handler holds a request to its kind's own (a ldap setting on an openid realm is a 400).
func accessRealmSettings() apischema.Properties {
	text := optString
	props := apischema.Properties{
		"server1":               text(256, "<address>", "LDAP or Active Directory: server IP address or DNS name."),
		"server2":               text(256, "<address>", "LDAP or Active Directory: fallback server."),
		"base_dn":               text(256, "<dn>", "LDAP or Active Directory: base domain name."),
		"bind_dn":               text(256, "<dn>", "LDAP or Active Directory: the account that binds."),
		"user_attr":             text(256, "<attribute>", "LDAP or Active Directory: user attribute name."),
		"domain":                text(256, "<domain>", "Active Directory domain name."),
		"filter":                text(2048, "<filter>", "LDAP or Active Directory: filter for the user sync."),
		"sync_attributes":       text(1024, "<attr=value,...>", "LDAP or Active Directory: which directory attribute fills which user field."),
		"user_classes":          text(1024, "<class,...>", "LDAP or Active Directory: the object classes of users."),
		"group_dn":              text(256, "<dn>", "LDAP or Active Directory: base domain name of the group sync."),
		"group_name_attr":       text(256, "<attribute>", "LDAP or Active Directory: the attribute a group's name is read from."),
		"group_filter":          text(2048, "<filter>", "LDAP or Active Directory: filter for the group sync."),
		"group_classes":         text(1024, "<class,...>", "LDAP or Active Directory: the object classes of groups."),
		"sync-defaults-options": text(256, "<scope=..,enable-new=..,remove-vanished=..>", "LDAP or Active Directory: the options a sync applies when not sent them."),
		"mode":                  {Type: apischema.String, Optional: true, Enum: []string{"ldap", "ldap+starttls", "ldaps"}, Typetext: "<ldap|ldap+starttls|ldaps>", Description: "LDAP or Active Directory: the protocol (Proxmox's default is ldap)."},
		"comment":               text(4096, "<text>", "A description."),
		"issuer-url":            text(256, "<url>", "OpenID Connect: the issuer URL. A new one needs the client key sent again when one is stored."),
		"client-id":             text(256, "<id>", "OpenID Connect: the client id."),
		"username-claim":        text(256, "<claim>", "OpenID Connect: the claim the user name comes from. Set on creation only."),
		"scopes":                text(256, "<scopes>", "OpenID Connect: the scopes requested."),
		"prompt":                text(256, "<prompt>", "OpenID Connect: whether the provider prompts the user."),
		"acr-values":            text(256, "<values>", "OpenID Connect: authentication context class references."),
		"audiences":             text(1024, "<audiences>", "OpenID Connect: further accepted audiences (Proxmox 9.2)."),
		"groups-claim":          text(256, "<claim>", "OpenID Connect: the claim groups are read from (Proxmox 8.4)."),
		"password": text(256, "<password>", "LDAP or Active Directory: the bind password. Write-only: it is never returned, "+
			"logged or audited."),
		"client-key": text(256, "<key>", "OpenID Connect: the client key. Write-only: it is never returned, logged or audited."),
		"tfa": text(128, "<type=oath|yubico,...>", "A second factor, as Proxmox's property string. A Yubico key left out keeps the "+
			"stored one while the URL is the stored one. Write-only in its key."),
		"verify":            optTristateBool("LDAP or Active Directory: verify the server's certificate (with ldaps or STARTTLS)."),
		"case-sensitive":    optTristateBool("LDAP or Active Directory: user names are case-sensitive."),
		"default":           optTristateBool("Make this the default realm. Proxmox clears the flag of the others."),
		"autocreate":        optTristateBool("OpenID Connect: create users that do not exist."),
		"groups-autocreate": optTristateBool("OpenID Connect: create groups that do not exist (Proxmox 8.4)."),
		"groups-overwrite":  optTristateBool("OpenID Connect: replace the user's groups on every login (Proxmox 8.4)."),
		"query-userinfo":    optTristateBool("OpenID Connect: ask the userinfo endpoint for claims (Proxmox 8.4)."),
		"port": {Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(65535.0),
			Typetext: "<port>", Description: "LDAP or Active Directory: the server port."},
	}
	for _, key := range handlers.RealmAllKeys() {
		if _, ok := props[key]; !ok {
			panic("accessRealmSettings: no declaration for " + key)
		}
	}
	return props
}

// registerAccessRealmWriteEndpoints declares realm create, change and removal.
func registerAccessRealmWriteEndpoints(reg *Registry, h *handlers.AccessHandler) {
	const secrets = "The bind password, the OpenID client key and a Yubico API key are write-only: " +
		"never returned, logged or audited (the audit row names what was sent). "
	create := withParams(accessRealmSettings(), apischema.Properties{
		"realm": {
			Type: apischema.String, Pattern: accessRealmPattern, MaxLength: apischema.Ptr(32), Typetext: "<realm>",
			Description: "The new realm's id. pam and pve are reserved.",
		},
		"type": {
			Type: apischema.String, Enum: []string{"ldap", "ad", "openid"}, Typetext: "<ldap|ad|openid>",
			Description: "The kind of realm.",
		},
		"check_connection": optTristateBool("LDAP or Active Directory: bind to the directory before saving, so a wrong server " +
			"or password is refused (Proxmox 8.1)."),
		"acknowledge_insecure_tls": optTristateBool("Confirm a realm whose connection is not encrypted or whose server " +
			"certificate is not verified. Without it such a request is refused with 422."),
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   accessScope + "/domains",
		Description: "Add an LDAP, Active Directory or OpenID Connect realm, as Proxmox's Add. Its settings are Proxmox's own names, " +
			"each the kind's own (a ldap setting on an openid realm is a 400); ldap needs server1, base_dn and user_attr, ad " +
			"server1 and domain, openid issuer-url and client-id. " + secrets + "A connection that is not encrypted, or is " +
			"not verified, is refused with 422 until acknowledge_insecure_tls. Needs Proxmox's Realm.Allocate, which " +
			"is the manage:access permission here.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters:  clusterParams(create),
		Handler:     h.CreateDomain,
	})
	update := withParams(accessRealmSettings(), apischema.Properties{
		"realm": accessRealmIDParam,
		"check_connection": optTristateBool("LDAP or Active Directory: bind to the directory before saving (Proxmox 8.1), " +
			"with the password sent or the one stored."),
		"acknowledge_insecure_tls": optTristateBool("Confirm a change that makes the connection unencrypted or its " +
			"certificate unverified. Without it such a request is refused with 422."),
		"save_token": optString(128, "<token>", "The save_token GET .../access/domains/:realm returned: the write is refused "+
			"with 409 if the realm configuration changed since. Omitted, the write is unconditional but still pinned to the "+
			"read that the checks below were made on."),
		"delete": {
			Type: apischema.Array, Optional: true,
			Items:     &apischema.Property{Type: apischema.String, Enum: slices.Clone(handlers.RealmDeletableKeys())},
			MaxLength: apischema.Ptr(len(handlers.RealmDeletableKeys())), Typetext: "<setting>[,<setting>...]",
			Description: "Settings to clear (the optional ones of the realm's kind). A setting both sent and named here is a 400. " +
				"Naming password clears the stored bind password.",
		},
	})
	delete(update, "type")
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   accessScope + "/domains/:realm",
		Description: "Change a realm, as Proxmox's Edit: only the settings named, and delete clears the optional ones. pam and pve take " +
			"comment, default and tfa. " + secrets + "A stored credential only ever goes to the address it was saved for: " +
			"moving an LDAP or Active Directory realm's server1, server2, port, mode, verify or bind_dn (the bind password is " +
			"assumed stored), an OpenID realm's issuer-url while a client key is stored, or a Yubico URL, without sending the " +
			"credential again (or clearing it) is refused with 400 and audited. A Yubico key left out of tfa keeps the stored one. " +
			"The write is pinned to the read the checks were made on, so Proxmox refuses it if the file moved since. A change that " +
			"weakens the connection is refused with 422 until acknowledge_insecure_tls.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters:  clusterParams(update),
		Handler:     h.UpdateDomain,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   accessScope + "/domains/:realm",
		Description: "Remove a realm. Proxmox keeps its users, who can no longer sign in. " +
			"pam and pve cannot be removed. The realm of the " +
			"token Nexara authenticates with is refused with 409 unless force=true.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"realm": accessRealmIDParam,
			"force": accessForceParam("the realm's user"),
		}),
		Handler: h.DeleteDomain,
	})
}

// accessSyncJobIDPattern is pve-configid, at most 64 long.
const accessSyncJobIDPattern = `^[A-Za-z][A-Za-z0-9_-]+$`

var accessSyncJobIDParam = apischema.Property{
	Type: apischema.String, Pattern: accessSyncJobIDPattern, MaxLength: apischema.Ptr(64),
	Typetext: "<id>", Description: "The job's id, as GET .../access/realm-sync-jobs reports it.",
}

// accessSyncJobSettings are the options of a job, under Proxmox's names.
func accessSyncJobSettings() apischema.Properties {
	return apischema.Properties{
		"schedule": optString(128, "<calendar event>", "When the job runs, as a Proxmox calendar event."),
		"scope": {
			Type: apischema.String, Optional: true, Enum: []string{"users", "groups", "both"},
			Typetext: "<users|groups|both>", Description: "What to sync.",
		},
		"enabled":         optTristateBool("Whether the job runs on its schedule (Proxmox's default is yes)."),
		"enable-new":      optTristateBool("Enable newly synced users immediately (Proxmox's default is yes)."),
		"remove-vanished": {Type: apischema.String, Optional: true, Pattern: accessRealmSyncRemoveVanishedPattern, MaxLength: apischema.Ptr(32), Typetext: "([acl;]properties;entry)|none", Description: "What to remove when it vanishes from the directory, joined by \";\": acl, properties, entry; or none."},
		"comment":         optString(512, "<text>", "A description."),
	}
}

// registerAccessRealmSyncJobEndpoints declares the realm sync jobs.
func registerAccessRealmSyncJobEndpoints(reg *Registry, h *handlers.AccessHandler) {
	const guard = "A job that is enabled runs on its own, so one for the realm of the token Nexara authenticates with " +
		"(or a groups sync of a realm one of whose groups its user is in), or one that removes what vanished and would reach " +
		"another realm's users or groups, as a sync is (a scope or removal left to the realm's defaults counts as both), " +
		"is refused with 409 unless force=true, as a sync is. " +
		"A job that removes (remove-vanished naming acl, entry or properties) deletes PVE users, groups or their ACL entries " +
		"when it runs, which is the manage:access permission deleting a user needs. "
	reg.Register(Endpoint{
		Method: fiber.MethodGet, Path: accessScope + "/realm-sync-jobs",
		Description: "List the realm sync jobs, with each one's last and next run (seconds since the epoch).",
		Group:       "Proxmox Access Control", Permissions: accessView(), Parameters: clusterParams(nil),
		Handler: h.ListRealmSyncJobs,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet, Path: accessScope + "/realm-sync-jobs/:job_id",
		Description: "Read one realm sync job.",
		Group:       "Proxmox Access Control", Permissions: accessView(),
		Parameters: clusterParams(apischema.Properties{"job_id": accessSyncJobIDParam}),
		Handler:    h.GetRealmSyncJob,
	})
	create := withParams(accessSyncJobSettings(), apischema.Properties{
		"job_id": {Type: apischema.String, Pattern: accessSyncJobIDPattern, MaxLength: apischema.Ptr(64), Typetext: "<id>", Description: "The new job's id."},
		"realm":  withRealmDescription(accessRealmIDParam, "The LDAP or Active Directory realm to sync. Fixed after."),
		"force":  realmSyncForceParam(),
	})
	create["schedule"] = withRequired(create["schedule"])
	create["scope"] = withRequired(create["scope"])
	reg.Register(Endpoint{
		Method: fiber.MethodPost, Path: accessScope + "/realm-sync-jobs",
		Description: "Add a realm sync job, as Proxmox's Add: job_id, realm, schedule and scope are required. " + guard +
			"Needs Realm.AllocateUser on the realm and User.Modify on /access/groups.",
		Group: "Proxmox Access Control", Permissions: accessManage(), Parameters: clusterParams(create),
		Handler: h.CreateRealmSyncJob,
	})
	update := withParams(accessSyncJobSettings(), apischema.Properties{
		"job_id": accessSyncJobIDParam,
		"force":  realmSyncForceParam(),
		"delete": {
			Type: apischema.Array, Optional: true,
			Items:     &apischema.Property{Type: apischema.String, Enum: slices.Clone(proxmox.DeletableRealmSyncJobKeys)},
			MaxLength: apischema.Ptr(len(proxmox.DeletableRealmSyncJobKeys)), Typetext: "<option>[,<option>...]",
			Description: "Options to clear: " + strings.Join(proxmox.DeletableRealmSyncJobKeys, ", ") + ". One both sent and named here is a 400.",
		},
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut, Path: accessScope + "/realm-sync-jobs/:job_id",
		Description: "Change a realm sync job: only the options named. The realm cannot change. " + guard,
		Group:       "Proxmox Access Control", Permissions: accessManage(), Parameters: clusterParams(update),
		Handler: h.UpdateRealmSyncJob,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete, Path: accessScope + "/realm-sync-jobs/:job_id",
		Description: "Remove a realm sync job and its run state.",
		Group:       "Proxmox Access Control", Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{"job_id": accessSyncJobIDParam}),
		Handler:    h.DeleteRealmSyncJob,
	})
}

func withRealmDescription(p apischema.Property, description string) apischema.Property {
	p.Description = description
	return p
}

func withRequired(p apischema.Property) apischema.Property {
	p.Optional = false
	return p
}

// realmSyncForceParam is accessForceParam for a realm sync, whose guard reads
// the token's user and, with groups in scope, the user's groups.
func realmSyncForceParam() apischema.Property {
	prop := accessForceParam("")
	prop.Description = "Proceed even though the sync would overwrite the users of the realm of the credential " +
		"Nexara uses to reach this cluster, or, with users in scope, users of another realm, root@pam among them (a realm id whose \".\" Proxmox " +
		"reads as any character), or replace the members of a group its user is in. Omitted, " +
		"such a sync is refused with 409 and an explanation, as is one Nexara could not check because it " +
		"could not read the user's groups or the cluster's users; 500 (404 if the cluster does not exist) when it cannot read the " +
		"cluster's record, and nothing is changed."
	return prop
}
