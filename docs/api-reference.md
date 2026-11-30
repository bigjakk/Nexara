# API Reference

Nexara exposes a REST API at `/api/v1`. Every endpoint takes a JWT access token or an `nxra_` API key as a bearer token, except `/healthz`, `/version`, `/changelog` and `/auth/login`, `refresh`, `register`, `logout`, `setup-status`, `sso-status`, `oidc/*` and `totp/verify-login`.

> **The live source of truth is the in-app catalog at `/settings/api-docs`**
> (**API keys** in the user menu, then **API reference**), which renders
> `GET /api/v1/api-docs`. Its route list is read from the running router, `/api/v1`
> routes only, so `/healthz` and `/ws*` are not in it. Each entry's description,
> permission and parameters are that route's registry declaration; the 16 `/api/v1`
> routes outside the registry list no parameters. This file covers what a declaration
> cannot say, the auth handshake, error envelope, limits and WebSocket protocol, plus
> a curated overview of the endpoint groups for offline reference.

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
`DELETE /auth/sessions/:id`, `POST /api-keys`, `GET /auth/sessions`,
`PUT /auth/profile`, `GET /auth/me`, `GET /auth/totp/status`,
`POST /auth/ws-token` and `POST /auth/console-token`. `GET /api/v1/api-docs` gives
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
`request_timeout`, `conflict`, `length_required`, `precondition_failed`,
`request_entity_too_large`, `unsupported_media_type`, `unprocessable_entity`,
`upgrade_required`, `too_many_requests`, `request_header_fields_too_large`,
`internal_server_error`, `not_implemented`, `bad_gateway`,
`service_unavailable`), unless an endpoint sends a more
specific one of its own — cluster onboarding's `tfa_required` and
`token_exists`, the `*_confirm_required` confirmation gates, and the two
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
| 409 | Conflict — resource already exists |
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

Every limiter returns `429`, and all but four key on the client IP (`c.IP()` —
see `TRUSTED_PROXIES` before deploying behind a reverse proxy); the mapping
usage limiter, the UPS commands limiter and the two that end sessions (sign out
everywhere, end one session) key on the signed-in user. Note these responses come
from the limiter middleware, not the API error handler: the body is the plain
text `Too Many Requests` (`Content-Type: text/plain`), not the JSON error
envelope documented above, with a `Retry-After` header. Requests that pass carry `X-RateLimit-*`.

| Scope | Budget | Applies to |
|-------|--------|------------|
| Auth | 15/min, one budget for all of them | `/auth/login`, `/auth/register`, `/auth/change-password`, `/auth/totp/setup`, `/auth/totp/setup/sso-step-up`, `/auth/totp/verify-login`, `DELETE /auth/totp`, `/auth/totp/recovery-codes/regenerate`, `/auth/oidc/authorize`, `/auth/oidc/callback` |
| Sign out everywhere | 5/min per session | `POST /auth/logout-all` — keyed on the caller's session (on the user for a token that names none), not the address, and deliberately not part of the Auth budget above: that budget is spent before a request is authenticated, so anyone could use it up and leave an account's owner without the way to end a stolen session. Each session spends its own, so one session cannot use up another's; a refused API key spends none of it. A call over the cap revokes nothing and leaves the refresh cookie in place |
| End one session | 30/min per session | `DELETE /auth/sessions/:id` — keyed on the caller's session like sign out everywhere, with a budget of its own: ending one session is signing out everywhere one device at a time, so it is capped too, but a person ends several devices in a sitting, which is why the cap is larger. A refused API key spends none of it, and a call over the cap revokes nothing and leaves the refresh cookie in place |
| Refresh | 30/min | `/auth/refresh` |
| WS token | 60/min | `/auth/ws-token` |
| Console token | 60/min | `/auth/console-token` |
| Snapshot resync | 30/min | `/clusters/:id/guest-snapshots/resync` |
| Cluster create | 10/min | `POST /clusters` — in bootstrap mode each call spends a Proxmox login attempt |
| Certificate fetch | 30/min, one budget per route | `POST /clusters/fetch-fingerprint`, which the cluster, PBS and Veeam add flows share, and `POST /clusters/:id/verify-certificate` |
| Veeam logon | 10/min, one budget for all of them | Add, edit and test a Veeam server, each of which spends a real domain logon |
| Veeam control | 30/min | Job control, session logs and session tasks |
| NUT connect | 10/min, one budget for all of them | Create, probe, update and test a NUT server, each of which connects to an address the caller names |
| UPS commands | 30/min per user | Running a UPS's instant commands and setting its variables |
| Mapping usage | 10/min per user, USB and PCI checks together | `GET /clusters/:id/usb-mappings/:mapping_id/usage` and `GET /clusters/:id/pci-mappings/:mapping_id/usage` — each call reads the configuration of every VM in the cluster. The handlers also run at most two checks at once per cluster and one per user, of either kind, where a newer check replaces the older one, which answers `409`. It answers `429`, with the JSON error envelope, when the cluster has no room, when the older check has not stopped within two seconds, or when another of the user's own checks took the slot first |
| General | `RATE_LIMIT_MAX` per `RATE_LIMIT_EXPIRATION` (default 600/min) | Everything whose path does not start with `/api/v1/auth/` or `/ws` — `/healthz` included |

The general limiter's exemption is by path prefix, not by coverage: the auth
paths listed above carry their own budgets, but the remaining `/api/v1/auth/*`
endpoints (`/auth/me`, `/auth/logout`,
`/auth/totp/setup/verify`, `/auth/oidc/token-exchange`, …) and the `/ws`,
`/ws/console`, `/ws/vnc` upgrades have no request-rate limit at all.

`POST /auth/login` has a guard of its own that is not in the table either: ten
failed sign-ins with one email address within 15 minutes, from any addresses, lock
signing in with it for 15 minutes. Every attempt while it lasts, the right password
included, is answered `429` with the JSON error envelope and a `Retry-After` header
in seconds, the same whether or not the address names an account. A successful
sign-in clears the count. When Redis cannot be reached the guard is not enforced.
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
Returns `200 OK` when the API server is ready, or `503` when the database ping fails. Not behind authentication, but the general rate limiter does apply — only `/api/v1/auth/*` and `/ws*` are exempt, so a probe interval must stay inside `RATE_LIMIT_MAX` (default 600 per minute per IP).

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

### Auth

| Method | Path | Description |
|--------|------|-------------|
| POST | `/auth/register` | Register a new user (the first user becomes admin and is signed in; later registrations need a caller holding `manage:user` and sign nobody in) |
| POST | `/auth/login` | Login with email and password (`429` with `Retry-After` while the email address is locked after repeated failed sign-ins). For a directory sign-in: `503` when the directory could not be reached, or did not answer the search or the bind (any bind answer but invalidCredentials, constraintViolation or unwillingToPerform), with nothing counted toward the lockout; `401` with nothing counted when the directory refused the entry itself (constraintViolation, unwillingToPerform), audited as `login_failed` with reason `directory_refused`; `403` "This sign-in does not match the directory entry your account is linked to. Contact an administrator." when the password was right but the entry's address names an account bound to another directory entry, audited as `login_failed` with reason `identity_mismatch` |
| GET | `/auth/sessions` | List the caller's own active sessions (`{items,total}`): device, user agent, address and times, never the token hash. `is_current` marks the one whose refresh cookie the request carries, so a caller with no cookie sees none marked (interactive session only: `403` for an API key) |
| DELETE | `/auth/sessions/:id` | End one of the caller's own sessions (interactive session only: `403` for an API key). Another user's id, an unknown one or one already ended answers `404`; ending the current one clears the refresh cookie. 30 calls a minute per session |
| POST | `/auth/refresh` | Refresh access token |
| POST | `/auth/logout` | Logout: end the session the refresh token names; `403`, with the cookie left alone, for a session that belongs to another user than the access token presented |
| POST | `/auth/logout-all` | Logout all sessions; the refresh cookie is deleted only when it is the caller's own or names no live session |
| GET | `/auth/me` | Get current user profile (interactive session only: `403` for an API key) |
| PUT | `/auth/profile` | Update user profile (interactive session only: `403` for an API key) |
| POST | `/auth/change-password` | Change password (interactive session only — `403` for an API key, and for a wrong current password; `401` for a deactivated account; `429` with `Retry-After` while locked out after repeated wrong current passwords) |
| POST | `/auth/ws-token` | Mint a 60 s scope-locked JWT for the `/ws` hub upgrade (interactive session only: `403` for an API key) |
| POST | `/auth/console-token` | Mint a 60 s scope-locked JWT bound to a single console (`/ws/console`, `/ws/vnc`) (interactive session only: `403` for an API key) |
| GET | `/auth/setup-status` | Check if initial registration is needed |
| GET | `/auth/sso-status` | Check if OIDC/SSO is configured |
| GET | `/auth/oidc/authorize` | Start OIDC authorization flow |
| GET | `/auth/oidc/callback` | OIDC callback (internal) |
| POST | `/auth/oidc/token-exchange` | Exchange OIDC code for JWT |
| POST | `/auth/totp/verify-login` | Complete TOTP challenge (`429` with `Retry-After` while the account's codes are locked; `503` when the attempt cannot be counted, and the code is not checked, or when a recovery code cannot be looked up, which counts no attempt and spends no code) |
| POST | `/auth/totp/setup` | Begin TOTP enrollment. Send `current_password` (`400` without one, `403` when wrong, `429` while locked out with change-password, which shares the limit). An LDAP account sends its directory password instead: it is checked by a bind as the account's own directory entry and counted in that account's sign-in limits, so `403` when wrong, `429` (with `Retry-After`) while sign-in is locked, and the wrong password that uses up the limit locks sign-in too; `503` when the attempt cannot be counted or the directory cannot be reached, with nothing sent to it. An SSO account sends none and must first confirm a fresh sign-in at its identity provider with `POST /auth/totp/setup/sso-step-up` (`403` otherwise; the confirmation is used up). An account of any other source is refused `403` |
| POST | `/auth/totp/setup/sso-step-up` | Start an SSO account's confirmation at its identity provider; answers `{ "redirect_url": "..." }` (see Two-factor setup for an SSO account) |
| POST | `/auth/totp/setup/verify` | Confirm TOTP enrollment |
| DELETE | `/auth/totp` | Disable TOTP (`429` with `Retry-After` while this session's codes are locked — five wrong ones in 10 minutes, counted apart from sign-in's second step; `503` when the attempt cannot be counted or a recovery code cannot be looked up, and nothing changes) |
| GET | `/auth/totp/status` | Get TOTP enrollment status (interactive session only: `403` for an API key) |
| POST | `/auth/totp/recovery-codes/regenerate` | Regenerate recovery codes (`429` and `503` as for `DELETE /auth/totp`) |

### Clusters

| Method | Path | Description |
|--------|------|-------------|
| POST | `/clusters` | Add a cluster, with a pasted API token or a Nexara-minted one |
| GET | `/clusters` | List all clusters |
| GET | `/clusters/:id` | Get cluster details. `pve_cluster_id` (here and in the list) is Proxmox VE 9.3's random cluster ID (`cluster-id` on `/cluster/status`), `""` until the collector has read one; a reading without one keeps the stored one. It is shown, not used to tell clusters apart |
| GET | `/clusters/:id/history` | A cluster's History: every action recorded in it, tasks with no audit entry, its guests' status changes and backup parts, newest first; sync failures as runs. Without `start_time` the last 7 days, or the whole History with `all_time=true`. An unfiltered read holds the newest 2,000 entries of each source and a narrowed one 20,000, a source named counting only its own entries (`proxmox`'s with the Nexara entries that may be their twins). A read in which a source reaches its cap lists only what it is whole for: `searched_from` gives that point, `total` counts the entries at or after it, and the same read with `end_time` set to `searched_from` lists the stretch before it. Changes seen in Proxmox that nothing on record explains are entries of kind `observed`, each listed only to a caller holding its own type's view permission in the cluster; on an audit entry, `also_changed` lists by object what the changes it explained changed beyond the fields it names, under the same permissions. Needs `view:audit` and `view:cluster`; a guest's entries `view:vm` or `view:container` |
| PUT | `/clusters/:id` | Update cluster |
| DELETE | `/clusters/:id` | Remove cluster. Requires `?confirm=<the cluster's current name>`, exactly: without it `400`; with any other value `400`, or the `409` (a rolling update is running) or `403` (revoking without global `manage:cluster`) that applies first; nothing is deleted or revoked (`?revoke_pve_credentials=1` also revokes a Nexara-minted credential). A wrong `confirm` and the `409` are audited as `cluster_delete_refused` with `reason` `confirm_mismatch` or `rolling_update_active`, never the value sent. The cluster's audit entries are kept, still carrying its id and labelled `<name> (removed)`; only a holder of global `view:audit` reads them (see [Audit Log](#audit-log)). The role assignments scoped to the cluster are deleted with it, in the same statement, and the permission cache of the users who held them is cleared |
| POST | `/clusters/fetch-fingerprint` | Fetch TLS fingerprint from a Proxmox URL |
| POST | `/clusters/:id/verify-certificate` | Re-pin the cluster to the certificate its `api_url` serves now, only when that matches what the cluster reports for that node (`manage:cluster`, audited). Answers `{ "fingerprint", "updated", "message" }`; `409` on a mismatch, when nothing was observed to compare, or when `api_url` changed meanwhile; `502` when unreachable. 30/min per client IP |
| POST | `/clusters/:id/accept-cluster-name` | Body `{ "cluster_name" }`: accept the corosync cluster name the cluster's `api_url` answers with now, as its `cluster_name_changed` issue names it, after a deliberate rename or a move to another cluster (`manage:cluster`, audited as `cluster_name_accepted`). Until then no node row is removed from the cluster; after it, the rows the accepted cluster does not list are removed after two passes, even when it shares no node name with them. `409` when that name is not the one reported now. The `cluster_name_changed` issue in the clusters API carries the two names as `recorded_name` and `reported_name` (send `reported_name` as `cluster_name`); no other issue type has them |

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

Under a datacenter `token-policy` (Proxmox VE 9.3), read from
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

### Cluster Options & Config

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/options` | Get cluster options; `http_proxy` has the userinfo before its last `@` replaced by `(set)@`, keeping the scheme (`http://(set)@host:port/`), and `description` (the datacenter's notes) is left out, unless the caller also holds `manage:cluster`. `replication`, `u2f`, `webauthn` and `token-policy` are objects of text values (a flag as `"1"`/`"0"`), `consent-text` (base64) and `location` are text as Proxmox stores them, and `allowed-tags` lists the tags the cluster's token may set |
| PUT | `/clusters/:id/options` | Update cluster options, each as Proxmox writes it: an omitted one is left as it is, and `delete` names the ones to clear. Besides the older options it takes `replication`, `u2f`, `webauthn`, `token-policy` (Proxmox VE 9.3), `consent-text` (base64) and `location` (`latitude=<n>,longitude=<n>[,name=<text>]`); `migration_type`, which Proxmox does not have, is refused with 400 before anything is sent. The audit row names the options set and cleared, never their values |
| GET | `/clusters/:id/description` | Get cluster description, the datacenter's notes. Needs `manage:cluster`, not `view:cluster`: notes often hold credentials |
| PUT | `/clusters/:id/description` | Update cluster description |
| GET | `/clusters/:id/tags` | Get cluster tags |
| PUT | `/clusters/:id/tags` | Update cluster tags |
| GET | `/clusters/:id/config` | Get cluster config (Corosync) |
| GET | `/clusters/:id/config/join` | Get cluster join info: `nodelist` (each node with `pve_addr`, `pve_fp` and its link addresses `ring0_addr` to `ring7_addr`), `preferred_node` (the node a new one joins through), `totem`, `config_digest` and, from Proxmox VE 9.3, `pve-version`, the newest pve-manager of the nodes. There is no cluster-wide fingerprint |
| GET | `/clusters/:id/config/nodes` | List Corosync nodes, each with its node ID, votes, PVE address and link addresses `ring0_addr` to `ring7_addr` |
| GET | `/clusters/:id/usb-mappings` | List the cluster's USB resource mappings, each entry checked on its own node (`view:cluster`) |
| POST | `/clusters/:id/usb-mappings` | Create a USB resource mapping for passthrough (`manage:cluster`; the token needs `Mapping.Modify`) |
| PUT | `/clusters/:id/usb-mappings/:mapping_id` | Replace a USB mapping's entries and description; needs the listing's `digest`, 409 when any USB mapping changed since (`manage:cluster`) |
| DELETE | `/clusters/:id/usb-mappings/:mapping_id` | Delete a USB mapping; succeeds when it is already gone; with `?digest=` from the listing, 409 when any USB mapping changed since (`manage:cluster`) |
| GET | `/clusters/:id/usb-mappings/:mapping_id/usage` | Which VMs use a USB mapping, and which could not be checked (`view:vm`; limited per user and per cluster, see [Rate Limits](#rate-limits)) |
| POST | `/clusters/:id/pci-mappings` | Create a PCI resource mapping for passthrough from a node's device address; the entry's ids, IOMMU group and mdev flag are copied from the node's own report of the device (`manage:cluster`; the token needs `Mapping.Modify`) |
| GET | `/clusters/:id/pci-mappings` | List the cluster's PCI resource mappings, each node's entries checked on that node, with the mapping's mdev and live-migration flags and any entry Nexara cannot read (`view:cluster`) |
| PUT | `/clusters/:id/pci-mappings/:mapping_id` | Keep a PCI mapping's entries as listed, add a node's device or replace an entry with one — the entry built from the node's own report of the device — and change its description; needs the listing's `digest`, 409 when any PCI mapping changed since (`manage:cluster`) |
| DELETE | `/clusters/:id/pci-mappings/:mapping_id` | Delete a PCI mapping; succeeds when it is already gone; with `?digest=` from the listing, 409 when any PCI mapping changed since (`manage:cluster`) |
| GET | `/clusters/:id/pci-mappings/:mapping_id/usage` | Which VMs use a PCI mapping, and which could not be checked (`view:vm`; limited per user and per cluster together with the USB check, see [Rate Limits](#rate-limits)) |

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

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/nodes` | List nodes in a cluster |
| GET | `/clusters/:id/nodes/:node/bridges` | List network bridges |
| GET | `/clusters/:id/nodes/:node/hardware/usb` | List USB devices |
| GET | `/clusters/:id/nodes/:node/hardware/pci` | List PCI devices, read live as Proxmox lists them: with the vendor, device and subsystem names from pci.ids (`subsystem_vendor_name`, `subsystem_device_name`) and, for SR-IOV (pve-common 9.1.12), a virtual function's `physfn` and a physical function's `virtfns` (`{"virtfn0": "0000:01:10.0", …}`) |
| GET | `/clusters/:id/nodes/:node/hardware/pci/:pci/mdev` | The mediated device types a PCI device offers, by its address (`0000:01:00.0`, colons percent-encoded or not) or by the id of the PCI mapping that passes it through, as Proxmox lists them for its PCI dialog's MDev Type: `type`, `available` (instances still free), `description` and, where the driver gives one, `name`. Proxmox wants `Sys.Audit` on `/` from the cluster's token for an address, or `Mapping.Use` on the mapping |
| GET | `/clusters/:id/nodes/:node/usb-mappings` | List the cluster's USB resource mappings, each checked against this node |
| GET | `/clusters/:id/nodes/:node/pci-mappings` | List the cluster's PCI resource mappings, each checked against this node |
| GET | `/clusters/:id/nodes/:node/machine-types` | List available machine types, in Proxmox's order: `id`, `type` (`q35` or `i440fx`), `version` (with its `+pve` revision, as in `11.0+pve2`) and, for a `+pve` revision, its notable `changes` |
| GET | `/clusters/:id/nodes/:node/cpu-models` | List available CPU models: `name`, `vendor`, `custom`, and `abstract`, true for Proxmox's own profiles such as `x86-64-v3` (false from a qemu-server older than 9.1.13). Empty on Proxmox versions without the endpoint |
| GET | `/clusters/:id/nodes/:node/cpu-flags` | List available VM CPU flags, with the nodes supporting each |
| GET | `/clusters/:id/nodes/:node/isos` | List ISO images |
| GET | `/clusters/:id/nodes/:node/packages` | Preview available package updates: Proxmox's fields, `Arch` and `NotifyStatus` (the version Proxmox already sent a notification for) included |
| POST | `/clusters/:id/nodes/:node/packages/refresh` | Refresh the node's package lists (`apt-get update`), a task (`aptupdate`). `notify` sends Proxmox's notification about new packages, `quiet` omits progress output. Its audit entry is routine: the Activity feed shows a refresh only once it fails (`manage:rolling_update`; Proxmox needs `Sys.Modify` on the node) |
| GET | `/clusters/:id/nodes/:node/packages/changelog` | A package's changelog, `{changelog}`, as the node's `apt-get changelog` prints it for `name` and `version` (the candidate's when omitted); Proxmox downloads it from the repositories (`manage:rolling_update`; `Sys.Modify` on the node) |
| GET | `/clusters/:id/nodes/:node/packages/changelogs` | The changelog entries of every pending update, Proxmox's `apt/update-changelogs` (Proxmox VE 9.3; an older node has no such call): one group per source package with `source`, `packages` (`package`, `action`, `old-version`, `new-version`, `arch`, `automatic`), `entries` (`package`, `version`, `distributions`, `urgency`, `changes`, `maintainer`, `date`), `error` and `unlisted-version` (`manage:rolling_update`; `Sys.Modify` on the node) |
| GET | `/clusters/:id/nodes/:node/packages/versions` | The installed versions of Proxmox's important packages (`OldVersion` installed, `CurrentState`), with `RunningKernel` on `proxmox-ve` and `ManagerVersion` on `pve-manager` (`view:rolling_update`; `Sys.Audit` on the node) |
| GET | `/clusters/:id/nodes/:node_id/disks` | List node disks (model, size, health, wearout) |
| GET | `/clusters/:id/nodes/:node_id/network-interfaces` | List node network interfaces |
| GET | `/clusters/:id/nodes/:node_id/pci-devices` | List node PCI devices |
| GET | `/clusters/:id/nodes/:node/report` | Download the node's `pvereport` bundle as plain text; it discloses storage paths, network layout, packages and every guest's config (`manage:node`, audited) |
| GET | `/clusters/:id/nodes/:node/sensors` | Hardware temperatures, read over the cluster's SSH credentials and cached 60 seconds: `{items,total}` plus `available`, and `reason` when false, still `200` (`view:node`) |
| GET | `/clusters/:id/nodes/:node/memory-modules` | The node's last memory DIMM read: each slot's size, type, speed and part number, the installed total, the firmware's maximum and ECC, the memory the node's kernel reports (`node_mem_total`; a table listing less is incomplete), with `status` (`never`, `ok`, `unavailable`, `error`) and `reason`. A failed read keeps the last good one. Never dials the node |
| POST | `/clusters/:id/nodes/:node/memory-modules/refresh` | Read the DIMM layout now with `dmidecode` over the cluster's SSH credentials (needs root) and return it as the GET does; a failed read answers 200 with its reason, and a read within a minute of the last one that dialed the node answers 429 with `Retry-After` (`manage:node`, audited) |
| GET | `/clusters/:id/nodes/:node/dns` | Get node DNS config |
| PUT | `/clusters/:id/nodes/:node/dns` | Set node DNS config |
| GET | `/clusters/:id/nodes/:node/time` | Get node time and timezone |
| PUT | `/clusters/:id/nodes/:node/time` | Set node timezone |
| GET | `/clusters/:id/nodes/:node/status` | The node's status, read live from Proxmox as its Summary reads it: `uptime`, `idle`, `cpu`, `wait`, `cpuinfo` (`cores` counts the physical cores of every socket together, `cpus` the logical CPUs; Proxmox sends no thread count), `memory` (`available` from Proxmox VE 9.0), `swap`, `ksm` (`shared`), `rootfs`, `loadavg`, `kversion`, `current-kernel` and `boot-info` (`mode` `efi` or `legacy-bios`, and `secureboot`); `boot-info` and `current-kernel` are absent from a node older than Proxmox VE 8.1 (`view:node`; `Sys.Audit` on the node) |
| GET | `/clusters/:id/nodes/:node/subscription` | The node's subscription, read live from Proxmox: `status`, `level`, `message`, `productname`, `sockets`, `checktime` (unix seconds), `nextduedate`, `regdate` and `url`. The subscription key, the server ID and the signature are never returned to anyone (`view:node`; Proxmox gives the details only to `Sys.Audit` on the node) |
| GET | `/clusters/:id/nodes/:node/options` | Get a node's own settings — start-on-boot delay, ballooning target, Wake-on-LAN, location; unset settings are absent and the notes are not included. `digest` is a save token for the node config file, not Proxmox's own digest (see the note below this table), and is returned only to callers who also hold `manage:node` (`view:node`; the cluster's Proxmox API token needs `Sys.Audit` on `/`) |
| GET | `/clusters/:id/nodes/:node/notes` | Get a node's notes and the save token as `digest`, marked `Cache-Control: no-store`; notes can hold credentials, so this is not `view:node` (`manage:node`; the cluster's Proxmox API token needs `Sys.Audit` on `/`) |
| PUT | `/clusters/:id/nodes/:node/options` | Change those settings and the notes: an omitted or empty field is left alone, `delete` clears, a request that changes nothing is refused, as is a setting holding a line break, another control character or text that is not UTF-8; with `digest`, the save token a read returned, 409 and nothing written when the node config (ACME settings included) changed since or the token is not one a read returned; 413 when the request is over Proxmox's body limit (`manage:node`; the cluster's Proxmox API token needs `Sys.Modify` on `/`) |
| POST | `/clusters/:id/nodes/:node/shutdown` | Shut down a node |
| POST | `/clusters/:id/nodes/:node/reboot` | Reboot a node |
| POST | `/clusters/:id/nodes/:node/maintenance` | Enter/exit HA node maintenance (through Proxmox's API on PVE 9.3, where the token needs `Sys.Modify` on `/`; an older cluster, or a token without it, needs the cluster's SSH credentials) |
| POST | `/clusters/:id/nodes/:node/evacuate` | Migrate all guests off a node. `with_local_disks` (default `true`): a running VM's local disks move with it, as in Proxmox's bulk migrate; `false` leaves such a VM where it is, its result saying why. A target node older than Proxmox VE 9.2.33 is refused for the guests of a source at 9.2.33 or later, as in Proxmox's bulk migrate: a `target_node` so refused answers `400`, and `message` names the nodes left out |
| GET | `/clusters/:id/nodes/:node/services` | List node services: `state`, `unit-state` (systemd's unit file state, `not-found` for a service that is not installed) and `active-state` |
| POST | `/clusters/:id/nodes/:node/services/:service/:action` | Start, stop, restart or reload a node service: `restart` is Proxmox's hard restart, `reload` reloads it or restarts it when it cannot reload, which is what Proxmox's own Restart sends |
| GET | `/clusters/:id/nodes/:node/syslog` | Read node syslog over a time window |
| GET | `/clusters/:id/nodes/:node/journal` | Read the node's systemd journal by line count or cursor, with Proxmox's priority, identifier, unit and kernel filters (see below) |
| GET | `/clusters/:id/nodes/:node/history` | A node's History: its own and its parts' actions (network, repositories, OSDs, storage, firewall rules, certificates), the tasks it ran, its status changes and the guests that arrived on it or left it, newest first. A guest's task, and any other entry naming a guest but a move, only with `include_guests=true`. Without `start_time` the last 7 days, or the whole History with `all_time=true`. Each source is read up to its newest 20,000 entries, all time too. A read in which a source reaches its cap lists only what it is whole for: `searched_from` gives that point, `total` counts the entries at or after it, and the same read with `end_time` set to `searched_from` lists the stretch before it. Changes seen in Proxmox that nothing on record explains are entries of kind `observed`, each listed only to a caller holding its own type's view permission in the cluster; on an audit entry, `also_changed` lists by object what the changes it explained changed beyond the fields it names, under the same permissions. Needs `view:audit` and `view:node`; a guest's entries `view:vm` or `view:container`, tasks with no audit entry `view:task` |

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
| `lastentries` | The newest N lines, 1 to 5000. The common case, and the one `syslog` cannot express. A value above 5000 is a 400, not clamped; defaults to 500 when no other bound is given. |
| `since`, `until` | Same accepted forms as above, but sent to Proxmox as **unix timestamps**, so no wall clock — and no node timezone — is involved at any point. A wall-clock string given here is read as UTC. |
| `startcursor`, `endcursor` | Opaque journal cursors, for resuming a read: `startcursor` reads the entries after the last cursor of a previous read, `endcursor` those before its first. |
| `priority` | A syslog level, `0` (emerg) to `7` (debug), with every more severe one, or a `LOW..HIGH` range. Empty is no filter. |
| `service` | A syslog-identifier glob, such as `pve*` or `postfix/*`. |
| `unit` | A systemd unit; the `.service` suffix is implied. |
| `kernel` | Kernel messages only. |
| `structured` | One record per entry instead of text lines (below). `identifiers` and `units` add the identifiers and units present, for a filter's choices. |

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

A node's firewall rule routes are listed with the other rule sets under [Firewall](#firewall); a rule `PUT` or `DELETE` there takes the rule list's `digest` — see the note below that table.

### Node Disks

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/nodes/:node/disks/list` | Live disk inventory from the node. Proxmox's filters, sent only when given: `include-partitions` also lists each disk's partitions, `skipsmart` skips the S.M.A.R.T. reads (health, wearout), `type` `unused` or `journal_disks` lists only those. Each entry also carries `used` (what uses it, `""` for nothing), `gpt`, `mounted`, `osdid` (`-1` off a Ceph OSD), `osdid_list`, `journals`, `db` and `wal` (the Ceph journals, DBs and WALs on it), `parent` (a partition's disk), `transport` (Proxmox VE 9.3), `by_id_link`, `rpm`, `vendor`, `wwn`, and `wearout`, the endurance left as Proxmox reports it |
| GET | `/clusters/:id/nodes/:node/disks/smart` | Get S.M.A.R.T. data for a disk. `healthonly` answers the health verdict alone |
| GET | `/clusters/:id/nodes/:node/disks/zfs` | List ZFS pools |
| POST | `/clusters/:id/nodes/:node/disks/zfs` | Create ZFS pool. `raidlevel` is one of Proxmox's nine (`single`, `mirror`, `raid10`, `raidz`, `raidz2`, `raidz3`, `draid`, `draid2`, `draid3`); `draid-config` (`data=N,spares=M`) goes with a dRAID level; `add_storage` also adds the pool as a storage (Proxmox then needs `Datastore.Allocate` on `/storage`); `ashift` omitted or 0 uses Proxmox's default, 12 |
| DELETE | `/clusters/:id/nodes/:node/disks/zfs/:pool` | Delete ZFS pool |
| GET | `/clusters/:id/nodes/:node/disks/lvm` | List LVM volume groups, each with `pvs`, its physical volumes (`name`, `size`, `free`, in bytes) |
| POST | `/clusters/:id/nodes/:node/disks/lvm` | Create LVM volume group |
| DELETE | `/clusters/:id/nodes/:node/disks/lvm/:vg` | Delete LVM volume group |
| GET | `/clusters/:id/nodes/:node/disks/lvmthin` | List LVM-thin pools |
| POST | `/clusters/:id/nodes/:node/disks/lvmthin` | Create LVM-thin pool |
| DELETE | `/clusters/:id/nodes/:node/disks/lvmthin/:pool` | Delete LVM-thin pool |
| GET | `/clusters/:id/nodes/:node/disks/directory` | List directory storages |
| POST | `/clusters/:id/nodes/:node/disks/directory` | Create directory storage |
| DELETE | `/clusters/:id/nodes/:node/disks/directory/:name` | Destroy a directory storage: Proxmox unmounts `/mnt/pve/:name` and removes its mount unit, a task (`dirremove`). `cleanup-disks` also wipes the disk, `cleanup-config` also removes its storage entry (`Datastore.Allocate` on `/storage`) |
| POST | `/clusters/:id/nodes/:node/disks/initgpt` | Initialize a disk with GPT. Optional `uuid` (hex digits and dashes, up to 36) is the table's GUID; omitted, Proxmox makes a random one. Proxmox refuses a partition or a disk in use |
| PUT | `/clusters/:id/nodes/:node/disks/wipe` | Wipe a disk (Proxmox allows this only for root@pam: always 403 for Nexara) |

### APT Repositories

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/nodes/:node/apt/repositories` | List APT repositories |
| PUT | `/clusters/:id/nodes/:node/apt/repositories` | Enable/disable a repository |
| POST | `/clusters/:id/nodes/:node/apt/repositories` | Add a standard Proxmox repository |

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
through `POST /clusters/:id/ha/resources`, which needs `manage:ha`) and, on a VM,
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

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/vms` | List VMs in a cluster |
| GET | `/clusters/:id/next-vmid` | The VMID Proxmox suggests for a new guest (`/cluster/nextid`: its Next Free Guest ID range, and Unique on PVE 9.3) |
| POST | `/clusters/:id/vms` | Create a new VM |
| GET | `/clusters/:id/vms/:vm_id` | Get VM details. A guest here and in the lists carries `uid` and `rtime`, Proxmox VE 9.3's guest identity: the uid Proxmox keeps across restores and migrations, and when the guest got it in this cluster (milliseconds since the epoch); `""` and `0` until reported |
| POST | `/clusters/:id/vms/:vm_id/status` | Perform action (start/stop/shutdown/reboot/reset/suspend/hibernate/resume). `hibernate` suspends the VM to disk, as Proxmox's Hibernate does, with optional `state_storage` for its saved state. Optional, each sent only when set: `overrule_shutdown` (stop: abort the VM's running shutdown first; Proxmox VE 8.2.0 or newer on its node, else `400`), `force_stop` (shutdown) and `timeout` (seconds; stop, shutdown and reboot). One given with another action is `400` |
| POST | `/clusters/:id/vms/:vm_id/clone` | Clone a VM. Without `full`, a template's clone is linked and any other VM's full. Optional, each sent only when set: `pool` (the new VM's resource pool), `description` (up to 8192 characters), `bwlimit` (KiB/s, 0 for no limit), `snapname` (clone from that snapshot) and `format` (`raw`, `qcow2` or `vmdk`, for a full clone; Proxmox refuses `storage` and `format` for a linked one) |
| POST | `/clusters/:id/vms/:vm_id/convert-to-template` | Convert VM to template |
| POST | `/clusters/:id/vms/:vm_id/clone-to-template` | Clone VM as template. Takes the same optional parameters as a clone |
| POST | `/clusters/:id/vms/:vm_id/migrate` | Migrate VM to another node. A running VM's local disks move with it (`with-local-disks`), to `target_storage` when given, else each to a storage of the same name. `skip_config_check` (Proxmox VE 9.2.33 or newer on the source node) and `with_conntrack_state` (9.0 or newer on both nodes) are sent only when set; on an older node they answer `400`. `bwlimit` (KiB/s) is sent whenever given: it overrides the datacenter's or storage's migrate limit, and `0` asks for none, which Proxmox grants only to a token that may change those limits. An HA-managed VM's migration passes on only `skip_config_check` and `with_conntrack_state` |
| GET | `/clusters/:id/vms/:vm_id/migrate` | What a migration of the VM would meet, from Proxmox's migration preconditions: `running`, `local_disks[]` (`volid`, `cdrom`, `unused`: its volumes on storage that is not shared), `moves_local_disks` (a migration now copies them) and `not_allowed_nodes`, per node the reasons Proxmox gives: `unavailable_storages`, `unavailable_resources`, `blocking_ha_resources[]` (`sid`, `cause`) and, on Proxmox VE 9.3, `guest_identity_unsupported` (`version`, `required_version`) |
| DELETE | `/clusters/:id/vms/:vm_id` | Destroy a VM. Optional query flags `purge` (also remove it from replication, HA and backup jobs) and `destroy_unreferenced_disks`, both off by default. The audit row records the flags. Its audit row lists in `volumes` the storage volumes its config held that it owned, which Proxmox frees with it (read before the destroy; `volumes_unknown: true` when the config could not be read) |
| GET | `/clusters/:id/vms/:vm_id/snapshot-capability` | Check whether the guest can be snapshotted — returns `{ "supported": bool, "blocking_volumes": [...] }` |
| GET | `/clusters/:id/vms/:vm_id/feature` | Proxmox's feature check, as its Clone window asks it: `feature` (`snapshot`, `clone` for a linked clone, `copy` for a full one) and optional `snapname` (the snapshot's, not the current state's). Answers `has_feature` and, for `clone` and `copy`, `nodes`: those holding the VM's storages and keeping its identity |
| GET | `/clusters/:id/vms/:vm_id/snapshots` | List VM snapshots |
| POST | `/clusters/:id/vms/:vm_id/snapshots` | Create a snapshot |
| DELETE | `/clusters/:id/vms/:vm_id/snapshots/:name` | Delete a snapshot. Optional query flag `force`: remove it from the configuration even if deleting its disk snapshots fails (Proxmox then skips its replication check). The audit row records it |
| POST | `/clusters/:id/vms/:vm_id/snapshots/:name/rollback` | Rollback to snapshot. Optional, each sent only when set: `start` (start the VM afterwards; a snapshot with RAM starts it anyway) and `sync_time_on_resume` (`true` or `false`: overrides the guest agent's setting for this rollback; Proxmox VE 9.2.33 or newer on the VM's node, else `400`). The audit row records them |
| GET | `/clusters/:id/vms/:vm_id/config` | Get VM configuration |
| GET | `/clusters/:id/vms/:vm_id/pending` | The VM's configuration keys with their pending changes, as Proxmox's Hardware tab reads them: per key `key`, its current `value`, the `pending` value it gets when the VM next starts, and `delete` `1` (`2` when forced) for a key queued for removal, each only when it applies. No `digest` row: the config read carries it. Revert a pending change with the config write's `revert` field (`{"fields":{"revert":"cores"}}`) |
| PUT | `/clusters/:id/vms/:vm_id/config` | Update VM configuration (a drive value carrying `import-from`, or naming a volume the guest does not have, answers `400`, as above). A `digest` the configuration no longer has answers `409` and writes nothing |
| GET | `/clusters/:id/vms/:vm_id/agent` | Get QEMU guest agent info |
| GET | `/clusters/:id/vms/:vm_id/block-jobs` | Get a running VM's QEMU block jobs |
| POST | `/clusters/:id/vms/:vm_id/disks/resize` | Resize a disk. Answers the resize task's `upid` (`status` `dispatched`), filed as a task with an audit row naming `disk` and `size`; a Proxmox VE 7 node resizes before it answers, with no task (`status` `completed`). Optional `digest` (the config read's): Proxmox checks it in the task, which then fails with "checksum mismatch" |
| POST | `/clusters/:id/vms/:vm_id/disks/move` | Move a disk to another storage |
| POST | `/clusters/:id/vms/:vm_id/disks/attach` | Allocate and attach a disk. Omit `index` to take the lowest free slot on the bus; an occupied slot, or one the VM boots from, is refused. `size` takes `500`, `"500"`, `"500G"`, `"512M"` or `"1T"` and may not exceed the target pool's total capacity |
| POST | `/clusters/:id/vms/:vm_id/disks/detach` | Detach a disk by its config key. A drive key (`ide0`–`ide3`, `sata0`–`sata5`, `scsi0`–`scsi30`, `virtio0`–`virtio15`, `efidisk0`, `tpmstate0`) parks a volume the VM owns as `unusedN`, except a cloud-init drive, which is deleted; `unused0`–`unused255` and `vmstate` delete the volume from storage if this VM owns it. Any other config key is refused |
| POST | `/clusters/:id/vms/:vm_id/media` | Change CD/DVD media (`execute:vm`; `volid` is an ISO, `<storage>:iso/<file>`, or `none`, and anything else answers `400`; optional `device` names the drive, e.g. `ide3`, and is required when the VM has several CD/DVD drives; the cloud-init drive and disks are never replaced and answer `409`) |
| PUT | `/clusters/:id/vms/:vm_id/pool` | Set VM resource pool. On Proxmox 8.1 or newer, or a version not yet known, the move is one request and accepts a nested pool id (`a/b`); older clusters make two calls and cannot take a nested id |

### VM Folders

Organize guests into folders in the Nexara inventory tree (Nexara-side only — Proxmox is untouched).

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/vm-folders` | List VM folders |
| POST | `/clusters/:id/vm-folders` | Create folder |
| PATCH | `/clusters/:id/vm-folders/:folder_id` | Update folder (PATCH, not PUT) |
| DELETE | `/clusters/:id/vm-folders/:folder_id` | Delete folder |
| PUT | `/clusters/:id/vms/:vm_id/folder` | Assign a VM to a folder |
| GET | `/clusters/:id/vm-folders/:folder_id/history` | A folder's History: its guests', each from its own create, clone or restore, and its folders' own rows, newest first. `unassigned` as the folder lists the guests in no folder. Without `start_time` the last 7 days, or the whole History with `all_time=true`. At most 500 guests, the most recently active of those the caller may open; `guests` then gives how many it follows of how many. Each source is read up to its newest 20,000 entries, all time too, the guests' own from where their newest 20,000 of every source begin, so under a `source` filter `searched_from` can be later than that source's entries alone would make it. A read in which a source reaches its cap lists only what it is whole for: `searched_from` gives that point, `total` counts the entries at or after it, and the same read with `end_time` set to `searched_from` lists the stretch before it. Changes seen in Proxmox that nothing on record explains are entries of kind `observed`, each listed only to a caller holding its own type's view permission in the cluster; on an audit entry, `also_changed` lists by object what the changes it explained changed beyond the fields it names, under the same permissions. Needs `view:audit` and `view:vm_folder`; a guest is listed only with `view:vm` or `view:container` by its type |

### Containers (LXC)

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/containers` | List containers in a cluster |
| POST | `/clusters/:id/containers` | Create a new container |
| GET | `/clusters/:id/containers/:ct_id` | Get container details, with `uid` and `rtime` as a VM has them |
| POST | `/clusters/:id/containers/:ct_id/status` | Perform action (start/stop/shutdown/reboot/suspend/resume). Optional, each sent only when set, as on a VM: `overrule_shutdown` (stop: abort the container's running shutdown first; Proxmox VE 8.2.0 or newer on its node, else `400`), `force_stop` (shutdown), `timeout` (seconds; shutdown and reboot, as Proxmox takes none on a container's stop) and `debug` (start: `true` prints LXC's debug log into the start task's log and also needs `manage:container`, as that log may show the container's environment; `false` keeps it out; an HA-managed container ignores it). One given with another action is `400` |
| POST | `/clusters/:id/containers/:ct_id/clone` | Clone a container. Optional `snapname` clones from that snapshot; Proxmox clones a running container in full only from one. Optional `pool`, `description` and `bwlimit`, as on a VM clone |
| POST | `/clusters/:id/containers/:ct_id/convert-to-template` | Convert to template |
| POST | `/clusters/:id/containers/:ct_id/clone-to-template` | Clone as template. Takes the same optional `snapname`, `pool`, `description` and `bwlimit` as a clone |
| POST | `/clusters/:id/containers/:ct_id/migrate` | Migrate container. `online` is Proxmox's restart migration (the container is shut down, moved and started on the target), which a running container needs: LXC has no live migration. Optional, each sent only when given: `target_storage` (where its volumes on local storage go; else each keeps a storage of the same name), `timeout` (seconds the restart migration waits for the shutdown; Proxmox's default 180), `bwlimit` (as on a VM) and `skip_config_check` (Proxmox VE 9.2.33 or newer on the source node, else `400`). An HA-managed container's migration passes on only `skip_config_check`, and drops `target_storage`, `timeout` and `bwlimit` |
| GET | `/clusters/:id/containers/:ct_id/migrate` | What a migration of the container would meet, as for a VM: `running` and `not_allowed_nodes` (`blocking_ha_resources`, `guest_identity_unsupported`). Proxmox VE 9.0 or later: an older node has no such route, and this answers `502` with Proxmox's message |
| DELETE | `/clusters/:id/containers/:ct_id` | Destroy a container; takes the same `purge` and `destroy_unreferenced_disks` flags as a VM destroy. Its audit row lists its own volumes in `volumes`, as a VM destroy does |
| GET | `/clusters/:id/containers/:ct_id/snapshot-capability` | Check whether the container can be snapshotted — returns `{ "supported": bool, "blocking_volumes": [...] }` |
| GET | `/clusters/:id/containers/:ct_id/feature` | As for a VM; `nodes` are those keeping the container's identity, and absent for `snapshot` and before pve-container 6.1.25 (Proxmox VE 9.3) |
| GET | `/clusters/:id/containers/:ct_id/snapshots` | List snapshots |
| POST | `/clusters/:id/containers/:ct_id/snapshots` | Create a snapshot |
| DELETE | `/clusters/:id/containers/:ct_id/snapshots/:name` | Delete a snapshot. Takes the same `force` flag as a VM's |
| POST | `/clusters/:id/containers/:ct_id/snapshots/:name/rollback` | Rollback to snapshot. Optional `start` starts the container afterwards |
| GET | `/clusters/:id/containers/:ct_id/config` | Get container configuration. Without `manage:container` its env (`env` and the raw `lxc.environment` lines) reads `**********`, and the `digest`, which a guess at the env could be tested against, is left out |
| PUT | `/clusters/:id/containers/:ct_id/config` | Update container config. A `digest` the configuration no longer has answers `409` and writes nothing |
| POST | `/clusters/:id/containers/:ct_id/disks/resize` | Resize a container disk. Answers the resize task's `upid`, filed as for a VM. Optional `digest` (the config read's): one the configuration no longer has answers `409` and nothing is resized |
| POST | `/clusters/:id/containers/:ct_id/volumes/move` | Move a volume |
| GET | `/clusters/:id/containers/:ct_id/interfaces` | The live addresses of a running container's interfaces, DHCP and SLAAC ones included, as Proxmox reads them inside it: `name`, `hardware-address` and `ip-addresses` (`ip-address`, `ip-address-type` `ipv4` or `ipv6`, `prefix`), as for a VM's guest agent. An empty list for a stopped container. Proxmox VE 8.1 or later: an older node has no such route, and this answers `502` with Proxmox's message. Before pve-container 5.2.0 (Proxmox VE 8.1 and early 8.2) Proxmox answers it on the node Nexara connects to, so a container on another node lists none |

### Guest Snapshots (central inventory)

Cluster-wide snapshot inventory collected by the snapshot sync loop, so the
snapshots page doesn't have to fan out to every guest. Access is split per
row: QEMU rows require `view:vm` on the row's cluster, LXC rows
`view:container`.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/guest-snapshots` | List every guest snapshot the caller may see, across all clusters (optional `?cluster_id=` filter) |
| POST | `/clusters/:id/guest-snapshots/resync` | Re-read one guest's snapshots from Proxmox — body `{ "vmid": 101 }`. Rate-limited to 30/min/IP on top of the general limiter |

### Storage

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/storage` | List storage in a cluster |
| POST | `/clusters/:id/storage` | Create storage. With `pbs_server_id`, a pbs storage connects with that registered PBS server's address, port, fingerprint and token. The server must be attached to this cluster, whose API URL must be the one it had when the server's token was entered, and the caller needs `manage:pbs` on the server too |
| GET | `/clusters/:id/nodes/:node/storage` | List the storages a node sees, as Proxmox's `GET /nodes/{node}/storage`: `storage`, `type`, `content`, `enabled`, `active`, `shared`, `total`, `used`, `avail`. Filters `content` (a list), `target_node` (only the shared storages both nodes reach), `enabled`; `format=1` adds each enabled storage's `formats` (`supported`, `default`), from Proxmox's `formats` or its older `format` tuple, and `select_existing`. Needs `view:storage`; Proxmox leaves out a storage the token may not audit |
| GET | `/clusters/:id/storage/:sid/config` | Get storage configuration: the fields Nexara models, and in `other` every other key Proxmox returned for the storage (a plugin's own included), as text. Credentials never: a password and a keyring are blanked, and a key whose name looks like a credential is left out of `other`; a read that withheld a value also leaves out `digest` |
| PUT | `/clusters/:id/storage/:sid` | Update storage. `delete` clears settings; `digest` (from `GET .../config`) makes Proxmox refuse the write with a 409 when the configuration changed since |
| DELETE | `/clusters/:id/storage/:sid` | Delete storage |
| GET | `/clusters/:id/storage/:sid/content` | List storage content: each volume's `volid`, `format`, `size`, `ctime`, `content` and `vmid`, and, as Proxmox lists them, `vtype` (`vm-vol`, `vm-state`, `ct-vol`), a linked clone's `parent`, `used`, `approximate_size` (in place of `size` where Proxmox can only estimate it, as for an inactive qcow2 LV on LVM), and a backup's `notes` (first line), `protected`, `encrypted` and `verify_state` (`ok` or `failed`; PBS only). Needs `view:storage`, as Proxmox's Datastore.Audit |
| POST | `/clusters/:id/storage/:sid/upload` | Upload a file, as multipart/form-data with the fields in the order `content`, `filesize`, `checksum-algorithm`, `checksum`, `file`. `checksum-algorithm` (`md5`, `sha1`, `sha224`, `sha256`, `sha384`, `sha512`) and `checksum` go together or not at all (else 400); Proxmox's task then checks the file and fails on a mismatch |
| DELETE | `/clusters/:id/storage/:sid/content/*` | Delete content. A disk image whose guest still exists is refused with 409 (as Proxmox's own GUI does), unless the store is local and that guest lives on another node; a failed guest lookup answers 503 |
| POST | `/clusters/:id/storage/:sid/oci-pull` | Pull an OCI image as a container template |
| POST | `/clusters/:id/storage/:sid/download-url` | Download a file from a URL to storage, on the node the storage row names. `checksum_algorithm` takes `md5`, `sha1`, `sha224`, `sha256`, `sha384` or `sha512`; Proxmox decompresses (`decompression_algorithm`) an ISO only |
| POST | `/clusters/:id/storage/:sid/appliances` | Download a turnkey appliance, on the node the storage row names |
| GET | `/clusters/:id/storage/:sid/appliances` | List the appliance templates of the storage's node, the one a download runs on (`view:storage`). Each node keeps its own catalogue |
| GET | `/clusters/:id/appliances` | List the appliance templates of the first online node |
| GET | `/clusters/:id/scan/iscsi` | Discover iSCSI targets on a portal — `?portal=<host[:port]>`; each item is `{ "target", "portal" }`. **Requires `manage:storage`** (node-side network probe) |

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

| Method | Path | Description |
|--------|------|-------------|
| POST | `/clusters/:id/import-metadata` | Parse guest metadata (CPU, memory, disks, OS) from an importable source |
| GET | `/clusters/:id/query-url-metadata` | Probe a download URL for filename, size and MIME type from `node` (empty or omitted: the first online node) — **requires `manage:storage`** (node-side network primitive). `verify-certificates=0` queries a host whose certificate Proxmox does not trust; omitted, Proxmox verifies |
| GET | `/clusters/:id/vm-import-sources` | List registered import sources |
| GET | `/clusters/:id/vm-import-sources/content` | List importable content across sources |
| POST | `/clusters/:id/vm-import-sources/esxi` | Register an ESXi/vCenter source |
| POST | `/clusters/:id/vm-import-sources/enable-content` | Enable `import` content on an existing storage — **requires `manage:storage`** |
| DELETE | `/clusters/:id/vm-import-sources/:storage` | Unregister an import source (only accepts import-source storages): an ESXi source or a store holding only imports is deleted; a store holding other content too loses only its `import` content type, which also **requires `manage:storage`**; `409` while one of Nexara's pending or running imports reads from it |
| GET | `/clusters/:id/vm-imports` | List import jobs |
| POST | `/clusters/:id/vm-imports` | Start an import — also **requires `manage:vm`**, since it creates a VM (`start_after` and `live_import` need `execute:vm` as well, as above) |
| GET | `/clusters/:id/vm-imports/:id` | Get import job status |
| POST | `/clusters/:id/vm-imports/:id/cancel` | Cancel an import (optionally deleting the partially created VM, which also **requires `delete:vm`**; cancelling a live import also **requires `execute:vm`**, since its VM stops with it; `delete_vm` destroys nothing for an import whose create has not reached Proxmox) |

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

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/guest-tools/config` | Get the cluster's Windows guest tools update policy |
| PUT | `/clusters/:id/guest-tools/config` | Update the cluster's Windows guest tools update policy |
| GET | `/clusters/:id/guest-tools/guests` | List Windows guests with installed guest tools versions and update state |
| POST | `/clusters/:id/guest-tools/guests/:vmid/detect` | Probe a guest for its installed guest tools version |
| PUT | `/clusters/:id/guest-tools/guests/:vmid/policy` | Pin a version or exclude a guest from guest tools updates |
| POST | `/clusters/:id/guest-tools/guests/:vmid/update` | Stage a guest tools update for next boot, or run it now |
| DELETE | `/clusters/:id/guest-tools/guests/:vmid/update` | Cancel a staged guest tools update |

### virtio-win ISOs

Acquires the ISO an update installs from. Gated on the **storage** grants
(`view:storage` / `manage:storage`) rather than the guest-tools ones, because
downloading writes into a Proxmox storage.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/virtio-win/releases` | List known upstream virtio-win releases |
| GET | `/virtio-win/mirror` | Get the instance-wide download source |
| PUT | `/virtio-win/mirror` | Point downloads at a mirror, for air-gapped installs (`manage:settings`) |
| GET | `/clusters/:id/virtio-win/config` | Get the cluster's virtio-win auto-download policy |
| PUT | `/clusters/:id/virtio-win/config` | Update the cluster's virtio-win auto-download policy |
| GET | `/clusters/:id/virtio-win/downloads` | List virtio-win download history for the cluster |
| POST | `/clusters/:id/virtio-win/check` | Run the cluster's check now, off-schedule |
| POST | `/clusters/:id/virtio-win/download` | Download a virtio-win ISO to the configured storage now |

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

### Resource Pools

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/pools` | List resource pools |
| POST | `/clusters/:id/pools` | Create pool |
| GET | `/clusters/:id/pools/:pool_id` | Get pool details |
| PUT | `/clusters/:id/pools/:pool_id` | Update pool. `vms`, `storage` and `network` are comma-separated lists to add, or with `delete=1` to remove; `network` takes VNets on PVE 9.3. `allow-move=1` lets a guest that is in another pool join, leaving that pool first (Proxmox then also needs `Pool.Allocate` on it); it is sent to PVE 8.1 and later, and an older cluster refuses such a guest. Its audit row names the guests, storages and VNets it added or removed, and carries `comment_changed: true` when it set the comment, never the text; a guest moved out of another pool also gets a `set_pool` row naming both pools |
| DELETE | `/clusters/:id/pools/:pool_id` | Delete pool |

Creating a pool whose id is exactly `.` or `..` is refused with `400`. That is
Nexara's rule, not Proxmox's — its pool-id format admits both — and it exists
because no browser can send either as a path segment, so the pool could never
be read, edited or deleted here afterwards.

### Proxmox Access Control

Manages a **cluster's own** Proxmox users, API tokens, groups, roles and ACLs —
distinct from Nexara's local users and roles under `/rbac` and `/admin`.

Reads need `view:access`; writes need `manage:access`, which is granted only to
the built-in Admin role by default (it can mint a token with cluster-wide
Administrator rights, which bypasses Nexara's own RBAC).

Realms are read-only: creating or editing one requires the `Realm.Allocate`
privilege, which no bundled Proxmox role except `Administrator` carries. A realm's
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

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/access/users` | List Proxmox users, each with its groups and its API tokens' metadata (`tokens`: `userid`, `tokenid`, `comment`, `expire`, `privsep`; never a secret) |
| POST | `/clusters/:id/access/users` | Create a Proxmox user. `comment` takes up to 2048 characters and `firstname` and `lastname` up to 1024, as in Proxmox |
| GET | `/clusters/:id/access/users/:userid` | Get a Proxmox user |
| PUT | `/clusters/:id/access/users/:userid` | Update a Proxmox user, with the create's limits. `append` requires `groups`, as Proxmox does (400 without it) |
| DELETE | `/clusters/:id/access/users/:userid` | Delete a user with its tokens, second factors, group memberships and ACL entries. `root@pam` is refused with **409** whatever `force` says, as Proxmox's own console refuses it |
| GET | `/clusters/:id/access/users/:userid/tokens` | List a user's API tokens |
| GET | `/clusters/:id/access/users/:userid/tokens/:tokenid` | Get token metadata (never the secret) |
| POST | `/clusters/:id/access/users/:userid/tokens/:tokenid` | Mint an API token — returns the secret **once** |
| PUT | `/clusters/:id/access/users/:userid/tokens/:tokenid` | Update a token, or regenerate its secret. Answers in the create's shape: `info` holds the token as stored, and `value` and `full-tokenid` are set only when it was regenerated. An empty `comment` clears the stored one from Proxmox VE 9.0.4 (pve-access-control 9.0.4); before it Proxmox keeps it |
| DELETE | `/clusters/:id/access/users/:userid/tokens/:tokenid` | Revoke an API token |
| GET | `/clusters/:id/access/token-policy` | The datacenter token policy (Proxmox VE 9.3): `{"token_policy": {…} \| null, "now": <seconds>}`. `token_policy` carries `require-expiry`, `max-lifetime`, `default-to-max-lifetime`, `disallow-expiry-extension`, `allow-extension-on-regenerate` and `require-privilege-separation`, and is `null` when none is set and on an older Proxmox; `now` is Nexara's clock |
| GET | `/clusters/:id/access/groups` | List groups |
| POST | `/clusters/:id/access/groups` | Create a group |
| GET | `/clusters/:id/access/groups/:groupid` | Get a group and its members |
| PUT | `/clusters/:id/access/groups/:groupid` | Update a group |
| DELETE | `/clusters/:id/access/groups/:groupid` | Delete a group |
| GET | `/clusters/:id/access/roles` | List roles and their privileges |
| POST | `/clusters/:id/access/roles` | Create a custom role |
| GET | `/clusters/:id/access/roles/:roleid` | Get one role's privilege map |
| PUT | `/clusters/:id/access/roles/:roleid` | Replace or extend a role's privileges |
| DELETE | `/clusters/:id/access/roles/:roleid` | Delete a custom role |
| GET | `/clusters/:id/access/acl` | List access control entries |
| PUT | `/clusters/:id/access/acl` | Grant, or revoke with `"delete": true` |
| GET | `/clusters/:id/access/domains` | List authentication realms (read-only) |
| GET | `/clusters/:id/access/domains/:realm` | Get one realm's configuration without its secrets (read-only; fields above) |
| GET | `/clusters/:id/access/permissions` | Report what a credential may do, as path → privilege → propagate: Nexara's own cluster token, or with `userid` (a user or a full token id, 129 characters at most) that one, which Proxmox answers only with `Sys.Audit` on `/access` unless it is Nexara's own token. `path` (absolute, 256 at most) narrows it to one ACL path |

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

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/metrics` | Get cluster historical metrics |
| GET | `/clusters/:id/vms/:vm_id/metrics` | Get VM historical metrics |
| GET | `/clusters/:id/nodes/:node_id/metrics` | Get node historical metrics |
| GET | `/clusters/:id/vms/:vm_id/pressure` | Get VM pressure stall history (Proxmox VE 9) |
| GET | `/clusters/:id/nodes/:node_id/pressure` | Get node pressure stall history (Proxmox VE 9) |

### Ceph

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/ceph/status` | Get Ceph cluster status: health and its checks, capacity and I/O (`pgmap`), OSD and monitor counts. `pgmap.pgs_by_state` lists each PG state with its count, `[{"state_name": "active+clean", "count": 97}]`, in Ceph's own state strings and order; every PG is clean when every state holds both `active` and `clean`. A check Ceph has muted carries `muted: true` and comes after the live ones (Ceph leaves it out of `health.status`, and the dashboard's health issues leave it out too); from Proxmox VE 9.2 each check also carries `blocks_restart`, per daemon type (`osd`, `mon`, `mgr`, `mds`) whether it refuses that type's restart. `health.mutes` lists Ceph's mutes (`code`, `summary`, `ttl` when the mute ends, `sticky`). `pgmap` adds, while Ceph reports them, `degraded_objects`, `misplaced_objects` and `unfound_objects` with their `_total`s, `recovering_bytes_per_sec` and `recovering_objects_per_sec`. `osdmap.full` and `nearfull` are also set by an unmuted `OSD_FULL` or `OSD_NEARFULL` check, since current Ceph reports fullness only that way. Read from Proxmox's node-free `/cluster/ceph/status` |
| GET | `/clusters/:id/ceph/osds` | List OSDs, flattened out of the CRUSH tree: `id`, `name`, `host`, `status`, `up`, `in` and `crush_weight`, and, when Proxmox reports them, `device_class`, `osdtype` (`bluestore` or `filestore`), `blfsdev`, `dbdev`, `waldev`, `reweight`, `pgs`, `total_space` and `bytes_used` (bytes), `percent_used` (0–100), `apply_latency_ms`, `commit_latency_ms`, `ceph_version`, `ceph_version_short` and `host_version` (the Ceph version installed on the OSD's host) |
| GET | `/clusters/:id/ceph/pools` | List Ceph pools: `size`, `min_size`, `pg_num` and `pg_autoscale_mode`, the rule as `crush_rule` (its id) and `crush_rule_name`, `type` (`replicated`, `erasure` or `unknown`), and, when Proxmox reports them, `pg_num_min`, `pg_num_final` (the autoscaler's optimal count), `target_size` (bytes), `target_size_ratio` and `application_metadata` (Ceph's applications, `{"rbd": {}}`) |
| GET | `/clusters/:id/ceph/monitors` | List monitors: `name`, `host`, `addr` and `rank`, `quorum`, `state` (`running` in the quorum, `stopped` with its unit enabled but out of the quorum, `unknown`), `ceph_version` and `ceph_version_short`, and whether its systemd unit is enabled (`service`) and its data directory exists (`direxists`) on the host |
| GET | `/clusters/:id/ceph/fs` | List CephFS: `name`, `metadata_pool` and `data_pool` (the first), and from Proxmox VE 9.2 `metadata_pool_id`, `data_pools` (every data pool) and `data_pool_ids` |
| GET | `/clusters/:id/ceph/rules` | List CRUSH rules |
| GET | `/clusters/:id/ceph/pool-defaults` | The cluster's default pool `size` and `min_size` (`osd_pool_default_size`, `osd_pool_default_min_size`), `null` where none is set, as Proxmox's pool Create window reads them. The token needs `Sys.Audit` on `/`; Proxmox VE 8.0 has no such read |
| POST | `/clusters/:id/ceph/pools` | Create Ceph pool: `name`, `size` (1–7) and `pg_num` (1–32768), and optionally `min_size` (up to 7), `application`, `crush_rule_name`, `pg_autoscale_mode`, `pg_num_min`, `target_size`, `target_size_ratio` and `add_storages` (also add an RBD storage of the pool's name, which must then be a storage ID; the token needs `Datastore.Allocate` on `/storage`). Proxmox runs this in a background worker, so it answers `202` with the task `upid` — the pool does not exist yet |
| DELETE | `/clusters/:id/ceph/pools/:name` | Delete Ceph pool and its data. Also a background worker: `202` with the task `upid`; the task fails while a storage that uses the pool holds disks. `?remove_storages=1` also removes the storages Proxmox manages for the pool, as Proxmox's own Destroy always does (an external one, with monitor hosts, is kept; the token needs `Datastore.Allocate` on `/storage`) |
| PUT | `/clusters/:id/ceph/pools/:name` | Change a pool's settings: `size` and `min_size` (1–7), `pg_num` (1–32768), `pg_num_min` (up to 32768), `pg_autoscale_mode` (`on`, `off`, `warn`), `crush_rule_name` (sent to Proxmox as `crush_rule`), `application` (`rbd`, `cephfs`, `rgw`), `target_size` (bytes, or with a `K`/`M`/`G`/`T` unit) and `target_size_ratio`, each sent only when supplied; `0` clears a target. Proxmox sets `size` first, skips a value the pool already has, and ignores `size` and the rule on an erasure-coded pool. A background worker (`cephsetpool`): `202` with the task `upid` |
| GET | `/clusters/:id/ceph/pools/:name/status` | One pool's settings, as Proxmox's pool Edit window reads them: `size`, `min_size`, `pg_num`, `pgp_num`, `pg_autoscale_mode`, the rule by name as `crush_rule_name`, and `pg_num_min`, `target_size` (bytes) and `target_size_ratio` when set |
| GET | `/clusters/:id/ceph/osds/:osd_id/preflight?action=` | Redundancy verdict for a proposed OSD action (`out` by default), cross-referencing OSD counts against pool `size`/`min_size`. A pool-config read failure does not block it — the gap is flagged instead. For `stop` and `restart` the answer also carries `ceph_safety` (`asked`, `safe`, `status`, `error`): Ceph's own `cmd-safety` verdict, asked of the OSD's host (the token needs `Sys.Audit` on `/`); `asked` is false for an OSD that is already down |
| POST | `/clusters/:id/ceph/osds/:osd_id/in` | Mark OSD in |
| POST | `/clusters/:id/ceph/osds/:osd_id/out` | Mark OSD out |
| POST | `/clusters/:id/ceph/osds/:osd_id/start` | Start OSD daemon |
| POST | `/clusters/:id/ceph/osds/:osd_id/stop` | Stop OSD daemon. For an OSD that is up, Ceph is asked first: **409** `ceph_not_ok_to_stop` with Ceph's text when it says no, **503** `ceph_safety_unavailable` when it could not be asked. Body `override_ceph_safety: true` proceeds anyway and is recorded in the audit entry with Ceph's verdict |
| POST | `/clusters/:id/ceph/osds/:osd_id/restart` | Restart OSD daemon. Asked and overridden as for stop |
| GET | `/clusters/:id/ceph/metrics` | Get Ceph historical metrics |
| GET | `/clusters/:id/ceph/osds/metrics` | The latest sample the collector stored for each OSD: `osd_id`, `osd_name`, `host`, `status_up`, `status_in` and `crush_weight`, with its `time` |
| GET | `/clusters/:id/ceph/pools/metrics` | The latest sample the collector stored for each pool: `pool_id`, `pool_name`, `size`, `min_size`, `pg_num`, `bytes_used` and `percent_used` (a fraction of 1), with its `time`. `read_ops_sec`, `write_ops_sec`, `read_bytes_sec` and `write_bytes_sec` are always 0: Proxmox reports no per-pool client I/O |

### Networking

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/networks` | List all network interfaces |
| GET | `/clusters/:id/networks/:node` | List node network interfaces. `?type=` lists only those Proxmox's filter gives: an interface type (`bridge`, `bond`, `eth`, `alias`, `vlan`, `fabric`, `OVSBridge`, `OVSBond`, `OVSPort`, `OVSIntPort`, `vnet`), `any_bridge` (the Linux and OVS bridges and the SDN VNets the token may use), `any_local_bridge` (the bridges alone) or `include_sdn` (every interface, with the VNets and SDN fabrics) |
| GET | `/clusters/:id/networks/:node/pending` | The node's pending network changes: `{pending, diff}`, `diff` being Proxmox's diff of the staged configuration against the running one (`view:network`; the read is bounded at 10 seconds) |
| GET | `/clusters/:id/networks/:node/:iface` | One interface as Proxmox's editor loads it, from the pending configuration if there is one (`view:network`). `vrf-readonly` is `1` on an SDN fabric's interface: a VRF it has can be removed, none can be set |
| POST | `/clusters/:id/networks/:node` | Create network interface. Proxmox's create takes no `method`, `method6`, `bridge_stp` or `bridge_fd` (it sets the methods from the addresses), so they are a 400 here, before anything is sent. `vrf` (1 to 15 characters, a letter, digit or `_` first, then also `.` and `-`) and `ip-forward` (boolean, `false` the explicit off) need pve-manager 9.2.34 on the node: a node known to be older is answered 400 naming the version, before Proxmox is asked. Proxmox refuses a VRF on an OVS port or bond, on a bridge, bond or OVS bond member, and on an SDN fabric's interface |
| PUT | `/clusters/:id/networks/:node/:iface` | Update network interface. A setting left out keeps its value, `autostart` and the IPv4/IPv6 addresses included (Nexara reads the interface first and re-sends the addresses; a failed read writes nothing and its error status passes through: 400 or 403, 502 for a Proxmox failure). A DHCP or SLAAC family still becomes manual on any edit, as Proxmox sets the method from the addresses sent. Clear a setting by naming it in `delete`, which also resets `bridge_stp` and `bridge_fd`; as on create, they and `method`, `method6` cannot be set. `vrf` and `ip-forward` as on create (`delete` takes either on any node); on an SDN fabric's interface Proxmox refuses a VRF other than the one it has, and `delete` removes that |
| DELETE | `/clusters/:id/networks/:node/:iface` | Delete network interface |
| POST | `/clusters/:id/networks/:node/apply` | Apply network config. `regenerate-frr` (boolean): whether the reload regenerates the node's FRR configuration; left out, Proxmox regenerates it when the running SDN configuration has FRR parts. It needs pve-manager 9.0.0 on the node: a node known to be older is answered 400 naming the version, before Proxmox is asked |
| POST | `/clusters/:id/networks/:node/revert` | Revert network config |

### Firewall

Reads take `view:network`, adds and edits `manage:network`, and every delete `delete:network`, on the cluster.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/firewall/rules` | List cluster firewall rules |
| POST | `/clusters/:id/firewall/rules` | Create firewall rule |
| PUT | `/clusters/:id/firewall/rules/:pos` | Update firewall rule |
| DELETE | `/clusters/:id/firewall/rules/:pos` | Delete firewall rule |
| GET | `/clusters/:id/firewall/options` | Get the cluster firewall's options and their `digest`: `enable` (above 1, the anti-lockout timestamp Proxmox keeps for 60 seconds), `ebtables` as a boolean, `policy_in`, `policy_out`, `policy_forward` (Proxmox VE 8.3 and later) and `log_ratelimit` |
| PUT | `/clusters/:id/firewall/options` | Set the cluster firewall's options: `enable` and `ebtables` as `0`/`1`, the three policies, `log_ratelimit` (`enable=<0\|1>,rate=<N>/<second\|minute\|hour\|day>,burst=<0-10000>`; Proxmox refuses a limit iptables cannot apply), `delete` (options to reset) and `digest` (`409` if the options changed); each only when given. `log_level_in`/`log_level_out` are node and guest options and are refused |
| GET | `/clusters/:id/firewall/refs` | List the aliases and IP sets a rule may name (`type=alias` or `ipset` keeps one kind) |
| GET | `/clusters/:id/firewall/macros` | List the rule macros, with their descriptions |
| GET | `/clusters/:id/vms/:vm_id/firewall/rules` | List guest (VM or container) firewall rules — `:vm_id` is the Proxmox VMID |
| POST | `/clusters/:id/vms/:vm_id/firewall/rules` | Create guest (VM or container) firewall rule |
| PUT | `/clusters/:id/vms/:vm_id/firewall/rules/:pos` | Update guest (VM or container) firewall rule |
| DELETE | `/clusters/:id/vms/:vm_id/firewall/rules/:pos` | Delete guest (VM or container) firewall rule |
| GET | `/clusters/:id/vms/:vm_id/firewall/options` | Get a guest's firewall options and their `digest` (`enable`, `dhcp`, `ndp`, `radv`, `macfilter`, `ipfilter` as booleans; `policy_in`, `policy_out`, `log_level_in`, `log_level_out`) |
| PUT | `/clusters/:id/vms/:vm_id/firewall/options` | Set a guest's firewall options: the flags as `0`/`1`, the policies and log levels, `delete` (options to reset) and `digest` (`409` if the options changed); each only when given |
| GET | `/clusters/:id/vms/:vm_id/firewall/refs` | List the aliases and IP sets a guest's rules may name, the cluster's and its own (`type=alias` or `ipset`) |
| GET | `/clusters/:id/nodes/:node/firewall/rules` | List node firewall rules |
| POST | `/clusters/:id/nodes/:node/firewall/rules` | Create node firewall rule |
| PUT | `/clusters/:id/nodes/:node/firewall/rules/:pos` | Update node firewall rule |
| DELETE | `/clusters/:id/nodes/:node/firewall/rules/:pos` | Delete node firewall rule |
| GET | `/clusters/:id/nodes/:node/firewall/log` | Get a page of the node's firewall log, with `total` — see [Reading node logs](#reading-node-logs) |
| GET | `/clusters/:id/firewall/aliases` | List firewall aliases |
| POST | `/clusters/:id/firewall/aliases` | Create alias |
| PUT | `/clusters/:id/firewall/aliases/:name` | Update alias |
| DELETE | `/clusters/:id/firewall/aliases/:name` | Delete alias; an optional `digest` of the alias list in the query (`409` if it changed) |
| GET | `/clusters/:id/firewall/ipset` | List IP sets |
| POST | `/clusters/:id/firewall/ipset` | Create IP set |
| PUT | `/clusters/:id/firewall/ipset/:name` | Rename an IP set (`rename`, the new name) or change its `comment`, with an optional `digest`; rules that name the old set are not updated |
| DELETE | `/clusters/:id/firewall/ipset/:name` | Delete an IP set: Proxmox refuses one with entries unless `force=true`, which deletes them too |
| GET | `/clusters/:id/firewall/ipset/:name/entries` | List IP set entries |
| POST | `/clusters/:id/firewall/ipset/:name/entries` | Add IP set entry |
| PUT | `/clusters/:id/firewall/ipset/:name/entries/:cidr` | Change an entry's `nomatch` and `comment`; Proxmox replaces both, so one left out is sent as the entry has it (`digest` optional) |
| DELETE | `/clusters/:id/firewall/ipset/:name/entries/:cidr` | Delete IP set entry; an optional `digest` of the set's entries in the query (`409` if they changed) |
| GET | `/clusters/:id/firewall/groups` | List security groups |
| POST | `/clusters/:id/firewall/groups` | Create security group |
| PUT | `/clusters/:id/firewall/groups/:group` | Rename a security group (`rename`, the new name) or change its `comment`, with an optional `digest` of the group list (`409` if it changed); Proxmox renames the group in every rule that uses it, the cluster's, the nodes' and the guests' |
| DELETE | `/clusters/:id/firewall/groups/:group` | Delete an empty security group (Proxmox refuses one with rules) |
| GET | `/clusters/:id/firewall/groups/:group/rules` | List group rules |
| POST | `/clusters/:id/firewall/groups/:group/rules` | Create group rule |
| PUT | `/clusters/:id/firewall/groups/:group/rules/:pos` | Update group rule |
| DELETE | `/clusters/:id/firewall/groups/:group/rules/:pos` | Delete group rule |
| GET | `/clusters/:id/firewall/log` | Get a page of one node's (`node`) firewall log, with `total`, as the node route |

A firewall rule create's or update's audit row records the rule it sent, with
`comment_set` (whether the rule has a comment) in place of the comment's text.

A rule's `type` is `in`, `out`, `forward` (Proxmox VE 8.3 and later; not in a guest's rules) or `group`, and `icmp-type` narrows an `icmp`, `icmpv6` or `ipv6-icmp` rule to one message type. A rule listing also returns `icmp-type`, `ipversion` and, for a rule Proxmox could not parse, `errors` (each field's message); Proxmox skips such a rule.

A rule `PUT` changes only the fields it carries. A field left out is unchanged (`enable` included: omitting it no longer disables the rule), and `source`, `dest`, `sport`, `dport`, `proto`, `macro`, `log`, `iface`, `icmp-type` or `comment` sent as an empty string is cleared. `type` and `action` cannot be cleared. `moveto` moves the rule instead, in front of the rule at that position (past the last, to the end); the rest of such a request is not sent, as Proxmox ignores it. An alias `PUT` likewise keeps an omitted `cidr` or `comment` (so a rename needs no `cidr`; Nexara reads the alias first so this holds on every Proxmox version) and clears a `comment` sent as an empty string. It takes an optional `digest`; without one, the digest of the alias list read just before the write is used, and a change in between answers `409 conflict`.

Rules are addressed by position, so every rule listing returns a `digest` on each rule — one value for the whole list. Send it back as `digest` — in a rule `PUT`'s body, or in a rule `DELETE`'s query string — and the write is refused with `409 conflict` if the list has changed since it was read, instead of changing whichever rule now sits at that position. Omitted or empty, the write is unconditional.

### Firewall Templates

| Method | Path | Description |
|--------|------|-------------|
| GET | `/firewall-templates` | List templates |
| POST | `/firewall-templates` | Create template |
| GET | `/firewall-templates/:id` | Get template |
| PUT | `/firewall-templates/:id` | Update template |
| DELETE | `/firewall-templates/:id` | Delete template |
| POST | `/clusters/:id/firewall-templates/:id/apply` | Apply template to cluster |

### SDN (Software-Defined Networking)

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/sdn/zones` | List SDN zones. `pending=true`: the applied values, each change not yet applied under `pending` and the zone's `state` (new, changed, deleted; a deleted zone is still listed); `running=true`: the applied configuration alone |
| GET | `/clusters/:id/sdn/zones/:zone` | One zone as edited, with the `digest` an update sends back (Proxmox answers it only with SDN.Allocate on the zone). Also carries a simple zone's read-only `dedicated-vrf`, `route` and `ct-zone` |
| POST | `/clusters/:id/sdn/zones` | Create zone. Besides the shared settings: `dhcp` (dnsmasq, simple zones), EVPN's `exitnodes-primary` (a node of the cluster), `exitnodes-local-routing`, `rt-import` and `secondary-controllers` (an array, one controller each), VXLAN's `fabric` and `vxlan-port`, and `bridge-disable-mac-learning`; `mtu` up to 65535 |
| PUT | `/clusters/:id/sdn/zones/:zone` | Update zone: the create's settings, a flag sent as 0 or an empty `secondary-controllers` clears it. `digest`: the read's; a stale one is 409 |
| DELETE | `/clusters/:id/sdn/zones/:zone` | Delete zone |
| GET | `/clusters/:id/sdn/vnets` | List VNets; `pending` and `running` as for zones |
| GET | `/clusters/:id/sdn/vnets/:vnet` | One VNet as edited, with its `digest` |
| POST | `/clusters/:id/sdn/vnets` | Create VNet |
| PUT | `/clusters/:id/sdn/vnets/:vnet` | Update VNet. `digest`: the read's; a stale one is 409 |
| DELETE | `/clusters/:id/sdn/vnets/:vnet` | Delete VNet; Proxmox refuses while it has subnets |
| GET | `/clusters/:id/sdn/vnets/:vnet/subnets` | List subnets, each with the `cidr`, `zone`, `network` and `mask` Proxmox derives from its id; `pending` and `running` as for zones |
| GET | `/clusters/:id/sdn/vnets/:vnet/subnets/:subnet` | One subnet as edited, with its `digest` |
| POST | `/clusters/:id/sdn/vnets/:vnet/subnets` | Create subnet. `dnszoneprefix`: the prefix of its hosts' DNS names under the zone's domain |
| PUT | `/clusters/:id/sdn/vnets/:vnet/subnets/:subnet` | Update subnet. `digest`: the read's; a stale one is 409 |
| DELETE | `/clusters/:id/sdn/vnets/:vnet/subnets/:subnet` | Delete subnet |
| PUT | `/clusters/:id/sdn/apply` | Apply SDN config |
| GET | `/clusters/:id/sdn/apply-impact` | Per non-offline node: whether it holds a staged network change (with its diff) that an SDN apply would also apply, or an error if it could not be read |
| GET | `/clusters/:id/sdn/controllers` | List SDN controllers; `pending` and `running` as for zones |
| GET | `/clusters/:id/sdn/controllers/:controller` | One controller as edited, with its `digest` (Proxmox answers it only with SDN.Allocate on the controller) |
| POST | `/clusters/:id/sdn/controllers` | Create controller. BGP's `ebgp` and `bgp-multipath-as-path-relax`, EVPN's `bgp-mode`, `peer-group-name` and `fabric`, and both kinds' `route-map-in` and `route-map-out` (an empty one is not sent) |
| PUT | `/clusters/:id/sdn/controllers/:controller` | Update controller: the create's settings; a flag sent as 0 clears it. `digest`: the read's; a stale one is 409 |
| DELETE | `/clusters/:id/sdn/controllers/:controller` | Delete controller |
| GET | `/clusters/:id/sdn/ipams` | List IPAMs |
| POST | `/clusters/:id/sdn/ipams` | Create IPAM. `fingerprint`: the SHA-256 fingerprint of a self-signed NetBox or phpIPAM certificate; `section` is phpIPAM's |
| PUT | `/clusters/:id/sdn/ipams/:ipam` | Update IPAM; `delete` clears `fingerprint` (Proxmox keeps `url`, `token` and `section`, which it requires). `digest` is relayed (Nexara's reads hand out no IPAM digest: ipams.cfg holds the tokens) |
| DELETE | `/clusters/:id/sdn/ipams/:ipam` | Delete IPAM |
| GET | `/clusters/:id/sdn/dns` | List DNS configs |
| POST | `/clusters/:id/sdn/dns` | Create DNS config. PowerDNS's `ttl`, `reversemaskv6` and certificate `fingerprint` |
| PUT | `/clusters/:id/sdn/dns/:dns` | Update DNS config; `delete` clears `fingerprint`, `ttl` or `reversemaskv6` (not `url` or `key`). `digest` is relayed (no DNS digest is handed out: dns.cfg holds the keys) |
| DELETE | `/clusters/:id/sdn/dns/:dns` | Delete DNS config |

Every SDN update (PUT) takes an optional `delete` list of the setting names to clear, limited to that route's own settings; Proxmox keeps a setting that is merely left out. A flag sent as `0` (for example `snat`) and a subnet's `dhcp-range` sent as an empty list are cleared the same way, an implied entry the object does not have is ignored, and a setting both named in `delete` and sent with a value is a 400. An IPAM's or DNS plugin's `fingerprint`, and a DNS plugin's `ttl` and `reversemaskv6`, can be cleared; Proxmox refuses to clear `url`, `token`, `key` and `section`, which the external plugin types require. A subnet's `dhcp-range` is a list of `start-address=<ip>,end-address=<ip>` strings, one per range (a lone string is one range); sending it replaces every range. Partial updates and `delete` on the zone, VNet and subnet PUTs need PVE 8.1 or later: earlier versions replace the whole section and refuse `delete`, so the web UI sends those a full body unless the cluster is known to run 8.1 or later.

### HA (High Availability)

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/ha/resources` | List HA resources. Each carries `digest`, the resource configuration's, and `errors` (`{option: [message]}`) when Proxmox reports one, as for a group that no longer exists |
| POST | `/clusters/:id/ha/resources` | Create HA resource. `auto-rebalance` `0` opts the guest out of the HA manager's automatic rebalancing (Proxmox VE 9.2); `1`, its default, is not sent |
| GET | `/clusters/:id/ha/resources/:sid` | Get HA resource, with its `digest`: the resource editor reads it as it opens, and its save sends that `digest` |
| PUT | `/clusters/:id/ha/resources/:sid` | Update HA resource. `auto-rebalance` `0` opts the guest out of automatic rebalancing, `1` unsets it (its default), sent in one `delete` with an emptied `group`. `409` when `digest` no longer matches (the configuration changed since it was read) |
| DELETE | `/clusters/:id/ha/resources/:sid` | Delete HA resource. Proxmox also takes it out of the HA rules naming it, deleting a rule left empty (pve-ha-manager 5.0.7); query `purge=0` keeps it in them and is the only value sent |
| GET | `/clusters/:id/ha/groups` | List HA groups, each with the group configuration's `digest` |
| POST | `/clusters/:id/ha/groups` | Create HA group |
| PUT | `/clusters/:id/ha/groups/:group` | Update HA group. `409` when `digest` no longer matches |
| DELETE | `/clusters/:id/ha/groups/:group` | Delete HA group |
| GET | `/clusters/:id/ha/status` | Get HA status: Proxmox's status entries. The quorum entry carries `quorate`. A node's (`lrm`) entry carries `maintenance-requested` and `maintenance-request-queued` (a request the HA manager has not taken yet; pve-ha-manager 5.2.7), each only when true. The `fencing` entry carries `armed-state` (`armed`, `standby`, `disarming`, `disarmed`) and, while disarming or disarmed, `resource_mode`. A `service` entry carries the resource's `group`, `max_restart`, `max_relocate`, `failback`, `auto-rebalance` and `comment`, with Proxmox's defaults filled in |
| GET | `/clusters/:id/ha/rules` | List HA rules, each with `digest`, `order` and, when Proxmox finds the rule infeasible, `errors` (`{option: [message]}`). Proxmox's HA stack drops a rule with errors, so DRS and the rolling-update pre-flight do not apply it either |
| POST | `/clusters/:id/ha/rules` | Create HA rule. `disable` `1` creates it disabled. On a node-affinity rule `affinity` `negative` avoids its nodes (Proxmox VE 9.2.6), whose nodes then take no priorities; `positive`, its default, is not sent. `400` on a cluster older than Proxmox VE 9.0, which has no HA rules |
| PUT | `/clusters/:id/ha/rules/:rule` | Update HA rule. A node-affinity rule's `affinity` `positive` is unset, its default, in one `delete` with a `disable` of `0`. `409` when `digest` no longer matches |
| DELETE | `/clusters/:id/ha/rules/:rule` | Delete HA rule |
| GET | `/clusters/:id/ha/manager-status` | Get HA manager status |
| POST | `/clusters/:id/ha/arm` | Re-arm HA cluster-wide (PVE 9.2+) |
| POST | `/clusters/:id/ha/disarm` | Disarm HA cluster-wide, freezing or ignoring resources (PVE 9.2+) |

The audit row of an HA resource, group or rule create carries `comment_set`,
whether a non-empty comment was given; an update's carries `comment_changed:
true` when it changed the comment; a resource or rule delete's `comment_set:
true` when the deleted one had a comment — never the comment's text.

### Replication

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/replication` | List replication jobs: configuration merged with each node's run state (`fail_count`, `error`, `last_sync`, `duration`, `next_sync`, and `pid` while a sync runs, …); `status_known` is false for a job no node reported |
| POST | `/clusters/:id/replication` | Create replication job. `skip-freeze-fs` (a boolean, API-only, as in Proxmox) replicates a running guest without freezing its filesystems; nodes older than pve-manager 9.2.27 drop it when they rewrite the replication configuration |
| GET | `/clusters/:id/replication/:job_id` | Get replication job, with the `digest` of the cluster's replication configuration |
| PUT | `/clusters/:id/replication/:job_id` | Update replication job, `skip-freeze-fs` included. Omitted or empty settings stay as they are; `delete` (an array of `rate`, `comment`, `schedule`, `disable`, `skip-freeze-fs`) clears them. With `digest`, the GET's, the update is refused with 409 when any of the cluster's replication jobs changed since |
| DELETE | `/clusters/:id/replication/:job_id` | Delete replication job: Proxmox removes it on the replication runner's next pass, with the data already replicated onto the target. Query flags (API-only, as in Proxmox): `keep` leaves the target's copy, `force` removes the job at once and cleans up nothing (for a job whose target is gone); Proxmox refuses the two together. The audit row records them |
| POST | `/clusters/:id/replication/:job_id/trigger` | Trigger sync |
| GET | `/clusters/:id/replication/:job_id/status` | Get one job's live status from `?node=`, the node holding its guest (another node answers an error): its configuration with the list's run state, `status_known` true |
| GET | `/clusters/:id/replication/:job_id/log` | Get a job's log from `?node=` (the node that runs it), which holds its last run only: `limit` lines (500 by default) from `start`, with Proxmox's line count as `total`, so `start = total - limit` reads the end |

### ACME Certificates

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/acme/accounts` | List ACME accounts |
| POST | `/clusters/:id/acme/accounts` | Create ACME account (Proxmox allows this only for root@pam: always 403 for Nexara) |
| GET | `/clusters/:id/acme/accounts/:name` | Get account (Proxmox allows this only for root@pam: always 403 for Nexara) |
| PUT | `/clusters/:id/acme/accounts/:name` | Update account (Proxmox allows this only for root@pam: always 403 for Nexara) |
| DELETE | `/clusters/:id/acme/accounts/:name` | Delete account (Proxmox allows this only for root@pam: always 403 for Nexara) |
| GET | `/clusters/:id/acme/plugins` | List ACME plugins: `plugin`, `type`, `api`, `validation-delay` (absent: Proxmox's 30 seconds), `disable` and `nodes`, as Proxmox stores them. The DNS credentials (`data`) and the `digest` of the file holding them are never returned |
| POST | `/clusters/:id/acme/plugins` | Create plugin. Besides `id`, `type`, `api`, `data` and `validation-delay` it takes `disable` (sent as 1 or 0 when given) and `nodes`, a Proxmox node list stored with the plugin |
| PUT | `/clusters/:id/acme/plugins/:id` | Update plugin: the create's options but `id` and `type`, each sent only when given; `delete` clears `api`, `data`, `disable`, `nodes` or `validation-delay` (Proxmox clears before it sets). `digest`, Proxmox's digest of the plugin file, makes it a compare-and-swap, but no Nexara read returns one: it hashes the file that holds the DNS credentials |
| DELETE | `/clusters/:id/acme/plugins/:id` | Delete plugin |
| GET | `/clusters/:id/acme/challenge-schema` | List challenge schemas |
| GET | `/clusters/:id/acme/directories` | List directories |
| GET | `/clusters/:id/acme/tos` | Get the terms-of-service URL of `directory` (an `http(s)://` URL), or without it of Proxmox's default directory, Let's Encrypt. The node fetches `directory`, so a non-empty one needs `manage:certificate` as well: 403 without it, nothing sent |
| GET | `/clusters/:id/nodes/:node/acme-config` | Get node ACME config. `digest` is the same save token, returned only to callers who also hold `manage:certificate` |
| PUT | `/clusters/:id/nodes/:node/acme-config` | Set node ACME config: an omitted or empty field is left alone, `delete` clears, a request that sets nothing and clears nothing (a `digest` alone is neither) is refused with 400 before anything is sent, and so is a value that holds a line break or any other control character, because the values are written raw into the node's config file; with `digest`, the save token a read returned, 409 and nothing written when the node config changed since or the token is not one a read returned. A client that sends Proxmox's own raw digest, which no read returns, is always answered 409 |
| GET | `/clusters/:id/nodes/:node/certificates` | List certificates |
| POST | `/clusters/:id/nodes/:node/certificates/order` | Order certificate. `force` replaces the certificate the node serves in place of its self-signed one (`pveproxy-ssl.pem`, custom or left by an earlier order); Proxmox refuses an order without it while that certificate is installed |
| PUT | `/clusters/:id/nodes/:node/certificates/renew` | Renew certificate |
| DELETE | `/clusters/:id/nodes/:node/certificates/revoke` | Revoke certificate |

### Metric Servers

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/metric-servers` | List external metric servers. The InfluxDB `token` and the OpenTelemetry `otel-headers` are never returned |
| POST | `/clusters/:id/metric-servers` | Create metric server: `type` is `influxdb`, `graphite` or `opentelemetry` (Proxmox VE 9.0). Beside the InfluxDB and Graphite keys it takes InfluxDB's `api-path-prefix` and OpenTelemetry's `otel-protocol`, `otel-path`, `otel-timeout` (1–10), `otel-headers` (base64 of a JSON object, write-only), `otel-verify-ssl`, `otel-max-body-size` (1024 or more), `otel-resource-attributes` (base64 of a JSON object) and `otel-compression`, each sent only when given. Proxmox tests the connection to an enabled server, and to an OpenTelemetry one even when disabled, and saves nothing if that fails |
| GET | `/clusters/:id/metric-servers/:sid` | Get metric server, every option Proxmox stores but the `token` and the `otel-headers` |
| PUT | `/clusters/:id/metric-servers/:sid` | Update metric server: `server` and `port` are required, as Proxmox requires them; any other key left out keeps its stored value, so a blank `token` or `otel-headers` keeps the one stored; `delete` resets options; the keys are create's. Proxmox tests the connection as on create; if that fails it keeps none of the update but a new or cleared InfluxDB `token`, which it writes before the test |
| DELETE | `/clusters/:id/metric-servers/:sid` | Delete metric server |

### PBS (Proxmox Backup Server)

| Method | Path | Description |
|--------|------|-------------|
| POST | `/pbs-servers` | Add a PBS server |
| GET | `/pbs-servers` | List PBS servers |
| GET | `/pbs-servers/:id` | Get PBS server |
| PUT | `/pbs-servers/:id` | Update PBS server |
| DELETE | `/pbs-servers/:id` | Remove PBS server |
| GET | `/clusters/:id/pbs-servers` | List the PBS servers attached to a cluster (requires `view:pbs` on that cluster) |
| GET | `/pbs-servers/:id/datastores` | List the datastores PBS lets the server's token see, in PBS's shape: `store`, `comment` (the first line of its notes), `mount-status` (`mounted` or `notmounted` for a removable datastore, `nonremovable` otherwise; PBS 3.3), `maintenance` (the maintenance mode as stored, `type=…[,message="…"]`, absent for none) and `backend-type` (`filesystem` or `s3`; PBS 4.0) |
| GET | `/pbs-servers/:id/datastores/status` | Get datastore status. A datastore PBS cannot size (unmounted, offline, unreadable) has `total`, `used` and `avail` of `null`, with PBS's `error` or `mount-status`. A sized one also carries what PBS reckons from a month of its RRD: `history` (usage as used over total, `null` where there is no sample), `history-start` and `history-delta` (Unix seconds), and `estimated-full-date` (Unix seconds; `0` or a time already past means never; absent with fewer than seven samples), and `gc-status`, the last garbage collection's figures as on `…/datastores/:store/gc` (`still-bad` the chunks still marked bad); from PBS 4.0 each datastore has its `backend-type` (`filesystem` or `s3`) |
| POST | `/pbs-servers/:id/datastores/:store/gc` | Trigger garbage collection |
| DELETE | `/pbs-servers/:id/datastores/:store/snapshots` | Delete snapshot (`backup_type`, `backup_id`, `backup_time` in the body; optional `ns`, the snapshot's namespace, empty or omitted for the root, as on each snapshot and group action below) |
| PUT | `/pbs-servers/:id/datastores/:store/snapshots/protect` | Protect or unprotect a snapshot (`backup_type`, `backup_id`, `backup_time` and `protected`, all required, as PBS requires `protected`; optional `ns`) |
| GET | `/pbs-servers/:id/datastores/:store/snapshots/notes` | Read a snapshot's whole note as `{"comment"}` (`backup_type`, `backup_id`, `backup_time` and the optional `ns` in the query; the snapshot list carries only its first line) |
| PUT | `/pbs-servers/:id/datastores/:store/snapshots/notes` | Replace a snapshot's whole note (`backup_type`, `backup_id`, `backup_time`, `comment`, all required; an empty `comment` clears it; optional `ns`) |
| PUT | `/pbs-servers/:id/datastores/:store/groups/owner` | Change a backup group's owner (`backup_type`, `backup_id`, `owner`; optional `ns`) |
| POST | `/pbs-servers/:id/datastores/:store/prune` | Prune one backup group (`backup_type`, `backup_id` required; optional `ns`, `dry_run` and `keep_last`, `keep_hourly`, `keep_daily`, `keep_weekly`, `keep_monthly`, `keep_yearly`; with no keep count nothing is removed). A dry run needs `manage:backup`, a real prune `delete:backup` |
| GET | `/pbs-servers/:id/datastores/:store/namespaces` | List a datastore's namespaces, read live from PBS: `parent` (empty or omitted, the root namespace) first, then those below it `max_depth` levels deep (0-7; omitted, every level), each one the server's token may see. Each is `{"ns"}`, its levels joined by `/`. A PBS before 2.2 has no namespaces and answers `404` |
| POST | `/pbs-servers/:id/datastores/:store/namespaces` | Add a namespace (`manage:backup`): `name` (a PBS id of at most 32 characters) below `parent` (empty or omitted, the root namespace), answered as `{"ns"}`. PBS refuses one that exists and one more than 7 levels below the root. Audited as `namespace_created` |
| DELETE | `/pbs-servers/:id/datastores/:store/namespaces` | Remove a namespace and those below it (`delete:backup`), `ns` in the body, never the root (`400`, as PBS refuses it). Without `delete_groups: true` PBS removes only the namespaces that hold no backup group and refuses the rest in its own words; with it every group goes too, but protected snapshots. Audited as `namespace_deleted` with `delete_groups`; PBS removes what it can before such a refusal, so one is audited too, with `partial: true` and PBS's sentence as `error`, and still answered as PBS's refusal |
| POST | `/pbs-servers/:id/datastores/:store/namespaces/move` | Move a namespace with its groups and the namespaces below it (`manage:backup`, proxmox-backup 4.1.9): `ns` to `target_ns` (its new parent and name; neither the root), optional `max_depth` (0-7; omitted, every level), `merge_groups` and `delete_source` (PBS's default for each is true), each sent only when given. A PBS task, answered as `{"upid"}`; audited as `namespace_moved` |
| GET | `/pbs-servers/:id/datastores/:store/groups` | List the backup groups of one namespace (`ns`; empty or omitted, the root), read live from PBS in its own shape: `backup-type`, `backup-id`, `last-backup` (`0` for a group with no snapshot, which PBS lists from 4.1.9), `backup-count`, `owner` and `comment`, the first line of the group's note |
| DELETE | `/pbs-servers/:id/datastores/:store/groups` | Remove a backup group, every snapshot of one guest in one namespace (`delete:backup`; `backup_type`, `backup_id` and the optional `ns` in the body). PBS keeps the protected snapshots and refuses in its own words once it has removed the rest; that is audited too, with `partial: true` and PBS's sentence as `error`. Audited as `backup_group_deleted` |
| GET | `/pbs-servers/:id/datastores/:store/groups/notes` | Read a backup group's whole note as `{"comment"}` (`backup_type`, `backup_id` and the optional `ns` in the query) |
| GET | `/pbs-servers/:id/datastores/:store/groups/snapshots` | One backup group's snapshots (`backup_type`, `backup_id` and the optional `ns` in the query), read live from PBS in its own shape: `backup-type`, `backup-id`, `backup-time`, `size`, `verification`, `protected`, `comment`, `owner`, `files` (each `filename`, `crypt-mode` and `size`, absent for a file the snapshot's manifest does not list) and `fingerprint`, that of the key that encrypted or signed it, which the collected snapshots do not keep |
| PUT | `/pbs-servers/:id/datastores/:store/groups/notes` | Replace a backup group's whole note (`manage:backup`; `backup_type`, `backup_id`, `comment`, all required, an empty `comment` clearing it; optional `ns`). Audited as `backup_group_notes_updated` |
| POST | `/pbs-servers/:id/datastores/:store/groups/move` | Move a backup group to another namespace of its datastore (`manage:backup`, proxmox-backup 4.1.9): `backup_type`, `backup_id`, the optional `ns`, `target_ns` (empty or omitted, the root) and `merge_group` (PBS's default true), each sent only when given. A PBS task, answered as `{"upid"}`; audited as `backup_group_moved` |
| POST | `/pbs-servers/:id/datastores/:store/verify` | Verify (`manage:backup`) a namespace (`ns`; empty or omitted, the root) and those `max_depth` levels below it (0-7; omitted, every level), or one backup group of it (`backup_type`, `backup_id`), or one snapshot (`backup_time` too), with PBS's `ignore_verified`, `outdated_after` (days) and, from PBS 4.0.20, `read_threads` and `verify_threads` (1-32), each sent only when given. A PBS task, answered as `{"upid"}`; audited as `datastore_verify_started` |
| POST | `/pbs-servers/:id/datastores/:store/prune-datastore` | Prune every backup group of a namespace (`ns`) and of those `max_depth` levels below it (`0` that namespace alone) by `keep_last`, `keep_hourly`, `keep_daily`, `keep_weekly`, `keep_monthly` and `keep_yearly` (each 1 or more, sent only when given; with none PBS keeps everything), as PBS's Prune All does: a PBS task answered as `{"upid"}`, whose log is the result. `dry_run: true` removes nothing and needs `manage:backup`; a real prune needs `delete:backup` and is audited as `datastore_prune_started` |
| GET | `/pbs-servers/:id/datastores/:store/rrd` | Get datastore RRD data |
| GET | `/pbs-servers/:id/datastores/:store/config` | Get datastore config, as PBS gives it (`tuning`, an S3 datastore's `backend`, a removable one's `backing-device` and `gc-on-unmount`, and `max-snapshot-time-skew` among the rest), with the `digest` of PBS's configuration file, which a change sends back |
| PUT | `/pbs-servers/:id/datastores/:store/config` | Change a datastore's options (`manage:backup`), under PBS's own names: `comment`, `gc-schedule`, `verify-new`, `notification-mode` (`legacy-sendmail` or `notification-system`, PBS 3.2 and later), `notify-user`, `notify`, `maintenance-mode` (`type=read-only` or `type=offline`, with an optional quoted `message`; the types PBS sets itself are refused with `400`), `tuning`, `gc-on-unmount` (a removable datastore's, PBS 4.1.8) and `max-snapshot-time-skew` (PBS 4.2.9). Only what the body names is sent; `delete` clears the options it names; `digest`, the config read's, makes PBS refuse the change with `409` when its configuration has changed since. PBS refuses an option it does not know and changes nothing. Audited as `datastore_options_updated`, naming the fields, the `gc_schedule` and the `maintenance_type` (`""` once cleared) |
| GET | `/pbs-servers/:id/datastores/:store/gc` | A datastore's garbage collection status, read live from PBS and answered as PBS gives it: the last run's `upid` (`null` before any run) and figures (`index-data-bytes`, `disk-bytes`, `removed-bytes`, `pending-bytes`, their chunk counts, `removed-bad`, `still-bad`), and from PBS 3.2 `store`, `schedule`, `next-run`, `last-run-state`, `last-run-endtime` and `duration`, each left out when there is none. The deduplication factor is `index-data-bytes` over `disk-bytes` |
| GET | `/pbs-servers/:id/snapshots` | List the snapshots Nexara collected, of one `datastore` when it is given, in every namespace. Each carries its `ns` (empty for the root), `verify_state` (PBS's last verification, `ok` or `failed`; empty when never verified, and `verified` is `ok`) and `crypt_mode` (`none`, `mixed`, `sign-only` or `encrypt`, as PBS's Content view sums the snapshot's archives) |
| GET | `/pbs-servers/:id/sync-jobs` | List the sync jobs Nexara collected. Each carries `config`, the whole job as PBS answers it under PBS's own key names (`ns`, `remote-ns`, `owner`, `remove-vanished`, `group-filter`, …; `{}` until a PBS pass has read it), beside `last_run_state`, `last_run_endtime` (Unix seconds, `0` before a first run), `last_run_upid` and `next_run` |
| POST | `/pbs-servers/:id/sync-jobs/:job_id/run` | Run sync job (`manage:backup`; also `delete:backup` for a job with `remove-vanished`, whose run deletes the target's backups the source no longer has, as PBS's job says, else as Nexara last collected it; a job neither tells of counts as having it) |
| POST | `/pbs-servers/:id/sync-jobs` | Create a sync job (`manage:backup`, and `delete:backup` too with `remove-vanished`) under PBS's own option names: `store` and `remote-store` (both required), `remote` (omitted, a local job between two of the server's datastores), `sync-direction` (`pull`, PBS's default, or `push`, PBS 3.3), `ns`, `remote-ns` (empty or omitted, the root namespace), `max-depth` (0-7), `owner` (omitted, PBS makes `root@pam` the owner, which Nexara's token may set only with Datastore.Modify), `remove-vanished`, `group-filter` (a list of `[exclude:\|include:]type:<vm\|ct\|host>`, `group:<type>/<id>` or `regex:<regex>`), `transfer-last` (1 or more), `worker-threads` (1-32, PBS 4.1.8), `resync-corrupt` (PBS 3.3), `encrypted-only` and `verified-only` (3.3.7), `run-on-mount` (4.0.4), `unmount-on-done` (4.0.20), `rate-in`, `burst-in`, `rate-out`, `burst-out` (byte sizes), `schedule` and `comment` (one line of up to 128 characters). `job_id` is the new job's id; omitted, Nexara makes one as PBS's GUI does (`s-` and 13 characters of a UUID). Answers `{"status", "id"}`. PBS refuses an option it does not know, and a local job from a datastore to itself, in its own words. Audited as `sync_job_created`, naming the options it set |
| GET | `/pbs-servers/:id/sync-jobs/:job_id` | A sync job's configuration, read live from PBS, as `{"config", "digest"}`: `config` is the job under PBS's own names, `digest` the one a change sends back |
| PUT | `/pbs-servers/:id/sync-jobs/:job_id` | Change a sync job (`manage:backup`, and `delete:backup` too when the job is left with `remove-vanished`, set by the change or already): the create's options but `job_id` and `sync-direction`. Only what the body names is sent; an empty `ns` or `remote-ns` moves the job to the root namespace; `delete` clears the options it names; `digest`, the read's, makes PBS refuse the change with `409` when its configuration has changed since. Audited as `sync_job_updated`, naming the fields it changed |
| DELETE | `/pbs-servers/:id/sync-jobs/:job_id` | Remove a sync job (`delete:backup`); what it synced stays. `?digest=` as on a change. Audited as `sync_job_deleted` |
| GET | `/pbs-servers/:id/remotes` | The server's remotes, read live: `name`, `host`, `port`, `auth-id`, `fingerprint`, `comment` (and `use-node-proxy` from PBS 4.1.6), never a password; those Nexara's token holds Remote.Audit on |
| GET | `/pbs-servers/:id/remotes/:remote/datastores` | A remote's datastores (`store`, `comment`), which the server reads from the remote with the remote's own credentials; a remote it cannot reach answers `502` in PBS's words |
| GET | `/pbs-servers/:id/remotes/:remote/datastores/:store/namespaces` | The namespaces of a remote's datastore, each `{"ns"}` (`""` the root) |
| GET | `/pbs-servers/:id/remotes/:remote/datastores/:store/groups` | The backup groups of one namespace of a remote's datastore (`ns`; empty or omitted, the root): `backup-type`, `backup-id`, `last-backup`, `backup-count`, `owner` |
| GET | `/pbs-servers/:id/verify-jobs` | List the verify jobs Nexara collected, each with `config` as on the sync jobs (`ns`, `max-depth`, `ignore-verified`, `outdated-after`, …), `last_run_state`, `last_run_endtime`, `last_run_upid` and `next_run` |
| POST | `/pbs-servers/:id/verify-jobs/:job_id/run` | Run verify job |
| POST | `/pbs-servers/:id/verify-jobs` | Add a verify job (`manage:backup`), under PBS's own names: `store` (required), `ns`, `max-depth` (0-7), `ignore-verified`, `outdated-after` (days), `schedule`, `comment`, and from PBS 4.0.20 `read-threads` and `verify-threads` (1-32). `job_id` is the new job's id; without one Nexara makes one as PBS's GUI does (`v-` and 13 characters of a UUID). Answers `{"status":"created","id":…}`. PBS asks Nexara's token for Datastore.Verify on the job's datastore and namespace, here and on a change or removal |
| GET | `/pbs-servers/:id/verify-jobs/:job_id` | Read a verify job live from PBS as `{"config":…,"digest":…}`: the job under PBS's own names, and the digest a change or removal sends back |
| PUT | `/pbs-servers/:id/verify-jobs/:job_id` | Change a verify job (`manage:backup`): the options above but `job_id`, each sent only when named; `delete` clears `ignore-verified`, `comment`, `schedule`, `outdated-after`, `ns`, `max-depth`, `read-threads` or `verify-threads`; an empty `ns` moves the job to the root namespace; `digest` makes PBS refuse the change with `409` when its configuration has changed since. The job's row is written from PBS's read-back, and its audit row (`verify_job_updated`) names the options the change moved |
| DELETE | `/pbs-servers/:id/verify-jobs/:job_id` | Remove a verify job (`delete:backup`); `?digest=` as on a change |
| GET | `/pbs-servers/:id/node-status` | A PBS server's `version`, `release` and `repoid`, and its `status` (CPU, IO delay, memory, swap, root disk, load, uptime, CPU model, kernel, boot mode, certificate fingerprint). PBS shows the status only to a token with Sys.Audit on /system/status: without it `status` is `null` and `status_refused` is `true`, and the version is still answered |
| GET | `/pbs-servers/:id/tasks` | List PBS tasks, newest first, filtered and paged on the server: `start`, `limit` (1-500, default 50), `since`, `until` (Unix seconds), `typefilter`, `userfilter` (substring matches), `statusfilter` (`ok`, `warning`, `error`, `unknown`; repeat the key), `store`, `running`, `errors` (tasks that did not end OK; from proxmox-backup 4.2.8 running tasks are left out, an older PBS lists them too). `total` is PBS's paging figure (offset plus rows, and one more while the page was full), so more rows exist while `total` is above `start` plus the items. Without Sys.Audit on /system/tasks PBS lists only the token's own tasks and its jobs |
| GET | `/pbs-servers/:id/tasks/:upid` | Get PBS task status |
| GET | `/pbs-servers/:id/tasks/:upid/log` | Get PBS task log. `total` is the log's whole line count; a log over 5,000 lines answers its last 5,000 (each line keeps its own `n`). `start` (the line to start at; PBS counts them from 1) and `limit` (how many; `0` reads to the end) page it instead, as PBS's own log read does: each is sent only when given, and PBS reads 50 lines when `limit` is left out |
| POST | `/pbs-servers/:id/tasks/:upid/stop` | Stop a running PBS task (`manage:backup`). PBS aborts it without waiting, and refuses a task the token did not start unless it holds Sys.Modify on /system/tasks. Audited as `task_stopped` |
| GET | `/pbs-servers/:id/metrics` | Get datastore metrics |
| GET | `/pbs-servers/:id/prune-jobs` | List prune jobs, optionally narrowed with `?store=`. Retention is reported from prune jobs, not `datastore.cfg` alone |
| POST | `/pbs-servers/:id/prune-jobs` | Add a prune job (`delete:backup`, as a prune job deletes backups, here and on a change or a run), under PBS's own names: `store` and `schedule` (both required), `disable`, `ns`, `max-depth` (0-7), `keep-last`, `keep-hourly`, `keep-daily`, `keep-weekly`, `keep-monthly`, `keep-yearly` (each at least 1) and `comment`. `job_id` is the new job's id; without one Nexara makes one as PBS's GUI does (`s-` and 13 characters of a UUID). Answers `{"status":"created","id":…}`. PBS asks Nexara's token for Datastore.Modify on the job's datastore and namespace, here and on a change, a removal or a run |
| GET | `/pbs-servers/:id/prune-jobs/:job_id` | Read a prune job live from PBS as `{"config":…,"digest":…}`, as a verify job is read |
| PUT | `/pbs-servers/:id/prune-jobs/:job_id` | Change a prune job (`delete:backup`): the options above but `job_id`, each sent only when named; `delete` clears `comment`, `disable`, `ns`, `max-depth` or a `keep-*`; an empty `ns` moves the job to the root namespace; `digest` makes PBS refuse the change with `409` when its configuration has changed since |
| DELETE | `/pbs-servers/:id/prune-jobs/:job_id` | Remove a prune job (`delete:backup`); `?digest=` as on a change. It removes no snapshot |
| POST | `/pbs-servers/:id/prune-jobs/:job_id/run` | Run a prune job now (`delete:backup`), a disabled one too, as PBS's Run now does: PBS prunes its datastore and namespace by its keep counts as a task. Answers `{"upid":…}`; audited as `prune_job_triggered` with `pbs_upid` |

### Backup & Restore

| Method | Path | Description |
|--------|------|-------------|
| GET | `/pbs-snapshots` | List snapshots by backup ID |
| GET | `/clusters/:id/pbs-snapshots` | List a guest's snapshots by backup ID, only from a datastore and namespace one of the cluster's PBS storages reads (two clusters writing to one datastore and namespace are both listed). When the cluster's storages cannot be read from Proxmox it filters by the last storage list it read from that cluster since it started (nothing when there is none) and sets `storage_unread: true` beside `items` and `total`; the SPA then offers no restore or delete on those rows |
| GET | `/clusters/:id/pbs-snapshots/identity` | The uid of the guest a snapshot is a backup of, from its configuration's `meta`, read through the storage a restore on `target_node` reads it through (`ns` names the snapshot's namespace, empty or omitted for the root), as `{"uid": "..."}` (`null` when it has none). Needs `view:backup`, view on the backup's kind, and `view:backup` on the PBS server (`404` without it). A read Proxmox fails answers `502` without Proxmox's text |
| GET | `/backup-coverage` | Get backup coverage report |
| POST | `/clusters/:id/restore` | Restore a backup (`force`, over an existing guest, also needs `delete:vm` / `delete:container`; `ns` names the snapshot's namespace, empty or omitted for the root). Also takes `bwlimit`, `live_restore`, `unprivileged`, `name`, `memory`, `cores` and `sockets`, as `POST /clusters/:id/backup-archives/restore` does (below) |
| POST | `/clusters/:id/backup` | Trigger an ad-hoc backup (`vmid`, `node`; optional `storage`, `mode`, `compress`, `remove`). Also takes Proxmox's own `protected` and `notes-template` (both need `storage`), `notification-mode`, `mailto` and `pbs-change-detection-mode`, and the options Proxmox's Back up now window does not offer: `bwlimit` (KiB/s), `ionice` (0–8), `zstd`, `pigz`, `lockwait` and `stopwait` (minutes), `exclude-path` (an array of paths), `stdexcludes`, `fleecing` and `performance` (property strings), `prune-backups` and `mailnotification` (`always` or `failure`), each sent only when given. A node known to be older than Proxmox VE 8.1.0 is refused `notification-mode` (`none` below 9.2.27), one older than 8.2.4 `pbs-change-detection-mode`, and one older than 8.1.11 `fleecing`, with a `400` naming the version, before Proxmox is asked. Proxmox needs `Sys.Modify` on `/` from the cluster's token for `bwlimit`, `ionice` and `performance`, and `Datastore.Allocate` on the storage for `prune-backups`. The audit entry records `protected` and both modes, of the notes and recipients only that they were set, and of the other options only their names (`options`) |
| GET | `/clusters/:id/backup/defaults` | What vzdump on `node` would use for a backup to `storage` (optional; without it, the node's default storage), read live from Proxmox: `storage`, `mode`, `notification-mode`, `mailto`, `notes-template` and `prune-backups`, each only when Proxmox sends it. Needs `view:backup`. Proxmox needs `Datastore.Audit` or `Datastore.AllocateSpace` on the storage from the cluster's token, and sends `mailto` only with `Sys.Audit` on the node |
| GET | `/clusters/:id/backup-jobs` | List backup jobs, each with every option Proxmox returns, those its job editor does not show included: `exclude-path` (an array), `ionice`, `lockwait`, `stopwait`, `pigz`, `stdexcludes`, `protected`, `remove`, `quiet`, `stop`, `tmpdir`, `dumpdir` and `script` |
| POST | `/clusters/:id/backup-jobs` | Create backup job. Besides the General fields it takes Proxmox's own job options under their Proxmox names — `notification-mode`, `mailto`, `mailnotification`, `prune-backups`, `notes-template`, `bwlimit`, `zstd`, `performance`, `fleecing`, `repeat-missed`, `pbs-change-detection-mode`, the three property strings as strings — and `job_id`, the new job's id; without one Nexara makes one as Proxmox's GUI does. Also the options Proxmox's job editor does not offer, each sent only when given: `exclude-path` (an array of paths, sent as the key repeated), `ionice` (0–8), `lockwait` and `stopwait` (minutes), `pigz`, `stdexcludes`, `protected` (needs `storage`), `remove` and `stop`. There is no `type`: Proxmox takes none, and one sent is refused. Answers `{"status":"created","id":…}`. Proxmox requires `Sys.Modify` on `/` and `Datastore.Allocate` on the job's storage of the cluster's token, here and on update |
| PUT | `/clusters/:id/backup-jobs/:job_id` | Update backup job. Sends only what the body names; `delete` lists options to clear (one of the options above, as an array). The newer options refuse an empty value; `mailto` and `mailnotification` take one and send nothing. A write that can make vzdump delete backups (`remove` true, a `prune-backups` that keeps fewer than all, or clearing either) needs `manage:backup`, as every job write does |
| DELETE | `/clusters/:id/backup-jobs/:job_id` | Delete backup job. Its audit row records what the job was (schedule, storage, node, mode, enabled, the guests it backed up), read before the delete, or `prior_state_unknown: true`; never its comment |
| POST | `/clusters/:id/backup-jobs/:job_id/run` | Run backup job |
| GET | `/clusters/:id/jobs/schedule-analyze` | When a schedule (`schedule`, a calendar event of up to 128 characters) fires next, as Proxmox's Schedule Simulator shows it, read live from Proxmox: `iterations` times (1–100; Proxmox's 10 when omitted) from `starttime` (UNIX seconds; now when omitted), each as `timestamp` and Proxmox's `utc` text. Needs `view:cluster`; Proxmox lets any user ask. A schedule Proxmox cannot parse is its `400` |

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
restore from Proxmox Backup Server), `live_restore` (a VM backup on Proxmox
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

### Veeam Backup & Replication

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

| Method | Path | Description |
|--------|------|-------------|
| POST | `/veeam-servers` | Register a Veeam Backup & Replication server (VBR 13.1+). Connects and records the negotiated API revision, product version and licence edition; a failed connection is a failed create |
| GET | `/veeam-servers` | List registered Veeam Backup & Replication servers |
| GET | `/veeam-servers/:id` | Get Veeam server details |
| PUT | `/veeam-servers/:id` | Update a Veeam server. Changing the URL, credentials or TLS handling re-tests the connection; renaming or disabling does not |
| DELETE | `/veeam-servers/:id` | Remove a Veeam server and its stored credential |
| POST | `/veeam-servers/:id/test` | Test the stored connection and report version, licence edition and covered Proxmox clusters. Persists nothing |
| GET | `/veeam-servers/:id/clusters` | List the Proxmox clusters this server protects, as Veeam's inventory names them, with the Nexara cluster each is mapped to, a suggested one, and how many guests' backups each holds |
| PUT | `/veeam-servers/:id/clusters/:veeam_cluster_id` | Map a Veeam cluster to a Nexara cluster (`{"cluster_id": …}`, or `null` to detach). Every cluster-scoped Veeam permission resolves through this mapping, so the write needs global manage:veeam |
| GET | `/veeam-servers/:id/repositories` | List Veeam backup repositories with capacity. Global scope — one repository holds every cluster's backups |
| GET | `/veeam-servers/:id/repositories/:repository_id/metrics` | Repository capacity over time. `?range=` accepts `24h`, `7d`, `30d` or `90d` (default `7d`) |
| GET | `/veeam-servers/:id/jobs` | List Veeam Proxmox backup jobs with their last result and progress |
| POST | `/veeam-servers/:id/jobs/:job_id/start` | Start a Veeam backup job. Async — the returned session is a starting state, not a result. A job with no objects to process returns started=false and creates no run |
| POST | `/veeam-servers/:id/jobs/:job_id/stop` | Stop a Veeam job's running session. Recorded as Nexara-initiated so veeam_job_failed does not fire for it — Veeam itself records a cancelled run as "Failed" |
| POST | `/veeam-servers/:id/jobs/:job_id/enable` | Put a Veeam job back on its schedule |
| POST | `/veeam-servers/:id/jobs/:job_id/disable` | Take a Veeam job off its schedule. Protection stops accruing while existing restore points remain, and Veeam raises no alarm about it |
| GET | `/veeam-servers/:id/sessions` | List recent Veeam Proxmox backup runs, the newest 500 of the server; `?job_id=<the job's Veeam id>` lists only that job's, newest first, so a job that runs rarely still shows its own |
| GET | `/veeam-servers/:id/sessions/:session_id/tasks` | Per-guest breakdown of one run: which guests it processed and which failed, linked to their Nexara guest where the name resolves unambiguously. Empty while a run is still in flight — Veeam reports task rows only as tasks finish |
| GET | `/veeam-servers/:id/sessions/:session_id/logs` | Read a session's log, live from Veeam. Empty is the NORMAL result for a stopped run — Veeam keeps no records for a killed session |
| POST | `/veeam-servers/:id/sessions/:session_id/stop` | Stop one running Veeam session. Recorded as Nexara-initiated, as for the job stop |
| GET | `/veeam-servers/:id/backup-objects` | List backed-up guests. One row per (guest x backup), so a guest covered by several jobs appears more than once |
| GET | `/veeam-servers/:id/backup-objects/:object_id/restore-points` | List a backup object's restore points, with malware status and file-level-restore availability |
| PUT | `/veeam-servers/:id/backup-objects/:object_id/guest` | Pin a backup object to a guest by VMID, overriding automatic correlation. Audited under the object's cluster |
| GET | `/veeam-servers/:id/orphaned-objects` | List backup objects whose Veeam cluster is mapped but which match no guest on it — restore points held for machines that no longer exist in the form that was backed up |
| GET | `/veeam-servers/:id/infrastructure` | List Veeam's own guests on the cluster — worker appliances and the VBR server. Coverage excludes these |
| GET | `/clusters/:id/vms/:vm_id/veeam` | Per-guest Veeam protection: correlated backup object, restore points, malware verdict, and the job protecting it |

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
`objectId` *is* the guest's `smbios1` UUID, which makes the match deterministic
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

### Power (NUT and UPS)

| Method | Path | Description |
|--------|------|-------------|
| POST | `/nut-servers` | Add a NUT server. It is probed before it is stored, so a typo in the address is a failed create |
| POST | `/nut-servers/probe` | Test a connection without saving it: upsd and protocol versions, the TLS fingerprint, and the UPSes it reports |
| GET | `/nut-servers` | List NUT servers. The username is returned only to `manage:ups` holders, the password never. `connected` is true while the last poll succeeded within the stale window (three poll intervals, at least two minutes) |
| GET | `/nut-servers/:id` | Get a NUT server |
| PUT | `/nut-servers/:id` | Update a NUT server. Every field is optional; a change to how Nexara connects re-probes, a rename or `enabled` toggle does not |
| DELETE | `/nut-servers/:id` | Remove a NUT server and the UPS readings and events collected from it |
| POST | `/nut-servers/:id/test` | Test a saved server's connection. Persists nothing |
| GET | `/ups-devices` | List UPSes with their state, readings and health issues |
| GET | `/ups-devices/:id` | Get one UPS, with every variable upsd reports and its description; and, once listed (`commands_listed_at`), its `commands` (with `tier` and the `confirm` each needs) and `writable` variables (type, limits, `editable` and `reason`, `affects_power`, `confirm`) |
| GET | `/ups-devices/:id/metrics` | Readings over `range` = `1h`, `6h`, `24h`, `7d` or `30d`, in raw, 5-minute or hourly buckets, at most 360 points |
| GET | `/ups-events` | Power events, newest first. Filter by `ups_id` and `kind`; page with `before` and `before_id` together, both taken from the last event of the previous page |
| POST | `/ups-devices/:id/feeds` | Add something the UPS powers by hand: a node (`feed_cluster_id` and `node_name`) or a load that is not a node (`label`). A node already powered is a 409 |
| PUT | `/ups-devices/:id/feeds/:feed_id` | Set `protected_elsewhere`: the node shuts down some way Nexara cannot see, and its verdict reads `checked_elsewhere` |
| DELETE | `/ups-devices/:id/feeds/:feed_id` | Remove something the UPS powers. A node is kept as removed, so its next login does not add it again; only adding it back by hand does |
| PUT | `/nut-servers/:id/host-node` | Say which node the NUT server runs on (`host_cluster_id` and `node_name`), so its own loopback login counts for that node; or `detect` to let the poller find it |
| POST | `/ups-devices/:id/commands` | Run an instant command (`command`, and an optional `parameter`) through the server's stored account (`execute:ups`). Answers 202 with the run; one whose `confirm` is `typed` (it cuts the UPS's power) needs `confirm` set to the UPS's name, and `manage:node` on every cluster with a node the UPS powers or has powered and on its NUT server's host node's cluster (everywhere when Nexara knows none) |
| PUT | `/ups-devices/:id/vars/:name` | Set a writable variable (`value`), checked as upsd checks it (`manage:ups`; one with `affects_power` also needs `execute:ups` and `manage:node` on those clusters, and one whose `confirm` is `typed`, `driver.flag.allow_killpower`, `confirm` set to the UPS's name). Answers 202 with the run |
| GET | `/ups-devices/:id/command-runs` | The newest 50 command runs and variable sets, with who asked and the outcome: `sent`, `pending`, `succeeded`, `failed` or `unconfirmed` |
| GET | `/ups-devices/:id/history` | The UPS's History: power events (`kind: power`, each at its start, its end and readings in `details`), commands and settings, feed changes and maintenance windows, newest first. Global `view:audit` and `view:ups`; takes the History filters (`category`, `source`, `start_time`, `end_time`, `all_time`) |
| GET | `/ups-devices/:id/maintenance-windows` | The UPS's maintenance windows, newest first (`view:ups` and `view:maintenance_window`, both install-wide) |
| POST | `/ups-devices/:id/maintenance-windows` | Open one: `starts_at`, `ends_at` (RFC 3339) and an optional `description` (`view:ups` and `manage:maintenance_window`, both install-wide) |
| PUT | `/ups-devices/:id/maintenance-windows/:window_id` | Change one; an omitted or empty field keeps its value. Another UPS's or a cluster's window is a 404 |
| DELETE | `/ups-devices/:id/maintenance-windows/:window_id` | Remove one |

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

| Method | Path | Description |
|--------|------|-------------|
| POST | `/migrations` | Create a migration job. For a live move within a cluster of a running VM with local disks, the job sends `with-local-disks`, and `target_storage` names where they go (empty keeps each on a storage of the same name); a container's live move sends it as `target-storage`, for its volumes on local storage. A cross-cluster job sends each storage the guest's volumes are on that `storage_map` leaves out as itself, as Proxmox maps an unlisted storage: Proxmox requires the map there. A cross-cluster job from a source node on Proxmox VE 9.2.33 or later answers `400` when the target cluster's node at its API address, where the migration lands, is older (when no node has that address, when every node is): Proxmox refuses such a target as a remote tunnel endpoint too old |
| GET | `/migrations` | List migrations the caller can view on either endpoint cluster |
| GET | `/migrations/:id` | Get migration details |
| POST | `/migrations/:id/check` | Run the pre-flight checks of a job not yet started; `409` for one that has started, failed, completed or been cancelled, and for one started, or checked by another request, while the check ran (that report is not saved) |
| POST | `/migrations/:id/execute` | Execute migration; `409` unless the job is pending or checking, a start by another request included. `allow_new_uid` (cross-cluster only) lets the guest take a new uid when another guest in the target cluster has its uid, which Proxmox refuses otherwise; it is sent only from a source on Proxmox VE 9.2.33 or later. A cross-cluster job whose target Proxmox would refuse as too old still answers `200`, then ends `failed` with that reason, nothing sent. The instance running it keeps a heartbeat on the job; one whose heartbeat stops for ten minutes ends as `failed`, its `error_message` saying Nexara stopped following it |
| POST | `/migrations/:id/cancel` | Cancel a pending job, one not yet started; `409` for any other, a job being checked included |
| GET | `/clusters/:id/migrations` | List migrations for a cluster |

### CVE Scanning

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/cve-scans` | List CVE scans |
| POST | `/clusters/:id/cve-scans` | Trigger a CVE scan |
| GET | `/clusters/:id/cve-scans/:scan_id` | Get scan details |
| GET | `/clusters/:id/cve-scans/:scan_id/vulnerabilities` | List vulnerabilities |
| DELETE | `/clusters/:id/cve-scans/:scan_id` | Delete a scan |
| GET | `/clusters/:id/security-posture` | Get security posture score |
| GET | `/clusters/:id/cve-scan-schedule` | Get scan schedule |
| PUT | `/clusters/:id/cve-scan-schedule` | Update scan schedule |
| GET | `/clusters/:id/cve-notifications` | Get CVE notification config |
| PUT | `/clusters/:id/cve-notifications` | Update CVE notification config |

### Alerts

| Method | Path | Description |
|--------|------|-------------|
| GET | `/alerts` | List alerts across the caller's accessible clusters; alerts on the six `ups_*` metrics only for a holder of a global `view:ups` |
| GET | `/alerts/summary` | Get alert summary counts, which count the `ups_*` metrics' alerts only for a holder of a global `view:ups` |
| GET | `/alerts/:id` | Get alert details. An alert on a `ups_*` metric answers 404 without a global `view:ups`, and so do the two routes below |
| POST | `/alerts/:id/acknowledge` | Acknowledge an alert. Escalation stops, its rule raises no new alert while it is acknowledged (a rule keeps one alert at a time; a cluster rule judged node by node, one per node), and it resolves on its own once the condition clears |
| POST | `/alerts/:id/resolve` | Resolve an alert. Sends the "resolved" notification an automatic resolve sends, to the escalation step the alert reached |
| GET | `/clusters/:id/alerts` | List alerts for a cluster |
| GET | `/clusters/:id/alerts/count` | Count active alerts for a cluster |

### Alert Rules

| Method | Path | Description |
|--------|------|-------------|
| GET | `/alert-rules` | List alert rules |
| POST | `/alert-rules` | Create alert rule. `scope_type` is `cluster`, `node`, `vm`, `global` or, for the six `ups_*` metrics, `ups` with `ups_id`. A rule on a `ups_*` metric, of any scope, needs a global `manage:alert` and `view:ups`, and so does an update that leaves one enabled |
| GET | `/alert-rules/:id` | Get alert rule |
| PUT | `/alert-rules/:id` | Update alert rule |
| DELETE | `/alert-rules/:id` | Delete alert rule, and every alert it raised with it |

### Notification Channels

| Method | Path | Description |
|--------|------|-------------|
| GET | `/notification-channels` | List channels |
| POST | `/notification-channels` | Create channel. A target that resolves to a private address (RFC 1918, IPv6 unique-local, carrier-grade NAT) answers 422 `private_address_confirm_required` with `details.ip`; re-send with `allow_private_address: true` to store the confirmation on the channel. A loopback, link-local, unspecified or cloud metadata target answers 400 |
| GET | `/notification-channels/:id` | Get channel |
| PUT | `/notification-channels/:id` | Update channel. A new `config` is checked as a create's is, and `allow_private_address` is decided again for it; an update without `config` keeps the stored confirmation, and a channel saved before v1.18.0 its carrier-grade NAT, unless `channel_type` changes |
| DELETE | `/notification-channels/:id` | Delete channel |
| POST | `/notification-channels/:id/test` | Send test notification. A failure answers 502 with `{"success": false, "message"}`, the message giving the failure's class (could not connect, timed out, TLS failed, HTTP status N, SMTP code N) and nothing the target said |

### Notification Dead-Letter Queue

Failed notification deliveries land here for inspection, retry, or dismissal.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/notification-dlq` | List failed notifications; those for alerts on the `ups_*` metrics only for a holder of a global `view:ups` |
| GET | `/notification-dlq/summary` | Get failure counts, which count UPS alerts' failures only for a holder of a global `view:ups` |
| POST | `/notification-dlq/:id/retry` | Retry a failed notification |
| POST | `/notification-dlq/:id/dismiss` | Dismiss a failed notification |
| DELETE | `/notification-dlq/:id` | Delete a DLQ entry |

### Maintenance Windows

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/maintenance-windows` | List maintenance windows |
| POST | `/clusters/:id/maintenance-windows` | Create window |
| PUT | `/clusters/:id/maintenance-windows/:id` | Update window |
| DELETE | `/clusters/:id/maintenance-windows/:id` | Delete window |

### DRS (Distributed Resource Scheduler)

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/drs/config` | Get DRS config |
| PUT | `/clusters/:id/drs/config` | Update DRS config |
| GET | `/clusters/:id/drs/rules` | List DRS rules |
| POST | `/clusters/:id/drs/rules` | Create DRS rule. `enabled` omitted creates it enabled |
| DELETE | `/clusters/:id/drs/rules/:rule_id` | Delete DRS rule |
| POST | `/clusters/:id/drs/evaluate` | Trigger DRS evaluation. The answer's `held_nodes[]` (`node`, `uptime_seconds`, `holdoff_seconds`) names the nodes left alone because they booted within the hold-off, `local_disk_vmids[]` the running VMs left in place because they have local disks, and `identity_refused_nodes[]` (`node`, `version`, `required_version`) the nodes no guest moves onto from a node at 9.2.33 or later |
| GET | `/clusters/:id/drs/history` | List DRS evaluation history |
| GET | `/clusters/:id/drs/ha-rules` | List HA-aware DRS rules |
| POST | `/clusters/:id/drs/ha-rules` | Create HA-aware DRS rule. `400` on a cluster older than Proxmox VE 9.0, which has no HA rules |
| DELETE | `/clusters/:id/drs/ha-rules/:name` | Delete HA-aware DRS rule |

### Rolling Updates

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/rolling-updates` | List rolling update jobs |
| POST | `/clusters/:id/rolling-updates` | Create job. `reboot_after_update` (default `false`): `true` reboots every node after its upgrade; `false` reboots one only when its upgrade installs a kernel or, for an automated upgrade, leaves `/var/run/reboot-required`. `ceph_wait` and `ceph_noout` (both default `true`, ignored on a cluster without Ceph): wait for every PG `active+clean` and the OSDs up before a node is taken down and before it is called healthy (a wait over 30 minutes pauses the job), and hold Ceph's `noout` flag while the job runs (a flag already set is left alone; the token needs `Sys.Modify` on `/`). A job carries `ceph_wait`, `ceph_noout`, `ceph_present` (`null` until Proxmox answered), `ceph_noout_state` (`""`, `held`, `already_set`, `not_held`, `released`), `ceph_noout_reason` (why it is not held, or not cleared yet) and `pause_reason` (why Nexara paused it itself). With `ceph_wait` on a Ceph cluster the nodes are taken one at a time whatever `parallelism`. `with_local_disks` (default `true`, on the job too): a running VM's local disks move with it when its node is drained and when it moves back; `false` fails such a VM's migration, as Proxmox refuses it, and the pre-flight names each one |
| GET | `/clusters/:id/rolling-updates/:id` | Get job details |
| POST | `/clusters/:id/rolling-updates/:id/start` | Start job |
| POST | `/clusters/:id/rolling-updates/:id/cancel` | Cancel job |
| POST | `/clusters/:id/rolling-updates/:id/pause` | Pause job. What the job holds (DRS and CRS pauses, disabled HA rules, Ceph's `noout`) stays held |
| POST | `/clusters/:id/rolling-updates/:id/resume` | Resume job |
| GET | `/clusters/:id/rolling-updates/:id/nodes` | List node statuses. A node waiting for Ceph carries `ceph_wait_reason` and `ceph_wait_started_at` |
| POST | `/clusters/:id/rolling-updates/:id/nodes/:nid/confirm-upgrade` | Confirm upgrade |
| POST | `/clusters/:id/rolling-updates/:id/nodes/:nid/skip` | Skip node |
| POST | `/clusters/:id/rolling-updates/preflight-ha` | Pre-flight HA check. With `with_local_disks` `false`, each running VM with local disks on the nodes is a `warning` conflict with `source` `local_disks`. `ceph` says whether the cluster runs Ceph (`status`: `absent`, `clean`, `not_clean`, `unknown`) with `reason`, `pgs_not_clean`, `pgs_total`, `osds_up` and `osds_total`; Ceph not clean or unreadable, and `parallelism` above 1 on a Ceph cluster, add `warning` conflicts with `source` `ceph`, which never set `has_errors` |

### SSH Credentials

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/ssh-credentials` | Get SSH credentials: the username, port and auth type, never the secret. `null` when none are configured, 503 when they could not be read |
| GET | `/clusters/:id/ssh-credentials/configured` | `{"configured": true}` or `false`, and nothing else: whether the cluster has SSH credentials. Needs `manage:node`, `manage:rolling_update` or `manage:ssh_credentials` on the cluster |
| PUT | `/clusters/:id/ssh-credentials` | Create/update SSH credentials |
| DELETE | `/clusters/:id/ssh-credentials` | Delete SSH credentials |
| POST | `/clusters/:id/ssh-credentials/test` | Test SSH connection |
| GET | `/clusters/:id/ssh-known-hosts` | List pinned SSH host keys |
| POST | `/clusters/:id/ssh-known-hosts` | Pin an SSH host key |
| DELETE | `/clusters/:id/ssh-known-hosts/:id` | Remove a pinned host key |

### Schedules

| Method | Path | Description |
|--------|------|-------------|
| POST | `/clusters/:id/schedules` | Create scheduled task |
| GET | `/clusters/:id/schedules` | List schedules |
| PUT | `/clusters/:id/schedules/:id` | Update schedule |
| DELETE | `/clusters/:id/schedules/:id` | Delete schedule |

### Reports

| Method | Path | Description |
|--------|------|-------------|
| GET | `/reports/schedules` | List report schedules |
| POST | `/reports/schedules` | Create report schedule |
| GET | `/reports/schedules/:id` | Get schedule |
| PUT | `/reports/schedules/:id` | Update schedule |
| DELETE | `/reports/schedules/:id` | Delete schedule |
| POST | `/reports/generate` | Generate a report |
| GET | `/reports/runs` | List report runs |
| GET | `/reports/runs/:id` | Get report run |
| GET | `/reports/runs/:id/html` | Download report as HTML |
| GET | `/reports/runs/:id/csv` | Download report as CSV |
| DELETE | `/reports/runs/:id` | Delete a run and its stored renderings (`manage:report`) |
| POST | `/reports/runs/:id/email` | Email a finished run through an email channel (`generate:report`). Body: `{"channel_id": "…", "recipients": ["…"], "with_csv": false}`; empty `recipients` uses the channel's own list |

Report types: `cluster_digest`, `backup_compliance`, `resource_utilization`, `vm_resource_usage`, `rightsizing`, `capacity_forecast`, `snapshot_inventory`, `patch_status`, `uptime_summary`.

`POST /reports/generate` and the schedule endpoints accept a `parameters` object, also returned on every run and schedule. Every key has a server-side default, so `{}` is the report as documented: `stale_after_hours` (1–8760, default 24 — backup compliance and the digest), `top_n` (1–100, default 10 — VM resource usage), `snapshot_warn_days` (1–3650, default 7 — snapshot inventory and the digest), and `sections` (`{"runs": false}` switches an optional section off). Values outside these ranges are rejected with 400. `rightsizing` covers at most the last 720 hours, the raw readings Nexara keeps; a longer `time_range_hours` is clamped and the run says so.

Every schedule carries `run_as`: the user whose grants its runs read under, stamped with whoever last saved it (`created_by` never changes). A run refuses to start while that user is deactivated.

### Tasks

| Method | Path | Description |
|--------|------|-------------|
| GET | `/tasks` | List tracked tasks. A row whose `source` is `filed` carries `filed_by`, the display name (else the email) of who filed it |
| POST | `/tasks` | Record a task Nexara dispatched, as running: how it ends is the collector's, read from Proxmox. The node its UPID names must be one of the body's cluster's (404 otherwise; 400 for a UPID naming none), and Proxmox must have the task there, asked through that cluster's own client: 400 if it does not, 502 if the read fails. It is recorded with the type Proxmox reports, the body's `description` not stored (the filing's audit entry records `description_set`, whether one was given, never its text), and a UPID already on record — in the audit log or the task archive, of any cluster — is refused with 409. The row is `source` `filed`, with the caller as who filed it, and starts when Proxmox says the task did; whoever ran the task (Nexara's own record of a dispatch, or the collector's of a task run in Proxmox) takes the row over, with its own user and source |
| PUT | `/tasks/:upid` | Report the progress of a running task the caller filed; it stays running. Any task but the caller's own filing (one Nexara dispatched, one recorded from Proxmox, another user's) is refused with 403, one that has finished with 409, and a status other than `running` or a `finished_at` with 400. A write that finds the row changed under it reads it back for the answer, and a failed read-back is 503 |
| DELETE | `/tasks` | Clear completed tasks |
| GET | `/clusters/:id/tasks/:upid` | Get Proxmox task status; 404 when the UPID's node is not one of the cluster's (see [Nodes](#nodes)) |
| GET | `/clusters/:id/tasks/:upid/log` | Get Proxmox task log; 404 when the UPID's node is not one of the cluster's |
| POST | `/clusters/:id/tasks/:upid/stop` | Stop a running Proxmox task, as Proxmox's task viewer does (`manage:task`); the stop is audited. Proxmox lets Nexara's API token stop only the tasks it started: any other needs `Sys.Modify` on the task's node for the token, else `403`. 404 when the UPID's node is not one of the cluster's |

### Audit Log

| Method | Path | Description |
|--------|------|-------------|
| GET | `/audit-log` | List audit entries across the caller's accessible clusters |
| GET | `/audit-log/recent` | The 50 most recent entries, plus up to 50 older ones for tasks still running or finished in the last hour, so a response can hold up to 100 |
| GET | `/clusters/:id/guests/:vmid/history` | One guest's History by Proxmox VMID, newest first, from the VMID's latest create, clone or restore. No `start_time` means no lower bound. Needs `view:audit`; a task's exit text, task-only rows and backup-job entries `view:task` too, status changes `view:vm` or `view:container`. `404` for an unknown cluster |
| GET | `/audit-log/actions` | List distinct action types |
| GET | `/audit-log/users` | List distinct users |
| GET | `/audit-log/export` | Export audit log |
| GET | `/audit-log/syslog-config` | Get syslog forwarding config |
| PUT | `/audit-log/syslog-config` | Update syslog config |
| POST | `/audit-log/syslog-test` | Test syslog forwarding |
| GET | `/clusters/:id/audit-log` | List audit entries for a cluster (supports `limit`/`offset`). `404` when the cluster does not exist: the entries of a removed cluster are read from `/audit-log` |
| GET | `/clusters/:id/history/ha` | What happened to the cluster's HA resources, groups and rules (`view:audit` and `view:ha`) |
| GET | `/clusters/:id/history/pools` | What happened to the cluster's resource pools (`view:cluster`, as the pool list; one pool's, `view:pool`) |
| GET | `/clusters/:id/history/mappings` | What happened to its USB and PCI resource mappings (`view:cluster`) |
| GET | `/clusters/:id/history/access` | What happened to its Proxmox users, tokens, groups, roles and permissions (`view:access`) |
| GET | `/clusters/:id/history/replication` | What happened to its replication jobs (`view:replication`) |
| GET | `/clusters/:id/history/ceph` | What happened to its Ceph OSDs, pools, monitors, managers and filesystems (`view:ceph`) |
| GET | `/clusters/:id/history/networks` | What happened to its node interfaces and SDN objects, and what was applied (`view:network`) |
| GET | `/clusters/:id/history/firewall` | What happened to its firewall rule set, options, aliases, IP sets, groups and the templates applied (`view:network`) |
| GET | `/clusters/:id/history/certificates` | What happened to its ACME accounts and plugins and each node's certificate (`view:certificate`) |
| GET | `/clusters/:id/history/metric-servers` | What happened to its metric servers (`view:cluster`) |
| GET | `/clusters/:id/history/drs` | What happened to its DRS configuration and rules and Proxmox's HA rules (`view:drs`) |
| GET | `/clusters/:id/history/options` | What happened to its datacenter options, notes and tags (`view:cluster`) |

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

Each answers one object's timeline, newest first, in the shape of a guest's History: `limit`, `offset`, `category`, `exclude_category`, `source`, `start_time`, `end_time` and `all_time`. With no `start_time` each reads only the last 7 days. All are `GET`, and gated on `view:audit` and the object's own view permission, both on the path's cluster — or instance-wide for a server, whose rows are in any cluster or none.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/clusters/:id/storages/:storage/history` | A storage, by its name as Proxmox calls it (`view:storage`). `node` leaves out what ran on another node, for a storage that is not shared |
| GET | `/pbs-servers/:id/history` | A PBS server: its configuration, datastore maintenance, jobs run from Nexara and the restores from it. `datastore` narrows it to what names that datastore, and the restores from it (`view:pbs` and `view:backup`, instance-wide) |
| GET | `/veeam-servers/:id/history` | A Veeam server, with its connection tests, its cluster and backup-object mappings, and every job and run control action taken on it (`view:veeam`, instance-wide) |
| GET | `/veeam-servers/:id/jobs/:job_id/history` | A Veeam job of that server, by Veeam's own id, with its runs stopped; a second server that repeats the id is not this job (`view:veeam`, instance-wide) |
| GET | `/veeam-servers/:id/sessions/:session_id/history` | A Veeam run of that server, by Veeam's own id (`view:veeam`, instance-wide) |
| GET | `/clusters/:id/backup-jobs/:job_id/history` | A Proxmox backup job, by the id Proxmox gave it, taken as the job's update, delete and run routes take it (a job made without an id is named by a UUID, which may start with a digit). Only the job's own rows are read (`backup_job_*` actions), so an id that is also a guest's VMID or a node's name reads none of that guest's or node's backups. The id `backup-job`, which a create filed its row under when it could not find which job it made, before creates named their jobs, reads only the rows that name it as `job_id`: those creates are in no job's History (`view:backup`) |

A run in the Veeam run listing, `GET /veeam-servers/:id/sessions`, names its job as `job_veeam_id`.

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

| Method | Path | Description |
|--------|------|-------------|
| GET | `/rbac/roles` | List roles |
| POST | `/rbac/roles` | Create role |
| GET | `/rbac/roles/:id` | Get role |
| PUT | `/rbac/roles/:id` | Update role |
| DELETE | `/rbac/roles/:id` | Delete role. `409` `role_in_use` while an LDAP or OIDC config names it as its default role, with `details.used_by` listing each config's `kind` (`ldap` or `oidc`) and `name`; nothing is deleted |
| GET | `/rbac/permissions` | List all permissions |
| GET | `/rbac/users/:user_id/roles` | List user's roles |
| POST | `/rbac/users/:user_id/roles` | Assign role to user. With `scope_type: "cluster"`, `scope_id` must name an existing cluster, or the answer is `400`; the assignment is deleted with that cluster |
| DELETE | `/rbac/users/:user_id/roles/:id` | Revoke role from user |
| GET | `/rbac/me/permissions` | List current user's permissions (`global_permissions`: those held on the whole install) and roles |

### Users

| Method | Path | Description |
|--------|------|-------------|
| GET | `/users` | List all users. `sso_linked` says whether an SSO account is bound to its provider identity, `directory_linked` whether a directory account is bound to its directory entry; neither identity is returned, and both are sent only to a caller with `manage:user` |
| GET | `/users/:id` | Get user, with `roles` (its global RBAC role names) as the list answers them; `PUT` answers the same shape |
| PUT | `/users/:id` | Update user. Deactivating the account (`is_active: false`) changes it and ends every one of its sessions in one transaction: if the sessions cannot be ended, the account stays active and the answer (`503` or `500`) says it was **not** changed. An answer that says the change **could not be confirmed** means the deactivation may have taken effect; repeating it is safe |
| DELETE | `/users/:id` | Delete user |
| DELETE | `/users/:id/totp` | Admin reset user's TOTP. Ends every session of the user in the same transaction (`503`/`500` when it cannot, and nothing is changed); a sign-in waiting at its second step is then refused `401` at `POST /auth/totp/verify-login`. The user's API keys are left as they are |
| DELETE | `/users/:id/sso-link` | Reset an SSO account's link to its provider identity (`manage:user`): its next SSO sign-in links again by address, and every session of the account ends. `400` when the account has no link, `403` for your own. The reset and the end of the sessions are one transaction: an answer that says the link was **not** reset changed nothing; one that says it **could not be confirmed** may have taken effect, and repeating it is safe. Audited as `user_sso_link_reset` |
| DELETE | `/users/:id/directory-link` | Reset a directory (LDAP) account's link to its directory entry (`manage:user`): its next sign-in or sync binds it again by address, and every session of the account ends. `400` when the account has no link, `403` for your own. One transaction, as the SSO reset. Audited as `user_directory_link_reset` |
| DELETE | `/oidc/links` | Reset the link of every SSO account at once (`manage:user`), for after an issuer change; ends every session of each, the caller's own included. Answers `{ "reset": <accounts> }`. Audited as `oidc_links_reset` |

### LDAP

| Method | Path | Description |
|--------|------|-------------|
| GET | `/ldap/configs` | List LDAP configs, oldest first. Sign-in uses the oldest enabled one |
| POST | `/ldap/configs` | Create LDAP config. An `ldap://` URL without StartTLS answers `422 insecure_ldap_transport_confirm_required` until the body sets `acknowledge_insecure_tls`; so does `PUT`. A `user_filter` or `group_filter` that is not a valid LDAP filter, with its placeholder filled in, answers `400` naming the field; so does `PUT` |
| GET | `/ldap/configs/:id` | Get LDAP config |
| PUT | `/ldap/configs/:id` | Update LDAP config |
| DELETE | `/ldap/configs/:id` | Delete LDAP config |
| POST | `/ldap/configs/:id/test` | Test LDAP connection. With `test_username`, the message also says whether the entry carries `entryUUID` or `objectGUID`, which accounts are bound to |
| POST | `/ldap/configs/:id/sync` | Sync LDAP users. Answers `users_synced`, `users_disabled`, `users_re_enabled` and `users_skipped` (a search that failed; such a user is left as they are). Only a search that found nobody disables a user; a user deactivated by hand is never re-enabled. `422` `ldap_sync_too_many_missing`, with nothing changed, when every account whose search answered is missing, or more than half (and at least three), with `details.users_missing` and `details.acknowledge_field: "acknowledge_missing"`; the same request with body `{"acknowledge_missing": N}`, N equal to the number this run finds missing, deactivates them (the `ldap_sync` audit row records `mass_miss_acknowledged` and `acknowledged_missing`), and any other N answers the `422` again with the current count; the scheduled sync never does. No sync deactivates the caller or the last active holder of global `manage:user`: they are counted in `users_kept_active` (and in `users_skipped`), `kept_active` in the audit row. Only accounts bound under this config, or under none, are synced; each account is searched with the name it last signed in with, else by its address when the user filter matches the email attribute against `{{username}}`; an account with neither is left as it is and counted in `users_not_signed_in_since_upgrade`. An entry found whose address is not the account's counts as missing, unless the account is bound to a directory entry (`entryUUID`/`objectGUID`): then only its own entry counts, found by its identifier when its name finds nobody or someone else, and an address the entry has changed moves the account to it (audited as `ldap_entry_address_changed`). An unbound account found by today's rule is bound to its entry. `409` `ldap_sync_running` while another sync of the config runs, saying when its lease ends (`details.lease_expires_at`): a sync renews its six-minute lease before each account, so one that stopped blocks the next for six minutes at most; `502` when the directory cannot be reached or bound to (nobody is disabled); `422` `unprocessable_entity` when the stored user or group filter is not a valid LDAP filter (a filter saved with an earlier release may not be: the LDAP library now requires the `)` that closes a set or a nested filter), naming the field, with nothing changed. `sync_interval_minutes` on the config schedules it, `0` is off |

### OIDC

| Method | Path | Description |
|--------|------|-------------|
| GET | `/oidc/configs` | List OIDC configs, oldest first. Sign-in uses the oldest enabled one |
| POST | `/oidc/configs` | Create OIDC config. A plain-`http` redirect URI answers `422 insecure_oidc_redirect_confirm_required` until the body sets `acknowledge_insecure_redirect`; an issuer that resolves to a private address answers `422 private_address_confirm_required`, its address in `details.ip`, until the body sets `allow_private_address` (stored, audited; a loopback, link-local, unspecified or zoned address is `400` either way); so does `PUT`, which keeps a confirmation while `issuer_url` stays the same. `relaxed_step_up` (default `false`) lets the provider's accounts confirm a 2FA setup without `auth_time` (see Two-factor setup for an SSO account); a `PUT` that leaves it out keeps the stored value, and a change is audited |
| GET | `/oidc/configs/:id` | Get OIDC config. `linked_accounts` (also in the list) counts the accounts bound to an identity of its issuer |
| PUT | `/oidc/configs/:id` | Update OIDC config. Moving `issuer_url` while accounts are linked to the current issuer answers `422 oidc_issuer_change_confirm_required`, with `details.linked_accounts`, until the body sets `acknowledge_issuer_change`: those accounts are refused at sign-in until their links are reset (`DELETE /oidc/links`) |
| DELETE | `/oidc/configs/:id` | Delete OIDC config |
| POST | `/oidc/configs/:id/test` | Test OIDC connection: `{success, message}`. Fails when the discovery document does not parse or its `authorization_endpoint` is not an http(s) URL with a host. A pass adds `auth_time_advertised`: whether `claims_supported` lists `auth_time` (what the provider says, not proof). `422 private_address_confirm_required` when the issuer now resolves to a private address the config is not confirmed for |

### Settings

| Method | Path | Description |
|--------|------|-------------|
| GET | `/settings` | List settings, by `?scope=` (`global` by default, or `user`) |
| GET | `/settings/branding` | Get branding settings |
| GET | `/settings/branding/logo-file` | Serve logo image |
| GET | `/settings/branding/favicon-file` | Serve favicon |
| POST | `/settings/branding/logo` | Upload logo |
| POST | `/settings/branding/favicon` | Upload favicon |
| GET | `/settings/:key` | Get a setting by key, by `?scope=` (`user` by default, or `global`) |
| PUT | `/settings/:key` | Create or update a setting. `scope` in the body (`user` by default); a global write needs `manage:settings` |
| DELETE | `/settings/:key` | Delete a setting, by `?scope=`. A global delete needs `manage:settings`; a user-scope one affects only the caller's own row |
| GET | `/version` | The running build: `version`, `commit`, `build_time`, `go_version`. Public, no token |
| GET | `/changelog` | Cached release notes from GitHub Releases (`{items,total}`); always `200`, empty when GitHub cannot be reached. Public, no token |

### API Keys

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api-keys` | Create an API key |
| GET | `/api-keys` | List your API keys |
| DELETE | `/api-keys/:id` | Revoke an API key |
| DELETE | `/api-keys` | Revoke all your API keys |
| GET | `/admin/api-keys` | Admin: list all API keys |
| DELETE | `/admin/api-keys/:id` | Admin: revoke any API key |

### Favorites

| Method | Path | Description |
|--------|------|-------------|
| GET | `/favorites` | List the caller's own starred clusters, nodes and guests; each kind is filtered by its own permission (`view:cluster`, `view:node`, `view:vm`) |
| POST | `/favorites` | Star one: `resource_type` (`cluster`, `node`, `vm`), `cluster_id`, and `ref` (omitted for a cluster, else the node name or VMID). Needs that kind's `view` permission in that cluster; `404` when it does not exist, `400` past 200 favorites |
| DELETE | `/favorites` | Unstar one of the caller's own, named by the same three as query parameters. Needs no permission; succeeds when it is not starred |

### Search

| Method | Path | Description |
|--------|------|-------------|
| GET | `/search` | Global search across clusters, VMs, nodes, storage, and, with a global `view:ups`, UPS devices (`type: ups`, with their `server` and no cluster). A guest's `status` is its power state, with `run_state` for a running VM's halted QEMU state, and a node's `status` is `online`, `offline` or `unknown`, both as last collected. A query equal to a guest's whole `uid` finds it, in any case, as Proxmox's search does; part of one does not |

### API Documentation

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api-docs` | Get API documentation |

## WebSocket

The WebSocket server runs on the same port as the API and provides real-time
data streaming and console access.

| Path | Description |
|------|-------------|
| `/ws` | Metric and event subscription hub |
| `/ws/console` | Node shell, a text terminal (xterm.js). `vm_serial` and `ct_attach` also upgrade here, but relay a raw VNC stream and ignore resize |
| `/ws/vnc` | VNC console proxy (noVNC) |

### Authentication

The long-lived access token is **never** accepted on a WebSocket upgrade.
Every connection requires a short-lived (60 s) scope-locked JWT minted
right before the upgrade:

| Endpoint | Purpose |
|----------|---------|
| `POST /api/v1/auth/ws-token` | Hub token for `/ws` subscription channels |
| `POST /api/v1/auth/console-token` | Console token bound to a single `(cluster, node, vmid, type)` tuple for `/ws/console` or `/ws/vnc` |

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
proxy logs, or `Referer` headers:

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
| `system:events` | Non-cluster operational events (task updates, report completion, PBS changes) | Any authenticated session |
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
  cluster has that id), with `reason` and the console `type` and nothing else: `permission` when
  the mint is refused for want of `console:*` (`403`), `scope` when `/ws/console` or
  `/ws/vnc` is opened with a token minted for another console (`403`). An expired
  or invalid token is not audited.
- A console whose sign-in or permission could not be checked for about a minute is closed with
  `1011`; that, and any other error or close code, may be retried, except
  `{"type":"error","code":"guest_not_running"}`, which means the guest is powered off.
