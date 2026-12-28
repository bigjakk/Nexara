# API Reference

Nexara exposes a REST API at `/api/v1`. Every endpoint takes a JWT access token or an `nxra_` API key as a bearer token, except `/healthz`, `/version`, `/changelog` and `/auth/login`, `refresh`, `register`, `logout`, `setup-status`, `sso-status`, `oidc/*` and `totp/verify-login`.

> **The live source of truth is the in-app catalog at `/settings/api-docs`**
> (**API keys** in the user menu, then **API reference**), which renders
> `GET /api/v1/api-docs`. Its route list is read from the running router, `/api/v1`
> routes only, so `/healthz` and `/ws*` are not in it. Each entry's description,
> permission and parameters are that route's registry declaration; the 16 `/api/v1`
> routes outside the registry list no parameters. This file covers what a declaration
> cannot say, the auth handshake, error envelope, limits and WebSocket protocol, plus
> the endpoint catalog, generated from the same declarations, for offline reference.

## Base URL

```
http://localhost/api/v1
```

In production behind a reverse proxy with TLS:
```
https://nexara.example.com/api/v1
```

Every answer under `/api/v1`, a refusal included, carries `Cache-Control: no-store`,
so no browser or proxy cache keeps a token or a read.

## Authentication

### JWT Flow

1. **Register**:
   ```
   POST /api/v1/auth/register
   Body: { "email": "admin@example.com", "password": "...", "display_name": "Admin" }
   ```
   The first registration is anonymous. It creates the first user, an administrator,
   and signs them in: the response is a sign-in's (`user`, `access_token`,
   `expires_at`, `permissions` and `global_permissions` (those of `permissions` held on the whole install, which is what an object that belongs to no one cluster — a backup server, a firewall template — is offered by), with the session's refresh token in the cookie, as
   under Login), and the `register` audit entry names the new account as the actor.

   Every later registration needs a caller holding `manage:user` globally (the Admin RBAC
   role has it), the permission the `/users` routes declare; anyone else gets `403`.
   An API key of such a user may register accounts too. It creates a plain user and **signs nobody in**. The response is `201` with the new account's record
   and nothing else:
   ```
   Response: { "id": "...", "email": "...", "display_name": "...", "role": "user" }
   ```
   No session is created for the new account, no access token is returned and no
   cookie is set, so the administrator's own session is untouched; the new account
   signs in for itself with the password it was given. The `register` audit entry
   names the administrator as the actor and the new account as what was acted on.
   The account's RBAC role (Admin for the first, Viewer after) is assigned in the same
   transaction: if it cannot be, the answer is `500` and no account exists. An
   earlier release answered an administrator's request with a session for the new
   account instead — its access token in the body, its refresh cookie on the
   administrator's browser — so a client that read `access_token` from that response
   must now sign in as the new account.

2. **Login**:
   ```
   POST /api/v1/auth/login
   Body: { "email": "admin@example.com", "password": "..." }
   Response: { "access_token": "...", "user": {...}, "expires_at": 1767225600, "permissions": ["view:cluster", ...], "global_permissions": [...] }
   ```
   The address is matched ignoring case: the account spelled exactly so, else the one
   account whose address differs only by case (case is ignored only when both are plain
   ASCII; any other address matches exactly) (two accounts that differ only by case
   each answer to their own spelling). Typing it in another case spends the same
   sign-in budget. A registration whose address differs from an existing account's only
   by case is refused `409`, like a duplicate.

   The refresh token is **never** returned in the body — it is set as an
   HttpOnly, SameSite=Strict cookie, and the `refresh_token` response field is
   always an empty string (retained only so the response shape stays stable).
   The same applies to the first registration.

   The cookie takes the place of the one the browser held, and a sign-in — by
   password, through the directory, with the second factor or the SSO exchange —
   ends the session that one belonged to: an earlier sign-in of the same account,
   or another account signed in from another tab of the browser. Its access tokens
   stop being accepted where a live session is needed, its consoles close, and the
   audit log records `session_replaced` under its owner. It is ended once the
   sign-in has gone through, so a sign-in whose answer is lost on the way still
   ends it. No session is ended when
   the request carries more than one refresh cookie, when the cookie's token was
   replaced a moment before by a refresh in another tab, or when the session
   cannot be looked up or ended; none of these costs the sign-in.

   A session is created only if the account's sessions have not been ended since
   the credential was checked. If a password change, *Sign out all devices*
   (`POST /auth/logout-all`) or an administrator deactivating the account lands
   after the credential was checked and before the session exists, the sign-in is
   refused: `401`, a message telling the user to sign in again, and no access
   token, no cookie and no `login` audit entry — the refusal is audited as
   `login_refused_superseded` instead. For a local account the credential is
   checked when the password is compared; for a directory account the account is
   read once the directory has answered, so a change that lands between the
   directory's answer and that read is not refused (the sign-in counts as having
   begun after it), while one that lands after is. That `401` is not the answer for
   a wrong password, and the next sign-in with the right one works. A database that
   cannot be reached, is shutting down or too busy while the session is created is
   a `503`, and a failure of any other kind a `500`: both say that nothing was
   issued and the caller is not signed in, and neither says anything about the
   credential. The session's Redis mirror is best effort: it never fails a
   sign-in, and a Redis that does not answer delays one by a second at most.

3. **Use the token** on all subsequent requests:
   ```
   Authorization: Bearer <access_token>
   ```

4. **Refresh** when the access token expires:
   ```
   POST /api/v1/auth/refresh
   Body: {}                            # the refresh cookie is read
   Body: { "refresh_token": "..." }    # or pass the token explicitly
   Response: { "access_token": "...", "user": {...}, "expires_at": 1767225600, "permissions": [...], "global_permissions": [...] }
   ```
   A missing, unknown, revoked or expired refresh token returns `401` and clears
   the cookie, and so does a cookie token longer than 1024 characters, which is
   refused without being looked up. The `refresh_token` body field is limited to
   the same length; a longer one is a `400`.

   Each refresh rotates the token, so a refresh token can be exchanged once. When
   a refresh and a logout (or any other revoke) of the same session race, the one
   that gets to the session first decides it: a refresh that loses issues no
   access token and no new refresh token and returns `401`, and one that wins
   succeeds and is then ended by the logout, whose revoke lands on top. Of two
   refreshes that present the same token one succeeds; the other, if it arrives
   within seconds of the first, returns `409` with the error code
   `refresh_superseded` and leaves the cookie alone, because the browser may
   already hold the winner's newer one. Retry once with the newest cookie: the
   web app retries once on this answer, and the browser sends whatever refresh
   cookie its jar holds by then, which is the winning refresh's; a client that
   manages cookies itself takes it from that response's `Set-Cookie` header. (A
   refresh token is only ever delivered in `Set-Cookie`; the response body's
   `refresh_token` is always empty.) A replaced token that arrives later than that
   returns `401`. If the database cannot be reached, is shutting down or too busy,
   or does not answer within 15 seconds, the refresh returns `503` and changes
   nothing: the cookie and the session are left as they were. The one exception is
   the commit that ends the refresh: when it fails without the database's answer,
   whether it landed is unknown, and the session may have been rotated although the
   client never received the new cookie. The old cookie then gets the `409` above
   for a few seconds and a `401` after, and the user signs in again. A database
   failure of any other kind is a `500`, with the cookie and the session left alone
   in the same way; it is a defect and not worth retrying. That includes the read
   of the user's permissions, which a refresh makes before it changes anything: it
   never signs a user in with an empty permission list because that read failed.

5. **Logout**:
   ```
   POST /api/v1/auth/logout
   ```
   The response is `200` whether or not a session was found, and the cookie is
   cleared either way (the exceptions follow). A logout that carries the token a
   refresh has just replaced — it was sent while that refresh was still in flight
   — still ends the session, for a short grace period after the refresh (the
   `PreviousTokenRevocationWindow` constant in `internal/auth/session.go`). That
   grace applies to logout only; a replaced token can never be exchanged for a
   new one. A token longer than 1024 characters is treated as no token.

   The refresh token is the credential, so a logout needs no access token, and
   one that has expired is no obstacle. When the request does carry an access
   token or API key that this server vouches for or signed — valid, expired or
   not yet valid — the session must be that user's. A session that belongs to
   someone else is refused with `403`: nothing is revoked, and **the cookie is
   left alone**. A browser's cookie jar is shared by all of its tabs, so the
   cookie may be another user's, and it is theirs to keep. A forged, garbled or
   unsigned token, an API key that does not authenticate, and the short-lived
   console and WebSocket tokens name no one, and the logout is held to the refresh
   token alone. Every other answer deletes the cookie, the `503` and `500` below
   included, with two exceptions: the `403`, and a request whose body
   `refresh_token` is not its cookie, which leaves the cookie alone because it is
   not what that request acted on. Neither applies when the request carries more
   than one refresh cookie (a page on a sibling subdomain can plant a second one):
   the jar is then ambiguous, and the cookie is deleted as it was before these
   exceptions.

   `POST /auth/logout-all` revokes every session of the caller, and deletes the
   refresh cookie in the request only when it is the caller's to delete: when it
   names one of the caller's own sessions (the current token, or the one a
   refresh has just replaced) or no live session at all — no cookie, or an
   unknown, revoked or expired token. A cookie that names another user's live
   session is left alone, and so is one whose session could not be looked up; the
   caller's sessions are revoked all the same. With more than one refresh cookie
   in the request the cookie is deleted without being looked at. The lookup has a
   deadline of its own, up to 5 seconds, and runs before the revoke begins, so a
   slow lookup never takes any of the revoke's time. Each session may make at most 5
   calls a minute to it, from every address together: the next is answered `429`
   with a `Retry-After` header, revokes nothing and leaves the refresh cookie in
   place. `DELETE /auth/sessions/:id`, which ends one session, is capped at 30 a
   minute per session and refuses in the same way.

   If the session cannot be looked up or revoked — the database cannot be
   reached, is shutting down or too busy, or does not answer within 15 seconds —
   the response is `503`: **the sign-out could not be confirmed and the session may
   still be active.** (A failure of any other kind is a `500`, and the session may
   still be active then too.) The cookie is cleared in that response anyway, so a
   browser that simply repeats the request sends no token and is told `200` for
   nothing. A client that sent its refresh token in the request body can retry
   with it; a browser user can make sure by signing in again and using *Sign out
   all devices* (`POST /auth/logout-all`). Its revoke is held to the same 15
   seconds, counted from when the revoke begins, which is after the look at the
   refresh cookie and its own bound of up to 5 seconds: if the revoke does not
   finish in time it returns `503` with the sessions possibly still active and the
   caller still signed in, so it can simply
   be repeated. `POST /auth/change-password` changes the password and revokes
   every session of the account, this one included, in one transaction, so both
   happen or neither does. It takes an interactive login session: a request
   authenticated with an API key is refused with `403` before anything else about
   it is looked at (see Interactive-Only Routes below), because a key that has
   leaked must not be able to guess the current password or set a new one. A wrong
   current password is answered `403` too, not `401`: a `401` makes a client
   refresh its session and send the request again, which would count every wrong
   attempt twice. The current password can be tried only so often, here and at
   `POST /auth/totp/setup`, which asks for it too and counts in the same budget.
   Five wrong ones within 60 minutes, on either route, lock the session out of
   both for 30 minutes (the session the access token names: another sign-in has
   a budget of its own, so a stolen session cannot lock the owner out): the fifth wrong one is itself answered `429`, and while
   the lock lasts every request, the right password included, is answered `429`
   with a `Retry-After` header (in seconds) and changes nothing. The lock covers
   those two routes alone — signing in, the sessions and every other route carry
   on, and signing out of every device or ending a session does not lift it. A
   right password at the two-factor setup gives back only the attempt it took,
   since the password does not change. A change that goes through
   clears the count, because the password the guesses were aimed at is gone. A
   correct current password whose change does not go through — the new password
   is refused as too weak, the database is unavailable — gives back only the one
   attempt it took: the wrong guesses counted before it stay counted. Every wrong
   current password is also logged by the server. Each attempt is counted before
   its password is checked, so when the count cannot be kept (Redis cannot be
   reached) the request is answered `503`, its password is not checked and the
   password is **not** changed. The change is conditional on the password that was
   proved still being the one in effect: a request that races another change of
   the same account, or whose account is removed in the meantime, changes nothing
   and returns `409`. The database gets 15 seconds for the read of the account and
   the count of the attempt, and the same 15 seconds for the transaction; the
   audit entry (which also clears the count after a change), the cleanup that
   follows, the read that settles a lost commit and the give-back of an attempt
   by a request that changed nothing have up to 5 seconds each, and no request
   needs more than three of them. A
   `503` or `500` whose message says the password was **not** changed means just
   that, and retrying is safe. When the answer to the commit is lost, the server
   reads the account back to find out whether it landed, waiting up to 5 seconds
   for a transaction the server is still finishing, and answers accordingly. Only
   when that read fails, or when a transaction the server is still holding
   outlasts the wait (a COMMIT that never reached the server, on a connection that
   went half-open and that the server has not yet noticed is dead), does the
   response say the change could not be confirmed, which means the new password
   may be in effect with every session signed out: sign in with the new password,
   and if it is refused the old one still stands. *Sign out all devices* makes
   sure either way.

   **How long to wait.** The 15 seconds is the bound on the database work that
   decides the answer, not on the request. What only records or enforces the
   decision afterwards — the audit entry and its live event, deleting the
   session's cached rows, and, for a refused refresh, the rollback of its
   transaction, the check for a race, the revoke of a refused account's session
   and the audit entry of a changed role — has a bound of up to 5 seconds each, so
   a client should allow up to 25 seconds for a sign-out, up to 30 seconds for a
   sign-out everywhere (it looks the refresh cookie up first, for up to 5 seconds,
   and then revokes), up to 30 seconds for a refresh (a refused one is rolled back,
   revoked and audited in turn), and up to 45 seconds for a password change, which has two
   15 second phases (the read of the account, then the transaction) and, when the
   answer to its commit is lost, one more read of up to 5 seconds to find out
   whether it landed. A timeout sized from "15 seconds" alone gives up on requests
   the server is still completing.

### TOTP Challenge

If the user has 2FA enabled, the login response returns a pending token instead of access/refresh tokens:

```
POST /api/v1/auth/login
Response: { "totp_required": true, "totp_pending_token": "..." }
```

Complete the challenge with a 6-digit TOTP code, or with a recovery code:
```
POST /api/v1/auth/totp/verify-login
Body: { "totp_pending_token": "...", "code": "123456" }
Body: { "totp_pending_token": "...", "recovery_code": "..." }
Response: { "access_token": "...", "user": {...}, "expires_at": 1767225600, "permissions": [...], "global_permissions": [...] }
```

The pending token remembers the state of the account that the first step's check
saw, and the session is created against that, not against the account as it is when
the code is typed. If the account's sessions were ended in between — a password
change, *Sign out all devices*, a deactivation followed by a reactivation — the
second step is refused before the code is looked at, with the answer an expired
token gets (`401`, "Invalid or expired pending token"): no recovery code is spent,
no failed attempt is counted, and the pending token is destroyed. A change that lands
after the code was checked is refused at the session insert with the `401` described
under Login. Either way nothing is issued and the user signs in again from the
password. A pending token issued before this rule existed is refused as expired.

Wrong codes count against the account, whichever pending token they come with: five
wrong authenticator codes within 10 minutes lock authenticator codes for 5 minutes,
and five wrong recovery codes within 10 minutes lock recovery codes for 5 minutes.
The two locks are separate, so while one holds the other kind of code still works.
Someone who has the password and keeps sending both kinds can still keep both locked;
the remedy is an administrator's reset of the account's 2FA.
A locked kind is answered `429` with a `Retry-After` header, and the attempt that
arms a lock is answered `429` too and destroys its pending token. A pending token
also takes at most five attempts of either kind.

Each code is accepted once. A recovery code is deleted when it is used; an
authenticator code that signed someone in, turned 2FA on, or was accepted by
`DELETE /auth/totp` or `/auth/totp/recovery-codes/regenerate` is refused by all of
them until it runs out ("That code has already been used…"), and counts as a wrong
code. Wait for the authenticator's next one. A wrong or used code is `401` here, and
`403` on the three routes that take one from a signed-in session (`DELETE /auth/totp`,
`/auth/totp/recovery-codes/regenerate`, `/auth/totp/setup/verify`).

A wrong code at this step is audited as `login_failed` with `method`
`second_factor` and `reason` `wrong_code`, `code_reused` or `wrong_recovery_code`,
and the lock as `login_locked` with `budget` `authenticator` or `recovery_code`.

### OIDC Flow

1. Check if SSO is available:
   ```
   GET /api/v1/auth/sso-status
   Response: { "oidc_enabled": true, "oidc_provider_name": "Okta" }
   ```

2. Start the OIDC flow:
   ```
   GET /api/v1/auth/oidc/authorize
   Response: { "redirect_url": "https://idp.example.com/authorize?..." }
   ```

3. The IdP redirects the browser back to `GET /api/v1/auth/oidc/callback`, which
   answers with a redirect to `/oidc-callback?oidc_token=<code>`. Exchange that code:
   ```
   POST /api/v1/auth/oidc/token-exchange
   Body: { "code": "..." }
   Response: { "access_token": "...", "user": {...}, "expires_at": 1767225600, "permissions": [...], "global_permissions": [...] }
   ```
   The account is the one bound to the ID token's issuer and subject; an SSO account
   with no link yet is linked by its address, and one bound to another identity is
   refused: the callback redirects to `/login?error=identity_mismatch`, which the page shows as
   *This sign-in does not match the single sign-on identity your account is linked to.
   Contact an administrator.* A refused callback always redirects to `/login?error=<code>`,
   one of `could_not_complete`, `provider_error`, `not_this_browser`, `not_configured`,
   `config_error`, `provider_unreachable`, `email_not_verified`, `domain_not_allowed`,
   `authentication_failed`, `identity_mismatch` or `provisioning_failed`, never a sentence;
   the page shows its own words for each and one generic sentence for any other value. A
   provider's own `error` and `error_description` go to Nexara's log, not to the page.
   As with password login, the refresh token is set as an HttpOnly cookie
   rather than returned in the body, and a user with 2FA enabled gets
   `{ "totp_required": true, "totp_pending_token": "..." }` here instead of
   tokens — complete it against `/auth/totp/verify-login` as above. An SSO account found by
   its address with no link yet and with 2FA is linked, and has its roles and name updated,
   only once that code passes; if by then the account is bound to another identity, or the
   configuration has changed, the second step is refused (`403` with the mismatch message
   above, or `401`) and issues nothing.

   The exchange code carries the state of the account as the callback read it, and
   the session is created against that: a revoke-all of the account's sessions
   between the callback and the exchange refuses the sign-in with the `401` described
   under Login, and the code is spent either way.

The flow is bound to the browser that starts it, by a cookie for each step. Each
holds a random secret, and the server keeps only its SHA-256 beside the state or the
code, so the state or code alone, from a leaked URL, cannot be turned into the cookie.
Step 2 sets an HttpOnly, SameSite=Lax cookie (`__Host-nexara_oidc_state_…` at `/` when
the cookie is `Secure`; `nexara_oidc_state_…` at the redirect URI's path on a
plain-http install), and the callback refuses a state no such cookie holds the secret
of, redirecting to the login page with an error; the callback sets one for the
exchange code in turn (`__Host-nexara_oidc_exchange_…`, or `nexara_oidc_exchange_…`
sent only to the exchange), and the exchange refuses, with `401` and before spending
it, a code no such cookie holds the secret of. A `Secure` install reads only the
`__Host-` names. `Secure` is decided by configuration, not by the request:
`SECURE_COOKIES=always`, or `auto` with an `https` redirect URI.
So a client keeps cookies between the steps and starts and finishes the sign-in at
one address, the one the redirect URI names, within the 10 minutes the state lives.
The exchange code it ends with lives 5 seconds, so exchange it at once.
A link from someone else's sign-in, the callback it ends in or the
`/oidc-callback?oidc_token=` page that follows, signs nobody in.

### Two-factor setup for an SSO account

An account that signs in through single sign-on has no password to send to
`POST /auth/totp/setup`, so it confirms a fresh sign-in at its identity provider first:

1. `POST /api/v1/auth/totp/setup/sso-step-up` (a live interactive session, no body) answers
   `{ "redirect_url": "https://idp.example.com/authorize?...&prompt=login&max_age=0" }` and sets
   the same browser-binding cookie as step 2 of the OIDC flow.
2. The browser signs in at the provider again and comes back to the OIDC callback. That
   callback signs nobody in and creates or links no account. It accepts the answer only when it
   comes back in the browser that began it, its ID token's issuer and subject are the identity the
   account is bound to (an account with no link yet is refused as `not_linked`: sign out and sign
   in again once, which links it), and the
   token carries an `auth_time` within the last 5 minutes (1 minute ahead allowed for clock
   skew), by the database's clock. On a configuration with `relaxed_step_up: true` the URL
   carries neither `prompt` nor `max_age`, and `auth_time` is neither required nor judged:
   the completed round trip, in the same browser, for the same session and account, is the
   proof. The `totp_step_up_confirmed` row's `rule` says `strict` or `relaxed`. It then records a proof for the session that asked, good for
   5 minutes and one setup, bound to this browser by an HttpOnly, SameSite=Lax cookie
   (`__Host-nexara_totp_step_up` at `/` when `Secure`; `nexara_totp_step_up` at
   `/api/v1/auth/totp/setup` otherwise, under the redirect URI's path prefix if it has one), and redirects to `/settings/security?sso_step_up=confirmed`. Anything
   else is refused and audited (`totp_step_up_refused`, with the class of the refusal), and
   redirects to `/settings/security?sso_step_up_error=<class>`, a reason class such as
   `another_browser`, `another_account`, `not_linked`, `no_auth_time`, `stale_sign_in` or
   `session_ended` (never text), which the page puts in its own words. A provider that sends no
   `auth_time` although `max_age` was asked cannot confirm anything.
3. `POST /api/v1/auth/totp/setup` from the same session and the same browser (its cookie),
   with no body, uses up the proof, clears the cookie and answers the secret. Without a proof,
   or without the cookie it is bound to, it answers `403` and leaves the proof unused.

### Ended Sessions

Every authenticated request is checked against its sign-in, reads included. An
access token is signed for its whole lifetime (`ACCESS_TOKEN_TTL`, 15 minutes by
default), but once its session ends — signed out, revoked from the session list,
ended by a password change, *Sign out all devices* or the account's deactivation
(by an administrator or an LDAP sync), or expired — its next request is refused
with `401` ("Session has ended"). A client that answers a `401` by refreshing
finds the session gone and must sign in again. An access token issued before
tokens named their session is refused the same way, once: a refresh replaces it.
`503` means the session could not be checked, and the request can be retried; it
is never answered as if the session were live. The exceptions are the owner's
remedies, which admit a session that has ended: `POST /auth/logout`,
`POST /auth/logout-all`, `DELETE /auth/sessions/:id` and
`POST /auth/change-password` (see below). An API key is checked on every request
too: a revoked or expired key, or one whose owner is deactivated, is refused with
`401` at once, and a key whose lookup could not answer is `503`, never `401`, so a
client holding a good key can retry it.

### Interactive-Only Routes

An API key (`Authorization: Bearer nxra_…`) carries its owner's permissions, but
a route that changes the owner's own credentials or authentication factors, ends
their sessions, describes the account itself, or opens a live stream or a console,
is **interactive-only**: only a request authenticated by an
interactive login session is admitted, and any other — an API key today — is
refused with `403`, the first thing checked after authentication, ahead of the
route's rate limit, its permission and its parameters, so the caller has to use
an interactive login session instead. The routes are
`POST /auth/change-password`, `POST /auth/totp/setup`,
`POST /auth/totp/setup/sso-step-up`, `POST /auth/totp/setup/verify`, `DELETE /auth/totp`,
`POST /auth/totp/recovery-codes/regenerate`, `POST /auth/logout-all`,
`DELETE /auth/sessions/:id`, `POST /api-keys`, `POST /service-users/:id/api-keys`, `GET /auth/sessions`,
`PUT /auth/profile`, `GET /auth/me`, `GET /auth/totp/status`,
`POST /auth/ws-token`, `POST /auth/console-token`, `POST /pbs-servers/:pbs_id/console-token`,
`POST /portal/machines/:machine_id/console-token`, `POST /portal/ws-token`,
`POST /clusters/:cluster_id/vms/:vm_id/monitor` and `PUT /clusters/:cluster_id/vms/:vm_id/sendkey`. `GET /api/v1/api-docs` gives
each of them an `interactive_only` field holding the reason; it is absent for
every other route.

The session must also still be live, as on every route (see Ended Sessions above),
and a session that has ended is refused with `401` at the same point as a key's
`403`. The three that admit it are `POST /auth/logout-all`,
`DELETE /auth/sessions/:id` and `POST /auth/change-password`, the owner's remedy
when someone else holds a live session of the account: whoever it is can end each
session the owner opens, so the owner's access token, which outlives its session, is
not refused there for that.

The refusal comes ahead of a route's own rate limiter, but not ahead of the
per-address limiters, which run before any request is authenticated: a key that
is refused still spends a request of the per-address Auth budget on the flagged
routes that budget covers: `POST /auth/change-password`, `POST /auth/totp/setup`,
`POST /auth/totp/setup/sso-step-up`, `DELETE /auth/totp` and `POST /auth/totp/recovery-codes/regenerate`. It spends nothing of the caps on
`POST /auth/logout-all` and `DELETE /auth/sessions/:id`, which are per session. A
session that has ended spends a request of the Auth budget in the same way when it
is refused on `POST /auth/totp/setup`, `POST /auth/totp/setup/sso-step-up`, `DELETE /auth/totp` or
`POST /auth/totp/recovery-codes/regenerate`.

## Error Format

Nearly all errors return a consistent envelope. The exceptions are a rate limiter's `429` (plain text, see [Rate Limits](#rate-limits)), the syslog test's `400` (`{"success":false,"error":…}`), a notification channel test's or dead-letter retry's `502` (`{"success":false,"message":…}`), and a refused `/ws*` upgrade (`{"error":"<text>"}`).

```json
{
  "error": "bad_request",
  "message": "Human-readable description"
}
```

`error` is a stable slug derived from the status code (`bad_request`,
`unauthorized`, `forbidden`, `not_found`, `method_not_allowed`,
`request_timeout`, `conflict`, `gone`, `length_required`, `precondition_failed`,
`request_entity_too_large`, `unsupported_media_type`, `unprocessable_entity`,
`locked`, `upgrade_required`, `too_many_requests`, `request_header_fields_too_large`,
`internal_server_error`, `not_implemented`, `bad_gateway`,
`service_unavailable`, `gateway_timeout`), unless an endpoint sends a more
specific one of its own — cluster onboarding's `tfa_required` and
`token_exists`, `datastore_in_maintenance` (409: PBS refuses a datastore read because the datastore is in offline or S3 refresh maintenance, or being unmounted or deleted), `ceph_not_installed` (409: the cluster's API node, or on a route that asks the members in turn every reachable member, runs no Ceph), the `*_confirm_required` confirmation gates, and the two
below, among others; `message` is the human-readable detail. Some of those
endpoint-specific errors also carry an optional `details` object of
structured context: `token_exists` does, and so do most of the
`*_confirm_required` gates.

- `veeam_auth_failed` (422) — Veeam refused the credential Nexara logged on
  with. Sent when adding, editing or testing a Veeam server, and by the job
  actions (start, stop, enable, disable) and the session stop, log and task
  routes. It is a 422 rather than a 401 on purpose: a 401 from Nexara means
  the caller's own session has expired, and the web UI would refresh its
  token and replay the request — spending a second failed logon against the
  Veeam account.
- `preflight_conflict` (409) — sent by `POST /clusters/:id/rolling-updates`
  for a job that drains its guests with `ha_policy` set to `strict`, when the
  HA or capacity pre-flight check finds a problem. The failing checks come
  back in a top-level `conflicts` array rather than in `details`.

A request the server cannot read at all — a malformed request line or header,
a `Host` it cannot parse, a head that takes too long to arrive — is answered
with the status's standard reason phrase as the `message` (`"Bad Request"`,
`"Request Timeout"`, and so on) rather than a description of what was wrong:
that description would repeat bytes of the request, its cookies and
`Authorization` header among them. The connection is closed after the answer.

Common HTTP status codes:

| Code | Meaning |
|------|---------|
| 400 | Bad request — invalid input |
| 401 | Unauthorized — missing or invalid token |
| 403 | Forbidden — insufficient permissions |
| 404 | Not found — including a Proxmox node name that is not one of the cluster's nodes; see [Nodes](#nodes) |
| 408 | Request timeout — the request's head, or the first 8 KiB of its body, took longer than 60 seconds to arrive; see Request Bodies and Connections |
| 409 | Conflict — resource already exists, or a cluster node is too old for what the request asks of Proxmox (in Proxmox's words) |
| 411 | Length required — the request body was sent chunked, other than as a multipart upload to the storage upload endpoint; see Request Bodies and Connections |
| 413 | Request body too large — a `Content-Length` over 10 MiB, other than on a multipart upload to the storage upload endpoint; see Request Bodies and Connections. A node's options write is also refused with 413, in the words *The request is too large for Proxmox*, when its form-encoded body is over what Proxmox accepts (512 KiB, or 64 KiB before Proxmox VE 8.4). Nexara refuses a body over 512 KiB itself, before sending it. For a body between 64 and 512 KiB on a Proxmox VE before 8.4, it is Proxmox that refuses: pveproxy answers 501 after reading only the request head and may reset the connection instead, so the caller can see a connection error (502) in place of the 413. Either way the node is unchanged |
| 415 | Unsupported media type — the request named a `Content-Encoding` other than `identity`; see Compressed Request Bodies |
| 429 | Rate limited |
| 500 | Internal server error |
| 502 | Bad gateway — Proxmox VE, PBS or Veeam could not be reached, or answered with an error of its own. Proxmox's own words are passed on cut to their first 2 KiB, with control characters turned into spaces and the cluster's credentials, and any password or token the request sent, replaced by `REDACTED` |
| 503 | Service unavailable — a background engine the endpoint needs is not running, or no node is online to do the work |

## Compressed Request Bodies

Send request bodies uncompressed. A request whose `Content-Encoding` names any
content coding other than `identity` — `gzip`, `br`, `zstd`, `deflate` or any
other — is refused on every endpoint with `415` and the `unsupported_media_type`
envelope before any handler reads the body, so the body is never decompressed.
The response carries `Accept-Encoding: identity`, which is how RFC 9110
§12.5.3 has a server say which codings it would have accepted: none but "no
encoding". When the request carried a body, the server then closes the
connection (see Request Bodies and Connections). Resend the request without
the header.

The refusal goes by the header alone, so it applies whatever the method and
whether or not a body follows. A compressed body can be thousands of times
smaller than what it decodes to, which would make every size limit on a
request body a limit on the compressed bytes only.

Responses are not affected: a client that sends `Accept-Encoding` still gets a
compressed response wherever the server compresses one.

## Trailing Slashes

Only a `GET`, `HEAD` or `OPTIONS` request may end its path in `/` — the three
methods Nexara answers as reads. Any other method (`POST`, `PUT`, `PATCH`,
`DELETE`, and also `TRACE` and `QUERY`, which no route serves) is refused on
every endpoint with `400` and the `bad_request` envelope before it reaches a
route: send `DELETE /api/v1/clusters/:id`, not `DELETE /api/v1/clusters/:id/`.
Reads are unaffected, because the router ignores a trailing slash:
`GET /api/v1/clusters/` still lists clusters.

The reason is the way browsers build a URL. The URL parser every browser
shares resolves a `.` or `..` path segment before the request is sent, so a
request aimed at `.../pools/..` goes out as `/api/v1/clusters/:id/` — the
object one level up, with a trailing slash. Refusing that slash means a name
made of dots can never turn a write on one object into a write on its
collection or its parent when the name is the path's LAST segment. A dot
segment in the middle of a path leaves no trailing slash
(`.../pools/../members` goes out as `/api/v1/clusters/:id/members`), so there
the client must refuse to send it: the web UI does, for every path it builds.

An API client must not send a `.` or `..` path segment at all, and
percent-encoding one does not help. A proxy may resolve it before Nexara sees
the request: Traefik does by default (its `sanitizePath` entry-point option),
after decoding `%2E` to `.`, and drops the slash a final dot segment would
leave, so `DELETE /api/v1/clusters/:id/pools/..` sent through it arrives as
`DELETE /api/v1/clusters/:id` — the cluster — with no slash to refuse. That
request is refused all the same, because a cluster delete must carry
`confirm` set to the cluster's name (below), and no request rewritten from
another route carries it. Sent to Nexara unresolved (`curl --path-as-is`),
the path is resolved by Nexara itself, the way RFC 3986 and a browser
resolve it and with the slash a final dot segment leaves, so the same
request meets the trailing-slash refusal (`400`). A dot segment in the middle
of a path is resolved too: `.../pools/../members` is answered as
`/api/v1/clusters/:id/members`.

Nexara also decodes a percent-encoded unreserved character (a letter, a
digit, `-`, `.`, `_` or `~`) in the path before it routes, so `%41` is `A`
and `%2E%2E` is `..`. Every other escape keeps its meaning: `%2F` is part of
a segment, never a separator.

The access log names the path as routed and, when the request spelled it
otherwise, adds the spelling it was sent with — `(sent as …)`, without the
query string, cut at 256 bytes — so a dot-segment or escaped probe is visible.

## Request Bodies and Connections

Send a request body with a `Content-Length`. A body sent chunked
(`Transfer-Encoding: chunked`) is refused with `411` and the
`length_required` envelope, before any of it is read: every size limit on a
request body is a limit on the length it declares, and a chunked body declares
none. A `Content-Length` over 10 MiB is refused with `413`, and one too
large to be a number of bytes at all with `400` and the `bad_request`
envelope. Over HTTP/1.0, which has no chunked framing, a request with any
`Transfer-Encoding` is refused with `400` and the `bad_request` envelope, and
its connection closed, before it reaches any endpoint — the upload below
included.

The storage upload, `POST /api/v1/clusters/:cluster_id/storage/:storage_id/upload`,
streams a multipart body (`Content-Type: multipart/…`) to Proxmox, and that
body — a multipart upload — is exempt from both refusals and from the
five-minute limit on reading a body described below. The exemption holds only
for a multipart type that is not also a `+json` type — `multipart/form-data+json`,
say, which the endpoint reads as JSON — and only for the path spelled as it is
there, in lower case, with no trailing slash. Any other body sent to the
upload — JSON, a `+json` type, or anything else — and any body sent to another
spelling of its path is refused when it is sent chunked or declares more than
10 MiB, and is read under the five-minute limit, like a body sent anywhere
else.

A request whose head leaves its body's length open to another reading is
refused with `400` and the `bad_request` envelope: a header line that starts
with a space or tab — obsolete line folding, which continues the line above
it — and `Transfer-Encoding: identity`, in any letter case, which the server
would otherwise ignore. The connection is closed after the refusal. So is a
request with two `Content-Type` lines that differ, which is refused with `400`
and the `bad_request` envelope before it reaches any endpoint; a line repeated
byte for byte counts as one.

Whenever the server answers a request without reading all of its body — one of
the refusals above, the trailing-slash `400` among them, a `401`, `404` or
`429`, and so on — it closes the connection after the answer and says so with
`Connection: close`, because nothing can safely follow the unread bytes on
that connection. A client still sending a large body at that point may see the
connection reset rather than the answer; retry on a new connection. A request
whose body was read in full, or that sent none, leaves the connection open for
the next one. The storage upload, and the branding logo and favicon uploads,
are the exceptions: their handlers read the body themselves, as a multipart
stream, and their connections are closed after the answer.

A request's head, together with the first 8 KiB of its body, has 60 seconds
to arrive — timed from its first byte, or from the connection opening for the
first request on it. One that takes longer is answered `408` with the
`request_timeout` envelope, and the connection is closed. The rest of the body
then has five minutes to arrive, timed from when the server starts handling
the request — every body but a multipart upload, which streams for as long as
it takes while data keeps moving. A body still arriving after
that is cut off: the endpoint answers as
it answers a malformed body, and the connection is closed. Any answer that
comes more than five minutes after the server started handling the request
closes the connection too. A multipart upload that receives nothing from the
client for two minutes is answered `408`, and one that Proxmox stops taking for
two minutes `502`; the connection is closed after either. A kept-alive connection that carries no new request
for three minutes is closed without an answer.

## Rate Limits

Every limiter returns `429`. Most key on the client IP (`c.IP()` — see
`TRUSTED_PROXIES` before deploying behind a reverse proxy); those the table gives
per user or per session key on the signed-in user or on the session instead. Note these responses come
from the limiter middleware, not the API error handler: the body is the plain
text `Too Many Requests` (`Content-Type: text/plain`), not the JSON error
envelope documented above, with a `Retry-After` header. Requests that pass carry `X-RateLimit-*`.

Every budget but General is counted in Redis, so several replicas behind a load balancer share it
and a restart keeps the count. General is counted by each replica in its own memory: with several, a
client can get up to that many times it. A replica that cannot reach Redis counts the shared budgets
in its own memory until it can (it asks again after five seconds and logs a warning at most once a
minute). The lockouts are kept in Redis too: sign-in per account, the current password per session
and the two-factor codes.

| Scope | Budget | Applies to |
|-------|--------|------------|
| Auth | 15/min, one budget for all of them | `/auth/login`, `/auth/register`, `/auth/change-password`, `/auth/totp/setup`, `/auth/totp/setup/sso-step-up`, `/auth/totp/verify-login`, `DELETE /auth/totp`, `/auth/totp/recovery-codes/regenerate`, `/auth/oidc/authorize`, `/auth/oidc/callback`, `/auth/password-setup`, `/auth/password-setup/check`, `/auth/password-reset`, `/auth/password-reset/check`, `/auth/password-reset/request` |
| Sign out everywhere | 5/min per session | `POST /auth/logout-all` — keyed on the caller's session (on the user for a token that names none), not the address, and deliberately not part of the Auth budget above: that budget is spent before a request is authenticated, so anyone could use it up and leave an account's owner without the way to end a stolen session. Each session spends its own, so one session cannot use up another's; a refused API key spends none of it. A call over the cap revokes nothing and leaves the refresh cookie in place |
| End one session | 30/min per session | `DELETE /auth/sessions/:id` — keyed on the caller's session like sign out everywhere, with a budget of its own: ending one session is signing out everywhere one device at a time, so it is capped too, but a person ends several devices in a sitting, which is why the cap is larger. A refused API key spends none of it, and a call over the cap revokes nothing and leaves the refresh cookie in place |
| Refresh | 30/min | `/auth/refresh` |
| WS token | 60/min | `/auth/ws-token` |
| Auth probes | 60/min, one budget for all of them | `/auth/setup-status`, `/auth/sso-status` and `/auth/oidc/token-exchange`, which ask nobody to sign in; the login page reads the first two once per load |
| Guest monitor | 60/min per user, both routes in one bucket | `POST /clusters/:id/vms/:vm_id/monitor` and `PUT /clusters/:id/vms/:vm_id/sendkey` |
| Console token | 60/min | `/auth/console-token`, `/pbs-servers/:pbs_id/console-token` and `/portal/machines/:machine_id/console-token`, one budget |
| Snapshot resync | 30/min | `/clusters/:id/guest-snapshots/resync` |
| Backup configuration reads | 20/min per user, both routes in one bucket | `GET /clusters/:id/pbs-snapshots/identity` and `GET /clusters/:id/backup-archives/config` — each runs vzdump extractconfig in the node's pvedaemon, which has three workers |
| Cluster create | 10/min | `POST /clusters` — in bootstrap mode each call spends a Proxmox login attempt |
| Certificate fetch | 30/min, one budget per route | `POST /clusters/fetch-fingerprint`, which the cluster, PBS and Veeam add flows share, and `POST /clusters/:id/verify-certificate` |
| Veeam logon | 10/min, one budget for all of them | Add, edit and test a Veeam server, each of which spends a real domain logon |
| Veeam control | 30/min | Job control, session logs and session tasks |
| NUT connect | 10/min, one budget for all of them | Create, probe, update and test a NUT server, each of which connects to an address the caller names |
| UPS commands | 30/min per user | Running a UPS's instant commands and setting its variables |
| Mapping usage | 10/min per user, USB and PCI checks together | `GET /clusters/:id/usb-mappings/:mapping_id/usage` and `GET /clusters/:id/pci-mappings/:mapping_id/usage` — each call reads the configuration of every VM in the cluster. The handlers also run at most two checks at once per cluster and one per user, of either kind, where a newer check replaces the older one, which answers `409`. It answers `429`, with the JSON error envelope, when the cluster has no room, when the older check has not stopped within two seconds, or when another of the user's own checks took the slot first |
| General | `RATE_LIMIT_MAX` per `RATE_LIMIT_EXPIRATION` (default 600/min) | Everything under `/api/v1/` except `/api/v1/auth/`, and `/healthz`. The web UI's own files are not counted |

The general limiter's exemption is by path prefix, not by coverage: the auth
paths listed above carry their own budgets, but the remaining `/api/v1/auth/*`
endpoints (`/auth/me`, `/auth/logout`,
`/auth/totp/setup/verify`, …) and the `/ws`,
`/ws/console`, `/ws/vnc` and `/ws/portal` upgrades have no request-rate limit at all.

`POST /auth/login` has a guard of its own that is not in the table either: ten
failed sign-ins with one email address within 15 minutes, from any addresses, lock
signing in with it for 15 minutes. Every attempt while it lasts, the right password
included, is answered `429` with the JSON error envelope and a `Retry-After` header
in seconds, the same whether or not the address names an account. A successful
sign-in clears the count it was counted in. A browser that signed in with the
address before counts in a budget of its own instead: every successful password
sign-in sets the `nexara_device` cookie (HttpOnly, SameSite=Strict, path
`/api/v1/auth/`, 90 days, the newest three addresses), and an attempt that carries
an entry sealed for the address it types, while the account keeps the auth epoch
it was sealed under, is counted, and locked, for that browser alone, a directory
entry's count included (its lock is audited with `"budget": "device"`). A password
change, sign-out everywhere or a deactivation moves the epoch and so ends every
entry, and rotating `JWT_SECRET` forgets them all. The directory password a
two-factor setup asks for is counted the same way. When Redis cannot be reached
the guard is not enforced.
A directory (LDAP) entry has a second count of its own, whatever name found it (a
uid, a mail address, a `sAMAccountName`, a UPN): ten failed binds of one entry lock
it the same way, with the same `429`, and a failure after the search found the entry
is audited under that entry's account.
A failed sign-in is audited as `login_failed` under the account, or, when the address
names none, as `login_failed_unknown_account` with no account and nothing that was
typed, at most once a minute per client address.

`POST /auth/change-password` and `POST /auth/totp/setup` share a second guard that
is not a rate limit and is not in the table: five wrong current passwords within
60 minutes, on either route, lock both for that session for 30 minutes, whatever
addresses they came from. Its `429` is the handlers' own — the JSON error envelope,
with a `Retry-After` header in seconds — and is described under Authentication
above. An LDAP account's directory password at `POST /auth/totp/setup` counts in
the `POST /auth/login` guard above instead, not in this one.

## Request Parameters

Each endpoint declares its parameters — path, query and body alike — in one
place, and the declaration is enforced before the handler runs. Five
consequences are worth knowing before scripting against the API:

- **A body must be JSON.** On a route that declares any body parameter, a body sent as anything but `application/json` is a `400`, and `curl -d` sends `application/x-www-form-urlencoded` unless told otherwise.
- **An undeclared key is rejected, not ignored.** A request carrying a key the
  endpoint does not declare answers `400` naming it: `siz: unknown parameter
  (not declared by this endpoint)`.
- **A declared parameter must arrive where it is declared.** Moving a body
  parameter onto the query string answers `400` — `vmid: must be sent in the
  request body, not as a query parameter` — which also keeps a body-only secret
  out of URLs that proxies and access logs record.
- **Values are coerced across wire spellings.** `500` and `"500"` are the same
  integer, and `true`, `1`, `yes` and `on` are all the same boolean, so a query
  string and a JSON body can say the same thing. `1.5` is still not an integer,
  and a repeated query key is how a query string spells an array. A parameter
  that declares a format is additionally **normalized** before the handler sees
  it: a disk size reaches Proxmox as a bare GiB count (`"1T"` becomes `1024`),
  and a UUID is lowercased.
- **A value outside a declared bound is a `400`, not a clamp** — see
  Pagination & Filtering below.

A rejection uses the error envelope above, with the parameter's name at the
front of `message`:

```json
{ "error": "bad_request", "message": "limit: must be at most 100 (got 500)" }
```

There is no per-field rejection map: only the first problem is reported, and
unknown keys are reported before missing ones, so a misspelled `size` comes
back as the unknown key it is rather than as a missing required `size`.

The check is on the request's own keys. The contents of an object-valued
parameter — a report's `parameters`, for instance — are the handler's to
validate and are documented with their endpoint. A handful of routes predate
the declaration layer and still parse their own input; the catalog does not
mark them, and an empty parameter list is not the tell — a declared endpoint
that declares no parameters renders identically, and refuses any query key,
and on a POST, PUT or PATCH any key in a JSON body. (The branding logo and
favicon uploads are declared that way too, and read their multipart form
fields themselves.)

## Response Envelope

An endpoint that returns a **collection** returns the same envelope. Two return their own shape: `/clusters/:id/vm-folders` (`{folders, memberships}`) and `…/vm-import-sources/content` (`{node, storage, items}`):

```json
{ "items": [ ... ], "total": 128 }
```

- `items` is always a JSON array — never `null`, even when empty.
- `total` is the number of rows matching the request's filters **before**
  `limit`/`offset` on `/audit-log`, `/clusters/:id/audit-log`, `/tasks`, the History
  routes, `…/nodes/:node/syslog`, the JSON export and the virtio-win downloads, so
  `total > items.length` means the response is one page of a larger set.
- On `/alerts`, `/alert-rules`, `/migrations`, `/notification-dlq`,
  `/clusters/:id/alerts`, `…/migrations`, `…/cve-scans`, `…/maintenance-windows`,
  `…/rolling-updates`, `…/vm-imports` and `/ups-devices/:id/maintenance-windows` it is
  the length of the page, so page through those until a page comes back short.
- `/reports/runs` and `/reports/schedules` return at most 100 and cannot be paged. On
  endpoints that return everything they have (most Proxmox passthroughs), `total` and
  the length are equal.

Single-resource endpoints (`GET /clusters/:id`, `GET /vms/:id`, …) return the
object directly, unwrapped.

> **Changed in v1.10.0 — breaking for API clients.** Collections previously
> returned three different shapes: a bare JSON array on most routes,
> `{items,total}` on `/audit-log` and `/tasks`, and `{entries,total}` on node
> syslog. The same logical resource disagreed with itself across routes —
> `/clusters/:id/audit-log` was a bare array while `/audit-log` was not — and a
> bare array had nowhere to carry `total`, so a caller could not tell a full
> page from a truncated one.
>
> All collections now use the envelope above. **A client doing `jq '.[]'` or
> `for row in response:` over a bare array will not error — it will silently
> read nothing, or iterate the envelope's two values.** Update such callers to
> read `.items`:
>
> ```bash
> # before
> curl -s "$B/vms" | jq -r '.[].name'
> # after
> curl -s "$B/vms" | jq -r '.items[].name'
> ```
>
> The bundled web UI ships in the same binary and was updated in the same
> change, so **no operator action is required on upgrade** — the container
> starts, migrations apply, the UI works. That is why this lands in a minor
> release despite changing the response contract: nothing about the deployment
> changes. What changes is what an external caller has to parse.

---

## Pagination & Filtering

List endpoints that declare them take these query parameters (75 routes declare `limit` and 67 `offset`; on any other route `?limit=` is a `400 unknown parameter`):

| Parameter | Description | Example |
|-----------|-------------|---------|
| `limit` | Max items to return. The default and the ceiling are per-endpoint — most list endpoints default to 50 and cap at 100 or 200, a few default to 500 and cap higher, and a few declare no ceiling at all. Where a bound is declared, a value outside it is a `400` naming the bound, **not** a clamp | `?limit=100` |
| `offset` | Skip N items. A negative value — or one past the endpoint's ceiling, where it declares one — is a `400` rather than being clamped | `?offset=50` |

Result ordering is fixed per endpoint, except `/tasks`, which takes `sort` and `order` — there is no generic `sort`/`order` parameter.

Some endpoints support additional filters documented in their sections below.

Global list endpoints are **scoped to the caller's accessible clusters**
before paging: `/alerts`, `/alert-rules`, `/audit-log`, `/audit-log/recent`,
`/migrations`, `/tasks`, `/reports/schedules` and `/reports/runs` return only
rows for clusters the caller can view with the endpoint's permission
(`view:alert`, `view:audit`, `view:migration`, `view:task`, `view:report`),
and the response's `total` counts the scoped set. Rows with no cluster
(global alert rules, non-cluster audit entries), and audit entries of a cluster
that has since been removed, are visible only to holders of the corresponding
*global* permission. A caller with no grant at all gets an
empty list rather than an error; a filter naming a cluster outside the caller's
grants is a `403`.

---

## Health

```
GET /healthz
```
Returns `200 OK` when the API server is ready, or `503` when the database ping fails. Not behind authentication, but the general rate limiter counts it, so a probe interval must stay inside `RATE_LIMIT_MAX` (default 600 per minute per IP).

```
GET /api/v1/version
```
Returns the application version, commit hash, and build time.

```
GET /api/v1/changelog
```
Returns recent release notes from GitHub Releases (feeds the in-app "What's new" dialog). Public, no auth. The source repo is configurable via `CHANGELOG_REPO`.

---

## Endpoint Catalog

Every route table in this section is generated from the endpoint declarations by
`make api-reference`, so it lists what the in-app catalog lists, in its groups. A
route's text is changed in its declaration (`internal/api/registry_*.go`, or
`endpointMeta` in `internal/api/handlers/api_docs.go` for one of the routes outside
the registry), never in its row; a guard test fails while a table is stale.

Paths are relative to `/api/v1`. **Permission** is what an operator grants:
`deferred` means the handler works it out from the request, which the description
explains, `self-service` that the route acts on the caller's own account only,
`public` that it needs no sign-in, `portal <permission>` that the caller must own or
have been added to the machine the path names, holding that portal permission (a
caller who is not a member of it, or any machine when the portal is off, gets the same
404), and `(filtered)` that what the caller may not see
is left out of the answer rather than the request refused. **Parameters** names what
a request sends outside the path, by where it goes, `?` marking an optional one; a
route outside the registry parses its own input (`not declared`). The in-app catalog
gives each parameter's type, bounds and description.

### Auth

<!-- BEGIN GENERATED ROUTES: Authentication -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| POST | `/auth/change-password` | self-service, interactive session only | body: `new_password` `old_password` | Change the caller's own password, proving the current one first, and revoke every session on the account, the caller's included, so each device signs in again. Refused for an account provisioned from LDAP or OIDC, refused with 401 for an account that has been deactivated, and refused with 403 for a request authenticated with an API key: changing a password takes an interactive login session. A wrong current password is answered 403 as well, not 401, because a 401 makes a client refresh its session and send the request again, which would count every wrong attempt twice. The current password can be tried only so often, here and at POST /auth/totp/setup, which asks for it too: five wrong ones within 60 minutes, on either route, lock the session out of both for 30 minutes, the fifth wrong one is itself the 429 that says so, and while it is locked every request, the right password included, answers 429 with a Retry-After header (in seconds) and changes nothing. The lock is those two routes' own: signing in and everything else carry on, and signing out of every device or ending a session does not lift it. A change that goes through clears the count, because the password the guesses were aimed at is gone; a correct current password whose change does not go through (the new password is refused as too weak, the database is unavailable) gives back only the one attempt it took, so the wrong guesses counted before it stay counted. Every wrong current password is also logged by the server. Each attempt is counted before its password is checked, so when the count cannot be kept (Redis cannot be reached) the request answers 503, the password is not checked and was NOT changed, and retrying is safe. The route is also capped at 15 requests a minute per client address, in the budget login uses. The change and the revoke are one transaction: both happen or neither does, and the change is conditional on the password that was proved still being the one in effect, so a request that races another change of the account, or whose account is removed meanwhile, changes nothing and answers 409. A 503 or 500 whose message says the password was NOT changed means just that, and retrying is safe. When the answer to the commit is lost the server reads the account back to find out whether it landed, waiting up to 5 seconds for a transaction the server is still finishing; only when that read fails, or a transaction the server is still holding outlasts the wait (a COMMIT that never reached the server, on a connection that went half-open and that the server has not yet noticed is dead), does the response say the change could not be confirmed, which means the new password may be in effect with every session signed out: sign in with the new password, and if it is refused the old one still stands. The database gets 15 seconds for the read of the account and the count of the attempt, and the same 15 seconds for the transaction, and the audit entry (which also clears the count after a change), the cleanup, the read that settles a lost commit and the give-back of an attempt by a request that changed nothing have up to 5 seconds each, and no request needs more than three of them: allow up to 45 seconds in all. |
| POST | `/auth/console-token` | deferred, interactive session only | body: `console_cluster_id` `node` `type` `silent?` `vmid?` | Mint a 60-second token locked to one console (/ws/console or /ws/vnc): a single cluster, node, guest and console type. Requires console:node, console:vm or console:container on THAT cluster depending on the type requested — deliberately not view:\*, which every built-in Viewer holds. Only an interactive session may mint one, and the console stays open only while that session does: a session that has ended gets 401, and an open console is closed with code 3000 once it ends. |
| POST | `/auth/login` | public | body: `email` `password` | Authenticate with an e-mail and password and receive an access token plus a refresh cookie. When the account has a second factor the response is a TOTP challenge instead. Every rejection is deliberately indistinguishable: wrong password, unknown address, disabled account and SSO-only account all answer the same way, after the same work. The one other 401 is for a CORRECT credential whose sessions were ended while the sign-in ran (a password change, a sign-out of all devices, a deactivation): it says to sign in again and issues nothing: no token, no cookie and no `login` audit entry (the refusal is recorded as `login_refused_superseded`). A database that could not complete the sign-in is a 503 or a 500 and says nothing about the credential. Ten failed sign-ins with one e-mail address within 15 minutes lock it for 15 minutes: every attempt meanwhile, the right password included, is answered 429 with a Retry-After header (in seconds), whether or not the address names an account. For a directory sign-in: 503 when the directory could not be reached, or did not answer the search or the bind (any bind answer but invalidCredentials, constraintViolation or unwillingToPerform), with nothing counted toward the lockout; 401 with nothing counted when the directory refused the entry itself (constraintViolation, unwillingToPerform), audited as login_failed with reason directory_refused; 403 "This sign-in does not match the directory entry your account is linked to. Contact an administrator." when the password was right but the entry's address names an account bound to another directory entry, audited as login_failed with reason identity_mismatch. |
| POST | `/auth/logout` | — | not declared | End the current session, including one whose refresh token a refresh has just replaced; 403 when the access token presented — expired or not, if this server signed it — or the API key belongs to another user than the session (nothing is revoked and the refresh cookie is left alone); 503 if the sign-out could not be confirmed (the session may still be active). The refresh cookie is cleared in every answer except that 403 and a request whose body refresh_token is not its cookie; a request with more than one refresh cookie always has it cleared |
| POST | `/auth/logout-all` | self-service, interactive session only | — | Revoke every session on the caller's own account — the "sign out everywhere" action — and clear the refresh cookie the request carries when it is the caller's to clear: when it names one of the caller's own sessions (the current token, or the one a refresh has just replaced) or no live session at all. A cookie that names another user's live session is left in the browser, and so is one whose session could not be looked up; the caller's sessions are revoked all the same. A request with more than one refresh cookie has it cleared without being looked at. The lookup has a deadline of its own, up to 5 seconds, and runs before the revoke begins, so a slow lookup never costs the revoke any of its time. If the database does not answer within 15 seconds of the revoke beginning — which is after the lookup, up to 5 seconds into the request — it answers 503, the sessions may still be active, and the cookie is left alone so the call can be repeated. Allow up to 30 seconds in all: the lookup, then the revoke, then the audit entry and the cleanup, which have up to 5 seconds each. Each session may make at most 5 calls a minute, from every address together: the next is answered 429 with a Retry-After header (in seconds), revokes nothing and leaves the refresh cookie in place. |
| GET | `/auth/me` | self-service, interactive session only | — | Return the caller's own profile: identity, role, auth source and whether a second factor is enrolled. |
| GET | `/auth/oidc/authorize` | public | — | Begin the OIDC login redirect: build the provider's authorization URL with state, nonce and PKCE, and return it for the browser to follow. Answers 404 when no configuration is enabled. |
| GET | `/auth/oidc/callback` | — | not declared | OIDC callback redirect target |
| POST | `/auth/oidc/token-exchange` | public | body: `code` | Trade the one-time code the OIDC callback redirected with for an access token and a refresh cookie. The code is consumed atomically, so a replay finds nothing. The session is created against the state of the account the callback read: a revoke-all of the account's sessions since then refuses the sign-in with a 401 that says to sign in again. The request must carry the cookie the callback set with the code (a nexara_oidc_exchange\_… cookie): a code no such cookie holds — one from another browser's sign-in — is refused with a 401, unspent. |
| POST | `/auth/password-reset` | public | body: `password` `token` | Set a new password on a portal customer account with a password-reset link's token: one transaction spends the link, sets the password and ends every session of the account. Answers 204 and issues no session; the person then signs in. Until the link is used the old password keeps working. 410 link_expired as for the check, and the link is left unspent when its account is no longer a customer account; 422 weak_password, with the policy's message, leaves the link unspent. |
| POST | `/auth/password-reset/check` | public | body: `token` | Read the address a password-reset link is for, without spending the link, so the page can show it. 410 link_expired for a link that is unknown, already used, expired or replaced by a newer one alike; for one whose account's credentials changed since it was sent (a password change or reset, a sign-out of all devices, a deactivation, an administrator's reset of its second factor); and for one whose account is no longer a portal customer account (it holds a role, is deactivated, or is no longer an owner or a person on a machine that is not detached). |
| POST | `/auth/password-reset/request` | public | body: `email` | Ask for a password-reset link (the sign-in page's Forgot your password?). Answers 202 and the same message for every address, before anything is looked up, so it never says whether the address has an account. Only a portal customer account the address names is emailed a link (as for POST /auth/password-reset), and only while the portal is on and its mail is set up. An account takes 5 such requests an hour and 10 a day; later ones are not acted on. A request for an account is audited under it as password_reset_requested, with the client's address and outcome issued or not_eligible; one for an address with no account writes nothing. |
| POST | `/auth/password-setup` | public | body: `password` `token` | Set the first password of an invited account with the link's token: one conditional statement spends the link and the password is set in the same transaction. Answers 204 and issues no session; the person then signs in. 410 link_expired for a link that is unknown, already used or expired alike; 422 weak_password, with the policy's message, leaves the link unspent. |
| POST | `/auth/password-setup/check` | public | body: `token` | Read the address a set-password link is for, without spending the link, so the page can show it. A POST, so a mail scanner that fetches the link spends nothing. 410 link_expired for a link that is unknown, already used or expired alike. |
| PUT | `/auth/profile` | self-service, interactive session only | body: `display_name` | Change the caller's own display name. Refused for an account provisioned from LDAP or OIDC, whose profile is owned by the identity provider. |
| POST | `/auth/refresh` | public | body: `refresh_token?` | Exchange a refresh token for a new access token and rotate the refresh token. The HttpOnly cookie is the delivery path browsers use; the body field is retained for API clients. A role change since the session was created forces a fresh login. A refresh token is single-use: of two refreshes presenting the same token one wins, and the other answers 409 with the error code refresh_superseded and leaves the cookie alone — retry once with the newest cookie, the one the winning refresh set, which a browser's cookie jar already holds or is about to (a refresh token is only ever delivered in Set-Cookie, never in a response body). A token that is unknown, older than that, revoked or expired answers 401 and the cookie is cleared, and so does a cookie token longer than 1024 characters, which is refused without being looked up (the body field is limited to the same length, and a longer one is a 400); a refresh the database could not complete answers 503 and changes nothing — except at its last step, the commit, whose outcome is then unconfirmed: the session may have been rotated although the client never received the new cookie. Allow up to 30 seconds in all: the database work that decides the answer gets 15 seconds, and each step that follows a refusal (the rollback of the refresh's transaction, the race check, the revoke of a refused account's session, the audit entry of a changed role) at up to 5 seconds each. |
| POST | `/auth/register` | — | not declared | Register a new user account. The first registration is anonymous and signs the new administrator in (access token plus refresh cookie); every later one needs a caller holding the instance-wide manage:user, creates a plain user and signs nobody in: 201 with the new account's record, no session, no token, no cookie. Such an account gets the global Viewer role, or none with rbac_role none (a portal customer, who needs none); rbac_role is viewer or none, and the first account is always the administrator |
| GET | `/auth/sessions` | self-service, interactive session only | — | List the caller's own active sessions with the device, address and last use of each, and a flag on the one this request came from. The refresh-token hash is never returned. Answers items and total, each with device, user agent, address and times. is_current marks the one whose refresh cookie the request carries, so a caller with no cookie sees none marked. |
| DELETE | `/auth/sessions/:id` | self-service, interactive session only | — | Revoke one of the caller's own sessions. Somebody else's id answers 404 rather than 403, so the endpoint cannot be used to probe which session ids exist; revoking the current session also clears the refresh cookie. Each session may make at most 30 calls a minute, from every address together: the next is answered 429 with a Retry-After header (in seconds), revokes nothing and leaves the refresh cookie in place. |
| GET | `/auth/setup-status` | public | — | Report whether this install has any user yet, so the login page can offer first-run setup. Returns a single boolean. |
| GET | `/auth/sso-status` | public | — | Report whether SSO is configured, and under what name, so the login page can render the provider button. Returns only a boolean and the display name — never the issuer or the client id. |
| POST | `/auth/ws-token` | self-service, interactive session only | — | Mint a 60-second token whose only valid use is upgrading the /ws hub. It exists so the long-lived access token never travels in a WebSocket URL; per-cluster authorization is applied at subscribe time, not here. Only an interactive session may mint one, and a session that has ended gets 401, as on every other route. An account holding no permission at all (a portal customer) gets 403: the portal does not use the event stream. |
| GET | `/ldap/configs` | `manage:user` | — | List the LDAP directory configurations. The bind password is never returned — each row carries only a bind_password_set flag. Listed oldest first; sign-in uses the oldest enabled one. |
| POST | `/ldap/configs` | `manage:user` | body: `search_base_dn` `server_url` `acknowledge_insecure_tls?` `bind_dn?` `bind_password?` `default_role_id?` `display_name_attribute?` `email_attribute?` `enabled?` `group_attribute?` `group_filter?` `group_role_mapping?` `group_search_base_dn?` `name?` `skip_tls_verify?` `start_tls?` `sync_interval_minutes?` `user_filter?` `username_attribute?` | Create an LDAP directory configuration. A config whose connection is unencrypted, or encrypted but unverified, is refused with a confirmation prompt until acknowledge_insecure_tls is sent: LDAP binds AS THE USER, so every interactive login puts that person's password on this connection. An ldap:// URL without StartTLS answers 422 insecure_ldap_transport_confirm_required until it is sent; a replace does the same. A user_filter or group_filter that is not a valid LDAP filter, with its placeholder filled in, answers 400 naming the field; a replace does the same. |
| GET | `/ldap/configs/:id` | `manage:user` | — | Get one LDAP directory configuration. The bind password is never returned. |
| PUT | `/ldap/configs/:id` | `manage:user` | body: `search_base_dn` `server_url` `acknowledge_insecure_tls?` `bind_dn?` `bind_password?` `default_role_id?` `display_name_attribute?` `email_attribute?` `enabled?` `group_attribute?` `group_filter?` `group_role_mapping?` `group_search_base_dn?` `name?` `skip_tls_verify?` `start_tls?` `sync_interval_minutes?` `user_filter?` `username_attribute?` | Replace an LDAP directory configuration. This is a FULL-BODY write: an omitted boolean is false, which is why turning start_tls off by omission is exactly what the insecure-transport confirmation catches. Omitting bind_password keeps the stored one, and moving server_url while a password is stored is refused outright. |
| DELETE | `/ldap/configs/:id` | `manage:user` | — | Delete an LDAP directory configuration. Accounts already provisioned from it are left in place. |
| POST | `/ldap/configs/:id/sync` | `manage:user` | body: `acknowledge_missing?` | Re-read every LDAP-sourced account from the directory: disable the ones a search found missing, re-enable the ones a sync had disabled that are back, refresh display names, and re-apply the group-to-role mapping. A failed search changes nothing. 409 while another sync of the config runs; 502 when the directory cannot be reached or bound to. 422 ldap_sync_too_many_missing, changing nothing, when most of the accounts searched for are missing (details.users_missing); repeating it with acknowledge_missing equal to that count deactivates them, and the audit row records the acknowledged count. Answers users_synced, users_disabled, users_re_enabled and users_skipped (a search that failed; such a user is left as they are). Only a search that found nobody disables a user; a user deactivated by hand is never re-enabled. The 422 applies when every account whose search answered is missing, or more than half (and at least three), and carries details.acknowledge_field "acknowledge_missing"; any other acknowledge_missing than the number this run finds missing answers the 422 again with the current count, and the audit row then records mass_miss_acknowledged and acknowledged_missing. The scheduled sync never acknowledges. No sync deactivates the caller or the last active holder of global manage:user: they are counted in users_kept_active (and in users_skipped), and kept_active in the audit row. Only accounts bound under this config, or under none, are synced; each account is searched with the name it last signed in with, else by its address when the user filter matches the email attribute against {{username}}; an account with neither is left as it is and counted in users_not_signed_in_since_upgrade. An entry found whose address is not the account's counts as missing, unless the account is bound to a directory entry (entryUUID or objectGUID): then only its own entry counts, found by its identifier when its name finds nobody or someone else, and an address the entry has changed moves the account to it (audited as ldap_entry_address_changed). An unbound account found by today's rule is bound to its entry. 409 ldap_sync_running, with details.lease_expires_at, while another sync of the config runs: a sync renews its six-minute lease before each account, so one that stopped blocks the next for six minutes at most. 422 unprocessable_entity, with nothing changed, when the stored user or group filter is not a valid LDAP filter, naming the field. sync_interval_minutes on the config schedules the sync; 0 is off. |
| POST | `/ldap/configs/:id/test` | `manage:user` | body: `test_username?` | Test a stored LDAP configuration: connect, bind, and — when test_username is given — search for that user and report their groups. Answers 200 with success=false rather than an error status, so the admin page can show the reason. With test_username, the message also says whether the entry carries entryUUID or objectGUID, which accounts are bound to. |
| POST | `/ldap/configs/probe` | `manage:user` | body: `server_url` `acknowledge_insecure_tls?` `bind_dn?` `bind_password?` `config_id?` `default_role_id?` `display_name_attribute?` `email_attribute?` `enabled?` `group_attribute?` `group_filter?` `group_role_mapping?` `group_search_base_dn?` `name?` `search_base_dn?` `skip_tls_verify?` `start_tls?` `sync_interval_minutes?` `test_username?` `user_filter?` `username_attribute?` | Test directory settings that are not saved: the body of a save, answered as POST /ldap/configs/:id/test is. config_id names the configuration being edited, whose stored bind password is used when bind_password is left out; with another server_url that is refused, as on a save, and a weaker connection than the stored one asks for acknowledge_insecure_tls. Stores nothing; a test that uses the stored password is audited as ldap_config_tested. |
| GET | `/oidc/configs` | `manage:user` | — | List the OIDC provider configurations. The client secret is never returned — each row carries only a client_secret_set flag. Listed oldest first; sign-in uses the oldest enabled one. Each row also carries linked_accounts, the number of accounts bound to an identity of its issuer. |
| POST | `/oidc/configs` | `manage:user` | body: `client_id` `issuer_url` `acknowledge_insecure_redirect?` `acknowledge_issuer_change?` `allow_private_address?` `allowed_domains?` `auto_provision?` `client_secret?` `default_role_id?` `display_name_claim?` `email_claim?` `enabled?` `group_role_mapping?` `groups_claim?` `name?` `redirect_uri?` `relaxed_step_up?` `scopes?` | Create an OIDC provider configuration. A plain-http callback on anything but loopback is refused with a confirmation prompt until acknowledge_insecure_redirect is sent: every login's authorization code rides back on that URL. An issuer on a private address is refused the same way until allow_private_address is sent. The refusals answer 422 insecure_oidc_redirect_confirm_required and 422 private_address_confirm_required, the latter with the address in details.ip; a loopback, link-local, unspecified or zoned issuer address is 400 either way. A replace answers the same, and keeps a stored confirmation while issuer_url stays the same. |
| GET | `/oidc/configs/:id` | `manage:user` | — | Get one OIDC provider configuration. The client secret is never returned. linked_accounts counts the accounts bound to an identity of its issuer. |
| PUT | `/oidc/configs/:id` | `manage:user` | body: `client_id` `issuer_url` `acknowledge_insecure_redirect?` `acknowledge_issuer_change?` `allow_private_address?` `allowed_domains?` `auto_provision?` `client_secret?` `default_role_id?` `display_name_claim?` `email_claim?` `enabled?` `group_role_mapping?` `groups_claim?` `name?` `redirect_uri?` `relaxed_step_up?` `scopes?` | Replace an OIDC provider configuration. Omitting client_secret keeps the stored one, and moving issuer_url while a secret is stored is refused outright. Moving issuer_url while accounts are linked to the current issuer answers 422 oidc_issuer_change_confirm_required, with details.linked_accounts, until acknowledge_issuer_change is sent: those accounts are refused at sign-in until their links are reset (DELETE /oidc/links). redirect_uri is re-validated only when it CHANGES, so a value predating the rule does not block unrelated edits. |
| DELETE | `/oidc/configs/:id` | `manage:user` | — | Delete an OIDC provider configuration. Accounts already provisioned from it are left in place. |
| POST | `/oidc/configs/:id/test` | `manage:user` | — | Fetch the provider's discovery document through the SSRF-safe client and report whether it answered, as success and message. It fails when the document does not parse or its authorization_endpoint is not an http(s) URL with a host. A pass adds auth_time_advertised: whether claims_supported lists auth_time (what the provider says, not proof). Answers 200 with success=false rather than an error status, so the admin page can show the reason — except for an issuer that now resolves to a private address the configuration has not confirmed, which answers 422 private_address_confirm_required. |
| POST | `/oidc/configs/probe` | `manage:user` | body: `issuer_url` `allow_private_address?` `config_id?` | Test an issuer that is not saved, answered as POST /oidc/configs/:id/test is. It reads the provider's public discovery document and sends no secret. An issuer on a private address answers 422 private_address_confirm_required until allow_private_address is sent; config_id names the configuration being edited, whose own confirmation counts while the issuer is the stored one. Stores nothing. |

<!-- END GENERATED ROUTES: Authentication -->

### Two-Factor Authentication

<!-- BEGIN GENERATED ROUTES: Two-Factor Authentication -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| DELETE | `/auth/totp` | self-service, interactive session only | body: `code?` `recovery_code?` | Disable the caller's own second factor. Requires a current code or a recovery code, so a stolen access token alone cannot remove it. Codes count in a cooldown of the caller's session, apart from login's second step (429 with a Retry-After header while it lasts): five wrong ones in 10 minutes lock it; a code that cannot be counted (Redis cannot be reached) is answered 503 and not checked, and so is one that cannot be looked up or marked used, with nothing changed. A code already used, to sign in for example, is refused. A wrong or used code is a 403; the lock is audited as totp_locked. |
| POST | `/auth/totp/recovery-codes/regenerate` | self-service, interactive session only | body: `code` | Replace the caller's own recovery codes, which invalidates every previous one. Requires a current authenticator code — a recovery code is deliberately not accepted here. The code counts in the session's cooldown as on DELETE /auth/totp, with the same 429 and 503. |
| POST | `/auth/totp/setup` | self-service, interactive session only | body: `current_password?` | Begin enrolling the caller's own second factor: returns the secret and its otpauth:// URL. Nothing is stored on the account until the enrollment is confirmed. The caller proves it is the account's owner first. An account that signs in with a Nexara password sends the current one (400 without one): a wrong one is answered 403, and the attempts count in the same limit as POST /auth/change-password — five wrong ones within 60 minutes, on either route, lock the session out of both for 30 minutes, and while the lock lasts every request with a password is answered 429 with a Retry-After header (in seconds); a right one gives back the attempt it took, and when the attempt cannot be counted (Redis cannot be reached) the answer is 503 and nothing is checked. The route is also capped at 15 requests a minute per client address, in the budget login uses. An LDAP account sends its directory password instead, checked by a bind as its own directory entry and counted in its sign-in lockout: 403 when wrong, 429 while sign-in is locked (the wrong password that uses up the limit locks sign-in too), 503 when the attempt cannot be counted or the directory cannot be reached. An account that signs in through single sign-on has no password: it first confirms a fresh sign-in at its identity provider (POST /auth/totp/setup/sso-step-up), and this route uses that confirmation up; without one it is 403. An account of any other source is refused 403. |
| POST | `/auth/totp/setup/sso-step-up` | self-service, interactive session only | — | Begin the confirmation a single sign-on account gives before POST /auth/totp/setup: returns, as redirect_url, the identity provider's URL to send the browser to, which asks the user to sign in again (prompt=login, max_age=0). The provider's answer comes back to the SSO callback, which signs nobody in: it checks that the ID token is for this account, carries an auth_time from the last 5 minutes, and came back in the browser that began it, records a proof for this session that is good for 5 minutes and one setup, and redirects to the Security page. 403 for an account that does not sign in through single sign-on, 409 when 2FA is already on, 404 when no OIDC configuration is enabled. |
| POST | `/auth/totp/setup/verify` | self-service, interactive session only | body: `code` | Confirm the caller's own enrollment with a code from the authenticator, and receive the recovery codes. They are shown once; only their hashes are kept. |
| GET | `/auth/totp/status` | self-service, interactive session only | — | Report whether the caller has a second factor enrolled, and how many recovery codes are left. |
| POST | `/auth/totp/verify-login` | public | body: `totp_pending_token` `code?` `recovery_code?` | Complete a two-step login with a TOTP code or a recovery code. The pending token comes from the login response; it survives a typo but self-destructs after five attempts, and a per-user cooldown catches an attacker cycling fresh tokens: one for authenticator codes and one for recovery codes, so a lock on one leaves the other usable. The session is created against the state of the account the password step saw: if its sessions were ended in between (a password change, a sign-out of all devices, a deactivation and reactivation) the token is refused before the code is looked at, as an expired token (401), spending no recovery code and counting no failure; a change that lands after the code was checked is a 401 that says to sign in again. Either way nothing is issued and the pending token is spent. 429 with a Retry-After header (in seconds) while the account's codes are locked; 503 when the attempt cannot be counted, and the code is not checked, or when the code cannot be looked up or marked used, which counts no attempt. An authenticator code is accepted once, on any of these routes: used again it is a 401 that says to wait for the next one, and counts as a wrong code. Each wrong code is audited as login_failed, and the lock as login_locked. |
| DELETE | `/users/:id/totp` | `manage:user` | — | Clear another user's 2FA enrollment, for the operator who has to get a locked-out colleague back in. A caller cannot reset their OWN this way — that is the self-service disable, which requires a code. Every session of the user ends in the same transaction, and a sign-in waiting at its second step is refused (401 at POST /auth/totp/verify-login); 503 or 500 when the sessions cannot be ended, and nothing is changed. The user's API keys are left as they are. |

<!-- END GENERATED ROUTES: Two-Factor Authentication -->

### Clusters

<!-- BEGIN GENERATED ROUTES: Clusters -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters` | `view:cluster` (filtered) | — | List the clusters the caller can see, each with its computed status, PVE version and current infrastructure-health issues, so the shell can surface them app-wide without a live call per cluster. |
| POST | `/clusters` | `manage:cluster` | body: `api_url` `name` `allow_private_address?` `bootstrap?` `sync_interval_seconds?` `tls_fingerprint?` `token_id?` `token_secret?` | Add a Proxmox cluster, with a pasted API token or a bootstrap block Nexara mints one from. The credential is resolved BEFORE the row is written, so a failed mint leaves no half-configured cluster, and connectivity is tested before the response. |
| POST | `/clusters/:cluster_id/bulk-action/guest/migrate` | `execute:vm` or `execute:container` | body: `target` `max_workers?` `online?` `vms?` `with_local_disks?` | Migrate the guests of the cluster to one node, in the one worker Proxmox's datacenter Bulk Migrate runs. A guest already on the target is skipped. There is no HA or DRS placement. It acts on the guests vms names, or on every guest of the cluster without. The caller needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not list), because the token Nexara connects with could act on any of them. The answer is the worker's task; it ends in error when a guest failed, and its log says which. Needs Proxmox VE 9.0.13 or newer on every node. max_workers is how many guests are handled at once (1 to 64) on every release; Nexara spells it for the oldest node, and refuses it when a node on 9.1.2, which ignores the older spelling, shares the cluster with an older node or one whose version is not known. Without vms the caller also needs manage:node, as the node's calls do. |
| POST | `/clusters/:cluster_id/bulk-action/guest/shutdown` | `execute:vm` or `execute:container` | body: `force_stop?` `max_workers?` `timeout?` `vms?` | Shut down the guests of the cluster, in the one worker Proxmox's datacenter Bulk Shutdown runs. It acts on the guests vms names, or on every guest of the cluster without. The caller needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not list), because the token Nexara connects with could act on any of them. The answer is the worker's task; it ends in error when a guest failed, and its log says which. Needs Proxmox VE 9.0.13 or newer on every node. max_workers is how many guests are handled at once (1 to 64) on every release; Nexara spells it for the oldest node, and refuses it when a node on 9.1.2, which ignores the older spelling, shares the cluster with an older node or one whose version is not known. Without vms the caller also needs manage:node, as the node's calls do. |
| POST | `/clusters/:cluster_id/bulk-action/guest/start` | `execute:vm` or `execute:container` | body: `max_workers?` `timeout?` `vms?` | Start or resume the guests of the cluster, in the one worker Proxmox's datacenter Bulk Start runs. Guests are handled in their start order; those Proxmox keeps under HA are left to HA unless vms names them. It acts on the guests vms names, or on every guest of the cluster without. The caller needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not list), because the token Nexara connects with could act on any of them. The answer is the worker's task; it ends in error when a guest failed, and its log says which. Needs Proxmox VE 9.0.13 or newer on every node. max_workers is how many guests are handled at once (1 to 64) on every release; Nexara spells it for the oldest node, and refuses it when a node on 9.1.2, which ignores the older spelling, shares the cluster with an older node or one whose version is not known. Without vms the caller also needs manage:node, as the node's calls do. |
| POST | `/clusters/:cluster_id/bulk-action/guest/suspend` | `execute:vm` or `execute:container` | body: `max_workers?` `statestorage?` `to_disk?` `vms?` | Suspend the VMs of the cluster, in the one worker Proxmox's datacenter Bulk Suspend runs; containers are skipped, as are VMs that are not running. Without to_disk, suspend only pauses the VMs in RAM (Proxmox's window sends no to_disk). It acts on the guests vms names, or on every guest of the cluster without. The caller needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not list), because the token Nexara connects with could act on any of them. The answer is the worker's task; it ends in error when a guest failed, and its log says which. Needs Proxmox VE 9.0.13 or newer on every node. max_workers is how many guests are handled at once (1 to 64) on every release; Nexara spells it for the oldest node, and refuses it when a node on 9.1.2, which ignores the older spelling, shares the cluster with an older node or one whose version is not known. Without vms the caller also needs manage:node, as the node's calls do. |
| GET | `/clusters/:cluster_id/config` | `view:cluster` | — | Read the cluster's corosync configuration. |
| GET | `/clusters/:cluster_id/config/join` | `view:cluster` | — | Read what a node needs to join this cluster, including its fingerprints: nodelist (each node with pve_addr, pve_fp and its link addresses ring0_addr to ring7_addr), preferred_node (the node a new one joins through), totem, config_digest and, from Proxmox VE 9.3, pve-version, the newest pve-manager of the nodes. There is no cluster-wide fingerprint. |
| GET | `/clusters/:cluster_id/config/nodes` | `view:cluster` | — | List the cluster's corosync nodes with their node ID, vote weights, PVE address and ring addresses (ring0_addr to ring7_addr). |
| GET | `/clusters/:cluster_id/config/qdevice` | `view:cluster` | — | Read the QDevice's status: State, QNetd host, Algorithm, Tie-breaker, Model, Echo reply and Last poll call, as snake_case keys. An empty object where no QDevice is configured. |
| GET | `/clusters/:cluster_id/config/totem` | `view:cluster` | — | Read the corosync totem settings as Proxmox returns them: cluster_name, config_version, interface, ip_version, secauth and version. Empty or null when the node is not in a cluster. |
| GET | `/clusters/:cluster_id/description` | `manage:cluster` | — | Read the cluster's free-text description (the datacenter's notes). Needs manage:cluster: notes often hold credentials. |
| PUT | `/clusters/:cluster_id/description` | `manage:cluster` | body: `description?` | Change the cluster's free-text description. |
| GET | `/clusters/:cluster_id/dir-mappings` | `view:cluster` | — | List the cluster's directory mappings, each checked on every node one of its entries names: node_checks holds what Proxmox reported running the check on that node — an empty list is a clean check — and unchecked says why a node was not checked (offline, not answering, not a node of this cluster, the checks' 20 seconds ran out, or the node list could not be read). digest is the whole directory.cfg's: an update sends it back, so it conflicts when any directory mapping changed since. Proxmox lists only the mappings the cluster's token holds a Mapping privilege on. |
| POST | `/clusters/:cluster_id/dir-mappings` | `manage:cluster` | body: `mapping_id` `node` `path` `description?` | Create a directory mapping with one node entry, so a VM's virtiofs device can share that node's directory as dirid=\<mapping_id\>. The path must be absolute and clean, not / and not in or under a system directory (/etc, /usr, /bin, /sbin, /lib, /lib64, /root, /boot, /proc, /sys, /dev, /run, /var, /home), because the guest is given the whole directory; it cannot hold any of ; , = ( ). Proxmox checks that it exists only on the node it answers from. Needs the token to hold Mapping.Modify; Nexara gates it on manage:cluster. |
| PUT | `/clusters/:cluster_id/dir-mappings/:mapping_id` | `manage:cluster` | body: `digest` `map` `description?` | Replace a directory mapping's node entries, and optionally its description. map is the WHOLE list — Proxmox replaces the mapping's entries with it — with at most one entry per node; each is node=\<node\>,path=\<absolute path\>. A node must belong to the cluster, and a path is held to the create's rules unless the mapping already holds that very entry. To remove the last entry, delete the mapping. digest is the listing's: the update is refused with 409 when any directory mapping changed since, and with 404 only when the digest is current and no mapping has that id. Needs the token to hold Mapping.Modify; Nexara gates it on manage:cluster. |
| DELETE | `/clusters/:cluster_id/dir-mappings/:mapping_id` | `manage:cluster` | query: `digest?` | Delete a directory mapping. Like Proxmox's own delete it succeeds whether or not the mapping exists, and it does not check the VMs that use it: such a VM will not start until a mapping of that name exists again. With digest — the listing's — it is refused with 409 when any directory mapping changed since; Proxmox's delete takes no digest, so Nexara compares it against its own read just before the delete. The audit entry keeps the mapping's entries. Needs the token to hold Mapping.Modify; Nexara gates it on manage:cluster. |
| GET | `/clusters/:cluster_id/log` | `manage:node` | query: `max?` | Read the cluster log, Proxmox's clog: task starts and ends of every node, sign-in failures, HA and replication messages, newest first, each with time, priority (pri, 3 and below an error), tag, pid, node, user and msg. Proxmox shows every entry only to a token with Sys.Syslog on /, and otherwise just the token's own. Nexara asks manage:node for it. |
| GET | `/clusters/:cluster_id/options` | `view:cluster` | — | Read the cluster's datacenter options as Proxmox stores them; without manage:cluster, http_proxy has its credentials masked (the userinfo before its last @ becomes (set)@, keeping the scheme) and the notes (description) are left out. replication, u2f, webauthn and token-policy are objects of text values (a flag as "1" or "0"), consent-text (base64) and location are text as Proxmox stores them, and allowed-tags lists the tags the cluster's token may set. |
| PUT | `/clusters/:cluster_id/options` | `manage:cluster` | body: `bwlimit?` `consent-text?` `console?` `crs?` `delete?` `description?` `email_from?` `fencing?` `ha?` `http_proxy?` `keyboard?` `language?` `location?` `mac_prefix?` `max_workers?` `migration?` `next-id?` `registered-tags?` `replication?` `tag-style?` `token-policy?` `u2f?` `user-tag-access?` `webauthn?` | Change the cluster's datacenter options. Every parameter is optional; the ones omitted are left as they are, and a property is cleared by naming it in delete rather than by sending it empty. migration_type, which Proxmox does not have, is refused with 400 before anything is sent. The audit row names the options set and cleared, never their values. |
| GET | `/clusters/:cluster_id/pci-mappings` | `view:cluster` | — | List the cluster's PCI resource mappings, each checked on every node one of its entries names: node_checks holds what Proxmox reported running the check on that node — an empty list is a clean check, a warning or an error says why the mapping would not work there, and one failing entry stops every VM using the mapping from starting on that node, its other entries there included — and unchecked says why a node was not checked (offline, not answering, not a node of this cluster, the mappings changed during the check, the checks' 20 seconds ran out, or the cluster's node list could not be read — then no node is checked). Every node an entry names is in exactly one of the two. A node may have several entries: a VM starting there takes the first device not in use. mdev and live_migration_capable are the mapping's two flags. unreadable_entries holds, for each entry Nexara cannot read the way Proxmox does, why: an update cannot keep such an entry, so while one is there the mapping can only lose it or be deleted. digest is the whole pci.cfg's, from the same read as the entries: an update sends it back, so it conflicts when any PCI mapping changed since. Proxmox lists only the mappings the cluster's token holds a Mapping privilege on. |
| POST | `/clusters/:cluster_id/pci-mappings` | `manage:cluster` | body: `mapping_id` `node` `path` `description?` `live_migration_capable?` `mdev?` | Create a PCI resource mapping with one node entry, so a VM can pass that node's device through as mapping=\<mapping_id\>. Only the node and the device's address are taken from the request: the entry's device and subsystem ids, its IOMMU group and, unless mdev is sent, the mapping's mediated-device flag are copied from the node's own report of the device, because Proxmox refuses to start a VM whose device does not match its mapping exactly. An address without the function maps the whole device, every function passed through as one. The mapping may name any device the node reports, its own disk and network controllers included: a VM starting with it takes the device, and every other device in its IOMMU group but PCI-to-PCI bridges, away from the node, and anyone with manage:vm can attach the mapping to a VM. Needs the token to hold Mapping.Modify, which Proxmox's Administrator role has and PVEAdmin does not; Nexara gates it on manage:cluster. |
| PUT | `/clusters/:cluster_id/pci-mappings/:mapping_id` | `manage:cluster` | body: `digest` `map` `add_node?` `add_path?` `description?` `live_migration_capable?` `mdev?` `replace?` | Change a PCI mapping's node entries — keep some, add one node's device, or replace one entry with it — and optionally its description. map lists every entry the mapping keeps, each exactly as the listing returns it, at least one; any other string is refused, and so is an entry listed in unreadable_entries. A kept entry is written back saying what it said, re-spelled as Nexara writes every entry — its description first, the other keys sorted, ids in lowercase, the group a plain number — which also repairs an id or group Proxmox would refuse for its spelling. add_node with add_path adds that node's device, the entry built from the node's own report of it — device and subsystem ids and IOMMU group, which Proxmox compares with the device when a VM starts — and refused when the node's entries already name it, as a whole or as one of its functions. With replace, an entry of map on add_node, the new entry takes that one's place and keeps its entry description; the same device again brings the entry's ids and group up to date. The mapping's mdev flag must match every entry's device: while other entries remain, a device that does not is refused; as the only entry, the device sets the flag unless mdev is sent, which then wins (as on create; a VM start refuses a mismatch). add_node is checked first, 404 when it is not a node of the cluster. digest is the listing's: then the update is refused with 409 when any PCI mapping changed since, before any device is read, and with 404 when no mapping has that id — whatever the digest, when the cluster has no PCI mapping at all. Needs the token to hold Mapping.Modify; Nexara gates it on manage:cluster. |
| DELETE | `/clusters/:cluster_id/pci-mappings/:mapping_id` | `manage:cluster` | query: `digest?` | Delete a PCI mapping. Like Proxmox's own delete it succeeds whether or not the mapping exists, and it does not check the VMs that use it: such a VM will not start until a mapping of that name exists again, so read …/usage first. With digest — the listing's — it is refused with 409 when any PCI mapping changed since; Proxmox's delete takes no digest, so Nexara compares it against its own read just before the delete. The audit entry keeps the mapping's entries and flags. Needs the token to hold Mapping.Modify; Nexara gates it on manage:cluster. |
| GET | `/clusters/:cluster_id/pci-mappings/:mapping_id/usage` | `view:vm` | — | Which VMs pass this PCI mapping through — a hostpciN of mapping=\<mapping_id\> — read from each VM's current configuration (pending changes included; snapshots are not read). A VM whose configuration could not be read — its node is not online, the read failed, or the scan ran out of its 30 seconds — is listed under unchecked with the reason, and may use the mapping too. Only the VMs the cluster's API token can see are read. Containers are not read: they cannot use a PCI mapping. The USB usage check's limits apply to the two together: 10 a minute per user, two running at once per cluster — another gets 429 — and one at once per user, a newer check replacing the older, which answers 409. |
| GET | `/clusters/:cluster_id/qemu/cpu-flags` | `view:cluster` | query: `accel?` `arch?` | List every CPU flag QEMU/KVM understands, the set a custom CPU model may name, with the nodes that support each (Proxmox VE 9.1.15). arch defaults to the host's, accel to kvm. |
| GET | `/clusters/:cluster_id/qemu/custom-cpu-models` | `view:cluster` | — | List the cluster's custom CPU models (Proxmox VE 9.1.15): the models the token holds a Mapping privilege on, each with the properties it sets. digest is the whole file's; an update sends it back. 501 when the node Proxmox is asked on is older. |
| POST | `/clusters/:cluster_id/qemu/custom-cpu-models` | `manage:cluster` | body: `cputype` `flags?` `guest-phys-bits?` `hidden?` `hv-vendor-id?` `level?` `phys-bits?` `reported-model?` | Create a custom CPU model, which a VM names as cputype custom-\<name\>. reported-model is required; the other properties are sent only when given. 409 when the name is taken. Needs the token to hold Mapping.Modify on /mapping/cpu; Nexara gates it on manage:cluster. |
| PUT | `/clusters/:cluster_id/qemu/custom-cpu-models/:cputype` | `manage:cluster` | body: `digest` `delete?` `flags?` `guest-phys-bits?` `hidden?` `hv-vendor-id?` `level?` `phys-bits?` `reported-model?` | Change a custom CPU model: only the properties sent are written, and delete names properties to remove (hidden, hv-vendor-id, flags, guest-phys-bits, phys-bits, level); a property both sent and in delete is refused with 400, and so is deleting reported-model. digest is the listing's: 409 when any custom model changed since, 404 when no model has that name. VMs using the model pick the change up at their next start. Needs Mapping.Modify on the model; Nexara gates it on manage:cluster. |
| DELETE | `/clusters/:cluster_id/qemu/custom-cpu-models/:cputype` | `manage:cluster` | — | Delete a custom CPU model. Proxmox does not check the VMs that use it: such a VM will not start until a model of that name exists again. 404 when no model has that name. Needs Mapping.Modify on the model; Nexara gates it on manage:cluster. |
| GET | `/clusters/:cluster_id/tags` | `view:cluster` | — | Read the cluster's registered tags, tag access policy and tag style. |
| PUT | `/clusters/:cluster_id/tags` | `manage:cluster` | body: `delete?` `registered_tags?` `tag_style?` `user_tag_access?` | Change the cluster's tag settings. Every parameter is optional; the ones omitted are left as they are. |
| GET | `/clusters/:cluster_id/usb-mappings` | `view:cluster` | — | List the cluster's USB resource mappings, each checked on every node one of its entries names: node_checks holds what Proxmox reported running the check on that node — an empty list is a clean check, a warning or an error says why the mapping would not work there — and unchecked says why a node was not checked (offline, not answering, not a node of this cluster, the mappings changed during the check, the checks' 20 seconds ran out, or the cluster's node list could not be read — then no node is checked). Every node an entry names is in exactly one of the two. digest is the whole usb.cfg's, from the same read as the entries: an update sends it back, so it conflicts when any USB mapping changed since. Proxmox lists only the mappings the cluster's token holds a Mapping privilege on. |
| POST | `/clusters/:cluster_id/usb-mappings` | `manage:cluster` | body: `device_id` `mapping_id` `node` `description?` `path?` | Create a USB resource mapping with one node entry, so a VM can pass that node's device through as mapping=\<mapping_id\>. Without a path the mapping follows the device to any port; with one it is tied to the device on that port, and Proxmox refuses to start the VM if a device with another id is there. Proxmox also refuses to start a VM whose mapped device is missing. Needs the token to hold Mapping.Modify, which Proxmox's Administrator role has and PVEAdmin does not; Nexara gates it on manage:cluster. |
| PUT | `/clusters/:cluster_id/usb-mappings/:mapping_id` | `manage:cluster` | body: `digest` `map` `description?` | Replace a USB mapping's node entries, and optionally its description. map is the WHOLE list — Proxmox replaces the mapping's entries with it — with at most one entry per node: Proxmox's API would store two, but qemu-server refuses to start a VM using the mapping on that node. Each entry is node=\<node\>,id=\<vendor:product\>\[,path=\<bus-port\>\]\[,description=\<text\>\] and is stored with its id in lowercase, which is what Proxmox compares against the device when a VM starts. To remove the last entry, delete the mapping. digest is the listing's; the update is refused with 409 when any USB mapping changed since — this one being deleted included — and with 404 only when the digest is current and no mapping has that id. Needs the token to hold Mapping.Modify; Nexara gates it on manage:cluster. |
| DELETE | `/clusters/:cluster_id/usb-mappings/:mapping_id` | `manage:cluster` | query: `digest?` | Delete a USB mapping. Like Proxmox's own delete it succeeds whether or not the mapping exists, and it does not check the VMs that use it: such a VM will not start until a mapping of that name exists again, so read …/usage first. With digest — the listing's — it is refused with 409 when any USB mapping changed since; Proxmox's delete takes no digest, so Nexara compares it against its own read just before the delete. The audit entry keeps the mapping's entries. Needs the token to hold Mapping.Modify; Nexara gates it on manage:cluster. |
| GET | `/clusters/:cluster_id/usb-mappings/:mapping_id/usage` | `view:vm` | — | Which VMs pass this USB mapping through — a usbN of mapping=\<mapping_id\> — read from each VM's current configuration (pending changes included; snapshots are not read). A VM whose configuration could not be read — its node is not online, the read failed, or the scan ran out of its 30 seconds — is listed under unchecked with the reason, and may use the mapping too. Only the VMs the cluster's API token can see are read. Containers are not read: they cannot use a USB mapping. Each call reads every VM, so it is limited — together with the PCI usage check — to 10 a minute per user and two running at once per cluster — another gets 429 — and one running at once per user: a user's newer check replaces the older one, which answers 409. |
| GET | `/clusters/:id` | `view:cluster` | — | Get one cluster, with its computed status and current infrastructure-health issues. pve_cluster_id (here and in the list) is Proxmox VE 9.3's random cluster ID (cluster-id on Proxmox's /cluster/status), empty until the collector has read one; a reading without one keeps the stored one. It is shown, not used to tell clusters apart. |
| PUT | `/clusters/:id` | `manage:cluster` | body: `acknowledge_ssh_trust_reset?` `allow_private_address?` `api_url?` `is_active?` `name?` `sync_interval_seconds?` `tls_fingerprint?` `token_id?` `token_secret?` | Update a cluster. Every field is optional and omitting one leaves it alone. Moving api_url, or changing tls_fingerprint, refuses to re-point the STORED token at a new address or certificate unless the secret is re-supplied; moving api_url also clears the cluster's SSH credential and every pinned host key — which needs acknowledge_ssh_trust_reset, and is refused outright while a rolling update is running or its cleanup is still pending. |
| DELETE | `/clusters/:id` | `delete:cluster` | query: `confirm` `revoke_pve_credentials?` | Remove a cluster from Nexara, optionally revoking the Proxmox-side credential Nexara minted for it. The request must carry confirm set to the cluster's current name, exactly. Without it the request is refused with 400; with any other value it is refused with 400, or with the 409 or 403 below when one of those applies first; either way nothing is deleted or revoked. The delete is refused with 409 while a rolling update is running, and revoking additionally requires GLOBAL manage:cluster (403 without it) — minting the credential needed that, so removing it asks for the same. A wrong confirm and the 409 are audited as cluster_delete_refused with reason confirm_mismatch or rolling_update_active, never the value sent. The cluster's audit entries are kept, still carrying its id and labelled name (removed); only a holder of global view:audit reads them. The role assignments scoped to the cluster are deleted with it, in the same statement, and the permission cache of the users who held them is cleared. |
| POST | `/clusters/:id/accept-cluster-name` | `manage:cluster` | body: `cluster_name` | Accept the corosync cluster name the cluster's API URL answers with now, after a deliberate rename or a move to another cluster. Until then (the cluster_name_changed issue) Nexara removes no node row from the cluster; after it, the rows the accepted cluster does not list are removed after two passes, even when it shares no node name with them. Audited as cluster_name_accepted. 409 when that name is not the one reported now. The cluster_name_changed issue in the clusters API carries the two names as recorded_name and reported_name; send reported_name as cluster_name. |
| POST | `/clusters/:id/verify-certificate` | `manage:cluster` | — | Re-pin the cluster to the certificate its configured endpoint serves now, after corroborating it against what the cluster itself reports for that node. The two must agree: a mismatch is the signature of an interception and is refused rather than resolved. A re-pin is audited (tls_fingerprint_verified); a refusal is not. Answers fingerprint, updated and message; 409 on a mismatch, when nothing was observed to compare, or when api_url changed meanwhile; 502 when the endpoint is unreachable. Limited to 30 a minute per client IP. |
| POST | `/clusters/fetch-fingerprint` | `manage:cluster` or `manage:pbs` or `manage:veeam` | body: `api_url` `allow_private_address?` | Open a TLS connection to a host and return its leaf certificate's SHA-256 fingerprint, plus self_signed: whether a client that pins no fingerprint would refuse it for this host, by the system's CAs, the imported ones and the host name. Step 1 of the cluster, PBS and Veeam add-flows, so manage on ANY of those three opens it; it returns a certificate, never a secret. |

<!-- END GENERATED ROUTES: Clusters -->

#### Onboarding a cluster without a pre-made token

`POST /clusters` takes either `token_id` + `token_secret`, or a `bootstrap`
block — never both. With `bootstrap`, Nexara signs in once with the supplied
password and creates the credential itself:

```json
{
  "name": "Production",
  "api_url": "https://pve.example.com:8006",
  "tls_fingerprint": "AB:CD:…",
  "bootstrap": {
    "username": "root@pam",
    "password": "…",
    "otp": "123456",
    "user_id": "nexara@pve",
    "token_name": "nexara"
  }
}
```

`otp` is needed only when the account has two-factor authentication enabled:
its authenticator app's current code, or `recovery:` and a recovery key, which
the login uses up. Nexara answers Proxmox's challenge with it as Proxmox's own
login does: it signs in with the password, and when Proxmox asks for a second
factor, sends the challenge back with `otp` in its typed form, a bare code as
`totp:<code>` and one that starts with `totp:`, `recovery:` or `yubico:` as
typed. Hardware factors (WebAuthn/U2F) need a browser ceremony and cannot be
used here.
`user_id` and `token_name` default to `nexara@pve` and `nexara`; `user_id` may
not name a `@pam` account, since that realm maps to real shell users on the
node. `username` (the account you log in AS) is unrestricted — `root@pam` is
the normal answer.

The password is spent on a single `POST /access/ticket` and never stored. What
Nexara keeps is the minted token's ciphertext; **the secret is never returned to
the client** — folding the mint into the create call means it crosses the wire
zero times. The response carries a `bootstrap` summary of what was created:

```json
{
  "cluster": { "…": "…", "credential_source": "bootstrap" },
  "connectivity": { "reachable": true, "message": "…" },
  "bootstrap": {
    "token_id": "nexara@pve!nexara",
    "steps": [
      { "step": "user",   "status": "created",  "detail": "nexara@pve" },
      { "step": "acl",    "status": "created",  "detail": "Administrator on /" },
      { "step": "token",  "status": "created",  "detail": "nexara@pve!nexara" },
      { "step": "verify", "status": "verified", "detail": "authenticated with the new token" }
    ]
  }
}
```

The flow is forward-idempotent: a rerun after a partial failure adopts whatever
already exists (`"status": "existed"`). The user is created **without a
password**, which is what makes every half-finished state inert.

Under a datacenter `token-policy` (Proxmox VE 9.2.31), read from
`GET /cluster/options` before anything is created, the token is minted to pass
it. With `require-privilege-separation` it is privilege-separated and gets its
own `Administrator` grant on `/`, reported as a second `acl` step
(`"Administrator on / for nexara@pve!nexara"`). With `max-lifetime` it expires
10 minutes inside that lifetime, or Proxmox sets the full lifetime itself under
`default-to-max-lifetime`; with `require-expiry` alone it expires in 365 days.
The summary then carries `token_expires_at` (RFC 3339).

For any cluster whose token has an expiry, onboarded or pasted, the clusters API
reports a `token_expiry` issue (`warn` with fewer than 14 days left, `err` once
expired). The collector reads the token's own entry at most once an hour; a
token that may not read it reports nothing.

Objects created by a run that then fails are rolled back — and only those, never
an adopted pre-existing user or grant. Whatever the rollback cannot remove is
recorded in a `cluster_bootstrap_failed` audit row naming it, so a failed
onboarding is never silent even though no cluster row exists to attach it to.

Failures specific to the supplied Proxmox credential answer **422**, not 401 —
a 401 would be indistinguishable from an expired Nexara session, and clients
that refresh-and-replay on 401 would double every login attempt against the
hypervisor:

| `error` | Status | Meaning |
|---------|--------|---------|
| `tfa_required` | 422 | The account needs a one-time code; resubmit with `otp` |
| `bootstrap_auth_failed` | 422 | Wrong username or password |
| `bootstrap_forbidden` | 422 | The account cannot create users or tokens |
| `token_exists` | 409 | That token name is taken. Nexara never auto-suffixes — each auto-named retry would leave another live `privsep=0` Administrator credential nobody holds |

Deleting the cluster with `?revoke_pve_credentials=1` removes the PVE objects
Nexara created, and only those: `credential_source` must be `bootstrap`, and
each object is revoked only if Nexara recorded creating it. A pasted-in token is
never touched.

Four further constraints:

- **It needs global `manage:cluster`**, not just the `delete:cluster` that the
  deletion itself requires. Minting the credential took global `manage:cluster`;
  removing it from a live hypervisor is the same class of act, and
  `delete:cluster` can be granted scoped to one cluster.
- **Nothing on the account is touched while another cluster in Nexara still uses
  it.** If a second cluster row authenticates as the same PVE user on the same
  host, only this cluster's own token is removed. Revoking the shared
  `Administrator` grant would de-privilege that cluster's `privsep=0` token —
  leaving it listed and healthy-looking in Nexara while unable to reach Proxmox
  at all.
- **The user is never cascade-deleted while it owns another API token.**
  `DELETE /access/users` takes every token and ACL entry with it, so if the
  account holds anything Nexara did not mint for this cluster — the same host
  onboarded twice, or a token added by hand — only this cluster's own grant and
  token are removed. If the token list cannot be read, it fails closed the same
  way.
- **Revocation runs after the cluster row is deleted**, so a failed deletion
  cannot leave a cluster present in Nexara whose credential is already gone.

Revocation is best-effort — an unreachable cluster still deletes, and what was
left behind is recorded in the audit row.

`PUT /clusters/:id` clears the provenance columns when `api_url` or `token_id`
changes: those fields describe objects on the target the cluster used to have,
and acting on them against a new host would delete something Nexara never
created. Rotating only `token_secret` is a regenerate, not a re-point, and
leaves provenance intact.

### Nodes

> `:node` is the Proxmox node *name* (e.g. `pve-01`); `:node_id` is Nexara's own
> node UUID, as returned in the `id` field of `GET /clusters/:id/nodes`. They
> are not interchangeable — a route taking `:node_id` rejects a node name with
> `400 node_id: expected a UUID such as …`.
>
> A node name is held to Proxmox's own format: letters, digits and dash,
> starting and ending with a letter or digit, up to 63 characters. Anything
> else, an address or a dotted host name included, answers `400` before
> anything is looked up or sent to Proxmox.
>
> A node name must be one of the cluster's nodes, not only well formed. Every
> route that takes one — in its URL as `:node` in the path, wherever that
> appears, or as `?node=`, or in its request body (`node`, `target`,
> `target_node`, a rolling update's `nodes`, …) — answers
> `404 Node not found in this cluster` for a name that is not in the cluster's
> node list as `GET /clusters/:id/nodes` returns it, before anything is sent to
> Proxmox or stored; so do the two task routes for the node a UPID names. Where
> the path names no cluster, the body names the node's: a migration's
> `source_node` must be one of `source_cluster_id`'s nodes and its
> `target_node` one of `target_cluster_id`'s, a registered task's `node` one of
> `cluster_id`'s (and the node its `upid` names, or `400`), a console token's
> `node` one of `cluster_id`'s. The comma-separated node lists Proxmox keeps in
> its own syntax — HA rules and groups, SDN zones and controllers, a storage's
> `nodes` restriction — are passed through as they are: Proxmox checks them, or
> only ever compares them with a node's own name. The name must match exactly,
> case included. A node that has just joined the Proxmox cluster is refused
> until Nexara's next collection pass records it; passes run every
> `METRICS_COLLECT_INTERVAL` (10 seconds in the Docker deployment, 30 when
> unset). A node removed from the Proxmox cluster (`pvecm delnode`) is dropped
> once two passes in a row read the cluster's node list and status cleanly and
> neither lists it; from then on its name is refused too. An offline node is
> still a member and stays. See [Node removal](admin-guide.md#node-removal).
>
> Node names stored for later are checked again each time they are used, and
> one the cluster does not hold is never contacted: a schedule's run fails with
> `node "…" is not one of this cluster's nodes; it was not contacted` in its
> `last_error` and runs again at its next time; a migration job fails its
> pre-flight check or ends `failed` with that `error_message`; a rolling
> update's node, and with it the job, ends `failed` (confirming an upgrade on
> such a node answers `409`); the virtio-win check records it in `last_error`,
> its download answers `409`, and a download already in flight to such a node
> is marked failed; a registered task is never polled and is
> marked failed once it has been running for 24 hours, as for any task
> Proxmox cannot report on.

<!-- BEGIN GENERATED ROUTES: Nodes -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/nodes` | `view:node` | — | List every node Nexara has collected for this cluster, with its sizing, versions and last-seen time. |
| GET | `/clusters/:cluster_id/nodes/:node/apt/repositories` | `view:apt_repository` | — | List a node's APT repositories, the standard repositories Proxmox offers it, and any warnings about the current configuration. |
| POST | `/clusters/:cluster_id/nodes/:node/apt/repositories` | `manage:apt_repository` | body: `handle` `digest?` | Add one of the standard repositories Proxmox offers for this node, named by its handle (e.g. no-subscription). |
| PUT | `/clusters/:cluster_id/nodes/:node/apt/repositories` | `manage:apt_repository` | body: `path` `digest?` `enabled?` `index?` | Enable or disable one repository entry, identified by the file it lives in and its index within that file. |
| GET | `/clusters/:cluster_id/nodes/:node_id/disks` | `view:node` | — | List the physical disks collected for one node, by its Nexara node id, each with its model, size, health and wearout. |
| GET | `/clusters/:cluster_id/nodes/:node_id/network-interfaces` | `view:node` | — | List the network interfaces collected for one node, by its Nexara node id. |
| GET | `/clusters/:cluster_id/nodes/:node_id/pci-devices` | `view:node` | — | List the PCI devices collected for one node, by its Nexara node id. |
| GET | `/clusters/:cluster_id/nodes/:node_name/access-log` | `manage:node` | query: `after?` `auth_id?` `auth_id_exact?` `client?` `cursor?` `limit?` `max_status?` `method?` `min_status?` `path?` `path_group?` `search?` `since?` `until?` | Read a page of a node's API access log, newest request first, as Proxmox's Access Log panel does (Proxmox VE 9.2.31; an older node answers 501). Page back with cursor, the next-cursor of the previous page; follow the log with after, the head-cursor of an earlier page, which cannot be combined with cursor. The answer is Proxmox's: entries (time, utc-offset, auth-id, client, method, uri, status, size), gaps, invalid-lines, next-cursor, head-cursor and whether the page is complete. Proxmox redacts query values for every caller but root@pam, so a token reads them redacted. Proxmox asks Sys.Syslog on the node, so Nexara asks manage:node: pveproxy logs every request, which includes the keys a console sent. |
| GET | `/clusters/:cluster_id/nodes/:node_name/access-log/stats` | `manage:node` | query: `auth_id?` `auth_id_exact?` `bucket?` `client?` `max_status?` `method?` `min_status?` `path?` `path_group?` `search?` `since?` `top?` `until?` | Statistics of a node's API access log over the same filters: the totals, a histogram, and the clients, users, path groups and statuses with the most requests (Proxmox VE 9.2.31; an older node answers 501). bucket is the histogram's bucket length in seconds, top how many values each table lists (Proxmox's default is 10). Proxmox asks Sys.Syslog on the node, so Nexara asks manage:node. |
| GET | `/clusters/:cluster_id/nodes/:node_name/apt/history` | `view:node` | query: `limit?` `package?` `since?` `until?` | List the apt transactions on a node, as Proxmox's Updates \> History does (Proxmox VE 9.2.31; an older node answers 501): command-line, comment, start-time, start-index, end-time, error, running, requested-by and the packages each changed. Proxmox asks Sys.Audit on the node. |
| GET | `/clusters/:cluster_id/nodes/:node_name/apt/installed-changelog` | `view:node` | query: `name` `since_version?` `to_version?` | The changelog entries of an installed package, newest first, optionally only those later than since_version and up to to_version (Proxmox VE 9.2.31; an older node answers 501). Proxmox asks Sys.Audit on the node. |
| GET | `/clusters/:cluster_id/nodes/:node_name/apt/termlog` | `manage:node` | query: `start_time` `start_index?` | The terminal output of one apt transaction, answered as {"text"} with bold, dim and the basic colours kept as SGR escape sequences (Proxmox VE 9.2.31; an older node answers 501). Name the transaction by start_time and start_index from the history. Proxmox asks Sys.Syslog on the node, so Nexara asks manage:node. |
| GET | `/clusters/:cluster_id/nodes/:node_name/apt/transaction-changelogs` | `view:node` | query: `start_time` `start_index?` | The changelog entries of one apt transaction, grouped by source package like All Changelogs (Proxmox VE 9.2.31; an older node answers 501). Name the transaction by start_time and start_index from the history. Proxmox asks Sys.Audit on the node. |
| GET | `/clusters/:cluster_id/nodes/:node_name/bridges` | `view:node` | — | List what a guest NIC can attach to on a node: the Linux and OVS bridges and the SDN VNets the token may use (type=any_bridge), the VNets only to a caller with view:network, manage:vm or manage:container on the cluster. |
| GET | `/clusters/:cluster_id/nodes/:node_name/cpu-flags` | `view:node` | — | List the CPU flags a node offers, with which nodes support each. |
| GET | `/clusters/:cluster_id/nodes/:node_name/cpu-models` | `view:node` | — | List the CPU models a node offers: name, vendor, custom, and abstract, true for Proxmox's own profiles such as x86-64-v3 (false from a qemu-server older than 9.1.13). Empty on Proxmox versions without the endpoint. |
| GET | `/clusters/:cluster_id/nodes/:node_name/dir-mappings` | `view:node` | — | List the cluster's directory mappings, each checked against this node: a mapping's checks say why it would not work here — a warning when it has no entry for the node, an error when its entry's path is not a directory there. Proxmox lists only the mappings the cluster's token holds a Mapping privilege on. |
| GET | `/clusters/:cluster_id/nodes/:node_name/disks/directory` | `view:node` | — | List the directory-backed storages a node mounts, with the device and filesystem behind each. |
| POST | `/clusters/:cluster_id/nodes/:node_name/disks/directory` | `manage:node` | body: `device` `filesystem` `name` `add_storage?` | Format one of a node's unused disks, mount it under /mnt and optionally add it as a storage. |
| DELETE | `/clusters/:cluster_id/nodes/:node_name/disks/directory/:name` | `manage:node` | query: `cleanup-config?` `cleanup-disks?` | Destroy a directory storage: unmount it from /mnt/pve/\<name\> and remove its mount unit. Proxmox does the work in a background task (dirremove). |
| POST | `/clusters/:cluster_id/nodes/:node_name/disks/initgpt` | `manage:node` | body: `disk` `uuid?` | Write a fresh GPT partition table to one of a node's disks, which is what makes an unrecognised disk usable. Proxmox refuses a partition, and a disk already in use. |
| GET | `/clusters/:cluster_id/nodes/:node_name/disks/list` | `view:node` | query: `include-partitions?` `skipsmart?` `type?` | List a node's physical disks live from Proxmox, including what each one is currently used for. Each entry also carries used (what uses it, empty for nothing), gpt, mounted, osdid (-1 off a Ceph OSD), osdid_list, journals, db and wal (the Ceph journals, DBs and WALs on it), parent (a partition's disk), transport (Proxmox VE 9.3), by_id_link, rpm, vendor, wwn, and wearout, the endurance left as Proxmox reports it. |
| GET | `/clusters/:cluster_id/nodes/:node_name/disks/lvm` | `view:node` | — | List a node's LVM volume groups with their size and free space, each with pvs, its physical volumes (name, size and free, in bytes). |
| POST | `/clusters/:cluster_id/nodes/:node_name/disks/lvm` | `manage:node` | body: `device` `name` `add_storage?` | Create an LVM volume group on one of a node's unused disks. |
| DELETE | `/clusters/:cluster_id/nodes/:node_name/disks/lvm/:vg_name` | `manage:node` | query: `cleanup-config?` `cleanup-disks?` | Destroy an LVM volume group and every volume in it. Irreversible. |
| GET | `/clusters/:cluster_id/nodes/:node_name/disks/lvmthin` | `view:node` | — | List a node's LVM-thin pools. |
| POST | `/clusters/:cluster_id/nodes/:node_name/disks/lvmthin` | `manage:node` | body: `device` `name` `add_storage?` | Create an LVM-thin pool on one of a node's unused disks. |
| DELETE | `/clusters/:cluster_id/nodes/:node_name/disks/lvmthin/:pool_name` | `manage:node` | query: `volume-group` `cleanup-config?` `cleanup-disks?` | Destroy an LVM-thin pool and every volume in it. Irreversible. |
| GET | `/clusters/:cluster_id/nodes/:node_name/disks/smart` | `view:node` | query: `disk` `healthonly?` | Read one disk's SMART attributes. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/disks/wipe` | `manage:node` | body: `disk` | Wipe a node's disk, destroying every partition and signature on it. Irreversible. Proxmox allows this only for root@pam, so a Nexara API token always gets 403. |
| GET | `/clusters/:cluster_id/nodes/:node_name/disks/zfs` | `view:node` | — | List a node's ZFS pools with their health and capacity. |
| POST | `/clusters/:cluster_id/nodes/:node_name/disks/zfs` | `manage:node` | body: `devices` `name` `raidlevel` `add_storage?` `ashift?` `compression?` `draid-config?` | Create a ZFS pool from one or more of a node's unused disks. Proxmox does the work in a background task. |
| GET | `/clusters/:cluster_id/nodes/:node_name/disks/zfs/:pool_name` | `view:node` | — | Read one ZFS pool's status: its state, status, action, last scan, errors and the vdev tree with each device's read, write and checksum counters and message. |
| DELETE | `/clusters/:cluster_id/nodes/:node_name/disks/zfs/:pool_name` | `manage:node` | query: `cleanup-config?` `cleanup-disks?` | Destroy a ZFS pool and everything stored in it. Irreversible. |
| GET | `/clusters/:cluster_id/nodes/:node_name/dns` | `view:node` | — | Read a node's live DNS resolver configuration. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/dns` | `manage:node` | body: `search` `dns1?` `dns2?` `dns3?` | Write a node's DNS resolver configuration. Every field is replaced, so send the servers you want kept. |
| POST | `/clusters/:cluster_id/nodes/:node_name/evacuate` | `manage:node` | body: `target_node?` `with_local_disks?` | Migrate every running guest off a node. Nexara picks each target with the same HA and DRS constraints the rolling orchestrator uses, unless target_node names one. As in Proxmox's bulk migrate, a target node older than Proxmox VE 9.2.33 is refused for the guests of a source at 9.2.33 or later: a target_node so refused answers 400, and message names the nodes left out. It migrates each guest, so besides manage:node it needs execute:vm for a VM and execute:container for a container on the node; a guest the caller may not execute answers 403 naming it, before anything is sent. |
| GET | `/clusters/:cluster_id/nodes/:node_name/firewall/log` | `view:network` | query: `limit?` `since?` `start?` `until?` | Read a page of a node's firewall log, with total, the lines it holds. Requires view:network, not view:node — see the resource note above. |
| GET | `/clusters/:cluster_id/nodes/:node_name/firewall/options` | `view:network` | — | Read one node's firewall options, with the digest of those options. The flags come back as booleans. Requires view:network, not view:node — see the resource note above. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/firewall/options` | `manage:network` | body: `delete?` `digest?` `enable?` `log_level_forward?` `log_level_in?` `log_level_out?` `log_nf_conntrack?` `ndp?` `nf_conntrack_allow_invalid?` `nf_conntrack_helpers?` `nf_conntrack_max?` `nf_conntrack_tcp_timeout_established?` `nf_conntrack_tcp_timeout_syn_recv?` `nftables?` `nosmurfs?` `protection_synflood?` `protection_synflood_burst?` `protection_synflood_rate?` `smurf_log_level?` `tcp_flags_log_level?` `tcpflags?` | Change one node's firewall options. A field left out is not sent, delete resets the options it names, and an option both sent and in delete is a 400. nftables needs Proxmox VE 8.2.0 and log_level_forward 8.3.0 on the node; 400 otherwise. Requires manage:network, not manage:node — see the resource note above. |
| GET | `/clusters/:cluster_id/nodes/:node_name/firewall/rules` | `view:network` | — | List a node's firewall rules in evaluation order. Requires view:network, not view:node — see the resource note above. |
| POST | `/clusters/:cluster_id/nodes/:node_name/firewall/rules` | `manage:network` | body: `action` `type` `comment?` `dest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `proto?` `source?` `sport?` | Add a firewall rule to a node, at the top of its list. Requires manage:network, not manage:node — see the resource note above. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/firewall/rules/:pos` | `manage:network` | body: `action?` `comment?` `dest?` `digest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `moveto?` `proto?` `source?` `sport?` `type?` | Change one of a node's firewall rules. A field left out keeps its current value (enable included); a field sent as an empty string is cleared. Requires manage:network, not manage:node — see the resource note above. |
| DELETE | `/clusters/:cluster_id/nodes/:node_name/firewall/rules/:pos` | `delete:network` | query: `digest?` | Delete one of a node's firewall rules by position. Requires delete:network, as every firewall delete does, not manage:node — see the resource note above. |
| GET | `/clusters/:cluster_id/nodes/:node_name/hardware/pci` | `view:node` | — | List a node's PCI devices, for passthrough, read live as Proxmox lists them: with the vendor, device and subsystem names from pci.ids (subsystem_vendor_name, subsystem_device_name) and, for SR-IOV (pve-common 9.1.12), a virtual function's physfn and a physical function's virtfns (for example virtfn0 with the address of that function). |
| GET | `/clusters/:cluster_id/nodes/:node_name/hardware/pci/:id/mdev` | `view:node` | — | List the mediated device types a PCI device offers on a node, by its address or by the PCI mapping that passes it through, as Proxmox's PCI dialog lists them for MDev Type: type, available (instances still free), description and, where the driver gives one, name. For an address Proxmox wants Sys.Audit on / for the cluster's token, for a mapping Mapping.Use on it. A mapping needs Proxmox VE 8.2.9 or newer on the node: 400 on one known to be older. |
| GET | `/clusters/:cluster_id/nodes/:node_name/hardware/usb` | `view:node` | — | List a node's USB devices, for passthrough. |
| GET | `/clusters/:cluster_id/nodes/:node_name/hosts` | `view:node` | — | Read a node's /etc/hosts whole, with the digest a write must send back. Proxmox answers only a token with Sys.Audit on /. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/hosts` | `manage:node` | body: `data` `digest` | Replace a node's /etc/hosts. The whole file is written, so send every line you want kept. A digest that no longer matches the file answers 409. An edit that adds, removes or changes a line naming a cluster node, or a loopback line, also needs manage:cluster. The node's own name must keep resolving to its cluster address, or the node stops working in the cluster. |
| GET | `/clusters/:cluster_id/nodes/:node_name/isos` | `view:node` | — | List every ISO on a node's ISO-capable storages. |
| GET | `/clusters/:cluster_id/nodes/:node_name/journal` | `manage:node` | query: `endcursor?` `identifiers?` `kernel?` `lastentries?` `priority?` `service?` `since?` `startcursor?` `structured?` `unit?` `units?` `until?` | Read a node's systemd journal by line count or cursor. The counterpart to syslog for "just show me the last N lines"; its since and until go out as unix timestamps, so unlike syslog they do not depend on the node's timezone. The filters, structured, identifiers and units need Proxmox VE 9.2.4 on the node, and are refused with a 400 on a node known to be older. With structured the answer is an object: first_cursor, last_cursor, host, identifiers, units and entries (time_us, identifier, pid, message, priority, or reboot); without it, the journal's text lines. Requires manage:node: Proxmox gates it at Sys.Syslog, and the journal can hold a secret, such as the error text of a failed notification test. |
| GET | `/clusters/:cluster_id/nodes/:node_name/machine-types` | `view:node` | — | List the QEMU machine types a node offers, in Proxmox's order: id, type (q35 or i440fx), version (with its +pve revision, as in 11.0+pve2) and, for a +pve revision, its notable changes. |
| POST | `/clusters/:cluster_id/nodes/:node_name/maintenance` | `manage:node` | body: `enable` | Enter or leave HA node maintenance. On Proxmox VE 9.2.33 it goes through Proxmox's API, which needs Sys.Modify on / for the token; an older cluster, or a token Proxmox refuses, runs ha-manager over SSH with the cluster's stored credentials. A cluster with neither can use evacuate instead. Entering maintenance has HA migrate the guests away, so it also needs execute:vm and execute:container for the kinds running on the node, as evacuate does; a guest list that cannot be read refuses it. Leaving it lets HA move guests back onto the node, so it needs execute:vm and execute:container. |
| GET | `/clusters/:cluster_id/nodes/:node_name/memory-modules` | `view:node` | — | Read a node's last memory DIMM inventory: each slot with its module's size, type, speed and part number, the installed total, the firmware's maximum and ECC, and the memory the node's kernel reports (node_mem_total; a table listing less is incomplete). Never dials the node: reads happen in the background pass (NODE_MEMORY_READ_INTERVAL) and on the refresh route. status is never, ok, unavailable or error, with a reason; a failed read keeps the last good one. |
| POST | `/clusters/:cluster_id/nodes/:node_name/memory-modules/refresh` | `manage:node` | — | Read a node's memory DIMM layout now with dmidecode over the cluster's SSH credentials (it needs root), store it and return it as the GET does. manage:node, and audited, because it opens a root SSH session on the node. A failed read still answers 200, with status unavailable or error and a reason. Within a minute of the node's last read that dialed it, 429 with Retry-After: each read is a root login, and repeated rejected ones get Nexara banned by fail2ban. |
| POST | `/clusters/:cluster_id/nodes/:node_name/migrateall` | `manage:node` | body: `target` `max_workers?` `vms?` `with_local_disks?` | Migrate the guests of a node to another node, in one task. Running containers are migrated in restart mode. It moves HA-managed guests and templates too, all to the one target, with no HA or DRS placement. Without max_workers Proxmox needs the datacenter's own max_workers, and answers 502 when none is set. It acts on the guests vms names, or on every guest it can pick without. manage:node is the gate; the caller also needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not know), because the token Nexara connects with could power any of them. max_workers is how many guests are handled at once (1 to 64), from Proxmox VE 9.1.2; on an older node only Migrate takes it. |
| GET | `/clusters/:cluster_id/nodes/:node_name/migration-capabilities` | `view:node` | — | What a node offers a VM migration: has_dbus_vmstate, whether it can carry a running VM's conntrack state. false on a node older than Proxmox VE 9.0, which has no such call. |
| GET | `/clusters/:cluster_id/nodes/:node_name/notes` | `manage:node` | — | Read one node's notes, with `digest`, a save token for the node config file they live in. This needs manage:node and not view:node: the notes are free text that sometimes holds credentials, and every built-in Viewer holds view:node. A node with no notes answers without a description, and `digest` is absent while the node has no config file, or an emptied one. `digest` is an opaque token and not Proxmox's own digest of the file, which Nexara never returns; send it back on the PUT, exactly as it was returned, to make the write a compare-and-swap. The answer is marked no-store. The settings are read through .../options. The node must be online, and the cluster's Proxmox API token must hold Sys.Audit on /. |
| GET | `/clusters/:cluster_id/nodes/:node_name/options` | `view:node` | — | Read one node's own settings — the delay before it starts its on-boot guests, the auto-ballooning target, Wake-on-LAN and location — with `digest`, a save token for the node config file they live in. The notes are not in this answer: they are read through .../notes, which needs manage:node. Only the settings the node has are returned: an absent one is unset and Proxmox's default applies. `digest` is an opaque token and not Proxmox's own digest of the file, which Nexara never returns: that one hashes the whole file, the notes included, and would let a caller test guesses at them. Send the token back on the PUT, exactly as it was returned, to make the write a compare-and-swap. It is returned only to a caller who holds manage:node, who is the one who can use it, and is absent while the node has no config file, which includes a file that has been emptied: Proxmox reads that as none. The node's ACME settings live in the same file and are read through .../acme-config instead. The node must be online, and the cluster's Proxmox API token must hold Sys.Audit on /. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/options` | `manage:node` | body: `ballooning-target?` `delete?` `description?` `digest?` `location?` `startall-onboot-delay?` `wakeonlan?` | Change one node's own settings and notes. An omitted or EMPTY field leaves the stored value alone, and 0 is written like any other value; clearing a setting means naming it in `delete`. A request that sets nothing and clears nothing is refused, because Proxmox would rewrite the whole config file for it. Naming a key in both is refused rather than silently resolved as a delete, which is what Proxmox would do. Sending `digest` makes the write a compare-and-swap: it is the save token a read returned, sent back unchanged — not Proxmox's own digest, which no read returns and which is always answered 409 — and Nexara checks it against the node config as it is now, answering 409, with nothing written, when the config changed since the token was read (an ACME settings change counts, as they share the file) or the token is not one a read returned. Omitting it writes unconditionally. A Proxmox VE too old to know a setting refuses it with 400 naming it, and a request body over Proxmox's limit is answered 413. The notes are written here, as `description`, and read back through .../notes, which needs manage:node. The node must be online, and the cluster's Proxmox API token must hold Sys.Modify on /, which Proxmox's Administrator role has and PVEAdmin does not. |
| GET | `/clusters/:cluster_id/nodes/:node_name/pci-mappings` | `view:node` | — | List the cluster's PCI resource mappings, each checked against this node: a mapping's checks say why it would not work here — a warning when it has no entry for the node, an error when an entry names a device the node does not have or does not match exactly. A node may have several entries; a VM starting there takes the first device not already in use. Proxmox lists only the mappings the cluster's token holds a Mapping privilege on. |
| POST | `/clusters/:cluster_id/nodes/:node_name/reboot` | `manage:node` | — | Reboot a node. Guests on it are not migrated first. |
| GET | `/clusters/:cluster_id/nodes/:node_name/report` | `manage:node` | — | Download a node's pvereport support bundle as plain text — the artefact to attach when asking for help with a cluster. Requires manage:node rather than view:node, and is audited: the bundle discloses storage paths, network layout, the package inventory and every guest's config. |
| GET | `/clusters/:cluster_id/nodes/:node_name/rrddata` | `view:node` | query: `timeframe` `cf?` | Read a node's history from Proxmox's own RRD history (the series its web interface charts), not from Nexara's collected metrics. |
| GET | `/clusters/:cluster_id/nodes/:node_name/sensors` | `view:node` | — | Read a node's hardware temperatures from its hwmon tree over SSH, since Proxmox exposes no sensor API. Answers available=false with a reason rather than failing when the node cannot be read, still 200. The answer is the usual items and total plus available, and is cached for 60 seconds. |
| GET | `/clusters/:cluster_id/nodes/:node_name/services` | `view:node` | — | List the Proxmox services on a node with each one's running state, unit-state (systemd's unit file state: enabled, masked, …, or not-found for a service that is not installed) and active-state. |
| POST | `/clusters/:cluster_id/nodes/:node_name/services/:service/:action` | `manage:node` | — | Start, stop, restart or reload one of a node's services. restart is Proxmox's hard restart; reload reloads the service, or restarts it when it cannot reload, which is what Proxmox's own Restart button sends. |
| POST | `/clusters/:cluster_id/nodes/:node_name/shutdown` | `manage:node` | — | Power a node off. Guests on it are not migrated first. |
| POST | `/clusters/:cluster_id/nodes/:node_name/startall` | `manage:node` | body: `force?` `max_workers?` `vms?` | Start the guests of a node, in the task Proxmox's Bulk Start runs. Guests that Proxmox keeps under HA are left to HA unless vms names them. The task ends OK although a guest failed to start: its log says which. It acts on the guests vms names, or on every guest it can pick without. manage:node is the gate; the caller also needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not know), because the token Nexara connects with could power any of them. max_workers is how many guests are handled at once (1 to 64), from Proxmox VE 9.1.2; on an older node only Migrate takes it. |
| GET | `/clusters/:cluster_id/nodes/:node_name/status` | `view:node` | — | Read a node's status live from Proxmox, as its Summary does: uptime, idle, cpu, wait, cpuinfo (cores counts the physical cores of every socket together, cpus the logical CPUs; Proxmox sends no thread count), memory (with available from Proxmox VE 9.0), swap, ksm (shared), rootfs, loadavg, kversion, current-kernel and boot-info (mode efi or legacy-bios, and secureboot). boot-info and current-kernel are absent from a node older than Proxmox VE 8.1. Proxmox answers only a token with Sys.Audit on the node. |
| POST | `/clusters/:cluster_id/nodes/:node_name/stopall` | `manage:node` | body: `force_stop?` `max_workers?` `timeout?` `vms?` | Shut down the guests of a node, in the task Proxmox's Bulk Shutdown runs. Guests under HA are left to HA unless vms names them. The task ends OK although a guest failed to stop: its log says which. It acts on the guests vms names, or on every guest it can pick without. manage:node is the gate; the caller also needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not know), because the token Nexara connects with could power any of them. max_workers is how many guests are handled at once (1 to 64), from Proxmox VE 9.1.2; on an older node only Migrate takes it. |
| GET | `/clusters/:cluster_id/nodes/:node_name/subscription` | `view:node` | — | Read a node's subscription live from Proxmox: status, level, message, productname, sockets, checktime, nextduedate, regdate and url. The subscription key, server ID and signature are never returned: the key and server ID are the enterprise repository's login. Proxmox itself shows them only to a token holding Sys.Audit on the node. |
| POST | `/clusters/:cluster_id/nodes/:node_name/subscription` | `manage:node` | — | Have a node check its subscription again, even one checked lately (force), as Proxmox's Check does. A node without a key answers at once. Answers the subscription as the GET shows it, never the key. Proxmox needs Sys.Modify on the node. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/subscription` | `manage:node` | body: `key` | Set a node's subscription key, which Proxmox stores and checks online. The key is write-only: it is never returned, logged or audited. Answers the subscription as the GET shows it, never the key. Proxmox needs Sys.Modify on the node. |
| DELETE | `/clusters/:cluster_id/nodes/:node_name/subscription` | `manage:node` | — | Remove a node's subscription key. Answers the subscription as the GET shows it, never the key. Proxmox needs Sys.Modify on the node. |
| POST | `/clusters/:cluster_id/nodes/:node_name/suspendall` | `manage:node` | body: `max_workers?` `vms?` | Suspend the VMs of a node to disk (hibernate), in one task. Containers cannot be suspended. Needs Proxmox VE 8.0.8 or newer on the node. It acts on the guests vms names, or on every guest it can pick without. manage:node is the gate; the caller also needs execute:vm for the VMs and execute:container for the containers it reaches (both, without vms or for an id Nexara does not know), because the token Nexara connects with could power any of them. max_workers is how many guests are handled at once (1 to 64), from Proxmox VE 9.1.2; on an older node only Migrate takes it. |
| GET | `/clusters/:cluster_id/nodes/:node_name/syslog` | `manage:node` | query: `limit?` `service?` `since?` `start?` `until?` | Read a node's syslog over a time window. since and until accept a Proxmox wall clock, a relative offset such as "-1h", or a unix timestamp, and the latter two are rendered against the node's own clock. Requires manage:node, as the journal does: Proxmox gates both at Sys.Syslog, and the log can hold a secret, such as the error text of a failed notification test. |
| GET | `/clusters/:cluster_id/nodes/:node_name/time` | `view:node` | — | Read a node's timezone and its clock, as both UTC and node-local epoch seconds. |
| PUT | `/clusters/:cluster_id/nodes/:node_name/time` | `manage:node` | body: `timezone` | Set a node's timezone. |
| GET | `/clusters/:cluster_id/nodes/:node_name/usb-mappings` | `view:node` | — | List the cluster's USB resource mappings, each checked against this node: a mapping's errors say why it would not work here — a warning when it has no entry for the node, an error when its entry names hardware the node does not have. Proxmox lists only the mappings the cluster's token holds a Mapping privilege on. |
| POST | `/clusters/:cluster_id/nodes/:node_name/wakeonlan` | `manage:node` | — | Send a Wake-on-LAN packet to a node that is off, from the node Nexara is connected to, using the MAC address stored in the target's options. Answers that MAC address. Proxmox refuses a node without a stored MAC and the node that receives the call (it cannot wake itself): both answer 400 with Proxmox's sentence. |

<!-- END GENERATED ROUTES: Nodes -->

A node's firewall rule routes are in the table above; a rule `PUT` or `DELETE` takes the rule list's `digest`, as under [Firewall](#firewall), where the note on rule positions applies to them too.

#### The node config save token

`GET .../options`, `GET .../notes` and `GET .../acme-config` return a `digest`, and `PUT .../options` and `PUT .../acme-config` take one back. It is an opaque save token — `v1.` followed by 43 characters of unpadded base64url — and **not Proxmox's own digest** of the node config file, which Nexara never returns: Proxmox's is an unsalted SHA1 of the whole file, notes included, so a caller shown it could test guesses at the file's content offline. Send the token back exactly as a read returned it.

- The token is tied to the cluster and the node it came from, and is checked against the config as it is when the save arrives. A save is answered `409` with nothing written when the config changed since the read (an ACME settings change, or an edit in Proxmox's own Notes panel, counts: they share the file) and when the token is not one a read returned for this node, whatever it is instead: another node's, another cluster's, Proxmox's raw digest, or something malformed. The two cases are answered in the same words.
- Omitted or empty, the save is unconditional.
- A node with no config file has no `digest` in a read, so there is nothing to send back; its next save is unconditional. A file that has been emptied, as when every setting and the notes were cleared, counts as no file: Proxmox reads an empty file as an empty config with no digest, so the same holds for it. A save that names a token for such a node is answered `409`.
- A read returns the token only to a caller who could use it: `manage:node` for the options and the notes, `manage:certificate` for the ACME settings. Tokens read before `ENCRYPTION_KEY` is changed are refused afterwards with the same `409`.

#### Reading node logs

Two endpoints, because Proxmox exposes two mechanisms and neither covers the
other's common case.

**`GET /clusters/:id/nodes/:node/syslog`** — a time window.

| Parameter | Description |
|-----------|-------------|
| `since`, `until` | Window bounds. Accepts `YYYY-MM-DD`, `YYYY-MM-DD HH:MM[:SS]`, a relative offset (`-1h`, `30m ago`, `2d`), or a unix timestamp. Invalid or out-of-range values return `400`, not `500`. |
| `start`, `limit` | Offset into the matched lines and page size (default 500, max 5000). `start` defaults to fetching the *newest* `limit` lines. |
| `service` | Restrict to one systemd unit. |

> **Timezone.** Proxmox hands `since`/`until` to `journalctl` on the node, which
> reads a wall-clock string in the **node's local timezone**. The two forms are
> therefore handled differently, and the distinction is the whole ballgame:
>
> - A **wall-clock string** you supply is passed through untouched — you wrote
>   it, and the node reads it, in its own local terms.
> - A **relative offset or unix timestamp** names an absolute instant, so the
>   API resolves the node's UTC offset (from Proxmox's `/nodes/{node}/time`) and
>   renders the wall clock that node would show for it. `?since=1h` means one
>   hour ago in real terms on every node, whatever its timezone.
>
> Rendering those as UTC instead points at the node's *future* on any node
> behind UTC, and journalctl answers with its literal `-- No entries --`. If the offset lookup fails the API falls back to
> UTC and logs a warning, so an empty result on a non-UTC node is worth checking
> the server log for.
>
> One residual: the offset is read as of *now*, so a window spanning a
> daylight-saving transition is off by the DST delta for part of its span.
>
> When `since` is omitted it defaults to **the date 24 hours ago** — so between
> 24 and 48 hours of journal, depending on the hour. Date-only because that is
> the form Proxmox has always accepted, and a full day back because it is in the
> past for any real UTC offset.
>
> Before v1.10.0 the default was *today's* date in UTC, which is a future
> timestamp for any node west of UTC — those nodes answered with journalctl's
> literal `-- No entries --`, which reads like a node with no logs. The web UI's
> "Today" preset had the same bug against the browser's timezone; its presets
> are now relative offsets, which carry no date to disagree about.
>
> `since`/`until` are capped at 90 days back. Unbounded, `?since=1` asks
> journalctl to walk the entire journal — and with the default paging the API
> first asks Proxmox to *count* every matching line, so the cost lands on the
> hypervisor.

**`GET /clusters/:id/nodes/:node/firewall/log`** (and `GET /clusters/:id/firewall/log?node=`) — the firewall log, `pve-firewall.log`. `start` and `limit` page it (`limit` defaults to 500), and `total` is the lines the log holds, counted from the oldest, so the newest page starts at `total - limit`. `since` and `until` (Unix times) keep the lines logged between them, and with either Proxmox reads the rotated logs too.

**`GET /clusters/:id/nodes/:node/journal`** — a line count or a cursor.

| Parameter | Description |
|-----------|-------------|
| `lastentries` | The newest N lines, 1 to 5000; with `until`, the newest N before it (it conflicts with `since` and `startcursor`). The common case, and the one `syslog` cannot express. A value above 5000 is a 400, not clamped; defaults to 500 when no other bound is given. |
| `since`, `until` | Same accepted forms as above, but sent to Proxmox as **unix timestamps**, so no wall clock — and no node timezone — is involved at any point. A wall-clock string given here is read as UTC. |
| `startcursor`, `endcursor` | Opaque journal cursors, for resuming a read: `startcursor` reads the entries after the last cursor of a previous read, `endcursor` those before its first. |
| `priority` | A syslog level, `0` (emerg) to `7` (debug), with every more severe one, or a `LOW..HIGH` range. Empty is no filter. |
| `service` | A syslog-identifier glob, such as `pve*` or `postfix/*`. |
| `unit` | A systemd unit; the `.service` suffix is implied. |
| `kernel` | Kernel messages only. |
| `structured` | One record per entry instead of text lines (below). `identifiers` and `units` add the identifiers and units present, for a filter's choices. Avoid `units` on a node in use: its journal holds a `session-N.scope` for every SSH login, and listing tens of thousands of them passes the 30 seconds Proxmox gives a read, which then fails with a `502`. The node's `services` route lists its services quickly. |

`priority`, `service`, `unit`, `kernel`, `structured`, `identifiers` and `units`
need pve-manager 9.2.4 on the node; a node known to be older is refused with a
`400` naming it, and one whose version is not known is asked. A refusal by
Proxmox itself passes through as its status: a bad filter is a `400`.

Without `structured`, `items` is a flat array of raw journal lines (strings),
unlike `syslog`'s `{n, t}` objects; the first and last lines are cursors. With
it the answer is one object: `first_cursor` and `last_cursor` (for `endcursor`
and `startcursor`), `host`, `identifiers` and `units` when asked, and `entries`,
each `{time_us, identifier, pid, message, priority}` (microseconds since the
epoch, priority 0 to 7), or `{reboot: true, time_us}` where the node rebooted.

### Virtual Machines

**Powering a guest on needs `execute` on its kind.** Anything that starts or
stops a guest needs what its power route (`POST …/vms/:vm_id/status`,
`POST …/containers/:ct_id/status`) needs: `execute:vm` for a VM,
`execute:container` for a container, on the cluster. That covers `start` on a
VM or container create, `start_after` and `live_import` on a VM import,
`start_after_restore` on a restore, a `force` restore over a guest that is
not stopped, and cancelling a live import whose task has reached Proxmox (its VM
stops with the task). Without it the answer is `403` naming the permission, and
nothing is asked of Proxmox.

**A create's `extra` cannot stand in for its typed parameters.** A key in
`extra` that a typed parameter of the same create sets (`start`, `vmid`,
`name`/`hostname`, `pool`, `ostemplate`, `password`, …) is refused with `400`
naming it: use the typed parameter. Restore options are not accepted on a create
either: `archive`, `force`, `unique` and `live-restore` on a VM, `restore`,
`force` and `unique` on a container, whatever their value, answer `400`. A
restore goes through `POST /clusters/:id/restore` and a live import through the
import route. Nor are another route's options: `ha-managed` (add the guest to HA
through `POST /clusters/:id/ha/resources`, which needs `manage:ha` and, unless its state is `ignored`, `execute` on the guest's kind) and, on a VM,
`import-working-storage`.

**A disk import goes only through the import route.** A drive value (`ideN`,
`sataN`, `scsiN`, `virtioN`, `efidisk0`, `tpmstate0`) carrying `import-from`
answers `400` on a VM create, in its typed disk parameters or in `extra`, and on
`PUT /clusters/:id/vms/:vm_id/config`: it would copy a volume, an import
source's included, on `manage:vm` alone, where `POST /clusters/:id/vm-imports`
needs `manage:vm_import`. Nor may a write attach a volume the guest does not
have, which the API token could hand it as a disk or a CD: another guest's disk,
a container's, or an import source's (an ESXi host's VMs among them). A drive
value (an `unusedN`, and a container's `rootfs` and `mpN`, too) may name a new volume
(`<storage>:<GiB>`, `<storage>:cloudinit`), an ISO (`<storage>:iso/<file>`),
`none`, or, on a config write, a volume the guest's configuration names already
(an `unusedN` disk included); anything else answers `400`, and so does any
existing volume on a create. A config write that names an existing volume reads
the guest's configuration first and answers `502` when that read fails. The
media route takes an ISO or `none` only. A CD-ROM line naming an ISO in a config
write stays hardware configuration (`manage:vm`), as Proxmox's `VM.Config.CDROM`
is a configuration privilege; the media route offers the same to `execute:vm`.

**Restoring over a guest needs `delete` on its kind.** A `force` restore
replaces the guest at that VMID as deleting it would, so it needs what its
delete route needs: `delete:vm` for a VM, `delete:container` for a container, on
the cluster, whether or not a guest holds the VMID. Proxmox itself would accept
`VM.Backup` there; Nexara does not. Without it the answer is `403` naming the
permission, and nothing is asked of Proxmox.

<!-- BEGIN GENERATED ROUTES: Virtual Machines -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/next-vmid` | `view:vm` or `view:container` | — | The VMID Proxmox suggests for a new guest (GET /cluster/nextid): the lowest free one in the cluster's Next Free Guest ID range and, on Proxmox VE 9.3 with Unique set, never one used before. One kept for a customer's container whose restore failed is passed over for the next free one. |
| GET | `/clusters/:cluster_id/pool` | `view:pool` | query: `pool_id` | Get one resource pool, nested ones included, with its member guests, storages and VNets. The id is the pool_id query parameter. |
| PUT | `/clusters/:cluster_id/pool` | `manage:pool` | body: `pool_id` `allow-move?` `comment?` `delete?` `network?` `storage?` `vms?` | Update a resource pool, nested ones included: change its comment, add guests, storages or VNets, or remove members with delete. The id is the pool_id body field; the rest is as for PUT .../pools/{pool_id}. |
| DELETE | `/clusters/:cluster_id/pool` | `manage:pool` | query: `pool_id` | Delete a resource pool, nested ones included. Proxmox refuses while the pool still has members. The id is the pool_id query parameter. |
| GET | `/clusters/:cluster_id/pools` | `view:cluster` | — | List the cluster's Proxmox resource pools. |
| POST | `/clusters/:cluster_id/pools` | `manage:pool` | body: `poolid` `comment?` | Create a Proxmox resource pool. |
| GET | `/clusters/:cluster_id/pools/:pool_id` | `view:pool` | — | Get one resource pool with its member guests and storages. Superseded by GET .../pool?pool_id=, which also takes a nested id. |
| PUT | `/clusters/:cluster_id/pools/:pool_id` | `manage:pool` | body: `allow-move?` `comment?` `delete?` `network?` `storage?` `vms?` | Update a resource pool: change its comment, add guests, storages or VNets, or remove members with delete. The audit row names the guests, storages and VNets it added or removed, and carries comment_changed true when it set the comment, never the text; a guest moved out of another pool also gets a set_pool row naming both pools. Superseded by PUT .../pool, which also takes a nested id. |
| DELETE | `/clusters/:cluster_id/pools/:pool_id` | `manage:pool` | — | Delete a resource pool. Proxmox refuses while the pool still has members. Superseded by DELETE .../pool?pool_id=, which also takes a nested id. |
| GET | `/clusters/:cluster_id/vm-folders` | `view:vm_folder` | — | List every folder in the cluster plus every (vm_id, folder_id) membership, so the tree can be rendered from one round trip. |
| POST | `/clusters/:cluster_id/vm-folders` | `manage:vm_folder` | body: `name` `parent_id?` | Create a folder, optionally under an existing one. A duplicate name at the same level is refused. |
| PATCH | `/clusters/:cluster_id/vm-folders/:folder_id` | `manage:vm_folder` | not declared | Rename a folder, re-parent it, or both. parent_id is three-state: omitting it leaves the folder where it is, an explicit null moves it to the top level, and a uuid moves it under that folder |
| DELETE | `/clusters/:cluster_id/vm-folders/:folder_id` | `manage:vm_folder` | — | Delete a folder. Child folders and memberships cascade away; the guests themselves are untouched and fall back to the implicit "unassigned" group. |
| GET | `/clusters/:cluster_id/vms` | `view:vm` | — | List every VM Nexara has collected for this cluster. |
| POST | `/clusters/:cluster_id/vms` | `manage:vm` | body: `node` `vmid` `agent?` `balloon?` `bios?` `boot?` `cdrom?` `cipassword?` `citype?` `ciuser?` `cores?` `cpu?` `description?` `efidisk0?` `extra?` `hotplug?` `ide2?` `ipconfig0?` `machine?` `memory?` `name?` `nameserver?` `net0?` `numa?` `onboot?` `ostype?` `pool?` `scsi0?` `scsihw?` `searchdomain?` `sockets?` `sshkeys?` `start?` `tablet?` `tags?` `tpmstate0?` `vga?` | Create a VM on a named node. |
| GET | `/clusters/:cluster_id/vms/:vm_id` | `view:vm` | — | Get one VM's collected inventory row. A guest here and in the lists carries uid and rtime, Proxmox VE 9.3's guest identity: the uid Proxmox keeps across restores and migrations, and when the guest got it in this cluster (milliseconds since the epoch); empty and 0 until reported. |
| DELETE | `/clusters/:cluster_id/vms/:vm_id` | `delete:vm` | query: `destroy_unreferenced_disks?` `purge?` | Destroy a VM and its disks. Irreversible. The audit row records the flags and lists in volumes the storage volumes the VM's configuration held that it owned, which Proxmox frees with it (read before the destroy; volumes_unknown is true when the configuration could not be read). |
| GET | `/clusters/:cluster_id/vms/:vm_id/agent` | `view:vm` | — | Read the guest agent's reported OS, hostname and network interfaces. Answers running=false when no agent responds. |
| GET | `/clusters/:cluster_id/vms/:vm_id/agent/:command` | `view:vm` | — | Run one read-only guest agent command (Proxmox's agent/\<command\>; ping and fsfreeze-status are POST there) and answer its result as the agent sent it: {running, result}. Answers running=false when no agent answers, 502 with the agent's words when it refuses the command (a frozen agent refuses most). Refuses a container. get-load, get-cpustats, get-diskstats and get-disks need qemu-server 9.2.14 on the node (422 otherwise). |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/fsfreeze-freeze` | `manage:vm` | — | Freeze the guest's filesystems: every write in the guest blocks until they are thawed. Proxmox's agent/fsfreeze-freeze; refuses a container; answers {running, result}. |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/fsfreeze-thaw` | `manage:vm` | — | Thaw the guest's frozen filesystems. Proxmox's agent/fsfreeze-thaw; refuses a container; answers {running, result}. |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/fstrim` | `manage:vm` | — | Trim the guest's mounted filesystems. Proxmox's agent/fstrim; refuses a container; answers {running, result}. |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/set-user-password` | `manage:vm` and `console:vm` | body: `password` `username` `crypted?` | Set a guest user's password through the guest agent. The password is write-only: it is never answered, audited or logged. With crypted=true it is a crypt() hash. A guest login is as powerful as its console, so this also needs console:vm. |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/shutdown` | `execute:vm` | — | Shut the guest down through its agent. Proxmox's agent/shutdown; refuses a container; answers {running, result}. |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/suspend-disk` | `execute:vm` | — | Suspend the guest to disk through its agent. Proxmox's agent/suspend-disk; refuses a container; answers {running, result}. |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/suspend-hybrid` | `execute:vm` | — | Suspend the guest to disk and RAM through its agent. Proxmox's agent/suspend-hybrid; refuses a container; answers {running, result}. |
| POST | `/clusters/:cluster_id/vms/:vm_id/agent/suspend-ram` | `execute:vm` | — | Suspend the guest to RAM through its agent. Proxmox's agent/suspend-ram; refuses a container; answers {running, result}. |
| GET | `/clusters/:cluster_id/vms/:vm_id/block-jobs` | `view:vm` | — | Read a running VM's QEMU block jobs (disk mirrors, snapshot streams and commits, backups) from its monitor, with progress and speed limit. Answers running=false when the VM is not running, and refuses a container. Lines QEMU prints in a shape Nexara does not know come back verbatim in unparsed. |
| POST | `/clusters/:cluster_id/vms/:vm_id/clone` | `manage:vm` | body: `new_id` `bwlimit?` `description?` `format?` `full?` `name?` `pool?` `snapname?` `storage?` `target?` | Clone a VM, full or linked. Without full, Proxmox makes a template's clone linked and any other VM's full. Proxmox refuses storage and format for a linked clone. A bwlimit of 0, or one above the lowest clone limit configured on the cluster, also needs manage:storage. |
| POST | `/clusters/:cluster_id/vms/:vm_id/clone-to-template` | deferred | body: `new_id` `bwlimit?` `description?` `format?` `full?` `name?` `pool?` `snapname?` `storage?` `target?` | Clone a guest and convert the clone into a template once it settles. Requires manage:vm, and manage:container as well when the guest is a container; a bwlimit of 0, or one above the lowest clone limit configured on the cluster, needs manage:storage too. |
| GET | `/clusters/:cluster_id/vms/:vm_id/cloudinit` | `view:vm` | — | Read a VM's cloud-init options as its config drive has them: each key's value in the current image, the value the configuration holds now (pending) and delete 1 for a key removed since the image was made. cipassword is masked. Proxmox pairs an image value with a pending one only for its cloud-init options other than ipconfigN, so a changed IP config is not reported as pending. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/cloudinit` | `manage:vm` | — | Regenerate a VM's cloud-init drive from its configuration, so a changed option is in the image before the guest next starts. Proxmox refuses a locked VM; on one without a cloud-init drive it answers 200 and does nothing. |
| GET | `/clusters/:cluster_id/vms/:vm_id/config` | `view:vm` | — | Read a VM's live Proxmox configuration. Without manage:vm the digest is left out: it is the hash of the whole file, which can hold a guest's cloud-init password, so a guess at it could be tested against it. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/config` | `manage:vm` | body: `fields` | Write Proxmox configuration keys on a VM. The write goes out with the cluster's API token, so manage:vm here can attach any resource mapping that token can use — a USB or PCI device (usbN or hostpciN mapping=\<id\>) or a VirtioFS directory; Nexara has no per-mapping permission. A drive value carrying import-from is refused with 400: a new guest from an import goes through POST /api/v1/clusters/:cluster_id/vm-imports, a disk of this VM through POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/import. So is a drive naming a volume the VM does not have (another guest's disk, a container's, an import source's), which the token could attach: a new volume, an ISO, none or a volume the VM's configuration names already are accepted, and 502 answers when that configuration cannot be read first. A CD-ROM line naming an ISO is hardware configuration here, as Proxmox's VM.Config.CDROM is a configuration privilege; the media route offers the same to execute:vm. A digest in fields that the configuration no longer has answers 409 and writes nothing. |
| POST | `/clusters/:cluster_id/vms/:vm_id/convert-to-template` | deferred | — | Convert a stopped VM or container into a template. Irreversible in Proxmox. Requires manage:vm, and manage:container as well when the guest is a container. |
| POST | `/clusters/:cluster_id/vms/:vm_id/disks/attach` | `manage:vm` | body: `bus` `size` `storage` `format?` `index?` | Allocate a new disk on a storage and attach it to a free slot on the chosen bus. Refuses to overwrite an occupied slot or the VM's boot disk, and refuses a size the target pool cannot hold. |
| POST | `/clusters/:cluster_id/vms/:vm_id/disks/detach` | `manage:vm` | body: `disk` | Detach a disk from a VM. For a drive key such as scsi1, Proxmox parks a volume this VM owns in an unusedN slot rather than deleting it (an ISO or another guest's volume is only unreferenced). Naming an unusedN key or vmstate (a hibernated VM's saved RAM), or a cloud-init drive on any key, deletes the volume from storage instead (a volume this VM owns), and that cannot be undone. |
| POST | `/clusters/:cluster_id/vms/:vm_id/disks/import` | `manage:vm` and `manage:vm_import` | body: `bus` `source` `target_storage` `digest?` `format?` `index?` `options?` | Import an image of an import storage (a qcow2, vmdk or raw file under \<storage\>:import/) as a new disk of a VM, on the chosen bus and its lowest free slot unless index is given. Answers the Proxmox task. Needs manage:vm_import besides manage:vm, because it reads the import source; the source must be listed by the VM's node in an import storage, so no path and no other volume is accepted. |
| POST | `/clusters/:cluster_id/vms/:vm_id/disks/move` | `manage:vm` | body: `disk` `storage` `bwlimit_kib?` `delete?` `format?` | Move one of a VM's disks onto another storage, optionally converting its format. A bwlimit_kib above the lowest move limit configured on the cluster also needs manage:storage. |
| POST | `/clusters/:cluster_id/vms/:vm_id/disks/reassign` | `manage:vm` | body: `disk` `target_vmid` `digest?` `target_digest?` `target_disk?` | Move one of a VM's disks to another VM of the cluster on the same node (Proxmox's Reassign Disk). Neither VM may be a template; the target's slot must be free. |
| POST | `/clusters/:cluster_id/vms/:vm_id/disks/resize` | `manage:vm` | body: `disk` `size` `digest?` | Grow one of a VM's disks. Proxmox cannot shrink a disk. Answers the resize task's upid (status dispatched), filed as a task with an audit row naming disk and size; a qemu-server older than 8.0.2 resizes before it answers, with no task (status completed). |
| GET | `/clusters/:cluster_id/vms/:vm_id/feature` | `view:vm` | query: `feature` `snapname?` | Ask Proxmox whether the VM has a feature, in its current state or a snapshot, as its Clone window does: has_feature, and for clone and copy nodes, those that hold the VM's storages and keep its identity. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/folder` | `manage:vm_folder` | body: `folder_id?` | Move a guest into a folder, or out of the one it is in. The guest and the folder must both belong to the cluster in the path. |
| POST | `/clusters/:cluster_id/vms/:vm_id/media` | `execute:vm` | body: `volid` `device?` | Mount an ISO on the VM's CD/DVD drive, or eject it with volid=none. With several CD/DVD drives, name one with device (409 otherwise). The cloud-init drive and disks are never used; with no CD/DVD drive a mount creates one on ide2 only if ide2 is free (409 otherwise). |
| GET | `/clusters/:cluster_id/vms/:vm_id/migrate` | `view:vm` | — | Read what a migration of the VM would meet, from Proxmox's migration preconditions: whether it runs, its volumes on storage that is not shared, whether a migration now moves local disks, and why each node Proxmox refuses is refused. Answers running, local_disks (volid, cdrom, unused, vmstate), moves_local_disks and not_allowed_nodes, per node the reasons Proxmox gives: unavailable_storages, unavailable_resources, blocking_ha_resources (sid, cause) and, on Proxmox VE 9.3, guest_identity_unsupported (version, required_version). Also allowed_nodes, the nodes Proxmox's Migrate window offers a stopped VM: a node in not_allowed_nodes that is not in it is refused even when no reason above is given. |
| POST | `/clusters/:cluster_id/vms/:vm_id/migrate` | `execute:vm` | body: `target` `bwlimit?` `online?` `skip_config_check?` `target_storage?` `with_conntrack_state?` | Migrate a VM to another node in the same cluster. A running VM's local disks move with it (with-local-disks), as in Proxmox's Migrate window. An HA-managed VM's migration passes on only skip_config_check and with_conntrack_state. A bwlimit of 0, or one above the lowest migration limit the cluster configures (on the datacenter or a storage), also needs manage:cluster. |
| POST | `/clusters/:cluster_id/vms/:vm_id/monitor` | deferred, interactive session only | body: `command` | Run one QEMU monitor (HMP) command on a VM and answer what it printed, as Proxmox's Monitor tab does. Interactive session only, 60 calls a minute per user. Requires console:vm; help, ? and info need nothing more. A command Proxmox lists as Sys.Modify (stop, cont, system_reset, block_resize, eject, savevm, delvm, qemu-io ...: 68 of them) can stop or reset the guest and destroy its disks, so it also needs manage:cluster, manage:vm, execute:vm and delete:vm. A root-only command (device_add, migrate, change, drive_mirror, qom-set ...: 48) or one Proxmox does not list is refused with 400, unsent, and audited as refused: Proxmox VE before 9.0.3 has no command classes, so this refusal is the only barrier there. An answer over 1 MiB is cut, with a marker. A QEMU failure answers Proxmox's own text. The audit row names the command and its class and keeps the first 200 characters of the line, except for set_password, expire_password, ringbuf_write and sendkey. Refuses a container. |
| GET | `/clusters/:cluster_id/vms/:vm_id/pending` | `view:vm` | — | Read a VM's configuration keys with their pending changes, as Proxmox's Hardware tab shows them: each key's current value, the value queued until the VM next starts (pending), and delete 1 (2 when forced) for a key queued for removal. The config read carries the digest; this does not. A pending change is reverted through the config write's revert key. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/pool` | `manage:pool` | body: `pool?` | Move a guest into a Proxmox resource pool, or out of its current one with an empty pool. On Proxmox 8.1 or newer, or a version not yet known, the move is one request and accepts a nested pool id (a/b); older clusters make two calls and cannot take a nested id. |
| GET | `/clusters/:cluster_id/vms/:vm_id/rrddata` | `view:vm` | query: `timeframe` `cf?` | Read a VM's history from Proxmox's own RRD history (the series its web interface charts), not from Nexara's collected metrics. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/sendkey` | `console:vm`, interactive session only | body: `key` | Press a key or key combination on a running VM's keyboard, in QEMU's encoding (ctrl-alt-delete). Proxmox's sendkey; interactive session only, 60 calls a minute per user; the audit log gets no row naming a key and one row at most per user, guest and minute, so it cannot count keystrokes; the monitor's own sendkey command shares that row. Refuses a container. |
| GET | `/clusters/:cluster_id/vms/:vm_id/snapshot-capability` | `view:vm` | — | Report whether this VM's disks support snapshots (supported), and which volumes block it if not (blocking_volumes). |
| GET | `/clusters/:cluster_id/vms/:vm_id/snapshots` | `view:vm` | — | List a VM's snapshots, excluding the synthetic "current" row. |
| POST | `/clusters/:cluster_id/vms/:vm_id/snapshots` | `execute:vm` | body: `snap_name` `description?` `vmstate?` | Take a snapshot of a VM, optionally including its RAM. |
| DELETE | `/clusters/:cluster_id/vms/:vm_id/snapshots/:snap_name` | `delete:vm` | query: `force?` | Delete one of a VM's snapshots. The audit row records force. |
| GET | `/clusters/:cluster_id/vms/:vm_id/snapshots/:snap_name/config` | `view:vm` | — | Read one of a VM's snapshots as Proxmox keeps it: the configuration the VM had, with its description, time and parent. A cloud-init password is always masked. "current" is no snapshot: 400. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/snapshots/:snap_name/config` | `execute:vm` | body: `description` | Change the description of one of a VM's snapshots, the only thing Proxmox lets be changed. The audit row names the snapshot, not the text. |
| POST | `/clusters/:cluster_id/vms/:vm_id/snapshots/:snap_name/rollback` | `execute:vm` | body: `start?` `sync_time_on_resume?` | Roll a VM back to one of its snapshots, discarding everything written since. The audit row records start and, when sent, sync_time_on_resume. |
| POST | `/clusters/:cluster_id/vms/:vm_id/status` | `execute:vm` | body: `action` `force_stop?` `overrule_shutdown?` `state_storage?` `timeout?` | Change a VM's power state. An option sent with an action it does not apply to answers 400. |

<!-- END GENERATED ROUTES: Virtual Machines -->

#### VM Folders

Organize guests into folders in the Nexara inventory tree (Nexara-side only — Proxmox is untouched).

#### Resource Pools

Creating a pool whose id is exactly `.` or `..` is refused with `400`. That is
Nexara's rule, not Proxmox's — its pool-id format admits both — and it exists
because no browser can send either as a path segment, so the pool could never
be read, edited or deleted here afterwards.

### Containers (LXC)

<!-- BEGIN GENERATED ROUTES: Containers -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/containers` | `view:container` | — | List every LXC container Nexara has collected for this cluster. |
| POST | `/clusters/:cluster_id/containers` | `manage:container` | body: `node` `ostemplate` `vmid` `cores?` `description?` `extra?` `hostname?` `memory?` `nameserver?` `net0?` `password?` `pool?` `rootfs?` `searchdomain?` `ssh_keys?` `start?` `storage?` `swap?` `tags?` `unprivileged?` | Create an LXC container on a named node from an OS template. An extra bwlimit, the limit Proxmox extracts the template under, of 0 or above the lowest restore limit configured on the cluster also needs manage:storage. |
| GET | `/clusters/:cluster_id/containers/:ct_id` | `view:container` | — | Get one container's collected inventory row, with uid and rtime as a VM has them. |
| DELETE | `/clusters/:cluster_id/containers/:ct_id` | `delete:container` | query: `destroy_unreferenced_disks?` `purge?` | Destroy a container and its volumes. Irreversible. The audit row records the flags and lists in volumes the storage volumes its configuration held that it owned (volumes_unknown is true when the configuration could not be read). |
| POST | `/clusters/:cluster_id/containers/:ct_id/clone` | `manage:container` | body: `new_id` `bwlimit?` `description?` `full?` `name?` `pool?` `snapname?` `storage?` `target?` | Clone a container, full or linked. A bwlimit of 0, or one above the lowest clone limit configured on the cluster, also needs manage:storage. |
| POST | `/clusters/:cluster_id/containers/:ct_id/clone-to-template` | `manage:container` | body: `new_id` `bwlimit?` `description?` `full?` `name?` `pool?` `snapname?` `storage?` `target?` | Clone a container and convert the clone into a template once it settles. A bwlimit of 0, or one above the lowest clone limit configured on the cluster, also needs manage:storage. |
| GET | `/clusters/:cluster_id/containers/:ct_id/config` | `view:container` | — | Read a container's live Proxmox configuration. Its env (an OCI application container's environment) reads as \*\*\*\*\*\*\*\*\*\* without manage:container, as Proxmox withholds it without VM.Config.Options, and so do its raw lxc.environment and lxc.environment.hooks lines. Without it, and with an env set, the digest, which a guess at the env could be tested against, is left out. |
| PUT | `/clusters/:cluster_id/containers/:ct_id/config` | `manage:container` | body: `fields` | Write Proxmox configuration keys on a container. A rootfs or mpN naming a volume the container does not have (another guest's) is refused with 400, and 502 answers when its configuration cannot be read first. A digest in fields that the configuration no longer has answers 409 and writes nothing. |
| POST | `/clusters/:cluster_id/containers/:ct_id/convert-to-template` | `manage:container` | — | Convert a stopped container into a template. Irreversible in Proxmox. |
| POST | `/clusters/:cluster_id/containers/:ct_id/disks/resize` | `manage:container` | body: `disk` `size` `digest?` | Grow one of a container's volumes. Proxmox cannot shrink one. Answers the resize task's upid, filed as a task with an audit row naming disk and size. |
| GET | `/clusters/:cluster_id/containers/:ct_id/feature` | `view:container` | query: `feature` `snapname?` | Ask Proxmox whether the container has a feature, in its current state or a snapshot, as its Clone window does: has_feature, and for clone and copy nodes, those that keep its identity (pve-container 6.1.25 or later on its node; absent otherwise and for snapshot). |
| GET | `/clusters/:cluster_id/containers/:ct_id/interfaces` | `view:container` | — | Read the live addresses of a running container's interfaces (DHCP and SLAAC ones included), as Proxmox reads them inside it: name, hardware-address and ip-addresses (ip-address, ip-address-type ipv4 or ipv6, prefix); an empty list for a stopped one. Proxmox VE 8.1 or later: an older node has no such route, and this answers 502 with Proxmox's message. Before pve-container 5.2.0 (Proxmox VE 8.1 and early 8.2) Proxmox answers it on the node Nexara connects to, so a container on another node lists none. |
| GET | `/clusters/:cluster_id/containers/:ct_id/migrate` | `view:container` | — | Read what a migration of the container would meet, from Proxmox's migration preconditions: whether it runs and why each node Proxmox refuses is refused. Answers running and not_allowed_nodes, per node blocking_ha_resources and guest_identity_unsupported. Proxmox VE 9.0 or later: an older node has no such route, and this answers 502 with Proxmox's message. |
| POST | `/clusters/:cluster_id/containers/:ct_id/migrate` | `execute:container` | body: `target` `bwlimit?` `online?` `skip_config_check?` `target_storage?` `timeout?` | Migrate a container to another node in the same cluster. A bwlimit of 0, or one above the lowest migration limit the cluster configures (on the datacenter or a storage), also needs manage:cluster. |
| GET | `/clusters/:cluster_id/containers/:ct_id/pending` | `view:container` | — | Read a container's configuration keys with their pending changes, as Proxmox's Resources, Network and Options tabs show them: each key's current value, the value queued until the container next starts (pending), and delete 1 (2 when forced) for a key queued for removal. The config read carries the digest; this does not. A pending change is reverted through the config write's revert key, which the write's fields object passes on. Without manage:container, env (and any lxc.environment key) reads as \*\*\*\*\*\*\*\*\*\* in its value and pending, and a queued removal of it reads as a queued change. |
| GET | `/clusters/:cluster_id/containers/:ct_id/rrddata` | `view:container` | query: `timeframe` `cf?` | Read a container's history from Proxmox's own RRD history (the series its web interface charts), not from Nexara's collected metrics. |
| GET | `/clusters/:cluster_id/containers/:ct_id/snapshot-capability` | `view:container` | — | Report whether this container's volumes support snapshots (supported), and which ones block it if not (blocking_volumes). |
| GET | `/clusters/:cluster_id/containers/:ct_id/snapshots` | `view:container` | — | List a container's snapshots, excluding the synthetic "current" row. |
| POST | `/clusters/:cluster_id/containers/:ct_id/snapshots` | `execute:container` | body: `snap_name` `description?` | Take a snapshot of a container. |
| DELETE | `/clusters/:cluster_id/containers/:ct_id/snapshots/:snap_name` | `delete:container` | query: `force?` | Delete one of a container's snapshots. |
| GET | `/clusters/:cluster_id/containers/:ct_id/snapshots/:snap_name/config` | `view:container` | — | Read one of a container's snapshots as Proxmox keeps it: the configuration the container had, with its description, time and parent. Its env is masked without manage:container. "current" is no snapshot: 400. |
| PUT | `/clusters/:cluster_id/containers/:ct_id/snapshots/:snap_name/config` | `execute:container` | body: `description` | Change the description of one of a container's snapshots, the only thing Proxmox lets be changed. The audit row names the snapshot, not the text. |
| POST | `/clusters/:cluster_id/containers/:ct_id/snapshots/:snap_name/rollback` | `execute:container` | body: `start?` | Roll a container back to one of its snapshots, discarding everything written since. |
| POST | `/clusters/:cluster_id/containers/:ct_id/status` | `execute:container` | body: `action` `debug?` `force_stop?` `overrule_shutdown?` `timeout?` | Change a container's power state. An option sent with an action it does not apply to answers 400. |
| POST | `/clusters/:cluster_id/containers/:ct_id/volumes/move` | `execute:container` | body: `storage` `volume` `bwlimit_kib?` `delete?` | Move one of a container's volumes onto another storage. A bwlimit_kib above the lowest move limit configured on the cluster also needs manage:storage. |
| POST | `/clusters/:cluster_id/containers/:ct_id/volumes/reassign` | `manage:container` | body: `target_vmid` `volume` `digest?` `target_digest?` `target_volume?` | Move one of a container's mount points or unused volumes to another container of the cluster on the same node (Proxmox's Reassign Volume). rootfs cannot be moved; neither container may be a template. |

<!-- END GENERATED ROUTES: Containers -->

### Guest Snapshots (central inventory)

Cluster-wide snapshot inventory collected by the snapshot sync loop, so the
snapshots page doesn't have to fan out to every guest. Access is split per
row: QEMU rows require `view:vm` on the row's cluster, LXC rows
`view:container`.

<!-- BEGIN GENERATED ROUTES: Guest Snapshots -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| POST | `/clusters/:cluster_id/guest-snapshots/resync` | `view:vm` or `view:container` | body: `vmid` | Refresh one guest's snapshot inventory straight from Proxmox and converge the stored rows, so the central page reflects a just-finished snapshot without waiting for the collector. An empty or implausible listing from Proxmox is refused rather than allowed to prune. Rate-limited to 30 a minute per IP on top of the general limiter. |
| GET | `/guest-snapshots` | `view:vm` (filtered) | query: `filter_cluster_id?` | List collected guest snapshots across every cluster, oldest first. QEMU rows require view:vm on the row's cluster and LXC rows view:container — the two are separate grants, so a caller holding one sees only that kind. |

<!-- END GENERATED ROUTES: Guest Snapshots -->

### Storage

<!-- BEGIN GENERATED ROUTES: Storage -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/appliances` | `view:storage` | — | List Proxmox's official appliance template catalogue as the first online node has it. Each node keeps its own, so a download should read GET .../storage/{storage_id}/appliances, the catalogue of the node it downloads on. |
| GET | `/clusters/:cluster_id/nodes/:node_name/storage` | `view:storage` | query: `content?` `enabled?` `format?` `target_node?` | List the storages a node sees, as Proxmox's GET /nodes/{node}/storage does: each one's storage, type, content, enabled, active, shared, total, used and avail, and with format=1 the formats a new volume on it may take (from Proxmox's formats or its older format tuple), its default and select_existing. Proxmox leaves out a storage the cluster's token may not audit. |
| GET | `/clusters/:cluster_id/plugins/storage` | `view:storage` | query: `origin?` | List the storage plugins the cluster's API node has, each {type, origin, display_name, content, schema}: content is {supported, default}, and schema maps each setting to its type, bounds, default and the flags optional, fixed, sensitive, advanced and hidden. Proxmox VE 9.2.29 or later; an older node answers an empty list. Requires view:storage. |
| POST | `/clusters/:cluster_id/scan/cifs` | `manage:storage` | body: `server` `domain?` `node?` `password?` `username?` | List the CIFS shares a server offers, each {share, description}. A POST so that the password travels in the body. Nexara neither returns nor logs it; the node's pveproxy access log records it, as with Proxmox's own GUI. Changes nothing. Requires manage:storage. The node connects to a caller-supplied address. |
| GET | `/clusters/:cluster_id/scan/iscsi` | `manage:storage` | query: `portal` | Discover the target IQNs an iSCSI portal advertises, so the storage dialog can offer them instead of making the operator type one; each item is {target, portal}. Requires manage:storage rather than view:storage: discovery makes a node open an outbound connection to a caller-supplied address. |
| GET | `/clusters/:cluster_id/scan/lvm` | `manage:storage` | query: `node?` | List the LVM volume groups of a node, each {vg}. Requires manage:storage. |
| GET | `/clusters/:cluster_id/scan/lvmthin` | `manage:storage` | query: `vg` `node?` | List the thin pools of one LVM volume group of a node, each {lv}. Requires manage:storage. |
| GET | `/clusters/:cluster_id/scan/nfs` | `manage:storage` | query: `server` `node?` | List the NFS exports a server offers, each {path, options}. Requires manage:storage. The node connects to a caller-supplied address. |
| GET | `/clusters/:cluster_id/scan/zfs` | `manage:storage` | query: `node?` | List the ZFS pools of a node, each {pool}. Requires manage:storage. |
| GET | `/clusters/:cluster_id/storage` | `view:storage` | — | List the storage pools Nexara has collected for this cluster, with their type, content kinds and capacity. |
| POST | `/clusters/:cluster_id/storage` | deferred | body: `storage` `type` `params?` `pbs_server_id?` | Add a storage pool to the cluster. The plugin-specific settings go in params, whose accepted keys are Proxmox's own for the chosen type. Requires manage:storage on this cluster; with pbs_server_id, also manage:pbs on that PBS server (on the cluster it is attached to, or instance-wide when it is standalone), and a server the caller cannot view answers 404. The server must be attached to this cluster (400 otherwise), and this cluster's API URL must be the one it had when the server's token was entered (409 otherwise). For a pbs pool, params.encryption-key set to autogen makes Proxmox generate a new client encryption key, and only then does the response carry it, once, as generated_encryption_key — a key the caller supplied is not echoed back. Nexara keeps no copy of the key and Proxmox keeps one only on the cluster, so save it elsewhere: without it, backups encrypted with it cannot be restored if the cluster is lost. |
| PUT | `/clusters/:cluster_id/storage/:storage_id` | `manage:storage` | body: `delete?` `digest?` `params?` | Change a storage pool's settings. Keys absent from params are left as they are; delete names the ones to clear. For a pbs pool, params.encryption-key set to autogen makes Proxmox generate a new client encryption key, and only then does the response carry it, once, as generated_encryption_key — a key the caller supplied is not echoed back. Nexara keeps no copy of the key and Proxmox keeps one only on the cluster, so save it elsewhere: without it, backups encrypted with it cannot be restored if the cluster is lost. |
| DELETE | `/clusters/:cluster_id/storage/:storage_id` | `delete:storage` | — | Remove a storage pool from the cluster. Proxmox detaches the storage; the data on the backing device is left alone. |
| GET | `/clusters/:cluster_id/storage/:storage_id/appliances` | `view:storage` | — | List Proxmox's official appliance template catalogue as the storage's node has it: the node POST .../appliances downloads on. Each node keeps its own catalogue, and a template missing from that node's is refused as "no such template". |
| POST | `/clusters/:cluster_id/storage/:storage_id/appliances` | `manage:storage` | body: `template` | Download one of Proxmox's catalogue appliance templates into a storage pool, on the node the storage row names. The storage must have vztmpl content enabled. |
| GET | `/clusters/:cluster_id/storage/:storage_id/config` | `view:storage` | — | Read a storage pool's Proxmox-level configuration — its backing paths, servers and options: the fields Nexara models, and in other every other key Proxmox returned for the storage (a plugin's own included), as text. Credentials never: a password and a keyring are blanked, and a key whose name looks like a credential is left out of other; digest is also left out when this read, any other storage.cfg section or the list read withheld a value. |
| GET | `/clusters/:cluster_id/storage/:storage_id/content` | `view:storage` | — | List what a storage pool holds — ISOs, templates, disk images and backups — with each volume's volid, format, size, ctime, content and vmid, and, as Proxmox lists them, vtype (vm-vol, vm-state, ct-vol), a linked clone's parent, used, approximate_size (in place of size where Proxmox can only estimate it, as for an inactive qcow2 LV on LVM), and a backup's notes (first line), protected, encrypted (with encryption_fingerprint where PBS names the key) and verify_state (ok or failed, with verified_at: when that task started, epoch seconds); PBS only. |
| DELETE | `/clusters/:cluster_id/storage/:storage_id/content/*` | `delete:storage` | not declared | Delete one volume from a storage pool. The volume id is the greedy wildcard tail of the path — percent-encoded, and the reason this route cannot be declared, since a parameter schema cannot describe a wildcard. A disk image whose guest still exists is refused with 409, as Proxmox's own GUI refuses it, unless the store is not shared and that guest lives on another node; 503 when the guest lookup fails |
| POST | `/clusters/:cluster_id/storage/:storage_id/download-url` | `manage:storage` | body: `content` `url` `checksum?` `checksum_algorithm?` `decompression_algorithm?` `filename?` `verify_certificates?` | Download a URL into a storage pool as an ISO, CT template or OVA, on the node the storage row names. The NODE makes the outbound request, and it runs as a background task. |
| GET | `/clusters/:cluster_id/storage/:storage_id/identity` | `view:storage` | — | Read a storage's identity from Proxmox: {id, type}. For a PBS storage the id is the server's instance id, and pbs_server_id names the registered PBS server with that instance id when the caller may view it. Needs Proxmox VE 9.2 and, for the instance id, Proxmox Backup Server 4.1.10; answers 501 where Proxmox VE lacks it. |
| POST | `/clusters/:cluster_id/storage/:storage_id/oci-pull` | `manage:storage` | body: `reference` `file_name?` | Pull an OCI image into a storage pool as a CT template. Runs as a background skopeo task on the node, and needs Proxmox VE 9.1 or newer with skopeo installed. |
| GET | `/clusters/:cluster_id/storage/:storage_id/oci-tags` | `manage:storage` | query: `reference` | List the tags of an OCI repository, as strings, for the OCI pull's tag picker. The pool's node runs skopeo against the registry the reference names, so it needs skopeo and Proxmox VE 9.1 or newer; requires manage:storage, as the pull does. |
| GET | `/clusters/:cluster_id/storage/:storage_id/rrddata` | `view:storage` | query: `timeframe` `cf?` | Read a storage's history from Proxmox's own RRD history (the series its web interface charts as Usage: total and used, in bytes), not from Nexara's collected metrics, read on the node the pool's row belongs to. |
| POST | `/clusters/:cluster_id/storage/:storage_id/upload` | deferred | — | Upload an ISO, CT template or OVA to a storage pool as multipart/form-data, with the fields in the order content, filesize, checksum-algorithm, checksum, file. checksum-algorithm (md5, sha1, sha224, sha256, sha384 or sha512) and checksum go together or not at all (else 400): Proxmox's task then checks the file and fails on a mismatch. The body is streamed straight to Proxmox rather than buffered. Requires manage:storage for an ISO or CT template, and either manage:storage or manage:vm_import for an OVA (content=import). |

<!-- END GENERATED ROUTES: Storage -->

Creating or updating a `pbs` storage with `params.encryption-key` set to
`autogen` makes Proxmox generate a new client encryption key, and only that
response carries it, as `generated_encryption_key`, sent with
`Cache-Control: no-store`. A key the caller supplies is not echoed back, and
reading the storage config returns the key's fingerprint, not the key. Nexara
keeps no copy and Proxmox keeps one only on the cluster, so save it elsewhere:
without it, backups encrypted with it cannot be restored if the cluster is lost,
unless they were made while the storage had a master key whose private half you
hold.

### VM Import

Import VMs from ESXi/vCenter sources or OVA/OVF appliances. Reads require `view:vm_import`, mutations `manage:vm_import`, except where noted.

<!-- BEGIN GENERATED ROUTES: VM Import -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| POST | `/clusters/:cluster_id/import-metadata` | `view:vm_import` | body: `node` `storage` `volume` | Parse an importable OVA, OVF or ESXi guest and return the guest definition the wizard pre-fills from it. POST rather than GET because the source volume id carries slashes and colons. 400, in Proxmox's words, for a volume it cannot read as a guest, such as a bare disk image. |
| GET | `/clusters/:cluster_id/query-url-metadata` | `manage:storage` | query: `url` `node?` `verify-certificates?` | Ask a node what a remote download's filename, size and MIME type are, so the import wizard and a storage's Download from URL can pre-fill them before the download. Requires manage:storage rather than manage:vm_import: the node makes the outbound request, which is the same capability the download endpoint needs and one manage:vm_import deliberately does not carry. |
| GET | `/clusters/:cluster_id/vm-import-sources` | `view:vm_import` | — | List the cluster's import-capable storages and ESXi sources, each with an online node it can be browsed from. Read from Proxmox's live storage config rather than Nexara's inventory, so a just-registered source appears immediately. |
| DELETE | `/clusters/:cluster_id/vm-import-sources/:storage` | `manage:vm_import` | — | Remove an import source. An ESXi source, or a store holding nothing but imports, is deleted; a store that holds other content too keeps its definition and loses only the import content type, which requires manage:storage as well. Refused for a storage that is not an import source. Both checks run against Proxmox's live config, so a role holding only manage:vm_import cannot delete or change production storage through this route. Refused with 409 while a pending or running import that Nexara started reads from the source: it would fail with it. |
| GET | `/clusters/:cluster_id/vm-import-sources/content` | `view:vm_import` | query: `node` `storage` | List the importable volumes and guests on one import source, as seen from one node. The node is one the source listing already resolved to be online, which is what lets a shared source be browsed while its inventory-owning node is down. |
| POST | `/clusters/:cluster_id/vm-import-sources/enable-content` | `manage:storage` | body: `storage` | Add the "import" content type to an existing storage, merging it into the storage's current content list rather than replacing it. Requires manage:storage rather than manage:vm_import: changing what a storage is used for is a storage-management action. |
| POST | `/clusters/:cluster_id/vm-import-sources/esxi` | `manage:vm_import` | body: `password` `server` `storage` `username` `nodes?` `port?` `skip_cert_verification?` | Register an ESXi or vCenter host as an import source, so its guests become importable. Proxmox stores the credentials under /etc/pve/priv; Nexara never logs or returns them. |
| GET | `/clusters/:cluster_id/vm-imports` | `view:vm_import` | query: `limit?` `offset?` | List the cluster's import jobs, newest first. |
| POST | `/clusters/:cluster_id/vm-imports` | `manage:vm_import` and `manage:vm` | body: `node` `storage` `target_node` `target_storage` `volume` `agent?` `bios?` `bridge?` `cores?` `cpu_type?` `description?` `disk_format?` `firewall?` `live_import?` `mac_address?` `machine?` `memory?` `mtu?` `multiqueue?` `name?` `net_model?` `numa?` `onboot?` `os_type?` `pool?` `rate_limit?` `scsihw?` `sockets?` `source_acquisition?` `source_format?` `start_after?` `tags?` `vlan_tag?` `vmid?` `working_storage?` | Start an import. Records the job, dispatches Proxmox's create-with-import-from call against the target node and returns the job; the disk conversion runs as a background task the scheduler reconciles. An import creates a VM, so it requires manage:vm as well as manage:vm_import, as creating a VM does. 400, in Proxmox's words, for a volume it cannot read as a guest, such as a bare disk image. |
| GET | `/clusters/:cluster_id/vm-imports/:id` | `view:vm_import` | — | Get one import job. A job belonging to another cluster answers 404. |
| POST | `/clusters/:cluster_id/vm-imports/:id/cancel` | `manage:vm_import` | body: `delete_vm?` | Cancel a pending or running import. Best-effort: the running Proxmox task is asked to stop, and delete_vm additionally destroys the partially-created guest, which also needs delete:vm. A live import's VM runs while it imports and stops with its task, so cancelling one also needs execute:vm. An import whose create never reached Proxmox (no UPID yet) has no guest of its own, and delete_vm destroys nothing there. |

<!-- END GENERATED ROUTES: VM Import -->

### Windows Guest Tools

Tracks the virtio-win drivers and QEMU guest agent installed inside Windows
guests, and stages updates to them. Reads need `view:guest_tools`, policy
changes `manage:guest_tools`, and staging or cancelling an update
`execute:guest_tools`.

Nothing here runs the installer through `guest-exec`: installing the tools
restarts QEMU-GA, which is the very channel the install would be driven through,
so a direct run kills its own session mid-install. Instead a script is written
into the guest and registered as a scheduled task running as SYSTEM, which
executes detached — at the next boot, or immediately on request — leaving a
result file Nexara reads back. That is both the workaround and the natural
implementation of "update on reboot".

Cluster `mode` is `disabled` (default), `report` (detect only, never write into a
guest) or `staged` (detect and stage updates). Per-guest state moves
`idle → staging → staged → running → succeeded` or `failed`.

<!-- BEGIN GENERATED ROUTES: Guest Tools -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/guest-tools/config` | `view:guest_tools` | — | Read the cluster's Windows guest tools update policy, or disabled defaults when none is stored. |
| PUT | `/clusters/:cluster_id/guest-tools/config` | `manage:guest_tools` | body: `mode` `max_concurrent?` `snapshot_before?` `target_version?` | Change the cluster's Windows guest tools update policy. mode is required; the rest keep their stored values when omitted. |
| GET | `/clusters/:cluster_id/guest-tools/guests` | `view:guest_tools` | — | List every Windows guest in the cluster with its guest tools state, including guests never probed and guests excluded by policy. |
| POST | `/clusters/:cluster_id/guest-tools/guests/:vmid/detect` | `view:guest_tools` | — | Probe one guest for its installed guest tools version now. Read-only inside the guest, which is why it is view:guest_tools rather than execute. |
| PUT | `/clusters/:cluster_id/guest-tools/guests/:vmid/policy` | `manage:guest_tools` | body: `excluded?` `note?` `target_version?` | Write a per-guest guest tools override: pin a version, leave a note, or exclude the guest entirely. |
| POST | `/clusters/:cluster_id/guest-tools/guests/:vmid/update` | `execute:guest_tools` | body: `run_now?` | Stage a guest tools update for the guest's next boot, or run it immediately with run_now. |
| DELETE | `/clusters/:cluster_id/guest-tools/guests/:vmid/update` | `execute:guest_tools` | — | Clear a staged guest tools update from a guest before it fires. |

<!-- END GENERATED ROUTES: Guest Tools -->

### virtio-win ISOs

Acquires the ISO an update installs from. Gated on the **storage** grants
(`view:storage` / `manage:storage`) rather than the guest-tools ones, because
downloading writes into a Proxmox storage.

<!-- BEGIN GENERATED ROUTES: virtio-win -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| POST | `/clusters/:cluster_id/virtio-win/check` | `manage:storage` | — | Run the cluster's scheduled virtio-win check now: refresh the catalog, then reconcile the storage against the target. Refused when auto-download is off for the cluster — use the download endpoint to fetch without opting in. |
| GET | `/clusters/:cluster_id/virtio-win/config` | `view:storage` | — | Read the cluster's virtio-win auto-download policy, or disabled defaults when none is stored. |
| PUT | `/clusters/:cluster_id/virtio-win/config` | `manage:storage` | body: `check_schedule?` `check_timezone?` `enabled?` `node?` `prune_enabled?` `storage?` `target_version?` | Change the cluster's virtio-win auto-download policy. A storage is required once auto-download is enabled, and an unparseable schedule is refused rather than silently falling back to the six-hourly default. |
| POST | `/clusters/:cluster_id/virtio-win/download` | `manage:storage` | body: `version?` | Download one virtio-win ISO to the cluster's configured storage now. Answers already_present or already_running rather than an error when the intent is already satisfied. |
| GET | `/clusters/:cluster_id/virtio-win/downloads` | `view:storage` | query: `limit?` | List the cluster's virtio-win download history, newest first. |
| GET | `/virtio-win/mirror` | `view:storage` | — | Read the instance-wide virtio-win download source, alongside what it resolves to and what upstream would be. |
| PUT | `/virtio-win/mirror` | `manage:settings` | body: `allow_insecure?` `allow_private_address?` `base_url?` | Point virtio-win downloads at a mirror, for air-gapped installs. Answers 422 with a confirmation code for a plain-http source or one resolving to a private address; re-submit with the matching allow\_ flag to proceed. |
| GET | `/virtio-win/releases` | `view:storage` | — | List the known upstream virtio-win releases. Each one's iso_url is rebuilt against the download source in force rather than served from the row, so a mirror configured after discovery is reflected here. |

<!-- END GENERATED ROUTES: virtio-win -->

The release catalogue is global — every cluster sees the same upstream list.
Upstream publishes **no ISO checksum** (its `CHECKSUM` file covers only the
RPMs), so a downloaded ISO is not hash-verified — which is why the source base
URL should be HTTPS. Downloads are dispatched asynchronously and reconciled from
their UPID, so a pass survives a Nexara restart.

**Check schedule.** The config carries `check_schedule` (a five-field cron
expression; empty means every six hours, counted from the last check) and
`check_timezone` (an IANA zone; empty means the server's own). `next_check_at`
is when the next one is due — `null` reads as *due now*, which is what a
just-enabled cluster and a config upgraded in place both carry.

Rejected on write rather than stored: an unparseable expression, an unknown
zone, and an expression that parses but never comes round (`0 3 31 4 *` —
April 31, and the Feb 30 / Sep 31 variants). The last is not pedantry: the cron
library range-checks each field on its own, accepts the date, and then answers
"next occurrence" with the zero time — which as a `next_check_at` is
permanently in the past, i.e. due on every tick forever.

`POST .../check` refreshes the catalogue from the source and reconciles the
cluster's storage, downloading only if the target ISO is missing; it records the
outcome exactly as the scheduler does, so the next check moves to its next slot.
It answers `{"config": …}`, plus `"download"` when one was dispatched.

**Download source.** `PUT /virtio-win/mirror` takes `{"base_url": …}` and
replaces `fedorapeople.org` for both discovery and the URL handed to the node.
It is instance-wide — the catalogue it fills is global — which is why writing it
needs `manage:settings` rather than `manage:storage`; reading it needs only
`view:storage`. The mirror is expected to mirror the upstream layout, so that
`<base>/archive-virtio/virtio-win-<version>/` holds each ISO.

Two shapes need an explicit confirmation, each returned as a `422` the caller
re-submits with a flag: `insecure_source_confirm_required` for a plain-HTTP base
(`allow_insecure: true`), and `private_address_confirm_required` for one
resolving to a private or loopback address (`allow_private_address: true`) — the
normal case for an internal mirror. Cloud-metadata and other never-routable
addresses are a `400` and cannot be confirmed through. The key is reserved
against the generic settings endpoints, so it cannot be written unvalidated.

### Proxmox Access Control

Manages a **cluster's own** Proxmox users, API tokens, groups, roles and ACLs —
distinct from Nexara's local users and roles under `/rbac` and `/admin`.

Reads need `view:access`; writes need `manage:access`, which is granted only to
the built-in Admin role by default (it can mint a token with cluster-wide
Administrator rights, which bypasses Nexara's own RBAC).

Realm writes (create, change, remove) need `manage:access` and, for Nexara's token,
the `Realm.Allocate` privilege, which no bundled Proxmox role except `Administrator`
carries. The bind password, an OpenID client key and a Yubico API key are write-only:
never returned, logged or audited. A realm read answers a `save_token` to a writer,
which a change sends back so it is refused with 409 if the realm file moved; a
stored credential only goes to the address it was saved for, so moving a server,
issuer or Yubico URL without sending the credential again is refused with 400. A
realm's
`tfa` is returned as its type only (`yubico` or `oath`, or empty when there is
none), as in Proxmox's own realm list. The single read adds `tfa_options`, the rest
of that setting but its key (a TOTP realm's `digits` and `step`, a Yubico realm's
`id` and `url`; absent when the setting has none or does not parse), and the keys
Proxmox stores for the realm's type under Proxmox's names: for LDAP and Active
Directory `server1`, `server2`, `port`, `mode`, `secure`, `verify`, `sslversion`,
`capath`, `cert`, `certkey` (paths, not the files), `base_dn`, `bind_dn`,
`user_attr`, `filter`, `user_classes`, `group_dn`, `group_filter`, `group_classes`,
`group_name_attr`, `sync_attributes`, `sync-defaults-options`, `case-sensitive` and
`domain`; for OpenID Connect `issuer-url`, `client-id`, `autocreate`,
`username-claim`, `scopes`, `prompt`, `acr-values`, `groups-claim`,
`groups-autocreate`, `groups-overwrite`, `query-userinfo` and `audiences`. The
OpenID client key, the Yubico API key and the LDAP bind password are never
returned, and neither is the `digest` of the file that holds them.

<!-- BEGIN GENERATED ROUTES: Proxmox Access Control -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/access/acl` | `view:access` | — | List the cluster's access control entries: which role each user, group or token holds on which path. |
| PUT | `/clusters/:cluster_id/access/acl` | `manage:access` | query: `force?`<br>body: `path` `roles` `delete?` `groups?` `propagate?` `tokens?` `users?` | Grant roles on an ACL path, or revoke them with delete=true — Proxmox uses one endpoint for both directions and the audit trail follows suit. At least one of users, groups or tokens must name a subject. A grant or revoke for Nexara's own token, its user or one of the user's groups requires ?force=true: either direction can take away what the token may do. |
| GET | `/clusters/:cluster_id/access/domains` | `view:access` | — | List the cluster's authentication realms. |
| POST | `/clusters/:cluster_id/access/domains` | `manage:access` | body: `realm` `type` `acknowledge_insecure_tls?` `acr-values?` `audiences?` `autocreate?` `base_dn?` `bind_dn?` `case-sensitive?` `check_connection?` `client-id?` `client-key?` `comment?` `default?` `domain?` `filter?` `group_classes?` `group_dn?` `group_filter?` `group_name_attr?` `groups-autocreate?` `groups-claim?` `groups-overwrite?` `issuer-url?` `mode?` `password?` `port?` `prompt?` `query-userinfo?` `scopes?` `server1?` `server2?` `sync-defaults-options?` `sync_attributes?` `tfa?` `user_attr?` `user_classes?` `username-claim?` `verify?` | Add an LDAP, Active Directory or OpenID Connect realm, as Proxmox's Add. Its settings are Proxmox's own names, each the kind's own (a ldap setting on an openid realm is a 400); ldap needs server1, base_dn and user_attr, ad server1 and domain, openid issuer-url and client-id. The bind password, the OpenID client key and a Yubico API key are write-only: never returned, logged or audited (the audit row names what was sent). A connection that is not encrypted, or is not verified, is refused with 422 until acknowledge_insecure_tls. Needs Proxmox's Realm.Allocate, which is the manage:access permission here. |
| GET | `/clusters/:cluster_id/access/domains/:realm` | `view:access` | — | Get one realm's configuration, without its secrets. realm, type, comment, default and tfa are as in the realm list: tfa is the two-factor type alone (yubico or oath, or empty when there is none). tfa_options holds the rest of that setting but its key: a TOTP realm's digits and step, a Yubico realm's API id and url; it is left out when the setting has none or does not parse. Beside them come the keys Proxmox stores for the realm's type, under Proxmox's names: an LDAP or Active Directory realm's servers, port, mode, TLS settings, base and bind DN, user and group attributes, filters and classes, sync_attributes, sync-defaults-options, case-sensitive and domain; an OpenID Connect realm's issuer-url, client-id, autocreate, username-claim, scopes, prompt, acr-values, groups-claim, groups-autocreate, groups-overwrite, query-userinfo and audiences. The OpenID client key, the Yubico API key and the LDAP bind password are never returned, and neither is the digest of the configuration file that holds them. A caller with manage:access also gets save_token, a token for the file as it is (send it back to PUT so the write is refused if the file changed), and client_key_set and tfa_key_set: whether those two keys are stored. |
| PUT | `/clusters/:cluster_id/access/domains/:realm` | `manage:access` | body: `acknowledge_insecure_tls?` `acr-values?` `audiences?` `autocreate?` `base_dn?` `bind_dn?` `case-sensitive?` `check_connection?` `client-id?` `client-key?` `comment?` `default?` `delete?` `domain?` `filter?` `group_classes?` `group_dn?` `group_filter?` `group_name_attr?` `groups-autocreate?` `groups-claim?` `groups-overwrite?` `issuer-url?` `mode?` `password?` `port?` `prompt?` `query-userinfo?` `save_token?` `scopes?` `server1?` `server2?` `sync-defaults-options?` `sync_attributes?` `tfa?` `user_attr?` `user_classes?` `username-claim?` `verify?` | Change a realm, as Proxmox's Edit: only the settings named, and delete clears the optional ones. pam and pve take comment, default and tfa. The bind password, the OpenID client key and a Yubico API key are write-only: never returned, logged or audited (the audit row names what was sent). A stored credential only ever goes to the address it was saved for: moving an LDAP or Active Directory realm's server1, server2, port, mode, verify or bind_dn (the bind password is assumed stored), an OpenID realm's issuer-url while a client key is stored, or a Yubico URL, without sending the credential again (or clearing it) is refused with 400 and audited. A Yubico key left out of tfa keeps the stored one. The write is pinned to the read the checks were made on, so Proxmox refuses it if the file moved since. A change that weakens the connection is refused with 422 until acknowledge_insecure_tls. |
| DELETE | `/clusters/:cluster_id/access/domains/:realm` | `manage:access` | query: `force?` | Remove a realm. Proxmox keeps its users, who can no longer sign in. pam and pve cannot be removed. The realm of the token Nexara authenticates with is refused with 409 unless force=true. |
| POST | `/clusters/:cluster_id/access/domains/:realm/sync` | `manage:access` | query: `force?`<br>body: `dry_run?` `enable_new?` `remove_vanished?` `scope?` | Sync an LDAP or Active Directory realm's users and groups into Proxmox, as a task whose UPID is answered. With dry_run nothing is written and the task log says what would be. Options not sent come from the realm's sync defaults. A sync that is not a dry run and removes anything (remove_vanished naming acl, entry or properties, sent or applied from the realm's defaults, which Nexara reads first; a realm it cannot read refuses the sync) deletes PVE users, groups or their ACL entries, which is the manage:access permission this route needs, as deleting a user is. A real sync of the realm of the token Nexara authenticates with, or a groups sync of a realm one of whose groups its user is in, is refused with 409 unless force=true, whatever remove_vanished says: the sync overwrites enable and expire and replaces group members. So is one that removes what vanished and would reach another realm: Proxmox takes a realm's users and groups by the @\<realm\> and -\<realm\> endings of their names, and before libpve-access-control 9.2.4 reads a "." in the realm id as any character, so a dotted id can match another realm's users (with users in scope; p.m matches pam) and an id can match another realm's groups (with groups in scope; ldap reaches test-ldap's). A sync with no scope, sent or in the realm's defaults, is refused with 400. Scope, remove_vanished and enable_new not sent are read from the realm's defaults and sent. Proxmox asks Realm.AllocateUser on the realm and User.Modify on /access/groups. Audited as pve_realm sync, or sync_preview for a dry run. |
| GET | `/clusters/:cluster_id/access/groups` | `view:access` | — | List the cluster's Proxmox groups with their member lists. |
| POST | `/clusters/:cluster_id/access/groups` | `manage:access` | body: `groupid` `comment?` | Create a Proxmox group. |
| GET | `/clusters/:cluster_id/access/groups/:groupid` | `view:access` | — | Get one Proxmox group and the users in it. |
| PUT | `/clusters/:cluster_id/access/groups/:groupid` | `manage:access` | body: `comment?` | Change a group's comment. Omitting it leaves the stored comment alone; sending it empty clears it. Membership is not edited here — a user's groups are a field on the USER. |
| DELETE | `/clusters/:cluster_id/access/groups/:groupid` | `manage:access` | query: `force?` | Delete a Proxmox group. ACL entries granted to it stop applying. Deleting a group the user of Nexara's own token is in requires ?force=true. |
| GET | `/clusters/:cluster_id/access/permissions` | `view:access` | query: `path?` `userid?` | Report a credential's effective permissions, as path -\> privilege -\> propagate. Without userid it is NEXARA's own cluster credential: Proxmox declares the underlying endpoint `user => 'all'`, so it answers even for a token that can do nothing else — which makes it a dependable capability probe: the UI can disable what will not work instead of surfacing a 403 after a form submit. With userid, a user or a full token id, it is that one's, which Proxmox answers only with Sys.Audit on /access, unless the id is Nexara's own token. path narrows either to one ACL path. |
| GET | `/clusters/:cluster_id/access/realm-sync-jobs` | `view:access` | — | List the realm sync jobs, with each one's last and next run (seconds since the epoch). |
| POST | `/clusters/:cluster_id/access/realm-sync-jobs` | `manage:access` | query: `force?`<br>body: `job_id` `realm` `schedule` `scope` `comment?` `enable-new?` `enabled?` `remove-vanished?` | Add a realm sync job, as Proxmox's Add: job_id, realm, schedule and scope are required. A job that is enabled runs on its own, so one for the realm of the token Nexara authenticates with (or a groups sync of a realm one of whose groups its user is in), or one that removes what vanished and would reach another realm's users or groups, as a sync is (a scope or removal left to the realm's defaults counts as both), is refused with 409 unless force=true, as a sync is. A job that removes (remove-vanished naming acl, entry or properties) deletes PVE users, groups or their ACL entries when it runs, which is the manage:access permission deleting a user needs. Needs Realm.AllocateUser on the realm and User.Modify on /access/groups. |
| GET | `/clusters/:cluster_id/access/realm-sync-jobs/:job_id` | `view:access` | — | Read one realm sync job. |
| PUT | `/clusters/:cluster_id/access/realm-sync-jobs/:job_id` | `manage:access` | query: `force?`<br>body: `comment?` `delete?` `enable-new?` `enabled?` `remove-vanished?` `schedule?` `scope?` | Change a realm sync job: only the options named. The realm cannot change. A job that is enabled runs on its own, so one for the realm of the token Nexara authenticates with (or a groups sync of a realm one of whose groups its user is in), or one that removes what vanished and would reach another realm's users or groups, as a sync is (a scope or removal left to the realm's defaults counts as both), is refused with 409 unless force=true, as a sync is. A job that removes (remove-vanished naming acl, entry or properties) deletes PVE users, groups or their ACL entries when it runs, which is the manage:access permission deleting a user needs. |
| DELETE | `/clusters/:cluster_id/access/realm-sync-jobs/:job_id` | `manage:access` | — | Remove a realm sync job and its run state. |
| GET | `/clusters/:cluster_id/access/roles` | `view:access` | — | List the cluster's roles and their privileges. The built-in Administrator role's privilege list is Proxmox's complete set of valid privileges, so a client can build a privilege picker from this response rather than hardcoding one that dates. |
| POST | `/clusters/:cluster_id/access/roles` | `manage:access` | body: `roleid` `privs?` | Create a custom Proxmox role. |
| GET | `/clusters/:cluster_id/access/roles/:roleid` | `view:access` | — | Get one role's privilege map. |
| PUT | `/clusters/:cluster_id/access/roles/:roleid` | `manage:access` | query: `force?`<br>body: `privs` `append?` | Replace a role's privilege list, or extend it with append=true. privs is REQUIRED rather than optional: an absent value would have to mean either "leave it alone" or "remove everything", and a client that forgot the field must not be able to disarm a role by accident. Send it empty to clear the role deliberately. A replacement that removes a privilege from a role granted to Nexara's own token, its user or one of the user's groups requires ?force=true; append=true never does. |
| DELETE | `/clusters/:cluster_id/access/roles/:roleid` | `manage:access` | query: `force?` | Delete a custom Proxmox role. Proxmox refuses to delete a built-in one; the roles listing marks those with special=true. Deleting a role granted to Nexara's own token, its user or one of the user's groups requires ?force=true. |
| GET | `/clusters/:cluster_id/access/tfa` | `view:access` | — | List the second factors Proxmox shows Nexara's token: every user's with User.Modify or Sys.Audit on /access/groups, else those of the groups' members it holds one on. Each user carries its entries (id, type, description, created, enable; never a key or a recovery code) and the lock state: totp-locked and tfa-locked-until, which is 0 when nothing is locked. |
| GET | `/clusters/:cluster_id/access/tfa/:userid` | `view:access` | — | List one user's second factors, as the listing shapes them. |
| GET | `/clusters/:cluster_id/access/tfa/:userid/:id` | `view:access` | — | Get one second factor of a user: 404 when it has none by that id. |
| GET | `/clusters/:cluster_id/access/token-policy` | `view:access` | — | The datacenter token policy the token dialogs follow (Proxmox VE 9.2.31): token_policy holds its six keys (require-expiry, max-lifetime, default-to-max-lifetime, disallow-expiry-extension, allow-extension-on-regenerate and require-privilege-separation), or is null when none is set and on an older Proxmox, and now is Nexara's clock in seconds since the epoch, by which the dialogs bound and prefill an expiry. Proxmox gives the policy to any caller. |
| GET | `/clusters/:cluster_id/access/users` | `view:access` | — | List the cluster's Proxmox users. Sorted by user id, because PVE builds several of these responses from an unsorted Perl hash and the order changes between requests. Each user carries its groups and its API tokens' metadata (tokens: userid, tokenid, comment, expire, privsep; never a secret, which Proxmox keeps apart). A user's keys field (legacy two-factor entries) can hold TOTP secrets, so it is never returned: has_keys says whether the field is set. |
| POST | `/clusters/:cluster_id/access/users` | `manage:access` | body: `userid` `comment?` `email?` `enable?` `expire?` `firstname?` `groups?` `keys?` `lastname?` `password?` | Create a Proxmox user. Omitting the password creates an account that cannot log in interactively, which is what a user that exists only to own an API token wants. |
| GET | `/clusters/:cluster_id/access/users/:userid` | `view:access` | — | Get one Proxmox user. Its groups arrive as an array here and as a comma-separated string in the listing — that difference is Proxmox's. Like the listing, it never returns the keys field, only has_keys. |
| PUT | `/clusters/:cluster_id/access/users/:userid` | `manage:access` | query: `force?`<br>body: `append?` `comment?` `email?` `enable?` `expire?` `firstname?` `groups?` `keys?` `lastname?` | Change a Proxmox user. Every field is optional and an omitted one is left alone; sending one EMPTY clears it. Disabling the account, giving it an expiry or rewriting its groups can stop its API tokens working, so those three require ?force=true when the account is the one Nexara authenticates with. A comment or e-mail change does not. |
| DELETE | `/clusters/:cluster_id/access/users/:userid` | `manage:access` | query: `force?` | Delete a Proxmox user and, with it, every API token it owns, and its second factors, group memberships and ACL entries. Deleting the account Nexara authenticates with requires ?force=true. root@pam is refused with 409 whatever force says, as Proxmox's own console refuses it. |
| GET | `/clusters/:cluster_id/access/users/:userid/tfa` | `view:access` | — | The second-factor types of a user: realm is the type its realm demands (oath or yubico), types the ones the user has configured. |
| GET | `/clusters/:cluster_id/access/users/:userid/tokens` | `view:access` | — | List the API tokens a Proxmox user owns. Secrets are never returned — Proxmox has no read-back endpoint for one. |
| GET | `/clusters/:cluster_id/access/users/:userid/tokens/:tokenid` | `view:access` | — | Get one API token's metadata: its comment, expiry and privilege-separation flag. Never its secret. |
| POST | `/clusters/:cluster_id/access/users/:userid/tokens/:tokenid` | `manage:access` | body: `comment?` `expire?` `privsep?` | Mint a Proxmox API token. The response carries the secret, and this is the only time it exists outside the cluster's own configuration — Proxmox will not show it again, and it is deliberately kept out of the audit row. Surface it to the operator immediately. |
| PUT | `/clusters/:cluster_id/access/users/:userid/tokens/:tokenid` | `manage:access` | query: `force?`<br>body: `comment?` `expire?` `privsep?` `regenerate?` | Change an API token's metadata, or regenerate its secret. A regeneration invalidates the previous secret immediately and returns the new one once, so regenerating the token Nexara authenticates with requires ?force=true. So does giving that token an expiry (any value but 0) or turning its privilege separation on: a separated token holds only what is granted to the token itself, and never more than its user holds, so that can only take permissions away. A comment change, an expiry of 0 and turning separation off do not. Answers in the create's shape: info holds the token as stored, and value and full-tokenid are set only when it was regenerated. |
| DELETE | `/clusters/:cluster_id/access/users/:userid/tokens/:tokenid` | `manage:access` | query: `force?` | Revoke an API token. Revoking the one Nexara authenticates with requires ?force=true. |
| PUT | `/clusters/:cluster_id/access/users/:userid/unlock-tfa` | `manage:access` | — | Unlock a user's second factors, locked after too many failed attempts. Answers was_locked: false when nothing was locked, including a user with no second factor at all, and 404 when the PVE user does not exist. Needs User.Modify on the user's group; the audit row names the user and whether it was locked. |

<!-- END GENERATED ROUTES: Proxmox Access Control -->

**Token secrets are returned exactly once.** Proxmox has no read-back endpoint,
so the `value` field in the create/regenerate response is the only copy that
will ever exist outside the cluster. It is deliberately excluded from audit
records.

**A user's `keys` are never returned.** Proxmox's `keys` field holds legacy
two-factor entries: YubiKey ids, or, on a realm with legacy OATH two-factor, the
TOTP shared secrets themselves. `view:access` is held by every Viewer, so the
user list and the single-user read omit it and carry `has_keys` instead —
`true` when Proxmox's `keys` field holds anything, which is not a measure of the
account's two-factor coverage. `keys` can still be written: send it on create or
update; on update an empty value clears it.

**Self-protection.** Deleting or regenerating the token Nexara authenticates
with, deleting the user that owns it, editing that user to disable it
(`enable=false`), give it an expiry (a non-zero `expire`) or change its groups
(any `groups` value), or editing that token to give it an expiry (a non-zero
`expire`) or turn privilege separation on (`privsep=true`) returns `409` with an
explanation, and `"error": "self_credential_conflict"` in place of `conflict`,
instead of proceeding. Append `?force=true` to override. A delete, a
regenerate or a disable cuts Nexara off at once, and an expiry does when it
arrives; a group change, or `privsep=true`, can take away permissions the token
relies on — a separated token holds only what is granted to the token itself, and
never more than its user holds, so only turning separation on can. The cluster
then shows as unreachable, or fails some actions with permission errors (403),
until its credentials are updated in Nexara or, for an edit, the edit is undone in
Proxmox. Other edits, a comment or e-mail change included, are not guarded, nor
are `privsep=false` and a token `expire` of `0`.

Four more routes take `?force=true` for changes that leave the token in place but
can take away what it may do: `PUT .../access/acl` naming the token, its user or
a group the user is in (a grant as well as a revoke); `DELETE
.../access/groups/:groupid` of a group the user is in; `PUT
.../access/roles/:roleid` that removes a privilege from a role an ACL entry
grants to the token, its user or one of the user's groups (`append=true`, or a
list that keeps every privilege, is never refused); and `DELETE
.../access/roles/:roleid` of such a role. For a token of `root@pam` only entries
for the token itself count. Paths are not compared and the token's privilege
separation is not read, so the check can refuse a change that would in fact
leave the token's permissions as they were. When Nexara cannot read the ACL, the
group or the user it needs, the answer is a `409` saying the check could not be
made, and `force=true` goes ahead. A cluster record it cannot read is `500` or
`404`, as above. Their audit rows carry `forced`, `true` whenever the request sent
`force=true` (on a role edit, only one without `append=true`).

If Nexara cannot read the cluster's record to check whether the credential is its
own, it refuses the guarded request without sending anything to Proxmox, so
nothing has changed: `500` (try again), or `404` if the cluster does not exist. A
request with `force=true` skips the check. Neither is a `409`.

The audit rows for deleting a user or token, updating a token and editing a user
carry `forced`: `true` whenever the request sent `force=true` on a delete or on an
update the guard covers (a regenerate, a non-zero token `expire`, `privsep=true`,
or one of the user edits above), on any account, so it does not mean the account
was Nexara's own or that the guard would have refused; a forced comment-only
edit, or a token update that is none of those, records `false`. A user edit's row
also carries `enable` and `expire` as sent, and `groups_changed: true` when it set
`groups`, each only when the request set it — never the e-mail, comment, names,
the two-factor keys field or the group list, since audit rows are readable by
every Viewer. A token update's row carries `regenerate` and, each only when the
request set it, `expire` and `privsep` as sent — never the comment.

A user create's row carries `userid` and `has_password` and, each only when the
request set that field, `enable` and `expire` as sent and `groups_set: true` —
never the password, e-mail, comment, names, the two-factor keys field or the
group list.

A token create's row and a group create's carry `comment_set`, whether a
non-empty comment was given, and a group update's `comment_changed`, whether the
request set the comment (`""` clears it) — never the comment's text.

### Metrics

<!-- BEGIN GENERATED ROUTES: Metrics -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/metric-servers` | `view:cluster` | — | List the cluster's external metric servers (InfluxDB, Graphite, OpenTelemetry). The InfluxDB token (token) and the OpenTelemetry headers (otel-headers) are blanked on every row — they are write-only. |
| POST | `/clusters/:cluster_id/metric-servers` | `manage:cluster` | body: `port` `server` `server_id` `type` `api-path-prefix?` `bucket?` `disable?` `influxdbproto?` `max-body-size?` `mtu?` `organization?` `otel-compression?` `otel-headers?` `otel-max-body-size?` `otel-path?` `otel-protocol?` `otel-resource-attributes?` `otel-timeout?` `otel-verify-ssl?` `path?` `proto?` `timeout?` `token?` `verify-certificate?` | Register an external metric server on the cluster. Proxmox first tests the connection to an enabled server, and to an OpenTelemetry one even when disabled, and saves nothing if that fails. The OpenTelemetry options are sent only when given, because a Proxmox VE older than 9.0 refuses each of them. |
| GET | `/clusters/:cluster_id/metric-servers/:server_id` | `view:cluster` | — | Get one metric server's configuration. The InfluxDB token and the OpenTelemetry headers are blanked — they are write-only. |
| PUT | `/clusters/:cluster_id/metric-servers/:server_id` | `manage:cluster` | body: `port` `server` `api-path-prefix?` `bucket?` `delete?` `disable?` `influxdbproto?` `max-body-size?` `mtu?` `organization?` `otel-compression?` `otel-headers?` `otel-max-body-size?` `otel-path?` `otel-protocol?` `otel-resource-attributes?` `otel-timeout?` `otel-verify-ssl?` `path?` `proto?` `timeout?` `token?` `verify-certificate?` | Update a metric server. Proxmox requires server and port on every update; any other field left out keeps its stored value, and delete names the options to reset, comma-separated. Proxmox first tests the connection, as on create. If that fails it keeps none of the update but a new or cleared InfluxDB token, which it writes before the test (InfluxDB.pm on_update_hook). A blank token or otel-headers keeps the stored one, and a change that would send it to another address (server, port, protocol or path, or a certificate check turned off) is refused (400) until the token or headers are sent again or deleted; an InfluxDB UDP server sends no token and is not gated. |
| DELETE | `/clusters/:cluster_id/metric-servers/:server_id` | `manage:cluster` | — | Remove a metric server from the cluster's status.cfg. |
| GET | `/clusters/:cluster_id/metrics` | `view:cluster` | query: `range?` | Return the cluster's historical CPU, memory and I/O series: CPU averaged over its nodes; memory, and the I/O counters differenced into per-second rates, as the cluster's totals. |
| GET | `/clusters/:cluster_id/nodes/:node_id/metrics` | `view:node` | query: `range?` | Return one node's historical CPU, memory and I/O series. The node must belong to the cluster in the path. |
| GET | `/clusters/:cluster_id/nodes/:node_id/pressure` | `view:node` | query: `range?` | Return one node's pressure stall series: per bucket, the peak share of time its tasks waited for CPU, IO or memory, percent. Proxmox VE 9 records these in the node's RRD at one-minute steps; a node on Proxmox VE 8 has none. The node must belong to the cluster in the path. |
| GET | `/clusters/:cluster_id/vms/:vm_id/metrics` | `view:vm` | query: `range?` | Return one guest's historical CPU, memory and I/O series. The guest must belong to the cluster in the path. |
| GET | `/clusters/:cluster_id/vms/:vm_id/pressure` | `view:vm` | query: `range?` | Return one guest's pressure stall series: per bucket, the peak share of time its tasks waited for CPU, IO or memory, percent, as Proxmox VE 9 reports it for a running guest each collection cycle. The guest must belong to the cluster in the path. |

<!-- END GENERATED ROUTES: Metrics -->

### Ceph

<!-- BEGIN GENERATED ROUTES: Ceph -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/ceph/config/db` | `manage:ceph` | — | Read Ceph's configuration database (`ceph config dump`): section, name, value, level, can_update_at_runtime and mask of each option, from the first member running Ceph. Needs manage:ceph, and each read is audited, because masking cannot be complete. A value under a name that holds a credential (a mgr module's password, an RGW secret or key), a JSON value holding such a key, or a value shaped like a cephx key, JWT or PEM block is never sent: value is empty and masked is true; masked is also true for a value whose URL had its userinfo or query removed. The token needs Sys.Audit or Datastore.Audit on /. |
| GET | `/clusters/:cluster_id/ceph/config/raw` | `manage:ceph` | — | Read the text of the cluster's ceph.conf, as {text}, from the first member running Ceph. Needs manage:ceph, and each read is audited, because masking cannot be complete. The value of any key that names a credential (password, secret, token, key) and any PEM block is replaced by (set), and the userinfo and query of a URL in it likewise. The token needs Sys.Audit or Datastore.Audit on /. |
| GET | `/clusters/:cluster_id/ceph/crush` | `view:ceph` | — | Read the CRUSH map in crushtool's text form, as {text}, from the first member running Ceph. The token needs Sys.Audit or Datastore.Audit on /. |
| GET | `/clusters/:cluster_id/ceph/flags` | `view:ceph` | — | Read the global OSD flags the cluster's API node lists, each with its name, Proxmox's description and whether it is set (flags, in Proxmox's order); noautoscale is listed only by a node on Proxmox VE 9.2.23 or later. rolling_update_running says whether a rolling update is running on the cluster, which holds noout itself; it is sent only to a caller who may view rolling updates. The token needs Sys.Audit on /. |
| PUT | `/clusters/:cluster_id/ceph/flags` | `manage:ceph` | body: `noautoscale?` `nobackfill?` `nodeep-scrub?` `nodown?` `noin?` `noout?` `norebalance?` `norecover?` `noscrub?` `notieragent?` `noup?` `pause?` | Set or clear global OSD flags, only the ones named; a flag left out stays as it is, and Proxmox skips one already in the state asked for. At least one is required. Flags have cluster-wide effect: pause stops all client reads and writes, and noout, noin, nodown, noup, nobackfill, norebalance and norecover hold back Ceph's own recovery and failure handling. Proxmox runs it as a task (cephsetflags), so the answer is 202 with the UPID. noautoscale needs Proxmox VE 9.2.23 on the API node; an older node refuses it. The token needs Sys.Modify on /. |
| GET | `/clusters/:cluster_id/ceph/fs` | `view:ceph` | — | List the cluster's CephFS filesystems and the pools backing them: name, metadata_pool and data_pool (the first) and, from Proxmox VE 9.2, metadata_pool_id, data_pools (every data pool) and data_pool_ids. |
| POST | `/clusters/:cluster_id/ceph/fs` | `manage:ceph` | body: `add-storage?` `name?` `pg_num?` | Create a CephFS. Proxmox refuses unless a metadata server is running and one of them is on standby (create another first), and when the name or either pool exists. The work is a task, so the answer is 202 with its upid. |
| DELETE | `/clusters/:cluster_id/ceph/fs/:name` | `manage:ceph` | query: `remove-pools?` `remove-storages?` | Destroy a CephFS (Proxmox VE 9.1.18; an older node answers with its own refusal). Irreversible; Nexara refuses with 409 while an enabled cephfs storage uses it (its fs-name is this file system, or it has none) unless remove-storages is also set, which Proxmox then checks itself; with remove-pools the metadata and data pools and everything in them go too. Not offered in Proxmox's GUI. The answer is 202 with the task's upid. |
| PUT | `/clusters/:cluster_id/ceph/health-mute/:code` | `manage:ceph` | body: `value` `sticky?` `ttl?` | Mute or unmute one Ceph health check, as Proxmox's Mute and Unmute do (Proxmox VE 9.2.12). A muted check stays listed but no longer counts towards the cluster's health. value=true mutes, false unmutes; ttl (Ceph's durations, such as 2h or 1d12h; omitted means no expiry) and sticky (keep the mute although the check gets worse) apply to a mute only and are not sent for an unmute. Ceph refuses a check it does not currently raise and a zero duration, relayed as 400. The token needs Sys.Modify on /, and the node behind the cluster's API address must run Ceph. |
| GET | `/clusters/:cluster_id/ceph/log` | `view:ceph` | query: `limit?` `node?` `start?` | Read a page of the Ceph cluster log (/var/log/ceph/ceph.log) of one node, as node, lines ({n, t}) and total. start -1, the default, is the newest page. 409 for a node that runs no Ceph. The token needs Sys.Syslog on /nodes/{node}. |
| GET | `/clusters/:cluster_id/ceph/managers` | `view:ceph` | — | List the cluster's Ceph managers: name, host, addr, state (active or standby, stopped or unknown for a configured one Ceph does not see), ceph_version, ceph_version_short, service (its systemd unit is enabled) and direxists. |
| POST | `/clusters/:cluster_id/ceph/managers` | `manage:ceph` | body: `node` `name?` | Create a Ceph manager on a node of the cluster (the node must have Ceph installed and initialised, else Proxmox's text is relayed). The answer is 202 with the task's upid. |
| DELETE | `/clusters/:cluster_id/ceph/managers/:name` | `manage:ceph` | query: `override_ceph_safety?` | Destroy one Ceph manager on its host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 202 with the task's upid. Proxmox stops the daemon first, so Nexara applies the manager Stop rule: destroying the active manager while none is on standby is refused with 409 ceph_not_ok_to_stop, and override_ceph_safety=true proceeds anyway. |
| POST | `/clusters/:cluster_id/ceph/managers/:name/restart` | `manage:ceph` | body: `override_ceph_safety?` | Restart one Ceph manager's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. Stopping or restarting the active manager while no manager is on standby is refused with 409 ceph_not_ok_to_stop (Proxmox's own rule: it would cause a manager outage), and override_ceph_safety=true proceeds anyway. |
| POST | `/clusters/:cluster_id/ceph/managers/:name/start` | `manage:ceph` | — | Start one Ceph manager's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. |
| POST | `/clusters/:cluster_id/ceph/managers/:name/stop` | `manage:ceph` | body: `override_ceph_safety?` | Stop one Ceph manager's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. Stopping or restarting the active manager while no manager is on standby is refused with 409 ceph_not_ok_to_stop (Proxmox's own rule: it would cause a manager outage), and override_ceph_safety=true proceeds anyway. |
| GET | `/clusters/:cluster_id/ceph/mds` | `view:ceph` | — | List the cluster's Ceph metadata servers: name, host, addr, state (Ceph's up:active, up:standby, up:standby-replay, or stopped or unknown), rank (-1 for a standby), standby_replay, fs_name (absent for a standby), ceph_version, ceph_version_short, service and direxists. |
| POST | `/clusters/:cluster_id/ceph/mds` | `manage:ceph` | body: `node` `name?` | Create a Ceph metadata server on a node of the cluster (the node must have Ceph installed and initialised, else Proxmox's text is relayed). The answer is 202 with the task's upid. The id cannot start with a number (400). A filesystem needs a standby one, so create another per host before a CephFS. |
| DELETE | `/clusters/:cluster_id/ceph/mds/:name` | `manage:ceph` | query: `override_ceph_safety?` | Destroy one Ceph metadata server on its host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 202 with the task's upid. Proxmox stops the daemon first, so Nexara asks Ceph what a Stop asks (cmd-safety, unless the daemon is already stopped): the only active metadata server is refused with 409 ceph_not_ok_to_stop, an unanswered question with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. |
| POST | `/clusters/:cluster_id/ceph/mds/:name/restart` | `manage:ceph` | body: `override_ceph_safety?` | Restart one Ceph metadata server's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. For a metadata server that is not already stopped, Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a "not safe" answer, such as the last monitor or the last active metadata server, is refused with 409 ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. |
| POST | `/clusters/:cluster_id/ceph/mds/:name/start` | `manage:ceph` | — | Start one Ceph metadata server's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. |
| POST | `/clusters/:cluster_id/ceph/mds/:name/stop` | `manage:ceph` | body: `override_ceph_safety?` | Stop one Ceph metadata server's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. For a metadata server that is not already stopped, Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a "not safe" answer, such as the last monitor or the last active metadata server, is refused with 409 ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. |
| GET | `/clusters/:cluster_id/ceph/metadata` | `view:ceph` | query: `scope?` | Read Ceph's metadata: the monitors, managers and metadata servers (id as name@host, host, address, ceph_version, ceph_version_short, service), the OSDs (id, host, versions, objectstore) and the Ceph version installed on each node (nodes: version, parts, buildcommit). It is answered by the node behind the cluster's API address, which must run Ceph unless scope is versions. The token needs Sys.Audit or Datastore.Audit on /. |
| GET | `/clusters/:cluster_id/ceph/metrics` | `view:ceph` | query: `timeframe?` | Read the collected Ceph cluster metrics over a window, downsampled to a fixed bucket width. |
| GET | `/clusters/:cluster_id/ceph/monitors` | `view:ceph` | — | List the cluster's Ceph monitors, each with name, host, addr, rank, quorum, ceph_version and ceph_version_short. state is running (in the quorum), stopped (its unit enabled but out of the quorum) or unknown; service says whether its systemd unit is enabled and direxists whether its data directory exists on the host. |
| POST | `/clusters/:cluster_id/ceph/monitors` | `manage:ceph` | body: `node` `mon-address?` `name?` | Create a Ceph monitor on a node of the cluster (the node must have Ceph installed and initialised, else Proxmox's text is relayed). The answer is 202 with the task's upid. Proxmox makes the first monitor's manager as well. mon-address overrides the detected address(es), which must be in Ceph's public network. While another monitor create or destroy that Nexara tracked is still running, 409. |
| DELETE | `/clusters/:cluster_id/ceph/monitors/:name` | `manage:ceph` | query: `override_ceph_safety?` | Destroy one Ceph monitor on its host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 202 with the task's upid. Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety with action destroy, needing Sys.Audit on /), as Proxmox's GUI does: a "not safe" answer is refused with 409 ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. Proxmox refuses the last monitor of the cluster itself, whatever is sent. While another monitor create or destroy that Nexara tracked is still running, 409. |
| POST | `/clusters/:cluster_id/ceph/monitors/:name/restart` | `manage:ceph` | body: `override_ceph_safety?` | Restart one Ceph monitor's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. For a monitor that is not already stopped, Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a "not safe" answer, such as the last monitor or the last active metadata server, is refused with 409 ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. |
| POST | `/clusters/:cluster_id/ceph/monitors/:name/start` | `manage:ceph` | — | Start one Ceph monitor's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. |
| POST | `/clusters/:cluster_id/ceph/monitors/:name/stop` | `manage:ceph` | body: `override_ceph_safety?` | Stop one Ceph monitor's daemon on its own host, found in Ceph's list first (404 for a name that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid. For a monitor that is not already stopped, Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a "not safe" answer, such as the last monitor or the last active metadata server, is refused with 409 ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. |
| POST | `/clusters/:cluster_id/ceph/nodes/:node_name/restart-bulk` | `manage:ceph` | body: `dry_run` `force?` `only_outdated?` `resume?` `set_noout?` `timeout?` | Rolling restart of the OSDs of one node (Proxmox VE 9.2.5), each after Ceph reports the previous one back up and the next safe to stop. Aborting the task clears the noout it set. Proxmox runs it as a task, so the answer is 202 with the UPID; the task log holds the plan, the health checks it stepped over and the sub-task UPIDs. The token needs Sys.Modify on /. |
| GET | `/clusters/:cluster_id/ceph/osds` | `view:ceph` | — | List the cluster's OSDs, flattened out of the CRUSH tree with each one's host. Each carries id, name, host, status, up, in and crush_weight and, when Proxmox reports them, device_class, osdtype (bluestore or filestore), blfsdev, dbdev, waldev, reweight, pgs, total_space and bytes_used (bytes), percent_used (0-100), apply_latency_ms, commit_latency_ms, ceph_version, ceph_version_short and host_version (the Ceph version installed on the OSD's host). |
| POST | `/clusters/:cluster_id/ceph/osds/:osd_id/in` | `manage:ceph` | — | Mark an OSD in, returning it to the CRUSH map. Applied immediately; no task is spawned. |
| GET | `/clusters/:cluster_id/ceph/osds/:osd_id/lv-info` | `view:ceph` | query: `type?` | Read the logical volume behind one of an OSD's devices from its own host: creation_time, lv_name, lv_path, lv_size, lv_uuid and vg_name. type defaults to block on Proxmox. |
| GET | `/clusters/:cluster_id/ceph/osds/:osd_id/metadata` | `view:ceph` | — | Read one OSD's details from its own host, as Proxmox's OSD details window does: the osd (hostname, id, mem_usage, osd_data, osd_objectstore, version, the four addresses, and pid while the unit runs and encrypted on newer Proxmox) and its devices (block, db, wal). |
| POST | `/clusters/:cluster_id/ceph/osds/:osd_id/out` | `manage:ceph` | — | Mark an OSD out, draining its data onto the rest of the cluster. Applied immediately; no task is spawned. |
| GET | `/clusters/:cluster_id/ceph/osds/:osd_id/preflight` | `view:ceph` | query: `action?` | Assess what a lifecycle action would cost this OSD's cluster in redundancy, weighing what would still serve data against the pools' size and min_size. The redundancy verdict is advisory and never refuses an action, and a failure to read the pools' configuration does not block it: the gap is flagged instead. For stop and restart the answer also carries ceph_safety: Ceph's own cmd-safety verdict on stopping an OSD that is up, which the stop and restart endpoints ask themselves and refuse on until override_ceph_safety is sent. It is asked of the OSD's host (the token needs Sys.Audit on /) and has asked, safe, status and error; asked is false for an OSD that is already down. |
| POST | `/clusters/:cluster_id/ceph/osds/:osd_id/restart` | `manage:ceph` | body: `override_ceph_safety?` | Restart an OSD's daemon on its own host. For an OSD that is up, Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a "not safe" answer is refused with 409 ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. A down OSD is not asked. |
| POST | `/clusters/:cluster_id/ceph/osds/:osd_id/scrub` | `manage:ceph` | body: `deep?` | Ask Ceph to scrub one OSD, a deep scrub with deep. Sent to the OSD's own host. Proxmox runs a monitor command and answers at once, so no task is spawned; the scrub itself runs in the background and can slow the cluster while it does. |
| POST | `/clusters/:cluster_id/ceph/osds/:osd_id/start` | `manage:ceph` | — | Start an OSD's daemon on its own host. |
| POST | `/clusters/:cluster_id/ceph/osds/:osd_id/stop` | `manage:ceph` | body: `override_ceph_safety?` | Stop an OSD's daemon on its own host. For an OSD that is up, Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a "not safe" answer is refused with 409 ceph_not_ok_to_stop and Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway. A down OSD is not asked. |
| GET | `/clusters/:cluster_id/ceph/osds/metrics` | `view:ceph` | — | Read the latest sample the collector stored for each of the cluster's OSDs: its name, host, up and in state and CRUSH weight, as osd_id, osd_name, host, status_up, status_in and crush_weight, with its time. |
| GET | `/clusters/:cluster_id/ceph/pool-defaults` | `view:ceph` | — | Read the cluster's default pool size and min_size (osd_pool_default_size and osd_pool_default_min_size), null where none is set, as Proxmox's pool Create window does. The token needs Sys.Audit on /; Proxmox VE 8.0 has no such read. |
| GET | `/clusters/:cluster_id/ceph/pools` | `view:ceph` | — | List the cluster's Ceph pools with their size and min_size, PG count (pg_num), type, CRUSH rule, autoscaler mode (pg_autoscale_mode) and targets, and the applications Ceph has enabled on each. The rule comes as crush_rule (its id) and crush_rule_name, and type is replicated, erasure or unknown. When Proxmox reports them, pg_num_min, pg_num_final (the autoscaler's optimal count), target_size (bytes), target_size_ratio and application_metadata (Ceph's applications, {"rbd": {}}) are included. |
| POST | `/clusters/:cluster_id/ceph/pools` | `manage:ceph` | body: `name` `pg_num` `size` `add_storages?` `application?` `crush_rule_name?` `erasure-coding?` `min_size?` `pg_autoscale_mode?` `pg_num_min?` `target_size?` `target_size_ratio?` | Create a Ceph pool. Proxmox does the work in a background task, so the answer is 202 with the task's UPID rather than the finished pool. |
| PUT | `/clusters/:cluster_id/ceph/pools/:pool_name` | `manage:ceph` | body: `application?` `crush_rule_name?` `min_size?` `pg_autoscale_mode?` `pg_num?` `pg_num_min?` `size?` `target_size?` `target_size_ratio?` | Change a Ceph pool's settings, only the keys sent. Proxmox sets size first and skips a value the pool already has, and an erasure-coded pool takes no size or CRUSH rule. Proxmox does the work in a background task (cephsetpool), so the answer is 202 with the task's UPID. |
| DELETE | `/clusters/:cluster_id/ceph/pools/:pool_name` | `manage:ceph` | query: `remove_storages?` | Destroy a Ceph pool and everything stored in it. Irreversible. Proxmox does the work in a background task, which fails while a storage that uses the pool holds disks. The response is 202 with the task upid. |
| GET | `/clusters/:cluster_id/ceph/pools/:pool_name/status` | `view:ceph` | — | Read one pool's settings as Proxmox's pool Edit window loads them: size, min_size, pg_num, pg_num_min, pgp_num, the CRUSH rule by name (crush_rule_name), the autoscaler mode (pg_autoscale_mode) and the two targets (target_size in bytes and target_size_ratio), the last three when set. |
| GET | `/clusters/:cluster_id/ceph/pools/metrics` | `view:ceph` | — | Read the latest sample the collector stored for each of the cluster's pools: size, min_size, PG count, bytes used and percent_used (a fraction of 1), as pool_id, pool_name, size, min_size, pg_num, bytes_used and percent_used, with its time. read_ops_sec, write_ops_sec, read_bytes_sec and write_bytes_sec are always 0: Proxmox reports no per-pool client I/O. |
| POST | `/clusters/:cluster_id/ceph/restart-bulk` | `manage:ceph` | body: `dry_run` `service_type` `force?` `only_outdated?` `timeout?` | Rolling restart of every Ceph daemon of one type across the cluster (Proxmox VE 9.2.5), answered by the node behind the cluster's API address. Proxmox hands the calling token to its sub-requests to the other members. only_outdated with a type other than osd is refused with 400. Proxmox runs it as a task, so the answer is 202 with the UPID; the task log holds the plan, the health checks it stepped over and the sub-task UPIDs. The token needs Sys.Modify on /. |
| GET | `/clusters/:cluster_id/ceph/rules` | `view:ceph` | — | List the cluster's CRUSH rules. |
| GET | `/clusters/:cluster_id/ceph/status` | `view:ceph` | — | Read the cluster's live Ceph health, PG count and PG states with their counts, OSD and monitor counters. pgmap.pgs_by_state lists each PG state with its count (state_name, count), in Ceph's own state strings and order; every PG is clean when every state holds both active and clean. A check Ceph has muted carries muted true and comes after the live ones; Ceph leaves it out of health.status, and the dashboard's health issues leave it out too. From pve-manager 9.2.12 each check also carries blocks_restart, per daemon type (osd, mon, mgr, mds) whether it refuses that type's restart. health.mutes lists Ceph's mutes (code, summary, ttl when the mute ends, sticky). pgmap adds, while Ceph reports them, degraded_objects, misplaced_objects and unfound_objects with their \_total, recovering_bytes_per_sec and recovering_objects_per_sec. osdmap full and nearfull are also set by an unmuted OSD_FULL or OSD_NEARFULL check, since current Ceph reports fullness only that way. Read from Proxmox's node-free /cluster/ceph/status. |

<!-- END GENERATED ROUTES: Ceph -->

### Networking

<!-- BEGIN GENERATED ROUTES: Networks -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/networks` | `view:network` | — | List every node's live network interfaces, one entry per node. A node Proxmox cannot answer for is omitted rather than failing the whole listing. |
| GET | `/clusters/:cluster_id/networks/:node_name` | `view:network` | query: `type?` | List one node's live network interfaces, including any pending, unapplied changes. Each answers what Proxmox lists of it, read only: altnames (sorted, absent when none), exists, families, priority, link-type, vlan-protocol, uplink-id, bridge-access, bridge-learning, bridge-arp-nd-suppress, bridge-unicast-flood, bridge-multicast-flood and the vxlan-\* settings. |
| POST | `/clusters/:cluster_id/networks/:node_name` | `manage:network` | body: `iface` `type` `address?` `address6?` `autostart?` `bond-primary?` `bond_mode?` `bond_xmit_hash_policy?` `bridge_ports?` `bridge_vids?` `bridge_vlan_aware?` `cidr?` `cidr6?` `comments?` `comments6?` `gateway?` `gateway6?` `ip-forward?` `mtu?` `netmask?` `netmask6?` `ovs_bonds?` `ovs_bridge?` `ovs_options?` `ovs_ports?` `ovs_tag?` `slaves?` `vlan-id?` `vlan-raw-device?` `vrf?` | Create a network interface on a node. The change lands in the node's PENDING configuration and does nothing until apply runs. Proxmox's create takes no method, method6, bridge_stp or bridge_fd (it sets the methods from the addresses), so they are a 400 here, before anything is sent. |
| GET | `/clusters/:cluster_id/networks/:node_name/:iface` | `view:network` | — | One interface as Proxmox's editor loads it, from the pending configuration if there is one. vrf-readonly is 1 on an SDN fabric's interface (pve-manager 9.2.34): a VRF it has can be removed, none can be set. |
| PUT | `/clusters/:cluster_id/networks/:node_name/:iface` | `manage:network` | body: `type` `address?` `address6?` `autostart?` `bond-primary?` `bond_mode?` `bond_xmit_hash_policy?` `bridge_ports?` `bridge_vids?` `bridge_vlan_aware?` `cidr?` `cidr6?` `comments?` `comments6?` `delete?` `gateway?` `gateway6?` `ip-forward?` `mtu?` `netmask?` `netmask6?` `ovs_bonds?` `ovs_bridge?` `ovs_options?` `ovs_ports?` `ovs_tag?` `slaves?` `vlan-id?` `vlan-raw-device?` `vrf?` | Change a network interface. A setting left out keeps its current value, the IPv4 and IPv6 addresses included (Nexara re-sends them from a read of the interface; if that read fails nothing is written and its error status passes through: 400 or 403, and 502 for a Proxmox failure). A DHCP or SLAAC family (inet dhcp, inet6 auto/dhcp) still becomes manual on any edit, because Proxmox sets the method from the addresses sent and has no method parameter. Clearing one means naming it in delete, which also resets bridge_stp and bridge_fd; as on create, they and method and method6 cannot be set. delete takes vrf or ip-forward on any node. On an SDN fabric's interface Proxmox refuses a VRF other than the one it has, and delete removes that. Lands in the pending configuration until apply runs. |
| DELETE | `/clusters/:cluster_id/networks/:node_name/:iface` | `delete:network` | — | Remove a network interface. Lands in the pending configuration until apply runs. |
| POST | `/clusters/:cluster_id/networks/:node_name/apply` | `manage:network` | body: `regenerate-frr?` | Apply a node's pending network configuration. This reloads the node's networking and can cut the node off if the pending change is wrong. |
| GET | `/clusters/:cluster_id/networks/:node_name/pending` | `view:network` | — | The node's pending network changes, as Proxmox's Network view shows them: pending is true when the node holds a configuration not yet applied, and diff is that configuration's difference from the running one. The read is bounded at 10 seconds. |
| POST | `/clusters/:cluster_id/networks/:node_name/revert` | `manage:network` | — | Discard a node's pending network configuration, leaving the running one alone. manage:network rather than delete:network: what it throws away is an unapplied edit. |

<!-- END GENERATED ROUTES: Networks -->

### Firewall

Reads take `view:network`, adds and edits `manage:network`, and every delete `delete:network`, on the cluster.

<!-- BEGIN GENERATED ROUTES: Firewall -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| POST | `/clusters/:cluster_id/firewall-templates/:id/apply` | `manage:network` | — | Copy a template's rules into one cluster's firewall, at the top of its rule list and in the template's order. Each rule is added independently and a rule Proxmox rejects is SKIPPED, so the response reports how many of the total landed. Cluster-scoped manage:network, unlike the template routes themselves. |
| GET | `/clusters/:cluster_id/firewall/aliases` | `view:network` | — | List the cluster's firewall aliases — named addresses a rule can refer to. |
| POST | `/clusters/:cluster_id/firewall/aliases` | `manage:network` | body: `cidr` `name` `comment?` | Create a firewall alias. A name already in use comes back as a conflict, not a gateway error. |
| PUT | `/clusters/:cluster_id/firewall/aliases/:name` | `manage:network` | body: `cidr?` `comment?` `digest?` `rename?` | Change a firewall alias, or rename it. A field left out keeps its current value. |
| DELETE | `/clusters/:cluster_id/firewall/aliases/:name` | `delete:network` | query: `digest?` | Delete a firewall alias. Requires delete:network, as every firewall delete does. |
| GET | `/clusters/:cluster_id/firewall/groups` | `view:network` | — | List the cluster's firewall security groups — named rule bundles a rule can include. |
| POST | `/clusters/:cluster_id/firewall/groups` | `manage:network` | body: `group` `comment?` | Create an empty security group. A name already in use comes back as a conflict. |
| PUT | `/clusters/:cluster_id/firewall/groups/:group` | `manage:network` | body: `comment?` `digest?` `rename?` | Rename a security group or change its comment, as Proxmox's security group edit does. Proxmox renames the group in every rule that uses it: the cluster's, each node's and each guest's. |
| DELETE | `/clusters/:cluster_id/firewall/groups/:group` | `delete:network` | — | Delete an empty security group: Proxmox refuses one that still has rules. Requires delete:network. |
| GET | `/clusters/:cluster_id/firewall/groups/:group/rules` | `view:network` | — | List the rules inside one security group, in evaluation order. |
| POST | `/clusters/:cluster_id/firewall/groups/:group/rules` | `manage:network` | body: `action?` `comment?` `dest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `proto?` `source?` `sport?` `type?` | Add a rule to a security group. type and action are OPTIONAL here, unlike the cluster and node rule creates: this handler never required them and Proxmox answers for what it gets. |
| PUT | `/clusters/:cluster_id/firewall/groups/:group/rules/:pos` | `manage:network` | body: `action?` `comment?` `dest?` `digest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `moveto?` `proto?` `source?` `sport?` `type?` | Change one rule inside a security group, or move it with moveto. A field left out keeps its current value (enable included); a field sent as an empty string is cleared. |
| DELETE | `/clusters/:cluster_id/firewall/groups/:group/rules/:pos` | `delete:network` | query: `digest?` | Delete one rule from a security group. Requires delete:network, as deleting a cluster or guest rule does. |
| GET | `/clusters/:cluster_id/firewall/ipset` | `view:network` | — | List the cluster's firewall IP sets. |
| POST | `/clusters/:cluster_id/firewall/ipset` | `manage:network` | body: `name` `comment?` | Create an empty firewall IP set. A name already in use comes back as a conflict. |
| PUT | `/clusters/:cluster_id/firewall/ipset/:name` | `manage:network` | body: `comment?` `digest?` `rename?` | Rename a firewall IP set or change its comment, as Proxmox's IP set edit does. Rules that name the old set are not updated. |
| DELETE | `/clusters/:cluster_id/firewall/ipset/:name` | `delete:network` | query: `force?` | Delete a firewall IP set. Proxmox refuses one that still has entries unless force is sent, which deletes the entries too. Requires delete:network. |
| GET | `/clusters/:cluster_id/firewall/ipset/:name/entries` | `view:network` | — | List the addresses in one firewall IP set. |
| POST | `/clusters/:cluster_id/firewall/ipset/:name/entries` | `manage:network` | body: `cidr` `comment?` `nomatch?` | Add an address to a firewall IP set. |
| PUT | `/clusters/:cluster_id/firewall/ipset/:name/entries/:cidr` | `manage:network` | body: `comment?` `digest?` `nomatch?` | Change one IP set entry's nomatch and comment. Proxmox replaces both, so a field left out is sent as the entry has it now (read first). |
| DELETE | `/clusters/:cluster_id/firewall/ipset/:name/entries/:cidr` | `delete:network` | query: `digest?` | Remove one address from a firewall IP set. Requires delete:network. |
| GET | `/clusters/:cluster_id/firewall/log` | `view:network` | query: `node` `limit?` `since?` `start?` `until?` | Read a page of one node's firewall log, with total, the lines it holds. The firewall is cluster-wide but the log is not, so node says which host's to read and is required. |
| GET | `/clusters/:cluster_id/firewall/macros` | `view:network` | — | List the rule macros Proxmox knows, with a description of each. |
| GET | `/clusters/:cluster_id/firewall/options` | `view:network` | — | Read the cluster firewall's options — its master switch (enable), ebtables, the inbound, outbound and forward policies (policy_in, policy_out and, from Proxmox VE 8.3, policy_forward) and the log rate limit (log_ratelimit) — with their digest. enable is a count, not a flag: above 1 it is the anti-lockout timestamp Proxmox keeps for 60 seconds. ebtables is a boolean. |
| PUT | `/clusters/:cluster_id/firewall/options` | `manage:network` | body: `delete?` `digest?` `ebtables?` `enable?` `log_ratelimit?` `policy_forward?` `policy_in?` `policy_out?` | Change the cluster firewall's options. Every field is optional and a field left out is not sent, so a body carrying one key changes only that setting; delete resets the options it names, and a stale digest is a 409. log_level_in and log_level_out are node and guest options and are refused here. |
| GET | `/clusters/:cluster_id/firewall/refs` | `view:network` | query: `type?` | List the aliases and IP sets a cluster, node or security-group rule may name as its source or destination, with their scope. |
| GET | `/clusters/:cluster_id/firewall/rules` | `view:network` | — | List the cluster-wide firewall rules in evaluation order. |
| POST | `/clusters/:cluster_id/firewall/rules` | `manage:network` | body: `action` `type` `comment?` `dest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `proto?` `source?` `sport?` | Add a cluster-wide firewall rule, at the top of the list. |
| PUT | `/clusters/:cluster_id/firewall/rules/:pos` | `manage:network` | body: `action?` `comment?` `dest?` `digest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `moveto?` `proto?` `source?` `sport?` `type?` | Change one cluster-wide firewall rule, or move it with moveto. A field left out keeps its current value (enable included); a field sent as an empty string is cleared. |
| DELETE | `/clusters/:cluster_id/firewall/rules/:pos` | `delete:network` | query: `digest?` | Delete one cluster-wide firewall rule by position. Every rule below it moves up. |
| GET | `/clusters/:cluster_id/vms/:vm_id/firewall/aliases` | `view:network` | — | List one guest's (VM or container) firewall aliases — named addresses a rule can refer to. On a guest's own firewall; vm_id is the Proxmox VMID. |
| POST | `/clusters/:cluster_id/vms/:vm_id/firewall/aliases` | `manage:network` | body: `cidr` `name` `comment?` | Create a firewall alias. A name already in use comes back as a conflict, not a gateway error. On a guest's own firewall; vm_id is the Proxmox VMID. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/firewall/aliases/:name` | `manage:network` | body: `cidr?` `comment?` `digest?` `rename?` | Change a firewall alias, or rename it. A field left out keeps its current value. On a guest's own firewall; vm_id is the Proxmox VMID. |
| DELETE | `/clusters/:cluster_id/vms/:vm_id/firewall/aliases/:name` | `delete:network` | query: `digest?` | Delete a firewall alias. Requires delete:network, as every firewall delete does. On a guest's own firewall; vm_id is the Proxmox VMID. |
| GET | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset` | `view:network` | — | List one guest's (VM or container) firewall IP sets. On a guest's own firewall; vm_id is the Proxmox VMID. |
| POST | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset` | `manage:network` | body: `name` `comment?` | Create an empty firewall IP set. A name already in use comes back as a conflict. On a guest's own firewall; vm_id is the Proxmox VMID. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset/:name` | `manage:network` | body: `comment?` `digest?` `rename?` | Rename a firewall IP set or change its comment, as Proxmox's IP set edit does. Rules that name the old set are not updated. On a guest's own firewall; vm_id is the Proxmox VMID. |
| DELETE | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset/:name` | `delete:network` | query: `force?` | Delete a firewall IP set. Proxmox refuses one that still has entries unless force is sent, which deletes the entries too. Requires delete:network. On a guest's own firewall; vm_id is the Proxmox VMID. |
| GET | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset/:name/entries` | `view:network` | — | List the addresses in one firewall IP set. On a guest's own firewall; vm_id is the Proxmox VMID. |
| POST | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset/:name/entries` | `manage:network` | body: `cidr` `comment?` `nomatch?` | Add an address to a firewall IP set. On a guest's own firewall; vm_id is the Proxmox VMID. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset/:name/entries/:cidr` | `manage:network` | body: `comment?` `digest?` `nomatch?` | Change one IP set entry's nomatch and comment. Proxmox replaces both, so a field left out is sent as the entry has it now (read first). On a guest's own firewall; vm_id is the Proxmox VMID. |
| DELETE | `/clusters/:cluster_id/vms/:vm_id/firewall/ipset/:name/entries/:cidr` | `delete:network` | query: `digest?` | Remove one address from a firewall IP set. Requires delete:network. On a guest's own firewall; vm_id is the Proxmox VMID. |
| GET | `/clusters/:cluster_id/vms/:vm_id/firewall/log` | `view:network` | query: `limit?` `since?` `start?` `until?` | Read a page of one guest's (VM or container) firewall log, with total, the lines it holds: the lines of its node's firewall log that start with its VMID. |
| GET | `/clusters/:cluster_id/vms/:vm_id/firewall/options` | `view:network` | — | Read one guest's (VM or container) firewall options, with the digest of those options. vm_id is the Proxmox VMID. The flags (enable, dhcp, ndp, radv, macfilter, ipfilter) come back as booleans, beside policy_in, policy_out, log_level_in and log_level_out. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/firewall/options` | `manage:network` | body: `delete?` `dhcp?` `digest?` `enable?` `ipfilter?` `log_level_in?` `log_level_out?` `macfilter?` `ndp?` `policy_in?` `policy_out?` `radv?` | Change one guest's (VM or container) firewall options. A field left out is not sent, and delete resets the options it names. |
| GET | `/clusters/:cluster_id/vms/:vm_id/firewall/refs` | `view:network` | query: `type?` | List the aliases and IP sets one guest's (VM or container) rules may name: the cluster's and the guest's own. |
| GET | `/clusters/:cluster_id/vms/:vm_id/firewall/rules` | `view:network` | — | List one guest's (VM or container) firewall rules in evaluation order. vm_id is the Proxmox VMID here, not the Nexara uuid the other /vms routes take. |
| POST | `/clusters/:cluster_id/vms/:vm_id/firewall/rules` | `manage:network` | body: `action` `type` `comment?` `dest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `proto?` `source?` `sport?` | Add a firewall rule to one guest (VM or container), at the top of its list. |
| PUT | `/clusters/:cluster_id/vms/:vm_id/firewall/rules/:pos` | `manage:network` | body: `action?` `comment?` `dest?` `digest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `moveto?` `proto?` `source?` `sport?` `type?` | Change one of a guest's (VM or container) firewall rules, or move it with moveto. A field left out keeps its current value (enable included); a field sent as an empty string is cleared. |
| DELETE | `/clusters/:cluster_id/vms/:vm_id/firewall/rules/:pos` | `delete:network` | query: `digest?` | Delete one of a guest's (VM or container) firewall rules by position. Every rule below it moves up. |
| GET | `/firewall-templates` | `view:network` | — | List the saved firewall rule templates. They live in Nexara's own database and belong to the install rather than to a cluster, so this needs an instance-wide view:network. |
| POST | `/firewall-templates` | `manage:network` | not declared | Create a firewall rule template. rules is a JSON array of rule objects, saved in Nexara's own database rather than on a cluster; applying it to one is a separate, cluster-scoped route |
| GET | `/firewall-templates/:id` | `view:network` | — | Read one firewall rule template, including the rules it stores. |
| PUT | `/firewall-templates/:id` | `manage:network` | not declared | Replace a firewall rule template's name, description and rules. Rules already applied to a cluster are not touched — applying a template copies its rules rather than linking them |
| DELETE | `/firewall-templates/:id` | `delete:network` | — | Delete a firewall rule template. Rules already applied to a cluster are not touched — applying a template copies its rules rather than linking them. |

<!-- END GENERATED ROUTES: Firewall -->

A firewall rule create's or update's audit row records the rule it sent, with
`comment_set` (whether the rule has a comment) in place of the comment's text.

A rule's `type` is `in`, `out`, `forward` (Proxmox VE 8.3 and later; not in a guest's rules) or `group`, and `icmp-type` narrows an `icmp`, `icmpv6` or `ipv6-icmp` rule to one message type. A rule listing also returns `icmp-type`, `ipversion` and, for a rule Proxmox could not parse, `errors` (each field's message); Proxmox skips such a rule.

A rule `PUT` changes only the fields it carries. A field left out is unchanged (`enable` included: omitting it no longer disables the rule), and `source`, `dest`, `sport`, `dport`, `proto`, `macro`, `log`, `iface`, `icmp-type` or `comment` sent as an empty string is cleared. `type` and `action` cannot be cleared. `moveto` moves the rule instead, in front of the rule at that position (past the last, to the end); the rest of such a request is not sent, as Proxmox ignores it. An alias `PUT` likewise keeps an omitted `cidr` or `comment` (so a rename needs no `cidr`; Nexara reads the alias first so this holds on every Proxmox version) and clears a `comment` sent as an empty string. It takes an optional `digest`; without one, the digest of the alias list read just before the write is used, and a change in between answers `409 conflict`.

Rules are addressed by position, so every rule listing returns a `digest` on each rule — one value for the whole list. Send it back as `digest` — in a rule `PUT`'s body, or in a rule `DELETE`'s query string — and the write is refused with `409 conflict` if the list has changed since it was read, instead of changing whichever rule now sits at that position. Omitted or empty, the write is unconditional.

### SDN (Software-Defined Networking)

<!-- BEGIN GENERATED ROUTES: SDN -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| PUT | `/clusters/:cluster_id/sdn/apply` | `manage:network` | body: `lock-token?` `release-lock?` | Apply the cluster's pending SDN configuration to every node. Until this runs, a zone, VNet or subnet change exists only on paper. |
| GET | `/clusters/:cluster_id/sdn/apply-impact` | `view:network` | — | Report, for each node that is not offline, whether it holds a staged node network change (interfaces.new), with the diff. An SDN apply reloads networking on every node, so it applies those changes too. A node that could not be read carries an error rather than being reported as clean. |
| GET | `/clusters/:cluster_id/sdn/controllers` | `view:network` | query: `pending?` `running?` | List the cluster's SDN controllers — the BGP/EVPN and IS-IS speakers zones bind to. |
| POST | `/clusters/:cluster_id/sdn/controllers` | `manage:network` | body: `controller` `type` `asn?` `bgp-mode?` `bgp-multipath-as-path-relax?` `ebgp?` `ebgp-multihop?` `fabric?` `isis-domain?` `isis-ifaces?` `isis-net?` `lock-token?` `loopback?` `node?` `nodes?` `peer-group-name?` `peers?` `route-map-in?` `route-map-out?` | Create an SDN controller. |
| GET | `/clusters/:cluster_id/sdn/controllers/:controller` | `view:network` | — | Read one SDN controller as edited (not yet applied), with the digest an update sends back. Proxmox answers this read only with SDN.Allocate on the controller. |
| PUT | `/clusters/:cluster_id/sdn/controllers/:controller` | `manage:network` | body: `asn?` `bgp-mode?` `bgp-multipath-as-path-relax?` `delete?` `digest?` `ebgp?` `ebgp-multihop?` `fabric?` `isis-domain?` `isis-ifaces?` `isis-net?` `lock-token?` `loopback?` `node?` `nodes?` `peer-group-name?` `peers?` `route-map-in?` `route-map-out?` | Change an SDN controller. A setting left out is not sent, so Proxmox keeps its current value. |
| DELETE | `/clusters/:cluster_id/sdn/controllers/:controller` | `delete:network` | body: `lock-token?` | Delete an SDN controller. Proxmox refuses while a zone still binds to it. |
| GET | `/clusters/:cluster_id/sdn/dns` | `view:network` | — | List the cluster's SDN DNS plugins — what registers records for an SDN subnet. |
| POST | `/clusters/:cluster_id/sdn/dns` | `manage:network` | body: `dns` `type` `fingerprint?` `key?` `lock-token?` `reversemaskv6?` `ttl?` `url?` | Create an SDN DNS plugin. The authentication key is stored on the Proxmox cluster and is not recorded in Nexara's audit log. |
| PUT | `/clusters/:cluster_id/sdn/dns/:dns` | `manage:network` | body: `delete?` `digest?` `fingerprint?` `key?` `lock-token?` `reversemaskv6?` `ttl?` `url?` | Change an SDN DNS plugin's endpoint or key. A setting left out is not sent. |
| DELETE | `/clusters/:cluster_id/sdn/dns/:dns` | `delete:network` | body: `lock-token?` | Delete an SDN DNS plugin. Proxmox refuses while a zone still uses it. |
| GET | `/clusters/:cluster_id/sdn/dry-run` | `view:network` | query: `node` | Dry-run an SDN apply on one node: the diff of its FRR and SDN interfaces files against the pending configuration (Proxmox VE 9.1.9). Each key is empty when that file would not change. Credentials in the diffs (BGP and routing passwords, authentication keys, WireGuard keys) are replaced with \*\*\*\*\*\*. |
| GET | `/clusters/:cluster_id/sdn/ipams` | `view:network` | — | List the cluster's IPAM plugins — what allocates addresses inside an SDN subnet. |
| POST | `/clusters/:cluster_id/sdn/ipams` | `manage:network` | body: `ipam` `type` `fingerprint?` `lock-token?` `section?` `token?` `url?` | Create an IPAM plugin. An external plugin's token is stored on the Proxmox cluster and is not recorded in Nexara's audit log. |
| PUT | `/clusters/:cluster_id/sdn/ipams/:ipam` | `manage:network` | body: `delete?` `digest?` `fingerprint?` `lock-token?` `section?` `token?` `url?` | Change an IPAM plugin's endpoint or credentials. A setting left out is not sent. |
| DELETE | `/clusters/:cluster_id/sdn/ipams/:ipam` | `delete:network` | body: `lock-token?` | Delete an IPAM plugin. Proxmox refuses while a zone still uses it. |
| GET | `/clusters/:cluster_id/sdn/ipams/:ipam/status` | `view:network` | — | List the built-in IPAM's address mappings: zone, VNet, subnet, ip, mac, vmid, hostname and whether it is the gateway. Only the pve IPAM answers, and only zones with DHCP are listed. |
| POST | `/clusters/:cluster_id/sdn/lock` | `manage:network` | body: `allow-pending?` | Take Proxmox's global SDN lock (PVE 9.0) and answer {lock_token}. While it is held every SDN write must carry that token (lock-token) or is refused with 423, including the writes of other clients. The token is a credential: keep it, and release the lock when done. |
| DELETE | `/clusters/:cluster_id/sdn/lock` | `manage:network` | body: `force?` `lock-token?` | Release the SDN lock with its lock-token. force releases it without the token, which ends the hold of whoever took it. |
| GET | `/clusters/:cluster_id/sdn/pending` | `view:network` | — | What a revert would discard: the staged zones, VNets, subnets and controllers by id and state (new, changed, deleted), and the fingerprint POST /sdn/rollback asks for as confirm. Fabrics, route maps and prefix lists are not listed. |
| POST | `/clusters/:cluster_id/sdn/rollback` | `manage:network` and `delete:network` | body: `confirm` `lock-token?` `release-lock?` | Revert the cluster's pending SDN configuration to the running one (PVE 9.0). It discards EVERY pending SDN change, whoever staged it: zones, VNets, subnets, controllers, fabrics, route maps and prefix lists. IPAM entries made when an object was written are not given back. confirm is the fingerprint from GET /sdn/pending; a mismatch means a change was staged since: 409. Pending fabrics, route maps and prefix lists are discarded too but not listed or fingerprinted (audited as unlisted). Requires manage:network AND delete:network, as it deletes staged objects. Audited as sdn_reverted with the ids it discarded, also when it fails (partial: true when Proxmox may have rewritten some files). |
| GET | `/clusters/:cluster_id/sdn/status` | `view:network` | — | The status of every zone on each node: available, pending or error. A node that is offline is listed as such and not asked; a node that could not be read carries an error rather than an empty list. |
| GET | `/clusters/:cluster_id/sdn/vnets` | `view:network` | query: `pending?` `running?` | List the cluster's SDN VNets with the zone each belongs to. |
| POST | `/clusters/:cluster_id/sdn/vnets` | `manage:network` | body: `vnet` `zone` `alias?` `isolate?` `lock-token?` `tag?` `vlanaware?` | Create an SDN VNet inside a zone. Lands in the pending SDN configuration until apply runs. |
| GET | `/clusters/:cluster_id/sdn/vnets/:vnet` | `view:network` | — | Read one SDN VNet as edited (not yet applied), with the digest an update sends back. |
| PUT | `/clusters/:cluster_id/sdn/vnets/:vnet` | `manage:network` | body: `alias?` `delete?` `digest?` `isolate?` `lock-token?` `tag?` `vlanaware?` `zone?` | Change an SDN VNet, including moving it to another zone. A setting left out is not sent, so Proxmox keeps its current value. |
| DELETE | `/clusters/:cluster_id/sdn/vnets/:vnet` | `delete:network` | body: `lock-token?` | Delete an SDN VNet. Proxmox refuses while the VNet has subnets. |
| GET | `/clusters/:cluster_id/sdn/vnets/:vnet/firewall/options` | `view:network` | — | Read a VNet firewall's options: enable, the forward policy and the forward log level, with their digest. |
| PUT | `/clusters/:cluster_id/sdn/vnets/:vnet/firewall/options` | `manage:network` | body: `delete?` `digest?` `enable?` `log_level_forward?` `policy_forward?` | Change a VNet firewall's options. A field left out is not sent, delete resets the options it names (one also sent is refused), and a stale digest is a 409. |
| GET | `/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules` | `view:network` | — | List a VNet's firewall rules in evaluation order (Proxmox VE 8.3). |
| POST | `/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules` | `manage:network` | body: `action` `type` `comment?` `dest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `proto?` `source?` `sport?` | Add a firewall rule to a VNet, at the top of its list. Proxmox takes type forward or group. |
| PUT | `/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules/:pos` | `manage:network` | body: `action?` `comment?` `dest?` `digest?` `dport?` `enable?` `icmp-type?` `iface?` `log?` `macro?` `moveto?` `proto?` `source?` `sport?` `type?` | Change one of a VNet's firewall rules, or move it with moveto. A field left out keeps its current value (enable included); a field sent as an empty string is cleared. |
| DELETE | `/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules/:pos` | `delete:network` | query: `digest?` | Delete one of a VNet's firewall rules by position. Every rule below it moves up. |
| POST | `/clusters/:cluster_id/sdn/vnets/:vnet/ips` | `manage:network` | body: `ip` `mac` `zone?` | Reserve an IP address for a MAC in a DHCP VNet. It takes effect at once, without an apply. Audited as sdn_ip_created on the VNet. |
| PUT | `/clusters/:cluster_id/sdn/vnets/:vnet/ips` | `manage:network` | body: `ip` `mac` `vmid?` `zone?` | Move a MAC's mapping to another IP address and set the VMID it belongs to. Proxmox rewrites the mapping, so a vmid left out is cleared and the hostname is dropped. It restores the old address when the new one is refused. Audited as sdn_ip_updated on the VNet. |
| DELETE | `/clusters/:cluster_id/sdn/vnets/:vnet/ips` | `delete:network` | query: `ip` `mac` `zone?` | Remove the mapping of an IP address and MAC from a VNet (ip and mac in the query). Audited as sdn_ip_deleted on the VNet. |
| GET | `/clusters/:cluster_id/sdn/vnets/:vnet/nodes/:node_name/mac-vrf` | `view:network` | — | The MAC VRF routes of a VNet in an EVPN zone on one node: those it originates and those it learned over BGP (Proxmox VE 9.1). |
| GET | `/clusters/:cluster_id/sdn/vnets/:vnet/subnets` | `view:network` | query: `pending?` `running?` | List the subnets configured on one SDN VNet, each with the cidr, zone, network and mask Proxmox derives from its id. |
| POST | `/clusters/:cluster_id/sdn/vnets/:vnet/subnets` | `manage:network` | body: `subnet` `dhcp-dns-server?` `dhcp-range?` `dnszoneprefix?` `gateway?` `lock-token?` `snat?` `type?` | Add a subnet to an SDN VNet. Proxmox derives the subnet's id from the CIDR, which is why the id in the path of the update and delete routes looks nothing like what is sent here. |
| GET | `/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet` | `view:network` | — | Read one subnet of an SDN VNet as edited (not yet applied), with the digest an update sends back. |
| PUT | `/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet` | `manage:network` | body: `delete?` `dhcp-dns-server?` `dhcp-range?` `digest?` `dnszoneprefix?` `gateway?` `lock-token?` `snat?` | Change a subnet's gateway, SNAT or DHCP settings. The network itself cannot be changed — delete the subnet and add the new one. |
| DELETE | `/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet` | `delete:network` | body: `lock-token?` | Delete a subnet from an SDN VNet. |
| GET | `/clusters/:cluster_id/sdn/zones` | `view:network` | query: `pending?` `running?` | List the cluster's SDN zones with their type and settings. |
| POST | `/clusters/:cluster_id/sdn/zones` | `manage:network` | body: `type` `zone` `advertise-subnets?` `bridge?` `bridge-disable-mac-learning?` `controller?` `dedicated-vrf?` `dhcp?` `disable-arp-nd-suppression?` `dns?` `dnszone?` `exitnodes?` `exitnodes-local-routing?` `exitnodes-primary?` `fabric?` `ipam?` `lock-token?` `mac?` `mtu?` `nodes?` `peers?` `reversedns?` `route?` `rt-import?` `secondary-controllers?` `tag?` `vlan-protocol?` `vrf-vxlan?` `vxlan-port?` | Create an SDN zone. The change lands in the cluster's PENDING SDN configuration and does nothing until apply runs. |
| GET | `/clusters/:cluster_id/sdn/zones/:zone` | `view:network` | — | Read one SDN zone as edited (not yet applied), with the digest an update sends back. Proxmox answers this read only with SDN.Allocate on the zone. A simple zone also carries its dedicated-vrf and route, and the ct-zone Proxmox assigns. |
| PUT | `/clusters/:cluster_id/sdn/zones/:zone` | `manage:network` | body: `advertise-subnets?` `bridge?` `bridge-disable-mac-learning?` `controller?` `dedicated-vrf?` `delete?` `dhcp?` `digest?` `disable-arp-nd-suppression?` `dns?` `dnszone?` `exitnodes?` `exitnodes-local-routing?` `exitnodes-primary?` `fabric?` `ipam?` `lock-token?` `mac?` `mtu?` `nodes?` `peers?` `reversedns?` `route?` `rt-import?` `secondary-controllers?` `tag?` `vlan-protocol?` `vrf-vxlan?` `vxlan-port?` | Change an SDN zone. A setting left out is not sent, so Proxmox keeps its current value. The zone's type cannot be changed. |
| DELETE | `/clusters/:cluster_id/sdn/zones/:zone` | `delete:network` | body: `lock-token?` | Delete an SDN zone. Proxmox refuses while a VNet still uses it. |
| GET | `/clusters/:cluster_id/sdn/zones/:zone/nodes/:node_name/bridges` | `view:network` | — | The bridges of a zone on one node with their ports, each port naming the guest NIC it belongs to (Proxmox VE 9.1). The zone may be localnetwork. |
| GET | `/clusters/:cluster_id/sdn/zones/:zone/nodes/:node_name/content` | `view:network` | — | The VNets of a zone with their status and status message on one node. |
| GET | `/clusters/:cluster_id/sdn/zones/:zone/nodes/:node_name/ip-vrf` | `view:network` | — | The VRF routing table of an EVPN zone on one node (Proxmox VE 9.1). |

<!-- END GENERATED ROUTES: SDN -->

Every SDN update (PUT) takes an optional `delete` list of the setting names to clear, limited to that route's own settings; Proxmox keeps a setting that is merely left out. A flag sent as `0` (for example `snat`) and a subnet's `dhcp-range` sent as an empty list are cleared the same way, an implied entry the object does not have is ignored, and a setting both named in `delete` and sent with a value is a 400. An IPAM's or DNS plugin's `fingerprint`, and a DNS plugin's `ttl` and `reversemaskv6`, can be cleared; Proxmox refuses to clear `url`, `token`, `key` and `section`, which the external plugin types require. A subnet's `dhcp-range` is a list of `start-address=<ip>,end-address=<ip>` strings, one per range (a lone string is one range); sending it replaces every range. Partial updates and `delete` on the zone, VNet and subnet PUTs need PVE 8.1 or later: earlier versions replace the whole section and refuse `delete`, so the web UI sends those a full body unless the cluster is known to run 8.1 or later.

### HA (High Availability)

<!-- BEGIN GENERATED ROUTES: High Availability -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| POST | `/clusters/:cluster_id/ha/arm` | `manage:ha` | — | Re-arm the HA stack cluster-wide after a maintenance window. Requires Proxmox VE 9.2 or newer. |
| POST | `/clusters/:cluster_id/ha/disarm` | `manage:ha` | body: `resource_mode` | Disarm the HA stack cluster-wide for planned maintenance, so fencing and recovery stand down. Requires Proxmox VE 9.2 or newer. |
| GET | `/clusters/:cluster_id/ha/groups` | `view:ha` | — | List the cluster's HA groups, each with the group configuration's digest. Answers with an empty list on Proxmox VE 9, which migrated groups to HA rules and soft-disables the groups API. |
| POST | `/clusters/:cluster_id/ha/groups` | `manage:ha` | body: `group` `nodes` `comment?` `nofailback?` `restricted?` | Create an HA group over a set of nodes. Refused on Proxmox VE 9, which uses HA rules instead. |
| PUT | `/clusters/:cluster_id/ha/groups/:group` | `manage:ha` | body: `comment?` `digest?` `nodes?` `nofailback?` `restricted?` | Change an HA group. Every parameter is optional; the ones omitted are left as they are. 409 when digest no longer matches. |
| DELETE | `/clusters/:cluster_id/ha/groups/:group` | `manage:ha` | — | Delete an HA group. Guests in it are left unmanaged by any group. |
| GET | `/clusters/:cluster_id/ha/manager-status` | `view:ha` | — | Read the HA manager's own status, including which node holds the manager lock. |
| GET | `/clusters/:cluster_id/ha/resources` | `view:ha` | — | List the guests the cluster's HA manager is managing. Each carries digest, the resource configuration's, and errors ({option: \[message\]}) when Proxmox reports one, as for a group that no longer exists. |
| POST | `/clusters/:cluster_id/ha/resources` | `manage:ha` | body: `sid` `auto-rebalance?` `comment?` `failback?` `group?` `max_relocate?` `max_restart?` `state?` | Put a guest under HA management. Needs execute:vm (execute:container for a container) as well as manage:ha unless state is ignored: the default state, started, starts the guest. |
| GET | `/clusters/:cluster_id/ha/resources/:sid` | `view:ha` | — | Read one HA resource's configuration, with its digest: the resource editor reads it as it opens, and its save sends that digest. |
| PUT | `/clusters/:cluster_id/ha/resources/:sid` | `manage:ha` | body: `auto-rebalance?` `comment?` `digest?` `failback?` `group?` `max_relocate?` `max_restart?` `state?` | Change an HA resource's configuration. Every parameter is optional; the ones omitted are left as they are. 409 when digest no longer matches, the configuration having changed since it was read. An auto-rebalance of 1 and an emptied group go to Proxmox in one delete. Setting a state other than ignored needs execute:vm (execute:container for a container) as well as manage:ha, because HA starts, stops or moves the guest to reach it. |
| DELETE | `/clusters/:cluster_id/ha/resources/:sid` | `manage:ha` | query: `purge?` | Take a guest out of HA management. The guest itself is untouched. |
| POST | `/clusters/:cluster_id/ha/resources/:sid/migrate` | `manage:ha` | body: `node` `skip_config_check?` `with_conntrack_state?` | Ask the HA manager to migrate an HA resource to another node: online for a VM, while HA always stops a container, moves it and starts it again. Proxmox only QUEUES a request: the HA manager acts on it on a later round, so status "requested" says what was asked, never that the guest moved. When blocking_resources ({sid, cause}: node-affinity or resource-affinity) is not empty Proxmox queues nothing, and status is "blocked". Answers sid, requested_node and comigrated_resources (resources in positive affinity that go along; each needs execute on its kind too). Needs execute:vm (execute:container for a container) as well as manage:ha. |
| POST | `/clusters/:cluster_id/ha/resources/:sid/relocate` | `manage:ha` | body: `node` | Ask the HA manager to relocate an HA resource: stop the guest, move it and start it on another node. Proxmox only QUEUES a request: the HA manager acts on it on a later round, so status "requested" says what was asked, never that the guest moved. When blocking_resources ({sid, cause}: node-affinity or resource-affinity) is not empty Proxmox queues nothing, and status is "blocked". Answers sid, requested_node and comigrated_resources (resources in positive affinity that go along; each needs execute on its kind too). Needs execute:vm (execute:container for a container) as well as manage:ha. |
| GET | `/clusters/:cluster_id/ha/rules` | `view:ha` | — | List the cluster's HA rules, each with digest, order and, when Proxmox finds the rule infeasible, errors ({option: \[message\]}). Proxmox's HA stack drops a rule with errors, so DRS and the rolling-update pre-flight do not apply it either. Answers with an empty list on a Proxmox version without the rules API. |
| POST | `/clusters/:cluster_id/ha/rules` | `manage:ha` | body: `resources` `rule` `type` `affinity?` `comment?` `disable?` `nodes?` `strict?` | Create an HA rule pinning guests to nodes, or keeping them together or apart. 400 on a cluster older than Proxmox VE 9.0, which has no HA rules. On a node-affinity rule, affinity negative avoids its nodes, which then take no priorities. |
| PUT | `/clusters/:cluster_id/ha/rules/:rule` | `manage:ha` | body: `type` `affinity?` `comment?` `digest?` `disable?` `nodes?` `resources?` `strict?` | Change an HA rule. Only type is required — Proxmox needs it on every write — and the parameters omitted are left as they are. 409 when digest no longer matches. |
| DELETE | `/clusters/:cluster_id/ha/rules/:rule` | `manage:ha` | — | Delete an HA rule. Deliberately idempotent, matching Proxmox: deleting a rule that is already gone succeeds, and is audited as the no-op it was. |
| GET | `/clusters/:cluster_id/ha/status` | `view:ha` | — | Read the HA manager's current view of every managed resource and node: Proxmox's status entries. The quorum entry carries quorate. A node's (lrm) entry carries maintenance-requested and maintenance-request-queued (a request the HA manager has not taken yet), each only when true. The fencing entry carries armed-state (armed, standby, disarming, disarmed) and, while disarming or disarmed, resource_mode. A service entry carries the resource's group, max_restart, max_relocate, failback, auto-rebalance and comment, with Proxmox's defaults filled in. |

<!-- END GENERATED ROUTES: High Availability -->

The audit row of an HA resource, group or rule create carries `comment_set`,
whether a non-empty comment was given; an update's carries `comment_changed:
true` when it changed the comment; a resource or rule delete's `comment_set:
true` when the deleted one had a comment — never the comment's text.

### Replication

<!-- BEGIN GENERATED ROUTES: Replication -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/replication` | `view:replication` | — | List the cluster's storage replication jobs: the configuration merged with each node's run state (fail_count, error, last_sync, duration, next_sync, and pid while a sync runs). status_known is false for a job no node reported. |
| POST | `/clusters/:cluster_id/replication` | `manage:replication` | body: `job_id` `target` `comment?` `disable?` `rate?` `schedule?` `skip-freeze-fs?` `type?` | Create a storage replication job for one guest. |
| GET | `/clusters/:cluster_id/replication/:job_id` | `view:replication` | — | Read one replication job's configuration, with the digest of the cluster's replication configuration. |
| PUT | `/clusters/:cluster_id/replication/:job_id` | `manage:replication` | body: `comment?` `delete?` `digest?` `disable?` `rate?` `remove_job?` `schedule?` `skip-freeze-fs?` | Change a replication job. Every parameter is optional; the ones omitted are left as they are, and delete clears one. With digest, the job read's, the change is refused with 409 when any of the cluster's replication jobs changed since. |
| DELETE | `/clusters/:cluster_id/replication/:job_id` | `manage:replication` | query: `force?` `keep?` | Delete a replication job. Proxmox also deletes the data already replicated onto the target node, and the job's replication snapshots on the source, on the replication runner's next pass, even if the job is disabled. keep leaves the target's copy; force removes the job at once and cleans up nothing, for a job whose target node is gone. Proxmox refuses the two together. The audit row records keep and force. The guest and its own disks are untouched. |
| GET | `/clusters/:cluster_id/replication/:job_id/log` | `view:replication` | query: `node` `limit?` `start?` | Read a replication job's log from the node that runs it, which holds its last run only: limit lines from start, with the log's line count as total. |
| GET | `/clusters/:cluster_id/replication/:job_id/status` | `view:replication` | query: `node` | Read a replication job's live status from the node that runs it: its configuration with its run state, as the list's (last and next sync, duration, failures, and pid while a sync runs), status_known true. Only the node holding the guest knows the job. |
| POST | `/clusters/:cluster_id/replication/:job_id/trigger` | `manage:replication` | query: `node` | Run a replication job now, ahead of its schedule. |

<!-- END GENERATED ROUTES: Replication -->

### ACME Certificates

<!-- BEGIN GENERATED ROUTES: Certificates -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/acme/accounts` | `view:certificate` | — | List the cluster's registered ACME accounts. An account is cluster-wide: Proxmox stores it in the cluster filesystem and every node's certificate order can use it. |
| POST | `/clusters/:cluster_id/acme/accounts` | `manage:certificate` | body: `contact` `directory?` `name?` `tos_url?` | Register an ACME account with a directory. This runs as a Proxmox TASK — the response carries its UPID — because registering involves a round trip to the CA and accepting its terms of service. Proxmox allows this only for root@pam, so a Nexara API token always gets 403. |
| GET | `/clusters/:cluster_id/acme/accounts/:name` | `view:certificate` | — | Get one ACME account: its directory, its registration location and the terms it accepted. Proxmox allows this only for root@pam, so a Nexara API token always gets 403. |
| PUT | `/clusters/:cluster_id/acme/accounts/:name` | `manage:certificate` | body: `contact?` | Change an ACME account's contact address. Empty or omitted leaves the stored contact alone — there is no way to clear it through this route, which is how it has always behaved. Proxmox allows this only for root@pam, so a Nexara API token always gets 403. |
| DELETE | `/clusters/:cluster_id/acme/accounts/:name` | `manage:certificate` | — | Deregister an ACME account. Certificates already issued through it keep working until they expire; nothing renews them afterwards. Proxmox allows this only for root@pam, so a Nexara API token always gets 403. |
| GET | `/clusters/:cluster_id/acme/challenge-schema` | `view:certificate` | — | List the dns-01 challenge plugins this Proxmox knows about and the fields each one takes, so a client can render a provider form without hardcoding one that dates. |
| GET | `/clusters/:cluster_id/acme/directories` | `view:certificate` | — | List the ACME directories Proxmox ships as presets, with their URLs. |
| GET | `/clusters/:cluster_id/acme/plugins` | `view:certificate` | — | List the cluster's ACME challenge plugins: each plugin's id (plugin), type, api, validation-delay (seconds; absent, Proxmox's 30), disable and nodes, as Proxmox stores them. The dns-01 `data` field — which holds the DNS provider's API credentials — is left out, and so is the `digest` Proxmox sends with each plugin, the checksum of the file that holds them. |
| POST | `/clusters/:cluster_id/acme/plugins` | `manage:certificate` | body: `plugin_id` `type` `api?` `data?` `disable?` `nodes?` `validation-delay?` | Create an ACME challenge plugin. For dns-01 the `data` field carries the provider's API credentials; it is stored by Proxmox and never returned by the listing. |
| GET | `/clusters/:cluster_id/acme/plugins/:plugin_id` | `view:certificate` | — | Get one ACME challenge plugin for editing: the list's fields, `has_data` (whether DNS API credentials are stored) and `digest`, the save token to send with the PUT. The credentials themselves are never returned. |
| PUT | `/clusters/:cluster_id/acme/plugins/:plugin_id` | `manage:certificate` | body: `api?` `data?` `delete?` `digest?` `disable?` `nodes?` `validation-delay?` | Change an ACME plugin. Every parameter is optional and an omitted or EMPTY one leaves the stored value alone; clearing one means naming it in `delete`, which Proxmox applies before the values sent, so a key both sent and named in `delete` is refused. Changing the DNS API while credentials are stored needs `data` re-entered: the stored credentials are only sent to the provider they were saved for. |
| DELETE | `/clusters/:cluster_id/acme/plugins/:plugin_id` | `manage:certificate` | — | Delete an ACME plugin and the credentials stored with it. Node ACME settings that name it keep the reference and stop validating; nothing rewrites them. |
| GET | `/clusters/:cluster_id/acme/tos` | `view:certificate` | query: `directory?` | Get the terms-of-service URL an ACME directory currently publishes: `directory`'s, or Proxmox's default directory's (Let's Encrypt) without it. The Proxmox node fetches it, so a non-empty `directory` needs manage:certificate as well (403 without it, nothing sent). |
| GET | `/clusters/:cluster_id/nodes/:node/acme-config` | `view:certificate` | — | Read one node's ACME settings — which account it uses and the domains it requests — together with `digest`, a save token for the node config file they live in, which is returned only to a caller who holds manage:certificate. `digest` is an opaque token and not Proxmox's own digest of the file, which Nexara never returns: that one hashes the whole file, the node's notes included, and would let a caller test guesses at them. Send the token back on the PUT, exactly as it was returned, to make the write a compare-and-swap. |
| PUT | `/clusters/:cluster_id/nodes/:node/acme-config` | `manage:certificate` | body: `acme?` `acmedomain0?` `acmedomain1?` `acmedomain2?` `acmedomain3?` `acmedomain4?` `acmedomain5?` `delete?` `digest?` | Write one node's ACME settings. An omitted or EMPTY field leaves the stored value alone — no value means "remove" — so clearing one means naming its key in `delete`. Naming a key in both is refused rather than silently resolved as a delete, which is what Proxmox would do. A request that sets nothing and clears nothing is refused too (a `digest` alone is neither), because Proxmox would rewrite the whole config file for it. A value that holds a line break or any other control character is refused with 400 before anything is sent to Proxmox, the read that checks `digest` included, because the values are written raw into the node's config file. Sending `digest` turns the write into a compare-and-swap: it is the save token a read returned, sent back unchanged, and Nexara checks it against the node config as it is now, answering 409, with nothing written, when the config changed since the token was read or the token is not one a read returned. A caller that echoes back what a read returned is unaffected; one that sends Proxmox's own raw digest, which no read returns, is always answered 409. Omitting it writes unconditionally. |
| GET | `/clusters/:cluster_id/nodes/:node/certificates` | `view:certificate` | — | List the certificates installed on one node, with their issuer, subject, SANs and validity window. |
| POST | `/clusters/:cluster_id/nodes/:node/certificates/custom` | `manage:certificate` and `manage:cluster` | body: `certificates` `force?` `key?` `restart?` | Install a custom certificate chain as the certificate one node serves, replacing its self-signed one. `key` is the PEM private key: required unless the node already holds one, write-only, and never logged, audited or returned. Proxmox refuses to overwrite a custom or ACME certificate without `force`. `restart` reloads pveproxy, which serves the web UI and the API, so the node serves the new certificate at once. Needs manage:certificate and manage:cluster. The answer's `affects_pin` is "yes" when the node is the one Nexara's api_url names, "may" when that cannot be told (a host name, a proxy, an address not yet learned) and "no" only when api_url is another member's direct address. It is "ca" instead of the first two for a cluster with no pin: live calls go on only if a CA Nexara trusts issued the new certificate. `affects_failover` is true when failover would trust the node's new fingerprint as the collector reads it. Nexara never re-pins by itself. |
| DELETE | `/clusters/:cluster_id/nodes/:node/certificates/custom` | `manage:certificate` and `manage:cluster` | query: `restart?` | Delete one node's custom certificate and key. The node serves its self-signed certificate again once pveproxy reloads (`restart`), so every client that pinned the custom one will warn. Needs manage:certificate and manage:cluster; the answer carries `affects_pin` and `affects_failover` as the upload's does. Nexara never re-pins by itself. |
| POST | `/clusters/:cluster_id/nodes/:node/certificates/order` | `manage:certificate` | body: `force?` | Order a new ACME certificate for one node. Runs as a Proxmox task — the response carries its UPID — and restarts pveproxy when it lands. |
| PUT | `/clusters/:cluster_id/nodes/:node/certificates/renew` | `manage:certificate` | body: `force?` | Renew one node's ACME certificate. Runs as a Proxmox task. Proxmox refuses to renew a certificate that is not yet due for renewal unless force is set. |
| DELETE | `/clusters/:cluster_id/nodes/:node/certificates/revoke` | `manage:certificate` | — | Revoke one node's ACME certificate and remove it. Runs as a Proxmox task. The node falls back to its self-signed certificate, so every client that pinned the ACME one will warn. |

<!-- END GENERATED ROUTES: Certificates -->

### Backup

<!-- BEGIN GENERATED ROUTES: Backup -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/backup-archives` | `view:backup` (filtered) | query: `filter_cluster_id?` | List every backup Proxmox VE lists on the backup storages of the clusters the caller can see, newest first, with the name of the guest holding each one's VMID (null when none does). |
| GET | `/backup-coverage` | `view:backup` (filtered) | query: `filter_cluster_id?` `vmid?` | Report which guests are covered by a backup and which are not, across every cluster the caller can see. Filtered rather than gated: view:backup decides which clusters' guests appear, and view:veeam — resolved separately — decides where Veeam data may be consulted, so a caller holding only the first gets the report as it was before Veeam existed. |
| GET | `/backup-storages` | `view:backup` (filtered) | query: `filter_cluster_id?` | List every backup storage listing on the clusters the caller can see (a shared storage once per cluster, a local one once per node): whether the last listing worked, what Nexara's API token may see there, and how many backups, guests and bytes it holds. |
| POST | `/clusters/:cluster_id/backup` | `manage:backup` | body: `node` `all?` `bwlimit?` `compress?` `exclude?` `exclude-path?` `fleecing?` `ionice?` `lockwait?` `mailnotification?` `mailto?` `mode?` `notes-template?` `notification-mode?` `pbs-change-detection-mode?` `performance?` `pigz?` `pool?` `protected?` `prune-backups?` `remove?` `stdexcludes?` `stop?` `stopwait?` `storage?` `vmid?` `zstd?` | Run a one-off vzdump backup of a guest, a list of guests, a resource pool or every guest on a node (vmid, pool, all and exclude; Proxmox's window offers vmid only). Runs as a background task, unless stop leaves nothing to back up: the reply is then a 200 without a task. notification-mode on a node older than Proxmox VE 8.1.0, its none on one older than 9.2.27, pbs-change-detection-mode on one older than 8.2.4 and fleecing on one older than 8.1.11 are refused with a 400 naming the version, before Proxmox is asked. Proxmox needs Sys.Modify on / from the cluster's token for bwlimit, ionice and performance, and Datastore.Allocate on the storage for prune-backups. A backup that prunes (remove, which Proxmox defaults to on, or a retention keeping fewer than all backups) also needs delete:backup, stop needs manage:node, bwlimit, ionice or performance need manage:cluster (Proxmox lets only Sys.Modify on / set them), and a mode of stop or suspend, or none (vzdump.conf's may be either), needs execute on the guests' kind. The audit entry records protected and both modes, of the notes and recipients only that they were set, and of the other options only their names (options). |
| GET | `/clusters/:cluster_id/backup-archives` | `view:backup` | query: `vmid` | List one guest's backups that Proxmox VE lists on this cluster's backup storages, newest first, as the collector last listed them, together with every listing of the cluster: which storages were read, when, which could not be, and whether Nexara's API token may see the backups there. |
| DELETE | `/clusters/:cluster_id/backup-archives` | `delete:backup` | body: `volid` `node?` | Delete one backup Proxmox VE lists on one of this cluster's backup storages, named in the request BODY, as a task. A protected archive is refused. Requires delete:backup on the cluster. |
| GET | `/clusters/:cluster_id/backup-archives/config` | `view:backup` | query: `volid` `node?` | Read the guest configuration a backup holds, live from Proxmox (vzdump extractconfig), answered as {"config": "..."}. Requires view:backup on the cluster, and view on the backup's guest kind (vm or container; both for a backup of no known kind). A cloud-init password reads as \*\*\*\*\*\*\*\*\*\*, and so does a container's environment (its env, lxc.environment, .runtime and .hooks lines) without manage:container. A user may read 20 backup configurations a minute, with GET /pbs-snapshots/identity. |
| GET | `/clusters/:cluster_id/backup-archives/file-restore` | `manage:backup` | query: `volid` `filepath?` `node?` | List the files and directories of a Proxmox Backup Server backup that Proxmox VE lists, one directory at a time, read live through Proxmox's file restore; answered as {items, total}, each {filepath, type, text, leaf, size, mtime}. A VM backup needs Proxmox to start a restore VM, which answers 503 until it is ready. Requires manage:backup on the cluster, and view on the backup's guest kind (vm or container; both for a backup of no known kind). |
| POST | `/clusters/:cluster_id/backup-archives/file-restore/download` | `manage:backup` | body: `filepath` `volid` `directory?` `node?` `tar?` | Start the download of one file, or one directory as a zip (tar.zst with tar), of a PBS backup Proxmox VE lists: answered as {ticket, expires_in} for GET /downloads/{ticket}, which streams it. Proxmox's own file restore runs it, and each download is audited as file_restore_download with the path. Requires manage:backup on the cluster, and view on the backup's guest kind (vm or container; both for a backup of no known kind). |
| GET | `/clusters/:cluster_id/backup-archives/notes` | `view:backup` | query: `volid` `node?` | Read a backup's whole note from Proxmox, answered as {"notes": "..."}. The backup lists carry its first line only. Requires view:backup on the cluster. |
| PUT | `/clusters/:cluster_id/backup-archives/notes` | `manage:backup` | body: `notes` `volid` `node?` | Replace a backup's whole note. Requires manage:backup on the cluster. |
| PUT | `/clusters/:cluster_id/backup-archives/protected` | `manage:backup` | body: `protected` `volid` `node?` | Protect a backup from pruning and deletion, or release it. A storage can limit how many of one guest's backups are protected (409 when this one would pass it). Requires manage:backup on the cluster. |
| GET | `/clusters/:cluster_id/backup-archives/prune` | `view:backup` | query: `storage` `type` `vmid` `keep_daily?` `keep_hourly?` `keep_last?` `keep_monthly?` `keep_weekly?` `keep_yearly?` `node?` | Preview a prune of one guest's backups on a backup storage: each backup with what the prune would do to it (keep, remove, protected, or renamed for one Proxmox will not touch). Requires view:backup on the cluster. |
| DELETE | `/clusters/:cluster_id/backup-archives/prune` | `delete:backup` | body: `expect_remove` `storage` `type` `vmid` `keep_daily?` `keep_hourly?` `keep_last?` `keep_monthly?` `keep_weekly?` `keep_yearly?` `node?` | Prune one guest's backups on a backup storage, as a task. Proxmox runs the prune again in its task, so expect_remove names what the preview marked remove, and the prune is refused (409) when a preview run just before it marks others. Requires delete:backup on the cluster. |
| POST | `/clusters/:cluster_id/backup-archives/refresh` | `view:backup` | — | List this cluster's backup storages now, rather than at the next pass, and wait up to 45 seconds for it: 200 when the listing is done, 202 while it still runs (it finishes on its own). Requires view:backup on the cluster. |
| POST | `/clusters/:cluster_id/backup-archives/restore` | `manage:backup` | body: `backup_type` `target_node` `vmid` `volid` `allow_identity_mismatch?` `bwlimit?` `cores?` `force?` `live_restore?` `memory?` `name?` `node?` `sockets?` `start_after_restore?` `target_storage?` `unique?` `unprivileged?` | Restore a guest from a backup Proxmox VE lists on one of this cluster's backup storages. Requires manage:backup on the cluster; force also needs delete:vm (delete:container for a ct), start_after_restore execute:vm (execute:container), live_restore execute:vm, and name, memory, cores, sockets and unprivileged manage:vm (manage:container). An archive on a node's local storage restores on that node only. The archive is read on the node that will restore it before any guest is stopped. A bwlimit of 0, or one above the lowest restore limit the cluster configures (on the datacenter or a storage), also needs manage:storage, except from Proxmox Backup Server, which Proxmox never limits. 409 for a vm onto a VMID kept for a portal customer's container. |
| GET | `/clusters/:cluster_id/backup-jobs` | `view:backup` | query: `vmid?` | List the cluster's scheduled vzdump backup jobs, read live from Proxmox, each with every option Proxmox returns, those its job editor does not show included: exclude-path (an array), ionice, lockwait, stopwait, pigz, stdexcludes, protected, remove, quiet, stop, tmpdir, dumpdir and script. With vmid, only the jobs that cover that guest, enabled or not, by Proxmox's own rule (each job's included_volumes), read through each Nexara replica's cache: fresh for two minutes, read again after a job is created, changed or deleted through that replica, and while the cluster cannot be read its last answer is served for up to 15 minutes. |
| POST | `/clusters/:cluster_id/backup-jobs` | `manage:backup` | body: `all?` `bwlimit?` `comment?` `compress?` `enabled?` `exclude?` `exclude-path?` `fleecing?` `ionice?` `job_id?` `lockwait?` `mailnotification?` `mailto?` `mode?` `node?` `notes-template?` `notification-mode?` `pbs-change-detection-mode?` `performance?` `pigz?` `pool?` `protected?` `prune-backups?` `remove?` `repeat-missed?` `schedule?` `stdexcludes?` `stop?` `stopwait?` `storage?` `vmid?` `zstd?` | Create a scheduled vzdump backup job. Nothing is required: the handler has always relayed whatever the body named and let Proxmox refuse an unusable combination with a message of its own. There is no type: Proxmox takes none, and one sent is refused. Answers {status: created, id} with the id the job was created under. Proxmox refuses a token without Sys.Modify on / and Datastore.Allocate on the job's storage. A job that prunes (remove, which Proxmox defaults to on, or a retention keeping fewer than all backups) also needs delete:backup, one with stop needs manage:node, one with bwlimit, ionice or performance manage:cluster (Proxmox lets only Sys.Modify on / set them), and one in stop or suspend mode, or with none (vzdump.conf's may be either), execute on the guests' kind. |
| PUT | `/clusters/:cluster_id/backup-jobs/:job_id` | `manage:backup` | body: `all?` `bwlimit?` `comment?` `compress?` `delete?` `enabled?` `exclude?` `exclude-path?` `fleecing?` `ionice?` `lockwait?` `mailnotification?` `mailto?` `mode?` `node?` `notes-template?` `notification-mode?` `pbs-change-detection-mode?` `performance?` `pigz?` `pool?` `protected?` `prune-backups?` `remove?` `repeat-missed?` `schedule?` `stdexcludes?` `stop?` `stopwait?` `storage?` `vmid?` `zstd?` | Change a scheduled vzdump backup job. Naming one guest selection clears the others, an explicitly empty node or comment clears that property, and delete clears the options it names — anything the body leaves out stays as it is. Setting remove or a retention keeping fewer than all backups, or clearing either, also needs delete:backup, and so does any change to a job that prunes, as it is after the change; stop needs manage:node, setting or clearing bwlimit, ionice or performance manage:cluster (Proxmox lets only Sys.Modify on / set them), and stop or suspend mode, or none, execute on the guests' kind, as the job is after the change. Proxmox refuses a token without Sys.Modify on / and Datastore.Allocate on the job's storage. |
| DELETE | `/clusters/:cluster_id/backup-jobs/:job_id` | `delete:backup` | — | Delete a scheduled vzdump backup job. Archives it already produced are left alone. Its audit row records what the job was (schedule, storage, node, mode, enabled, the guests it backed up), read before the delete, or prior_state_unknown: true; never its comment. |
| GET | `/clusters/:cluster_id/backup-jobs/:job_id/included-volumes` | `view:backup` | — | Read what a backup job covers, live from Proxmox (GET /cluster/backup/{id}/included_volumes), as its Job Detail window shows: answers {children}, each a guest (id, name, type qemu, lxc or unknown for a guest removed but not purged) with its disks (id, name, included, and Proxmox's reason for the choice). Proxmox needs Sys.Audit on / from Nexara's API token and leaves out a guest the token may not audit. |
| POST | `/clusters/:cluster_id/backup-jobs/:job_id/run` | `manage:backup` | — | Run a scheduled vzdump backup job now, outside its schedule, as the Proxmox GUI's Run now does: the job's own settings are sent to vzdump on the node the job names, or, when it names none, on every node Proxmox reports online. Whether a node starts a background task is vzdump's decision: a node holding none of the job's guests usually answers that it has nothing to back up, but an all-guests job starts a task there too unless the job has stop set, and a VMID list naming a guest that no longer exists starts one on every node, which then fails for that guest. Each task started is recorded like any other. Answers 200 with tasks (a node and upid per task), skipped (nodes that found nothing to back up), errors (a node and message per node where no backup started: not online, or refused), unconfirmed (a node and message per node whose answer did not say whether a backup started — check the task list before running the job again) and stops_running_backups (the job's stop flag, with which vzdump stops any backup already running on every node that answered with a task or with nothing to back up, and possibly on a node refused afterwards). Answers 502 when no task was confirmed and a node failed or went unconfirmed, and 409 when the job's own node is not online, in which case nothing is sent. A job that prunes needs delete:backup, as saving it does, one with stop needs manage:node, one with bwlimit, ionice or performance manage:cluster (Proxmox lets only Sys.Modify on / set them), and one in stop or suspend mode, or with none, execute on the guests' kind. |
| GET | `/clusters/:cluster_id/backup/defaults` | `view:backup` | query: `node` `storage?` | Read what vzdump on a node would use for a backup to a storage, live from Proxmox (GET /nodes/{node}/vzdump/defaults), as Proxmox's Back up now window reads it: storage, mode, notification-mode, mailto, notes-template and prune-backups, each only when Proxmox sends it. Proxmox needs Datastore.Audit or Datastore.AllocateSpace on the storage from Nexara's API token, and sends mailto only with Sys.Audit on the node. |
| GET | `/clusters/:cluster_id/jobs/schedule-analyze` | `view:cluster` | query: `schedule` `iterations?` `starttime?` | When a schedule fires next, as Proxmox works it out for its Schedule Simulator (GET /cluster/jobs/schedule-analyze): each time as a UNIX timestamp and Proxmox's own UTC text. Proxmox lets any user ask; Nexara asks view:cluster. A schedule Proxmox cannot parse is its 400. |
| GET | `/clusters/:cluster_id/pbs-servers` | `view:pbs` | — | List the PBS servers attached to this cluster. |
| GET | `/clusters/:cluster_id/pbs-snapshots` | `view:backup` | query: `backup_id` | Find a guest's PBS snapshots by its VMID, keeping only those in a datastore and namespace one of this cluster's PBS storages reads, so another cluster's guest with the same VMID is left out unless both clusters write to the same datastore and namespace, which PBS cannot tell apart. Reads the cluster's storage configuration from Proxmox. When the cluster's storages cannot be read from Proxmox it filters by the last storage list it read from that cluster since it started (nothing when there is none) and sets storage_unread: true beside items and total; the SPA then offers no restore or delete on those rows. Snapshots on a PBS server the caller may not view are left out as on /pbs-snapshots. |
| GET | `/clusters/:cluster_id/pbs-snapshots/file-restore` | `manage:backup` | query: `backup_id` `backup_time` `backup_type` `datastore` `pbs_server_id` `target_node` `filepath?` `ns?` | List the files and directories of a PBS snapshot, as the archive route does, read through the cluster's storage for its server and datastore on target_node. A read Proxmox fails answers 502 without Proxmox's own text. Requires manage:backup on the cluster, view on the snapshot's guest kind, and view:backup on the PBS server, which answers 404 to a caller who may not view it. |
| POST | `/clusters/:cluster_id/pbs-snapshots/file-restore/download` | `manage:backup` | body: `backup_id` `backup_time` `backup_type` `datastore` `filepath` `pbs_server_id` `target_node` `directory?` `ns?` `tar?` | Start the download of one file or directory of a PBS snapshot, as the archive route does, read through the cluster's storage for its server and datastore on target_node. Requires manage:backup on the cluster, view on the snapshot's guest kind, and view:backup on the PBS server, which answers 404 to a caller who may not view it. |
| GET | `/clusters/:cluster_id/pbs-snapshots/identity` | `view:backup` | query: `backup_id` `backup_time` `backup_type` `datastore` `pbs_server_id` `target_node` `ns?` | Read the uid of the guest a PBS snapshot is a backup of, from the meta of the configuration it holds, read live from Proxmox (vzdump extractconfig) through the cluster's storage for its server and datastore on target_node, as a restore there reads it; answered as {"uid": "..."}, null when it has none. Requires view:backup on the cluster, view on the backup's guest kind (vm or container), and view:backup on the PBS server, which answers 404 to a caller who may not view it. A read Proxmox fails answers 502 without Proxmox's own text. A user may read 20 backup configurations a minute, with GET /backup-archives/config. |
| POST | `/clusters/:cluster_id/restore` | deferred | body: `backup_id` `backup_time` `backup_type` `datastore` `pbs_server_id` `target_node` `vmid` `allow_identity_mismatch?` `bwlimit?` `cores?` `force?` `live_restore?` `memory?` `name?` `ns?` `sockets?` `start_after_restore?` `storage?` `unique?` `unprivileged?` | Restore a PBS snapshot onto this cluster as a guest. The archive is addressed through the cluster's Proxmox storage for the snapshot's PBS server and datastore, so one must be configured in Proxmox first. Requires manage:backup on this cluster and view:backup on the PBS server (on the cluster it is attached to, or instance-wide when it is standalone); a server the caller cannot view answers 404. start_after_restore also requires execute:vm (execute:container for a ct) on this cluster, and so does a force restore over a guest that is not stopped, on that guest's kind, since it stops it first. force also requires delete:vm (delete:container for a ct) on this cluster, checked from the request before anything is looked up, because overwriting a guest replaces it as deleting it would; Proxmox itself would accept VM.Backup. live_restore requires execute:vm, and name, memory, cores, sockets and unprivileged manage:vm (manage:container for a ct), from the request as well. 409 for a vm onto a VMID kept for a portal customer's container. Runs as a background task. |
| GET | `/clusters/:cluster_id/vms/:vm_id/veeam` | `view:veeam` | — | Read one guest's Veeam protection: whether it has a restore point, how recent, how it was correlated, its latest malware verdict, and the recent points themselves. Gated on view:veeam for the cluster rather than view:vm — a caller who may see the guest is not thereby entitled to its backup posture. The only cluster-scoped route in this domain, because it is the only one whose subject is a guest rather than a Veeam server. |
| GET | `/pbs-servers` | `view:pbs` (filtered) | — | List the PBS servers the caller can see. Filtered rather than gated: a cluster-bound server needs view:pbs on its cluster, and a standalone one needs it instance-wide. |
| POST | `/pbs-servers` | deferred | body: `api_url` `name` `token_id` `token_secret` `allow_private_address?` `attached_cluster_id?` `tls_fingerprint?` | Add a PBS server. Requires manage:pbs on the cluster named in the body, or the instance-wide manage:pbs when the server is standalone. |
| GET | `/pbs-servers/:id` | deferred | — | Get one PBS server's connection details. The token secret is never returned. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:id` | deferred | body: `allow_private_address?` `api_url?` `attached_cluster_id?` `name?` `tls_fingerprint?` `token_id?` `token_secret?` | Change a PBS server. Every parameter is optional; the ones omitted are left as they are, and re-pointing the API URL or changing the certificate fingerprint without re-entering the token secret is refused outright. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| DELETE | `/pbs-servers/:id` | deferred | — | Remove a PBS server. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/datastores` | deferred | — | List the datastores a PBS server holds, in PBS's shape: store, comment (the first line of its notes), mount-status (mounted or notmounted for a removable datastore, nonremovable otherwise; PBS 3.3), maintenance (the maintenance mode as stored, type=...\[,message="..."\], absent for none) and backend-type (filesystem or s3; PBS 4.0). Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores` | deferred | body: `name` `path` `backend?` `backing-device?` `comment?` `counter-reset-schedule?` `gc-on-unmount?` `gc-schedule?` `keep-daily?` `keep-hourly?` `keep-last?` `keep-monthly?` `keep-weekly?` `keep-yearly?` `maintenance-mode?` `max-snapshot-time-skew?` `notification-mode?` `notification-thresholds?` `notify?` `notify-user?` `overwrite-in-use?` `prune-schedule?` `reuse-datastore?` `tuning?` `verify-new?` | Add a datastore to a PBS server, as PBS's Add Datastore does: local (a path), removable (backing-device and a relative path, PBS 3.2.12) or S3 (backend, PBS 4.0.4). An S3 bucket PBS cannot reach is refused before any task starts. The path must be clean (no . or .. segment), absolute or, with a backing device, relative; it cannot be / or inside a system directory (/etc, /usr, /bin, /sbin, /lib, /lib64, /root, /boot, /proc, /sys, /dev, /run, /var, /home), and an S3 datastore's cache cannot be a top-level directory. Answers {upid}, the create-datastore task, which Nexara records. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone, and delete:backup too with reuse-datastore or overwrite-in-use, which destroy what another datastore holds; PBS asks Nexara's token for Datastore.Allocate on /datastore, and for a backing-device also Sys.Modify on /system/disks. |
| DELETE | `/pbs-servers/:pbs_id/datastores/:store` | deferred | query: `destroy-data?` `digest?` `keep-job-configs?` | Remove a datastore's configuration from a PBS server and, with destroy-data, its contents (for an S3 datastore the bucket's objects and the local cache). Unless keep-job-configs is set PBS also removes the datastore's verify, sync, prune and tape jobs and its permissions; the audit row counts what was removed. Answers {upid}, the delete-datastore task, which Nexara records. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone, and delete:backup too with destroy-data, and, unless keep-job-configs is set, delete:backup and manage:access too, whatever Nexara can see of the datastore's jobs and permissions: PBS removes them all, and lists only what its token may audit. PBS asks Nexara's token for Datastore.Allocate on /datastore, and for a removable datastore also Sys.Modify on /system/disks. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/active-operations` | deferred | — | Read the read and write operations running on a datastore, which a maintenance mode waits on. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for Datastore.Audit on the datastore. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/config` | deferred | — | Read a datastore's PBS configuration, as PBS gives it — its backing path, notification settings and tuning, an S3 datastore's backend, a removable one's backing-device and gc-on-unmount, and max-snapshot-time-skew among the rest — with the digest of PBS's configuration file, which a change sends back. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/datastores/:store/config` | deferred | body: `comment?` `counter-reset-schedule?` `delete?` `digest?` `gc-on-unmount?` `gc-schedule?` `maintenance-mode?` `max-snapshot-time-skew?` `notification-mode?` `notification-thresholds?` `notify?` `notify-user?` `tuning?` `verify-new?` | Change a datastore's options, under PBS's own names, as PBS's Options do: only what the body names is sent, delete clears the options it names, and digest, the one the config read answered, makes PBS refuse the change (409) when its configuration has changed since. PBS refuses an option it does not know and changes nothing. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone; PBS asks Nexara's token for Datastore.Modify on the datastore. The maintenance types PBS sets itself are refused with 400. Audited as datastore_options_updated, naming the fields, the gc_schedule and the maintenance_type ("" once cleared). |
| GET | `/pbs-servers/:pbs_id/datastores/:store/gc` | deferred | — | Read a datastore's garbage collection status, live from PBS, in its own words: the last run's task and figures (index and disk bytes, removed and pending bytes and chunks, bad chunks), and from PBS 3.2 the schedule, the next run and how the last run ended, each left out when there is none; the upid is null before any run, and the deduplication factor is index-data-bytes over disk-bytes. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/gc` | deferred | — | Start garbage collection on a datastore, which reclaims the chunks no snapshot references any more. Runs as a background PBS task. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/groups` | deferred | query: `ns?` | List the backup groups of one namespace of a datastore, read live from PBS and answered in PBS's shape: backup-type, backup-id, last-backup (0 for a group with no snapshot, which PBS lists from 4.1.9), backup-count, owner and comment, the first line of its note. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/datastores/:store/groups` | deferred | body: `backup_id` `backup_type` `ns?` | Remove a backup group, every snapshot of one guest in one namespace, named in the request BODY. PBS keeps the protected snapshots and refuses in its own words once it has removed the rest; that is audited too, with partial: true and PBS's sentence as error. Audited as backup_group_deleted. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/groups/move` | deferred | body: `backup_id` `backup_type` `merge_group?` `ns?` `target_ns?` | Move a backup group to another namespace of its datastore (proxmox-backup 4.1.9), as a PBS task answered as {"upid"}; audited as backup_group_moved. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/groups/notes` | deferred | query: `backup_id` `backup_type` `ns?` | Read a backup group's whole free-text note, answered as {"comment": "..."}. The group list carries only its first line. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/datastores/:store/groups/notes` | deferred | body: `backup_id` `backup_type` `comment` `ns?` | Replace a backup group's whole free-text note. Audited as backup_group_notes_updated. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/datastores/:store/groups/owner` | deferred | body: `backup_id` `backup_type` `owner` `ns?` | Give a backup group, every snapshot of one guest, to another user or API token. PBS adds snapshots to a group only for its owner, or for the owner's user when the owner is a token, so a storage that signs in as anyone else fails with "backup owner check failed". Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/groups/snapshots` | deferred | query: `backup_id` `backup_type` `ns?` | List one backup group's snapshots, read live from PBS and answered in PBS's shape: each one's backup-type, backup-id, backup-time, size, verification, protected, comment, owner, files (filename, crypt-mode and size, the size absent for a file the snapshot's manifest does not list) and the fingerprint of the key that encrypted or signed it, which the collected snapshot list does not keep. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/mount` | deferred | — | Mount a removable datastore's device (PBS 3.2.12), as PBS's Mount does. PBS then runs the datastore's run-on-mount sync jobs as a second task. Answers {upid}, the mount task, which Nexara records. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone, and delete:backup too when a run-on-mount job of the datastore removes vanished snapshots or the jobs cannot be read; PBS asks Nexara's token for Datastore.Modify on the datastore and Sys.Modify on /system/disks. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/namespaces` | deferred | query: `max_depth?` `parent?` | List a datastore's namespaces, read live from PBS: the parent first, then those below it max_depth levels deep, each one PBS lets the server's token see. Each is {"ns"}, its levels joined by /, with a comment where PBS sends one. A PBS before 2.2 has no namespaces and answers 404. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/namespaces` | deferred | body: `name` `parent?` | Add a namespace to a datastore, answered as {"ns"}. PBS refuses one that exists and one more than 7 levels below the root. Audited as namespace_created. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/datastores/:store/namespaces` | deferred | body: `ns` `delete_groups?` | Remove a namespace and every namespace below it, named in the request BODY. Without delete_groups PBS removes only the namespaces that hold no backup group and refuses the rest in its own words; with it every group goes too, but protected snapshots. Audited as namespace_deleted with delete_groups; PBS removes what it can before such a refusal, so one is audited too, with partial: true and PBS's sentence as error, and still answered as PBS's refusal. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/namespaces/move` | deferred | body: `ns` `target_ns` `delete_source?` `max_depth?` `merge_groups?` | Move a namespace, with its backup groups and the namespaces below it, to target_ns (proxmox-backup 4.1.9), as a PBS task answered as {"upid"}; audited as namespace_moved. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/prune` | deferred | body: `backup_id` `backup_type` `dry_run?` `keep_daily?` `keep_hourly?` `keep_last?` `keep_monthly?` `keep_weekly?` `keep_yearly?` `ns?` | Apply a retention policy to ONE backup group of a datastore, optionally as a dry run that only reports what it would remove. Every keep-\* count is optional and 0 means "do not send this rule"; with none sent nothing is removed. A dry run requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone; a real prune removes snapshots and requires delete:backup there instead, as deleting a snapshot does. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/prune-datastore` | deferred | body: `dry_run?` `keep_daily?` `keep_hourly?` `keep_last?` `keep_monthly?` `keep_weekly?` `keep_yearly?` `max_depth?` `ns?` | Prune every backup group of a namespace, and of those max_depth levels below it, by the keep counts, as PBS's Prune All does: a PBS task, answered as {"upid"}, whose log is the result. With no keep count PBS keeps everything. A real prune is audited as datastore_prune_started. A dry run removes nothing and requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone; a real prune requires delete:backup there instead, as deleting a snapshot does. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/pull` | deferred | body: `remote-store` `burst-in?` `burst-out?` `decryption-keys?` `encrypted-only?` `group-filter?` `max-depth?` `ns?` `rate-in?` `rate-out?` `remote?` `remote-ns?` `remove-vanished?` `resync-corrupt?` `transfer-last?` `verified-only?` `worker-threads?` | Pull into a datastore once, as PBS's pull does, from a remote's datastore (remote-store; without remote, another datastore of this server), with a sync job's options and no job: a PBS task, answered as {"upid"} and audited as datastore_pull_started. PBS refuses what its own rules refuse, such as a local pull from the datastore to itself, in its own words. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone, delete:backup there too with remove-vanished (PBS then deletes what the source no longer has), and manage:pbs there too when it names an encryption key (PBS asks Nexara's token for Sys.Modify on /system/encryption-keys/{id}). PBS asks Nexara's token for Datastore.Backup here (a local pull: Datastore.Backup on the source datastore too) and Remote.Read on the remote's datastore, and Datastore.Prune here with remove-vanished. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/push` | deferred | body: `remote` `remote-store` `burst-in?` `burst-out?` `encrypted-only?` `encryption-key?` `group-filter?` `max-depth?` `ns?` `rate-in?` `rate-out?` `remote-ns?` `remove-vanished?` `transfer-last?` `verified-only?` `worker-threads?` | Push a datastore to a remote's datastore once (PBS 3.3; an older server answers 501), with a sync job's options and no job: a PBS task, answered as {"upid"} and audited as datastore_push_started. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone, delete:backup there too with remove-vanished (PBS then deletes what the source no longer has), and manage:pbs there too when it names an encryption key (PBS asks Nexara's token for Sys.Modify on /system/encryption-keys/{id}). PBS asks Nexara's token for Datastore.Read or Datastore.Backup on the source datastore and Remote.DatastoreBackup on the remote's, and Remote.DatastorePrune there with remove-vanished. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/rrd` | deferred | query: `cf?` `timeframe?` | Read a datastore's RRD performance series — transfer rate and IOPS. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/s3-refresh` | deferred | — | Refresh an S3 datastore's local cache from its bucket (PBS 4.0.4), as PBS's Refresh contents from S3 bucket does: the datastore is in maintenance while the task runs. Answers {upid}, the task, which Nexara records. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone; PBS asks Nexara's token for Datastore.Modify on the datastore. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/s3-statistics` | deferred | — | Read a datastore's backend type and, for an S3 datastore from PBS 4.1.7, its counters since they were last reset: bytes downloaded and uploaded and the GET, POST, PUT, HEAD and DELETE requests; s3-statistics is null otherwise. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for Datastore.Audit on the datastore. |
| DELETE | `/pbs-servers/:pbs_id/datastores/:store/snapshots` | deferred | body: `backup_id` `backup_time` `backup_type` `ns?` | Delete one snapshot from a datastore. The snapshot is named in the request BODY, not the query string. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/snapshots/notes` | deferred | query: `backup_id` `backup_time` `backup_type` `ns?` | Read a snapshot's whole free-text note, answered as {"comment": "..."}. The snapshot list carries only the note's first line. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/datastores/:store/snapshots/notes` | deferred | body: `backup_id` `backup_time` `backup_type` `comment` `ns?` | Replace a snapshot's whole free-text note. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/datastores/:store/snapshots/protect` | deferred | body: `backup_id` `backup_time` `backup_type` `protected` `ns?` | Set or clear a snapshot's protected flag, which exempts it from pruning and from deletion. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/datastores/:store/status` | deferred | query: `verbose?` | Read a datastore's status live from PBS, as its Summary does: total, used and avail bytes (0 where the token may not audit the datastore), the backend type and, from PBS 4.1.7, an S3 datastore's counters. With verbose PBS also walks the datastore and answers counts, the groups holding snapshots and those snapshots per backup type ct, host, vm and other (a type with none is left out), and gc-status, the last garbage collection. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for Datastore.Audit or Datastore.Backup on the datastore for the sizes. A datastore in offline maintenance or S3 refresh maintenance, or being unmounted or deleted, answers 409 datastore_in_maintenance with PBS's own sentence. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/unmount` | deferred | — | Unmount a removable datastore's device (PBS 3.2.12), as PBS's Unmount does: PBS puts the datastore in maintenance mode unmount, waits for its running tasks and, with gc-on-unmount, collects garbage first. Answers {upid}, the unmount task, which Nexara records. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone; PBS asks Nexara's token for Datastore.Modify on the datastore and Sys.Modify on /system/disks. |
| POST | `/pbs-servers/:pbs_id/datastores/:store/verify` | deferred | body: `backup_id?` `backup_time?` `backup_type?` `ignore_verified?` `max_depth?` `ns?` `outdated_after?` `read_threads?` `verify_threads?` | Verify a namespace of a datastore (ns; empty or omitted, the root) and those max_depth levels below it, or one backup group of it (backup_type and backup_id), or one snapshot (backup_time too), as PBS's Verify All and a row's Verify do: a PBS task, answered as {"upid"} and audited as datastore_verify_started. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/datastores/status` | deferred | — | Read every datastore's usage in one call, as PBS answers it: the sizes, a month of usage history, PBS's estimate of when it is full, and the last garbage collection's figures, the deduplication and the bad chunks among them. A datastore PBS cannot size (unmounted, offline, unreadable) has total, used and avail null, with PBS's error or mount-status. A sized one carries what PBS reckons from a month of its RRD: history (usage as used over total, null where there is no sample), history-start and history-delta (Unix seconds) and estimated-full-date (Unix seconds; 0 or a time already past means never; absent with fewer than seven samples), and gc-status, the last garbage collection's figures as on .../datastores/{store}/gc, with still-bad the chunks still marked bad. From PBS 4.0 each datastore has its backend-type (filesystem or s3). Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/metrics` | deferred | query: `timeframe?` | Read the collected per-datastore metrics for a PBS server — the latest sample per datastore, or a history window downsampled to a fixed bucket width. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/node-status` | deferred | — | Read a PBS server's version, release and repoid and, when its token may see it, its CPU, IO delay, memory, swap, root disk, load, uptime, CPU model, kernel, boot mode and certificate fingerprint. PBS shows the status only with Sys.Audit on /system/status; without it status is null and status_refused is true, and the version is still answered. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/prune-jobs` | deferred | query: `store?` | List the prune jobs configured on a PBS server, read live rather than from a collected table, optionally narrowed to one datastore with ?store=. Retention is reported from prune jobs, not from a datastore's own configuration. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/prune-jobs` | deferred | body: `schedule` `store` `comment?` `disable?` `job_id?` `keep-daily?` `keep-hourly?` `keep-last?` `keep-monthly?` `keep-weekly?` `keep-yearly?` `max-depth?` `ns?` | Add a prune job, under PBS's own option names, as PBS's Add Prune Job does: store and schedule are required; its id is job_id, and without one Nexara makes one as PBS's GUI does (s- and 13 characters of a UUID). Answers {status: created, id}. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone, as the job deletes backups; PBS asks Nexara's token for Datastore.Modify on the job's datastore and namespace, here and on a change, removal or run. |
| GET | `/pbs-servers/:pbs_id/prune-jobs/:job_id` | deferred | — | Read a prune job live from PBS, as {config, digest}: the job under PBS's own option names, and the digest of PBS's configuration file, which a change sends back. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/prune-jobs/:job_id` | deferred | body: `comment?` `delete?` `digest?` `disable?` `keep-daily?` `keep-hourly?` `keep-last?` `keep-monthly?` `keep-weekly?` `keep-yearly?` `max-depth?` `ns?` `schedule?` `store?` | Change a prune job, as PBS's Edit does: only what the body names is sent, delete clears the options it names, an empty ns moves the job to the root namespace, and digest, the job read's, makes PBS refuse the change (409) when its configuration has changed since; a job PBS no longer holds is 404. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone, as the job deletes backups. |
| DELETE | `/pbs-servers/:pbs_id/prune-jobs/:job_id` | deferred | query: `digest?` | Remove a prune job; it prunes nothing more, and removes no snapshot itself. With digest PBS refuses (409) when its configuration has changed since that read. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/prune-jobs/:job_id/run` | deferred | — | Run a prune job now, a disabled one too, as PBS's Run now does: PBS prunes the job's datastore and namespace by its keep counts as a background task, whose UPID is answered and audited as prune_job_triggered with pbs_upid. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone, as it deletes backups. |
| GET | `/pbs-servers/:pbs_id/remotes` | deferred | — | List the server's remotes, the PBS servers its sync jobs pull from and push to, read live and never with their passwords: name, host, port, auth-id, fingerprint and comment (and use-node-proxy from PBS 4.1.6), of those Nexara's token holds Remote.Audit on. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/remotes/:remote` | deferred | — | Read one remote, without its password, with the save_token of remote.cfg the change is sent with. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for Remote.Audit on the remote. |
| GET | `/pbs-servers/:pbs_id/remotes/:remote/datastores` | deferred | — | List a remote's datastores, which the server reads from the remote itself, signing in with the remote's credentials, each as store and comment; a remote it cannot reach answers 502, in one fixed sentence. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for Remote.Audit on the remote. |
| GET | `/pbs-servers/:pbs_id/remotes/:remote/datastores/:store/groups` | deferred | query: `ns?` | List the backup groups of one namespace of a remote's datastore, read from the remote as its datastores are: backup-type, backup-id, last-backup, backup-count and owner. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for Remote.Audit on the remote. |
| GET | `/pbs-servers/:pbs_id/remotes/:remote/datastores/:store/namespaces` | deferred | — | List the namespaces of a remote's datastore, each {"ns"} (empty for the root), read from the remote as its datastores are. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; PBS asks Nexara's token for Remote.Audit on the remote. |
| GET | `/pbs-servers/:pbs_id/snapshots` | deferred | query: `datastore?` | List the snapshots Nexara has collected for a PBS server, optionally narrowed to one datastore, in every namespace. Each carries its ns (empty for the root), verify_state (PBS's last verification, ok or failed; empty when never verified, and verified is ok) and crypt_mode (none, mixed, sign-only or encrypt, as PBS's Content view sums the snapshot's archives). Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/sync-jobs` | deferred | — | List the sync jobs Nexara has collected for a PBS server. Each carries config, the whole job as PBS answers it under PBS's own key names (ns, remote-ns, owner, remove-vanished, group-filter and the rest; {} until a PBS pass has read it), beside last_run_state, last_run_endtime (Unix seconds, 0 before a first run), last_run_upid and next_run. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/sync-jobs` | deferred | body: `remote-store` `store` `active-encryption-key?` `associated-key?` `burst-in?` `burst-out?` `comment?` `encrypted-only?` `group-filter?` `job_id?` `max-depth?` `ns?` `owner?` `rate-in?` `rate-out?` `remote?` `remote-ns?` `remove-vanished?` `resync-corrupt?` `run-on-mount?` `schedule?` `sync-direction?` `transfer-last?` `unmount-on-done?` `verified-only?` `worker-threads?` | Create a sync job, as PBS's Add Pull and Add Push do, under PBS's own option names; answered with the job's id. Without a remote the job syncs between two datastores of the server. PBS makes root@pam the owner of what a job without an owner syncs, which it lets Nexara's token set only with Datastore.Modify on the datastore. PBS refuses an option it does not know, and a local job from a datastore to itself, in its own words. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone, and delete:backup there too with remove-vanished, whose runs delete the target's backups the source no longer has, and manage:pbs there too when it sets active-encryption-key or associated-key; PBS asks Nexara's token for Datastore.Audit and Datastore.Backup on the datastore and Remote.Read on the remote's datastore (a push job: Remote.DatastoreBackup there, and Datastore.Read or Datastore.Backup here), and Datastore.Prune (Remote.DatastorePrune) for remove-vanished. Answers {status, id}. Audited as sync_job_created, naming the options it set. |
| GET | `/pbs-servers/:pbs_id/sync-jobs/:job_id` | deferred | — | Read a sync job's configuration, live from PBS, answered as {"config", "digest"}: config is the job under PBS's own option names, and digest the one a change sends back. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/sync-jobs/:job_id` | deferred | body: `active-encryption-key?` `associated-key?` `burst-in?` `burst-out?` `comment?` `delete?` `digest?` `encrypted-only?` `group-filter?` `max-depth?` `ns?` `owner?` `rate-in?` `rate-out?` `remote?` `remote-ns?` `remote-store?` `remove-vanished?` `resync-corrupt?` `run-on-mount?` `schedule?` `store?` `transfer-last?` `unmount-on-done?` `verified-only?` `worker-threads?` | Change a sync job, as PBS's Edit does: only what the body names is sent, delete clears the options it names, and digest, the one the read answered, makes PBS refuse the change (409) when its configuration has changed since. PBS refuses an option it does not know and changes nothing. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone, and delete:backup there too when the job is left with remove-vanished, set by the change or already (read from PBS, else from what Nexara last collected; a job neither tells of counts as having it). A job that has encryption keys, before or after the change (or one that cannot be read), is changed only with manage:pbs too, unless the change is limited to comment, schedule and the rate and burst limits (403 otherwise); a change without a digest is pinned to the read it just made. PBS asks Nexara's token for what a create would need, for the job as it was and as it will be. Audited as sync_job_updated, naming the fields it changed. |
| DELETE | `/pbs-servers/:pbs_id/sync-jobs/:job_id` | deferred | query: `digest?` | Remove a sync job; what it synced stays. digest, the one the read answered, makes PBS refuse (409) when its configuration has changed since. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone; PBS asks Nexara's token for what a change of the job would need. Audited as sync_job_deleted. |
| POST | `/pbs-servers/:pbs_id/sync-jobs/:job_id/run` | deferred | — | Run a PBS sync job now. Runs as a background PBS task. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone, and delete:backup there too for a job with remove-vanished, whose run deletes the target's backups the source no longer has. Nexara reads the job from PBS, or else from what it last collected; a job neither tells of counts as having it. |
| GET | `/pbs-servers/:pbs_id/tasks` | deferred | query: `errors?` `limit?` `running?` `since?` `start?` `statusfilter?` `store?` `typefilter?` `until?` `userfilter?` | List a PBS server's tasks, newest first, filtered and paged on the server. The answer's total is PBS's paging contract: the offset plus the rows returned, and one more while the page was full, so more rows exist while total is above start plus the items. PBS shows a token only its own tasks and the jobs it may run, unless it holds Sys.Audit on /system/tasks. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/tasks/:upid` | deferred | — | Get one PBS task's status. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/tasks/:upid/log` | deferred | query: `limit?` `start?` `test_status?` | Read one PBS task's log lines and its whole line count, total. With neither start nor limit the answer is the log's last 5,000 lines; with either, one page as PBS reads it, each sent only when given (PBS reads 50 lines when limit is left out). Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. With test_status the answer also carries active, whether the task's worker still runs, read with the log: a client following a running task stops once it is false, with one request per tick. A realm sync's log (realm-sync, a preview's too) lists the directory's users, so it also needs manage:access on the same scope. |
| POST | `/pbs-servers/:pbs_id/tasks/:upid/stop` | deferred | — | Stop a running PBS task. PBS aborts it without waiting. PBS lets Nexara's token stop only its own tasks unless it holds Sys.Modify on /system/tasks, and answers 403 for the rest. Audited as task_stopped. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/verify-jobs` | deferred | — | List the verify jobs Nexara has collected for a PBS server. Each carries config as on the sync jobs (ns, max-depth, ignore-verified, outdated-after and the rest), last_run_state, last_run_endtime, last_run_upid and next_run. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/verify-jobs` | deferred | body: `store` `comment?` `ignore-verified?` `job_id?` `max-depth?` `ns?` `outdated-after?` `read-threads?` `schedule?` `verify-threads?` | Add a verify job, under PBS's own option names, as PBS's Add Verify Job does; its id is job_id, and without one Nexara makes one as PBS's GUI does (v- and 13 characters of a UUID). Answers {status: created, id}. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone; PBS asks Nexara's token for Datastore.Verify on the job's datastore and namespace, here and on a change or removal. |
| GET | `/pbs-servers/:pbs_id/verify-jobs/:job_id` | deferred | — | Read a verify job live from PBS, as {config, digest}: the job under PBS's own option names, and the digest of PBS's configuration file, which a change sends back. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/verify-jobs/:job_id` | deferred | body: `comment?` `delete?` `digest?` `ignore-verified?` `max-depth?` `ns?` `outdated-after?` `read-threads?` `schedule?` `store?` `verify-threads?` | Change a verify job, as PBS's Edit does: only what the body names is sent, delete clears the options it names, an empty ns moves the job to the root namespace, and digest, the job read's, makes PBS refuse the change (409) when its configuration has changed since; a job PBS no longer holds is 404. The job's row is written from PBS's read-back, and its audit row (verify_job_updated) names the options the change moved. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/verify-jobs/:job_id` | deferred | query: `digest?` | Remove a verify job; the snapshots it verified keep their verification. With digest PBS refuses (409) when its configuration has changed since that read. A job PBS no longer holds is 404, and its row goes. Requires delete:backup on the server's cluster, or the instance-wide delete:backup when it is standalone. |
| POST | `/pbs-servers/:pbs_id/verify-jobs/:job_id/run` | deferred | — | Run a PBS verify job now. Runs as a background PBS task. Requires manage:backup on the server's cluster, or the instance-wide manage:backup when it is standalone. |
| POST | `/pbs-servers/check` | deferred | body: `api_url` `token_id` `allow_private_address?` `attached_cluster_id?` `pbs_server_id?` `tls_fingerprint?` `token_secret?` | Check a PBS server before it is saved: whether the address answers, whether PBS accepts the token, its version, and which of the privileges Nexara's token needs it holds. Nothing is stored and no audit row is written. The answer is the same as the server page's permission probe; a server that does not answer is an answer, not an error. For an edit, pbs_server_id names the server, and a token_secret left out is read from the stored one only while api_url and tls_fingerprint are the stored ones; otherwise the answer asks for the secret again. Requires manage:pbs on the cluster named in the body, or the instance-wide manage:pbs when standalone, and for an edit manage:pbs on the server's own scope too. Rate limited, since it dials an address the caller names. |
| GET | `/pbs-snapshots` | `view:backup` (filtered) | query: `backup_id` | Find every PBS snapshot across every server for one backup id (a guest's VMID). Filtered rather than gated: a cluster-bound server's snapshots need view:backup on its cluster, and a standalone server's need it instance-wide. |
| GET | `/veeam-servers` | `view:veeam` | — | List the registered Veeam Backup & Replication servers. The configured account name is returned only to a manage:veeam holder — it is half of a domain administrator credential, and view:veeam is seeded to the built-in Viewer. |
| POST | `/veeam-servers` | `manage:veeam` | body: `base_url` `name` `password` `username` `acknowledge_insecure_tls?` `allow_private_address?` `tls_fingerprint?` `verify_tls?` | Register a Veeam Backup & Replication server (VBR 13.1+). The server is probed before it is stored, so a failed connection is a failed create: the probe is what produces the pinned API revision, and a row without one would fall back to whatever schema the server chooses to default to. The product version and licence edition it reports are recorded with it. |
| GET | `/veeam-servers/:id` | `view:veeam` | — | Get one Veeam server's connection details. The password is never returned, and the account name only to a manage:veeam holder. |
| PUT | `/veeam-servers/:id` | `manage:veeam` | body: `acknowledge_insecure_tls?` `allow_private_address?` `base_url?` `enabled?` `name?` `password?` `tls_fingerprint?` `username?` `verify_tls?` | Change a Veeam server. Every parameter is optional and the ones omitted are left as they are. Changing the address, the credentials or the TLS handling re-probes the server; renaming it or toggling enabled does not, so an unreachable server can still be disabled. Re-pointing the address without re-entering the password is refused outright. |
| DELETE | `/veeam-servers/:id` | `delete:veeam` | — | Remove a Veeam server and the credential stored with it. Collected inventory goes with it. |
| GET | `/veeam-servers/:id/backup-objects` | `view:veeam` (filtered) | — | List the guests this server backs up, one row per Veeam backup object: a guest backed up before and after an upgrade to Veeam 13.2 has two. Two rows can also share a NAME without being the same guest — that is a rebuilt guest whose replacement reused its name, which is what the SMBIOS uuid tells apart. Filtered on view:veeam per cluster. |
| PUT | `/veeam-servers/:id/backup-objects/:object_id/guest` | deferred | body: `guest_cluster_id?` `vmid?` | Pin a backup object to a guest by VMID, overriding automatic correlation, or clear the pin and hand the object back to it. Requires manage:veeam on the cluster the object's Veeam cluster is mapped to; the guest must be on that same cluster, because the object's backups were placed in that one Proxmox cluster and cannot belong to another. Audited under the object's cluster. |
| GET | `/veeam-servers/:id/backup-objects/:object_id/restore-points` | deferred | — | List one backup object's restore points, with malware status and file-level restore availability. Requires view:veeam on the cluster the object's Veeam cluster maps to, or the instance-wide view:veeam when it is unmapped. A caller who may not see the object gets 404 rather than 403, so the answer cannot confirm that a guest exists on a cluster they have no access to. |
| GET | `/veeam-servers/:id/clusters` | `view:veeam` | — | List the Proxmox clusters this server protects, as Veeam's inventory names them, with the Nexara cluster each is mapped to, a suggested one, and how many guests' backups each holds. A placeholder row carries the mapping from before Nexara could tell them apart. Global view:veeam: the answer spans clusters by construction, and a partial one would make the mapping UI silently incomplete. |
| PUT | `/veeam-servers/:id/clusters/:veeam_cluster_id` | `manage:veeam` | body: `mapped_cluster_id?` `not_managed?` | Map one of the server's Veeam clusters to a Nexara cluster, detach it, or mark it as not managed here. Every cluster-scoped Veeam permission resolves through this mapping, so the write needs GLOBAL manage:veeam — not a grant on the cluster being attached, which would let a holder scoped to cluster A point a Veeam cluster holding cluster B's guests at A and read it. Audited as veeam_cluster_mapped, veeam_cluster_unmapped or veeam_cluster_not_managed. |
| GET | `/veeam-servers/:id/infrastructure` | `view:veeam` | — | List Veeam's own guests on the protected clusters — worker appliances and the VBR server itself. Backup coverage excludes these, and an exclusion nobody can inspect is indistinguishable from a coverage bug. Global view:veeam, like the repository and cluster listings: the answer spans every cluster the server protects. |
| GET | `/veeam-servers/:id/jobs` | `view:veeam` (filtered) | — | List the server's Proxmox backup jobs with their last result and progress. guests_count is how many guests a job's last finished run processed (null until one is counted); objects_count is Veeam's count of what the job includes, where a resource pool is one. Filtered rather than gated: a job appears when the caller holds view:veeam on a cluster its backups reached, and a job Nexara cannot place yet needs the instance-wide grant. cluster_id is the cluster when the job reached exactly one, else null. |
| POST | `/veeam-servers/:id/jobs/:job_id/disable` | deferred | — | Take a Veeam job off its schedule. The quietest destructive action in the integration: nothing is deleted and no alarm is raised anywhere, so protection stops accruing while every existing restore point sits there looking healthy. Requires execute:veeam on every cluster the job's backups reached, or the instance-wide execute:veeam when Nexara cannot place all of them. A job the caller cannot view answers 404. |
| POST | `/veeam-servers/:id/jobs/:job_id/enable` | deferred | — | Put a Veeam job back on its schedule. Requires execute:veeam on every cluster the job's backups reached, or the instance-wide execute:veeam when Nexara cannot place all of them. A job the caller cannot view answers 404. |
| POST | `/veeam-servers/:id/jobs/:job_id/start` | deferred | — | Start a Veeam backup job now. Asynchronous: the session that comes back is a starting state for the poll loop to settle, never a result. A job with no objects to process answers started=false and creates no run, which is reported as its own outcome rather than as a success nobody can find afterwards. Requires execute:veeam on every cluster the job's backups reached, or the instance-wide execute:veeam when Nexara cannot place all of them. A job the caller cannot view answers 404. |
| POST | `/veeam-servers/:id/jobs/:job_id/stop` | deferred | — | Stop a Veeam job's running session. Disruptive: the run is abandoned and the guests it had not reached keep whatever recovery point they already had. Recorded as Nexara-initiated so the veeam_job_failed alert does not fire for it — Veeam itself records a cancelled run as "Failed". Requires execute:veeam on every cluster the job's backups reached, or the instance-wide execute:veeam when Nexara cannot place all of them. A job the caller cannot view answers 404. |
| GET | `/veeam-servers/:id/orphaned-objects` | `view:veeam` (filtered) | — | List backup objects whose Veeam cluster IS mapped but which match no guest on it — restore points held for machines that no longer exist in the form that was backed up. Filtered on view:veeam per cluster, and every row here has a mapped Veeam cluster by construction, so a caller scoped elsewhere sees none of it. |
| GET | `/veeam-servers/:id/repositories` | `view:veeam` | — | List the server's backup repositories with their capacity. Global scope on purpose: one repository holds every cluster's backups, so there is no cluster to attribute it to. |
| GET | `/veeam-servers/:id/repositories/:repository_id/metrics` | `view:veeam` | query: `range?` | Read one repository's capacity over time, from the samples the collector stores. |
| GET | `/veeam-servers/:id/sessions` | `view:veeam` (filtered) | query: `job_id?` | List the server's recent Proxmox backup runs. Filtered the same way the job listing is: view:veeam on a cluster the run's job reached, or instance-wide for an unattributable run; result_message is blank unless the caller may see every cluster the job reached. The newest 500, newest first. With job_id, only that job's runs — its newest, however busy the server is. |
| GET | `/veeam-servers/:id/sessions/:session_id/logs` | deferred | — | Read one run's log, live from Veeam rather than from a stored copy. AN EMPTY LOG IS NORMAL for a stopped run — Veeam keeps no records for a killed session. Requires view:veeam on every cluster the session's job reached, since a log names its guests, or the instance-wide view:veeam when one is unattributable. It costs a logon, so it shares the control limiter. |
| POST | `/veeam-servers/:id/sessions/:session_id/stop` | deferred | — | Stop one running Veeam session. Recorded as Nexara-initiated, as the job stop is. Requires execute:veeam on every cluster the session's job reached, or the instance-wide execute:veeam when Nexara cannot place all of them. |
| GET | `/veeam-servers/:id/sessions/:session_id/tasks` | deferred | — | Per-guest breakdown of one run: which guests it processed and which failed, linked to their Nexara guest where the name resolves unambiguously. An empty list is TWO different facts — a run still in flight has no task rows yet, and a finished run may have kept none — so read it against the run's own state. Requires view:veeam on a cluster the session's job reached; a caller who cannot see all of them gets only the rows of guests placed on a cluster they can see. |
| POST | `/veeam-servers/:id/test` | `manage:veeam` | — | Test the stored connection and report the server's version, licence edition and covered Proxmox clusters. Persists nothing. Gated on manage rather than view because it spends a real logon against the stored administrator account rather than reading Nexara's own state. |

<!-- END GENERATED ROUTES: Backup -->

#### Backup & Restore

A restore reads the snapshot through the cluster's Proxmox storage for the
requested PBS server, `datastore` (required) and `ns`: an enabled `pbs` storage
usable on the target node, naming that datastore and the snapshot's namespace (a
pbs storage reads its own namespace alone; none is the root). It is tied to
the server by certificate fingerprint when both carry one (different
fingerprints rule it out), otherwise by host and port, 8007 where the storage
sets none: the port the server's API URL names, or, for a URL naming none,
either 8007 or 443 (where Nexara dials an `https` URL).
With no tie at all, a single remaining candidate that no other Nexara PBS server
is tied to is used, and the restore's audit entry records `matched_by` as
`only_candidate` (`fingerprint` and `address` otherwise). The answer is `400`
when no storage can be used, or a `ct` restore names no `storage` (Proxmox would put its disks on `local`), `409` when more than one is tied to the server
(remove the duplicate) and `502` when Proxmox does not list its storages within
five seconds, in which case nothing has been changed. With `force`, the existing guest is stopped only once the
storage is found, and the stop is recorded as a task of its own. The caller needs
`manage:backup` on the cluster (`403` without it) and `view:backup` on the PBS
server, on the cluster it is attached to or instance-wide when it is standalone;
a server the caller may not view answers `404`, like one that does not exist.
`start_after_restore` also needs what starting the guest needs, `execute:vm`
(`execute:container` for a `ct`) on the cluster, and a `force` restore over a
guest that is not stopped needs it on that guest's own kind, since it stops the
guest first; without it the answer is `403` naming that permission, and nothing
is stopped or restored. Over a guest Nexara last saw stopped no `execute` is
needed and no stop is sent: Proxmox refuses the restore itself if the guest has
been started since. `force` also needs `delete:vm`
(`delete:container` for a `ct`) on the cluster, because the restore replaces the
guest at that VMID. It is checked from the request, right after `manage:backup`
and before the PBS server or the node is looked at, so the `403` naming it says
nothing about whether a guest holds the VMID. Without `force` no `delete` is
needed: Proxmox refuses a restore onto a VMID in use.

From pve-manager 9.2.33, Proxmox refuses inside the restore task to overwrite a
guest whose uid (in its `meta`) differs from the backup's, as when a VMID was
reused. `allow_identity_mismatch: true` with `force`, on this restore and on
`POST /clusters/:id/backup-archives/restore`, overwrites it anyway, and the
guest keeps its own uid. It is sent to Proxmox only when the node the restore
runs on is on 9.2.33 or later: an older node has no such check and refuses the
option. The audit entry records whether it was sent. Without it, a restore that
would stop a running guest first reads both uids, and when they differ it
answers `409` before anything is stopped; a read that fails leaves the check to
Proxmox.

Both restores take the options of Proxmox's Restore window, each sent only when
given: `bwlimit` in KiB/s (0 lifts every limit; Proxmox applies none to a
restore from Proxmox Backup Server, and from any other archive 0 or a value
above the lowest restore limit the cluster configures needs `manage:storage`), `live_restore` (a VM backup on Proxmox
Backup Server only: the VM starts at once while its disks are restored, and
`start` is not sent with it), `unprivileged` (a container only: `true` or
`false`; omitted keeps the backup's), and `name` (a DNS name; a container's
hostname), `memory` (MiB, 16 or more), `cores` and `sockets` (a VM only)
instead of the backup's. `live_restore` needs `execute:vm`, and the privilege
level and the overrides `manage:vm` (`manage:container` for a `ct`), checked from
the request before anything is looked up. A `live_restore` of any other archive,
`sockets` for a container, `unprivileged` for a VM and a `storage` (or
`target_storage`) that is not a storage id are refused with a `400` before any
guest is stopped; an empty one is the same as leaving it out. The audit
entry records each option sent.

A backup job carries exactly one guest selection, set on create and update:

| Field | Meaning |
|-------|---------|
| `all: 1` | Back up every guest on the cluster |
| `exclude: "101,102"` | Every guest except these VMIDs — implies `all: 1`, which the server sends for you |
| `pool: "<name>"` | Every guest in a resource pool |
| `vmid: "101,102"` | Exactly these VMIDs |

They are mutually exclusive and evaluated in the order `exclude`, `all`, `pool`,
`vmid` — an exclusion list wins (and travels with `all: 1`), then `all`, then a
pool, then an explicit VMID list. On update, the selection keys the request does *not* name
are unset on the job, so switching a job from an explicit VMID list to a pool
clears the list. A request naming no selection at all leaves the job's current
selection untouched.

The `schedule` field is a Proxmox **systemd calendar event** (`02:00`,
`mon,fri 22:30`, `*/6:00`, `*-*-01 04:00`), not a cron expression.

**Running a job now.** Proxmox has no endpoint that runs a scheduled job, so
`POST /clusters/:id/backup-jobs/:job_id/run` does what the Proxmox GUI's *Run
now* does: it sends the job's own settings to vzdump on the node the job names
or, when it names none, on every node Proxmox reports online. It answers `200`
with every list present, empty or not:

| Field | Meaning |
|-------|---------|
| `tasks` | `{ "node", "upid" }` for each backup task started |
| `skipped` | Nodes that found none of the job's guests and started no backup |
| `errors` | `{ "node", "message" }` for each node where no backup started: not online, never reached, or refused |
| `unconfirmed` | `{ "node", "message" }` for each node whose answer did not say whether a backup started — check the task list before running the job again |
| `stops_running_backups` | The job's `stop` flag: vzdump then stops any backup already running on every node in `tasks` or `skipped`, and possibly on one in `errors` or `unconfirmed` |

It answers `502` when no task was confirmed and a node failed or went
unconfirmed, and `409`, sending nothing, when the job's own node is not online.
The privileges the cluster's API token needs are listed under
[Backup Jobs](admin-guide.md#backup-jobs) in the Administration Guide.

#### Veeam Backup & Replication

A **second backup provider alongside PBS**, not a replacement. Requires VBR
**13.1+** with an Enterprise Plus licence, reachable on its REST API port (9419
by default — the API root, not the console URL).

Reads need `view:veeam`, writes `manage:veeam`, removing a server
`delete:veeam`, and job control `execute:veeam` — a separate grant, held by the
built-in Admin and Operator roles and mirrored onto any custom role that already
held `manage:backup`.

Authentication differs enough from PBS that the two are modelled separately: VBR
uses an OAuth2 password grant against a single admin account (often
`DOMAIN\user`, where the backslash is significant), negotiates an
`x-api-version` per server, and identifies work with plain UUIDs rather than
UPIDs. One Veeam server can also protect *several* Proxmox clusters, where a PBS
server maps to at most one.

Because every call spends a real domain logon, two dedicated rate limits apply:
**10/min per IP** shared by create, update and test, and a separate **30/min per
IP** for job control, session logs and session tasks.

**Each Veeam cluster is mapped to a Nexara cluster.** Veeam's `platformId` names
its Proxmox plug-in, so every Proxmox cluster one server protects carries the
same one; Nexara reads Veeam's inventory instead, where each Proxmox cluster has
an id of its own, and places each guest's backups in one by the licence or by the
guest's SMBIOS UUID. A newly found cluster is mapped automatically when its
corosync name and every node Veeam lists match a Nexara cluster. Rows of an
unmapped Veeam cluster cannot be attributed to a cluster, so they require
*global* `view:veeam` rather than a cluster-scoped grant. A job belongs to every
cluster its backups reached: it is listed to a caller who can see any of them,
its runs' messages and logs need all of them, and controlling it needs
`execute:veeam` on all of them.

**Correlation is on the SMBIOS UUID, not the name.** Veeam's backup-object
`objectId` carries the guest's `smbios1` UUID (from Veeam 13.2 inside a longer id
that also names the cluster and the VMID), which makes the match deterministic
and is what makes the orphan listing possible at all — a name match would
silently report a rebuilt guest as protected by a backup of the machine it
replaced. Manual pins (`PUT …/backup-objects/:object_id/guest`) are exempt from
re-correlation and survive collector churn and renames, but are invalidated if
the pinned VMID comes to belong to a different machine.

**Changing a server's base URL requires re-entering the password.** A stored
credential is only ever sent to the address it was saved for; the refusal is
audited as `veeam_server_credential_redirect_refused`. So does an edit that keeps
the stored password while pinning a different certificate on a verified or
pinned server, or turning verification off: a 400, audited as
`veeam_server_credential_downgrade_refused`. Pinning a server that was not
verified at all needs no password.

Four inventory-backed alert metrics come with it: `veeam_rpo_hours` (cluster and
VM scope; cluster reports the worst guest), `veeam_malware_status` (Clean 0,
Informative 1, Suspicious 2, Infected 3), `veeam_repo_used_percent` (**global**
scope only — one repository holds every cluster's backups) and
`veeam_job_failed` (cluster scope only, excluding runs Nexara itself stopped).

Two more read the Proxmox task history Nexara already collects: `pve_backup_failed`
and `pve_task_failed` (both cluster scope only) count tasks that failed inside the
rule's `duration_seconds` window — for these that field is the window being
counted, not a persistence requirement, so they fire on the first evaluation
that sees a failure rather than waiting the window out. They also accept a
`duration_seconds` up to 2592000 (30 days) where every other metric is capped at
86400. A task Proxmox finished with `WARNINGS: N` counts as a success, matching
the Tasks page; one whose status Proxmox can no longer report (`vanished`) is
not counted at all, since that is lost track of rather than failed.

`pbs_task_failed` counts the same way for the Proxmox Backup Server tasks Nexara
started, in scope `global` (every PBS server) or `cluster` (the servers attached to
it); a task whose outcome is `unknown`, `outcome unknown, check the server` or
`vanished` is not counted.

### PBS Server

A Proxmox Backup Server's own host (resource `pbs`), as opposed to the backups on it: what Nexara's token may do on the server, and the areas of the server page. Each route takes its permission on the server's cluster, or instance-wide when the server is standalone.

<!-- BEGIN GENERATED ROUTES: PBS Server -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/pbs-servers/:pbs_id/access-log` | deferred | query: `after?` `auth_id?` `auth_id_exact?` `client?` `cursor?` `limit?` `max_status?` `method?` `min_status?` `path?` `path_group?` `search?` `since?` `until?` `user_agent?` | Read a page of a PBS server's API access log, newest request first, as its Access Log tab does (PBS 4.2.15, provisional; an older server answers 501). Page back with cursor, the next-cursor of the previous page; follow the log with after, the head-cursor of an earlier page, which cannot be combined with cursor. The answer is PBS's: entries (time, utc-offset, auth-id, client, method, uri, status, size, user-agent), gaps, invalid-lines, next-cursor, head-cursor and whether the page is complete. PBS redacts query values for every caller but root@pam. PBS needs Sys.Audit on /system/log. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/access-log/stats` | deferred | query: `auth_id?` `auth_id_exact?` `bucket?` `client?` `max_status?` `method?` `min_status?` `path?` `path_group?` `search?` `since?` `top?` `until?` `user_agent?` | Statistics of a PBS server's API access log over the same filters: the totals, a histogram, and the clients, users, path groups, user agents and statuses with the most requests (PBS 4.2.15, provisional; an older server answers 501). bucket is the histogram's bucket length in seconds, top how many values each table lists (PBS's default is 10). PBS needs Sys.Audit on /system/log. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/access/acl` | deferred | query: `exact?` `path?` | List a PBS server's ACL entries, as PBS gives them: path, user or token, role and whether it propagates; path limits them to one path, and with exact to that path's own. Without Sys.Audit on /access/acl PBS answers an empty list, not an error. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/acl` | deferred | query: `force?`<br>body: `auth-id` `path` `role` `delete?` `digest?` `propagate?` | Grant a role to a PBS user or token on a path, or with delete remove that entry, as PBS's Add and Remove do (a group is not supported by PBS). Any grant or removal naming Nexara's own token or its user needs ?force=true: a role on a deeper path or a grant that does not propagate can narrow what Nexara can do. digest, the ACL read's, makes PBS refuse the change (409) when its ACL has changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone, and delete:pbs to remove an entry. Also requires manage:access on the same scope. Audited as pbs_acl_granted or pbs_acl_removed. |
| GET | `/pbs-servers/:pbs_id/access/domains` | deferred | — | List the realms of a PBS server, the choices of a user's realm: each with its type (pam, pbs, openid, ldap, ad) and comment, and whether it is the default. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/access/domains/ad` | deferred | — | List a PBS server's Active Directory realms, bind passwords never returned. PBS asks Realm.Allocate on /access/domains for the list. Needs PBS 3.2.1 or later. Each carries save_token, the token of the realm file to send back with a change, which PBS answers 409 for when the file has changed since. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/access/domains/ad` | deferred | body: `realm` `server1` `base-dn?` `bind-dn?` `capath?` `comment?` `default?` `filter?` `mode?` `password?` `port?` `server2?` `sync-attributes?` `sync-defaults-options?` `user-classes?` `verify?` | Add an Active Directory realm to a PBS server. PBS binds to the directory before it saves, so a server that does not answer is refused after some seconds, in PBS's words. The bind password is never returned, logged or audited. Sync defaults that remove vanished users also need delete:pbs. Needs PBS 3.2.1 or later. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_created. |
| GET | `/pbs-servers/:pbs_id/access/domains/ad/:realm` | deferred | — | Read one Active Directory realm of a PBS server, with the save_token of the realm file. PBS never answers the bind password. Needs PBS 3.2.1 or later. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/domains/ad/:realm` | deferred | body: `acknowledge_insecure_tls?` `base-dn?` `bind-dn?` `capath?` `comment?` `default?` `delete?` `filter?` `mode?` `password?` `port?` `save_token?` `server1?` `server2?` `sync-attributes?` `sync-defaults-options?` `user-classes?` `verify?` | Change an Active Directory realm: only what the body names is sent, delete clears properties (password removes the stored bind password), and save_token, the read's, makes PBS refuse the change (409) when its realm file has changed since. PBS binds to the directory before it saves, with the stored bind password, so a change of the server, port, mode, certificate check, CA or bind account is refused unless password is sent again (or deleted). Sync defaults that remove vanished users also need delete:pbs. Needs PBS 3.2.1 or later. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_updated. |
| DELETE | `/pbs-servers/:pbs_id/access/domains/ad/:realm` | deferred | query: `save_token?` | Remove an Active Directory realm. With save_token PBS refuses (409) when its realm file has changed since the read. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_deleted. |
| POST | `/pbs-servers/:pbs_id/access/domains/ad/:realm/sync` | deferred | body: `dry-run?` `enable-new?` `remove-vanished?` | Synchronize a realm's users from its directory, as a task whose UPID is answered; with dry-run nothing is created or removed, and the task log says what would be. A sync with remove-vanished that is not a dry run deletes users, their entries or properties, so it also needs delete:pbs. PBS asks Permissions.Modify on /access/users. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_synced. |
| GET | `/pbs-servers/:pbs_id/access/domains/ldap` | deferred | — | List a PBS server's LDAP realms, bind passwords never returned. PBS asks Realm.Allocate on /access/domains for the list. Each carries save_token, the token of the realm file to send back with a change, which PBS answers 409 for when the file has changed since. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/access/domains/ldap` | deferred | body: `base-dn` `realm` `server1` `user-attr` `bind-dn?` `capath?` `comment?` `default?` `filter?` `mode?` `password?` `port?` `server2?` `sync-attributes?` `sync-defaults-options?` `user-classes?` `verify?` | Add an LDAP realm to a PBS server. PBS binds to the directory before it saves, so a server that does not answer is refused after some seconds, in PBS's words. The bind password is never returned, logged or audited. Sync defaults that remove vanished users also need delete:pbs. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_created. |
| GET | `/pbs-servers/:pbs_id/access/domains/ldap/:realm` | deferred | — | Read one LDAP realm of a PBS server, with the save_token of the realm file. PBS never answers the bind password. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/domains/ldap/:realm` | deferred | body: `acknowledge_insecure_tls?` `base-dn?` `bind-dn?` `capath?` `comment?` `default?` `delete?` `filter?` `mode?` `password?` `port?` `save_token?` `server1?` `server2?` `sync-attributes?` `sync-defaults-options?` `user-attr?` `user-classes?` `verify?` | Change an LDAP realm: only what the body names is sent, delete clears properties (password removes the stored bind password), and save_token, the read's, makes PBS refuse the change (409) when its realm file has changed since. PBS binds to the directory before it saves, with the stored bind password, so a change of the server, port, mode, certificate check, CA or bind account is refused unless password is sent again (or deleted). Sync defaults that remove vanished users also need delete:pbs. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_updated. |
| DELETE | `/pbs-servers/:pbs_id/access/domains/ldap/:realm` | deferred | query: `save_token?` | Remove an LDAP realm. With save_token PBS refuses (409) when its realm file has changed since the read. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_deleted. |
| POST | `/pbs-servers/:pbs_id/access/domains/ldap/:realm/sync` | deferred | body: `dry-run?` `enable-new?` `remove-vanished?` | Synchronize a realm's users from its directory, as a task whose UPID is answered; with dry-run nothing is created or removed, and the task log says what would be. A sync with remove-vanished that is not a dry run deletes users, their entries or properties, so it also needs delete:pbs. PBS asks Permissions.Modify on /access/users. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_synced. |
| GET | `/pbs-servers/:pbs_id/access/domains/openid` | deferred | — | List a PBS server's OpenID Connect realms, client keys never returned (client-key-set says one is set). PBS asks Realm.Allocate on /access/domains for the list. Each carries save_token, the token of the realm file to send back with a change, which PBS answers 409 for when the file has changed since. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/access/domains/openid` | deferred | body: `client-id` `issuer-url` `realm` `acr-values?` `audiences?` `autocreate?` `client-key?` `comment?` `default?` `prompt?` `scopes?` `username-claim?` | Add an OpenID Connect realm to a PBS server. The client key is never returned, logged or audited. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_created. |
| GET | `/pbs-servers/:pbs_id/access/domains/openid/:realm` | deferred | — | Read one OpenID Connect realm of a PBS server, its client key never returned, with the save_token of the realm file. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/domains/openid/:realm` | deferred | body: `acr-values?` `audiences?` `autocreate?` `client-id?` `client-key?` `comment?` `default?` `delete?` `issuer-url?` `prompt?` `save_token?` `scopes?` | Change an OpenID Connect realm: only what the body names is sent, delete clears properties, and save_token, the read's, makes PBS refuse the change (409) when its realm file has changed since. A client key is written when named and kept otherwise; a new issuer-url needs client-key sent again (or deleted) when one is stored, since PBS would send it to the new issuer. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_updated. |
| DELETE | `/pbs-servers/:pbs_id/access/domains/openid/:realm` | deferred | query: `save_token?` | Remove an OpenID Connect realm; a realm of another type is a 404. With save_token PBS refuses (409) when its realm file has changed since the read. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_deleted. |
| GET | `/pbs-servers/:pbs_id/access/domains/pam` | deferred | — | Read a PBS server's Linux PAM standard authentication realm (PBS 3.3.7 and later): its comment and whether it is the default, and the save_token of the realm file. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/domains/pam` | deferred | body: `comment?` `default?` `delete?` `save_token?` | Change a PBS server's Linux PAM standard authentication realm (PBS 3.3.7 and later): only what the body names is sent, delete clears the comment or the default, and save_token, the read's, makes PBS refuse the change (409) when its realm file has changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_updated. |
| GET | `/pbs-servers/:pbs_id/access/domains/pbs` | deferred | — | Read a PBS server's Proxmox Backup authentication server realm (PBS 3.3.7 and later): its comment and whether it is the default, and the save_token of the realm file. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/domains/pbs` | deferred | body: `comment?` `default?` `delete?` `save_token?` | Change a PBS server's Proxmox Backup authentication server realm (PBS 3.3.7 and later): only what the body names is sent, delete clears the comment or the default, and save_token, the read's, makes PBS refuse the change (409) when its realm file has changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_realm_updated. |
| GET | `/pbs-servers/:pbs_id/access/permissions` | deferred | query: `auth_id?` `path?` | Show a user's or token's permissions on a PBS server, as PBS's Show Permissions does: PBS's map of ACL path to each privilege held there and whether it propagates, for auth_id (PBS asks Sys.Audit on /access for anyone but the token itself) and, with path, for that path alone. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/access/roles` | deferred | — | List PBS's roles with the privileges each holds, the choices of an ACL entry's role. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/access/tfa` | deferred | — | List the second factors of a PBS server's users, described and never with their secrets: type, description, creation time and whether enabled, and whether the user is locked out. Without Sys.Audit on /access/users PBS lists only its own user's. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/tfa/:userid/:entry_id` | deferred | body: `description?` `enable?` | Change a second factor's description or enabled flag. PBS asks for the password of the caller's user unless it is root@pam, and Nexara holds none: any other token is answered 403 with that reason. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_tfa_updated. |
| DELETE | `/pbs-servers/:pbs_id/access/tfa/:userid/:entry_id` | deferred | — | Remove a second factor. PBS asks for the password of the caller's user unless it is root@pam, and Nexara holds none: any other token is answered 403 with that reason. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_tfa_deleted. |
| GET | `/pbs-servers/:pbs_id/access/users` | deferred | query: `include_tokens?` | List a PBS server's users, as PBS gives them, with include_tokens each user's API tokens (never their secrets). Without Sys.Audit on /access/users PBS lists only the token's own user. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/access/users` | deferred | body: `userid` `comment?` `email?` `enable?` `expire?` `firstname?` `lastname?` `password?` | Add a PBS user, under PBS's own names, as PBS's Add User does. PBS saves the user and then sets the password, so a refused password leaves the user created, which the answer says. The password is never returned, logged or audited. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_user_created. |
| GET | `/pbs-servers/:pbs_id/access/users/:userid` | deferred | — | Read one PBS user, with the digest of PBS's user file, which a change sends back. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/access/users/:userid` | deferred | query: `force?`<br>body: `comment?` `delete?` `digest?` `email?` `enable?` `expire?` `firstname?` `lastname?` | Change a PBS user: only what the body names is sent, delete clears the properties it names, and digest, the user read's, makes PBS refuse the change (409) when its user file has changed since. Disabling the user whose token Nexara uses, or setting its expiry, needs ?force=true. A password is not changed here: PBS refuses it for a token. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_user_updated. |
| DELETE | `/pbs-servers/:pbs_id/access/users/:userid` | deferred | query: `digest?` `force?` | Remove a PBS user, with its API tokens and ACL entries. Removing the user whose token Nexara uses needs ?force=true. With digest PBS refuses (409) when its user file has changed since that read. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_user_deleted. |
| GET | `/pbs-servers/:pbs_id/access/users/:userid/token` | deferred | — | List a PBS user's API tokens, each with its name and id, never its secret. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/access/users/:userid/token/:token_name` | deferred | — | Read one PBS API token's metadata, with the digest of PBS's user file, which a change sends back. The secret is never returned. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/access/users/:userid/token/:token_name` | deferred | body: `comment?` `digest?` `enable?` `expire?` | Generate a PBS API token, as PBS's Add API Token does. The answer is {status, tokenid, secret}: the secret is shown this once (Cache-Control: no-store), never stored by Nexara, logged or audited. A user PBS does not have answers 404, as PBS itself would make the token. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_token_created, naming the token id only. |
| PUT | `/pbs-servers/:pbs_id/access/users/:userid/token/:token_name` | deferred | query: `force?`<br>body: `comment?` `delete?` `digest?` `enable?` `expire?` `regenerate?` | Change a PBS API token: only what the body names is sent, delete clears its comment, and digest makes PBS refuse the change (409) when its user file has changed since the read. regenerate (PBS 3.3.7) makes a new secret, answered once as {status: regenerated, tokenid, secret} (Cache-Control: no-store); from PBS 4.2.12 it also needs Permissions.Modify on /access/acl. Regenerating, disabling or setting the expiry of the token Nexara uses needs ?force=true: Rotate regenerates it and stores the new secret. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_token_updated or pbs_token_regenerated. |
| DELETE | `/pbs-servers/:pbs_id/access/users/:userid/token/:token_name` | deferred | query: `digest?` `force?` | Remove a PBS API token and its ACL entries. Removing the token Nexara uses needs ?force=true. With digest PBS refuses (409) when its user file has changed since that read. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_token_deleted. |
| PUT | `/pbs-servers/:pbs_id/access/users/:userid/unlock-tfa` | deferred | — | Clear a PBS user's second-factor lock-out, as PBS's Unlock TFA does, and answer whether the user was locked (false for a user with no second factor; 404 for a user PBS does not have). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_user_tfa_unlocked. |
| GET | `/pbs-servers/:pbs_id/acme/accounts` | deferred | — | List the ACME accounts of a PBS server: their names, as PBS lists them. PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/acme/accounts` | deferred | body: `contact` `directory?` `eab_hmac_key?` `eab_kid?` `name?` `tos_url?` | Register an ACME account with its directory, as a task whose UPID is answered. eab_kid and eab_hmac_key (External Account Binding, PBS 3.1.3) go together; the key is write-only: never returned, logged or audited. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| GET | `/pbs-servers/:pbs_id/acme/accounts/:name` | deferred | — | Read one ACME account as PBS reads it from its ACME directory: the directory's own account object (contact, status), the directory and the account's URL there, and the terms agreed to. PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/acme/accounts/:name` | deferred | body: `contact?` | Change an ACME account's contact addresses, as a task whose UPID is answered. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/acme/accounts/:name` | deferred | query: `force?` | Deactivate an ACME account with its directory and remove it, as a task whose UPID is answered; with force PBS removes it even when the directory refuses to deactivate it. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| GET | `/pbs-servers/:pbs_id/acme/challenge-schema` | deferred | — | List the DNS challenge plugin schemas PBS holds: the id a plugin names as its api, a name, and the fields its data takes. PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/acme/directories` | deferred | — | List the ACME directories PBS knows by name, with their URLs. PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/acme/plugins` | deferred | — | List the ACME challenge plugins. A plugin's credentials are never read: each carries data_keys, the names of the credentials it holds, and a save_token to send back with a change. PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/acme/plugins` | deferred | body: `api` `data` `plugin_id` `type` `disable?` `validation-delay?` | Add an ACME DNS challenge plugin. Its data is write-only and never audited. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| GET | `/pbs-servers/:pbs_id/acme/plugins/:plugin_id` | deferred | — | Read one ACME challenge plugin, its credentials left out as in the list. PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/acme/plugins/:plugin_id` | deferred | body: `api?` `data?` `delete?` `disable?` `save_token?` `validation-delay?` | Change an ACME plugin: what is named is set, delete clears settings, and data replaces all of the plugin's data. save_token, from the plugin read, makes the change refuse a plugin file that changed since (409). Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/acme/plugins/:plugin_id` | deferred | — | Delete an ACME plugin. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| GET | `/pbs-servers/:pbs_id/acme/tos` | deferred | query: `directory?` | Read the terms of service URL of an ACME directory: PBS's default one, or the one named by directory. PBS fetches that directory, so naming one also takes manage:pbs and manage:certificate. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/apt/history` | deferred | query: `limit?` `package?` `since?` `until?` | List the apt transactions on a PBS server, newest first, as its Update History tab does (PBS 4.2.15, provisional; an older server answers 501): command-line, comment, start-time, start-index, end-time, error, running, requested-by and the packages each changed. PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/apt/installed-changelog` | deferred | query: `name` `since_version?` `to_version?` | The changelog entries of an installed package on a PBS server, newest first, optionally only those later than since_version and up to to_version (PBS 4.2.15, provisional; an older server answers 501). PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/apt/repositories` | deferred | — | List a PBS server's APT repository files with each repository, the standard repositories PBS offers it and whether each is configured, warnings about the configuration, and the digest to send back with a change. PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/apt/repositories` | deferred | body: `index` `path` `digest?` `enabled?` | Enable or disable one repository entry, identified by the file it lives in and its index within that file, as the listing reports them. A stale digest is a 409. PBS needs Sys.Modify on /. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/apt/repositories` | deferred | body: `handle` `digest?` | Add one of the standard repositories PBS offers, named by its handle (for example no-subscription). A stale digest is a 409. PBS needs Sys.Modify on /. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/apt/termlog` | deferred | query: `start_time` `start_index?` | The terminal output of one apt transaction on a PBS server, answered as {"text"} with bold, dim and the basic colours kept as SGR escape sequences (PBS 4.2.15, provisional; an older server answers 501). Name the transaction by start_time and start_index from the history. PBS needs Sys.Audit on /system/log, not on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/apt/transaction-changelogs` | deferred | query: `start_time` `start_index?` | The changelog entries of one apt transaction on a PBS server, grouped by source package (PBS 4.2.15, provisional; an older server answers 501). Name the transaction by start_time and start_index from the history. PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/console-token` | deferred, interactive session only | — | Mint a 60-second token locked to the shell of one PBS server (/ws/console, type pbs_shell), and audit the mint. The shell is PBS's login prompt on the host. Requires console:pbs on the server's cluster, or the instance-wide console:pbs when it is standalone, deliberately not view:pbs, which every built-in Viewer holds. Only an interactive session may mint one, and the shell stays open only while that session does. PBS grants an API token a shell from 4.0.20. |
| GET | `/pbs-servers/:pbs_id/encryption-keys` | deferred | query: `include_archived?` | List a PBS server's sync encryption keys the token may audit: id, kdf, created, modified, fingerprint, hint and archived-at, never the key, each with the digest a change is sent with. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. Needs PBS 4.1.9 (501 before). PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/encryption-keys and below. |
| POST | `/pbs-servers/:pbs_id/encryption-keys` | deferred | body: `key_id` `key?` | Add a sync encryption key: made by PBS, or the key file sent as key. The answer is {id, key} and is the only time the key is returned: it is never audited, logged or readable again. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Needs PBS 4.1.9 (501 before). PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/encryption-keys and below. |
| PUT | `/pbs-servers/:pbs_id/encryption-keys/:key_id` | deferred | body: `archived` `digest?` | Archive a key (it no longer encrypts new content) or restore it. The key is read first and PBS is sent the toggle only when its state differs, so a repeat changes nothing. PBS refuses archiving a sync job's active key (409, in PBS's words). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Needs PBS 4.1.9 (501 before). PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/encryption-keys and below. |
| DELETE | `/pbs-servers/:pbs_id/encryption-keys/:key_id` | deferred | query: `digest?` | Remove a key. What was encrypted with it can no longer be read, so it needs delete:backup as well as delete:pbs on the server's cluster (or instance-wide when it is standalone). PBS refuses a key a sync job uses (409, in PBS's words). Needs PBS 4.1.9 (501 before). PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/encryption-keys and below. |
| GET | `/pbs-servers/:pbs_id/journal` | deferred | query: `endcursor?` `identifiers?` `kernel?` `lastentries?` `priority?` `service?` `since?` `startcursor?` `structured?` `unit?` `units?` `until?` | Read a PBS server's systemd journal by line count or cursor, as its Syslog tab does. since and until go out as unix timestamps, and relative offsets are accepted. The filters, structured, identifiers and units need PBS 4.2.3 and are refused with a 400 on a server known to be older. With structured the answer is an object: first_cursor, last_cursor, host, identifiers, units and entries; without it, the journal's text lines. PBS needs Sys.Audit on /system/log. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone: the journal can hold a secret, such as the error text of a failed notification test. |
| GET | `/pbs-servers/:pbs_id/metric-servers` | deferred | — | List the metric servers of a PBS server, both kinds: name, type (influxdb-http or influxdb-udp), enable, server (the URL or the host and port) and comment. PBS's digest of the file that holds the tokens is not passed on. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /. |
| POST | `/pbs-servers/:pbs_id/metric-servers/influxdb-http` | deferred | body: `name` `url` `bucket?` `comment?` `enable?` `max-body-size?` `organization?` `token?` `verify-tls?` | Add a InfluxDB HTTP metric server. enable is always sent (true when the body omits it), so what PBS tests is what the caller chose; PBS tests an enabled server's connection first and refuses it when it cannot connect. A write PBS does not answer in time is 504: it may have saved the server. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_metric_server_created, naming the fields and never the token. |
| GET | `/pbs-servers/:pbs_id/metric-servers/influxdb-http/:name` | deferred | — | Read one InfluxDB HTTP metric server and the save_token of metricserver.cfg, answered as {"server", "save_token"}. PBS never returns a token and neither does Nexara. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /. |
| PUT | `/pbs-servers/:pbs_id/metric-servers/influxdb-http/:name` | deferred | body: `bucket?` `comment?` `delete?` `enable?` `max-body-size?` `organization?` `save_token?` `token?` `url?` `verify-tls?` | Change a InfluxDB HTTP metric server: only what the body names is sent, delete clears settings, and save_token, the one the read answered, makes the change fail with 409 when metricserver.cfg has changed since. An InfluxDB HTTP change that moves the url or turns verify-tls off without a new token (or delete=token) is refused with 400: the stored token goes only to the address it was saved for. PBS tests an enabled server's connection first. A write PBS does not answer in time is 504. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_metric_server_updated, naming the fields and never the token. |
| DELETE | `/pbs-servers/:pbs_id/metric-servers/influxdb-http/:name` | deferred | query: `save_token?` | Remove a InfluxDB HTTP metric server. save_token, the one the read answered, makes the removal fail with 409 when metricserver.cfg has changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_metric_server_deleted. |
| POST | `/pbs-servers/:pbs_id/metric-servers/influxdb-udp` | deferred | body: `host` `name` `comment?` `enable?` `mtu?` | Add a InfluxDB UDP metric server. enable is always sent (true when the body omits it), so what PBS tests is what the caller chose; PBS tests an enabled server's connection first and refuses it when it cannot connect. A write PBS does not answer in time is 504: it may have saved the server. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_metric_server_created, naming the fields and never the token. |
| GET | `/pbs-servers/:pbs_id/metric-servers/influxdb-udp/:name` | deferred | — | Read one InfluxDB UDP metric server and the save_token of metricserver.cfg, answered as {"server", "save_token"}. PBS never returns a token and neither does Nexara. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /. |
| PUT | `/pbs-servers/:pbs_id/metric-servers/influxdb-udp/:name` | deferred | body: `comment?` `delete?` `enable?` `host?` `mtu?` `save_token?` | Change a InfluxDB UDP metric server: only what the body names is sent, delete clears settings, and save_token, the one the read answered, makes the change fail with 409 when metricserver.cfg has changed since. An InfluxDB HTTP change that moves the url or turns verify-tls off without a new token (or delete=token) is refused with 400: the stored token goes only to the address it was saved for. PBS tests an enabled server's connection first. A write PBS does not answer in time is 504. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_metric_server_updated, naming the fields and never the token. |
| DELETE | `/pbs-servers/:pbs_id/metric-servers/influxdb-udp/:name` | deferred | query: `save_token?` | Remove a InfluxDB UDP metric server. save_token, the one the read answered, makes the removal fail with 409 when metricserver.cfg has changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_metric_server_deleted. |
| GET | `/pbs-servers/:pbs_id/node/acme-config` | deferred | — | Read the server's ACME settings out of its node configuration: acme (the account, account=\<name\>) and acmedomain0 to acmedomain4 (domain=\<name\>\[,plugin=\<id\>\]\[,alias=\<name\>\]), and the save_token of the file. The rest of the node configuration is not returned. PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/node/acme-config` | deferred | body: `acme?` `acmedomain0?` `acmedomain1?` `acmedomain2?` `acmedomain3?` `acmedomain4?` `delete?` `save_token?` | Set the server's ACME account (acme: account=\<name\>) and its domains (acmedomain0 to acmedomain4: domain=\<name\>\[,plugin=\<id\>\]\[,alias=\<name\>\]). Only these settings of the node configuration can be written here. save_token, from the settings read, makes the change refuse a node configuration that changed since (409). PBS asks Sys.Modify on /system. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| GET | `/pbs-servers/:pbs_id/node/certificates` | deferred | — | Read the certificate a PBS server serves, in PBS's own shape: file name, fingerprint, subject, issuer, validity (Unix seconds), names, public key type and size, and the public chain as PEM, never a key. PBS asks Sys.Modify on /system/certificates even for this read; a refusal names it. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/node/certificates/acme` | deferred | body: `force?` | Order a certificate through the server's ACME account and domains, as a task whose UPID is answered. The task replaces the certificate and reloads PBS's proxy, which changes the fingerprint Nexara pins. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/node/certificates/acme` | deferred | body: `force?` | Renew the server's ACME certificate when it is within its renewal window, or whatever its age with force, as a task whose UPID is answered (PBS's own interface only orders). Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| POST | `/pbs-servers/:pbs_id/node/certificates/custom` | deferred | body: `certificates` `confirm_key_mismatch?` `force?` `key?` | Replace the certificate a PBS server serves with a custom chain (PEM) and, when given, its private key; without a key PBS keeps the one it has. A key that does not belong to the chain is refused with 409 unless confirm_key_mismatch is set. The answer carries the certificates PBS answered after its proxy reloaded and attested_fingerprint, the one PBS names for what it serves now, for the Trust step; Nexara's pin does not move by itself, so its calls are refused until the new certificate is trusted. The key is never returned, stored, logged or audited. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/node/certificates/custom` | deferred | — | Delete the custom certificate: PBS generates a self-signed one in its place and reloads its proxy, which changes the fingerprint Nexara pins. Requires manage:pbs and manage:certificate on the server's cluster, or both instance-wide when it is standalone. |
| GET | `/pbs-servers/:pbs_id/node/disks` | deferred | query: `include_partitions?` `skip_smart?` `usage_type?` | List a PBS server's local disks, as PBS's Disks tab does: name, usage, type, S.M.A.R.T. verdict, wearout, model, serial, size, GPT and, with include_partitions, each disk's partitions. skip_smart leaves the S.M.A.R.T. read out, which is quicker, and usage_type keeps the disks used that way. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/node/disks/directory` | deferred | — | List a PBS server's datastore directories: each systemd mount unit under /mnt/datastore, and each removable datastore's device, with its path, device, filesystem and options. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/node/disks/directory` | deferred | body: `disk` `name` `add_datastore?` `filesystem?` `removable_datastore?` | Format an unused disk and mount it at /mnt/datastore/\<name\>, as PBS's Create: Directory does; add_datastore also configures a datastore on it, and removable_datastore (PBS 3.2.12) makes that datastore removable. Answers {upid}, the task PBS started, which Nexara records. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/disks. |
| DELETE | `/pbs-servers/:pbs_id/node/disks/directory/:name` | deferred | — | Remove a directory's mount unit and unmount it, as PBS's Remove does (PBS 3.0.5). PBS refuses while a datastore uses the path, and says so; the data on the disk stays. Answers at once with {status: removed}: PBS starts no task. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/disks. |
| POST | `/pbs-servers/:pbs_id/node/disks/initgpt` | deferred | body: `disk` `uuid?` | Write a GPT onto an unused disk, as PBS's Initialize Disk with GPT does; PBS refuses a disk that is in use. Answers {upid}, the task PBS started, which Nexara records. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/disks. |
| GET | `/pbs-servers/:pbs_id/node/disks/smart` | deferred | query: `disk` `healthonly?` | Read one disk's S.M.A.R.T. health and attributes from PBS; with healthonly only the verdict. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/node/disks/wipedisk` | deferred | body: `disk` | Wipe a disk or one of its partitions, as PBS's Wipe Disk does (PBS 3.1.0): everything on it is lost. Answers {upid}, the task PBS started, which Nexara recorded. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone, and delete:backup too unless a fresh read of PBS's disk list says the disk is unused with no partitions; a list that cannot be read counts as in use. PBS asks Nexara's token for Sys.Modify on /system/disks. |
| GET | `/pbs-servers/:pbs_id/node/disks/zfs` | deferred | — | List a PBS server's ZFS pools: name, health, size, allocated, free, fragmentation and deduplication. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/node/disks/zfs` | deferred | body: `devices` `name` `raidlevel` `add_datastore?` `ashift?` `compression?` `recordsize?` | Create a ZFS pool on unused disks, mounted at /mnt/datastore/\<name\>, as PBS's Create: ZFS does; add_datastore also configures a datastore on it. ashift, compression and recordsize (PBS 4.2.11) are sent only when named; a PBS that does not know one refuses the request. Answers {upid}, the task PBS started, which Nexara records. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/disks. |
| GET | `/pbs-servers/:pbs_id/node/disks/zfs/:name` | deferred | — | Read one ZFS pool's status as PBS's Detail window does: health, scan, status, action and errors, and the device tree with each device's state and read, write and checksum errors. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/node/dns` | deferred | — | Read the server's DNS settings (search domain and up to three resolvers) live, answered as {"config", "digest"}: the digest of /etc/resolv.conf, which a change sends back. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /system/network/dns. |
| PUT | `/pbs-servers/:pbs_id/node/dns` | deferred | body: `delete?` `digest?` `dns1?` `dns2?` `dns3?` `search?` | Change the server's DNS settings, as PBS's Edit does: only what the body names is sent, a resolver sent empty is cleared, delete clears the resolvers it names, and digest, the one the read answered, makes PBS refuse the change (409) when /etc/resolv.conf has changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/network/dns. Audited as pbs_dns_updated, naming the settings it touched. |
| GET | `/pbs-servers/:pbs_id/node/network` | deferred | — | List the server's network interfaces as staged, the diff of what is staged against what runs (empty when nothing is), and the digest of /etc/network/interfaces, answered as {"interfaces", "changes", "digest"}. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /system/network/interfaces. |
| POST | `/pbs-servers/:pbs_id/node/network` | deferred | body: `iface` `autostart?` `bond-primary?` `bond_mode?` `bond_xmit_hash_policy?` `bridge_ports?` `bridge_vlan_aware?` `cidr?` `cidr6?` `comments?` `comments6?` `gateway?` `gateway6?` `method?` `method6?` `mtu?` `slaves?` `type?` `vlan-id?` `vlan-raw-device?` | Stage a new bridge, bond or VLAN, as PBS's Create does, under PBS's own names; a list is sent comma-separated. Nothing changes on the server until the configuration is applied. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/network/interfaces. Audited as pbs_interface_created. |
| PUT | `/pbs-servers/:pbs_id/node/network` | deferred | — | Apply the staged network configuration, a reload that needs ifupdown2 and answers the task that does it as {"status", "upid"}. It can change or cut the address Nexara reaches the server on: the task is then left running until the server answers again. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Recorded as a task (pbs_network_applied). |
| DELETE | `/pbs-servers/:pbs_id/node/network` | deferred | — | Revert the staged network configuration, dropping what was staged and not applied. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Audited as pbs_network_reverted. |
| GET | `/pbs-servers/:pbs_id/node/network/:iface` | deferred | — | Read one network interface as staged, with the file's digest. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/node/network/:iface` | deferred | body: `autostart?` `bond-primary?` `bond_mode?` `bond_xmit_hash_policy?` `bridge_ports?` `bridge_vlan_aware?` `cidr?` `cidr6?` `comments?` `comments6?` `delete?` `digest?` `gateway?` `gateway6?` `method?` `method6?` `mtu?` `slaves?` `type?` `vlan-id?` `vlan-raw-device?` | Stage a change to an interface: only what the body names is sent, delete clears the options it names, and digest, the one the read answered, makes PBS refuse the change (409) when the file has changed since. Nothing changes on the server until the configuration is applied. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Audited as pbs_interface_updated. |
| DELETE | `/pbs-servers/:pbs_id/node/network/:iface` | deferred | query: `digest?` | Stage the removal of an interface; digest, the one the read answered, makes PBS refuse (409) when the file has changed since. Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. Audited as pbs_interface_deleted. |
| GET | `/pbs-servers/:pbs_id/node/notes` | deferred | — | Read the server's notes (node.cfg's description) and the save token a change sends back, answered as {"description", "save_token"}. Notes may hold credentials, so reading them takes the permission that changes them: manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /system. |
| GET | `/pbs-servers/:pbs_id/node/options` | deferred | — | Read the server's node options (node.cfg) under PBS's own names, and the save token a change sends back, answered as {"config", "save_token"}: email-from, http-proxy, default-lang, consent-text, location (PBS 4.2.1), the two cipher lists and task-log-max-days. The notes and the ACME keys are not in it. The HTTP proxy's credentials are masked unless the caller holds manage:pbs. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /system. |
| PUT | `/pbs-servers/:pbs_id/node/options` | deferred | body: `ciphers-tls-1.2?` `ciphers-tls-1.3?` `consent-text?` `default-lang?` `delete?` `description?` `email-from?` `http-proxy?` `location?` `save_token?` `task-log-max-days?` | Change the server's node options and notes, as PBS's Other tab and Notes do: only what the body names is sent, an option sent empty is cleared, delete clears the options it names, and save_token, the one the read answered, makes the change fail with 409 when node.cfg has changed since. PBS refuses an option it does not know and changes nothing. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system. Audited as pbs_node_options_updated, naming the keys it set or cleared, never their values. |
| GET | `/pbs-servers/:pbs_id/node/time` | deferred | — | Read the server's time zone and clock: timezone, and time and localtime in epoch seconds, UTC and shifted to the zone. PBS answers it to any caller. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/node/time` | deferred | body: `timezone` | Set the server's time zone. PBS owns the vocabulary and refuses a name its zone database lacks. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/time. Audited as pbs_timezone_updated. |
| GET | `/pbs-servers/:pbs_id/notifications/endpoints/:type/:name` | deferred | — | Get one endpoint of a PBS server, with the digest a write sends back. It is read only by those who may change the server, because a webhook's URL, headers and body can hold a credential inline. The SMTP password, the Gotify token and a webhook's secret values are write-only: PBS never returns them, and a webhook's secrets are listed by name. PBS needs Sys.Audit on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/notifications/endpoints/:type/:name` | deferred | — | Delete a notification endpoint of a PBS server. PBS removes a builtin one too, and restores the default on the next read; it refuses an endpoint a matcher still names. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/notifications/endpoints/gotify` | deferred | body: `name` `server` `token` `comment?` `disable?` | Create a Gotify notification endpoint on a PBS server. Only the fields given are sent to PBS. The name is shared with the matchers. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/notifications/endpoints/gotify/:name` | deferred | body: `comment?` `delete?` `digest?` `disable?` `server?` `token?` | Update a Gotify notification endpoint on a PBS server, sending PBS only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. Changing the server without entering the token again is refused. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/notifications/endpoints/sendmail` | deferred | body: `name` `author?` `comment?` `disable?` `from-address?` `mailto?` `mailto-user?` | Create a sendmail (the server's mail setup) notification endpoint on a PBS server. Only the fields given are sent to PBS. The name is shared with the matchers. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/notifications/endpoints/sendmail/:name` | deferred | body: `author?` `comment?` `delete?` `digest?` `disable?` `from-address?` `mailto?` `mailto-user?` | Update a sendmail (the server's mail setup) notification endpoint on a PBS server, sending PBS only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/notifications/endpoints/smtp` | deferred | body: `from-address` `name` `server` `author?` `comment?` `disable?` `mailto?` `mailto-user?` `mode?` `password?` `port?` `username?` | Create a SMTP notification endpoint on a PBS server. Only the fields given are sent to PBS. The name is shared with the matchers. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/notifications/endpoints/smtp/:name` | deferred | body: `author?` `comment?` `delete?` `digest?` `disable?` `from-address?` `mailto?` `mailto-user?` `mode?` `password?` `port?` `server?` `username?` | Update a SMTP notification endpoint on a PBS server, sending PBS only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. Changing the server, port or mode is refused unless the same update sends a new password or deletes the stored one. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/notifications/endpoints/webhook` | deferred | body: `method` `name` `url` `body?` `comment?` `disable?` `header?` `secret?` | Create a webhook (PBS 3.2.13 or later) notification endpoint on a PBS server. Only the fields given are sent to PBS. The name is shared with the matchers. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/notifications/endpoints/webhook/:name` | deferred | body: `body?` `comment?` `delete?` `digest?` `disable?` `header?` `method?` `secret?` `url?` | Update a webhook (PBS 3.2.13 or later) notification endpoint on a PBS server, sending PBS only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. Changing the URL, body or headers, or a secret's value, while stored secrets are kept is refused until every secret is sent with its value again. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/notifications/matcher-field-values` | deferred | — | List the values a PBS server knows for those fields: the notification types and the job ids. PBS needs Sys.Audit on /system/notifications. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/notifications/matcher-fields` | deferred | — | List the metadata fields a matcher on a PBS server can match on. PBS needs Sys.Audit on /system/notifications. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/notifications/matchers` | deferred | — | List a PBS server's notification matchers, which route notifications to targets. The list carries no digest; a single matcher's read does. PBS needs Sys.Audit on /system/notifications. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/notifications/matchers` | deferred | body: `name` `comment?` `disable?` `expression?` `invert-match?` `match-calendar?` `match-field?` `match-severity?` `mode?` `target?` | Create a notification matcher on a PBS server, sending PBS only what is given. An expression is refused unsent, with a 400, by a server known to be older than 4.2.10. The name is shared with the endpoints. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/notifications/matchers/:name` | deferred | query: `migrate_to_expression?` | Get one matcher of a PBS server, with the digest a write sends back. migrate_to_expression asks PBS to answer a matcher built of match-\* options as the equivalent expression; it is sent only when true, and a server known to be older than 4.2.10 refuses it with a 400. PBS needs Sys.Audit on /system/notifications. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/notifications/matchers/:name` | deferred | body: `comment?` `delete?` `digest?` `disable?` `expression?` `invert-match?` `match-calendar?` `match-field?` `match-severity?` `mode?` `target?` | Update a notification matcher on a PBS server, sending PBS only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. An expression is refused as on create. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/notifications/matchers/:name` | deferred | — | Delete a notification matcher of a PBS server; PBS resets a modified builtin one to its default instead. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/notifications/targets` | deferred | — | List a PBS server's notification targets, the endpoints that send, of any kind. PBS 3.2 or later. PBS needs Sys.Audit on /system/notifications. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/notifications/targets/:name/test` | deferred | — | Send a test notification through a target of a PBS server. It reaches whoever the target is set to notify, so it needs manage:pbs and is audited; PBS answers nothing but success or its error. PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/packages` | deferred | — | List the apt updates pending on a PBS server, read live: PBS's Updates panel. Each entry carries PBS's fields (Package, Title, Description, Origin, Priority, OldVersion, Version, Section, Arch). PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/packages/changelog` | deferred | query: `name` `version?` | A package's changelog as the server prints it, as {changelog}. PBS downloads it from the repositories, so it is gated like a refresh (Sys.Modify on / there). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/packages/changelogs` | deferred | — | The changelog entries of every pending update on a PBS server, grouped by source package: PBS's All Changelogs (apt/update-changelogs), from PBS 4.2.15 (provisional). The answer is {items, total, offered}; offered is false, with no items, when the server has no such call (it answers 404 or 501). Each group has source, packages, entries, error and unlisted-version. Gated like a package's changelog (Sys.Modify on / there). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/packages/refresh` | deferred | body: `notify?` `quiet?` | Refresh a PBS server's package lists (apt-get update), PBS's Updates › Refresh: a task (aptupdate), tracked. notify and quiet are sent only when set. PBS needs Sys.Modify on /. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/packages/versions` | deferred | — | The installed versions of PBS's important packages on a server: PBS's Package versions. Each entry carries OldVersion (the installed one, "unknown" when it is not) and ExtraInfo, which names the running kernel on proxmox-backup and the running server on proxmox-backup-server. PBS needs Sys.Audit on /. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/permissions` | deferred | query: `path?` | Ask what Nexara's token may do on a PBS server. Without path: whether the server answers and accepts the token, its version, and each privilege Nexara's token needs for the server's screens (its ACL path, what it is for) with whether the token holds it, null when PBS could not be asked; a server that does not answer is an answer, not an error. With path: PBS's own map for that ACL path, each privilege the token holds there and whether it propagates. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/pinned-certificate` | deferred | — | Compare the TLS certificate Nexara pins for a PBS server with the one the server serves now, read over a handshake of its own, so it answers when the server's certificate has changed and Nexara's calls are refused: pinned, pinned_fingerprint, live (fingerprint, not_before and not_after in Unix seconds, subject, issuer, whether a CA Nexara trusts vouches for it), matches_pin, storage_fingerprint (what a Proxmox storage of this server needs: empty when a public CA vouches for it), and secret_needed: whether trusting the live certificate needs the API token secret again. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/pinned-certificate` | deferred | body: `fingerprint` `pinned_fingerprint` `token_secret?` | Trust the certificate a PBS server serves now: move its pin to the fingerprint the caller compared, or pin a server that had none once no CA Nexara trusts vouches for what it serves. Refused with 409 when the server serves another certificate by then, when it has no pin and the CAs Nexara trusts still verify it, or when the pin or the address changed meanwhile. Never done by itself. A server with a stored token secret needs token_secret, the stored one, as an Update that changes the pin does (400 without it or for another), unless the certificate is the one PBS named in its answer to a certificate upload through Nexara within the last hour, from the same pin. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/pull-metrics` | deferred | query: `history?` `start-time?` | Read PBS's own metrics, the ones it sends its metric servers (PBS 3.2.8; an older server answers 501), live: the latest of each, or with history the last 30 minutes of them, those after start-time. Answered as items {id, metric, timestamp, type, value}, id being host or datastore/\<name\>. PBS lists the host's to a token holding Sys.Audit on /system/status and a datastore's to Datastore.Audit, and nothing to one holding neither. Requires view:pbs and view:backup on the server's cluster, or the instance-wide ones when it is standalone. |
| GET | `/pbs-servers/:pbs_id/pve-storages` | deferred | — | List the Proxmox VE storages that read a PBS server, as the last archive pass tied them: each {cluster_id, cluster, storage}, leaving out those of a cluster whose storage the caller may not view (view:storage). They fail while the server is down, so the power confirm names them. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/reboot` | deferred | — | Reboot a PBS server. Tasks running on it are aborted, and backups and restores through it fail until it is back. PBS needs Sys.PowerManagement on /system/status for it. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/remotes` | deferred | body: `auth-id` `host` `name` `password` `comment?` `fingerprint?` `port?` `use-node-proxy?` | Add a remote: name, host, auth-id and password, and what else is named. The password is write-only and never audited. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. PBS asks Nexara's token for Remote.Modify on /remote. |
| PUT | `/pbs-servers/:pbs_id/remotes/:remote` | deferred | body: `auth-id?` `comment?` `delete?` `fingerprint?` `host?` `password?` `port?` `save_token?` `use-node-proxy?` | Change a remote: only what is named is sent, delete clears settings, and a password left out stays as it is. Setting or clearing host, port, fingerprint or use-node-proxy needs a new password (400 otherwise, audited), since the stored one would go to the new address, and a new password needs the save_token. Changing host, port or auth-id also needs delete:backup when a sync job on the remote removes vanished groups, or cannot be told to not. A setting cannot be both set and in delete. save_token, from the read, makes the change refuse a remote.cfg that changed since (409). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. PBS asks Nexara's token for Remote.Modify on /remote. |
| DELETE | `/pbs-servers/:pbs_id/remotes/:remote` | deferred | query: `save_token?` | Remove a remote. PBS refuses one a sync job uses (409, in PBS's words). Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. PBS asks Nexara's token for Remote.Modify on /remote. |
| GET | `/pbs-servers/:pbs_id/report` | deferred | — | Download a PBS server's system report as a text file (nexara-pbs-report-\<server\>-\<UTC time\>.txt). PBS builds it on the spot, which can take a minute; it holds the server's configuration, so it is audited without its text. PBS needs Sys.Audit on /system/status for it. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/rotate-token` | deferred | — | Rotate the API token Nexara uses on this PBS server: PBS regenerates it and Nexara stores the new secret, encrypted, in one step that holds the server's record, so no edit of the server lands between the two. The pairing a PVE storage added from this server relies on is kept, and those storages keep the old secret and fail until they are edited. The answer never carries the secret; if Nexara could not store it the answer says the token was regenerated and a new one must be entered with Edit server. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Also requires manage:access on the same scope. Audited as pbs_token_rotated. |
| GET | `/pbs-servers/:pbs_id/rrd` | deferred | query: `cf` `timeframe` | Read a PBS server's own RRD series (CPU, load, memory, swap, network and the root disk's usage, transfer rate, IOPS and io ticks), as PBS's Server Status charts do. Both parameters are required, as in PBS. PBS needs Sys.Audit on /system/status for it. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/s3-endpoints` | deferred | — | List a PBS server's S3 endpoints, in PBS's names with the keys left out (access_key_set and secret_key_set say they exist), each with the save_token of s3.cfg the change is sent with. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/s3-endpoint and below (per endpoint from PBS 4.0.9). |
| POST | `/pbs-servers/:pbs_id/s3-endpoints` | deferred | body: `access-key` `endpoint` `endpoint_id` `secret-key` `burst-in?` `burst-out?` `fingerprint?` `limit-active-requests?` `limit-passive-requests?` `path-style?` `port?` `provider-quirks?` `rate-in?` `rate-out?` `region?` `use-node-proxy?` | Add an S3 endpoint to a PBS server: id, endpoint, access-key and secret-key, and what else is named. The keys are write-only and never audited. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/s3-endpoint and below (per endpoint from PBS 4.0.9). |
| GET | `/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id` | deferred | — | Read one S3 endpoint, its keys left out, with the save_token of s3.cfg. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/s3-endpoint and below (per endpoint from PBS 4.0.9). |
| PUT | `/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id` | deferred | body: `access-key?` `burst-in?` `burst-out?` `delete?` `endpoint?` `fingerprint?` `limit-active-requests?` `limit-passive-requests?` `path-style?` `port?` `provider-quirks?` `rate-in?` `rate-out?` `region?` `save_token?` `secret-key?` `use-node-proxy?` | Change an S3 endpoint: only what is named is sent, delete clears settings, and a key left out stays as it is. Changing or clearing endpoint, port, region, path-style, fingerprint or use-node-proxy needs a new access-key and secret-key together (400 otherwise, audited), since the stored keys would go to the new address, and delete:backup as well, since it points the datastores on the endpoint at another store; a setting cannot be both set and in delete. save_token, from the read, makes the change refuse an s3.cfg that changed since (409). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/s3-endpoint and below (per endpoint from PBS 4.0.9). |
| DELETE | `/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id` | deferred | query: `save_token?` | Remove an S3 endpoint. PBS refuses one a datastore uses (409, in PBS's words). Requires delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone. PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/s3-endpoint and below (per endpoint from PBS 4.0.9). |
| GET | `/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id/buckets` | deferred | — | List the buckets an S3 endpoint's credentials reach (PBS 4.0.8): PBS asks the object store; one it cannot connect to answers 502, in one fixed sentence. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. PBS asks Nexara's token for Sys.Audit on /. |
| POST | `/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id/check` | deferred | body: `bucket` `store-prefix?` | Have PBS write, read and delete a test object in a bucket through the endpoint (PBS's own interface never calls it); store-prefix is the datastore name its objects sit under. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. PBS asks Nexara's token for Sys.Modify on /. |
| POST | `/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id/reset-counters` | deferred | body: `bucket` `store?` | Zero the request counters of an endpoint's bucket, or of one datastore within it with store (PBS 4.1.7; PBS's own interface never calls it). Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. PBS asks Nexara's token for Sys.Modify on /. |
| GET | `/pbs-servers/:pbs_id/services` | deferred | — | List a PBS server's services (the proxmox-backup daemons, sshd, chrony and the like) with each one's state and unit state. PBS needs Sys.Audit on /system/services for it. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/services/:service/:action` | deferred | — | Start, stop, restart or reload one of a PBS server's services: a task (srvstart, srvstop, srvrestart or srvreload), tracked. PBS reloads proxmox-backup-proxy for a restart, so running tasks are not cut off, and refuses to stop proxmox-backup. PBS needs Sys.Modify on /system/services/{service}. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/shutdown` | deferred | — | Shut a PBS server down. As a reboot, and Nexara cannot start it again. PBS needs Sys.PowerManagement on /system/status for it. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/subscription` | deferred | — | Read a PBS server's subscription live: status, level, message, productname, sockets, checktime, nextduedate, regdate and url, and signed (the key is an offline-signed one). The subscription key, server ID and signature are never returned: the key and server ID are the enterprise repository's login. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. |
| PUT | `/pbs-servers/:pbs_id/subscription` | deferred | body: `key` | Set a PBS server's subscription key, which PBS checks with the shop. The key is write-only: it is never returned, logged or audited. PBS needs Sys.Modify on /system for it. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| DELETE | `/pbs-servers/:pbs_id/subscription` | deferred | — | Remove a PBS server's subscription key. PBS needs Sys.Modify on /system for it. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| POST | `/pbs-servers/:pbs_id/subscription/check` | deferred | — | Have a PBS server check its subscription again, even one checked lately (force), as PBS's Check does. PBS needs Sys.Modify on /system for it. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. |
| GET | `/pbs-servers/:pbs_id/syslog` | deferred | query: `limit?` `service?` `since?` `start?` `until?` | Read a PBS server's syslog over a time window, as a service's log does on a server older than 4.2.3. since and until accept a wall clock, a relative offset such as "-1h", or a unix timestamp, and the latter two are rendered against the server's own clock. PBS needs Sys.Audit on /system/log. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone, as the journal does. |
| GET | `/pbs-servers/:pbs_id/task-summary` | deferred | query: `days?` | Count a PBS server's tasks of the last days days by type (backup, prune, garbage_collection, sync, verify, tape-backup, tape-restore) and result (ok, warning, error), and list the ten longest, as PBS's Dashboard does. It reads the server's tasks in up to twenty pages of 5,000 and answers truncated when more fell in the window. A token sees only its own tasks unless it holds Sys.Audit on /system/tasks. Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone. |
| GET | `/pbs-servers/:pbs_id/traffic-control` | deferred | — | List the traffic control rules of a PBS server with their current ingress and egress rates (cur-rate-in and cur-rate-out, bytes per second), answered as {"items", "total", "digest"}: the digest of traffic-control.cfg, which holds no secret, goes back with a change. Read through PBS's /admin/traffic-control, which asks Sys.Audit where its config list asks Sys.Modify. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /. |
| POST | `/pbs-servers/:pbs_id/traffic-control` | deferred | body: `name` `network` `burst-in?` `burst-out?` `comment?` `rate-in?` `rate-out?` `timeframe?` `users?` | Add a traffic control rule: network (at least one CIDR) and any of rate-in, burst-in, rate-out, burst-out, timeframe, users (PBS 4.0.21, refused with a 400 by an older server) and comment, under PBS's names. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_traffic_rule_created. |
| GET | `/pbs-servers/:pbs_id/traffic-control/:name` | deferred | — | Read one traffic control rule and the digest of the file. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /. |
| PUT | `/pbs-servers/:pbs_id/traffic-control/:name` | deferred | body: `burst-in?` `burst-out?` `comment?` `delete?` `digest?` `network?` `rate-in?` `rate-out?` `timeframe?` `users?` | Change a traffic control rule: only what the body names is sent, a list replaces the whole of it, delete clears settings, and digest, the one the read answered, makes the change fail with 409 when the rules changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_traffic_rule_updated. |
| DELETE | `/pbs-servers/:pbs_id/traffic-control/:name` | deferred | query: `digest?` | Remove a traffic control rule; digest, the one the read answered, makes the removal fail with 409 when the rules changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_traffic_rule_deleted. |
| GET | `/pbs-servers/:pbs_id/webauthn` | deferred | — | Read the server's WebAuthn TFA settings live (Relying Party, Origin, ID), answered as PBS's own object, or {} when none is configured. Read-only: PBS lets only root@pam change them. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS answers the read to any token. |

<!-- END GENERATED ROUTES: PBS Server -->

### Power (NUT and UPS)

<!-- BEGIN GENERATED ROUTES: Power -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/nut-servers` | `view:ups` | — | List the registered NUT servers. The password is never returned, and the username only to a manage:ups holder. connected is true while the server is enabled and its last poll succeeded within the stale window (three poll intervals, at least two minutes). |
| POST | `/nut-servers` | `manage:ups` | body: `host` `name` `acknowledge_cleartext_credentials?` `acknowledge_insecure_tls?` `allow_private_address?` `password?` `port?` `tls_fingerprint?` `tls_mode?` `username?` `verify_tls?` | Register a NUT server. It is probed before it is stored, so an address that does not answer is a failed create. |
| GET | `/nut-servers/:id` | `view:ups` | — | Get one NUT server's connection details and poll status. |
| PUT | `/nut-servers/:id` | `manage:ups` | body: `acknowledge_cleartext_credentials?` `acknowledge_insecure_tls?` `allow_private_address?` `clear_credentials?` `enabled?` `host?` `name?` `password?` `port?` `tls_fingerprint?` `tls_mode?` `username?` `verify_tls?` | Change a NUT server. Every parameter is optional and an omitted one is left as it is. A change to how Nexara connects re-probes; renaming or toggling enabled does not. Moving the address of a server with a stored password requires re-entering the password. |
| DELETE | `/nut-servers/:id` | `delete:ups` | — | Remove a NUT server, its stored credential, and every UPS reading and power event collected from it. |
| PUT | `/nut-servers/:id/host-node` | deferred | body: `detect?` `host_cluster_id?` `node_name?` | Say which node the NUT server runs on, so its own upsmon (a loopback login) counts for that node; or set detect to hand it back to the poller, which finds it from the address it reaches. A change of the server's address forgets it. Requires manage:ups, and view:node on every cluster: a server has one host node, which may be in any cluster. |
| POST | `/nut-servers/:id/test` | `manage:ups` | — | Test the stored connection and report what the server serves. Persists nothing. On manage rather than view because it connects with the stored credential. |
| POST | `/nut-servers/probe` | `manage:ups` | body: `host` `acknowledge_cleartext_credentials?` `acknowledge_insecure_tls?` `allow_private_address?` `password?` `port?` `tls_fingerprint?` `tls_mode?` `username?` `verify_tls?` | Test a connection without saving it, and report the server's versions and the UPS devices it serves, and the TLS fingerprint it presented. Grants nothing creating the server would not. |
| GET | `/ups-devices` | `view:ups` | — | List the UPS devices the NUT servers report, with their state, latest reading and health issues. A device Nexara could not read recently says so in reachability and reading_stale rather than showing an old reading as current. |
| GET | `/ups-devices/:id` | `view:ups` | — | Get one UPS with every variable upsd reported and upsd's description of each. Once the poller has listed them (commands_listed_at), the answer also carries commands, each with its tier and the confirm it needs, and writable variables, each with its type, limits, editable and reason, affects_power and confirm. |
| GET | `/ups-devices/:id/command-runs` | `view:ups` | — | The UPS's newest 50 command runs and variable sets, newest first, with who asked for each and its outcome: sent, pending, succeeded, failed or unconfirmed. |
| POST | `/ups-devices/:id/commands` | deferred | body: `command` `confirm?` `parameter?` | Run an instant command the UPS offers, through its NUT server's stored account, which needs instcmds in upsd.users. Answers 202 with the run: a refusal by upsd reads as a failed run, and a run upsd tracks (NUT 2.8) stays pending until the driver answers or a minute passes (GET …/command-runs). Requires execute:ups; a command that cuts the UPS's power also needs confirm, and manage:node on every cluster with a node the UPS powers or has powered and on the cluster of its NUT server's host node (everywhere when Nexara knows none). |
| POST | `/ups-devices/:id/feeds` | deferred | body: `feed_cluster_id?` `label?` `node_name?` | Add something the UPS powers by hand: a node (feed_cluster_id and node_name), or a load that is not a node (label), such as a switch. A node is found on its own once a upsmon on it logs in. A node already powered is a 409. Requires manage:ups, and view:node on the node's cluster. |
| PUT | `/ups-devices/:id/feeds/:feed_id` | deferred | body: `protected_elsewhere` | Say whether a node the UPS powers shuts down some way Nexara cannot see: its upsmon is behind NAT or a proxy, or another tool shuts it down. Its verdict then reads checked_elsewhere instead of a warning. Requires manage:ups, and view:node on the node's cluster. |
| DELETE | `/ups-devices/:id/feeds/:feed_id` | deferred | — | Remove something the UPS powers. A node is kept as removed, so a login from it does not add it again; only adding it back by hand does. Requires manage:ups, and view:node on the node's cluster. |
| GET | `/ups-devices/:id/metrics` | `view:ups` | query: `range?` | A UPS's readings over a window ending now, in at most 360 buckets. Each bucket keeps the lowest charge, runtime and input voltage, the highest load and temperature, and whether the UPS was on battery at any point in it. |
| PUT | `/ups-devices/:id/vars/:name` | deferred | body: `value` `confirm?` | Set a variable the UPS lets clients set, through its NUT server's stored account, which needs actions = SET in upsd.users. The value is checked as upsd checks it: one of the listed values for an ENUM, within a listed range for a RANGE, at most STRING:n characters for a string. Answers 202 with the run, as running a command does; a run that took reads the variable back. Requires manage:ups; a variable that can change the power the UPS supplies (affects_power, every one but those that only describe it) also needs execute:ups and manage:node on every cluster with a node the UPS powers, as cutting it does. One whose confirm is typed, driver.flag.allow_killpower, also needs confirm set to the UPS's name. |
| GET | `/ups-events` | `view:ups` | query: `before?` `before_id?` `kind?` `limit?` `ups_id?` | Power events, newest first: outages, low battery, overload, bypass, voltage correction, a battery needing replacement, lost contact and self-test results. An event whose end Nexara did not see has end_observed false: after a gap in contact, or, with details.ended_by polling_off or removed, because Nexara stopped watching while it was still going. Page with before and before_id together, both taken from the last event of the previous page. |

<!-- END GENERATED ROUTES: Power -->

All of them need a global grant: `view:ups`, `manage:ups` for adding, editing
and testing and for variables, `delete:ups` for removing, `execute:ups` for
commands. Create, probe, update and test share a limit of 10 a minute per
client IP, since each one makes Nexara connect to an address the caller names;
commands and variables share their own, 30 a minute per user, and answer 429
while Nexara is already waiting on 16 drivers' answers (4 on one NUT server),
except a `*.stop` command, which goes out untracked.

**`state` is `"unknown"` unless the reading is current**: the server is polled,
its last poll read the UPS, and the reading is younger than three poll
intervals (and at least two minutes). `last_known_state` keeps the last state
read. Why there is none: `server_enabled` false (polling turned off),
`reading_stale` true (no reading for too long), or `reachability` (`unreachable`,
`driver_down`, `stale`, or `unknown` for never read). Nexara never reports a UPS
it cannot read as on mains or on battery.

**Confirmations.** A request that needs one is refused with 422 and a code
naming the field to resend it with: `private_address_confirm_required`
(`allow_private_address`), `nut_cleartext_credentials_confirm_required`
(`acknowledge_cleartext_credentials`) and `nut_insecure_tls_confirm_required`
(`acknowledge_insecure_tls`). An edit asks only when it makes the stored
password travel less protected than before. A failed probe is 422
`nut_auth_failed`, 422 `nut_tls_unavailable` or 502 `nut_unreachable`.

**Changing a server's host or port requires re-entering the password.** A
stored credential is only ever sent to the address it was saved for; the
refusal is audited as `nut_server_credential_redirect_refused`. So does an edit
that keeps the stored password while making its connection less protected
(TLS off, the certificate no longer verified) or pinning a different
certificate: a 400, audited as `nut_server_credential_downgrade_refused`.

**An event's end.** `end_observed` is false when Nexara did not see the
condition clear. With no `details.ended_by`, contact was lost and the
condition had cleared by the next reading. With `ended_by` set to
`polling_off` or `removed`, Nexara stopped watching while it was still going:
polling was turned off, or upsd stopped listing the UPS.

**What a UPS powers.** Each device carries `feeds`, `clients`,
`clients_listed_at` and `host_node`. A feed is a node (`kind: "node"`, with
`cluster_id`, `cluster_name`, `node_name` and `node_id`) or a `label`,
`source` `found` (from a upsmon login) or `manual`, and for a node a
`protection` verdict: `protected` (with the `login_address` it logged in from),
`not_protected`, `checked_elsewhere`, `node_offline` or `unchecked`. `clients`
are the logins of the last listing, by `address`, with `connections`, `missed`
(listings in a row it was absent from) and the node it matched.
`clients_listed_at` is null until Nexara first lists the logins, which it does
once a minute and only while the UPS is on mains. Node feeds, logins placed on
nodes and `host_node` are returned only for clusters where the caller holds
`view:node`, and logins that match no node only to a caller who holds it
install-wide. A node that reads `not_protected` also adds a
`ups_node_unprotected` entry to the device's `issues`, except on a server whose
polling is turned off. Adding, changing and removing a feed need `manage:ups`
(removing one too, not `delete:ups`) and `view:node` on the node's cluster;
setting the host node needs `manage:ups` and `view:node` install-wide.

Six alert metrics read the same readings, for every UPS (scope `global`) or one
(scope `ups`, with `ups_id`): `ups_on_battery`, `ups_unreachable` and
`ups_replace_battery` (counts), `ups_battery_charge` and `ups_load` (the lowest
charge and the highest load, in %), and `ups_runtime` (the shortest runtime
left, in **minutes**). Rules are judged on the UPSes Nexara can read; one it
cannot read holds a rule, neither firing nor resolving, only while its last
reading would meet the condition. A UPS on a server whose polling is turned off
is left out of every rule. A UPS under a maintenance window drops out of the
global rules, and the rules naming it hold, as does a global rule only it would
trip; `ups_unreachable` treats a UPS whose NUT server's node a running rolling
update is rebooting the same way, until it is read again (at most ten minutes
after the node is back).

### Migrations (Cross-Cluster)

<!-- BEGIN GENERATED ROUTES: Migrations -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/migrations` | `view:migration` | query: `limit?` `offset?` | List the migration jobs this cluster is the SOURCE of, newest first. |
| GET | `/migrations` | `view:migration` (filtered) | query: `limit?` `offset?` | List migration jobs across every cluster the caller can see. Filtered rather than gated: a job is visible when the caller holds view:migration on its source OR its target cluster. |
| POST | `/migrations` | deferred | body: `migration_type` `source_cluster_id` `source_node` `target_cluster_id` `vm_type` `vmid` `bwlimit_kib?` `delete_source?` `disk_format?` `migration_mode?` `network_map?` `online?` `restart_timeout?` `skip_config_check?` `storage_map?` `target_node?` `target_storage?` `target_vmid?` `with_conntrack_state?` | Create a migration job. The job is only recorded; nothing moves until it is executed. A cross-cluster job Proxmox would refuse as a remote tunnel endpoint too old answers 400: one from a source node on Proxmox VE 9.2.33 or later into a target cluster whose node at its API address, where the migration lands, is older (when no node has that address, whose every node is). A cross-cluster job sends each storage the guest's volumes are on that storage_map leaves out as itself, as Proxmox maps an unlisted storage: Proxmox requires the map there. Requires manage:migration on the source cluster, and on the target cluster as well when the two differ. A bwlimit_kib above the lowest migration limit the source cluster configures (on the datacenter or a storage) also needs manage:cluster there, and for a job that moves disks (storage or both), one above the lowest move limit needs manage:storage there; across clusters, one above the target cluster's lowest migration limit needs manage:cluster on the target too. |
| GET | `/migrations/:id` | deferred | — | Read one migration job, including its pre-flight report and progress. Requires view:migration on the job's source or target cluster. |
| POST | `/migrations/:id/cancel` | deferred | — | Cancel a pending migration job, one not yet started; any other, a job being checked included, answers 409 and is left as it is. Requires manage:migration on the job's source cluster, and on its target cluster as well when the two differ. |
| POST | `/migrations/:id/check` | deferred | — | Run the pre-flight checks of a job not yet started and store the report on it, which leaves the job pending, or failed when a check failed. 409 for a job that has started, failed, completed or been cancelled, and for one started, or checked by another request, while this check ran, whose report is then not saved. A cross-cluster check of a guest handed over to a customer adds a warning saying whether the handover would move with it, which the caller's portal permissions decide; only a caller who may see the handover is told. A check that could not run at all, because a cluster's record or credentials could not be read, answers 500 and leaves the job pending; a cluster that does not answer fails its checks. Requires manage:migration on the job's source cluster, and on its target cluster as well when the two differ. |
| POST | `/migrations/:id/execute` | deferred | body: `allow_new_uid?` | Start a migration job. It runs detached, so the response says only that it started; poll the job for progress. 409 unless the job is pending or checking, a start by another request included. A cross-cluster job Proxmox would refuse as a remote tunnel endpoint too old (see the create) still answers 200, then fails with that reason, nothing sent. The instance running a job keeps a heartbeat on it; one whose heartbeat stops for ten minutes ends as failed, its error_message saying Nexara stopped following it. 409 too, and nothing started, while an earlier move of the guest's handover has not finished. A cross-cluster job of a guest handed over to a customer takes the handover with it once the guest has arrived, if the caller of this request holds manage:portal on both clusters and could hand the guest over on the target; without them the job runs all the same and the handover stays. Requires manage:migration on the job's source cluster, and on its target cluster as well when the two differ. |

<!-- END GENERATED ROUTES: Migrations -->

### CVE Scanning

<!-- BEGIN GENERATED ROUTES: Security -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/cve-notifications` | `view:cve_scan` | — | Read the cluster's CVE notification settings, or disabled defaults when none are stored. |
| PUT | `/clusters/:cluster_id/cve-notifications` | `manage:cve_scan` | body: `channel_ids?` `cooldown_minutes?` `enabled?` `notify_on_act?` `notify_on_attend?` | Change the cluster's CVE notification settings. Every parameter is optional; the ones omitted keep their stored values. |
| GET | `/clusters/:cluster_id/cve-scan-schedule` | `view:cve_scan` | — | Read the cluster's automatic CVE scan schedule, or the defaults when none is stored. |
| PUT | `/clusters/:cluster_id/cve-scan-schedule` | `manage:cve_scan` | body: `enabled?` `interval_hours?` | Change the cluster's automatic CVE scan schedule. Both parameters are optional; the one omitted keeps its stored value. |
| GET | `/clusters/:cluster_id/cve-scans` | `view:cve_scan` | query: `limit?` `offset?` | List the cluster's CVE scans, newest first. |
| POST | `/clusters/:cluster_id/cve-scans` | `manage:cve_scan` | — | Start a CVE scan of every node in the cluster. The scan runs in the background; the response carries the pending scan row to poll. |
| GET | `/clusters/:cluster_id/cve-scans/:scan_id` | `view:cve_scan` | — | Get one CVE scan with its per-node results. |
| DELETE | `/clusters/:cluster_id/cve-scans/:scan_id` | `manage:cve_scan` | — | Delete a CVE scan and every vulnerability row it produced. |
| GET | `/clusters/:cluster_id/cve-scans/:scan_id/vulnerabilities` | `view:cve_scan` | query: `kev?` `node_id?` `severity?` | List a scan's vulnerabilities. The kev filter is applied on its own, ahead of severity and node_id, because the dashboard's actively-exploited callout links straight here. |
| GET | `/clusters/:cluster_id/security-posture` | `view:cve_scan` | — | Summarize the cluster's security posture from its most recent scan. Answers status=no_scans with a perfect score when the cluster has never been scanned. |

<!-- END GENERATED ROUTES: Security -->

### Alerts

<!-- BEGIN GENERATED ROUTES: Alerts -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/alert-rules` | `view:alert` (filtered) | query: `filter_cluster_id?` `limit?` `offset?` | List alert rules. Filtered rather than gated: a rule appears only when the caller holds view:alert on the cluster it is scoped to, and a GLOBAL rule — one with no cluster at all — needs the instance-wide grant. |
| POST | `/alert-rules` | `manage:alert` | not declared | Create an alert rule. scope_type is cluster (when omitted), node, vm, global, or ups with ups_id for the six ups\_\* metrics. A global or ups rule needs the instance-wide manage:alert, and a rule on a ups\_\* metric, of any scope, also the instance-wide view:ups |
| GET | `/alert-rules/:id` | deferred | — | Get one alert rule. Requires view:alert on the cluster the rule is scoped to, or the instance-wide view:alert for a global rule. |
| PUT | `/alert-rules/:id` | `manage:alert` | not declared | Update an alert rule. An update that sets a ups\_\* metric, or leaves a rule on one live, needs the instance-wide view:ups |
| DELETE | `/alert-rules/:id` | deferred | — | Delete an alert rule and every alert it raised: they go with it. Its dead-letter entries stay, no longer linked to the rule. Requires manage:alert on the cluster the rule is scoped to, or the instance-wide manage:alert for a global rule. |
| GET | `/alerts` | `view:alert` (filtered) | query: `filter_cluster_id?` `limit?` `offset?` `severity?` `state?` | List alert history, newest first, optionally narrowed by state, severity or cluster. Filtered rather than gated: an alert appears only when the caller holds view:alert on the cluster it belongs to, and a GLOBAL alert — one raised by a rule watching infrastructure no cluster owns — needs the instance-wide grant. An alert on a UPS metric, which names the UPS and its reading, also needs the instance-wide view:ups. |
| GET | `/alerts/:id` | deferred | — | Get one alert. Requires view:alert on the cluster the alert belongs to, or the instance-wide view:alert when it carries no cluster. An alert on a UPS metric answers 404 without the instance-wide view:ups. |
| POST | `/alerts/:id/acknowledge` | deferred | — | Acknowledge a firing alert, which silences its escalation without claiming the condition is over: its rule raises no new alert while it is acknowledged (a rule keeps one alert at a time; a cluster rule judged node by node, one per node), and it resolves on its own once the condition clears. Only an alert in the firing state can be acknowledged. Requires acknowledge:alert on the cluster the alert belongs to, or the instance-wide acknowledge:alert when it carries no cluster. An alert on a UPS metric answers 404 without the instance-wide view:ups. |
| POST | `/alerts/:id/resolve` | deferred | — | Resolve a firing or acknowledged alert by hand, and send its "resolved" notification to the escalation step it reached, as an automatic resolve does. Requires acknowledge:alert — not manage:alert — on the cluster the alert belongs to, or the instance-wide acknowledge:alert when it carries no cluster: closing an alert is the same act as acknowledging it, not a change to the rule that raised it. An alert on a UPS metric answers 404 without the instance-wide view:ups. |
| GET | `/alerts/summary` | `view:alert` | — | Count the alerts that are firing, pending and acknowledged right now, and the firing ones by severity. Instance-wide and NOT filtered per cluster, which is why it needs the instance-wide view:alert rather than a grant on one cluster. Alerts on UPS metrics are counted only for a holder of the instance-wide view:ups, as the listing shows them. |
| GET | `/clusters/:cluster_id/alerts` | `view:alert` | query: `limit?` `offset?` | List one cluster's alert history, newest first. Unlike the instance-wide listing this one is gated rather than filtered: the cluster is in its own path, so there is exactly one grant to check. |
| GET | `/clusters/:cluster_id/alerts/count` | `view:alert` | — | Count one cluster's firing, pending and acknowledged alerts. What the sidebar badge reads. |

<!-- END GENERATED ROUTES: Alerts -->

### Notification Channels

<!-- BEGIN GENERATED ROUTES: Notification Channels -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/notification-channels` | `view:notification_channel` | — | List the notification channels alert rules can deliver through. The stored configuration — webhook URLs, tokens, credentials — is never returned; an email channel carries only the host and sender address of its mail server, as summary, for callers who hold manage on notification channels or the portal. |
| POST | `/notification-channels` | `manage:notification_channel` | body: `channel_type` `config` `name` `allow_private_address?` `enabled?` | Create a notification channel. The config object is encrypted at rest and never read back; its accepted keys are the dispatcher's own and are validated when the channel is tested or used. A target on a private network address needs allow_private_address; without it the answer is 422 private_address_confirm_required with the address in details.ip, and re-sending with allow_private_address true stores the confirmation on the channel. |
| GET | `/notification-channels/:id` | `view:notification_channel` | — | Get one notification channel's name, type and enabled flag. The config is never returned. |
| PUT | `/notification-channels/:id` | `manage:notification_channel` | body: `allow_private_address?` `channel_type?` `config?` `enabled?` `name?` | Change a notification channel. Every parameter is optional and the ones omitted keep their stored value; sending config replaces it whole, because it is stored encrypted and cannot be merged, and checks its target as a create does, deciding allow_private_address again for it. An update without config keeps the stored confirmation, and a channel saved before v1.18.0 keeps its carrier-grade NAT one, unless channel_type changes. The channel the portal sends invites through also needs manage:portal. |
| DELETE | `/notification-channels/:id` | `manage:notification_channel` | — | Delete a notification channel. Rules that escalate through it keep the reference and stop delivering; nothing rewrites them. The channel the portal sends invites through also needs manage:portal. |
| POST | `/notification-channels/:id/test` | `manage:notification_channel` | — | Send a test notification through a channel with a synthetic alert payload. Gated on manage rather than view because it makes an outbound call using the stored credential rather than reading Nexara's own state. A failure answers 502 with success false and a message giving the failure's class (could not connect, timed out, TLS failed, HTTP status N, SMTP code N) and nothing the target said. |
| GET | `/notification-dlq` | `view:notification_dlq` | query: `channel_id?` `limit?` `offset?` `state?` | List dead-lettered notifications — dispatches that exhausted their retries or were rate-limited — newest first, optionally narrowed to one state or one channel. An entry for an alert on a UPS metric, whose payload names the UPS and its reading, is left out without the instance-wide view:ups. |
| DELETE | `/notification-dlq/:id` | `manage:notification_dlq` | — | Permanently remove a dead-letter entry. For an entry that names a cluster, manage:notification_dlq on that cluster is required as well. |
| POST | `/notification-dlq/:id/dismiss` | `manage:notification_dlq` | — | Mark a dead-letter entry as dismissed without retrying it, for a failure that is no longer actionable. For an entry that names a cluster, manage:notification_dlq on that cluster is required as well. |
| POST | `/notification-dlq/:id/retry` | `manage:notification_dlq` | — | Re-attempt a failed dispatch through the alert engine, so the same retry schedule is honoured. Requires manage:notification_channel as well as manage:notification_dlq — a replay sends a real notification on behalf of a channel the caller may not otherwise be allowed to test or modify — and, for an entry that names a cluster, manage:notification_dlq on that cluster too. A CVE or portal notice's entry also takes the right to read its payload (view:cve_scan; or manage:portal and view on the guest's kind, view:vm or view:container), else 403. An entry another replay is still sending is refused with 409, and nothing is sent. |
| GET | `/notification-dlq/summary` | `view:notification_dlq` | — | Return the dead-letter counts per state, for the alerts page's queue widget. Entries for UPS alerts are counted only for a holder of the instance-wide view:ups, as the listing shows them. |

<!-- END GENERATED ROUTES: Notification Channels -->

#### Notification Dead-Letter Queue

Failed notification deliveries land here for inspection, retry, or dismissal.

### Proxmox Notifications

Proxmox VE's own notification system, `/cluster/notifications` on a cluster of 8.1 or later: its targets and matchers, and the endpoints that send. It is not the Notification Channels above, which deliver Nexara's own alerts. An endpoint's SMTP password, Gotify token and webhook secret values are write-only: no read returns them, and no audit row or error text repeats them.

<!-- BEGIN GENERATED ROUTES: Proxmox Notifications -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/notifications/endpoints/:type/:name` | `manage:cluster` | — | Get one endpoint, with the digest a write sends back. Needs manage:cluster rather than view:cluster, because a webhook's URL, headers and body can hold a credential inline. The SMTP password, the Gotify token and a webhook's secret values are write-only: Proxmox never returns them, and a webhook's secrets are listed by name. |
| DELETE | `/clusters/:cluster_id/notifications/endpoints/:type/:name` | `manage:cluster` | — | Delete a notification endpoint. Proxmox removes a builtin one too, and restores the default on the next read; it refuses an endpoint a matcher still names. |
| POST | `/clusters/:cluster_id/notifications/endpoints/gotify` | `manage:cluster` | body: `name` `server` `token` `comment?` `disable?` | Create a Gotify notification endpoint. Only the fields given are sent to Proxmox. The name is shared with the matchers. |
| PUT | `/clusters/:cluster_id/notifications/endpoints/gotify/:name` | `manage:cluster` | body: `comment?` `delete?` `digest?` `disable?` `server?` `token?` | Update a Gotify notification endpoint, sending Proxmox only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. Changing the server without entering the token again is refused. |
| POST | `/clusters/:cluster_id/notifications/endpoints/sendmail` | `manage:cluster` | body: `name` `author?` `comment?` `disable?` `from-address?` `mailto?` `mailto-user?` | Create a sendmail (the node's mail setup) notification endpoint. Only the fields given are sent to Proxmox. The name is shared with the matchers. |
| PUT | `/clusters/:cluster_id/notifications/endpoints/sendmail/:name` | `manage:cluster` | body: `author?` `comment?` `delete?` `digest?` `disable?` `from-address?` `mailto?` `mailto-user?` | Update a sendmail (the node's mail setup) notification endpoint, sending Proxmox only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. |
| POST | `/clusters/:cluster_id/notifications/endpoints/smtp` | `manage:cluster` | body: `from-address` `name` `server` `author?` `comment?` `disable?` `mailto?` `mailto-user?` `mode?` `password?` `port?` `username?` | Create a SMTP notification endpoint. Only the fields given are sent to Proxmox. The name is shared with the matchers. |
| PUT | `/clusters/:cluster_id/notifications/endpoints/smtp/:name` | `manage:cluster` | body: `author?` `comment?` `delete?` `digest?` `disable?` `from-address?` `mailto?` `mailto-user?` `mode?` `password?` `port?` `server?` `username?` | Update a SMTP notification endpoint, sending Proxmox only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. Changing the server, port or mode is refused unless the same update sends a new password or deletes the stored one. |
| POST | `/clusters/:cluster_id/notifications/endpoints/webhook` | `manage:cluster` | body: `method` `name` `url` `body?` `comment?` `disable?` `header?` `secret?` | Create a webhook notification endpoint. Only the fields given are sent to Proxmox. The name is shared with the matchers. |
| PUT | `/clusters/:cluster_id/notifications/endpoints/webhook/:name` | `manage:cluster` | body: `body?` `comment?` `delete?` `digest?` `disable?` `header?` `method?` `secret?` `url?` | Update a webhook notification endpoint, sending Proxmox only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. Changing the URL, body or headers, or a secret's value, while stored secrets are kept is refused until every secret is sent with its value again. |
| GET | `/clusters/:cluster_id/notifications/matcher-field-values` | `view:cluster` | — | List the values Proxmox knows for those fields: the notification types, the backup and replication job ids and the node names. |
| GET | `/clusters/:cluster_id/notifications/matcher-fields` | `view:cluster` | — | List the metadata fields a matcher can match on, as Proxmox names them. |
| GET | `/clusters/:cluster_id/notifications/matchers` | `view:cluster` | — | List Proxmox's notification matchers, which route notifications to targets. The list carries no digest; a single matcher's read does. |
| POST | `/clusters/:cluster_id/notifications/matchers` | `manage:cluster` | body: `name` `comment?` `disable?` `expression?` `invert-match?` `match-calendar?` `match-field?` `match-severity?` `mode?` `target?` | Create a notification matcher, sending Proxmox only what is given. An expression is refused unsent, in Proxmox's words, while a node of the cluster reports pve-manager older than 9.2.26. The name is shared with the endpoints. |
| GET | `/clusters/:cluster_id/notifications/matchers/:name` | `view:cluster` | query: `migrate_to_expression?` | Get one matcher, with the digest a write sends back. migrate_to_expression asks Proxmox to answer a matcher built of match-\* options as the equivalent expression; it is sent only when true, and needs every node on pve-manager 9.2.26 or later. |
| PUT | `/clusters/:cluster_id/notifications/matchers/:name` | `manage:cluster` | body: `comment?` `delete?` `digest?` `disable?` `expression?` `invert-match?` `match-calendar?` `match-field?` `match-severity?` `mode?` `target?` | Update a notification matcher, sending Proxmox only what is given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. An expression is refused as on create. |
| DELETE | `/clusters/:cluster_id/notifications/matchers/:name` | `manage:cluster` | — | Delete a notification matcher; Proxmox resets a modified builtin one to its default instead. |
| GET | `/clusters/:cluster_id/notifications/targets` | `view:cluster` | — | List Proxmox's notification targets, the endpoints that send, of any kind. Proxmox VE 8.1 or later. |
| POST | `/clusters/:cluster_id/notifications/targets/:name/test` | `manage:cluster` | — | Send a test notification through a target. It reaches whoever the target is set to notify, so it needs manage:cluster and is audited; Proxmox answers nothing but success or its error. |

<!-- END GENERATED ROUTES: Proxmox Notifications -->

### Maintenance Windows

<!-- BEGIN GENERATED ROUTES: Maintenance Windows -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/maintenance-windows` | `view:maintenance_window` | query: `limit?` `offset?` | List a cluster's maintenance windows — the periods during which its alerts are suppressed. |
| POST | `/clusters/:cluster_id/maintenance-windows` | `manage:maintenance_window` | body: `ends_at` `starts_at` `description?` `node_id?` | Create a maintenance window, optionally pinned to one node. Naming a node ALSO requires manage:maintenance_window on the cluster that owns it — deliberately the node's own cluster rather than the one in the path, which is what stops a caller who manages cluster A pinning a window to a node in cluster B; the node must then also belong to the cluster in the path. |
| PUT | `/clusters/:cluster_id/maintenance-windows/:id` | `manage:maintenance_window` | body: `description?` `ends_at?` `node_id?` `starts_at?` | Change a maintenance window. Every parameter is optional and an omitted or EMPTY one leaves the stored value alone — there is no way to clear a description through this route, which is how it has always behaved. A window belonging to another cluster answers 404 rather than being edited through this one. Naming a node ALSO requires manage:maintenance_window on the cluster that owns it, exactly as the create does — the node's own cluster, not the one in the path — and the node must then also belong to the cluster in the path. |
| DELETE | `/clusters/:cluster_id/maintenance-windows/:id` | `manage:maintenance_window` | — | Delete a maintenance window. Alerts suppressed while it was open are not re-raised. A window belonging to another cluster answers 404. |
| GET | `/ups-devices/:id/maintenance-windows` | `view:ups` and `view:maintenance_window` | query: `limit?` `offset?` | List one UPS's maintenance windows, newest first. While one is open the UPS drops out of the global UPS alert rules, and its own rules hold. Requires global view:ups and global view:maintenance_window. |
| POST | `/ups-devices/:id/maintenance-windows` | `view:ups` and `manage:maintenance_window` | body: `ends_at` `starts_at` `description?` | Open a maintenance window on one UPS, for a battery swap or other work on it. Requires global view:ups and global manage:maintenance_window; recorded in the UPS's History. |
| PUT | `/ups-devices/:id/maintenance-windows/:window_id` | `view:ups` and `manage:maintenance_window` | body: `description?` `ends_at?` `starts_at?` | Change one of a UPS's maintenance windows. Every parameter is optional and an omitted or EMPTY one leaves the stored value alone. A window of another UPS, or a cluster's, answers 404. Requires global view:ups and global manage:maintenance_window. |
| DELETE | `/ups-devices/:id/maintenance-windows/:window_id` | `view:ups` and `manage:maintenance_window` | — | Remove one of a UPS's maintenance windows; its rules are judged again at the next evaluation. A window of another UPS, or a cluster's, answers 404. Requires global view:ups and global manage:maintenance_window. |

<!-- END GENERATED ROUTES: Maintenance Windows -->

### DRS (Distributed Resource Scheduler)

<!-- BEGIN GENERATED ROUTES: DRS -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/drs/config` | `view:drs` | — | Read the cluster's DRS configuration, with Proxmox's own native CRS state alongside it when the cluster has one. |
| PUT | `/clusters/:cluster_id/drs/config` | `manage:drs` | body: `eval_interval_seconds` `imbalance_threshold` `mode` `boot_holdoff_minutes?` `exclude_veeam_workers?` `include_containers?` `weights?` | Write the cluster's DRS configuration. |
| POST | `/clusters/:cluster_id/drs/evaluate` | `manage:drs` | — | Evaluate the cluster now and return the moves DRS would make. In automatic mode it also queues an evaluation for the scheduler leader, which owns the only executor. The answer's held_nodes (node, uptime_seconds, holdoff_seconds) names the nodes left alone because they booted within the hold-off, local_disk_vmids the running VMs left in place because they have local disks, auto_rebalance_off_vmids the guests automatic mode left in place because their HA resource has Auto-Rebalance off, and identity_refused_nodes (node, version, required_version) the nodes no guest moves onto from a node at 9.2.33 or later. |
| GET | `/clusters/:cluster_id/drs/ha-rules` | `view:drs` | — | List Proxmox's own HA rules, rendered in DRS's vocabulary so the two rule sets read side by side: enabled is the rule's own setting, and has_errors that Proxmox finds it infeasible and leaves it out of scheduling, as the HA tab shows. |
| POST | `/clusters/:cluster_id/drs/ha-rules` | `manage:drs` | body: `rule_name` `rule_type` `vm_ids` `enabled?` `node_names?` | Create a Proxmox HA rule from DRS's vocabulary. Requires manage:drs, not manage:ha. Refused with 400 on a cluster older than Proxmox VE 9.0, which has no HA rules. |
| DELETE | `/clusters/:cluster_id/drs/ha-rules/:rule_name` | `manage:drs` | — | Delete a Proxmox HA rule from the DRS page. Requires manage:drs, not manage:ha, and audits whether the rule was really there to remove. |
| GET | `/clusters/:cluster_id/drs/history` | `view:drs` | query: `limit?` | List the moves DRS has proposed or made on this cluster, newest first. |
| GET | `/clusters/:cluster_id/drs/rules` | `view:drs` | — | List the cluster's Nexara-managed DRS rules. |
| POST | `/clusters/:cluster_id/drs/rules` | `manage:drs` | body: `rule_type` `enabled?` `node_names?` `vm_ids?` | Create a Nexara-managed DRS rule keeping guests together, apart, or pinned to nodes. |
| DELETE | `/clusters/:cluster_id/drs/rules/:rule_id` | `manage:drs` | — | Delete a Nexara-managed DRS rule. |

<!-- END GENERATED ROUTES: DRS -->

### Rolling Updates

<!-- BEGIN GENERATED ROUTES: Rolling Updates -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/nodes/:node/packages` | `view:rolling_update` | — | List the apt updates pending on one node, read live from Proxmox. This is what the node-update panel shows before a job is created, which is why it is gated on view:rolling_update rather than view:node. Each entry carries Proxmox's fields, Arch and NotifyStatus (the version Proxmox already sent a notification for) included. |
| GET | `/clusters/:cluster_id/nodes/:node/packages/changelog` | `manage:rolling_update` | query: `name` `version?` | A package's changelog as the node's apt-get changelog prints it, as {changelog}. Proxmox downloads it from the repositories, so it is gated like a refresh (Sys.Modify on the node there). |
| GET | `/clusters/:cluster_id/nodes/:node/packages/changelogs` | `manage:rolling_update` | — | The changelog entries of every pending update on one node, grouped by source package: Proxmox's All Changelogs (apt/update-changelogs), from Proxmox VE 9.2.31 (an older node has no such call). Gated like a package's changelog (Sys.Modify on the node there). Each group has source, packages (package, action, old-version, new-version, arch, automatic), entries (package, version, distributions, urgency, changes, maintainer, date), error and unlisted-version. |
| POST | `/clusters/:cluster_id/nodes/:node/packages/refresh` | `manage:rolling_update` | body: `notify?` `quiet?` | Refresh one node's package lists (apt-get update), Proxmox's Updates › Refresh: a task (aptupdate). Its audit entry is routine, so the Activity feed shows a refresh only when it fails. Proxmox needs Sys.Modify on the node. |
| GET | `/clusters/:cluster_id/nodes/:node/packages/versions` | `view:rolling_update` | — | The installed versions of Proxmox's important packages on one node, with the running kernel (on proxmox-ve) and manager (on pve-manager): Proxmox's Package versions. Each entry carries OldVersion (the installed one) and CurrentState, with RunningKernel on proxmox-ve and ManagerVersion on pve-manager. Proxmox needs Sys.Audit on the node. |
| GET | `/clusters/:cluster_id/rolling-updates` | `view:rolling_update` | query: `limit?` `offset?` | List one cluster's rolling update jobs, newest first. A job that is still holding cluster state after finishing is reported with its terminal status; the cleanup runs in the background. |
| POST | `/clusters/:cluster_id/rolling-updates` | `manage:rolling_update` | body: `nodes` `auto_restore_guests?` `auto_upgrade?` `ceph_noout?` `ceph_wait?` `drain_guests?` `ha_policy?` `notify_channel_id?` `package_excludes?` `parallelism?` `reboot_after_update?` `with_local_disks?` | Create a rolling update job. Refused while another job for the same cluster is pending, running or paused, and while a previous one still holds cluster state it could not release. A DRAINED job migrates each node's guests away before upgrading it; an in-place one (drain_guests=false) leaves them running and skips the HA and capacity pre-flight entirely, because neither has an answer worth acting on when nothing moves. A drained job also needs execute:vm and execute:container, here and at start and resume, as evacuate does. The job carries ceph_wait, ceph_noout, with_local_disks, ceph_present (null until Proxmox answered), ceph_noout_state ("", held, already_set, not_held or released), ceph_noout_reason (why noout is not held, or not cleared yet) and pause_reason (why Nexara paused it itself). |
| GET | `/clusters/:cluster_id/rolling-updates/:id` | `view:rolling_update` | — | Get one rolling update job. A job belonging to another cluster answers 404 rather than being read through this one. |
| POST | `/clusters/:cluster_id/rolling-updates/:id/cancel` | `manage:rolling_update` | — | Cancel a rolling update job and release everything it still holds — the DRS pause, the native CRS pause, Ceph's noout flag when the job set it, and the HA rules disabled for in-flight nodes. Guests already migrated away are NOT migrated back. A job belonging to another cluster answers 404. |
| GET | `/clusters/:cluster_id/rolling-updates/:id/nodes` | `view:rolling_update` | — | List a job's nodes with the step each one has reached and the timestamps behind it. A node waiting for Ceph carries ceph_wait_reason and ceph_wait_started_at. A job belonging to another cluster answers 404. |
| POST | `/clusters/:cluster_id/rolling-updates/:id/nodes/:node_id/confirm-upgrade` | `manage:rolling_update` | — | Confirm that a node awaiting a MANUAL upgrade has been upgraded, so the job moves it on. A node that belongs to a different job answers 400, and a job belonging to another cluster answers 404. A drained job needs execute:vm and execute:container. |
| POST | `/clusters/:cluster_id/rolling-updates/:id/nodes/:node_id/skip` | `manage:rolling_update` | — | Skip a node the job has not started yet. A node that has started may hold drained guests and disabled HA rules, so it answers 400 naming the step it is in; one belonging to a different job answers 400 too, and a job belonging to another cluster answers 404. |
| POST | `/clusters/:cluster_id/rolling-updates/:id/pause` | `manage:rolling_update` | — | Pause a running rolling update job. While it is paused no node is advanced and no new node is started. Work already under way runs to its own end and the node then waits: a drain or a restore stops after the guest it is moving, an automated upgrade already running finishes without its reboot, and a reboot already sent goes ahead. A drain that ends during the pause moves its node on to upgrading (awaiting_upgrade for a manual job), where nothing runs until the resume. Resume carries each node on from where it stopped. Cluster state the job holds — the DRS and CRS pauses, disabled HA rules, Ceph's noout flag — stays held. A job waiting for Ceph longer than 30 minutes pauses itself, with the reason in pause_reason; a resume checks Ceph again. A job belonging to another cluster answers 404. |
| POST | `/clusters/:cluster_id/rolling-updates/:id/resume` | `manage:rolling_update` | — | Resume a paused rolling update job. A job belonging to another cluster answers 404. A drained job needs execute:vm and execute:container. |
| POST | `/clusters/:cluster_id/rolling-updates/:id/start` | `manage:rolling_update` | — | Start a pending rolling update job. Only a job in the pending state can be started, and one belonging to another cluster answers 404. A drained job needs execute:vm and execute:container. |
| POST | `/clusters/:cluster_id/rolling-updates/preflight-ha` | `view:rolling_update` | body: `nodes` `parallelism?` `with_local_disks?` | Report what would block a proposed rolling update: HA and DRS rules that would stop guests leaving a node, and whether the remaining nodes could absorb them. Gated on view rather than manage — it computes an answer and changes nothing — and a check that could not run is reported as an error-severity conflict rather than omitted, so a strict job refuses rather than proceeding on a verdict nobody reached. The ceph object says whether the cluster runs Ceph (status absent, clean, not_clean or unknown) and what is not clean; a Ceph that is not clean or could not be read, and a parallelism above 1 on a Ceph cluster, add warning conflicts with source ceph, which never refuse a strict job or set has_errors. The ceph object also carries reason, pgs_not_clean, pgs_total, osds_up and osds_total. With with_local_disks false, each running VM with local disks on the nodes is a warning conflict with source local_disks. |
| GET | `/clusters/:cluster_id/ssh-credentials` | `manage:ssh_credentials` | — | Read the SSH credential Nexara uses to run upgrades on this cluster's nodes — its username, port and auth type, and whether a private key is stored. The password and the key are never returned. Answers null when none is configured, and 503 when the credentials could not be read. |
| PUT | `/clusters/:cluster_id/ssh-credentials` | `manage:ssh_credentials` | body: `auth_type` `password?` `port?` `private_key?` `username?` | Store or replace the cluster's SSH credential. The password and private key are encrypted at rest and never read back. Password auth requires a password and key auth requires a key; sending neither for the chosen type is refused. |
| DELETE | `/clusters/:cluster_id/ssh-credentials` | `manage:ssh_credentials` | — | Delete the cluster's SSH credential. Automatic upgrades stop working; pinned host keys are kept, because they describe the nodes rather than the credential. |
| GET | `/clusters/:cluster_id/ssh-credentials/configured` | `manage:node` or `manage:rolling_update` or `manage:ssh_credentials` | — | Say whether the cluster has an SSH credential, as {"configured": true\|false} and nothing more, so a caller who may run node maintenance or an automated upgrade can tell whether those will work without reading the credential itself. |
| POST | `/clusters/:cluster_id/ssh-credentials/test` | `manage:ssh_credentials` | body: `node_name` | Test the stored credential against one node, running the trust-on-first-use flow. With no pinned host key it SCANS and returns the fingerprint to confirm, without attempting authentication; with one, it connects and reports a mismatch as a mismatch rather than as a generic failure. Answers 200 with success=false for every outcome the operator has to act on. A login that works answers success=true with root saying whether the account is root, which automated upgrades need and sensor readings do not. |
| GET | `/clusters/:cluster_id/ssh-known-hosts` | `manage:ssh_credentials` | — | List the host keys pinned for this cluster's nodes, with the address, port and fingerprint of each. Manage rather than view: this is the map of what Nexara can reach over SSH. |
| POST | `/clusters/:cluster_id/ssh-known-hosts` | `manage:ssh_credentials` | body: `expected_fingerprint` `node_name` | Pin a node's SSH host key. The key is re-scanned and the fresh fingerprint compared against the one the operator confirmed, which closes the window between the test response and this call: a key that changed in between answers 409 rather than being pinned. |
| DELETE | `/clusters/:cluster_id/ssh-known-hosts/:id` | `manage:ssh_credentials` | — | Remove a pinned host key. The next connection to that node fails closed until it is pinned again. An entry belonging to another cluster is not removed. |

<!-- END GENERATED ROUTES: Rolling Updates -->

### Reports

<!-- BEGIN GENERATED ROUTES: Reports -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| POST | `/reports/generate` | deferred | body: `report_cluster_id` `report_type` `format?` `parameters?` `time_range_hours?` | Generate a report now and store the run. Renders synchronously and is capped at 3 concurrent generations instance-wide, so a fourth caller gets 429. Requires generate:report on the cluster named in the body. |
| GET | `/reports/runs` | `view:report` (filtered) | — | List report runs, newest first. Filtered rather than gated: a run appears only when the caller holds view:report on the cluster it belongs to. |
| GET | `/reports/runs/:id` | deferred | — | Get one report run's metadata and status. Requires view:report on the cluster the run belongs to. |
| DELETE | `/reports/runs/:id` | deferred | — | Delete a report run. Requires manage:report — not view:report — on the cluster the run belongs to: a run is the durable record of a report, and removing one is a management act rather than a viewing one. |
| GET | `/reports/runs/:id/csv` | deferred | — | Download a finished run's CSV as an attachment. Requires view:report on the cluster the run belongs to. |
| POST | `/reports/runs/:id/email` | deferred | body: `channel_id` `recipients?` `with_csv?` | Send a finished run through an email channel — the digest as the body, the stored HTML attached, and the CSV when asked for. Requires generate:report on the cluster the run belongs to: delivering a report is the same act as producing one, and nothing here reads anything the caller could not already download. |
| GET | `/reports/runs/:id/html` | deferred | — | Download a finished run's rendered HTML. Served as a document rather than through the JSON envelope, under a locked-down Content-Security-Policy. Requires view:report on the cluster the run belongs to. |
| GET | `/reports/schedules` | `view:report` (filtered) | — | List report schedules. Filtered rather than gated: a schedule appears only when the caller holds view:report on the cluster it belongs to. |
| POST | `/reports/schedules` | deferred | body: `name` `report_cluster_id` `report_type` `time_range_hours` `email_channel_id?` `email_enabled?` `email_recipients?` `enabled?` `format?` `parameters?` `schedule?` | Create a report schedule. Requires manage:report on the cluster named in the body. |
| GET | `/reports/schedules/:id` | deferred | — | Get one report schedule. Requires view:report on the cluster the schedule belongs to. |
| PUT | `/reports/schedules/:id` | deferred | body: `email_channel_id?` `email_enabled?` `email_recipients?` `enabled?` `format?` `name?` `parameters?` `report_cluster_id?` `report_type?` `schedule?` `time_range_hours?` | Change a report schedule. Every parameter is optional; the ones omitted keep their stored value, and saving the schedule makes the caller the user its runs read under. Requires manage:report on the cluster the schedule belongs to, and additionally on the target cluster when the schedule is being moved. |
| DELETE | `/reports/schedules/:id` | deferred | — | Delete a report schedule. Runs it already produced are kept. Requires manage:report on the cluster the schedule belongs to. |

<!-- END GENERATED ROUTES: Reports -->

Report types: `cluster_digest`, `backup_compliance`, `resource_utilization`, `vm_resource_usage`, `rightsizing`, `capacity_forecast`, `snapshot_inventory`, `patch_status`, `uptime_summary`.

`POST /reports/generate` and the schedule endpoints accept a `parameters` object, also returned on every run and schedule. Every key has a server-side default, so `{}` is the report as documented: `stale_after_hours` (1–8760, default 24 — backup compliance and the digest), `top_n` (1–100, default 10 — VM resource usage), `snapshot_warn_days` (1–3650, default 7 — snapshot inventory and the digest), and `sections` (`{"runs": false}` switches an optional section off). Values outside these ranges are rejected with 400. `rightsizing` covers at most the last 720 hours, the raw readings Nexara keeps; a longer `time_range_hours` is clamped and the run says so.

Every schedule carries `run_as`: the user whose grants its runs read under, stamped with whoever last saved it (`created_by` never changes). Either is null once that account is deleted, here and in every `created_by`. A run refuses to start while the `run_as` user is deactivated or deleted.

### Tasks

<!-- BEGIN GENERATED ROUTES: Tasks -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/nodes/:node_name/tasks` | `view:task` | query: `errors?` `limit?` `since?` `source?` `start?` `statusfilter?` `typefilter?` `until?` `userfilter?` `vmid?` | List a node's tasks as Proxmox keeps them, newest first, filtered and paged on the node: Proxmox's own Task History, which reaches back past what Nexara's task history retains. total counts every task the filters match. Proxmox shows others' tasks only to a token with Sys.Audit on the node. statusfilter is a comma-separated list of ok, warning, error and unknown. |
| GET | `/clusters/:cluster_id/schedules` | `view:schedule` | — | List the cluster's scheduled tasks with their last and next run. last_status follows the last run to the end of the Proxmox task it started: null before the first run, "running" while the scheduler starts a run, "dispatched" while the run's Proxmox task is in progress, then "success" or "failed" by how that task ended — a task that ends with warnings is a success. A run that fails before reaching Proxmox reads "failed" at once. last_error says why the last run failed — Proxmox's exit status when its task failed; Nexara's own note when it could not follow the task to its end, in which case the run reads "failed" although its outcome is unknown; or why the run never reached Proxmox — and why the task was disabled if the scheduler disabled it. last_upid is the last run's Proxmox task, null before it has one. |
| POST | `/clusters/:cluster_id/schedules` | `manage:schedule` | body: `action` `node` `resource_id` `resource_type` `schedule` `enabled?` `params?` | Create a scheduled task on a guest — a recurring snapshot or reboot. The stored next run is computed from the cron expression at creation, so a spec that can never fire is refused here. The task is returned with no last run: last_status is null until it first fires (the listing describes the values it takes). |
| PUT | `/clusters/:cluster_id/schedules/:id` | `manage:schedule` | body: `schedule` `enabled?` `params?` | Update a scheduled task's cron expression, its options and whether it is enabled. The resource it acts on cannot be changed. A new cron expression, or a change to enabled, counts the next run from now; otherwise the stored next run stands. |
| DELETE | `/clusters/:cluster_id/schedules/:id` | `manage:schedule` | — | Delete a scheduled task. |
| GET | `/clusters/:cluster_id/tasks/:upid` | `view:task` | — | Get a Proxmox task's status, with progress parsed out of its log while it runs. 404 when the UPID's node is not one of the cluster's. |
| GET | `/clusters/:cluster_id/tasks/:upid/log` | `view:task` | query: `start?` | Read a Proxmox task's log: at most 5000 lines, from line start+1. 404 when the UPID's node is not one of the cluster's. The log of a realm sync's dry run (auth-realm-sync-test) lists the directory's users, so it also needs manage:access. |
| POST | `/clusters/:cluster_id/tasks/:upid/stop` | `manage:task` | — | Stop a running Proxmox task, as Proxmox's task viewer does: manage:task stops any task running on the cluster, another user's backup and a node's package or Ceph task included. Proxmox lets Nexara's API token stop the tasks it started; any other task needs Sys.Modify on its node for the token, and Proxmox's refusal is answered 403. The stop is audited. 404 when the UPID's node is not one of the cluster's. |
| GET | `/tasks` | `view:task` (filtered) | query: `filter_cluster_id?` `limit?` `offset?` `order?` `sort?` `status?` `vmids?` | List Nexara's task history — every Proxmox task this install dispatched, plus its own DRS and system tasks — with server-side sorting and offset pagination. The status is served from the reconciled row, so a client need not poll Proxmox per entry. A row whose source is filed carries filed_by, the display name (else the email) of who filed it. A task on a Proxmox Backup Server has an empty cluster_id and carries pbs_server_id and pbs_server_name instead; it is listed for view:task on the server's cluster, or instance-wide for a standalone server. |
| POST | `/tasks` | deferred | body: `task_cluster_id` `upid` `description?` `node?` `status?` `task_type?` | Record a Proxmox task Nexara dispatched, so it appears in the activity feed and is reconciled by the collector. Requires manage:task on the cluster named in the body, and the node the UPID names must be one of that cluster's (404 otherwise; 400 for a UPID that names none), running the task: Proxmox is asked, through that cluster's own client, and a task it does not have there is refused with 400, a read that fails with 502. The task is recorded running, of the type Proxmox reports, and once: a UPID already on record — in the audit log or the task archive, of any cluster — is refused with 409. The row is source "filed", the caller as who filed it, started when Proxmox says the task did; whoever ran the task takes the row over. |
| DELETE | `/tasks` | `manage:task` | — | Clear every completed, failed and stopped task older than the retention window, across every cluster. Global manage:task, deliberately: the DELETE is unscoped, so a caller holding the grant on one cluster must not be able to wipe another's history. |
| PUT | `/tasks/:upid` | deferred | body: `exit_status?` `finished_at?` `progress?` `status?` | Update a running task's progress. Requires manage:task on the CLUSTER the recorded task belongs to, which is read from the row rather than supplied. Not a partial update: every field is written on every call, so one left out is cleared rather than kept. Only a task the caller filed (POST, still source filed) is written, 403 for any other, and it stays running: how a task ends is the collector's, read from Proxmox, so a task that has finished is refused with 409, and a status other than running or a finish time with 400. A task that cannot be read is 503, as is a failed read-back of a row that changed under the write. A task on a Proxmox Backup Server is no task here: 404. |

<!-- END GENERATED ROUTES: Tasks -->

### Audit Log

<!-- BEGIN GENERATED ROUTES: Audit Log -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/audit-log` | `view:audit` (filtered) | query: `action?` `end_time?` `filter_cluster_id?` `limit?` `offset?` `resource_type?` `severity?` `source?` `start_time?` `user_id?` `vmids?` | List audit entries under the given filters, with the total counted under the same filters and the same scope — so a caller can tell a full page from a truncated one. |
| GET | `/audit-log/actions` | `view:audit` | — | List the distinct action values present in the audit log, for the filter dropdown. |
| GET | `/audit-log/export` | `view:audit` (filtered) | query: `action?` `end_time?` `filter_cluster_id?` `format?` `limit?` `offset?` `resource_type?` `severity?` `source?` `start_time?` `user_id?` `vmids?` | Export the matching audit entries as JSON, CSV or RFC 5424 syslog, under the same filters and the same scope as the listing. Capped at 10000 rows; the JSON envelope carries the unclipped total, so a truncated export is distinguishable from a complete one. |
| GET | `/audit-log/recent` | `view:audit` (filtered) | — | Return the 50 most recent audit entries the caller may see, plus up to 50 older entries for tasks still running or finished in the last hour, leaving out routine ones (a background job's run nobody needs to hear of, such as a scheduled LDAP sync that changed nothing or a package-list refresh that has not failed), enriched with the server-authoritative status of any task they dispatched. An entry filing a task (task_recorded) carries recorded_task_source, the task's own row's source: filed until whoever ran the task takes the row over (proxmox or nexara), absent when the row is gone. Scoped in SQL rather than trimmed afterwards, so a cluster-scoped caller gets their newest 50 rather than whatever survives of the instance's. |
| GET | `/audit-log/syslog-config` | `manage:audit` | — | Read the stored audit-forwarding configuration, or the defaults — forwarding off, udp, port 514, facility 16 (local0) — when none has been saved. |
| PUT | `/audit-log/syslog-config` | `manage:audit` | body: `enabled?` `facility?` `host?` `port?` `protocol?` `tls_skip_verify?` | Store the audit-forwarding configuration and reconfigure the live forwarder. The change is audited BEFORE the forwarder is reconfigured, so the collector being redirected away from — or switched off — is told so over the outgoing connection. |
| POST | `/audit-log/syslog-test` | `manage:audit` | body: `enabled?` `facility?` `host?` `port?` `protocol?` `tls_skip_verify?` | Probe a forwarding target without storing it. The attempt is audited whether or not it connects: this endpoint opens an outbound connection to a host the caller names and writes to it, so a run of refused ones is how a network would be swept. |
| GET | `/audit-log/users` | `view:audit` | — | List the distinct users present in the audit log, for the filter dropdown. |
| GET | `/clusters/:cluster_id/audit-log` | `view:audit` | query: `action?` `end_time?` `limit?` `offset?` `resource_type?` `severity?` `source?` `start_time?` `user_id?` `vmids?` | List one cluster's audit entries, under the same filters as the instance-wide listing. A ?cluster_id= filter is NOT accepted here: the path already names the cluster the gate authorized, and a second spelling could only disagree with it. A cluster that does not exist is a 404; the entries of a removed cluster are read from the instance-wide listing. |
| GET | `/clusters/:cluster_id/backup-jobs/:job_id/history` | `view:audit` and `view:backup` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one backup job, newest first: created, changed or deleted — in Proxmox too — and run from Nexara, with each run's outcome. The job is the id Proxmox gave it. The runs Proxmox starts on the job's schedule are not here: the task they start names no job, so they are in the History of each guest they back up. The id is taken as the routes that change the job take it (a job made without an id is named by a UUID, which may start with a digit). Only the rows of a job's own actions are read, so an id that is also a guest's VMID or a node's name reads none of that guest's or node's backups. The id backup-job, which a create filed its row under when it could not find which job it made, before creates named their jobs, reads only the rows that name it as job_id: those creates are in no job's History. Requires view:audit and view:backup on the cluster; a task's exit text needs view:task too. A cluster that does not exist is a 404. |
| GET | `/clusters/:cluster_id/guests/:vmid/history` | `view:audit` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one guest, newest first: its power actions, migrations, snapshots, backups, clones, config and HA changes — done in Nexara or in Proxmox — with each task's outcome, and the status changes no task explains, such as a shutdown or crash inside the guest. Starts after the latest create, clone or restore of the VMID, or the destroy of the guest that held it before, so a reused VMID does not inherit the previous guest's history. A backup job that covers several guests, whose Proxmox task names none, is listed for each guest it backed up, with that guest's own outcome and times, once the job has finished. Changes seen in Proxmox that nothing on record explains are entries of kind observed, each listed only to a caller holding its own type's view permission in the cluster; on an audit entry, also_changed lists by object what the changes it explained changed beyond the fields it names, under the same permissions. Requires view:audit, which shows each task's outcome; a task's exit text, tasks recorded only in the task history and backup-job entries need view:task too, and status changes view:vm or view:container. A cluster that does not exist is a 404. |
| GET | `/clusters/:cluster_id/history` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List everything that happened in one cluster, newest first: every action Nexara recorded in it — done in Nexara or in Proxmox — tasks with no audit entry, and its guests' status changes no task explains and parts of backup jobs. A burst of sync failures is one entry, with how many and between when, and one on each side of searched_from when it spans it. Each source is read newest first up to 2,000 entries, or 20,000 narrowed by category or source, a source named counting only its own rows (proxmox's with the Nexara entries that may be their twins). A read in which a source reaches its cap lists only what it is whole for: searched_from gives that point, total counts the entries at or after it, and the same read with end_time set to searched_from lists the stretch before it. Changes seen in Proxmox that nothing on record explains are entries of kind observed, each listed only to a caller holding its own type's view permission in the cluster; on an audit entry, also_changed lists by object what the changes it explained changed beyond the fields it names, under the same permissions. Requires view:audit and view:cluster; a guest's entries need view:vm or view:container by its type, and tasks with no audit entry and backup-job entries view:task. |
| GET | `/clusters/:cluster_id/history/access` | `view:audit` and `view:access` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's Proxmox access control, newest first: users, API tokens, groups and roles created, changed and deleted, and permissions granted and revoked. Requires view:audit and view:access; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/access/groups/:groupid` | `view:audit` and `view:access` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Proxmox group, newest first: its creation, changes and removal, and the permissions granted to it or revoked from it; its members are not listed, a user joining or leaving it is in that user's History. Requires view:audit and view:access; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/access/roles/:roleid` | `view:audit` and `view:access` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Proxmox role, newest first: its creation, changes and removal, and the permissions that grant it or revoke it. Requires view:audit and view:access; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/access/users/:userid` | `view:audit` and `view:access` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Proxmox user, newest first: its creation, changes and removal, its API tokens', and the permissions granted to it or revoked from it directly. Requires view:audit and view:access; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ceph` | `view:audit` and `view:ceph` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's Ceph, newest first: OSDs, pools, monitors, managers, metadata servers and filesystems created, changed and removed, and OSDs marked in or out and started, stopped and restarted — in Nexara or in Proxmox. Requires view:audit and view:ceph; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ceph/monitors/:monitor` | `view:audit` and `view:ceph` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Ceph monitor, newest first: its creation and removal. Requires view:audit and view:ceph; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ceph/osds/:osd_id` | `view:audit` and `view:ceph` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Ceph OSD, newest first: the in, out, start, stop and restart it was ordered and its removal — in Nexara or in Proxmox. An OSD a node created is filed under the device it was made on, so its creation is not listed. Requires view:audit and view:ceph; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ceph/pools/:pool_name` | `view:audit` and `view:ceph` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Ceph pool, newest first: its creation, changes and removal. Requires view:audit and view:ceph; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/certificates` | `view:audit` and `view:certificate` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's certificates, newest first: ACME accounts and plugins created, changed and deleted, each node's ACME settings saved, and certificates ordered, renewed and revoked — in Nexara or in Proxmox. Requires view:audit and view:certificate; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/certificates/accounts/:name` | `view:audit` and `view:certificate` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one ACME account, newest first: its creation, changes and removal. Requires view:audit and view:certificate; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/certificates/nodes/:node` | `view:audit` and `view:certificate` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one node's certificate, newest first: the certificates ordered, renewed and revoked for it — in Nexara or in Proxmox — and the ACME settings saved on it. Requires view:audit and view:certificate; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/certificates/plugins/:plugin_id` | `view:audit` and `view:certificate` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one ACME plugin, newest first: its creation, changes and removal. Requires view:audit and view:certificate; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/drs` | `view:audit` and `view:drs` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's DRS, newest first: its configuration changes and evaluations, its DRS rules created and deleted, and Proxmox's HA rules created, changed and deleted. The moves DRS made are listed by /drs/history. Requires view:audit and view:drs; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/drs/rules/:rule_id` | `view:audit` and `view:drs` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one DRS rule, newest first: its creation and removal. Requires view:audit and view:drs; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/firewall` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's firewall, newest first: its rule set and options, and its aliases, IP sets and security groups with their entries and rules. A template applied to the cluster is a row of the rule set. A guest's and a node's rule sets are theirs, and a template's own History (creation, change, removal and each application) belongs to no cluster. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/firewall/aliases/:name` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one firewall alias, newest first: its creation, changes, renames and removal. Aliases are filed under their lower-case name. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/firewall/groups/:group` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one firewall security group, newest first: its creation and removal, and the rules added to it, changed and removed. Groups are filed under their lower-case name. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/firewall/ipsets/:name` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one firewall IP set, newest first: its creation and removal, and the entries added to it and removed from it. IP sets are filed under their lower-case name. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ha` | `view:audit` and `view:ha` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's HA configuration, newest first: HA resources, groups and rules created, changed and deleted, and HA armed and disarmed. Requires view:audit and view:ha; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ha/groups/:group` | `view:audit` and `view:ha` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one HA group, newest first: its creation, changes and removal. Requires view:audit and view:ha; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ha/resources/:sid` | `view:audit` and `view:ha` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one HA resource, newest first: its creation, changes and removal, and the starts, stops, migrations and relocations the HA manager ordered for its guest (listed to a caller who may open the guest, with view:task for a task recorded only in the task history). Rows an older Nexara filed under a bare VMID are not listed here when the resource is asked for by its vm: or ct: sid; the HA tab's History lists them. Requires view:audit and view:ha; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/ha/rules/:rule` | `view:audit` and `view:ha` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one HA rule, newest first: its creation, changes and removal. Requires view:audit and view:ha; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/mappings` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's USB, PCI and directory resource mappings, newest first: mappings created, changed and deleted. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/mappings/dir/:mapping_id` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one directory mapping, newest first: its creation, changes and removal. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/mappings/pci/:mapping_id` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one PCI mapping, newest first: its creation, changes and removal. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/mappings/usb/:mapping_id` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one USB mapping, newest first: its creation, changes and removal. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/metric-servers` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's metric servers, newest first: servers created, changed and deleted. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/metric-servers/:server_id` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one metric server, newest first: its creation, changes and removal. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's networks, newest first: node interfaces and SDN zones, VNets, subnets, controllers, IPAMs and DNS plugins created, changed and deleted, and the network configuration applied and reverted. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks/controllers/:controller` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one SDN controller, newest first: its creation, changes and removal. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks/dns/:dns` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one SDN DNS plugin, newest first: its creation, changes and removal. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks/interfaces/:node_name/:iface` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one node network interface, newest first: its creation, changes and removal, and the node's network configuration applied and reverted. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks/ipams/:ipam` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one SDN IPAM, newest first: its creation, changes and removal. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks/vnets/:vnet` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one SDN VNet, newest first: its creation, changes and removal, and its subnets'. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks/vnets/:vnet/subnets/:subnet` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one SDN subnet, newest first: its creation, changes and removal. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/networks/zones/:zone` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one SDN zone, newest first: its creation, changes and removal. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/notifications` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's Proxmox notification targets and matchers, newest first: targets and matchers created, changed and deleted, and the tests sent through a target — in Nexara or in Proxmox. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/notifications/matchers/:name` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one notification matcher, newest first: its creation, changes and removal. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/notifications/targets/:name` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one notification target, newest first: its creation, changes, removal and tests. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/options` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's options, newest first: the datacenter options, notes and tags changed — the options named, never their values. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/pools` | `view:audit` and `view:cluster` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's resource pools, newest first: pools created, changed and deleted. A guest moved into or out of a pool is that pool's own History, which needs view:pool. Requires view:audit and view:cluster; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/pools/:pool_id` | `view:audit` and `view:pool` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one resource pool, newest first: its creation, changes and removal, and the guests moved into or out of it from their own pages (a guest's entry needs view:vm or view:container). Requires view:audit and view:pool; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/replication` | `view:audit` and `view:replication` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the cluster's storage replication jobs, newest first: jobs created, changed, deleted and run on demand. Requires view:audit and view:replication; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/history/replication/:job_id` | `view:audit` and `view:replication` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one replication job, newest first: its creation, changes and removal, and the syncs run on demand. Requires view:audit and view:replication; a task's exit text needs view:task too. |
| GET | `/clusters/:cluster_id/nodes/:node_name/history` | `view:audit` and `view:node` | query: `all_time?` `category?` `end_time?` `exclude_category?` `include_guests?` `limit?` `offset?` `source?` `start_time?` | List what happened to one node, newest first: its updates, boots, shutdowns, maintenance and option changes, its network, repository, OSD, storage, firewall-rule and certificate changes, the tasks that ran on it — done in Nexara or in Proxmox — its status changes, and the guests that arrived on it or left it. A guest's task, and any other entry naming a guest but a move, is listed only with include_guests. A status change through unknown that is back within two minutes is not listed. Each source is read newest first up to 20,000 entries, all_time too. A read in which a source reaches its cap lists only what it is whole for: searched_from gives that point, total counts the entries at or after it, and the same read with end_time set to searched_from lists the stretch before it. Changes seen in Proxmox that nothing on record explains are entries of kind observed, each listed only to a caller holding its own type's view permission in the cluster; on an audit entry, also_changed lists by object what the changes it explained changed beyond the fields it names, under the same permissions. Requires view:audit and view:node; a guest's entries need view:vm or view:container by its type, and tasks with no audit entry view:task. |
| GET | `/clusters/:cluster_id/storages/:storage/history` | `view:audit` and `view:storage` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `node?` `offset?` `source?` `start_time?` | List what happened to one storage, newest first: its definition added, changed or removed (in Proxmox too), uploads, downloads and deletes of its content, disks moved onto it or off it, and the backups and restores that name it, with each task's outcome. A storage is its name in its cluster, as Proxmox calls it on every node, so the History outlives Nexara's inventory row for the storage and never mixes in another cluster's storage of the same name. A storage that is not shared is a different storage on every node: node leaves out what ran on another node, and keeps what names none — the storage's configuration. Requires view:audit and view:storage on the cluster; a task's exit text needs view:task too. A cluster that does not exist is a 404. |
| GET | `/clusters/:cluster_id/vm-folders/:folder_id/history` | `view:audit` and `view:vm_folder` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to the guests in one folder and the folders below it, newest first — each guest's History from its own create, clone or restore, as on its own page — and to those folders: their creation, renames and moves, and the guests filed into and out of them. A guest's departure is listed for moves made from this release on. unassigned as the folder lists the guests in no folder. Of more than 500 guests the caller may open it follows the 500 most recently active, and guests gives how many of how many. Each source is read newest first up to 20,000 entries, all_time too; the guests' own entries from where their newest 20,000 of every source begin, so under a source filter searched_from can be later than the named source's entries alone would make it. A read in which a source reaches its cap lists only what it is whole for: searched_from gives that point, total counts the entries at or after it, and the same read with end_time set to searched_from lists the stretch before it. Changes seen in Proxmox that nothing on record explains are entries of kind observed, each listed only to a caller holding its own type's view permission in the cluster; on an audit entry, also_changed lists by object what the changes it explained changed beyond the fields it names, under the same permissions. Requires view:audit and view:vm_folder; a guest is listed only with view:vm or view:container by its type, and tasks with no audit entry and backup-job entries need view:task. |
| GET | `/history/firewall-templates/:id` | `view:audit` and `view:network` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one firewall template, newest first: its creation, changes and removal, and each application to a cluster. A template belongs to Nexara, not to a cluster, so both permissions must be instance-wide. Requires view:audit and view:network; a task's exit text needs view:task too. |
| GET | `/pbs-servers/:pbs_id/history` | `view:audit` and `view:pbs` and `view:backup` | query: `all_time?` `category?` `datastore?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Proxmox Backup Server, newest first: the server added, changed or removed, datastore garbage collections, prunes and snapshot changes, sync and verify jobs run from Nexara — and, in PBS, changed — and the restores from it, with each task's outcome. With datastore, only what names that datastore in the server's rows, and the restores that name both the server and that datastore. Rows are kept across the server's moves between clusters, and read in every cluster. Requires global view:audit, global view:pbs and global view:backup; a task's exit text needs global view:task too. |
| GET | `/ups-devices/:id/history` | `view:audit` and `view:ups` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one UPS, newest first: its power events (on battery, low battery, overload, on bypass, voltage correction, battery to replace, contact lost, no fresh data, a self-test), each command run and variable set on it through Nexara, and each change to what it powers. A power event is an entry of kind power, listed at its start, with its end and readings in details. Requires global view:audit and global view:ups. |
| GET | `/veeam-servers/:id/history` | `view:audit` and `view:veeam` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Veeam Backup & Replication server, newest first: the server added, changed or removed, its connection tested, a platform mapped to a cluster or unmapped, a backup object mapped to a guest or unmapped, and every job started, stopped, enabled or disabled and every run stopped on it. The runs themselves are in the server's run listing. Requires global view:audit and global view:veeam. |
| GET | `/veeam-servers/:id/jobs/:job_id/history` | `view:audit` and `view:veeam` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Veeam job of the server, newest first: started, stopped, put on or taken off its schedule, and its runs stopped. The job is Veeam's own id for it, read within the server in the path: a second server that repeats the id is not this job. The runs themselves are in the server's run listing. Requires global view:audit and global view:veeam. |
| GET | `/veeam-servers/:id/sessions/:session_id/history` | `view:audit` and `view:veeam` | query: `all_time?` `category?` `end_time?` `exclude_category?` `limit?` `offset?` `source?` `start_time?` | List what happened to one Veeam run of the server, newest first: a stop asked for from Nexara, and whether Veeam took it. The run is Veeam's own id for it, read within the server in the path. Requires global view:audit and global view:veeam. |

<!-- END GENERATED ROUTES: Audit Log -->

Both audit routes and `/audit-log/export` share one filter set: `resource_type`, `user_id`, `action`,
`source`, `severity` (`info`, `warning` or `error`, as the audit page marks a row), `start_time`/`end_time`
(RFC 3339), and `vmids` — a comma-separated
list of guest VMIDs, matching the same filter on `/tasks`. `/audit-log` and the export also
take `cluster_id`. `/clusters/:id/audit-log` does not: the path already names
the cluster, so a `?cluster_id=` there is refused with a 400
(`cluster_id: must be sent in the request path, not as a query parameter`)
rather than being overridden.

On both, an entry that recorded a Proxmox task carries that task's outcome as
`task_status` (`running`, `completed` or `failed`) and `task_exit_status`, as
`/audit-log/recent` does; an entry with no task row carries neither.

Each tab's History has the Histories of its objects beneath it, at
`/clusters/:id/history/<tab>/<objects>/<id>`: `ha/resources/:sid`,
`ha/groups/:group`, `ha/rules/:rule`, `pools/:pool_id`, `mappings/usb/:mapping_id`,
`mappings/pci/:mapping_id`, `access/users/:userid`, `access/groups/:groupid`,
`access/roles/:roleid`, `replication/:job_id`, `ceph/osds/:osd_id`,
`ceph/pools/:pool_name`, `ceph/monitors/:monitor`,
`networks/interfaces/:node_name/:iface`, `networks/zones/:zone`,
`networks/vnets/:vnet`, `networks/vnets/:vnet/subnets/:subnet`,
`networks/controllers/:controller`, `networks/ipams/:ipam`, `networks/dns/:dns`,
`firewall/aliases/:name`, `firewall/ipsets/:name`, `firewall/groups/:group`,
`certificates/accounts/:name`, `certificates/plugins/:plugin_id`,
`certificates/nodes/:node`, `metric-servers/:server_id` and `drs/rules/:rule_id`;
and a firewall template's, which belongs to no cluster, at
`/history/firewall-templates/:id` (an instance-wide `view:audit` and
`view:network`). Each takes the guest History's filters — `limit`, `offset`,
`category` (the tab's or object's own kinds of entry), `exclude_category`, `source`,
`start_time`, `end_time` and `all_time` — but unlike a guest's reads only the last 7
days when no `start_time` is given, so a script that wants more must say so. Each is gated on `view:audit` and the view permission of the
page the object is on.

#### Guest identity on an audit entry

Every entry carries `resource_vmid` and `resource_name` describing the guest it
concerns (`0` and `""` when the entry names no guest — a login, a settings
change, a node action).

`resource_vmid` reads a VMID denormalized onto the row **at insert time**,
derived from `details.vmid`, the task's UPID, or the guest the entry pointed at
when it was written. `resource_name` prefers the name recorded in `details` at
the time of the action, falling back to the guest's current name.

This matters because the alternative — resolving the guest through
`resource_id` at read time — silently stops working: Nexara's collector deletes
and re-inserts a guest's inventory row on resync, so the UUID an entry recorded
resolves until it doesn't, and a destroyed guest never resolves at all. Before
v1.10.0 both fields were derived that way and were empty on the large majority
of entries, including every `destroy`. Entries written before the upgrade are
backfilled where the information survives in `details`; the few that recorded
neither a VMID nor a UPID stay empty.

Both fields are also emitted as first-class `vmid` and `resource_name` params in
the RFC 5424 structured data of the syslog forwarder and the `format=syslog`
export, so a SIEM decoder can key a rule on the guest without re-parsing the
`details` JSON. They are appended after `details`, so params an existing decoder
already matches keep their position.

#### Storage and backup identity on an audit entry

An entry about a storage, a Proxmox Backup Server or a backup job names it in
`resource_type` and `resource_id` by an identity that outlives the inventory row
Nexara happens to hold for it:

| Object | `resource_type` | `resource_id` | In `details` |
|--------|-----------------|---------------|--------------|
| Storage | `storage` | the storage's name, as Proxmox calls it on every node | `storage` and `resource_name`, both the name; `node` when the action ran on one node |
| A virtio-win config saved with no storage chosen | `cluster` | the cluster's id | `storage`, empty |
| An upload, copy or URL download run outside Nexara | `node` | the node's name: Proxmox's task names no storage | `node`, `task_type` |
| An LVM, LVM-thin or directory create that adds a storage | `node` | the node's name | `storage`: the storage added, which Proxmox names after the volume |
| PBS server and its datastores | `pbs_server` | the PBS server's id | `datastore` on a datastore action, and on a sync or verify job trigger when the collector has synced that job; `job_id` on a job trigger; `pbs_upid` on the garbage collection or job it started |
| Veeam server | `veeam_server` | the Veeam server's id | |
| Veeam job, Veeam session | `veeam_job`, `veeam_session` | Veeam's own id for it | `veeam_server_id`; a session also `veeam_job_id` |
| Proxmox backup job | `backup` | the id Proxmox gave the job; `backup-job` when Nexara could not tell which job a create made | |

Proxmox answers a backup job's create without the id it gave the job, so Nexara
lists the jobs before and after and takes the one the list gained. It records
`backup-job` instead when the list gained none or several, or a list could not
be read within five seconds; the create itself goes ahead either way.

A disk move records the storage it left as `from_storage` beside the one it
wrote to (`storage`, or `target_storage` when a migration job made the move).
Nexara reads it from the guest's current configuration just before the move,
waiting five seconds at most. When it cannot tell (the read failed or timed out,
or the disk names no storage) a move made through the API records no
`from_storage` and a migration job's records it empty. A restore records the
Proxmox storage the archive was read through as `from_storage`.

Nexara keeps one inventory row per node for a shared storage and drops and
re-creates it when a node is unseen for a few minutes, so an entry that
recorded that row's id stopped resolving at an arbitrary later time.

Nexara never changes who did something, when, or what an entry records. The
v1.17.0 upgrade did re-file the entries it could resolve under the identity
above: a new `resource_type` and `resource_id` (and, for a volume deleted or
backups pruned outside Nexara, the action `delete_content` or `prune_backups`).
An entry so re-filed keeps the type, id and action it was written with in
`details.rekeyed_from`, whose `by` names the migration that did it
(`audit_identity_backfill`); rolling the upgrade back puts those entries back.
Where the object's name left `resource_id` the entry also gains the `details`
keys a new entry carries (`storage`, `datastore`, `resource_name`, `job_id`).
These were re-filed:

- a storage entry keyed by an inventory row id that still existed, or whose
  `details.storage` named the storage;
- a virtio-win config saved with no storage chosen, which was a storage entry
  with an empty name;
- an upload, copy or download run outside Nexara, which was a `storage` entry
  keyed by the node or the file name (now the node's), and a volume deleted or
  backups pruned outside it, which was a `proxmox_task` entry with the action
  `imgdel` or `prunebackups` (now the storage's, as `delete_content` or
  `prune_backups`);
- a PBS datastore action or job trigger, which was a `backup` entry keyed by the
  datastore, the snapshot (`datastore/type/id`) or the job, whose datastore (or
  job) name is held by exactly one PBS server of all of them, a server that
  already existed. The entry's cluster is not compared, since a server moves
  between clusters. A snapshot or prune entry named its datastore in
  `details.store`; the re-filed entry also has `datastore`, and keeps `store`.

What stays unresolved keeps the identity it was written with: a storage's
`update` or `delete` entry whose inventory row id no longer exists and whose
details name no storage; a PBS action that no single server can claim; and a
backup job's `backup_job_created` entry, keyed `backup-job`. Entries from before
the upgrade also have no `from_storage` on a disk move or a restore.

#### Histories of a storage, a backup server and a backup job

The History routes of a storage, a PBS server, a Veeam server, job or run, and a Proxmox backup job, in the table above, each answer one object's timeline, newest first, in the shape of a guest's History: `limit`, `offset`, `category`, `exclude_category`, `source`, `start_time`, `end_time` and `all_time`. With no `start_time` each reads only the last 7 days. All are `GET`, and gated on `view:audit` and the object's own view permission, both on the path's cluster — or instance-wide for a server, whose rows are in any cluster or none.

A run in the Veeam run listing, `GET /veeam-servers/:id/sessions`, names its job as `job_veeam_id`.

#### Entries about another person

An entry whose details name an account other than the one that made it (whom a machine
was shared with, whose 2FA was reset) carries that account's `target_user_email` and
`target_user_display_name`, in the audit log's lists, its JSON export and every History.
They are left out when there is none, or the caller lacks a global `view:user`. The CSV and syslog exports
keep only the id in the details.

#### Entries of a deleted account

Deleting an account does not change its audit entries, nor delete the tasks it started.
An entry keeps its `user_id`, and carries `user_removed: true`, with `user_email` and
`user_display_name` as they were then; `/audit-log/users` lists such an account with
`removed: true`. The CSV and syslog exports write `<name> (deleted)`. Entries of an
account deleted by an earlier release have no `user_id` and no name, except the ones
only the account itself writes (its sign-ins, its refused requests), which name it by
email address again.

#### Entries of a removed cluster

Removing a cluster does not delete or change its audit entries. An entry keeps
the `cluster_id` it was written with, which no cluster has any more, and carries
`cluster_removed: true`. Its `cluster_name` is the name the cluster had when it
was removed (empty when that name was not kept), bare: the web UI writes
"(removed)" beside it from the flag. The CSV and syslog exports have no flag, so
they write `<name> (removed)`, or `(removed cluster)` when no name was kept. Two
removed clusters that shared a name are told apart by `cluster_id`, and a cluster
added again has a new id, so its entries do not join the old ones. Earlier
releases deleted the entries with the cluster.

Such an entry is read like one with no cluster: only by a holder of *global*
`view:audit`, from `/audit-log`, `/audit-log/recent` and the export. The role
assignments scoped to a cluster are deleted when it is removed (and a database
key refuses one that names a cluster that does not exist), so none can reach
these entries; the audit reads also require the cluster to exist, as a second
guard.

#### Linked tasks

Proxmox runs some actions as more than one task, and every one has its entry.
The collector records which belong together, as keys in an entry's `details`:
`ha_worker_upid` on an HA request's entry (`hastart`, `hastop`, `hamigrate`,
`harelocate`) names the task that did the work; that task's entry carries
`ha_request_upid`, and `ha_requested_by` when the request was made in Proxmox;
a live migration's start on its target node carries `migration_upid`, and the
migration's entry `target_start_upid`. An entry is listed whether or not it has
any of them.

#### Export

`GET /audit-log/export?format=json|csv|syslog` returns a downloadable file,
capped at 10 000 rows. The JSON form uses the standard list envelope, so
`total > items.length` tells you the export hit that cap — narrow the time range
and re-run. The CSV and syslog forms are line-based and carry no such marker.

### RBAC

<!-- BEGIN GENERATED ROUTES: Roles & Permissions -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/rbac/me/permissions` | self-service | — | Report the CALLER's own flattened permissions and role assignments. The SPA reads it to decide what to render, so it answers every authenticated caller. Answers permissions, roles and global_permissions, the ones held on the whole install. |
| GET | `/rbac/permissions` | `view:role` | — | List every permission the instance knows, so a client can build a role editor from the catalogue rather than from a hardcoded list that dates. |
| GET | `/rbac/roles` | `view:role` | — | List Nexara's roles. The permissions inside each one are returned by the per-role read, not here. |
| POST | `/rbac/roles` | `manage:role` | body: `name` `description?` `permission_ids?` | Create a custom Nexara role. Omitting permission_ids creates a role that grants nothing, which is the normal shape while it is still being assembled. |
| GET | `/rbac/roles/:id` | `view:role` | — | Get one role together with the permissions it carries. |
| PUT | `/rbac/roles/:id` | `manage:role` | body: `description?` `name?` `permission_ids?` | Change a custom role. Every field is optional and an omitted one is left alone; sending permission_ids as an EMPTY array strips every permission from the role. Built-in roles are refused. |
| DELETE | `/rbac/roles/:id` | `manage:role` | — | Delete a custom role. Built-in roles are refused, and every user holding the role has their cached permissions invalidated first. 409 role_in_use, with nothing deleted, while an LDAP or OIDC config names it as its default role, with details.used_by listing each config's kind (ldap or oidc) and name. |
| GET | `/rbac/users/:user_id/roles` | `view:role` | — | List the roles assigned to one user, with the scope each assignment applies at. |
| POST | `/rbac/users/:user_id/roles` | `manage:role` | body: `role_id` `acknowledge_portal_account?` `scope_id?` `scope_type?` | Assign a role to a user, instance-wide or on one cluster. A cluster-scoped assignment needs scope_id, which must name an existing cluster (400 otherwise); it is deleted with that cluster. The system account cannot be assigned roles. An account that owns or was added to machines in the self-service portal and holds no role yet is refused with 422 portal_account_ack_required (details.portal_machines and details.acknowledge_field), because a role gives that customer the admin side; resend with acknowledge_portal_account to proceed. |
| DELETE | `/rbac/users/:user_id/roles/:id` | `manage:role` | — | Revoke one role assignment. The assignment id is the row's own id, not the role's, so revoking a cluster-scoped grant leaves an instance-wide one in place. |

<!-- END GENERATED ROUTES: Roles & Permissions -->

### Users

<!-- BEGIN GENERATED ROUTES: User Management -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/admin/api-keys` | `manage:user` | — | List every API key on the instance with its owner. Gated on manage:user rather than manage:api_key: minting your own keys must not let you enumerate everyone else's. |
| DELETE | `/admin/api-keys/:id` | `manage:user` | — | Revoke any user's API key. The audit row records the owner and the key's name, never its secret. |
| DELETE | `/oidc/links` | `manage:user` | — | Reset the provider link of EVERY single sign-on account at once, for after an OIDC configuration's issuer has moved (an account stays bound to the issuer it linked under, so each is refused until reset). Each account's next SSO sign-in links again by address, when the provider says it verified the address (email_verified), and every session of each account ends at once, the caller's own included when they sign in by SSO. Answers {"reset": \<accounts cleared\>}. One transaction, one audit row (oidc_links_reset); an answer that says the reset could not be confirmed may have taken effect, and repeating it is safe. |
| POST | `/service-users` | `manage:user` | body: `name` `display_name?` `rbac_role?` | Create a service user: an account for a program, with no password, no second factor and no way to sign in, which calls the API with keys made for it (POST /service-users/:id/api-keys). It is listed, edited, deactivated and deleted as any account under /users, where its auth_source is service and its email is its name. Give it roles beyond Viewer with POST /rbac/users/:user_id/roles. 409 when an account has the name. Audited as service_user_created. |
| GET | `/service-users/:id/api-keys` | `manage:user` | — | List a service user's API keys, as GET /api-keys lists the caller's own. 404 for any other account. DELETE /admin/api-keys/:id revokes one. |
| POST | `/service-users/:id/api-keys` | deferred, interactive session only | body: `name` `expires_in?` | Create an API key for a service user, which acts with the service user's roles. The secret is returned ONCE. Requires manage:user, and manage:role in addition when the service user holds a role other than Viewer. 404 for any other account: nobody can create a key that acts as a person but that person. A caller authenticated by an API key is refused. Audited as api_key_created, naming the owner and the key. |
| GET | `/users` | `view:user` | — | List Nexara's user accounts with their RBAC role names, auth source and 2FA enrollment. Each user also carries roles, its global RBAC role names. sso_linked says whether an SSO account is bound to its provider identity, and directory_linked whether a directory account is bound to its directory entry; neither identity is returned. A service user (auth_source service) carries api_key_count, its keys that work now, and api_key_last_used_at. All four are sent only to a caller with manage:user. |
| GET | `/users/:id` | `view:user` | — | Get one Nexara user account, with roles (its global RBAC role names) as the listing answers them. PUT answers the same shape. |
| PUT | `/users/:id` | deferred | body: `display_name?` `email?` `is_active?` `role?` | Change a Nexara user account. Requires manage:user; changing `role` requires manage:role IN ADDITION. Every field is optional and an omitted one is left alone. A caller cannot change their own role or their own active status, the system account cannot be edited, and deactivating an account ends every one of its sessions at once, so none of its refresh tokens works afterwards; an access token it was already issued is refused at its next request, except on the owner's remedies (sign out everywhere, end a session, change the password), which admit an ended session. The deactivation and the end of the account's sessions are one transaction: when the sessions cannot be ended the account stays active and the answer (503, or 500) says it was NOT changed; an answer that says the change could not be confirmed means it may have taken effect, and repeating it is safe. Only the fields in the request are written, so an edit never undoes another edit's change to a field it did not mention. `email` changes a local account's sign-in address and where its password links go. 422 not_local for a directory or single sign-on account, 422 service_user for a service user, 422 invalid_email (a plain ASCII address is needed), 409 email_taken (any account, ignoring case). Changing another account's needs manage:role as well when it holds any role assignment or the admin tier; and for a portal account (on an active portal machine, or invited and without a password yet) global manage:portal, plus view, execute, console, manage and delete on the kind of each of its machines at that cluster (403 otherwise). The address, the spending of every unused set-password and reset link and the end of every session of the account (the caller's too, for their own) are one transaction with the other fields; an API key cannot change its own owner's; the password and 2FA stay. invite_needed is true when the account has no password yet: send it a new invite. An unchanged address is not a change. Audited as user_email_changed, with the old and new address. |
| DELETE | `/users/:id` | `manage:user` | query: `detach_machines?` | Delete a Nexara user account. A caller cannot delete their own account, and the system account cannot be deleted. An account that owns active portal machines answers 422 owns_machines: details.machines lists those in clusters where the caller holds manage:portal and may view the guest's kind, details.hidden says it owns others, and details.confirm, given only when it owns no others, is the detach_machines value that deletes it. That delete detaches the machines (everyone on them loses portal access; the records and their history stay) and deletes the account in one transaction, each detach audited as portal_machine_detached with reason owner_deleted. Sent while the account owns other machines than the refusal listed, or one the caller cannot see or manage, it changes nothing and answers the refusal again with what the account owns now (409 when the machines changed during the delete and it owns none by then: send it again); an account that owns none by then is simply deleted. Either way the account leaves the portal machines it is a member of, each audited as portal_person_removed with reason account_deleted. 404 when the account is gone. |
| DELETE | `/users/:id/directory-link` | `manage:user` | — | Reset a directory (LDAP) account's link to its directory entry: the stored entry identifier (entryUUID or objectGUID) is cleared, so the account's next sign-in or sync binds it again to whichever entry presents its address, and every session of the account ends at once (an access token already issued is refused at its next request, except on the owner's remedies, which admit an ended session). 400 when the account has no link (a local or SSO account never has one). A caller cannot reset their own (403). The reset and the end of the sessions are one transaction: an answer that says the link was NOT reset changed nothing; one that says it could not be confirmed may have taken effect, and repeating it is safe. Audited as user_directory_link_reset. |
| DELETE | `/users/:id/sso-link` | `manage:user` | — | Reset a single sign-on account's link to its identity provider: the stored issuer and subject are cleared, so the account's next SSO sign-in links again to whichever identity presents its address, when the provider says it verified that address (email_verified), and every session of the account ends at once (an access token already issued is refused at its next request, except on the owner's remedies, which admit an ended session). 400 when the account has no link (a local or LDAP account never has one). A caller cannot reset their own (403). The reset and the end of the sessions are one transaction: an answer that says the link was NOT reset changed nothing; one that says it could not be confirmed may have taken effect, and repeating it is safe. Audited as user_sso_link_reset. |

<!-- END GENERATED ROUTES: User Management -->

### Settings

<!-- BEGIN GENERATED ROUTES: Settings -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/changelog` | public | — | Return the cached release notes parsed from this project's public GitHub releases feed. Always answers 200 with a possibly-empty list: the popup no-ops on empty data, so a caller never has to tell "no releases yet" from "GitHub is unreachable". |
| GET | `/search` | `view:cluster` (filtered) | query: `q?` | Search guests, nodes, storage pools and clusters by name, and guests by VMID and by their whole uid (Proxmox VE 9.3, in any case, never a part of one) as well; and, for a holder of global view:ups, UPS devices (type ups) by name, description, model or NUT server, a row naming its server and no cluster (cluster_id and cluster_name empty). A guest row's status is its power state (with run_state for a running VM's halted QEMU state) and a node row's online, offline or unknown, both as last collected. A term shorter than two characters returns an empty list rather than everything, and the result set stops at roughly 100 entries. |
| GET | `/settings` | — | not declared | Get application settings (?scope=global, the default, or user); global keys owned by a dedicated endpoint are omitted; an account holding no permission at all gets an empty list for the global scope |
| GET | `/settings/:key` | — | not declared | Get a single setting (?scope=user, the default, or global); global keys owned by a dedicated endpoint are rejected; an account holding no permission at all gets 404 for the global scope |
| PUT | `/settings/:key` | `manage:settings` | not declared | Create or update a setting, in the scope the body's scope names (user when it names none); global-scope writes require manage:settings, user-scope writes affect only the caller, global keys owned by a dedicated endpoint are rejected |
| DELETE | `/settings/:key` | deferred | query: `scope?` | Delete a setting. A shared-scope delete requires manage:settings; a user-scope one affects only the caller's own row and requires none. Keys owned by a dedicated endpoint are refused under a shared scope. Answers 204 whether or not a row existed — the DELETE is unconditional — and records the attempt either way. |
| GET | `/settings/branding` | — | not declared | Read the instance's branding: every global setting whose key starts with branding., as one object keyed by setting. Any signed-in caller may read it |
| POST | `/settings/branding/favicon` | `manage:settings` | — | Upload the instance favicon, as a multipart form field named "favicon". At most 512 KB, .ico, .png or .svg, and validated and served under the same rules as the logo. |
| GET | `/settings/branding/favicon-file` | — | not declared | Serve the uploaded favicon; 404 when none has been uploaded. It is sent with X-Content-Type-Options: nosniff and a Content-Security-Policy that runs no script, and an SVG as an attachment, so opening its URL downloads it |
| POST | `/settings/branding/logo` | `manage:settings` | — | Upload the instance logo, as a multipart form field named "logo". At most 2 MB, and the bytes are decoded to confirm they really are the image the extension claims — the stored file is then served with a default-src 'none' CSP, so an SVG that slipped past cannot execute. |
| GET | `/settings/branding/logo-file` | — | not declared | Serve the uploaded logo; 404 when none has been uploaded. It is sent with X-Content-Type-Options: nosniff and a Content-Security-Policy that runs no script, and an SVG as an attachment, so opening its URL downloads it |
| GET | `/trusted-cas` | `manage:settings` and `manage:user` | — | List the imported CA certificates, which Nexara trusts beside the system's own on every TLS connection it opens. is_ca is false for a server's self-signed certificate, which vouches for that server alone. |
| POST | `/trusted-cas` | `manage:settings` and `manage:user` | body: `certificates` | Import CA certificates. All of the text is taken or none of it: a private key, an expired or version 1 certificate, or one a CA issued to a server answers 400 naming the problem. New connections trust them at once, and those of other Nexara replicas within a minute. items holds the ones added, already_trusted counts the ones that were there; 201 when any was added, else 200. |
| DELETE | `/trusted-cas/:id` | `manage:settings` and `manage:user` | — | Stop trusting an imported CA certificate. New connections to a server whose certificate it issued fail, unless a pinned fingerprint vouches for the server; an open console lasts until it closes. |
| GET | `/version` | public | — | Report the running build: version, the string git describe produced at build time, commit, build_time and go_version, the Go toolchain. Nothing about the install or its clusters is in the response. |

<!-- END GENERATED ROUTES: Settings -->

### Downloads

A download too large to hold in memory is streamed. The feature's own route (a POST, not idempotent) mints a one-use ticket and answers `{ticket, expires_in}`, good for 60 seconds, and sets an HttpOnly cookie that only the minting browser holds. The browser then opens `/api/v1/downloads/<ticket>` and saves the stream to disk; an API-key client sends the cookie back (`curl -c` and `-b`). The redeem checks the cookie, that the minting session is still live and that every permission the mint checked is still granted.

<!-- BEGIN GENERATED ROUTES: Downloads -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/downloads/:ticket` | public | — | Stream the file a download ticket was minted for, once. A feature's own route mints the ticket (answered as {ticket, expires_in}, good for 60 seconds) and sets a cookie only the minting browser holds; this route needs both, then checks again that the minter's session is live and that every permission the mint checked is still granted. The answer is an attachment, streamed and never held whole. A second redeem, an expired ticket and a ticket whose cookie does not match are refused (404, 404, 403). |

<!-- END GENERATED ROUTES: Downloads -->

### Support

**Admin > Logs** in the UI. The bundle is streamed as it is built: a connection that ends before the zip does is a failed download, not a short one.

<!-- BEGIN GENERATED ROUTES: Support -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/support/bundle` | `manage:settings` and `view:audit` and `view:task` and `view:cluster` and `view:node` and `view:pbs` and `view:veeam` and `view:ups` | query: `access_log?` `range?` | Download a zip for a support request: about.txt (the version, and what is in the zip), nexara.log (the server log), access.log when asked for, failed-tasks.json, connections.json (each cluster, PBS server and Redis checked on the spot, within 8 seconds, and what Nexara last saw of the rest) and settings.json. Passwords, tokens and keys are masked; names, email and IP addresses, and URLs are not. It holds what these permissions show in the rest of Nexara, so it needs all of them, install-wide. Audited. |
| POST | `/support/bundle` | `manage:settings` and `view:audit` and `view:task` and `view:cluster` and `view:node` and `view:pbs` and `view:veeam` and `view:ups` | body: `access_log?` `range?` | Start the download of a support bundle, as GET builds it, in a browser: answered as {ticket, expires_in} for GET /downloads/{ticket}, which streams it to disk however large it is. Needs Redis. |
| GET | `/support/logs` | `manage:settings` | — | Report what Nexara keeps of its own logs in files on its data volume, for the server log and the access log each: size_bytes, since (when the oldest file was begun, null when there is none) and problem (why it is not being written, empty while it is). retention_seconds is LOG_RETENTION, 0 when every line is kept; kept is false when it says to keep no files; nearly_full says that the volume is, so the oldest files are removed. level is LOG_LEVEL, and verbose_until when verbose logging ends, null while it is off. |
| POST | `/support/ui-crashes` | self-service | body: `error` `page` `component_stack?` `stack?` | Note a crash of the web UI in the server log, with the caller's account and browser: only the browser knows of it. The web UI calls this for whoever is signed in. The line stays in this Nexara's log; nothing is sent on. At most 20 an hour per account. |
| PUT | `/support/verbose-logging` | `manage:settings` | body: `duration` | Turn on verbose logging for a while, without a restart: Nexara logs as with LOG_LEVEL=debug until verbose_until, which it answers, and then as before. Turning it on again sets a new end. Every replica follows within a minute. Audited. |
| DELETE | `/support/verbose-logging` | `manage:settings` | — | Turn off verbose logging before its time. Every replica follows within a minute. Audited. |

<!-- END GENERATED ROUTES: Support -->

### API Keys

<!-- BEGIN GENERATED ROUTES: API Keys -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/api-keys` | `manage:api_key` | — | List the caller's own API keys. Secrets are never returned; each row carries its prefix, its expiry and when it was last used. |
| POST | `/api-keys` | `manage:api_key`, interactive session only | body: `name` `expires_in?` | Mint an API key for the caller. The secret is returned ONCE and is never retrievable again — only its 12-character prefix is stored in clear. A caller authenticated BY an API key is refused, so a stolen key cannot mint more of itself. |
| DELETE | `/api-keys` | `manage:api_key` | — | Revoke every API key the caller owns at once. |
| DELETE | `/api-keys/:id` | `manage:api_key` | — | Revoke one of the caller's own API keys. Another user's key answers 403. |

<!-- END GENERATED ROUTES: API Keys -->

### Favorites

<!-- BEGIN GENERATED ROUTES: Favorites -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/favorites` | `view:cluster` (filtered) | — | List the caller's own starred clusters, nodes and guests across every cluster, each resolved to what the sidebar needs to draw and navigate to it. Each resource type is filtered against its own grant — view:cluster for a cluster, view:node for a node, view:vm for a guest — so a favorite the caller may no longer see is dropped from the listing but kept in the table, and restoring the grant restores the shortcut. |
| POST | `/favorites` | deferred | body: `favorite_cluster_id` `resource_type` `ref?` | Star a cluster, node or guest for the caller. Requires view on the target's own resource type in its cluster — view:cluster, view:node or view:vm, chosen by resource_type — and the target has to exist, which is also what bounds the table: every row then costs a distinct real resource the caller can already see. 404 when the target does not exist, 400 past 200 favorites. |
| DELETE | `/favorites` | self-service | query: `favorite_cluster_id` `resource_type` `ref?` | Unstar one of the caller's own favorites. Idempotent — removing one that is not there succeeds, which is what a star toggle wants when two clicks race. The target is named by query parameters rather than by a path, so a node name never has to survive URL path segmentation. |

<!-- END GENERATED ROUTES: Favorites -->

### Portal

The self-service portal's own routes, for an account that holds no staff permission.
Every answer names only what a portal user may see: never a node, cluster, VMID,
storage, pool, tag, HA state or task id. Every route here takes an interactive sign-in
session only (an API key gets `403`), and, except `GET /portal/me`, answers `404` while the portal is off. How a
customer uses it is in the [Administration Guide](admin-guide.md#self-service-portal).

<!-- BEGIN GENERATED ROUTES: Portal -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/portal/machines` | self-service | — | The machines the caller owns or was added to, with their name, kind, state, whether it is suspended and the caller's permissions, and each available machine's latest usage (cpu, memory and disk and network rates, null when there is no reading from the last 5 minutes). gone is the failed restore that removed the machine, {state, started_at, backup_time, outcome, attention, provider_told}, until the provider has dealt with it, else null. 404 while the portal is off. Never names a node, cluster, VMID or storage. An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id` | portal machine.read | — | One machine the caller owns or was added to: its status, the caller's permissions, the snapshot limit, its size and uptime while the machine is available, its latest usage (null when there is no reading from the last 5 minutes) and the last hour of cpu and memory history, oldest first, at most 120 points (empty while the machine is not available). A caller with no part in the machine, a detached record and a portal that is off all answer the same 404. An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id/activity` | portal activity.read | query: `before?` `limit?` | What was done to the machine, newest first: power actions, console opens, snapshots, password resets and people changes, and a run-state change nothing recorded explains (actor system). Each item is {time, action, outcome ok\|failed\|running, actor you\|member\|provider\|system, actor_email (a member's), subject (a snapshot name or a person's address)}. It starts at the later of the guest's creation and the current owner's tenure, so a new owner never sees the previous owner's. next_before is the opaque cursor for the next page, or null. Actor: you or member (an address) for what was done through the portal, provider for everything staff or Proxmox did, system for a change nothing explains. An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id/addresses` | portal machine.read | — | The machine's addresses, per interface (ipv4 and ipv6, loopback and link-local left out): a VM's from its guest agent, a container's from its own interfaces, read within 5 seconds. Answers available false with the reason agent_not_running (a running VM whose agent does not answer) or unavailable (the machine is not running, or the read failed). One guest-agent call, shared and kept 20 seconds per machine, and its answer is capped. Limited per user (its own bucket). An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id/backup-schedule` | portal backup.read | — | The machine's backup schedule: schedule (off, daily or weekly), weekday (0 is Sunday) and hour, both UTC, the minute Nexara picked for this machine, and next_at (null when off). An interactive session only: an API key gets 403. |
| PUT | `/portal/machines/:machine_id/backup-schedule` | portal backup.create | body: `schedule` `hour?` `weekday?` | Set the machine's backup schedule: off, daily at hour, or weekly on weekday at hour (UTC; the minute is Nexara's). Answers the schedule as the GET does. A schedule turned on for a machine whose provider offers no backups, or whose guest is on a node the target is not enabled on, answers 409 backups_off; one for a container Proxmox can't snapshot, running or not, 409 no_live_backups, and 409 backups_unavailable_now when that can't be read. A run that cannot start (a backup or restore running, the cluster busy) waits, and one missed by more than six hours is skipped. An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id/backups` | portal backup.read | — | The machine's own backups that can be offered for a restore, newest first, at most 100: each an opaque id, its time, its size in bytes and a status, available, unavailable (its last verification failed) or deleting (a delete under way: it offers neither Restore nor Delete), and its origin: you, member, schedule or provider (a backup is marked as made in the portal only while Nexara's record of it holds). Only backups on the storages staff offer, taken after this owner's tenure began and read as this machine's own are listed; a backup not read yet is only counted in checking_count. restores_left_today is the machine's restores left in the day (its limit less those that reached running in the last 24 hours) and restore the open restore, else the latest, as {state, started_at, backup_time, outcome, attention, provider_told}, or null (attention is true while the machine waits for its provider: power, Check and Restore then answer 409 needs_provider; provider_told is true only once a notice of it reached staff). own_backups is {available, held, count, limit, left_today, running}: whether Back up now and the schedule can be used, whether staff hold the machine after a restore (backups and deletes then wait, even when the restore may be retried), the backups made in the portal, the limit kept, the Back up now requests left today, the open backup as {started_at, scheduled} or null and last_failure, {at, scheduled} when the newest backup failed, else null. Made from what Nexara already holds: no Proxmox call. A machine whose identity is not known answers no backups and unavailable "ask_provider". Limited per user (its own bucket). An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/backups` | portal backup.create | body: `accept_stopped?` | Back up the machine now, to the storage the provider chose for it. A snapshot-mode backup: the machine keeps running. A container that is off, when Proxmox can't snapshot it or that can't be read, is backed up in stop mode: starting it before its backup has run shuts it down until the backup is done. So that is asked first: 409 stopped_backup, with nothing begun, unless the body sends accept_stopped true. When the machine already holds its limit of backups made in the portal, the oldest one made there is replaced once this one has finished; the provider's own backups are never touched. Answers 202 {backup: {id, state, started_at}} (state running, or starting while Nexara confirms Proxmox took it). Refusals: 409 backups_off (the provider offers none for this machine), backup_running, restore_running, machine_busy, needs_provider (a failed restore waits for the provider), stop_first (a running container Proxmox can't snapshot), stopped_backup, backups_unavailable_now, machine_suspended or machine_unavailable; 429 too_many_backups (the machine's Back up now requests of the day) or backups_busy (the cluster's backups running at once); 503 check_failed. An interactive session only: an API key gets 403. |
| DELETE | `/portal/machines/:machine_id/backups/:backup_id` | portal backup.delete | — | Delete a backup made in the portal: the backup the list shows under this id, only when it was made there (otherwise 409 not_portal_backup) and the provider has not protected it (409 backup_protected). Answers 202 {state: "deleting"}; the backup is marked deleting in the list until it is gone. Other refusals: 404 backup_not_found; 409 backup_deleting, backup_running (the backup was made a moment ago and is not settled yet), restore_running, needs_provider, backups_unavailable_now; 503 check_failed. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/backups/:backup_id/check` | portal backup.restore | — | Check, without restoring, whether the backup can be restored over the machine now: the machine must be stopped and not locked, and nothing may differ from the backup in its settings, disks (CD-ROM drives apart), storages, snapshots or HA. A container must also have every volume in the backup, all of them on one storage, and no unused volume, bind or device mount, or raw lxc line. Reads the machine live and the backup's facts Nexara holds. Answers 200 {ok: true, snapshots} (snapshots is how many of the machine's own snapshots a restore deletes) or one of the refusals: 404 backup_not_found (not one of this machine's listed backups now); 409 machine_running, machine_busy (also while a backup of the machine is open), restore_running, backup_deleting (the chosen backup is being deleted), changed_since_backup (the provider changed the machine since the backup), provider_snapshots, needs_provider (a case only the provider can restore, or restores are off for the machine), unavailable_now, backup_unavailable, machine_suspended or machine_unavailable; 429 too_many_restores (the machine's restores a day) or restores_busy (another restore of the owner's, or the cluster's cap); 503 check_failed (something could not be read). An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/backups/:backup_id/restore` | portal backup.restore | body: `confirm_name` | Restore the backup over the machine, replacing everything on it: the checks of Check, fresh, then the restore, which Nexara does not follow with a start. The body's confirm_name must be the machine's name as the portal shows it (trimmed, case-sensitive), or the word restore for a machine with no name of its own: otherwise 422 confirm_mismatch. Answers 202 {restore: {id, state, backup_time}}; the machine shows the restore until it ends. Refusals: 404 backup_not_found (not one of this machine's listed backups now); 409 machine_running, machine_busy (also while a backup of the machine is open), restore_running, backup_deleting (the chosen backup is being deleted), changed_since_backup (the provider changed the machine since the backup), provider_snapshots, needs_provider (a case only the provider can restore, or restores are off for the machine), unavailable_now, backup_unavailable, machine_suspended or machine_unavailable; 429 too_many_restores (the machine's restores a day) or restores_busy (another restore of the owner's, or the cluster's cap); 503 check_failed (something could not be read). An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/console-token` | portal control.console, interactive session only | — | Mint a 60-second token for the machine's graphical console, and the ws_path to open it on: /ws/vnc?portal_machine_id=\<id\>, with the token as the nexara.token.\<jwt\> subprotocol. The token names the machine and its console type only, never a cluster, node or VMID; the server resolves the guest when the console opens. The console closes with 3003 when the person's access to the machine ends and with 3000 when the session does. 409 machine_suspended or machine_unavailable for a machine that is. Only an interactive session may mint one. |
| DELETE | `/portal/machines/:machine_id/membership` | portal machine.read | — | Leave the machine: the caller's own access and open consoles end. Answers 204. The owner cannot leave (409 is_owner). A read, so it works while the machine is suspended. An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id/password` | portal settings.password | — | How a password reset would work now: agent (the machine is running and its guest agent answers) or none, with reason not_running or no_agent; and os, windows, linux or other, from the OS the guest agent reported or else the VM's Proxmox OS type (the form offers Administrator on windows, root otherwise). A VM only: 409 not_supported for a container. Pings the guest agent for up to 5 seconds; a ping that fails in any other way (a timeout, a node error) is 503 unavailable, not none. Limited per user. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/password` | portal settings.password | body: `password` `username` | Set a guest user's password. The password is write-only: it is never answered, audited or logged. Answers 200 {"method": "agent"}. 422 invalid_username (1 to 32 of letters, digits, dot, dash, underscore, not starting with a dash) or invalid_password (5 to 1024 characters, no control characters, U+2028 and U+2029 included), or password_refused (the guest turned it down: an unknown user, a password its rules reject, or another failure inside it); 409 not_supported (a container), not_running (the machine is not running) or agent_unavailable (no guest agent answers); 503 unavailable (the agent could not be asked); 429 too_many_resets (5 attempts an hour per machine, failed ones counted); 502 password_failed. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/power/restart` | portal control.restart | body: `hard?` | Reboot the machine, or reset it when hard is true (a VM only: 409 not_supported for a container). 409 already_stopped when it is stopped. Refused before any action is sent (a refusal on the machine's state is first checked against its node, so a request right after another is not refused on a stale state): 409 machine_busy (a Proxmox lock is held, a power task of the machine is still running, or the machine is between states), machine_paused (it is paused: start it, or switch it off), not_supported (a template), machine_suspended or machine_unavailable; 502 power_failed when Proxmox does not take the request. Answers 202 {"status": "requested"} and nothing else: the state changes when the machine does, so read the machine again. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/power/start` | portal control.start | body: `fresh?` | Start the machine; a paused machine resumes, and so does a suspended container unless fresh is true. 409 already_running when it runs. Refused before any action is sent (a refusal on the machine's state is first checked against its node, so a request right after another is not refused on a stale state): 409 machine_busy (a Proxmox lock is held, a power task of the machine is still running, or the machine is between states), machine_paused (it is paused: start it, or switch it off), not_supported (a template), machine_suspended or machine_unavailable; 502 power_failed when Proxmox does not take the request. Answers 202 {"status": "requested"} and nothing else: the state changes when the machine does, so read the machine again. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/power/stop` | portal control.stop | body: `force?` | Shut the machine down, or switch it off when force is true. 409 already_stopped when it is stopped. Refused before any action is sent (a refusal on the machine's state is first checked against its node, so a request right after another is not refused on a stale state): 409 machine_busy (a Proxmox lock is held, a power task of the machine is still running, or the machine is between states), machine_paused (it is paused: start it, or switch it off), not_supported (a template), machine_suspended or machine_unavailable; 502 power_failed when Proxmox does not take the request. Answers 202 {"status": "requested"} and nothing else: the state changes when the machine does, so read the machine again. An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id/snapshots` | portal snapshot.read | — | The machine's snapshots, newest first, read live: supported, the limit, how many of it the portal's snapshots use (those present plus pending ones), whether a snapshot with memory is allowed, and each snapshot's name, description, time, memory, source (portal or provider), who took it (you, an address, or null), whether it is still pending and whether the caller may delete it or roll back to it. A snapshot from before the owner's tenure began (or with no time) is shown as the provider's, cannot be acted on and does not count toward used. A machine that cannot snapshot answers supported false and no items. Limited per user (its own bucket). An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/snapshots` | portal snapshot.create | body: `description?` `memory?` | Take a snapshot. The name is generated and comes back. The refusals come in this order, all 409: snapshot_limit, memory_not_allowed (memory on a container, or where the machine does not allow it), not_supported (the machine cannot snapshot), low_space (a disk's storage is below the free-space floor), machine_busy. Also 409 machine_busy (a Proxmox lock is held or a snapshot task is running), machine_suspended or machine_unavailable; 429 too_many_requests (the machine's own budget of actions a minute); 502 snapshot_failed when Proxmox does not take the request; 503 unavailable when the machine cannot be read. Answers 202 {"status": "requested"}: the snapshot changes when Proxmox is done, so read the list again. An interactive session only: an API key gets 403. |
| DELETE | `/portal/machines/:machine_id/snapshots/:name` | portal snapshot.delete | — | Delete a snapshot taken in the portal. 404 snapshot_not_found when the live list has no such name; 403 provider_snapshot for one the provider took. Also 409 machine_busy (a Proxmox lock is held or a snapshot task is running), machine_suspended or machine_unavailable; 429 too_many_requests (the machine's own budget of actions a minute); 502 snapshot_failed when Proxmox does not take the request; 503 unavailable when the machine cannot be read. Answers 202 {"status": "requested"}: the snapshot changes when Proxmox is done, so read the list again. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/snapshots/:name/rollback` | portal snapshot.rollback | — | Roll the machine back to a snapshot, whoever took it. 404 snapshot_not_found when the live list has no such name; 403 previous_tenure for a snapshot from before the owner's tenure (also on delete); 409 not_newest where the storage can roll back to the newest snapshot only; 409 config_changed when the snapshot is from before the provider changed the machine's settings. Also 409 machine_busy (a Proxmox lock is held or a snapshot task is running), machine_suspended or machine_unavailable; 429 too_many_requests (the machine's own budget of actions a minute); 502 snapshot_failed when Proxmox does not take the request; 503 unavailable when the machine cannot be read. Answers 202 {"status": "requested"}: the snapshot changes when Proxmox is done, so read the list again. An interactive session only: an API key gets 403. |
| GET | `/portal/machines/:machine_id/users` | portal user.read | — | The machine's people: the owner first, then the members by address. A person is {id, email, is_owner, is_you, status (invited until they first open the machine, for a new and an existing account alike), permissions, can_manage (the caller may change or remove them)}. Answers {items, limit (the most people a machine can have), invites_ready (false while the portal address or mail channel is not set, when every invite is refused)}. A read: it works while the machine is suspended. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/users` | portal user.create | body: `email` `permissions` | Invite a person: add them with permissions the caller holds, and email them. The same answer for a new address, an existing account and a deactivated one: {person, mail (sent or failed: use Resend)}. 422 invalid_email, invalid_permissions; 403 not_grantable; 409 already_member, too_many_people (the machine has as many people as staff allow it), invites_not_ready (for every address, while the portal address or mail channel is not set), machine_suspended, machine_unavailable; 429 too_many_invites (20 an hour and 50 a day from one person and on one machine, staff's invites not counted, and 3 a day to one address, staff's included). An interactive session only: an API key gets 403. |
| PUT | `/portal/machines/:machine_id/users/:user_id` | portal user.update | body: `permissions` | Change a person's permissions. Answers the person. The caller may change only someone whose permissions are within their own, and give only what they hold: 403 not_allowed (themselves, the owner, or someone holding more), not_grantable; 404 person_not_found; 422 invalid_permissions. An interactive session only: an API key gets 403. |
| DELETE | `/portal/machines/:machine_id/users/:user_id` | portal user.delete | — | Remove a person: their access and open consoles end. Answers 204, and works while the machine is suspended or unavailable. Same rules as changing a person: 403 not_allowed, 404 person_not_found. An interactive session only: an API key gets 403. |
| POST | `/portal/machines/:machine_id/users/:user_id/resend` | portal user.create | — | Send an invited person (one who has not opened the machine) the invite again: a new set-password link when they have no password yet (the old one stops working), the access notice otherwise. Answers {mail: sent or failed}. Only for someone whose permissions are within the caller's (403 not_allowed). 409 not_invited, invites_not_ready; 404 person_not_found; 429 too_many_invites. An interactive session only: an API key gets 403. |
| GET | `/portal/me` | self-service | — | The caller's own portal status: whether the portal is on, whether the account holds any staff permission, and how many machines it owns or was added to (0 while the portal is off). Answers while the portal is off. An interactive session only: an API key gets 403. |
| POST | `/portal/ws-token` | self-service, interactive session only | — | Mint a 60-second token for the portal's live socket: /ws/portal, with the token as the nexara.token.\<jwt\> subprotocol (never in the URL). The socket's channels are portal:\<user-id\>:machines and portal:\<user-id\>:machine:\<machine-id\>, named with the caller's own id; each is authorized when it is subscribed, as the matching GET is, and its frames are that GET's answer (for the list, its items array). It closes with 3000 when the session ends. 404 while the portal is off. Only an interactive session may mint one. |

<!-- END GENERATED ROUTES: Portal -->

### Portal administration

The staff side of the self-service portal: its install-wide settings, and the machines handed over to
outside people. Staff need `manage:portal`, which only the built-in Admin role holds; a guest's handover
routes check it at the guest's cluster, so a custom role may be given it for one cluster alone.

<!-- BEGIN GENERATED ROUTES: Portal administration -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/clusters/:cluster_id/guests/:vmid/portal` | `manage:portal` | — | Read a guest's portal handover: its owner and people (each with their real status, invited until they set a password), the machine's state, suspension and snapshot limits, and the identity check's two sides: what the record stored and the guest now on the VMID, denied_permissions (what staff turned off for everyone on the machine, its owner included; people's permissions leave it out), the restore limit, the backup limit and the customer's backup schedule (backup_schedule, backup_weekday and backup_hour in UTC, backup_next_at; read-only), the machine's last 5 own-backup restores (id, state, outcome, backup_time, created_at, finished_at, and volid and storage, where a container was before, for a caller who may view the cluster's storage), restore_attention_at, set while a restore left the machine needing staff, and tenure_started_at, when its owner got it. Needs view on the guest's kind, and on the record's when a guest of the other kind now holds the VMID. A guest that is not handed over answers handed_over false and the install's defaults for a handover (restore_limit, backup_limit and denied_permissions among them). For a container, risks lists its host-level access (privileged, host_mount, device, raw_lxc), empty when none; it is left out when the configuration could not be read. |
| PUT | `/clusters/:cluster_id/guests/:vmid/portal` | `manage:portal` | body: `acknowledge_risks?` `backup_limit?` `denied_permissions?` `memory_snapshots?` `owner_email?` `people_limit?` `restore_limit?` `snapshot_limit?` | Hand a guest over, change its owner, its limits, or what its people may do (denied_permissions). The first handover needs owner_email; an omitted limit (snapshot, people, restore or backup) or denied_permissions takes the install default on a new handover and stays as it is after. A different owner_email makes that person the owner and removes every person the old owner had added. The record, the owner and the invite are one transaction: when the invite cannot be made, the record and the account are not written, and the email itself is sent after it commits. A handover, a new owner and confirm-identity also need view, execute, console, manage and delete on the guest's kind (vm or container) at the cluster: nobody hands over what they do not hold. A new owner is refused with 409 restore_running while an own-backup restore of the machine is open. While a migration is taking the machine to another cluster, a new owner, an added person and confirm-identity are refused with 409 machine_moving; confirm-identity is also refused, with 409 guest_migrating, for a guest a migration holds locked. Any change needs view on the record's kind as well, when a guest of the other kind now holds the VMID. The answer is the handover plus mail: sent, failed (the person is added, use Resend), skipped (the address already had a password and mail is not set up) or none (no email was involved). 404 when the guest is not in the cluster; 409 guest_is_template, or invites_not_set_up when a new address needs an invite and the portal address or mail channel is not set; 422 invalid_request with one message per field. Every change here needs the full handover set, view included. A container with host-level access (privileged, a host bind mount, a passed-through device or raw lxc.\* settings) is handed over, or given a new owner, only with acknowledge_risks: otherwise 422 container_risks with the risks; 503 when its configuration cannot be read, and 409 identity_changed when a new owner is set on a container gone from the VMID. |
| DELETE | `/clusters/:cluster_id/guests/:vmid/portal` | `manage:portal` | — | Detach a handed-over machine: every person's access ends and the record and its history stay. 404 when the guest is not handed over. Needs view on the machine's kind (vm or container) at the cluster as well. |
| POST | `/clusters/:cluster_id/guests/:vmid/portal/confirm-identity` | `manage:portal` | body: `expected_created_at` `acknowledge_risks?` `expected_uid?` | Confirm that the guest now on this VMID is the machine that was handed over: the record takes its uid and first-seen time and leaves review. The body names the guest staff reviewed (GET's identity.current); 409 identity_changed when the guest on the VMID differs, is gone, is a template or is of another type, and 409 not_in_review when the machine's identity check is not waiting for it. Needs view, execute, console, manage and delete on the guest's kind at the cluster. A container with host-level access needs acknowledge_risks, as a handover does (422 container_risks, 503 when unreadable). Needs view on the machine's kind (vm or container) at the cluster as well. |
| POST | `/clusters/:cluster_id/guests/:vmid/portal/restores/:restore_id/resolve` | `manage:portal` | body: `accept_settings?` `restore_firewall?` | Mark a portal restore that flagged its machine as dealt with. Reads the guest's firewall and compares it with the one recorded before the restore: equal, the machine's flag is cleared and the restore records who resolved it and when; different, 409 firewall_differs, unless the body sends restore_firewall true, which also needs manage:network on the guest and writes only while the guest is still the record's machine (409 identity_changed otherwise, 503 when the guest cannot be read), and which first writes the recorded firewall back (options, then IP sets and aliases, then the rules in order; 502 when it cannot be put back). Only the machine's newest restore, once it is over, and only while the machine is flagged (409 not_flagged; 409 restore_running while it is going). 404 when the guest is not handed over or the restore is not its own. Also needs manage and view on the machine's kind (vm or container) at the cluster. A container whose restore ended failed_gone or failed_unknown is given back to the customer by this, so it needs all the permissions a handover does, and staff restore the container first: 409 restore_first while there is none on the VMID, machine_moving while a migration takes it to another cluster, container_busy while it is being restored or locked, other_container when the one there has another identity, guest_is_template when it is a template, and settings_differ, with settings, the names of those that are not as before the failed restore, and risks, the container's host-level access as a handover's container_risks names it, unless accept_settings holds the same names. Audited as portal_restore_resolved, both lists included. |
| POST | `/clusters/:cluster_id/guests/:vmid/portal/resume` | `manage:portal` | — | Lift a suspension. 404 when the guest is not handed over. Needs view on the machine's kind (vm or container) at the cluster as well. |
| POST | `/clusters/:cluster_id/guests/:vmid/portal/suspend` | `manage:portal` | — | Suspend a handed-over machine: its people keep reading but cannot change anything until it is resumed. 404 when the guest is not handed over. Needs view on the machine's kind (vm or container) at the cluster as well. |
| POST | `/clusters/:cluster_id/guests/:vmid/portal/users` | `manage:portal` | body: `email` `expected_owner_id` `permissions` `acknowledge_risks?` | Add a person to a handed-over machine with the portal permissions given, through the invite an owner's goes through: an address with no account gets one and an email with a set-password link, and an account that has one is added and notified. The person counts toward the machine's people limit (409 too_many_people: raise people_limit first). Needs view, execute, console, manage and delete on the machine's kind at the cluster, as a handover does: nobody grants through the portal what they do not hold. Giving the console of a container with host-level access needs acknowledge_risks (422 container_risks, 503 when its configuration cannot be read, 409 identity_changed when the container is gone from the VMID). Answers mail: sent, failed (the person is added, use Resend) or skipped (the address already had a password and mail is not set up). 404 when the guest is not handed over; 409 conflict when the machine's owner is no longer expected_owner_id, already_member when the address is the owner's or a person's on the machine, invites_not_set_up when the address needs a set-password link and the portal address or mail channel is not set; 422 invalid_request with one message per field; 429 too_many_invites. |
| DELETE | `/clusters/:cluster_id/guests/:vmid/portal/users/:user_id` | `manage:portal` | — | Remove a person from a handed-over machine. The owner cannot be removed this way (409 is_owner): hand the machine to another owner instead. Needs view on the machine's kind (vm or container) at the cluster as well. |
| POST | `/clusters/:cluster_id/guests/:vmid/portal/users/:user_id/password-reset` | `manage:portal` | — | Email the owner or a person of a handed-over machine a password-reset link: it works once, for 24 hours, while the account stays a portal customer account and its credentials do not change, and a newer link replaces it; the current password keeps working until it is used, and using it ends every session of the account. Answers mail sent or failed (the link was made; send another). 404 when the guest is not handed over or the account is not its owner or one of its people; 409 no_password_yet when the person has not set a password yet (Resend instead), not_customer_account when the account holds a role, signs in through a directory or single sign-on, or is deactivated, invites_not_set_up when mail is not set up; 429 too_many_reset_links after staff sent the account 5 links in an hour (its own requests count apart). Needs view on the machine's kind (vm or container) at the cluster as well. |
| POST | `/clusters/:cluster_id/guests/:vmid/portal/users/:user_id/resend` | `manage:portal` | — | Send a fresh set-password link to a person who has not set a password yet (the earlier link stops working). Answers mail sent or failed. 409 not_invited when the account has a password already, invites_not_set_up when mail is not set up. Needs view on the machine's kind (vm or container) at the cluster as well. |
| GET | `/clusters/:cluster_id/portal/backup-storages` | `manage:portal` and `view:storage` | — | The cluster's backup-capable storages and which of them staff offer to the portal; it also needs view:storage on the cluster. Each entry is {storage, type, shared, chosen, target, missing}: every storage of the cluster whose content includes backup and that is enabled on a node, once, whether staff offer it to the portal, and whether it is the target the customers' own backups are made on (one at most, a chosen one); a chosen storage that is no longer a backup storage of the cluster is also listed, with missing true. Nothing shows to a portal user until a storage is chosen. |
| PUT | `/clusters/:cluster_id/portal/backup-storages` | `manage:portal` and `manage:backup` and `delete:vm` and `delete:container` | body: `storages` `target?` | Set the backup storages offered to the portal: the set becomes exactly the names sent, in one transaction (an empty list offers none). target is the one chosen storage customers' own backups are made on: "" for none, else one of the names sent, otherwise 422 invalid_target; left out it stays as it is (and goes if its storage leaves the set); without a target no customer can make a backup on the cluster, and a target Proxmox restricts to some nodes serves only their machines. A name that is not a backup-capable storage of this cluster answers 422 invalid_storages naming those names, and nothing changes; a chosen storage that is no longer a backup storage of the cluster (missing in the list) can be kept or dropped, and kept as the target (customers can't make backups until it is one again), but not made the target (422 invalid_target). A restore overwrites a machine, so this also needs manage:backup, delete:vm and delete:container on the cluster. Audited as portal_backup_storages_update with the names added and removed. Each entry is {storage, type, shared, chosen, target, missing}: every storage of the cluster whose content includes backup and that is enabled on a node, once, whether staff offer it to the portal, and whether it is the target the customers' own backups are made on (one at most, a chosen one); a chosen storage that is no longer a backup storage of the cluster is also listed, with missing true. Nothing shows to a portal user until a storage is chosen. |
| GET | `/portal-admin/machines` | `manage:portal` (filtered) | — | List the machines handed over through the portal, in the clusters where the caller holds manage:portal: guest, guest_id (the guest as /vms names it, null when none of its kind is on the VMID), cluster, owner and the owner's status, the number of people, the machine's state, whether it is suspended and restore_attention_at (when a restore left it needing staff, else null). |
| GET | `/portal-admin/settings` | `manage:portal` | — | Read the portal's install-wide settings: whether it is on, the public address links point at, the email channel invites go through, the channel staff are told through, the defaults a handed-over machine starts with, and whether invites can be sent yet (ready). |
| PUT | `/portal-admin/settings` | `manage:portal` | body: `allow_insecure_url?` `defaults?` `enabled?` `mail_channel_id?` `mail_channel_updated_at?` `public_url?` `staff_channel_id?` `staff_channel_updated_at?` | Change any subset of the portal's settings. public_url is an http or https address with a host and no credentials, query or fragment (stored without a trailing slash); mail_channel_id is an enabled email channel; staff_channel_id is an enabled channel of any type; an empty string or null clears either; defaults takes any subset of snapshot_limit (0 to 100), people_limit (0 to 20), memory_snapshots, min_free_pct (0 to 99), invite_days (1 to 30), restore_limit (a machine's own-backup restores a day, 0 to 10, 0 turning them off; copied onto a machine at handover), restore_concurrency (the portal restores open on one cluster at once, 1 to 10), restore_bwlimit (KiB/s sent with each restore, 0 or more, 0 sending none; changing it to a value above 0 also needs manage:storage instance-wide, 403 otherwise), backup_limit (the backups a machine's people may keep, 0 to 20, 0 turning them off; copied onto a machine at handover), backup_concurrency (the portal backups open on one cluster at once, 1 to 10) and denied_permissions (the portal permissions turned off for a new handover's customer; copied onto a machine at handover). Answers 422 with one message per field under details, and writes nothing, when any field is invalid. A plain-http public_url answers 422 insecure_url_confirmation_required until the body carries allow_insecure_url true. |
| POST | `/portal-admin/settings/test-mail` | `manage:portal` | — | Send a fixed test email to the caller's own address (sent_to) through the mail channel, the one invites use. 409 invites_not_set_up when no usable email channel is chosen; 502 send_failed, with a fixed message, when the mail server refuses it. |
| POST | `/portal-admin/settings/test-notice` | `manage:portal` | — | Send a fixed test notice through the staff channel, whose name is sent_to. 409 staff_channel_not_set_up when none is chosen or it is disabled or deleted; 502 send_failed, with the failure's class and nothing the target said, when it is not delivered. |

<!-- END GENERATED ROUTES: Portal administration -->

### API Documentation

<!-- BEGIN GENERATED ROUTES: API Documentation -->

| Method | Path | Permission | Parameters | Description |
|--------|------|------------|------------|-------------|
| GET | `/api-docs` | — | not declared | Get this API reference |

<!-- END GENERATED ROUTES: API Documentation -->

## WebSocket

The WebSocket server runs on the same port as the API and provides real-time
data streaming and console access.

| Path | Description |
|------|-------------|
| `/ws` | Metric and event subscription hub |
| `/ws/console` | Node shell, a text terminal (xterm.js). `vm_serial` and `ct_attach` also upgrade here, but relay a raw VNC stream and ignore resize |
| `/ws/vnc` | VNC console proxy (noVNC) |
| `/ws/portal` | The portal's live socket: a customer's machine list and machine pages, pushed |

### Authentication

The long-lived access token is **never** accepted on a WebSocket upgrade.
Every connection requires a short-lived (60 s) scope-locked JWT minted
right before the upgrade:

| Endpoint | Purpose |
|----------|---------|
| `POST /api/v1/auth/ws-token` | Hub token for `/ws` subscription channels |
| `POST /api/v1/auth/console-token` | Console token bound to a single `(cluster, node, vmid, type)` tuple for `/ws/console` or `/ws/vnc` |
| `POST /api/v1/portal/ws-token` | Portal socket token for `/ws/portal`, taken only from `Sec-WebSocket-Protocol` |

Minting a console token requires the dedicated **`console:*`** permission on
the target cluster, not `view:*`: `console:node` for `node_shell`,
`console:vm` for `vm_serial`/`vm_vnc`, and `console:container` for
`ct_attach`/`ct_vnc`. The built-in Viewer role holds every `view:*`
permission and deliberately holds none of these. Each mint is written to the
audit log. A request that sets `"silent": true`, which is honoured only for the
two VNC types (background thumbnail previews) and still enforces RBAC, is written
at most once per user and guest every 10 minutes, with `"silent": true` in its
details.

Either token is minted only for an interactive session that is still live: an API
key gets `403` (see Interactive-Only Routes), and an access token whose session has
ended, or that names no session, gets `401` ("Session has ended") from both, as on
every route. `503` means the session could not be checked.

The token rides in the WebSocket subprotocol so it never appears in URLs,
proxy logs, or `Referer` headers. One sent as `?token=` is refused with `401`:

```
Sec-WebSocket-Protocol: nexara.token, nexara.token.<jwt>
```

In the browser this looks like:

```js
const { token } = await fetch("/api/v1/auth/ws-token", {
  method: "POST",
  headers: { Authorization: `Bearer ${accessToken}` },
}).then(r => r.json());
const ws = new WebSocket(
  `wss://nexara.example.com/ws`,
  ["nexara.token", `nexara.token.${token}`],
);
```

With `WS_ALLOWED_ORIGINS` set, an upgrade with no `Origin` header is a `403`, so a non-browser client must send one that is on the list.

The hub socket is held to the sign-in that minted its token, as a console is
(below): it is refused at open, and closed while open (checked every 5 seconds),
with WebSocket close code `3000` ("session ended") once that session or API key
has ended, and with `1011` when it could not be checked for about a minute. A hub
token minted before this release names no sign-in and is refused with `1011`;
mint a new one.

### Subscribing to channels

Once `/ws` is open, send JSON messages to subscribe to real-time data. The
message carries a `type` and an array of `channels`:

```json
{"type": "subscribe", "channels": ["cluster:<cluster_id>:metrics", "cluster:<cluster_id>:events"]}
{"type": "unsubscribe", "channels": ["cluster:<cluster_id>:metrics"]}
{"type": "ping"}
```

A message from the client over 4,096 bytes closes the socket, which is about 70 channels, so split a long list. One socket may hold 256 subscriptions; a subscribe past that is refused with `{"type": "error", "message": "too many subscriptions"}`. The server pings every `WS_PING_INTERVAL` and drops a connection that sends no WebSocket Pong within `WS_PONG_TIMEOUT`; a browser answers by itself, and the JSON `ping` message does not count.

Valid channels:

| Channel | Contents | Required permission |
|---------|----------|---------------------|
| `cluster:<cluster_id>:metrics` | Live metric samples for the cluster | `view:cluster` on that cluster |
| `cluster:<cluster_id>:alerts` | A `node_offline` notice when the health monitor marks a node offline. Alert firings and state changes arrive as `alert_fired` and `alert_state_change` on the `events` channels | `view:cluster` on that cluster |
| `cluster:<cluster_id>:events` | Operational events for the cluster | `view:cluster` on that cluster |
| `cluster:<cluster_id>:audit` | Audit entries for the cluster | `view:audit` on that cluster |
| `system:events` | Non-cluster operational events (task updates, report completion, PBS changes) | Any permission, at any scope (an account with none gets nothing) |
| `system:audit` | Non-cluster audit entries | Global `view:audit` |

The server replies `{"type": "welcome"}` on connect, `{"type": "subscribed",
"channel": "..."}` per accepted channel, `{"type": "data", "channel": "...",
"payload": {...}}` for streamed data, `{"type": "pong"}` for a ping, and
`{"type": "error", "message": "..."}` when a channel is malformed
(`invalid channel format`) or denied (`forbidden`). A rejected channel is
skipped — the connection and any other subscriptions stay open.

Subscriptions are re-checked every 5 seconds. One whose permission has been
removed is dropped, with `{"type": "error", "channel": "...", "message":
"forbidden"}`; the connection and the other subscriptions stay open. Permission
changes can take up to the RBAC cache's lifetime (about five minutes) to be seen.

### Console connections

VNC and node-shell WebSocket connections proxy directly to Proxmox.
Mint a console token first (which embeds the target tuple), then upgrade
with the scope params on the URL:

```
POST /api/v1/auth/console-token
Body: { "cluster_id": "<uuid>", "node": "<name>", "vmid": <int>, "type": "vm_vnc" }
Response: { "token": "...", "expires_in": 60 }
```

```
wss://nexara.example.com/ws/vnc?cluster_id=<uuid>&node=<name>&vmid=<int>
wss://nexara.example.com/ws/console?cluster_id=<uuid>&node=<name>&vmid=<int>&type=<console_type>
Sec-WebSocket-Protocol: nexara.token, nexara.token.<console_jwt>
```

A token's `type` is one of `node_shell`, `vm_serial`, `ct_attach` (these three upgrade on `/ws/console`, whose `type` parameter repeats it) or `vm_vnc`, `ct_vnc` (these two on `/ws/vnc`, which takes no `type` for `vm_vnc` and `type=lxc` for `ct_vnc`). `node_shell` takes no `vmid`.
A console token is single-purpose — it's rejected on any upgrade whose
scope tuple doesn't match the one it was minted for.

After the upgrade the first frame is the text message `{"type":"connected"}`, and on `/ws/vnc` it carries the `password` that RFB authentication needs. On `/ws/console` output is binary, and a node shell's resize is the text message `{"type":"resize","cols":N,"rows":N}`.

A console is held to the sign-in it was opened under: the session whose
access token minted the console token. The console is refused, and closed while
open (checked every 5 seconds), once that session is signed out, revoked or
expired, every session of the account is revoked, or the account is deactivated.
An API key cannot open a console, so no console outlives a sign-out of all devices
or a password change.

- Minting answers `401` ("Session has ended") for a session that has ended, and
  for an access token that names no session (issued before this release: a
  refresh replaces it). It answers `503` when the session cannot be checked.
- A console refused at open gets `{"type":"error","code":"session_ended"}`, then
  WebSocket close code `3000` ("session ended"); one closed while open gets the
  close code alone. A client should stop reconnecting then.
- On the same check, a console whose user no longer holds the `console:*`
  permission it was minted under, on that cluster, is closed with close code
  `3003` ("console access removed"), and so is one whose cluster has been
  removed from Nexara, whatever grant its user holds. The sign-in is untouched: a client should
  stop reconnecting, and not sign out. Permission changes can take up to the
  RBAC cache's lifetime (about five minutes) to be seen.
- A refused console open is audited as `console_open_refused`, at most once a
  minute per user, cluster and reason, on the console's cluster (none when no
  cluster has that id), with `reason`, the console `type` and the client address (`ip`): `permission` when
  the mint is refused for want of `console:*` (`403`), `scope` when `/ws/console` or
  `/ws/vnc` is opened with a token minted for another console (`403`). An expired
  or invalid token is not audited.
- A console whose sign-in or permission could not be checked for about a minute is closed with
  `1011`; that, and any other error or close code, may be retried, except
  `{"type":"error","code":"guest_not_running"}`, which means the guest is powered off.
