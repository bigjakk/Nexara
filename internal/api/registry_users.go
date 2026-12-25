package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The shared declaration vocabulary this file uses — globalCheck and
// optString — lives in registry_vms.go, where the first migrated domain
// defined it.

// userScope is the prefix the account-management routes hang off.
//
// These are NEXARA accounts — who may sign in to this install — as opposed
// to the Proxmox users in registry_access.go, which belong to one cluster.
// That is why every check here is global: an account is an instance-wide
// object and no path in this domain names a cluster.
const userScope = pathPrefix + "users"

// serviceUserScope is where service users are created and their keys kept. The account itself is
// one of userScope's: listed, edited, deactivated and deleted there.
const serviceUserScope = pathPrefix + "service-users"

// serviceUserNamePattern is a service user's name: lower case, so that it is one name however it
// is typed, and never an @, which the account's email column refuses for one (migrations/000193).
const serviceUserNamePattern = `^[a-z0-9]([a-z0-9._-]{0,62}[a-z0-9])?$`

// userIDParam is a Nexara account's row id as a PATH parameter.
//
// It is spelled :id because that is what the three routes already register,
// and "id" is one of the two names clusterIDFromParam falls back to
// (gateParamNames in registry.go). That is safe only because it resolves to
// the PATH — checkPathParams refuses the same name declared as a body or
// query parameter — and because nothing in this domain is cluster-scoped,
// so the fallback is never reached.
var userIDParam = apischema.Property{
	Type:        apischema.String,
	Format:      "uuid",
	Source:      apischema.SourcePath,
	Typetext:    "<uuid>",
	Description: "Nexara user identifier.",
}

// userUpdateReason is the Deferred justification for PUT /api/v1/users/:id,
// and it is the one route in this tranche where the answer was not simply
// "hoist the call".
//
// Update takes manage:user unconditionally — that part IS a static gate and
// would hoist cleanly — but it ALSO takes manage:role, and only when the
// body carries `role`. A Check would state the first and say nothing about
// the second, so Describe() would render "manage:user" and an operator
// building a role from the docs would grant exactly that, then get a 403 on
// the one field they cared about with nothing telling them which grant they
// were missing. Deferred keeps the whole decision in one place and makes the
// reason carry both halves; the route's Description spells them out for the
// docs, the way every Deferred route in registry_veeam.go does.
//
// It is also the shape the guards check hardest: registryEnforcementGaps
// walks a Deferred route's handler and fails unless it reaches a permission
// leaf, which a Check installs no obligation to do.
const userUpdateReason = "the gate is CONDITIONAL on the body: the handler requires manage:user for any " +
	"edit, an ADDITIONAL manage:role when `role` is present, and what the account holds decides what a " +
	"changed `email` needs, which middleware cannot decide because it runs before the body is read — and a " +
	"static Check would document only the first of them"

// registerUserEndpoints declares UserHandler's routes: the four account routes
// — three a plain global Check (two view:user, one manage:user) and the fourth
// the conditional Deferred above — and the link resets (single sign-on, every
// single sign-on account, directory) and the creation of a service user, each a global
// manage:user Check.
//
// What stays in the handlers is what the declaration cannot see: the refusal
// to touch the system account, the refusal to change your own role or active
// status, the refusal to delete your own account, and the session revocation
// that has to follow a deactivation.
func registerUserEndpoints(reg *Registry, h *handlers.UserHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   userScope,
		Description: "List Nexara's user accounts with their RBAC role names, auth source and 2FA " +
			"enrollment. Each user also carries roles, its global RBAC role names. sso_linked says whether an SSO " +
			"account is bound to its provider identity, and directory_linked whether a directory account is " +
			"bound to its directory entry; neither identity is returned. A service " +
			"user (auth_source service) carries api_key_count, its keys that work now, and api_key_last_used_at. " +
			"All four are sent only to a caller with manage:user.",
		Group:       "User Management",
		Permissions: globalCheck("view", "user"),
		Parameters:  apischema.Properties{},
		Handler:     h.List,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   userScope + "/:id",
		Description: "Get one Nexara user account, with roles (its global RBAC role names) as the listing " +
			"answers them. PUT answers the same shape.",
		Group:       "User Management",
		Permissions: globalCheck("view", "user"),
		Parameters:  apischema.Properties{"id": userIDParam},
		Handler:     h.Get,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   userScope + "/:id",
		Description: "Change a Nexara user account. Requires manage:user; changing `role` requires " +
			"manage:role IN ADDITION. Every field is optional and an omitted one is left alone. A caller " +
			"cannot change their own role or their own active status, the system account cannot be " +
			"edited, and deactivating an account ends every one of its sessions at once, so none of its " +
			"refresh tokens works afterwards; an access token it was already issued is refused at its next " +
			"request, except on the owner's remedies (sign out everywhere, end a session, change the password), " +
			"which admit an ended session. The deactivation and the " +
			"end of the account's sessions are one transaction: when the sessions cannot be ended the " +
			"account stays active and the answer (503, or 500) says it was NOT changed; an answer that " +
			"says the change could not be confirmed means it may have taken effect, and repeating it is " +
			"safe. Only the fields in the request are written, so an edit never undoes another edit's " +
			"change to a field it did not mention.\n\n" +
			"`email` changes a local account's sign-in address and where its password links go. 422 not_local " +
			"for a directory or single sign-on account, 422 service_user for a service user, 422 invalid_email (a plain ASCII address is needed), 409 email_taken (any account, ignoring " +
			"case). Changing another account's needs manage:role as well when it holds any role assignment or " +
			"the admin tier; and for a portal account (on an active portal machine, or invited and without a " +
			"password yet) global manage:portal, plus view, execute, console, manage and delete on the kind of " +
			"each of its machines at that cluster (403 otherwise). The address, the spending of every unused " +
			"set-password and reset link and the end of every session of the account (the caller's too, for " +
			"their own) are one transaction with the other fields; an API key cannot change its own owner's; the password and 2FA stay. invite_needed is " +
			"true when the account has no password yet: send it a new invite. An unchanged address is not a " +
			"change. Audited as user_email_changed, with the old and new address.",
		Group:       "User Management",
		Permissions: Permissions{Deferred: userUpdateReason},
		Parameters:  updateUserParams(),
		Handler:     h.Update,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   userScope + "/:id",
		Description: "Delete a Nexara user account. A caller cannot delete their own account, and the " +
			"system account cannot be deleted. An account that owns active portal machines answers 422 " +
			"owns_machines: details.machines lists those in clusters where the caller holds manage:portal and " +
			"may view the guest's kind, details.hidden says it owns others, and details.confirm, given only " +
			"when it owns no others, is the detach_machines value that deletes it. That delete detaches the " +
			"machines (everyone on them loses portal access; the records and their history stay) and deletes " +
			"the account in one transaction, each detach audited as portal_machine_detached with reason " +
			"owner_deleted. Sent while the account owns other machines than the refusal listed, or one the " +
			"caller cannot see or manage, it changes nothing and answers the refusal again with what the " +
			"account owns now (409 when the machines changed during the delete and it owns none by then: send " +
			"it again); an account that owns none by then is simply deleted. Either way the account leaves the " +
			"portal machines it is a member of, each audited as portal_person_removed with reason " +
			"account_deleted. 404 when the account is gone.",
		Group:       "User Management",
		Permissions: globalCheck("manage", "user"),
		Parameters: apischema.Properties{
			"id": userIDParam,
			"detach_machines": optString(64, "<confirm>", "The owns_machines refusal's details.confirm: detach "+
				"the account's portal machines and delete it. Refused unless the account owns exactly the "+
				"machines that refusal listed, or none by then."),
		},
		Handler: h.Delete,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   serviceUserScope,
		Description: "Create a service user: an account for a program, with no password, no second factor and " +
			"no way to sign in, which calls the API with keys made for it (POST /service-users/:id/api-keys). It is " +
			"listed, edited, deactivated and deleted as any account under /users, where its auth_source is " +
			"service and its email is its name. Give it roles beyond Viewer with POST /rbac/users/:user_id/roles. " +
			"409 when an account has the name. Audited as service_user_created.",
		Group:       "User Management",
		Permissions: globalCheck("manage", "user"),
		Parameters: apischema.Properties{
			"name": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(64),
				Pattern:   serviceUserNamePattern,
				Typetext:  "<name>",
				Description: "The account's name, which cannot be changed: lower-case letters, digits, dots, dashes " +
					"and underscores, with a letter or digit at each end.",
			},
			"display_name": optString(200, "<string>", "Name shown beside it. Omitted or empty, the name is used."),
			"rbac_role": {
				Type:        apischema.String,
				Optional:    true,
				Enum:        []string{"viewer", "none"},
				Default:     "none",
				Typetext:    "<viewer|none>",
				Description: "The role it starts with, given globally: Viewer, or none.",
			},
		},
		Handler: h.CreateServiceUser,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   userScope + "/:id/sso-link",
		Description: "Reset a single sign-on account's link to its identity provider: the stored issuer and " +
			"subject are cleared, so the account's next SSO sign-in links again to whichever identity " +
			"presents its address, when the provider says it verified that address (email_verified), and every session of the account ends at once (an access token " +
			"already issued is refused at its next request, except on the owner's remedies, which admit an " +
			"ended session). 400 when the account has no link (a local or " +
			"LDAP account never has one). A caller cannot reset their own (403). The reset and the end of the " +
			"sessions are one transaction: an answer that says the link was NOT reset changed nothing; " +
			"one that says it could not be confirmed may have taken effect, and repeating it is safe. " +
			"Audited as user_sso_link_reset.",
		Group:       "User Management",
		Permissions: globalCheck("manage", "user"),
		Parameters:  apischema.Properties{"id": userIDParam},
		Handler:     h.ResetSSOLink,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   userScope + "/:id/directory-link",
		Description: "Reset a directory (LDAP) account's link to its directory entry: the stored entry " +
			"identifier (entryUUID or objectGUID) is cleared, so the account's next sign-in or sync binds it " +
			"again to whichever entry presents its address, and every session of the account ends at once " +
			"(an access token already issued is refused at its next request, except on the owner's remedies, " +
			"which admit an ended session). 400 when the account has no link " +
			"(a local or SSO account never has one). A caller cannot reset their own (403). The reset and the end of " +
			"the sessions are one transaction: an answer that says the link was NOT reset changed nothing; one " +
			"that says it could not be confirmed may have taken effect, and repeating it is safe. Audited as " +
			"user_directory_link_reset.",
		Group:       "User Management",
		Permissions: globalCheck("manage", "user"),
		Parameters:  apischema.Properties{"id": userIDParam},
		Handler:     h.ResetDirectoryLink,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pathPrefix + "oidc/links",
		Description: "Reset the provider link of EVERY single sign-on account at once, for after an OIDC " +
			"configuration's issuer has moved (an account stays bound to the issuer it linked under, so " +
			"each is refused until reset). Each account's next SSO sign-in links again by address, when the provider " +
			"says it verified the address (email_verified), and every " +
			"session of each account ends at once, the caller's own included when they sign in by SSO. " +
			"Answers {\"reset\": <accounts cleared>}. One transaction, one audit row (oidc_links_reset); an answer that says the " +
			"reset could not be confirmed may have taken effect, and repeating it is safe.",
		Group:       "User Management",
		Permissions: globalCheck("manage", "user"),
		Parameters:  apischema.Properties{},
		Handler:     h.ResetAllSSOLinks,
	})
}

// updateUserParams is the body of PUT /api/v1/users/:id.
//
// All four are TRISTATE — the request struct's fields were pointers — so
// none carries a Default: an omitted key leaves the stored value alone. The
// handler reads each through an Opt accessor and acts, its "cannot change
// your own active status" refusal included, only on a field that was
// SUPPLIED, which a default never is (apischema.Property.Default); a Default
// would therefore change nothing but the docs, which would then describe
// every unrelated edit as setting the account's active state.
//
// `role` is the legacy two-value column, not an RBAC role. Its vocabulary
// moves here from the handler's own `!= "admin" && != "user"` check, which
// means an unknown value is now refused by the schema before the
// manage:role check runs — a 400 where it used to be a 403 for a caller who
// held neither grant. That is the registry's ordinary ordering (validate,
// then authorize) and the vocabulary it leaks is already in the API docs.
func updateUserParams() apischema.Properties {
	return apischema.Properties{
		"id": userIDParam,
		"display_name": optString(200, "<string>",
			"New display name. Omitted, the stored one is kept."),
		"email": optString(320, "<email>",
			"New sign-in address of a local account, trimmed. Omitted, or the same as now, nothing changes."),
		"is_active": {
			Type:     apischema.Boolean,
			Optional: true,
			// NO Default. See the function comment: a default here would
			// document every edit that never mentioned it as flipping it.
			Typetext: "<boolean>",
			Description: "Whether the account may sign in. Omitted, it is left as it is. Setting it false " +
				"ends the account's sessions at once (an access token already issued is refused at its next " +
				"request, except on the owner's remedies, which admit an ended session). A caller cannot change " +
				"their own.",
		},
		"role": {
			Type:     apischema.String,
			Optional: true,
			Enum:     []string{"admin", "user"},
			Typetext: "<admin|user>",
			Description: "The account's built-in tier. Changing it requires manage:role in addition to " +
				"manage:user, and a caller cannot change their own. Omitted, it is left as it is.",
		},
	}
}
