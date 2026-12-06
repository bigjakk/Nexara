package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The shared declaration vocabulary this file uses — clusterScope,
// clusterCheck, clusterParams, withParams and optString — lives in
// registry_vms.go, where the first migrated domain defined it.

// accessScope is the prefix every route in this domain hangs off. It is one
// segment deeper than clusterScope because router.go mounted these through
// clusters.Group("/:cluster_id/access"), and the group's path has to be spelled
// out here: mountRegistry attaches every endpoint at its full path so that the
// permission middleware shows up in the route's own Handlers slice (see
// mountRegistry in registry.go for why a Group would hide it).
const accessScope = clusterScope + "/access"

// Every route in this domain is a cluster-scoped Check on ONE resource, whose
// name is handlers.AccessResource rather than a literal here. The const carries
// the reason the resource exists at all — manage:access can mint an
// Administrator token, so migrations/000085_access_permissions.up.sql seeds it
// to Admin alone — and a second spelling of "access" in this file would be a
// copy that silently diverges the day that resource is renamed.
func accessView() Permissions   { return clusterCheck("view", handlers.AccessResource) }
func accessManage() Permissions { return clusterCheck("manage", handlers.AccessResource) }

// ── Path parameters ────────────────────────────────────────────────────
//
// Four of the five identifiers below become a SEGMENT of a Proxmox request
// path (internal/proxmox/client_access.go builds them with url.PathEscape), and
// PathEscape escapes "/" but leaves "." and ".." alone. pveproxy takes such a
// segment literally (proxmox.validatePathSegment records the evidence), but a
// normalising proxy in front of it resolves an un-anchored value upward and
// lands the request on the PARENT collection or above it: there DELETE
// /access/groups/. is the group COLLECTION, not the group the caller named,
// and /access/groups/.. is one level further up still. Keeping those two
// segments out is what every pattern below is for, which RE2 cannot express as
// a negative lookahead; registry_networks.go's pveObjectNamePattern and
// registry_ceph.go's cephPoolNameParam carry the same anchor for the same
// reason.
//
// Each pattern is deliberately the tightest thing that costs NOTHING a real
// caller sends, rather than the tightest thing that reads well. A narrowing here
// does not fail loudly — it 400s one operator with one unusual identifier, months
// later — so the classes below are derived from what the client-side validators
// accept and what encodeURIComponent emits, not from what looks like a sensible
// identifier.
//
// What is DIFFERENT here, and is the reason these are not simply
// pveObjectNameParam, is that the value arrives PERCENT-ENCODED. Fiber v3.6
// decodes only the escapes of unreserved characters (and resolves dot segments)
// before routing, so an "@" stays "%40", and a PVE user id is "name@realm", so a correct
// client sends "nexara%40pve" — see accessParam's own doc comment in
// handlers/access.go. The pattern therefore describes the value as it arrives on
// the wire, not as the handler will read it.
//
// The client-side validators stay exactly where they are. validateUserID,
// validateTokenID, validateGroupID, validateRoleID and validateRealm run on the
// DECODED value inside internal/proxmox, which is the only place that can see
// it: a bare "%2e%2e" is resolved away by the router now, but "..%2F" or
// "%2e%2e%40x" inside one segment arrives with dots and an escape, satisfies a
// pattern over the encoded form, and is a traversal only after url.PathUnescape. Those validators refuse "." and ".." by name, and they
// own the identifier vocabulary (the name@realm shape, the realm's leading
// letter). Nothing here replaces them; this is the same refusal made one layer
// earlier, with a message that names the parameter.
//
// Three of the four are spelled in the const block below because they are this
// domain's alone. The fourth, accessNamePattern, is a `var` under it instead:
// its rule is shared with pool ids and lives in the catalogue, for the reason
// its own comment gives.
const (
	// accessUserIDPattern is the ONE identifier that legitimately carries a
	// percent-escape: encodeURIComponent turns the "@" of "name@realm" into
	// "%40", and a literal "@" is also legal in a path segment (RFC 3986), so
	// both spellings have to pass. The alternation also admits a well-formed
	// escape anywhere, for a client that encodes more than it had to.
	//
	// The literal class is encodeURIComponent's OWN unreserved set — letters,
	// digits and `- _ . ! ~ * ' ( )` — plus "@", and it has to be, because
	// those are exactly the characters a correct client does NOT escape.
	// validateUserID (internal/proxmox/client_access.go) accepts every one of
	// them in the name half: it refuses only "/", "\", "%", control characters
	// and a name of exactly "." or "..". Narrowing the class to [A-Za-z0-9._@-]
	// would 400 a PVE-valid id like "o'brien@ad" that works today — an
	// apostrophe in an AD-realm username is ordinary.
	//
	// The ONE narrowing that stays is the first character, which excludes ".".
	// That is the traversal anchor, and it costs a leading-dot name such as
	// ".svc@pve" — a value validateUserID would accept. It is on the record
	// rather than hidden: a dot-led PVE account is vanishingly rare, and a raw
	// "." or ".." segment reaching url.PathEscape is the thing this refusal
	// exists for.
	accessUserIDPattern = `^(?:[A-Za-z0-9_@!~*'()-]|%[0-9A-Fa-f]{2})(?:[A-Za-z0-9._@!~*'()-]|%[0-9A-Fa-f]{2})*$`

	// accessTokenIDPattern is proxmox.accessTokenIDPattern verbatim — PVE's own
	// token-subid format. No percent-escape is admitted, and that is deliberate
	// rather than an omission: every character this class allows is one
	// encodeURIComponent leaves alone, so a correct client never sends an
	// escape here and admitting one would only widen what reaches the decoder.
	accessTokenIDPattern = `^[A-Za-z][A-Za-z0-9._-]+$`

	// accessRealmPattern is proxmox.accessRealmPattern verbatim.
	accessRealmPattern = `^[A-Za-z][A-Za-z0-9._-]*$`
)

// accessNamePattern is a PVE group or role id. proxmox.accessNamePattern is
// `^[A-Za-z0-9._-]+$`, which matches ".." — so what this carries is that class
// MINUS exactly {".", ".."}, which is what proxmox.validateAccessName refuses
// by name. Nothing else is taken away, and that exactness is the point: a group
// or role created outside Nexara must not become unreadable and undeletable
// through it.
//
// THE RULE ITSELF IS NOT SPELLED HERE, and that is the whole reason this line
// is a binding rather than a regex. Pool ids are the same charset in the same
// kind of path slot and need the identical carve-out, so the rule lives in the
// catalogue as path-safe-dotted-name and registry_pools.go's poolIDParam reads
// the same entry. A second copy here would be one rule in two files — invisible
// to TestNoInlinePatternIsWrittenTwice and TestNoInlinePatternRestatesACataloguedRule
// alike, because this identifier is not a literal — and neither copy would then
// be individually killable, since a mutation to either leaves the other
// refusing the same values.
//
// The catalogue entry carries the reasoning that used to sit here: why the
// regex has three branches (RE2 has no negative lookahead, so the pair is
// carved out by length), and why the obvious `^\.?[A-Za-z0-9_-][A-Za-z0-9._-]*$`
// is wrong in a way that does not look wrong — the optional leading dot eats
// the first character of "..archive" and makes a legal group unreachable.
var accessNamePattern = apischema.Rule("path-safe-dotted-name")

// accessUserIDParam is the PVE user id as a PATH parameter.
//
// The 192-character cap is three times validateUserID's own 64, because a
// 64-character user id in which every character was percent-escaped is 192
// characters on the wire. It is here to keep the path segment finite; the real
// 64 stays in validateUserID, which measures the decoded value.
var accessUserIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     accessUserIDPattern,
	MaxLength:   apischema.Ptr(192),
	Typetext:    "<user@realm>",
	Description: "PVE user id in name@realm form, percent-encoded (\"nexara%40pve\").",
}

// accessTokenIDParam is the API token NAME — the part after the "!" in
// "user@realm!tokenname", never the full token id.
var accessTokenIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     accessTokenIDPattern,
	MaxLength:   apischema.Ptr(64),
	Typetext:    "<token name>",
	Description: "API token name — the part after the \"!\" in user@realm!tokenname.",
}

// accessUserParams is the pair every per-user route carries.
func accessUserParams(extra apischema.Properties) apischema.Properties {
	return clusterParams(withParams(apischema.Properties{"userid": accessUserIDParam}, extra))
}

// accessTokenParams is accessUserParams plus the token name.
func accessTokenParams(extra apischema.Properties) apischema.Properties {
	return accessUserParams(withParams(apischema.Properties{"tokenid": accessTokenIDParam}, extra))
}

// accessNameParam builds a group or role id path parameter.
func accessNameParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Pattern:     accessNamePattern,
		MaxLength:   apischema.Ptr(64),
		Typetext:    "<id>",
		Description: description,
	}
}

// accessForceParam is the ?force= confirmation the four routes that can sever
// Nexara's own credential accept.
//
// Source is stated EXPLICITLY, and that is the load-bearing part: two of the
// four are PUTs, and ResolveSource reads an unsourced parameter on a mutating
// verb out of the BODY — where no caller has ever put this one. The frontend
// appends "?force=true" to the URL on all four.
//
// It is a Boolean rather than a string with an enum, which widens the accepted
// vocabulary slightly: forceRequested read only "1" and "true", where apischema
// also accepts "yes" and "on" (and refuses anything that is neither true nor
// false instead of silently reading it as "no"). Both changes point the same
// way. This flag decides whether Nexara is allowed to destroy the credential it
// reaches the cluster with, and "?force=yes" quietly meaning "no" is exactly the
// ambiguity the confirmation exists to remove.
func accessForceParam(what string) apischema.Property {
	return apischema.Property{
		Type:     apischema.Boolean,
		Optional: true,
		Default:  false,
		Source:   apischema.SourceQuery,
		Typetext: "<boolean>",
		Description: "Proceed even though " + what + " is the credential Nexara uses to reach this " +
			"cluster. Omitted, the request is refused with 409 and an explanation — or, when Nexara " +
			"cannot read the cluster's record to check, with 500 (404 if the cluster does not exist) " +
			"and nothing is changed.",
	}
}

// accessDependencyForceParam is accessForceParam for the four routes that leave
// Nexara's token in place but can change what it may do: an ACL change, a group
// delete, a role edit and a role delete (handlers/access_dependency.go).
func accessDependencyForceParam() apischema.Property {
	prop := accessForceParam("")
	prop.Description = "Proceed even though the change touches what the permissions of the token Nexara " +
		"uses to reach this cluster rest on: an ACL entry for the token, its user or a group the user is " +
		"in, a group the user is in, or a role such an entry grants. Omitted, such a change is refused with " +
		"409 and an explanation, as is one Nexara could not check because it could not read the ACL, the " +
		"group or the user; 500 (404 if the cluster does not exist) when it cannot read the cluster's record."
	return prop
}

// accessExpireParam is a PVE account or token expiry, as a Unix timestamp.
//
// Zero means "never", which is Proxmox's own encoding and is why the minimum is
// 0 rather than 1. The ceiling is the last second of year 9999, a bound on a
// value that reaches strconv.FormatInt rather than a policy about how far ahead
// an operator may schedule one.
func accessExpireParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Integer,
		Optional:    true,
		Minimum:     apischema.Ptr(0.0),
		Maximum:     apischema.Ptr(253402300799.0),
		Typetext:    "<integer>",
		Description: description + " 0 never expires.",
	}
}

// registerAccessEndpoints declares all 40 of AccessHandler's routes.
//
// Every one of them is a plain cluster-scoped Check — 19 view:access and 21
// manage:access — and none is Deferred, Advisory or global. That uniformity is
// the domain's own shape rather than a simplification: each route acts on ONE
// cluster's Proxmox access model, reached through that cluster's own API token,
// and the cluster is the first parameter of every path. There is nothing for a
// handler to resolve that middleware could not.
//
// The guards each handler keeps are unrelated to the permission and stay in the
// handler body, which is where they can see what the schema cannot:
//
//   - guardSelfCredential, the 409 that refuses to destroy the token Nexara
//     authenticates with unless ?force= says so. It reads the cluster row, and a
//     row it cannot read is a refusal too (404, or 500), never a 409.
//   - accessUpdateAffectsAccess, which decides whether a user UPDATE is one of
//     the edits that can sever access (disable, expire, regroup) rather than one
//     that cannot affect an API token, and accessTokenUpdateAffectsAccess, the
//     same decision for a token UPDATE (regenerate, expire, privsep=true).
//   - the identifier validators in internal/proxmox/client_access.go, which run
//     on the DECODED path segment. See the note on the patterns above.
func registerAccessEndpoints(reg *Registry, h *handlers.AccessHandler) {
	// ── Users ─────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/users",
		Description: "List the cluster's Proxmox users. Sorted by user id, because PVE builds several " +
			"of these responses from an unsorted Perl hash and the order changes between requests. " +
			"Each user carries its groups and its API tokens' metadata (tokens: userid, tokenid, comment, " +
			"expire, privsep; never a secret, which Proxmox keeps apart). " +
			"A user's keys field (legacy two-factor entries) can hold TOTP secrets, so it is never " +
			"returned: has_keys says whether the field is set.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(nil),
		Handler:     h.ListUsers,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   accessScope + "/users",
		Description: "Create a Proxmox user. Omitting the password creates an account that cannot log " +
			"in interactively, which is what a user that exists only to own an API token wants.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters:  clusterParams(createAccessUserParams()),
		Handler:     h.CreateUser,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/users/:userid",
		Description: "Get one Proxmox user. Its groups arrive as an array here and as a comma-separated " +
			"string in the listing — that difference is Proxmox's. Like the listing, it never returns " +
			"the keys field, only has_keys.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  accessUserParams(nil),
		Handler:     h.GetUser,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   accessScope + "/users/:userid",
		Description: "Change a Proxmox user. Every field is optional and an omitted one is left alone; " +
			"sending one EMPTY clears it. Disabling the account, giving it an expiry or rewriting its " +
			"groups can stop its API tokens working, so those three require ?force=true when the account " +
			"is the one Nexara authenticates with. A comment or e-mail change does not.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: accessUserParams(withParams(updateAccessUserParams(), apischema.Properties{
			"force": accessForceParam("the account"),
		})),
		Handler: h.UpdateUser,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   accessScope + "/users/:userid",
		Description: "Delete a Proxmox user and, with it, every API token it owns, and its second factors, " +
			"group memberships and ACL entries. Deleting the account " +
			"Nexara authenticates with requires ?force=true. root@pam is refused with 409 whatever force says, " +
			"as Proxmox's own console refuses it.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters:  accessUserParams(apischema.Properties{"force": accessForceParam("the account")}),
		Handler:     h.DeleteUser,
	})

	// ── API tokens ────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/users/:userid/tokens",
		Description: "List the API tokens a Proxmox user owns. Secrets are never returned — Proxmox has no read-back endpoint for one.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  accessUserParams(nil),
		Handler:     h.ListTokens,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/users/:userid/tokens/:tokenid",
		Description: "Get one API token's metadata: its comment, expiry and privilege-separation flag. Never its secret.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  accessTokenParams(nil),
		Handler:     h.GetToken,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   accessScope + "/users/:userid/tokens/:tokenid",
		Description: "Mint a Proxmox API token. The response carries the secret, and this is the only " +
			"time it exists outside the cluster's own configuration — Proxmox will not show it again, and " +
			"it is deliberately kept out of the audit row. Surface it to the operator immediately.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters:  accessTokenParams(createAccessTokenParams()),
		Handler:     h.CreateToken,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   accessScope + "/users/:userid/tokens/:tokenid",
		Description: "Change an API token's metadata, or regenerate its secret. A regeneration invalidates " +
			"the previous secret immediately and returns the new one once, so regenerating the token Nexara " +
			"authenticates with requires ?force=true. So does giving that token an expiry (any value but 0) " +
			"or turning its privilege separation on: a separated token holds only what is granted to the " +
			"token itself, and never more than its user holds, so that can only take permissions away. " +
			"A comment change, an expiry of 0 and turning separation off do not. Answers in the create's shape: " +
			"info holds the token as stored, and value and full-tokenid are set only when it was regenerated.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: accessTokenParams(withParams(updateAccessTokenParams(), apischema.Properties{
			"force": accessForceParam("the token"),
		})),
		Handler: h.UpdateToken,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        accessScope + "/users/:userid/tokens/:tokenid",
		Description: "Revoke an API token. Revoking the one Nexara authenticates with requires ?force=true.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters:  accessTokenParams(apischema.Properties{"force": accessForceParam("the token")}),
		Handler:     h.DeleteToken,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/token-policy",
		Description: "The datacenter token policy the token dialogs follow (Proxmox VE 9.2.31): token_policy holds " +
			"its six keys (require-expiry, max-lifetime, default-to-max-lifetime, disallow-expiry-extension, " +
			"allow-extension-on-regenerate and require-privilege-separation), or is null when none is set and on " +
			"an older Proxmox, and now is Nexara's clock in " +
			"seconds since the epoch, by which the dialogs bound and prefill an expiry. Proxmox gives the " +
			"policy to any caller.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(nil),
		Handler:     h.GetTokenPolicy,
	})

	// ── Groups ────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/groups",
		Description: "List the cluster's Proxmox groups with their member lists.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(nil),
		Handler:     h.ListGroups,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        accessScope + "/groups",
		Description: "Create a Proxmox group.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"groupid": {
				Type:        apischema.String,
				Pattern:     accessNamePattern,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<id>",
				Description: "Identifier for the new group.",
			},
			"comment": accessCommentParam("Free-text note on the group."),
		}),
		Handler: h.CreateGroup,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/groups/:groupid",
		Description: "Get one Proxmox group and the users in it.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(apischema.Properties{"groupid": accessNameParam("PVE group id.")}),
		Handler:     h.GetGroup,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   accessScope + "/groups/:groupid",
		Description: "Change a group's comment. Omitting it leaves the stored comment alone; sending it " +
			"empty clears it. Membership is not edited here — a user's groups are a field on the USER.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"groupid": accessNameParam("PVE group id."),
			"comment": accessCommentParam("New note. Sent empty, it clears the stored one."),
		}),
		Handler: h.UpdateGroup,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   accessScope + "/groups/:groupid",
		Description: "Delete a Proxmox group. ACL entries granted to it stop applying. Deleting a group the " +
			"user of Nexara's own token is in requires ?force=true.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"groupid": accessNameParam("PVE group id."),
			"force":   accessDependencyForceParam(),
		}),
		Handler: h.DeleteGroup,
	})

	// ── Roles ─────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/roles",
		Description: "List the cluster's roles and their privileges. The built-in Administrator role's " +
			"privilege list is Proxmox's complete set of valid privileges, so a client can build a " +
			"privilege picker from this response rather than hardcoding one that dates.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(nil),
		Handler:     h.ListRoles,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        accessScope + "/roles",
		Description: "Create a custom Proxmox role.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"roleid": {
				Type:        apischema.String,
				Pattern:     accessNamePattern,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<id>",
				Description: "Identifier for the new role.",
			},
			"privs": accessPrivsParam(true),
		}),
		Handler: h.CreateRole,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/roles/:roleid",
		Description: "Get one role's privilege map.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(apischema.Properties{"roleid": accessNameParam("PVE role id.")}),
		Handler:     h.GetRole,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   accessScope + "/roles/:roleid",
		Description: "Replace a role's privilege list, or extend it with append=true. privs is REQUIRED " +
			"rather than optional: an absent value would have to mean either \"leave it alone\" or " +
			"\"remove everything\", and a client that forgot the field must not be able to disarm a role " +
			"by accident. Send it empty to clear the role deliberately. A replacement that removes a " +
			"privilege from a role granted to Nexara's own token, its user or one of the user's groups " +
			"requires ?force=true; append=true never does.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"roleid": accessNameParam("PVE role id."),
			"privs":  accessPrivsParam(false),
			"append": {
				Type:        apischema.Boolean,
				Optional:    true,
				Default:     false,
				Typetext:    "<boolean>",
				Description: "Add the listed privileges to the role instead of replacing its list.",
			},
			"force": accessDependencyForceParam(),
		}),
		Handler: h.UpdateRole,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   accessScope + "/roles/:roleid",
		Description: "Delete a custom Proxmox role. Proxmox refuses to delete a built-in one; the roles " +
			"listing marks those with special=true. Deleting a role granted to Nexara's own token, its " +
			"user or one of the user's groups requires ?force=true.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(apischema.Properties{
			"roleid": accessNameParam("PVE role id."),
			"force":  accessDependencyForceParam(),
		}),
		Handler: h.DeleteRole,
	})

	// ── ACL ───────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/acl",
		Description: "List the cluster's access control entries: which role each user, group or token holds on which path.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(nil),
		Handler:     h.ListACL,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   accessScope + "/acl",
		Description: "Grant roles on an ACL path, or revoke them with delete=true — Proxmox uses one " +
			"endpoint for both directions and the audit trail follows suit. At least one of users, groups " +
			"or tokens must name a subject. A grant or revoke for Nexara's own token, its user or one of the " +
			"user's groups requires ?force=true: either direction can take away what the token may do.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters: clusterParams(withParams(updateAccessACLParams(), apischema.Properties{
			"force": accessDependencyForceParam(),
		})),
		Handler: h.UpdateACL,
	})

	// ── Realms and the capability probe ───────────────────────────────
	//
	// A realm's create, change and removal (registry_access_realms.go) need PVE's
	// Realm.Allocate privilege, which sits in Proxmox's root tier and is carried by no
	// built-in role except Administrator: they fail with Proxmox's own 403 without it.
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/domains",
		Description: "List the cluster's authentication realms.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(nil),
		Handler:     h.ListDomains,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/domains/:realm",
		Description: "Get one realm's configuration, without its secrets. realm, type, comment, " +
			"default and tfa are as in the realm list: tfa is the two-factor type alone (yubico or oath, or " +
			"empty when there is none). tfa_options holds the rest of that setting but its key: a TOTP " +
			"realm's digits and step, a Yubico realm's API id and url; it is left out when the setting has " +
			"none or does not parse. Beside them come the keys Proxmox stores for the realm's type, under " +
			"Proxmox's names: an LDAP or Active Directory realm's servers, port, mode, TLS settings, base and " +
			"bind DN, user and group attributes, filters and classes, sync_attributes, " +
			"sync-defaults-options, case-sensitive and domain; an OpenID Connect realm's issuer-url, " +
			"client-id, autocreate, username-claim, scopes, prompt, acr-values, groups-claim, " +
			"groups-autocreate, groups-overwrite, query-userinfo and audiences. The OpenID client key, the " +
			"Yubico API key and the LDAP bind password are never returned, and neither is the digest of " +
			"the configuration file that holds them. A caller with manage:access also gets save_token, a token for " +
			"the file as it is (send it back to PUT so the write is refused if the file changed), and client_key_set " +
			"and tfa_key_set: whether those two keys are stored.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters: clusterParams(apischema.Properties{
			"realm": {
				Type:        apischema.String,
				Pattern:     accessRealmPattern,
				MaxLength:   apischema.Ptr(32),
				Typetext:    "<realm>",
				Description: "Authentication realm id, as GET .../access/domains reports it.",
			},
		}),
		Handler: h.GetDomain,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/permissions",
		Description: "Report a credential's effective permissions, as path -> privilege -> propagate. Without " +
			"userid it is NEXARA's own cluster credential: Proxmox declares the underlying endpoint " +
			"`user => 'all'`, so it answers even for a token that can do nothing else — which makes it a " +
			"dependable capability probe: the UI can disable what will not work instead of surfacing a 403 " +
			"after a form submit. With userid, a user or a full token id, it is that one's, which Proxmox " +
			"answers only with Sys.Audit on /access, unless the id is Nexara's own token. path narrows " +
			"either to one ACL path.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters: clusterParams(apischema.Properties{
			"userid": {
				Type:     apischema.String,
				Optional: true,
				// Proxmox's userid_or_token_regex (AccessControl.pm), with \s as
				// the ASCII whitespace pve-userid leaves out; a query value, so no
				// path-segment anchor. 129 is a 64-character user id and a token name.
				Pattern:     `^[^\t\n\v\f\r :/]+@[A-Za-z][A-Za-z0-9._-]+(?:![A-Za-z][A-Za-z0-9._-]+)?$`,
				MaxLength:   apischema.Ptr(129),
				Typetext:    "<user@realm[!token]>",
				Description: "The user or full API token id to report on. Omitted, Nexara's own credential.",
			},
			"path": {
				Type:        apischema.String,
				Optional:    true,
				MaxLength:   apischema.Ptr(256),
				Typetext:    "<path>",
				Description: "Only this ACL path (absolute, such as \"/vms/100\"), not the whole tree.",
			},
		}),
		Handler: h.GetPermissions,
	})

	// Second factors (BA2): reads and Unlock TFA, declared in registry_access_tfa.go.
	registerAccessTFAEndpoints(reg, h)
	registerAccessRealmEndpoints(reg, h)
}

// accessCommentParam is the free-text note on a group or token (a user's
// is Proxmox's own 2048, in accessUserFieldParams).
//
// Every one of them is a TRISTATE on the wire: the Proxmox parameter structs
// carry *string, so omitting the key leaves the stored comment alone and sending
// it EMPTY clears it. That is why it has no Default — though not because
// p.OptString would lose the distinction: it reports a default as not supplied
// (see apischema.Property.Default). A default would reach the plain reads
// instead, CreateGroup sending p.String("comment") as the new group's note
// among them, and the docs would advertise a note no omitted key receives.
func accessCommentParam(description string) apischema.Property {
	return optString(1024, "<string>", description)
}

// accessPrivsParam is a role's comma-separated privilege list.
//
// required is the one difference between create and update, and it is pinned to
// what each already did rather than to what reads as a sensible minimum. On
// CREATE the handler dereferences a nil into "", so omitting it creates a role
// with no privileges — a legal, useful thing to do before filling it in. On
// UPDATE proxmox.UpdateAccessRole REFUSES a nil outright, because an empty privs
// value strips every privilege from the role and a client that forgot the field
// must not be able to disarm one by accident. That refusal is the choke point
// and stays in the client; this states the same rule a layer earlier, where it
// can name the parameter.
//
// The vocabulary itself is deliberately not an Enum. Proxmox owns the privilege
// list, it grows with each release, and GET .../access/roles already publishes
// the authoritative set as the Administrator role's own privs.
func accessPrivsParam(optional bool) apischema.Property {
	return apischema.Property{
		Type:      apischema.String,
		Optional:  optional,
		MaxLength: apischema.Ptr(4096),
		Typetext:  "<priv[,priv...]>",
		Description: "Comma-separated privilege list, e.g. \"VM.Audit,VM.PowerMgmt\". The complete set of " +
			"valid privileges is the built-in Administrator role's own list.",
	}
}

// createAccessUserParams is the body of POST .../access/users.
//
// userid is the only required field, matching the handler's one explicit check.
// Its SHAPE — the name@realm form, the realm's character class — belongs to
// proxmox.validateUserID, which owns it for every caller rather than for this
// one; what the declaration adds is the length bound and the closed parameter
// set. Unlike the path parameter of the same name this value is a form FIELD
// rather than a path segment, so it carries no traversal anchor and no
// percent-encoding.
func createAccessUserParams() apischema.Properties {
	return withParams(accessUserFieldParams(), apischema.Properties{
		// Proxmox's own pve-userid, transcribed (the catalogue holds its
		// provenance): a body field, so no path segment, and no tighter than
		// verify_username, or an account Proxmox would make is refused here.
		"userid": {
			Type:        apischema.String,
			Pattern:     apischema.Rule("pve-userid"),
			MinLength:   apischema.Ptr(3),
			MaxLength:   apischema.Ptr(64),
			Typetext:    "<user@realm>",
			Description: "User id for the new account, in name@realm form.",
		},
		"password": {
			Type:     apischema.String,
			Optional: true,
			// Write-only, and never echoed anywhere: CreateUser derives a
			// has_password BOOL for the audit row precisely so the marshalled
			// map never reads this field, because view:audit is granted to
			// every built-in Viewer.
			MaxLength: apischema.Ptr(1024),
			Typetext:  "<string>",
			Description: "Initial password. Omitted, the account has none and cannot log in interactively " +
				"at all — which is what a user that exists only to own an API token wants. Never returned " +
				"and never recorded in the audit trail.",
		},
	})
}

// updateAccessUserParams is the body of PUT .../access/users/:userid.
//
// It is createAccessUserParams without the identity fields and with `append`,
// which switches `groups` from "replace the list" to "add to it".
func updateAccessUserParams() apischema.Properties {
	return withParams(accessUserFieldParams(), apischema.Properties{
		"append": {
			Type:     apischema.Boolean,
			Optional: true,
			Default:  false,
			Typetext: "<boolean>",
			// Proxmox declares append `requires => 'groups'` (User.pm update_user)
			// and answers 400 without it.
			Requires: []string{"groups"},
			Description: "Add the listed groups to the account's membership instead of replacing it. " +
				"Requires groups.",
		},
	})
}

// accessUserFieldParams are the mutable account attributes create and update
// share — proxmox.AccessUserFields, one for one.
//
// Every one of them is a TRISTATE, and keeping that is the whole reason they are
// declared without defaults: the struct's fields are pointers, so an omitted key
// leaves the stored value alone and an EMPTY one clears it. The pointers come
// from p.OptString and friends, which report a default as not supplied (see
// apischema.Property.Default), so a Default would not change what reaches
// Proxmox; it would document a value an omitted field never gets, and be what a
// plain read of the parameter (p.String, p.Bool) returns for one the caller left
// out.
//
// `email` deliberately carries no "email" format for the same reason: the format
// refuses the empty string, which is the only way to clear a stored address.
func accessUserFieldParams() apischema.Properties {
	return apischema.Properties{
		// User.pm's user-comment, user-firstname and user-lastname standard
		// options: 2048 and 1024 characters, where the group and token
		// comments carry Nexara's own 1024 (accessCommentParam).
		"comment": optString(2048, "<string>", "Free-text note. Sent empty, it clears the stored one."),
		"email": optString(255, "<string>",
			"Contact address. Sent empty, it clears the stored one — which is why this is not "+
				"validated as an e-mail address here; Proxmox rejects a malformed one."),
		"firstname": optString(1024, "<string>", "Given name. Sent empty, it clears the stored one."),
		"lastname":  optString(1024, "<string>", "Family name. Sent empty, it clears the stored one."),
		"groups": optString(4096, "<group[,group...]>",
			"Comma-separated group membership. Replaces the stored list unless append is set; sent "+
				"empty, it removes the account from every group."),
		// User.pm's user-keys standard option, transcribed: pattern
		// [0-9a-zA-Z!=]{0,4096}, which PVE::JSONSchema anchors at both ends. The
		// 4096 is MaxLength, since Go's regexp caps a repeat count at 1000.
		"keys": {
			Type:      apischema.String,
			Optional:  true,
			Pattern:   `^[0-9a-zA-Z!=]*$`,
			MaxLength: apischema.Ptr(4096),
			Typetext:  "<string>",
			Description: "Legacy realm two-factor keys: YubiKey ids, or OATH (TOTP) secret keys, joined by " +
				"\"!\" — letters, digits, \"!\" and \"=\" only. Not SSH keys. Sent empty, it clears them.",
		},
		"enable": {
			Type:     apischema.Boolean,
			Optional: true,
			// NO Default. A disabled account whose comment is edited must stay
			// disabled; the p.OptBool read is what guarantees it, since a
			// default is never reported as supplied (apischema.Property.Default),
			// and a Default of true would only document an enable that an
			// omitted key never gets.
			Typetext:    "<boolean>",
			Description: "Whether the account may authenticate. Omitted, it is left as it is.",
		},
		"expire": accessExpireParam("When the account stops authenticating, as a Unix timestamp."),
	}
}

// createAccessTokenParams is the body of POST .../users/:userid/tokens/:tokenid.
//
// comment is a plain string here and a tristate on the update, which mirrors
// proxmox.CreateAccessTokenParams and proxmox.UpdateAccessTokenParams exactly:
// there is nothing to leave alone on a create, so "" and absent mean the same
// thing.
func createAccessTokenParams() apischema.Properties {
	return apischema.Properties{
		"comment": optString(1024, "<string>", "Free-text note on what the token is for."),
		"expire":  accessExpireParam("When the token stops working, as a Unix timestamp."),
		"privsep": {
			Type:     apischema.Boolean,
			Optional: true,
			// NO Default, deliberately. Omitting the key means "do not send it",
			// which lets PROXMOX apply its own default — privilege separation
			// ON. A declared default would not start sending privsep=1 (the
			// handler reads p.OptBool, which reports a default as not supplied
			// — apischema.Property.Default), but it would document as ours a
			// decision Proxmox makes.
			Typetext: "<boolean>",
			Description: "Whether the token is privilege-separated — it then holds only the privileges " +
				"granted to the token itself, never the owning user's. Omitted, Proxmox's own default " +
				"applies, which is separated.",
		},
	}
}

// updateAccessTokenParams is the body of PUT .../users/:userid/tokens/:tokenid.
//
// An empty comment clears the stored one from pve-access-control 9.0.4 (User.pm
// deletes an empty comment); before it, Proxmox ignored one (`if $param->{comment}`).
func updateAccessTokenParams() apischema.Properties {
	return apischema.Properties{
		"comment": accessCommentParam("New note. Sent empty, it clears the stored one from Proxmox VE 9.0.4 " +
			"(pve-access-control 9.0.4); an older Proxmox keeps the stored note."),
		"expire": accessExpireParam("New expiry, as a Unix timestamp."),
		"privsep": {
			Type:        apischema.Boolean,
			Optional:    true,
			Typetext:    "<boolean>",
			Description: "Whether the token is privilege-separated. Omitted, it is left as it is.",
		},
		"regenerate": {
			Type:     apischema.Boolean,
			Optional: true,
			Default:  false,
			Typetext: "<boolean>",
			Description: "Rotate the secret. The previous one stops working immediately and the new one " +
				"is returned once — Proxmox has no read-back endpoint for it.",
		},
	}
}

// updateAccessACLParams is the body of PUT .../access/acl.
//
// `path` and `roles` are required because the client refuses an empty value for
// either, and "at least one of users, groups or tokens" is a cross-field rule
// apischema cannot state — Requires names a companion a parameter always needs,
// not one of a set. proxmox.UpdateAccessACL owns both rules and keeps them: it
// is the choke point every caller goes through, and validateACLPath additionally
// owns the ACL path's own shape (absolute, slash-separated, no relative segment).
func updateAccessACLParams() apischema.Properties {
	return apischema.Properties{
		"path": {
			Type:      apischema.String,
			MinLength: apischema.Ptr(1),
			MaxLength: apischema.Ptr(256),
			Typetext:  "<path>",
			Description: "ACL path the roles apply to — absolute and slash-separated, such as \"/\", " +
				"\"/vms/100\" or \"/storage/store01\".",
		},
		"roles": {
			Type:        apischema.String,
			MaxLength:   apischema.Ptr(4096),
			Typetext:    "<role[,role...]>",
			Description: "Comma-separated roles to grant or revoke. At least one is required.",
		},
		"users":  optString(4096, "<user[,user...]>", "Comma-separated user ids to act on."),
		"groups": optString(4096, "<group[,group...]>", "Comma-separated group ids to act on."),
		"tokens": optString(4096, "<token[,token...]>", "Comma-separated full token ids to act on."),
		"propagate": {
			Type:     apischema.Boolean,
			Optional: true,
			// NO Default: an omitted key means "do not send it", leaving
			// Proxmox's own default in place. The handler's *bool comes from
			// p.OptBool, which a default cannot fool (apischema.Property.Default),
			// so a declared one would only document a second copy of Proxmox's.
			Typetext:    "<boolean>",
			Description: "Whether the grant applies to paths below this one. Omitted, Proxmox's default applies.",
		},
		"delete": {
			Type:        apischema.Boolean,
			Optional:    true,
			Default:     false,
			Typetext:    "<boolean>",
			Description: "Revoke instead of grant. Proxmox uses one endpoint for both directions.",
		},
	}
}
