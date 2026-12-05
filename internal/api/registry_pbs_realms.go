package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The routes of a PBS server's realms: pam and pbs, OpenID Connect, LDAP and
// Active Directory, read and changed on the server (domains.cfg). Each is a host
// route of the server (resource pbs, requirePBSHostPerm); a write also needs
// manage:access on the scope that gate returned (requirePBSScopePerm). Every
// parameter is PBS's own, under its name, so nothing PBS accepts is refused
// here. The realm list itself is GET …/access/domains (registry_pbs_access.go).

const (
	pbsRealmReadNote = " Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone."
	pbsRealmWriteReq = " Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone." +
		pbsAccessWriteNote
	pbsRealmRemoveReq = " Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone." +
		pbsAccessWriteNote
	pbsRealmTokenNote = " Each carries save_token, the token of the realm file to send back with a change, which PBS " +
		"answers 409 for when the file has changed since."
	// pbsRealmDefaultNote is PBS's rule for the login's default realm.
	pbsRealmDefaultNote = "True makes this the realm the login offers, taking the flag from the previous one. PBS clears " +
		"the flag of a realm whose change does not send it as true, so send it again to keep it."
)

// pbsRealmParam is a realm's id as a PATH parameter: PBS's REALM_ID_SCHEMA, a
// safe id of 2 to 32 characters, anchored so that "." and ".." are refused.
var pbsRealmParam = apischema.Property{
	Type: apischema.String, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(2), MaxLength: apischema.Ptr(32),
	Typetext: "<realm>", Description: "Realm id, as the server's list of realms reports it.",
}

// pbsRealmSyncOptionsPattern is PBS's REMOVE_VANISHED_SCHEMA: acl, entry and
// properties, joined by PBS's list separators (";", "," or a space).
const pbsRealmSyncOptionsPattern = `^(?:acl|entry|properties)(?:[;, ]+(?:acl|entry|properties))*$`

// pbsRealmDeleteParam is the delete list of a realm change: the properties PBS's
// update can clear.
func pbsRealmDeleteParam(names []string) apischema.Property {
	return apischema.Property{
		Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String, Enum: names},
		MaxLength: apischema.Ptr(len(names)), Typetext: "<property>[,<property>...]",
		Description: "Properties to clear.",
	}
}

func pbsRealmCommentParam() apischema.Property {
	return pbsSingleLine(0, 128, "<string>", "One line of up to 128 characters.")
}

// pbsOpenIDParams are the properties of an OpenID realm. create adds the realm
// id and the username claim, which PBS's update leaves alone, and makes the
// issuer and client id required.
func pbsOpenIDParams(create bool) apischema.Properties {
	params := apischema.Properties{
		"issuer-url": optString(1024, "<url>", "The OpenID issuer's URL."),
		"client-id":  optString(256, "<id>", "The OpenID client id."),
		"client-key": optString(1024, "<key>", "The OpenID client key. Write-only: never returned, logged or audited; "+
			"omitted on a change, the stored key is kept."),
		"autocreate": optTristateBool("Create a user on first login when none exists."),
		"scopes":     optString(256, "<scope>[ <scope>...]", "The scopes requested, space separated. PBS's default is \"email profile\"."),
		"prompt":     optString(64, "<prompt>", "The OpenID prompt: none, login, consent, select_account or an id PBS accepts."),
		"acr-values": optString(256, "<value>[ <value>...]", "The authentication context class references requested, space separated."),
		"audiences": optString(512, "<audience>[ <audience>...]", "The audiences accepted, space separated. "+
			"Needs PBS 4.2.1 or later: an older server refuses it."),
		"comment": pbsRealmCommentParam(),
		"default": optTristateBool(pbsRealmDefaultNote),
	}
	if create {
		params["realm"] = pbsRealmParam
		params["issuer-url"] = apischema.Property{Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(1024),
			Typetext: "<url>", Description: "The OpenID issuer's URL."}
		params["client-id"] = apischema.Property{Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(256),
			Typetext: "<id>", Description: "The OpenID client id."}
		params["username-claim"] = apischema.Property{
			Type: apischema.String, Optional: true, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(1),
			MaxLength: apischema.Ptr(64), Typetext: "<claim>",
			Description: "The claim whose value is the user name. PBS cannot change it after the realm is created.",
		}
	}
	return params
}

// pbsDirectoryParams are the properties of an LDAP or Active Directory realm,
// PBS's names. create makes the server (and, for LDAP, the base DN and the user
// attribute) required, as PBS does.
func pbsDirectoryParams(kind string, create bool) apischema.Properties {
	params := apischema.Properties{
		"server1": optString(255, "<host>", "The server's address."),
		"server2": optString(255, "<host>", "A fallback server's address."),
		"port": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(65535.0),
			Typetext: "<0-65535>", Description: "The port. Omitted, PBS uses its mode's own.",
		},
		"mode": {
			Type: apischema.String, Optional: true, Enum: []string{"ldap", "ldap+starttls", "ldaps"}, Typetext: "<mode>",
			Description: "The connection: ldap, ldap+starttls or ldaps. PBS's default is ldap.",
		},
		"verify":  optTristateBool("Verify the server's certificate."),
		"capath":  optString(1024, "<path>", "The CA certificate file or directory on the PBS host, for verifying the server."),
		"base-dn": optString(1024, "<dn>", "The domain to search under."),
		"bind-dn": optString(1024, "<dn>", "The bind domain name. Without one, PBS binds anonymously."),
		"password": optString(1024, "<password>", "The bind password. Write-only: never returned, logged or audited, and "+
			"PBS keeps it outside the realm file. Omitted on a change, the stored one is kept; delete may name password."),
		"filter":                optString(1024, "<filter>", "A custom LDAP search filter for the user sync."),
		"user-classes":          optString(512, "<class>[,<class>...]", "The objectClass values allowed in the user sync."),
		"sync-attributes":       optString(512, "<email=<attr>>[,firstname=<attr>][,lastname=<attr>]", "Which directory attributes fill a user's fields."),
		"sync-defaults-options": optString(512, "[enable-new=<1|0>][,remove-vanished=<list>]", "The sync's defaults."),
		"comment":               pbsRealmCommentParam(),
		"default":               optTristateBool(pbsRealmDefaultNote),
	}
	if kind == "ldap" {
		params["user-attr"] = optString(256, "<attribute>", "The attribute that holds the user name.")
	}
	if create {
		params["realm"] = pbsRealmParam
		required := []string{"server1"}
		if kind == "ldap" {
			required = append(required, "base-dn", "user-attr")
		}
		for _, key := range required {
			prop := params[key]
			prop.Optional = false
			prop.MinLength = apischema.Ptr(1)
			params[key] = prop
		}
	}
	return params
}

func pbsDirectoryDeletable() []string {
	return []string{"server2", "port", "comment", "default", "verify", "mode", "bind-dn", "password", "filter",
		"sync-defaults-options", "sync-attributes", "user-classes"}
}

// pbsRealmSyncParams are the sync's options.
func pbsRealmSyncParams() apischema.Properties {
	return apischema.Properties{
		"realm":      pbsRealmParam,
		"dry-run":    optTristateBool("Only report what a sync would do: nothing is created or removed."),
		"enable-new": optTristateBool("Enable newly synced users immediately."),
		"remove-vanished": {
			Type: apischema.String, Optional: true, Pattern: pbsRealmSyncOptionsPattern, MaxLength: apischema.Ptr(32),
			Typetext: "[acl;entry;properties]",
			Description: "What to remove when it vanishes from the directory, joined by \";\": acl, entry, properties. " +
				"Unless it is a dry run, this also needs delete:pbs; so does a sync that names none while the realm's own " +
				"sync defaults remove (PBS applies them).",
		},
	}
}

// registerPBSRealmEndpoints declares the realm routes of a PBS server.
func registerPBSRealmEndpoints(reg *Registry, h *handlers.BackupHandler) {
	simple := []struct {
		kind, name string
		get, put   func(fiber.Ctx, *apischema.Params) error
	}{
		{"pam", "Linux PAM standard authentication realm", h.GetPBSPAMRealm, h.UpdatePBSPAMRealm},
		{"pbs", "Proxmox Backup authentication server realm", h.GetPBSPBSRealm, h.UpdatePBSPBSRealm},
	}
	for _, r := range simple {
		reg.Register(Endpoint{
			Method: fiber.MethodGet,
			Path:   pbsBackupScope + "/access/domains/" + r.kind,
			Description: "Read a PBS server's " + r.name + " (PBS 3.3.7 and later): its comment and whether it is the " +
				"default, and the save_token of the realm file." + pbsRealmReadNote,
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(nil),
			Handler:     r.get,
		})
		reg.Register(Endpoint{
			Method: fiber.MethodPut,
			Path:   pbsBackupScope + "/access/domains/" + r.kind,
			Description: "Change a PBS server's " + r.name + " (PBS 3.3.7 and later): only what the body names is sent, " +
				"delete clears the comment or the default, and save_token, the read's, makes PBS refuse the change " +
				"(409) when its realm file has changed since." + pbsRealmWriteReq + " Audited as pbs_realm_updated.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters: pbsParams(apischema.Properties{
				"comment":    pbsRealmCommentParam(),
				"default":    optTristateBool(pbsRealmDefaultNote),
				"delete":     pbsRealmDeleteParam([]string{"comment", "default"}),
				"save_token": pbsSaveTokenParam,
			}),
			Handler: r.put,
		})
	}

	// OpenID Connect.
	realmParams := func(extra apischema.Properties) apischema.Properties {
		return pbsParams(withParams(apischema.Properties{"realm": pbsRealmParam}, extra))
	}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/domains/openid",
		Description: "List a PBS server's OpenID Connect realms, client keys never returned (client-key-set says one " +
			"is set). PBS asks Realm.Allocate on /access/domains for the list." + pbsRealmTokenNote + pbsRealmReadNote,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSOpenIDRealms,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/domains/openid/:realm",
		Description: "Read one OpenID Connect realm of a PBS server, its client key never returned, with the " +
			"save_token of the realm file." + pbsRealmReadNote,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  realmParams(nil),
		Handler:     h.GetPBSOpenIDRealm,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/access/domains/openid",
		Description: "Add an OpenID Connect realm to a PBS server. The client key is never returned, logged or " +
			"audited." + pbsRealmWriteReq + " Audited as pbs_realm_created.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(pbsOpenIDParams(true)),
		Handler:     h.CreatePBSOpenIDRealm,
	})
	updateOpenID := pbsOpenIDParams(false)
	updateOpenID["realm"] = pbsRealmParam
	updateOpenID["delete"] = pbsRealmDeleteParam([]string{"client-key", "comment", "default", "autocreate", "scopes",
		"prompt", "acr-values", "audiences"})
	updateOpenID["save_token"] = pbsSaveTokenParam
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/access/domains/openid/:realm",
		Description: "Change an OpenID Connect realm: only what the body names is sent, delete clears properties, and " +
			"save_token, the read's, makes PBS refuse the change (409) when its realm file has changed since. A client " +
			"key is written when named and kept otherwise; a new issuer-url needs client-key sent again (or deleted) " +
			"when one is stored, since PBS would send it to the new issuer." + pbsRealmWriteReq + " Audited as pbs_realm_updated.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(updateOpenID),
		Handler:     h.UpdatePBSOpenIDRealm,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/access/domains/openid/:realm",
		Description: "Remove an OpenID Connect realm; a realm of another type is a 404. With save_token PBS refuses (409) when its " +
			"realm file has changed since the read." + pbsRealmRemoveReq + " Audited as pbs_realm_deleted.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  realmParams(apischema.Properties{"save_token": pbsSaveTokenParam}),
		Handler:     h.DeletePBSOpenIDRealm,
	})

	// LDAP and Active Directory.
	directories := []struct {
		kind, name                string
		list, get, post, put, del func(fiber.Ctx, *apischema.Params) error
		sync                      func(fiber.Ctx, *apischema.Params) error
		extra                     string
	}{
		{"ldap", "LDAP", h.ListPBSLDAPRealms, h.GetPBSLDAPRealm, h.CreatePBSLDAPRealm, h.UpdatePBSLDAPRealm,
			h.DeletePBSLDAPRealm, h.SyncPBSLDAPRealm, ""},
		{"ad", "Active Directory", h.ListPBSADRealms, h.GetPBSADRealm, h.CreatePBSADRealm, h.UpdatePBSADRealm,
			h.DeletePBSADRealm, h.SyncPBSADRealm, " Needs PBS 3.2.1 or later."},
	}
	for _, d := range directories {
		base := pbsBackupScope + "/access/domains/" + d.kind
		reg.Register(Endpoint{
			Method: fiber.MethodGet,
			Path:   base,
			Description: "List a PBS server's " + d.name + " realms, bind passwords never returned. PBS asks " +
				"Realm.Allocate on /access/domains for the list." + d.extra + pbsRealmTokenNote + pbsRealmReadNote,
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(nil),
			Handler:     d.list,
		})
		reg.Register(Endpoint{
			Method: fiber.MethodGet,
			Path:   base + "/:realm",
			Description: "Read one " + d.name + " realm of a PBS server, with the save_token of the realm file. PBS " +
				"never answers the bind password." + d.extra + pbsRealmReadNote,
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  realmParams(nil),
			Handler:     d.get,
		})
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   base,
			Description: "Add an " + d.name + " realm to a PBS server. PBS binds to the directory before it saves, so " +
				"a server that does not answer is refused after some seconds, in PBS's words. The bind password is " +
				"never returned, logged or audited. Sync defaults that remove vanished users also need delete:pbs." + d.extra +
				pbsRealmWriteReq + " Audited as pbs_realm_created.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(pbsDirectoryParams(d.kind, true)),
			Handler:     d.post,
		})
		update := pbsDirectoryParams(d.kind, false)
		update["realm"] = pbsRealmParam
		update["delete"] = pbsRealmDeleteParam(pbsDirectoryDeletable())
		update["save_token"] = pbsSaveTokenParam
		update["acknowledge_insecure_tls"] = optFlag("Acknowledge a change that sends the realm's passwords over cleartext LDAP or " +
			"with no certificate check; without it the change is refused with 422.")
		reg.Register(Endpoint{
			Method: fiber.MethodPut,
			Path:   base + "/:realm",
			Description: "Change an " + d.name + " realm: only what the body names is sent, delete clears properties " +
				"(password removes the stored bind password), and save_token, the read's, makes PBS refuse the change " +
				"(409) when its realm file has changed since. PBS binds to the directory before it saves, with the stored " +
				"bind password, so a change of the server, port, mode, certificate check, CA or bind account is refused " +
				"unless password is sent again (or deleted). Sync defaults that remove vanished users also need " +
				"delete:pbs." + d.extra + pbsRealmWriteReq + " Audited as pbs_realm_updated.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(update),
			Handler:     d.put,
		})
		reg.Register(Endpoint{
			Method: fiber.MethodDelete,
			Path:   base + "/:realm",
			Description: "Remove an " + d.name + " realm. With save_token PBS refuses (409) when its realm file has " +
				"changed since the read." + pbsRealmRemoveReq + " Audited as pbs_realm_deleted.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  realmParams(apischema.Properties{"save_token": pbsSaveTokenParam}),
			Handler:     d.del,
		})
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   base + "/:realm/sync",
			Description: "Synchronize a realm's users from its directory, as a task whose UPID is answered; with " +
				"dry-run nothing is created or removed, and the task log says what would be. A sync with " +
				"remove-vanished that is not a dry run deletes users, their entries or properties, so it also needs " +
				"delete:pbs. PBS asks Permissions.Modify on /access/users." + pbsRealmWriteReq +
				" Audited as pbs_realm_synced.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(pbsRealmSyncParams()),
			Handler:     d.sync,
		})
	}
}
