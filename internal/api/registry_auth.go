package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The shared declaration vocabulary this file uses — optString — lives in
// registry_vms.go, where the first migrated domain defined it.

// authScope is the prefix every route in this domain hangs off.
const authScope = pathPrefix + "auth"

// consoleTokenReason is the Deferred justification for POST
// /api/v1/auth/console-token, the one route in this domain whose permission
// cannot be written down in advance.
//
// It picks its RESOURCE by switching on the request body's `type` —
// node_shell asks about a node, vm_serial and vm_vnc about a vm, ct_attach and
// ct_vnc about a container — and it resolves the CLUSTER from the body too,
// because there is no cluster in the path. Middleware runs before the body is
// read, so neither half is knowable to it.
//
// The action is the dedicated "console" family rather than "view", and that is
// not a detail: the built-in Viewer role holds every view:* permission, and
// gating this on view:* once handed read-only accounts the hypervisor's shell,
// at its login prompt, and every guest console — a root shell with no login in
// a container set to cmode=shell (fixed in 17a7cc0, pinned by
// console_token_authz_test.go).
const consoleTokenReason = "the resource is chosen by the request BODY — node_shell gates on console:node, " +
	"vm_serial and vm_vnc on console:vm, ct_attach and ct_vnc on console:container — and the cluster " +
	"comes from the body as well, since the path names none; middleware runs before either is readable"

// ownersRemedy is why the three routes that cut a session off — sign out everywhere,
// end one session, change the password — admit a session that has ended
// (Endpoint.AdmitsEndedSession).
const ownersRemedy = "the owner's remedy when someone else holds a live session of the account: that holder can end " +
	"each session the owner opens, and the owner's access token, which outlives it, is not to be refused here for that"

// The seven SelfService reasons and the five Public ones below are carried
// across VERBATIM from selfServiceRoutes and publicRoutes in
// rbac_route_guard_test.go, which are the reviewed lists these declarations
// fold into — registrySelfServiceRouteKeys and registryPublicRouteKeys are what
// make them fold, and TestAuthExemptionReasonsMatchTheReviewedLists pins that
// they stay identical rather than drifting into two justifications for one
// exemption.

// registerAuthEndpoints declares 13 of AuthHandler's 15 routes.
//
// The split is the domain's own shape:
//
//	5  Public       login, refresh, the two login-page status probes and the
//	                OIDC code exchange: every one runs before a session exists.
//	7  SelfService  the caller's own profile, password, sessions and hub token.
//	                Each takes its subject from c.Locals("user_id"); none reads
//	                a subject from the path, the query or the body.
//	1  Deferred     console-token — see consoleTokenReason.
//
// The TWO that stay in router.go are register and logout, and they are blocked
// by a gap in the Permissions vocabulary rather than by a parameter type. Both
// are mounted with authOptional: the session is parsed IF one is presented and
// the request proceeds either way. That is neither Public (which installs no
// authentication at all, so c.Locals("user_id") would be empty and Register,
// which asks whether that caller holds manage:user (callerMayCreateAccounts),
// would refuse every admin-created account after the first) nor authenticated (which
// would 401 the logout that a valid refresh cookie must still be able to
// perform once the access token has expired). See
// TestAuthOptionalRoutesAreStillLegacy, which pins that this is a decision, and
// the report accompanying this change, which asks for the vocabulary.
//
// What stays in the handlers is everything the declaration cannot see: the
// first-user advisory lock, the constant-time login failure paths, the
// role-rotation guard on refresh, the session ownership check, and the
// "auth_source must be local" refusals on profile and password edits.
//
// logoutAllLimiter and sessionRevokeLimiter are passed IN, like the limiters of the
// other registrars: they are the per-user caps of POST /auth/logout-all and
// DELETE /auth/sessions/:id (Server.logoutAllLimiter, Server.sessionRevokeLimiter),
// which a nil — a test that is not about them — leaves off. They are two instances
// on purpose: ending one session and ending every session are different budgets.
func registerAuthEndpoints(reg *Registry, h *handlers.AuthHandler, logoutAllLimiter, sessionRevokeLimiter fiber.Handler) {
	// ── Anonymous ─────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/login",
		Description: "Authenticate with an e-mail and password and receive an access token plus a " +
			"refresh cookie. When the account has a second factor the response is a TOTP challenge " +
			"instead. Every rejection is deliberately indistinguishable: wrong password, unknown " +
			"address, disabled account and SSO-only account all answer the same way, after the same work. " +
			"The one other 401 is for a CORRECT credential whose sessions were ended while the sign-in ran " +
			"(a password change, a sign-out of all devices, a deactivation): it says to sign in again and " +
			"issues nothing: no token, no cookie and no `login` audit entry (the refusal is recorded as " +
			"`login_refused_superseded`). A database that could not complete the sign-in is a 503 or a " +
			"500 and says nothing about the credential. Ten failed sign-ins with one e-mail address within " +
			"15 minutes lock it for 15 minutes: every attempt meanwhile, the right password included, is " +
			"answered 429 with a Retry-After header (in seconds), whether or not the address names an account. " +
			"For a directory sign-in: 503 when the directory could not be reached, or did not answer the " +
			"search or the bind (any bind answer but invalidCredentials, constraintViolation or " +
			"unwillingToPerform), with nothing counted toward the lockout; 401 with nothing counted when the " +
			"directory refused the entry itself (constraintViolation, unwillingToPerform), audited as " +
			"login_failed with reason directory_refused; 403 \"This sign-in does not match the directory " +
			"entry your account is linked to. Contact an administrator.\" when the password was right but " +
			"the entry's address names an account bound to another directory entry, audited as login_failed " +
			"with reason identity_mismatch.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "issues the session"},
		Parameters: apischema.Properties{
			"email": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(320),
				Typetext:  "<email>",
				// Deliberately NOT validated as an e-mail address. This is a
				// LOOKUP key, matched against whatever is stored — including
				// accounts provisioned from a directory — and a format rule
				// here would lock out an account whose address Nexara itself
				// accepted at creation.
				Description: "The account's e-mail address, as stored.",
			},
			"password": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(1024),
				Typetext:  "<string>",
				Description: "The account's password. Write-only: never returned, and never recorded in " +
					"an audit row.",
			},
		},
		Handler: h.Login,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/refresh",
		Description: "Exchange a refresh token for a new access token and rotate the refresh token. The " +
			"HttpOnly cookie is the delivery path browsers use; the body field is retained for API " +
			"clients. A role change since the session was created forces a fresh login. A refresh " +
			"token is single-use: of two refreshes presenting the same token one wins, and the other " +
			"answers 409 with the error code refresh_superseded and leaves the cookie alone — retry " +
			"once with the newest cookie, the one the winning refresh set, which a browser's cookie jar " +
			"already holds or is about to (a refresh token is only ever delivered in Set-Cookie, never " +
			"in a response body). A token that is unknown, older than that, revoked or expired answers " +
			"401 and the cookie is cleared, and so does a cookie token longer than 1024 characters, " +
			"which is refused without being looked up (the body field is limited to the same length, " +
			"and a longer one is a 400); a refresh the database could not complete answers 503 and " +
			"changes nothing — except at its last step, the commit, whose outcome is then unconfirmed: " +
			"the session may have been rotated although the client never received the new cookie. Allow " +
			"up to 30 seconds in all: the database work that decides the answer gets 15 seconds, and each " +
			"step that follows a refusal (the rollback of the refresh's transaction, the race check, the " +
			"revoke of a refused account's session, the audit entry of a changed role) at up to 5 seconds " +
			"each.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "exchanges the refresh cookie for a new access token"},
		Parameters: apischema.Properties{
			"refresh_token": optString(handlers.MaxRefreshTokenLength, "<token>",
				"Refresh token, for a client that does not carry cookies. Omitted, the HttpOnly cookie is used."),
		},
		Handler: h.Refresh,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   authScope + "/setup-status",
		Description: "Report whether this install has any user yet, so the login page can offer first-run " +
			"setup. Returns a single boolean.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "login page asks whether an admin exists yet"},
		Parameters:  apischema.Properties{},
		Handler:     h.SetupStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   authScope + "/sso-status",
		Description: "Report whether SSO is configured, and under what name, so the login page can render " +
			"the provider button. Returns only a boolean and the display name — never the issuer or the client id.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "login page asks whether SSO is configured; returns only a bool and the provider display name"},
		Parameters:  apischema.Properties{},
		Handler:     h.SSOStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/oidc/token-exchange",
		Description: "Trade the one-time code the OIDC callback redirected with for an access token and " +
			"a refresh cookie. The code is consumed atomically, so a replay finds nothing. The session is " +
			"created against the state of the account the callback read: a revoke-all of the account's " +
			"sessions since then refuses the sign-in with a 401 that says to sign in again. The request " +
			"must carry the cookie the callback set with the code (a nexara_oidc_exchange_… cookie): a code " +
			"no such cookie holds — one from another browser's sign-in — is refused with a 401, unspent.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "exchanges the OIDC one-time code for tokens"},
		Parameters: apischema.Properties{
			"code": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(256),
				Typetext:  "<code>",
				Description: "The single-use exchange code from the /oidc-callback redirect. Not the " +
					"provider's authorization code.",
			},
		},
		Handler: h.OIDCTokenExchange,
	})

	// ── The caller's own account ──────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/logout-all",
		Description: "Revoke every session on the caller's own account — the \"sign out everywhere\" " +
			"action — and clear the refresh cookie the request carries when it is the caller's to clear: " +
			"when it names one of the caller's own sessions (the current token, or the one a refresh has " +
			"just replaced) or no live session at all. A cookie that names another user's live session is " +
			"left in the browser, and so is one whose session could not be looked up; the caller's sessions " +
			"are revoked all the same. A request with more than one refresh cookie has it cleared without " +
			"being looked at. The lookup has a deadline of its own, up to 5 seconds, and runs before the " +
			"revoke begins, so a slow lookup never costs the revoke any of its time. If the database does " +
			"not answer within 15 seconds of the revoke beginning — which is after the lookup, up to 5 " +
			"seconds into the request — it answers 503, the sessions may still be active, and the cookie " +
			"is left alone so the call can be repeated. Allow up to 30 seconds in all: the lookup, then " +
			"the revoke, then the audit entry and the cleanup, which have up to 5 seconds each. Each session " +
			"may make at most 5 calls a minute, from every address together: the next is answered 429 " +
			"with a Retry-After header (in seconds), revokes nothing and leaves the refresh cookie in place.",
		Group:       "Authentication",
		Permissions: Permissions{SelfService: "revokes the caller's own sessions"},
		Parameters:  apischema.Properties{},
		Handler:     h.LogoutAll,

		InteractiveOnly:    "ends every session of the account: a leaked key must not be able to loop it and refuse every sign-in the owner attempts",
		AdmitsEndedSession: ownersRemedy,
		RateLimiter:        logoutAllLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   authScope + "/sessions",
		Description: "List the caller's own active sessions with the device, address and last use of " +
			"each, and a flag on the one this request came from. The refresh-token hash is never returned. " +
			"Answers items and total, each with device, user agent, address and times. is_current marks the " +
			"one whose refresh cookie the request carries, so a caller with no cookie sees none marked.",
		Group:       "Authentication",
		Permissions: Permissions{SelfService: "lists the caller's own sessions; the query is keyed by the authenticated user id"},
		Parameters:  apischema.Properties{},
		Handler:     h.ListSessions,

		InteractiveOnly: "lists every sign-in of the account with its device and address, and the ids that end them: a leaked key must not be able to watch where the owner signs in",
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   authScope + "/sessions/:id",
		Description: "Revoke one of the caller's own sessions. Somebody else's id answers 404 rather than " +
			"403, so the endpoint cannot be used to probe which session ids exist; revoking the current " +
			"session also clears the refresh cookie. Each session may make at most 30 calls a minute, from " +
			"every address together: the next is answered 429 with a Retry-After header (in seconds), " +
			"revokes nothing and leaves the refresh cookie in place.",
		Group:       "Authentication",
		Permissions: Permissions{SelfService: "revokes one of the caller's own sessions; ownership is checked in the handler"},
		Parameters: apischema.Properties{
			"id": {
				Type:        apischema.String,
				Format:      "uuid",
				Source:      apischema.SourcePath,
				Typetext:    "<uuid>",
				Description: "Session identifier, as GET /api/v1/auth/sessions returns it.",
			},
		},
		Handler: h.RevokeSessionByID,

		InteractiveOnly:    "ends one session of the account, given its id: with logout-all refused, a leaked key could list the sessions and end each of them",
		AdmitsEndedSession: ownersRemedy,
		RateLimiter:        sessionRevokeLimiter,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/ws-token",
		Description: "Mint a 60-second token whose only valid use is upgrading the /ws hub. It exists so " +
			"the long-lived access token never travels in a WebSocket URL; per-cluster authorization is " +
			"applied at subscribe time, not here. Only an interactive session may mint one, and a session " +
			"that has ended gets 401, as on every other route. An account holding no permission at all " +
			"(a portal customer) gets 403: the portal does not use the event stream.",
		Group:       "Authentication",
		Permissions: Permissions{SelfService: "mints a hub token for the caller; per-cluster authorization is enforced at subscribe time in internal/ws"},
		Parameters:  apischema.Properties{},
		Handler:     h.WSToken,

		InteractiveOnly: "opens the live event stream of everything the account may see: a leaked key must not be able to hold a socket that follows the estate",
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        authScope + "/me",
		Description: "Return the caller's own profile: identity, role, auth source and whether a second factor is enrolled.",
		Group:       "Authentication",
		Permissions: Permissions{SelfService: "returns the caller's own profile"},
		Parameters:  apischema.Properties{},
		Handler:     h.GetMe,

		InteractiveOnly: "describes the account itself — its identity, auth source and second factor: what the owner is, which a leaked key must not be able to read",
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   authScope + "/profile",
		Description: "Change the caller's own display name. Refused for an account provisioned from LDAP " +
			"or OIDC, whose profile is owned by the identity provider.",
		Group:       "Authentication",
		Permissions: Permissions{SelfService: "updates the caller's own profile"},
		Parameters: apischema.Properties{
			"display_name": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(200),
				Typetext:  "<string>",
				Description: "New display name. Leading and trailing whitespace is trimmed, and a name " +
					"that is only whitespace is refused.",
			},
		},
		Handler: h.UpdateProfile,

		InteractiveOnly: "changes the name the account shows to every other user: a leaked key must not be able to change who the owner appears to be",
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/change-password",
		Description: "Change the caller's own password, proving the current one first, and revoke every " +
			"session on the account, the caller's included, so each device signs in again. Refused for an " +
			"account provisioned from LDAP or OIDC, refused with 401 for an account that has been " +
			"deactivated, and refused with 403 for a request authenticated with " +
			"an API key: changing a password takes an interactive login session. A wrong current " +
			"password is answered 403 as well, not 401, because a 401 makes a client refresh its session " +
			"and send the request again, which would count every wrong attempt twice. The current " +
			"password can be tried only so often, here and at POST /auth/totp/setup, which asks for it " +
			"too: five wrong ones within 60 minutes, on either route, lock the session out of both for 30 " +
			"minutes, the fifth wrong one is itself the 429 that says so, and while it is locked every " +
			"request, the right password included, answers 429 with a Retry-After header (in seconds) and " +
			"changes nothing. The lock is those two routes' own: signing in and everything else carry on, " +
			"and signing out of every device or ending a session does not lift it. A change that goes " +
			"through clears the count, because the password the guesses " +
			"were aimed at is gone; a correct current password whose change does not go through (the new " +
			"password is refused as too weak, the database is unavailable) gives back only the one " +
			"attempt it took, so the wrong guesses counted before it stay counted. Every wrong current " +
			"password is also logged by the server. Each attempt is counted before its " +
			"password is checked, so when the count cannot be kept (Redis cannot be reached) the request " +
			"answers 503, the password is not checked and was NOT changed, and retrying is safe. The " +
			"route is also capped at 15 requests a minute per client address, in the budget login uses. " +
			"The change and the revoke are one transaction: both " +
			"happen or neither does, and the change is conditional on the password that was proved still " +
			"being the one in effect, so a request that races another change of the account, or whose " +
			"account is removed meanwhile, changes nothing and answers 409. A 503 or 500 whose message " +
			"says the password was NOT changed means just that, and retrying is safe. When the answer to " +
			"the commit is lost the server reads the account back to find out whether it landed, waiting up " +
			"to 5 seconds for a transaction the server is still finishing; only when that read fails, or a " +
			"transaction the server is still holding outlasts the wait (a COMMIT that never reached the " +
			"server, on a connection that went half-open and that the server has not yet noticed is dead), " +
			"does the response say the change could not be confirmed, which means the new password may be " +
			"in effect with every session signed out: sign in with the new password, and if it is refused " +
			"the old one still stands. The database gets 15 seconds for the read of " +
			"the account and the count of the attempt, and the same 15 seconds for the transaction, and " +
			"the audit entry (which also clears the count after a change), the cleanup, the read that " +
			"settles a lost commit and the give-back of an attempt by a request that changed nothing " +
			"have up to 5 seconds each, and no request needs more than three of them: allow up to 45 " +
			"seconds in all.",
		Group:       "Authentication",
		Permissions: Permissions{SelfService: "changes the caller's own password"},
		Parameters: apischema.Properties{
			// Both are write-only, and neither reaches an audit row: a change
			// is recorded with a nil details payload, and the row a lockout
			// writes carries the client address, the count and the length of
			// the lock but never a password. That matters because view:audit
			// is a default Viewer grant.
			"old_password": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(1024),
				Typetext:    "<string>",
				Description: "The current password. Never returned, and never recorded in an audit row.",
			},
			"new_password": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(1024),
				Typetext:  "<string>",
				Description: "The replacement password. Its strength rules belong to " +
					"auth.ValidatePasswordStrength, which owns them for every caller and answers with a " +
					"message naming the rule that failed.",
			},
		},
		Handler: h.ChangePassword,

		InteractiveOnly:    "proves the current password and ends every session of the account: a leaked key must not be able to guess the password or set its own",
		AdmitsEndedSession: ownersRemedy,
	})

	// ── Console ───────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/console-token",
		Description: "Mint a 60-second token locked to one console (/ws/console or /ws/vnc): a single cluster, node, guest and " +
			"console type. Requires console:node, console:vm or console:container on THAT cluster " +
			"depending on the type requested — deliberately not view:*, which every built-in Viewer holds. " +
			"Only an interactive session may mint one, and the console stays open only while that session " +
			"does: a session that has ended gets 401, and an open console is closed with code 3000 once it ends.",
		Group:       "Authentication",
		Permissions: Permissions{Deferred: consoleTokenReason},
		NodesCheckedByHandler: map[string]string{
			"node": "checked against console_cluster_id after the console permission check, before the token is minted",
		},
		Parameters: consoleTokenParams(),
		Handler:    h.ConsoleToken,

		InteractiveOnly: "opens an interactive shell or screen on a node or guest: a leaked key must not be able to type into the estate's consoles",
	})
}

// consoleTokenParams is the body of POST /api/v1/auth/console-token.
//
// The cluster is named console_cluster_id with "cluster_id" as an ALIAS, and
// that is not cosmetic. checkPathParams refuses a parameter NAMED cluster_id
// that resolves to anything but the path, because clusterIDFromParam reads that
// name to decide which cluster a permission gate authorizes — so a body
// parameter of that name is a name the gate also reads. No gate runs on this
// route at all (it is Deferred, and the handler resolves the cluster itself),
// but the refusal is deliberately about the NAME rather than about whether
// today's shape happens to make it safe. The alias is what keeps every existing
// caller working: the console code sends {"cluster_id": …}, and Alias exists for
// exactly this — a second spelling of one parameter, read from the same source.
// registry_pbs.go's attached_cluster_id carries the same pairing.
func consoleTokenParams() apischema.Properties {
	return apischema.Properties{
		"console_cluster_id": {
			Type:     apischema.String,
			Format:   "uuid",
			Alias:    "cluster_id",
			Typetext: "<uuid>",
			Description: "Cluster the console is opened on. Also accepted as \"cluster_id\", which is " +
				"what the console code sends. The permission is checked against THIS cluster.",
		},
		// The canonical node-name option rather than a bare bounded string.
		// The handler only checked non-empty and <= 128 characters; a PVE node
		// name is a DNS label, and this is the definition the codebase's three
		// hand-rolled copies are meant to converge on.
		"node": apischema.StdOption("node-name"),
		"type": {
			Type:     apischema.String,
			Enum:     []string{"node_shell", "vm_serial", "vm_vnc", "ct_attach", "ct_vnc"},
			Typetext: "<node_shell|vm_serial|vm_vnc|ct_attach|ct_vnc>",
			Description: "Which console to open. It selects the permission as well as the transport: " +
				"node_shell requires console:node, vm_serial and vm_vnc console:vm, ct_attach and " +
				"ct_vnc console:container.",
		},
		"vmid": {
			Type:     apischema.Integer,
			Optional: true,
			// Minimum 0 rather than 1, because 0 is how a node_shell request
			// spells "no guest" — and the handler REFUSES a non-zero vmid for
			// node_shell and a non-positive one for a guest console. Those two
			// rules are cross-field with `type` and stay there.
			Minimum:     apischema.Ptr(0.0),
			Maximum:     apischema.Ptr(999999999.0),
			Typetext:    "<integer>",
			Description: "Proxmox VMID of the guest. Required for a guest console, and refused for node_shell.",
		},
		"silent": {
			Type:     apischema.Boolean,
			Optional: true,
			Default:  false,
			Typetext: "<boolean>",
			Description: "Audit this mint at most once per user and guest every 10 minutes, for a " +
				"background VNC preview that would otherwise flood the activity feed. Honoured for vm_vnc " +
				"and ct_vnc only — a terminal mint is always user-initiated and always audited — and it " +
				"grants no authority: the permission check is unchanged and the mint is still logged at INFO.",
		},
	}
}

// passwordSetupTokenParam is the token of an emailed set-password link, sent in the
// body of a POST and never in a URL.
var passwordSetupTokenParam = apischema.Property{
	Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(256), Typetext: "<token>",
	Description: "The token from the set-password link. Write-only: never returned, logged or recorded in an audit row.",
}

// passwordResetTokenParam is the token of an emailed password-reset link, sent in the body
// of a POST and never in a URL.
var passwordResetTokenParam = apischema.Property{
	Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(256), Typetext: "<token>",
	Description: "The token from the password-reset link. Write-only: never returned, logged or recorded in an audit row.",
}

// registerPasswordSetupEndpoints declares the public routes behind the links a portal
// customer is emailed: the set-password link of an invite and the password-reset link.
// All share the sign-in limiter (authLimitedPaths).
func registerPasswordSetupEndpoints(reg *Registry, h *handlers.PasswordSetupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/password-setup/check",
		Description: "Read the address a set-password link is for, without spending the link, so the page can " +
			"show it. A POST, so a mail scanner that fetches the link spends nothing. 410 link_expired for a " +
			"link that is unknown, already used or expired alike.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "the person has no password yet; the single-use link's token in the body is the credential"},
		Parameters:  apischema.Properties{"token": passwordSetupTokenParam},
		Handler:     h.Check,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/password-setup",
		Description: "Set the first password of an invited account with the link's token: one conditional " +
			"statement spends the link and the password is set in the same transaction. Answers 204 and issues " +
			"no session; the person then signs in. 410 link_expired for a link that is unknown, already used or " +
			"expired alike; 422 weak_password, with the policy's message, leaves the link unspent.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "the person has no password yet; the single-use link's token in the body is the credential"},
		Parameters: apischema.Properties{
			"token": passwordSetupTokenParam,
			"password": {
				Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(1024), Typetext: "<string>",
				Description: "The new password. Write-only: never returned, logged or recorded in an audit row.",
			},
		},
		Handler: h.Setup,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/password-reset/check",
		Description: "Read the address a password-reset link is for, without spending the link, so the page can " +
			"show it. 410 link_expired for a link that is unknown, already used, expired or replaced by a newer " +
			"one alike; for one whose account's credentials changed since it was sent (a password change or reset, " +
			"a sign-out of all devices, a deactivation, an administrator's reset of its second factor); and for one " +
			"whose account " +
			"is no longer a portal customer account (it holds a role, is deactivated, or is no longer an owner or a " +
			"person on a machine that is not detached).",
		Group:       "Authentication",
		Permissions: Permissions{Public: "the person cannot sign in; the single-use link's token in the body is the credential"},
		Parameters:  apischema.Properties{"token": passwordResetTokenParam},
		Handler:     h.CheckReset,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/password-reset",
		Description: "Set a new password on a portal customer account with a password-reset link's token: one " +
			"transaction spends the link, sets the password and ends every session of the account. Answers 204 " +
			"and issues no session; the person then signs in. Until the link is used the old password keeps " +
			"working. 410 link_expired as for the check, and the link is left unspent when its account is no " +
			"longer a customer account; 422 weak_password, with the policy's message, leaves the link unspent.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "the person cannot sign in; the single-use link's token in the body is the credential"},
		Parameters: apischema.Properties{
			"token": passwordResetTokenParam,
			"password": {
				Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(1024), Typetext: "<string>",
				Description: "The new password. Write-only: never returned, logged or recorded in an audit row.",
			},
		},
		Handler: h.Reset,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   authScope + "/password-reset/request",
		Description: "Ask for a password-reset link (the sign-in page's Forgot your password?). Answers 202 and the " +
			"same message for every address, before anything is looked up, so it never says whether the address " +
			"has an account. Only a portal customer account the address names is emailed a link (as for " +
			"POST /auth/password-reset), and only while the portal is on and its mail is set up. An account takes " +
			"5 such requests an hour and 10 a day; later ones are not acted on. A request for an account is audited " +
			"under it as password_reset_requested, with the client's address and outcome issued or not_eligible; one for an " +
			"address with no account writes nothing.",
		Group:       "Authentication",
		Permissions: Permissions{Public: "the person cannot sign in; the answer is the same for every address and says nothing"},
		Parameters: apischema.Properties{
			"email": {
				Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(320), Typetext: "<email>",
				Description: "The address of the account, as signing in takes it. Never recorded.",
			},
		},
		Handler: h.RequestReset,
	})
}
