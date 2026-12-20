package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The routes of a PBS server's access control: its users and, below them, API
// tokens, the ACL and TFA entries. Each is a host route of the server (resource
// pbs, requirePBSHostPerm). A write also needs manage:access on the scope that
// gate returned (requirePBSScopePerm), since it changes who may do what on the
// server. Every parameter is PBS's own, under its name and bound, so nothing PBS
// accepts is refused here.

// pbsAccessWriteNote ends the Description of a write that needs manage:access.
const pbsAccessWriteNote = " Also requires manage:access on the same scope."

// pbsUserDeletable are the user properties PBS's update clears
// (src/api2/access/user.rs DeletableProperty).
var pbsUserDeletable = []string{"comment", "firstname", "lastname", "email"}

// pbsTokenNameParam is a token's name, the part after the "!", as a PATH
// parameter: PBS's Tokenname is a safe id, which has no leading dot.
var pbsTokenNameParam = apischema.Property{
	Type: apischema.String, Pattern: pbsSafeIDPattern, MaxLength: apischema.Ptr(64), Typetext: "<token name>",
	Description: "API token name, the part after the \"!\" in user@realm!name.",
}

// pbsACLPathParam is an ACL path (ACL_PATH_SCHEMA): "/" or segments of a safe
// id, up to 128 characters. As a body or query value it is no path segment.
var pbsACLPathParam = apischema.Property{
	Type: apischema.String, Pattern: `^(?:/|(?:/(?:[A-Za-z0-9_][A-Za-z0-9._\-]*))+)$`,
	MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(128), Typetext: "<acl path>",
	Description: "An ACL path, such as /datastore/datastore01.",
}

// pbsAuthIDPattern is PBS's Authid: user@realm, or user@realm!token.
const pbsAuthIDPattern = `^[^\s:/[:cntrl:]]+@[A-Za-z0-9_][A-Za-z0-9._\-]*(?:![A-Za-z0-9_][A-Za-z0-9._\-]*)?$`

// pbsUserIDParam is a PBS user id as a PATH parameter, name@realm, as the access
// area's PVE one is: percent-encoded, with no leading dot. The client refuses
// what the decoded value would make of the path.
var pbsUserIDParam = func() apischema.Property {
	p := accessUserIDParam
	p.Description = "PBS user id in name@realm form, percent-encoded (\"alice%40pbs\")."
	return p
}()

// pbsSingleLine is a PBS text field of one line (SINGLE_LINE_COMMENT_SCHEMA's
// pattern, as pbsSingleLineCommentParam declares it), within min and max characters.
func pbsSingleLine(minLen, maxLen int, typetext, description string) apischema.Property {
	p := pbsSingleLineCommentParam()
	p.MinLength = apischema.Ptr(minLen)
	p.MaxLength = apischema.Ptr(maxLen)
	p.Typetext = typetext
	p.Description = description
	return p
}

// pbsForceParam is the ?force= confirmation of a change that can cut Nexara off
// from the server. Its source is stated: on a PUT or POST an unsourced
// parameter is read from the body, where no caller puts this one.
func pbsForceParam(what string) apischema.Property {
	return apischema.Property{
		Type: apischema.Boolean, Optional: true, Default: false, Source: apischema.SourceQuery,
		Typetext: "<boolean>",
		Description: "Proceed even though " + what + " is what Nexara uses to reach this PBS server. Omitted, " +
			"the request is refused with 409 and an explanation, and nothing is changed.",
	}
}

// pbsUserFieldParams are the properties of a PBS user, create and update alike
// (pbs-api-types UserWithTokens, apidoc POST /access/users).
func pbsUserFieldParams() apischema.Properties {
	return apischema.Properties{
		"comment":   pbsSingleLine(0, 128, "<string>", "One line of up to 128 characters."),
		"email":     pbsSingleLine(2, 64, "<email>", "The user's e-mail address, 2 to 64 characters."),
		"firstname": pbsSingleLine(2, 64, "<string>", "First name, 2 to 64 characters."),
		"lastname":  pbsSingleLine(2, 64, "<string>", "Last name, 2 to 64 characters."),
		"enable": {
			Type: apischema.Boolean, Optional: true, Typetext: "<boolean>",
			Description: "Whether the account is enabled. PBS's default is enabled.",
		},
		"expire": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Typetext: "<epoch>",
			Description: "When the account expires, in seconds since the epoch. 0 is never.",
		},
	}
}

// registerPBSAccessEndpoints declares the access control routes of a PBS server.
func registerPBSAccessEndpoints(reg *Registry, h *handlers.BackupHandler) {
	userParams := func(extra apischema.Properties) apischema.Properties {
		return pbsParams(withParams(apischema.Properties{"userid": pbsUserIDParam}, extra))
	}

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/users",
		Description: "List a PBS server's users, as PBS gives them, with include_tokens each user's API tokens " +
			"(never their secrets). Without Sys.Audit on /access/users PBS lists only the token's own user. " +
			"Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"include_tokens": {
				Type: apischema.Boolean, Optional: true, Default: false, Typetext: "<boolean>",
				Description: "Also list each user's API tokens.",
			},
		}),
		Handler: h.ListPBSUsers,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/users/:userid",
		Description: "Read one PBS user, with the digest of PBS's user file, which a change sends back. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  userParams(nil),
		Handler:     h.GetPBSUser,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/domains",
		Description: "List the realms of a PBS server, the choices of a user's realm: each with its type " +
			"(pam, pbs, openid, ldap, ad) and comment, and whether it is the default. Requires view:pbs on the " +
			"server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSRealms,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/access/users",
		Description: "Add a PBS user, under PBS's own names, as PBS's Add User does. PBS saves the user and then " +
			"sets the password, so a refused password leaves the user created, which the answer says. The " +
			"password is never returned, logged or audited. Requires manage:pbs on the server's cluster, or the " +
			"instance-wide manage:pbs when it is standalone." + pbsAccessWriteNote + " Audited as pbs_user_created.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(withParams(pbsUserFieldParams(), apischema.Properties{
			"userid": {
				Type:      apischema.String,
				Pattern:   `^[^\s:/[:cntrl:]]+@[A-Za-z0-9_][A-Za-z0-9._\-]*$`,
				MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(64), Typetext: "<user@realm>",
				Description: "The new user's id, name@realm.",
			},
			"password": pbsSingleLine(8, 64, "<password>",
				"The user's password, 8 to 64 characters. Omitted, the user has none, as a user that only owns "+
					"API tokens wants. A pam user's password needs a superuser."),
		})),
		Handler: h.CreatePBSUser,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/access/users/:userid",
		Description: "Change a PBS user: only what the body names is sent, delete clears the properties it names, " +
			"and digest, the user read's, makes PBS refuse the change (409) when its user file has changed since. " +
			"Disabling the user whose token Nexara uses, or setting its expiry, needs ?force=true. A password is " +
			"not changed here: PBS refuses it for a token. Requires manage:pbs on the server's cluster, or the " +
			"instance-wide manage:pbs when it is standalone." + pbsAccessWriteNote + " Audited as pbs_user_updated.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: userParams(withParams(pbsUserFieldParams(), apischema.Properties{
			"delete": {
				Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String, Enum: slices.Clone(pbsUserDeletable)},
				MaxLength: apischema.Ptr(len(pbsUserDeletable)), Typetext: "<property>[,<property>...]",
				Description: "Properties to clear: comment, firstname, lastname, email.",
			},
			"digest": pbsDigestParam,
			"force":  pbsForceParam("this user's account"),
		})),
		Handler: h.UpdatePBSUser,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/access/users/:userid/unlock-tfa",
		Description: "Clear a PBS user's second-factor lock-out, as PBS's Unlock TFA does, and answer whether " +
			"the user was locked (false for a user with no second factor; 404 for a user PBS does not have). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs " +
			"when it is standalone." + pbsAccessWriteNote + " Audited as pbs_user_tfa_unlocked.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  userParams(nil),
		Handler:     h.UnlockPBSUserTFA,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/access/users/:userid",
		Description: "Remove a PBS user, with its API tokens and ACL entries. Removing the user whose token Nexara " +
			"uses needs ?force=true. With digest PBS refuses (409) when its user file has changed since that " +
			"read. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is " +
			"standalone." + pbsAccessWriteNote + " Audited as pbs_user_deleted.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: userParams(apischema.Properties{
			"digest": pbsDigestParam,
			"force":  pbsForceParam("this user's account"),
		}),
		Handler: h.DeletePBSUser,
	})
	tokenParams := func(extra apischema.Properties) apischema.Properties {
		return userParams(withParams(apischema.Properties{"token_name": pbsTokenNameParam}, extra))
	}
	tokenFields := func() apischema.Properties {
		fields := pbsUserFieldParams()
		return apischema.Properties{
			"comment": fields["comment"], "enable": fields["enable"], "expire": fields["expire"],
			"digest": pbsDigestParam,
		}
	}

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/users/:userid/token",
		Description: "List a PBS user's API tokens, each with its name and id, never its secret. Requires view:pbs " +
			"on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  userParams(nil),
		Handler:     h.ListPBSTokens,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/users/:userid/token/:token_name",
		Description: "Read one PBS API token's metadata, with the digest of PBS's user file, which a change sends " +
			"back. The secret is never returned. Requires view:pbs on the server's cluster, or the instance-wide " +
			"view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  tokenParams(nil),
		Handler:     h.GetPBSToken,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/access/users/:userid/token/:token_name",
		Description: "Generate a PBS API token, as PBS's Add API Token does. The answer is {status, tokenid, secret}: " +
			"the secret is shown this once (Cache-Control: no-store), never stored by Nexara, logged or audited. " +
			"A user PBS does not have answers 404, as PBS itself would make the token. " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone." +
			pbsAccessWriteNote + " Audited as pbs_token_created, naming the token id only.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  tokenParams(tokenFields()),
		Handler:     h.CreatePBSToken,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/access/users/:userid/token/:token_name",
		Description: "Change a PBS API token: only what the body names is sent, delete clears its comment, and digest " +
			"makes PBS refuse the change (409) when its user file has changed since the read. regenerate " +
			"(PBS 3.3.7) makes a new secret, answered once as {status: regenerated, tokenid, secret} " +
			"(Cache-Control: no-store); from PBS 4.2.12 it also needs Permissions.Modify on /access/acl. " +
			"Regenerating, disabling or setting the expiry of the token Nexara uses needs ?force=true: Rotate " +
			"regenerates it and stores the new secret. Requires manage:pbs on the server's cluster, or the " +
			"instance-wide manage:pbs when it is standalone." + pbsAccessWriteNote +
			" Audited as pbs_token_updated or pbs_token_regenerated.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: tokenParams(withParams(tokenFields(), apischema.Properties{
			"regenerate": {
				Type: apischema.Boolean, Optional: true, Typetext: "<boolean>",
				Description: "Generate a new secret; the old one stops working at once.",
			},
			"delete": {
				Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String, Enum: []string{"comment"}},
				MaxLength: apischema.Ptr(1), Typetext: "comment", Description: "Properties to clear: comment.",
			},
			"force": pbsForceParam("this token"),
		})),
		Handler: h.UpdatePBSToken,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/access/users/:userid/token/:token_name",
		Description: "Remove a PBS API token and its ACL entries. Removing the token Nexara uses needs ?force=true. " +
			"With digest PBS refuses (409) when its user file has changed since that read. Requires delete:pbs on " +
			"the server's cluster, or the instance-wide delete:pbs when it is standalone." + pbsAccessWriteNote +
			" Audited as pbs_token_deleted.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: tokenParams(apischema.Properties{
			"digest": pbsDigestParam,
			"force":  pbsForceParam("this token"),
		}),
		Handler: h.DeletePBSToken,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/rotate-token",
		Description: "Rotate the API token Nexara uses on this PBS server: PBS regenerates it and Nexara stores the " +
			"new secret, encrypted, in one step that holds the server's record, so no edit of the server lands " +
			"between the two. The pairing a PVE storage added from this server relies on is kept, and those " +
			"storages keep the old secret and fail until they are edited. The answer never carries the secret; " +
			"if Nexara could not store it the answer says the token was regenerated and a new one must be " +
			"entered with Edit server. Requires manage:pbs on the server's cluster, or the instance-wide " +
			"manage:pbs when it is standalone." + pbsAccessWriteNote + " Audited as pbs_token_rotated.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.RotatePBSToken,
	})
	optional := func(p apischema.Property) apischema.Property { p.Optional = true; return p }
	authID := func(description string) apischema.Property {
		return apischema.Property{
			Type: apischema.String, Pattern: pbsAuthIDPattern, MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(64),
			Typetext: "<user@realm[!token]>", Description: description,
		}
	}
	tfaParams := func(extra apischema.Properties) apischema.Properties {
		return userParams(withParams(apischema.Properties{"entry_id": {
			Type: apischema.String, Pattern: apischema.Rule("tfa-entry-id"), MaxLength: apischema.Ptr(128),
			Typetext: "<entry id>", Description: "The second factor's entry id, as the TFA list reports it.",
		}}, extra))
	}

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/acl",
		Description: "List a PBS server's ACL entries, as PBS gives them: path, user or token, role and whether it " +
			"propagates; path limits them to one path, and with exact to that path's own. Without Sys.Audit on " +
			"/access/acl PBS answers an empty list, not an error. Requires view:pbs on the " +
			"server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"path": optional(pbsACLPathParam),
			"exact": {
				Type: apischema.Boolean, Optional: true, Default: false, Typetext: "<boolean>",
				Description: "With path, only that path's own entries.",
			},
		}),
		Handler: h.ListPBSACL,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/roles",
		Description: "List PBS's roles with the privileges each holds, the choices of an ACL entry's role. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSRoles,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/tfa",
		Description: "List the second factors of a PBS server's users, described and never with their secrets: " +
			"type, description, creation time and whether enabled, and whether the user is locked out. Without " +
			"Sys.Audit on /access/users PBS lists only its own user's. Requires view:pbs on the server's " +
			"cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSTFA,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/access/permissions",
		Description: "Show a user's or token's permissions on a PBS server, as PBS's Show Permissions does: PBS's map " +
			"of ACL path to each privilege held there and whether it propagates, for auth_id (PBS asks Sys.Audit " +
			"on /access for anyone but the token itself) and, with path, for that path alone. Requires view:pbs " +
			"on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"auth_id": optional(authID("The user or token whose permissions to show. Omitted, the token's own.")),
			"path":    optional(pbsACLPathParam),
		}),
		Handler: h.GetPBSAccessPermissions,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/access/acl",
		Description: "Grant a role to a PBS user or token on a path, or with delete remove that entry, as PBS's " +
			"Add and Remove do (a group is not supported by PBS). Any grant or removal naming Nexara's own " +
			"token or its user needs ?force=true: a role on a deeper path or a grant that does not " +
			"propagate can narrow what Nexara can do. digest, " +
			"the ACL read's, makes PBS refuse the change (409) when its ACL has changed since. Requires " +
			"manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone, and " +
			"delete:pbs to remove an entry." + pbsAccessWriteNote + " Audited as pbs_acl_granted or pbs_acl_removed.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"path":    pbsACLPathParam,
			"auth-id": authID("The user or API token the entry is for."),
			"role": {
				Type: apischema.String, Pattern: `^[A-Za-z][A-Za-z0-9]*$`, MaxLength: apischema.Ptr(64),
				Typetext: "<role>", Description: "A role, as the roles list names it. PBS judges which exist.",
			},
			"propagate": {
				Type: apischema.Boolean, Optional: true, Typetext: "<boolean>",
				Description: "Whether the entry applies below the path too. PBS's default is yes.",
			},
			"delete": {
				Type: apischema.Boolean, Optional: true, Default: false, Typetext: "<boolean>",
				Description: "Remove the entry instead of adding it.",
			},
			"digest": pbsDigestParam,
			"force":  pbsForceParam("this token or its user"),
		}),
		Handler: h.UpdatePBSACL,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/access/tfa/:userid/:entry_id",
		Description: "Change a second factor's description or enabled flag. PBS asks for the password of the caller's " +
			"user unless it is root@pam, and Nexara holds none: any other token is answered 403 with that " +
			"reason. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is " +
			"standalone." + pbsAccessWriteNote + " Audited as pbs_tfa_updated.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: tfaParams(apischema.Properties{
			"description": pbsSingleLine(0, 255, "<string>", "The second factor's description."),
			"enable": {
				Type: apischema.Boolean, Optional: true, Typetext: "<boolean>",
				Description: "Whether the second factor is enabled.",
			},
		}),
		Handler: h.UpdatePBSTFAEntry,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/access/tfa/:userid/:entry_id",
		Description: "Remove a second factor. PBS asks for the password of the caller's user unless it is root@pam, " +
			"and Nexara holds none: any other token is answered 403 with that reason. Requires delete:pbs on " +
			"the server's cluster, or the instance-wide delete:pbs when it is standalone." + pbsAccessWriteNote +
			" Audited as pbs_tfa_deleted.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  tfaParams(nil),
		Handler:     h.DeletePBSTFAEntry,
	})
}
