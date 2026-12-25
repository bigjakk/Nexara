package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
)

// firstUserAdvisoryLockKey is the constant passed to pg_advisory_xact_lock so
// concurrent /auth/register calls serialise during the count-then-create
// window. Anything fits — the value just has to be stable across processes
// (it is the lock identity in pg_locks). The lock auto-releases on COMMIT or
// ROLLBACK, so there is no caller responsibility to drop it.
const firstUserAdvisoryLockKey int64 = 0x4E455841524131 // ASCII "NEXARA1"

// MaxRefreshTokenLength is the longest refresh token, in characters, that the
// API will look at. A real one is a few dozen characters of base64.
//
// /auth/refresh's schema declares its body parameter with this bound
// (registry_auth.go), but a cookie never passes through a schema, so Refresh and
// Logout both hold the token they are given — from the body or from the cookie —
// to it themselves (refreshTokenTooLong), before anything is hashed, looked up or
// logged. Refresh answers an over-long one as an invalid token, 401 with the
// cookie cleared; Logout answers it as no token, 200 with the cookie cleared —
// except that it leaves a cookie alone when the over-long token came in the body
// and the cookie is another token, which it never looked at (see Logout).
const MaxRefreshTokenLength = 1024

// refreshTokenTooLong reports whether token is longer than any refresh token can
// be. It counts characters, as the schema's maxLength does, so a multi-byte token
// is held to the same bound as an ASCII one.
func refreshTokenTooLong(token string) bool {
	return utf8.RuneCountInString(token) > MaxRefreshTokenLength
}

// RefreshSupersededCode is the `error` code of the 409 a refresh answers with when
// another refresh of the same session replaced its token moments ago.
//
// The SPA retries a refresh once on exactly this status AND this code, so it is a
// contract between two languages, and it is spelled here once. It is also why the
// 409 is written by Refresh itself (refuseStaleRefresh) and not returned as a
// fiber.Error: errorHandler derives the envelope's `error` from the status, and
// for 409 that is "conflict" — a client matching this code would never see it,
// and the race fix would silently not work. Three tests hold it in place: the raw
// body of the answer (TestRefresh_TheSupersededAnswerCarriesItsOwnEnvelope), the
// literal itself (TestRefreshSupersededCode_IsTheLiteralTheClientMatches), and the
// client's source (TestGuard_TheSPAMatchesTheSupersededContract).
const RefreshSupersededCode = "refresh_superseded"

// authDBTimeout bounds the database work that DECIDES the answer of one Refresh,
// Logout, LogoutAll or ChangePassword; of the session insert of a sign-in — Login,
// the SSO exchange and the second step of a TOTP login through issueTokens, and
// Register's own insert, though not the rest of Register's transaction, which still
// runs on the request context; and of the deactivation of an account
// (UserHandler.Update), whose one transaction, begin to commit, is held to it.
//
// None has a deadline of its own — in Fiber the request context is
// context.Background() unless a handler sets one, so it never ends — and a pool
// with no free connection makes a caller wait for one for as long as its context
// lasts. Refresh in particular holds a connection (its transaction) while it
// waits, so an unbounded wait is not only a hang: enough of them at once hold
// every connection the process has, and then nothing in it can query the database
// at all. The bound turns that into an answer, a 503 with nothing decided, and it
// is generous for what the work is — a handful of indexed statements.
//
// It is ONE bound for the work that DECIDES the answer. The steps that enforce or
// record a decision already made — revoking the session of a refused account, the
// race check that shapes a refusal, the audit row and the event it publishes, the
// Redis cleanup — each run under a deadline of their own (authFollowUpTimeout), so
// that a request which spent its budget deciding can still do them: they would
// otherwise run on whatever was left, and a benign race loser would be answered
// with the wipe the 409 exists to prevent. The API reference states the figure.
const authDBTimeout = 15 * time.Second

// authFollowUpTimeout bounds each follow-up of a decision on its own, from a
// fresh start: short, because a follow-up is one statement or one command, and
// still a bound, because a follow-up that waited for ever would hold the response
// the decision has already been made for.
//
// The follow-ups are the audit rows — of a sign-in refused because its sessions were
// ended meanwhile, of a TOTP pending token refused before its code was looked at, of
// a registration and of a deactivation, including one whose commit could not be
// confirmed — the RBAC cache purge and the Redis cleanup that follow a deactivation or
// a sign-out, and LogoutAll's lookup of what its refresh cookie names. That lookup is
// made BEFORE LogoutAll's deciding bound begins, under a bound of its own, so that a
// statement that stalls costs the caller at most this and leaves the revoke the whole
// of authDBTimeout.
const authFollowUpTimeout = 5 * time.Second

// releaseTxTimeout bounds the rollback releaseTx sends, on a context of its own:
// the request's has usually just run out, and a rollback sent on it would never
// leave. It is part of the worst case a client has to allow for when a refresh is
// refused — the transaction is rolled back, the refused account's session revoked
// and a changed role audited, each under a bound of its own — and the API
// reference states that sum.
const releaseTxTimeout = 5 * time.Second

// logoutUnconfirmedMessage is what a sign-out says when it could not be confirmed.
// The same response deletes the browser's cookie (Logout clears it on every answer
// but the 403 and the one to a body token that is not the request's cookie, this
// one included — see Logout for why), so "try again" would be false advice: a
// browser's second attempt carries no token and is answered 200 for nothing. The
// message says what is true instead.
const logoutUnconfirmedMessage = "The sign-out could not be confirmed and the session may still be active. " +
	"A client that sent its refresh token in the request body can retry with it; " +
	"otherwise sign in again and use \"Sign out all devices\"."

// logoutAllUnconfirmedMessage is what LogoutAll says when its revoke could not be
// completed (the database unreachable, too busy, or out of the bound). Unlike Logout it clears nothing on failure — the caller is still signed
// in, with the cookie they sent — so "try again" is true here, and the sessions
// are said to be possibly still active because the revoke may have landed after
// the caller stopped waiting, or not at all.
const logoutAllUnconfirmedMessage = "Your sessions could not be revoked right now and may still be active; " +
	"you are still signed in here, so please try again shortly."

// The answers of ChangePassword when its transaction does not complete. The
// password and the end of the user's sessions are ONE transaction, so there are
// only three things to tell the user: it was not done, it was not done because
// something else got there first, or it may have been.
//
// passwordNotChangedUnavailableMessage and passwordNotChangedMessage are for a
// failure before the COMMIT, a COMMIT the server itself answered or that never
// went out, or one that reading the user back showed had not landed: the
// transaction rolled back and nothing changed — the old password and every session
// stand, and retrying is safe. passwordChangedMeanwhileMessage (a 409) is for an
// update that matched no row: the password it was conditional on is no longer the
// one in effect, or the account is gone, so nothing was changed either.
// passwordChangeUnconfirmedMessage is for a COMMIT whose outcome neither it nor the
// read that follows it could settle: the new password may be in effect, and with it
// the end of EVERY session of the account, the caller's included. If the new
// password is refused, the old one is still in effect. passwordAccountRemovedMessage
// (a 409) is for that read finding the account gone: whichever way the COMMIT went,
// there is no password left to change or to sign in with, and "try the new
// password" would send the user nowhere.
const (
	passwordNotChangedUnavailableMessage = "The database could not be reached or did not answer in time, and your password was NOT changed; please try again shortly."
	passwordNotChangedMessage            = "Failed to change the password; your password was NOT changed."
	passwordChangedMeanwhileMessage      = "Your password was changed by another request, or your account was removed, while this one was being processed; nothing was changed."
	passwordAccountRemovedMessage        = "Your account was removed while this request was being processed, so there is no password to change and none to sign in with."
	passwordChangeUnconfirmedMessage     = "Your password change could not be confirmed: the new password may be in effect, with every session of yours, this one included, signed out. " +
		"Try signing in with the new password; if it is refused, the old password is still in effect. Use \"Sign out all devices\" to be sure."
)

// logoutMatchedPreviousToken is the audit detail a sign-out leaves when it ended
// its session by the token that session had one rotation ago (see
// SessionManager.FindSessionForLogout). Audit details are readable by every
// Viewer, so this marker says only THAT it happened — never which token, hash or
// when.
const logoutMatchedPreviousToken = `{"matched":"previous_token"}`

// 13 of the 15 routes are declared in internal/api/registry_auth.go — five
// Public, seven SelfService and the Deferred console-token mint — which states
// their parameters and how each is authorized.
//
// Register and Logout stay in router.go, and it is a vocabulary gap rather than
// a parameter type: both are mounted with authOptional, which parses a session
// if one is presented and lets the request through either way. Register READS
// c.Locals("user_id") to decide whether the caller may create an account, and
// Logout reads c.Locals("user_id") — and, for an access token that authOptional
// did not parse into it, the Authorization header itself (signOutIsSomeoneElses)
// — for its ownership cross-check; neither of which a Public declaration would
// populate, since Public installs no authentication middleware at all. See
// registerAuthEndpoints.
//
// What stays here is everything a declaration cannot see: the first-user
// advisory lock, the constant-time login failure paths, the role-rotation guard
// on refresh, the session ownership check, and the "auth_source must be local"
// refusals on the profile and password edits.

// txBeginner is the one thing the auth handler needs from the connection pool:
// a transaction. It is an interface so a test can hand Refresh a transaction
// whose statements it controls and answers — the refresh races this file's
// comments describe can only be driven by deciding what each statement reports,
// and a real pool cannot be told to. *pgxpool.Pool satisfies it, and
// NewAuthHandler is the only place that converts one.
type txBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	// BeginTx begins a transaction whose isolation level the caller names. It is what a
	// transaction whose correctness DEPENDS on the level is begun with — Register's,
	// today — instead of trusting the server's default, which a role, a database or a
	// connection setting can change. UserHandler's deactivation names its level through
	// txOptionsBeginner, which this satisfies.
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// AuthHandler handles authentication endpoints.
type AuthHandler struct {
	// dummyBcrypt replaces auth.RunDummyBcrypt on the unknown-address path, which a
	// pending account takes too; a test seam.
	dummyBcrypt func(string)

	pool           txBeginner
	queries        *db.Queries
	jwtService     *auth.JWTService
	sessionManager *auth.SessionManager
	rbac           *auth.RBACEngine
	eventPub       *events.Publisher
	ldapHandler    *LDAPHandler
	oidcHandler    *OIDCHandler
	totpHandler    *TOTPHandler

	// passwordLockout counts the attempts at ChangePassword's current password;
	// SetPasswordLockoutStore puts it in Redis, and nil means the process's own
	// memory (lockoutStore), which says so once, in memoryLockoutWarning.
	passwordLockout      passwordLockoutStore
	memoryLockoutWarning sync.Once

	// loginLockout counts failed sign-ins (login_lockout.go); nil means loginMemory,
	// this handler's own, made once. rdb is the client SetPasswordLockoutStore was
	// given: what sign-in records besides its counts (a lock's release, the failures
	// that name no account), and the window of the silent console mints' audit.
	loginLockout    passwordLockoutStore
	loginMemory     *memoryPasswordLockout
	loginMemoryOnce sync.Once
	rdb             *redis.Client

	// passwordChecker stands in for auth.CheckPassword in ChangePassword when a
	// test sets it, and is nil in production (checkCurrentPassword): it exists so a
	// test can count the passwords that were actually checked.
	passwordChecker func(hash, password string) error

	// dbTimeout bounds Refresh's, Logout's, LogoutAll's and ChangePassword's
	// deciding database work; authDBTimeout when zero. followUpTimeout bounds each
	// follow-up of a decision; authFollowUpTimeout when zero. Fields rather than
	// constants so a test can make starvation fail in milliseconds instead of
	// waiting out the production bounds.
	dbTimeout       time.Duration
	followUpTimeout time.Duration
}

type totpRequiredResponse struct {
	TOTPRequired     bool   `json:"totp_required"`
	TOTPPendingToken string `json:"totp_pending_token"`
}

// NewAuthHandler creates a new auth handler. pool is required for the
// register-time advisory-lock transaction; passing nil is supported only
// for unit tests that exercise validation paths above the DB layer.
// eventPub is a constructor parameter rather than one of the Set* optional
// dependencies below on purpose: it is what carries auth events to the
// audit_entry WS feed and the syslog collector, and a setter that a future
// wiring change forgets to call would silently drop them again — which is
// exactly how they went missing before.
func NewAuthHandler(pool *pgxpool.Pool, queries *db.Queries, jwtSvc *auth.JWTService, sessMgr *auth.SessionManager, rbac *auth.RBACEngine, eventPub *events.Publisher) *AuthHandler {
	h := &AuthHandler{
		queries:        queries,
		jwtService:     jwtSvc,
		sessionManager: sessMgr,
		rbac:           rbac,
		eventPub:       eventPub,
	}
	// Assigned only when there is a pool. A nil *pgxpool.Pool stored in the
	// interface field would make `h.pool == nil` — Register's guard for the unit
	// tests that pass none — false, and the first Begin would then dereference
	// the nil pointer instead of reporting "registration unavailable".
	if pool != nil {
		h.pool = pool
	}
	return h
}

// SetLDAPHandler sets the LDAP handler reference for LDAP-aware login.
func (h *AuthHandler) SetLDAPHandler(lh *LDAPHandler) {
	h.ldapHandler = lh
}

// SetOIDCHandler sets the OIDC handler reference for SSO-aware login and token exchange.
func (h *AuthHandler) SetOIDCHandler(oh *OIDCHandler) {
	h.oidcHandler = oh
}

// SetTOTPHandler sets the TOTP handler reference for TOTP-aware login.
func (h *AuthHandler) SetTOTPHandler(th *TOTPHandler) {
	h.totpHandler = th
}

// deviceInfoFromRequest derives the DeviceInfo for a session being created.
// Any API client may set X-Nexara-Device-Type (mobile|desktop), X-Nexara-Device-Name
// and X-Nexara-Device-ID to tag its sessions; browsers send none of them, so a
// session with no headers is tagged "web". Purely descriptive metadata — it does
// not change authentication behaviour.
func deviceInfoFromRequest(c fiber.Ctx) auth.DeviceInfo {
	deviceType := strings.ToLower(strings.TrimSpace(c.Get("X-Nexara-Device-Type")))
	switch deviceType {
	case "mobile", "desktop":
		// valid, keep as-is
	default:
		deviceType = "web"
	}

	deviceName := strings.TrimSpace(c.Get("X-Nexara-Device-Name"))
	if len(deviceName) > 128 {
		deviceName = deviceName[:128]
	}

	deviceID := strings.TrimSpace(c.Get("X-Nexara-Device-ID"))
	if len(deviceID) > 128 {
		deviceID = deviceID[:128]
	}

	return auth.DeviceInfo{
		Name: deviceName,
		Type: deviceType,
		ID:   deviceID,
	}
}

type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	// RBACRole is the global role an account an administrator creates gets:
	// "viewer" (also when omitted) or "none", for a portal customer, who needs
	// none. The first account is always the administrator.
	RBACRole string `json:"rbac_role"`
}

// logoutRequest is the optional POST /auth/logout body, for clients that send
// the refresh token explicitly instead of relying on the cookie.
type logoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// String, GoString, LogValue and MarshalJSON keep the live refresh token out
// of fmt, slog and encoding/json. Logout runs next to the session-revocation
// code, which logs on every failure path, and `%v` of the decoded body is the
// natural thing to add when a logout is being rejected for reasons nobody can
// see.
//
// The json tag stays: this struct is DECODED from the request body, so
// json:"-" would silently stop body-carrying clients logging out. Only the
// marshal direction is overridden — UnmarshalJSON is a separate interface, so
// decoding is untouched.
//
// MarshalJSON is here even though nothing in the tree marshals a
// logoutRequest, and the reason is worth stating because an earlier version
// of this type left it out on exactly that argument. Production builds its
// logger with slog.NewJSONHandler (cmd/nexara/main.go:64 and :272), and for a
// value that is not itself a LogValuer the JSON handler MARSHALS it where the
// text handler formats it with %+v. A logoutRequest reached as an exported
// field of some context struct — `slog.Error("logout failed", "ctx",
// struct{ Req logoutRequest; IP string }{req, ip})` — therefore goes through
// encoding/json, not through String, and without this method it writes the
// live refresh token to stdout in cleartext. slog.Any on the type ITSELF is
// safe either way, because LogValue resolves first; it is the wrapper shape
// that needs this. So a slog call IS a serialisation here, and "nothing
// marshals it" was never the right test.
//
// It emits the REDACTED marker rather than an empty object so a log line says
// which it was. The round-trip that implies — marshal then unmarshal yields
// the literal "REDACTED" as a token — is not reachable: nothing marshals this
// type outside a log line, and anything that starts to must carry the token
// itself.
//
// The type has exactly one field and that field IS the secret, so the usual
// non-vacuity pairing — assert a non-credential value SURVIVES the rendering
// — has nothing to reach for. That does not make the type untestable, only
// differently testable: requiring the marker REDACTED to be PRESENT is the
// survivor half. Unlike exact equality against a whole literal it survives
// any rewording THAT KEEPS THE MARKER, and it fails against a String() that
// returns "" as well as one that prints the field. It is not free of
// change-detection: a reword to something like "refresh token withheld",
// which redacts perfectly well, also fails — the marker is part of the
// contract, not incidental phrasing. The slog rows pin slightly more than the
// marker, deliberately: they match on the grouped key too
// (req.refresh_token=REDACTED, and the quoted form under the JSON handler),
// because the key is what makes LogValue killable on its own rather than
// masked by String.
// TestGuard_LogoutRequestNeverPrintsTheRefreshToken does exactly that, and
// TestCredentialRedactorsAreInTheValueMethodSet pins the value receivers.
//
// Value receivers, like every other redactor in this file: fmt, slog and
// encoding/json all skip a pointer-receiver method on a value they cannot
// address.
func (l logoutRequest) String() string {
	return "logoutRequest{refresh_token:REDACTED}"
}

// GoString covers %#v, which dispatches GoStringer rather than Stringer and
// would otherwise print the struct literal with the live token in it.
func (l logoutRequest) GoString() string {
	return `handlers.logoutRequest{RefreshToken:"REDACTED"}`
}

func (l logoutRequest) LogValue() slog.Value {
	return slog.GroupValue(slog.String("refresh_token", "REDACTED"))
}

func (l logoutRequest) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		RefreshToken string `json:"refresh_token"`
	}{"REDACTED"})
}

type authResponse struct {
	User        authUserResponse `json:"user"`
	AccessToken string           `json:"access_token"`
	// RefreshToken is always empty, and MarshalJSON below is what makes that
	// true — not the three construction sites, which merely agree with it.
	// The refresh token is delivered solely as an HttpOnly cookie (see
	// RefreshCookieName); the native app that used to read it from the body
	// was removed in v1.9.x.
	//
	// The field and its live json tag stay because the shape is a published
	// contract: frontend/src/types/api.ts declares refresh_token
	// NON-OPTIONAL and docs/api-reference.md documents it as present and
	// empty, so json:"-" — the remedy used on auth.TokenPair, which nothing
	// consumes — would break existing clients here.
	RefreshToken string   `json:"refresh_token"`
	ExpiresAt    int64    `json:"expires_at"`
	Permissions  []string `json:"permissions"`
	// GlobalPermissions are the ones in Permissions held on the whole install,
	// which the controls of an object that belongs to no one cluster are offered by.
	GlobalPermissions []string `json:"global_permissions"`
}

// MarshalJSON turns three call-site invariants into one type invariant.
//
// Every response body this type produces carries "refresh_token":"" whatever
// the construction site put in the field, so a fourth construction site — a
// new endpoint, an OIDC path, a debug handler — cannot reopen the v1.9.x leak
// by forgetting the line. The three existing `RefreshToken: ""` literals are
// kept as defence in depth; they are no longer what enforces this.
//
// AccessToken is deliberately NOT blanked. Unlike String, GoString and
// LogValue below, this method is the wire format, and the access token is the
// thing the client came for.
//
// State that asymmetry as the trade-off it is, not as an achieved invariant.
// One method cannot serve both the wire and the log: because MarshalJSON
// keeps AccessToken, an authResponse reached as an exported field of a
// wrapper under slog's JSON handler — which marshals rather than formatting —
// logs a live access token. slog.Any on the response ITSELF is safe, since
// LogValue resolves first, and so is every fmt verb and the text handler;
// TestGuard_AuthResponseNeverPrintsEitherToken covers exactly those. Nothing
// logs an authResponse today, in any shape. Do not start: log the user id, not
// the response.
//
// Copy-and-blank rather than embed-and-shadow: embedding an anonymous struct
// would reorder the fields and change the emitted bytes, and the byte shape is
// the contract. `alias` must be a DEFINED type, not a Go type alias — written
// `type alias = authResponse` it would be the same type, keep this method in
// its method set, and recurse until the stack dies.
//
// NodeCertificate.MarshalJSON in internal/proxmox/types.go shares only that
// `type Alias T` trick; it is the embed-and-shadow variant, which is the one
// deliberately NOT used here. Read it for the defined-type idiom, not for the
// structure.
//
// VALUE receiver: all three sites hand `authResponse{...}` to c.JSON as an
// unaddressable value, and encoding/json skips a pointer-receiver MarshalJSON
// on one of those — a pointer receiver would compile, lint clean and blank
// nothing.
func (a authResponse) MarshalJSON() ([]byte, error) {
	type alias authResponse
	blanked := alias(a)
	blanked.RefreshToken = ""
	return json.Marshal(blanked)
}

// String, GoString and LogValue redact BOTH tokens. AccessToken is a live
// bearer JWT for its whole TTL, so a `%v` of an authResponse in an error, or a
// slog.Any on the way out of a login handler, hands out a working session.
// fmt reaches String for %v/%s/%q/%x/%X/%+v/fmt.Sprint and error wrapping, and
// GoStringer — not Stringer — for %#v, which is why GoString is separate.
//
// The user identity and expiry stay visible; they are what makes a redacted
// line worth logging, and they are already Viewer-readable.
func (a authResponse) String() string {
	return "authResponse{user:" + a.User.Email + " access_token:REDACTED refresh_token:REDACTED expires_at:" +
		strconv.FormatInt(a.ExpiresAt, 10) + "}"
}

func (a authResponse) GoString() string {
	return `handlers.authResponse{User:handlers.authUserResponse{Email:"` + a.User.Email +
		`"}, AccessToken:"REDACTED", RefreshToken:"REDACTED", ExpiresAt:` +
		strconv.FormatInt(a.ExpiresAt, 10) + `}`
}

func (a authResponse) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("user_id", a.User.ID.String()),
		slog.String("email", a.User.Email),
		slog.Int64("expires_at", a.ExpiresAt),
	)
}

type authUserResponse struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
}

// Register handles user registration.
//
// First user is auto-promoted to admin and requires no auth. Subsequent
// users require a caller holding manage:user (authOptional middleware +
// callerMayCreateAccounts).
//
// The two answer differently, because they are for different callers. The first
// registration signs the new administrator in: tokens, the refresh cookie and a
// session, like a login. A registration by an administrator signs nobody in — it
// answers 201 with the new account's record and creates no session, returns no
// token and sets no cookie, because the caller already has a session of their own
// and must keep it.
//
// Order of operations (Findings #17, #18):
//   - Cheap validation (body shape, email format, password complexity) runs
//     first, before any DB or bcrypt work — bcrypt at cost 12 burns ~80–100ms
//     per call, so an unauthenticated attacker spamming /auth/register would
//     otherwise force every request through an expensive hash even though
//     the admin gate would reject all of them.
//   - The count-then-create pair runs inside a transaction guarded by
//     pg_advisory_xact_lock so two simultaneous registrations on a fresh
//     install can't both observe count == 0 and both promote themselves to
//     admin. The lock is released automatically when the transaction commits
//     or rolls back.
//   - HashPassword runs only after the admin gate passes. Failed gates burn
//     no bcrypt CPU.
func (h *AuthHandler) Register(c fiber.Ctx) error {
	var req registerRequest
	if err := c.Bind().Body(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.Email == "" || req.Password == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Email and password are required")
	}

	// The invite's rule, as a change of address: plain ASCII, no display name.
	email, err := portal.ParseInviteAddress(req.Email)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid email address")
	}
	req.Email = email
	if req.RBACRole != "" && req.RBACRole != "viewer" && req.RBACRole != "none" {
		return fiber.NewError(fiber.StatusBadRequest, "rbac_role must be viewer or none")
	}

	// Validate password complexity before any DB or bcrypt work — this is a
	// pure-string check that costs microseconds, while bcrypt costs ~80–100ms.
	if err := auth.ValidatePasswordStrength(req.Password); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	if h.pool == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "registration unavailable")
	}

	// Whether the caller may create accounts, asked before the transaction: the RBAC
	// engine reads the pool, and a request holding a connection must not ask for a
	// second. It decides only when the count below says this is not the first account.
	mayCreate, permErr := h.callerMayCreateAccounts(c)

	// READ COMMITTED, by name. The count below has to see the registration that held
	// the advisory lock before this one, and it does only if its snapshot is taken
	// AFTER the lock is granted: every statement of a READ COMMITTED transaction takes
	// its own, so the CountUsers that follows the lock sees the earlier registration's
	// commit. Under REPEATABLE READ the snapshot is taken by the transaction's FIRST
	// statement — the lock request itself, before it blocks — and two concurrent first
	// registrations would both read a count of 0 and both be told they are the first:
	// two administrators, and two sessions handed out (internal/db's
	// TestRegister_TwoConcurrentFirstRegistrations shows both outcomes against
	// Postgres). That used to rest on the server's default. It matters more now that
	// the answer decides who is signed in: the first registration is, an
	// administrator's is not.
	tx, err := h.pool.BeginTx(c.Context(), pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to start transaction")
	}
	// Rollback runs after request context is already cancelled on a happy
	// commit (no-op since the tx is closed) or after an early return on
	// failure (the request context may also be cancelled). Bound the
	// rollback context so a hung Postgres can't pin the connection — and
	// log non-ErrTxClosed failures so a leaked transaction is observable.
	defer func() {
		rbCtx, rbCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer rbCancel()
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			slog.Warn("register: transaction rollback failed", "error", rbErr)
		}
	}()

	// Serialise concurrent first-user registrations. The transaction-scoped
	// advisory lock forces any other Register call to block here until we
	// commit or roll back, so the count we read on the next line is the
	// authoritative answer for this candidate registration. Lock auto-
	// releases on COMMIT/ROLLBACK.
	if _, err := tx.Exec(c.Context(), "SELECT pg_advisory_xact_lock($1)", firstUserAdvisoryLockKey); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to acquire registration lock")
	}

	q := h.queries.WithTx(tx)

	count, err := q.CountUsers(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to check user count")
	}

	// Whether this is the bootstrap registration (no account exists yet) or an
	// administrator creating one is decided here, under the advisory lock, and it
	// decides two things below: the role the account gets, and whether anyone is
	// signed in as a result of it.
	firstUser := count == 0
	role := "user"
	if firstUser {
		role = "admin"
	} else {
		if permErr != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Permission check failed")
		}
		if !mayCreate {
			// Reject before bcrypt — this is the entire point of #17.
			return fiber.NewError(fiber.StatusForbidden, "Only admins can register new users")
		}
	}

	// An address that differs from an account's only by case is that account's: refused
	// as a duplicate, under the advisory lock, so two registrations cannot both pass.
	taken, err := q.EmailTakenIgnoringCase(c.Context(), req.Email)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to check the email address")
	}
	if taken {
		return fiber.NewError(fiber.StatusConflict, "Email already registered")
	}

	// Admin gate passed (or this is the first user). Hash the password now.
	// Note: bcrypt runs while we still hold the advisory lock and a pool
	// connection. That's deliberate — non-admin attempts were already
	// rejected above with no bcrypt work, so an unauthenticated attacker
	// cannot pin pool slots through this path. The remaining path
	// (authenticated admin or first-user) is bounded by the auth limiter
	// (15 req/min/IP) and is intentionally serialised so concurrent
	// first-user registrations cannot both observe count == 0.
	hashedPassword, err := auth.HashPassword(req.Password)
	if err != nil {
		// ValidatePasswordStrength already ran above, so password-class errors
		// here would be a logic bug. Any other error path is a server fault.
		if errors.Is(err, auth.ErrPasswordTooShort) || errors.Is(err, auth.ErrPasswordTooLong) || errors.Is(err, auth.ErrPasswordWeak) {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to process password")
	}

	displayName := req.DisplayName
	if displayName == "" {
		displayName = req.Email
	}

	user, err := q.CreateUser(c.Context(), db.CreateUserParams{
		Email:        req.Email,
		PasswordHash: hashedPassword,
		DisplayName:  displayName,
		IsActive:     true,
		Role:         role,
	})
	if err != nil {
		if isDuplicateKeyError(err) {
			return fiber.NewError(fiber.StatusConflict, "Email already registered")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create user")
	}

	// The RBAC role (admin -> Admin, user -> Viewer unless the request asked for none)
	// is part of the registration's transaction: an account whose role could not be
	// assigned is not created, so the caller never hears 201 for an account that lacks
	// the role it was given.
	noRole := !firstUser && req.RBACRole == "none"
	rbacRoleID := viewerRoleID
	if role == "admin" {
		rbacRoleID = adminRoleID
	}
	if !noRole {
		if _, err := q.AssignUserRole(c.Context(), db.AssignUserRoleParams{
			UserID:    user.ID,
			RoleID:    rbacRoleID,
			ScopeType: "global",
		}); err != nil {
			slog.Error("register: could not assign the account's role; the account was not created", "error", err)
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to assign the account's role; no account was created")
		}
	}

	if err := tx.Commit(c.Context()); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to commit registration")
	}

	// An administrator created this account for someone else. The administrator is
	// signed in already and stays signed in as themselves: nothing is issued for the
	// new account — no session, no access token in the body, no cookie — and the
	// answer is the account's record.
	//
	// This endpoint serves two callers, and used to give both the same answer. The
	// bootstrap caller has no session, and the first administrator's is what it is
	// for. An administrator adding a user (the Users page) has one, and was handed a
	// session for the NEW account as well: its access token in the body, and — the
	// part that did the damage — its refresh cookie on the administrator's browser,
	// which replaced their own, so that their next refresh resumed as the account they
	// had just created and what they did from then on was audited as that account. The
	// new account signs in for itself, with the password it was given.
	if !firstUser {
		// The actor is the administrator who made the request — read from the request,
		// which is also where an API key's id is picked up — and the resource is the
		// account they created. The account exists by now, so the row is written on a
		// follow-up deadline: a slow audit insert must not hold the answer.
		rbacRole := "viewer"
		if noRole {
			rbacRole = "none"
		}
		details, _ := json.Marshal(map[string]string{"email": user.Email, "role": user.Role, "rbac_role": rbacRole})
		h.withFollowUp(c, func() {
			AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, "auth", user.ID.String(), "register", details)
		})

		return c.Status(fiber.StatusCreated).JSON(authUserResponse{
			ID:          user.ID,
			Email:       user.Email,
			DisplayName: user.DisplayName,
			Role:        user.Role,
		})
	}

	refreshToken, err := h.jwtService.GenerateRefreshToken()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to generate refresh token")
	}

	// The account was created a moment ago, in this very request, so the epoch on
	// the row CreateUser returned is the credential's generation: there is no earlier
	// check for a revoke-all to have outdated. The insert is still conditional like
	// every other, so a session cannot be minted for an account that was deactivated
	// or removed in the meantime.
	//
	// The insert is bounded like issueTokens': it is database work on a request
	// context that never ends, and a pool with no free connection would hold the
	// registration for as long as it took.
	sessionCtx, cancelSession := h.dbContext(c)
	session, err := h.sessionManager.CreateSession(
		sessionCtx, user.ID, user.AuthEpoch, refreshToken, user.Role,
		c.Get("User-Agent"), c.IP(),
		h.jwtService.RefreshTokenTTL(),
		deviceInfoFromRequest(c),
	)
	cancelSession()
	if err != nil {
		if errors.Is(err, auth.ErrSessionRefused) {
			refusedDetails, _ := json.Marshal(map[string]string{"email": user.Email, "ip": c.IP()})
			h.withFollowUp(c, func() {
				AuditLogAs(c, h.queries, h.eventPub, user.ID, pgtype.UUID{}, "auth", user.ID.String(), signInRefusedAuditAction, refusedDetails)
			})
		}
		return sessionNotCreated(user.ID, err)
	}

	// Minted once the session exists: the token names it (see issueTokens).
	accessToken, expiresAt, err := h.jwtService.GenerateAccessToken(user.ID, user.Email, user.Role, session.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to generate access token")
	}

	details, _ := json.Marshal(map[string]string{"email": user.Email, "role": user.Role})
	h.withFollowUp(c, func() {
		AuditLogAs(c, h.queries, h.eventPub, user.ID, pgtype.UUID{}, "auth", user.ID.String(), "register", details)
	})

	perms, globalPerms := h.loadPerms(c, user.ID)

	setRefreshCookie(c, refreshToken, h.jwtService.RefreshTokenTTL())

	return c.Status(fiber.StatusCreated).JSON(authResponse{
		User: authUserResponse{
			ID:          user.ID,
			Email:       user.Email,
			DisplayName: user.DisplayName,
			Role:        user.Role,
		},
		AccessToken:       accessToken,
		RefreshToken:      "",
		ExpiresAt:         expiresAt.Unix(),
		Permissions:       perms,
		GlobalPermissions: globalPerms,
	})
}

// callerMayCreateAccounts says whether the caller holds manage:user globally, the
// permission the user-management routes declare (registry_users.go). It used to be
// the legacy users.role column, which only the first account has, so an RBAC Admin
// could not add a user. An anonymous caller may not. authOptional installs the RBAC
// engine for an API key only, so a session's caller is asked of the handler's own.
func (h *AuthHandler) callerMayCreateAccounts(c fiber.Ctx) (bool, error) {
	userID, _ := c.Locals("user_id").(uuid.UUID)
	if userID == uuid.Nil {
		return false, nil
	}
	eng, _ := c.Locals("rbac_engine").(permissionEngine)
	if eng == nil && h.rbac != nil {
		eng = h.rbac
	}
	if eng == nil {
		return false, errors.New("register: no RBAC engine to ask")
	}
	ok, err := eng.HasGlobalPermission(c.Context(), userID, "manage", "user")
	if err != nil {
		return false, fmt.Errorf("register: permission check: %w", err)
	}
	return ok, nil
}

// Login handles user authentication.
//
// Lookup-first ordering: a local user's password is NEVER shipped to the
// LDAP server (closes the data leak from Finding #12 where every login
// attempt's plaintext password was sent to LDAP regardless of auth_source).
//
// Constant-time failure paths: every rejection runs a dummy bcrypt so a
// stopwatch on /auth/login cannot distinguish "real local user, bad
// password" from "no such user", "OIDC user trying password login", or
// "disabled account" (closes Finding #11 username-enumeration timing
// oracle).
//
// Residual oracle (LDAP-enabled deployments only): when LDAP is enabled
// AND the email is unknown locally, the request takes one LDAP roundtrip
// PLUS the dummy bcrypt; when LDAP is disabled it takes only the dummy
// bcrypt. The wall-clock differential leaks "this email is/isn't in your
// directory" — a strictly weaker oracle than #11 (it's about directory
// membership, not local-account existence) and unavoidable without
// disabling JIT-provisioning of new LDAP users on first login. Operators
// who accept this trade can leave it; tighter postures should disable JIT
// and pre-provision LDAP users.
func (h *AuthHandler) Login(c fiber.Ctx, p *apischema.Params) error {
	email := p.String("email")
	password := p.String("password")

	// Counted before anything else is looked at: a locked identifier is answered 429
	// whether or not it names an account (login_lockout.go). Every failure below goes
	// through refuseSignIn, every success clears the count. A browser that has signed
	// in with this identifier before is counted in its own budget instead, and every
	// success seals the identifier into its cookie (login_device.go).
	subject := h.loginSubject(email)
	device := h.trustedLoginDevice(c, subject, nil)
	budget := subject
	if device != "" {
		budget = h.loginDeviceSubject(device, "")
	}
	attempt, err := h.admitLoginAttempt(c, budget)
	if err != nil {
		return err
	}
	attempt.device = device != ""

	user, err := h.queries.GetUserByEmail(c.Context(), email)
	// An invited account that has not set its password yet (an empty hash) is taken
	// as an address that names no account: no password can sign in to it, and a
	// directory user with the address takes it over (adoptPendingAccount), so the
	// directory is asked as for an unknown address, the same answer and time.
	// A service user signs in to nothing (service_users.go), so its name is taken the same way.
	if err == nil && (user.AuthSource == authSourceService || user.AuthSource == "local" && user.PasswordHash == "") {
		err = pgx.ErrNoRows
	}
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to look up user")
		}
		// No local user with this email. If LDAP is enabled, try it —
		// the LDAP path handles JIT-provisioning of new directory users.
		// Otherwise fall through to a dummy bcrypt so timing matches the
		// "real user, bad password" path.
		dir := directorySignIn{device: device}
		if ldapUser, ok := h.tryLDAPLogin(c, email, password, &dir); ok {
			h.forgetLoginFailures(c, attempt)
			h.forgetLoginFailures(c, dir.entry)
			h.rememberLoginDevice(c, subject, ldapUser)
			return h.issueOrTOTP(c, ldapUser, ldapUser.AuthEpoch, "ldap_login", nil, "", dir.pending)
		}
		if dir.locked != nil {
			return dir.locked
		}
		if err := h.directorySignInNotChecked(c, attempt, &dir); err != nil {
			return err
		}
		if h.dummyBcrypt != nil {
			h.dummyBcrypt(password)
		} else {
			auth.RunDummyBcrypt(password)
		}
		if dir.account != nil {
			// A name the directory answers to other than the account's address.
			return h.refuseSignIn(c, attempt, dir.account, "directory_rejected", dir.entry)
		}
		return h.refuseSignIn(c, attempt, nil, "unknown_account", dir.entry)
	}

	switch user.AuthSource {
	case "ldap":
		dir := directorySignIn{device: device}
		if ldapUser, ok := h.tryLDAPLogin(c, email, password, &dir); ok {
			h.forgetLoginFailures(c, attempt)
			h.forgetLoginFailures(c, dir.entry)
			h.rememberLoginDevice(c, subject, ldapUser)
			return h.issueOrTOTP(c, ldapUser, ldapUser.AuthEpoch, "ldap_login", nil, "", dir.pending)
		}
		if dir.locked != nil {
			return dir.locked
		}
		if err := h.directorySignInNotChecked(c, attempt, &dir); err != nil {
			return err
		}
		// Pad failure to keep timing roughly aligned with the local-bcrypt
		// path. LDAP roundtrip dominates wall-clock anyway, so this is a
		// best-effort defence-in-depth, not a strict equaliser.
		auth.RunDummyBcrypt(password)
		return h.refuseSignIn(c, attempt, &user, "directory_rejected", dir.entry)
	case "oidc":
		// OIDC-sourced users cannot log in via password. Burn equivalent
		// CPU so the response time is indistinguishable from a real
		// local user with a wrong password.
		auth.RunDummyBcrypt(password)
		return h.refuseSignIn(c, attempt, &user, "sso_only_account")
	}

	// auth_source == "local", with a password, from here.
	if !user.IsActive {
		auth.RunDummyBcrypt(password)
		return h.refuseSignIn(c, attempt, &user, "account_disabled")
	}

	if err := auth.CheckPassword(user.PasswordHash, password); err != nil {
		return h.refuseSignIn(c, attempt, &user, "wrong_password")
	}
	h.forgetLoginFailures(c, attempt)
	h.rememberLoginDevice(c, subject, user)

	// user is the row read BEFORE the password was compared, in one statement with
	// the hash that was compared, so user.AuthEpoch is the generation of exactly the
	// credential that was just accepted: a password change commits the new hash and a
	// new epoch together, and a change that lands during the comparison (bcrypt takes
	// the better part of a hundred milliseconds) leaves the session below to be
	// refused, not minted on the password that has just been replaced.
	return h.issueOrTOTP(c, user, user.AuthEpoch, "login", nil, "", nil)
}

// tryLDAPLogin attempts LDAP authentication. Returns the DB user and true on success.
//
// Failure modes are logged at WARN with the client address and the class of the
// failure (ldapFailureClass), never what was typed, so an admin investigating "why
// is LDAP login broken" gets a signal without the silent-failure mode the original
// implementation suffered from.
//
// Residual race (acknowledged): if a local user with the same email is
// being created concurrently with a JIT-provisioning LDAP login, the LDAP
// path still ships the password to the LDAP server before the duplicate-key
// path discovers the conflict. Vanishingly narrow window in practice and
// no different from the LDAP-bound attempt the user was about to make
// anyway, but worth documenting.
//
// What happens once the directory has said yes — the account's lookup or creation,
// the epoch the session will be conditional on, the active check, the role sync — is
// provisionLDAPUser, which is what the tests drive: the bind itself needs a
// directory.
// The directory entry has a budget of its own (loginEntrySubject), counted after the
// search found it and before the bind: one entry answers to several names, and each
// typed name has a budget. Its lock is the same 429 (out.locked), and a failed bind
// is audited under the entry's account when it has one (out.account).
func (h *AuthHandler) tryLDAPLogin(c fiber.Ctx, email, password string, out *directorySignIn) (db.User, bool) {
	if h.ldapHandler == nil {
		return db.User{}, false
	}

	ldapCfg, err := h.queries.GetEnabledLDAPConfig(c.Context())
	if err != nil {
		// pgx.ErrNoRows here is the common case — LDAP just isn't enabled.
		// Don't log that. Other DB errors are operationally interesting.
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("ldap login: failed to load config", "error", err)
		}
		return db.User{}, false
	}

	authCfg, err := h.ldapHandler.BuildLDAPConfigFromDB(ldapCfg)
	if err != nil {
		slog.Warn("ldap login: invalid stored config", "ip", c.IP(), "error", err)
		return db.User{}, false
	}

	// Typed errors carry the class: logged so admins can tell "wrong password" from
	// "directory unreachable" without the client learning which.
	// A directory that cannot be opened (no connection, no service bind) or did not
	// answer has not checked the password: out.unavailable, and nothing is spent.
	dir, err := h.ldapHandler.openSignIn(authCfg)
	if err != nil {
		slog.Warn("ldap login: authentication failed", "ip", c.IP(), "reason", ldapFailureClass(err))
		out.unavailable = true
		return db.User{}, false
	}
	defer dir.Close()
	ldapUser, err := dir.Search(email)
	if err != nil {
		slog.Warn("ldap login: authentication failed", "ip", c.IP(), "reason", ldapFailureClass(err))
		out.unavailable = errors.Is(err, auth.ErrLDAPUnavailable)
		return db.User{}, false
	}

	entry := h.loginEntrySubject(ldapUser.DN)
	if out.device != "" {
		entry = h.loginDeviceSubject(out.device, ldapUser.DN)
	}
	out.entry, out.locked = h.admitLoginAttempt(c, entry)
	out.entry.device = out.device != ""
	if out.locked != nil {
		return db.User{}, false
	}
	if err := dir.Authenticate(ldapUser, password); err != nil {
		slog.Warn("ldap login: authentication failed", "ip", c.IP(), "reason", ldapFailureClass(err))
		if errors.Is(err, auth.ErrLDAPUnavailable) {
			out.unavailable = true
			return db.User{}, false
		}
		out.account = h.directoryAccount(c, ldapCfg.ID, ldapUser, email)
		out.refused = errors.Is(err, auth.ErrLDAPUserRefused)
		return db.User{}, false
	}

	return h.provisionLDAPUser(c, ldapCfg, ldapUser, email, out)
}

// directorySignIn is what a directory sign-in learned beyond its answer: the entry's
// budget (not counted when no entry was found), its lock's 429 when that budget is
// spent, and the account a failed bind is audited under. unavailable: the directory did
// not check the password (directoryUnavailableMessage). refused: the directory refused
// the entry itself (locked or inactivated by its policy). mismatch: the password was
// right, but the entry's address names an account bound to another entry (account).
// pending: what an account with a second factor writes once its code has passed.
// device: the trusted device the sign-in came from, whose own budget stands in for the
// entry's (login_device.go); "" for none.
type directorySignIn struct {
	device      string
	entry       loginAttempt
	locked      error
	account     *db.User
	unavailable bool
	refused     bool
	mismatch    bool
	pending     *pendingDirectoryEntry
}

// The answers of a directory sign-in that is neither a success nor a wrong password.
// The mismatch names no entry and no address: the person learns what to do, an
// attacker nothing (it is the SSO identity_mismatch's wording).
const (
	directoryUnavailableMessage = "The directory did not answer, so your password could not be checked. " +
		"Nothing was counted against your account; try again shortly."
	ldapEntryMismatchMessage = "This sign-in does not match the directory entry your account is linked to. " +
		"Contact an administrator."
)

// directorySignInNotChecked answers a directory sign-in that ended without a wrong
// password, and gives back the attempts it took (the typed name's, a, and the entry's):
// 503 when the directory did not answer; the 401 of any refused sign-in when the
// directory refused the entry itself, which its own policy limits (audited once, reason
// directory_refused); 403 for an entry that is not the account's, audited as a failed
// sign-in under that account with the fixed reason identity_mismatch. nil for every
// other failure, which the caller refuses as before.
func (h *AuthHandler) directorySignInNotChecked(c fiber.Ctx, a loginAttempt, dir *directorySignIn) error {
	if !dir.unavailable && !dir.mismatch && !dir.refused {
		return nil
	}
	h.handBackLoginAttempt(c, a)
	h.handBackLoginAttempt(c, dir.entry)
	if dir.unavailable {
		return fiber.NewError(fiber.StatusServiceUnavailable, directoryUnavailableMessage)
	}
	if dir.refused {
		h.recordFailedSignIn(c, a, dir.account, "directory_refused")
		return fiber.NewError(fiber.StatusUnauthorized, "Invalid email or password")
	}
	slog.Warn("ldap login: refused a sign-in whose directory entry is not the one the account is bound to", "user_id", dir.account.ID)
	h.recordFailedSignIn(c, a, dir.account, "identity_mismatch")
	return fiber.NewError(fiber.StatusForbidden, ldapEntryMismatchMessage)
}

// directoryAccount is the directory account of an entry the search found, looked up
// as provisionLDAPUser does (ldapAccountForEntry), or nil.
func (h *AuthHandler) directoryAccount(c fiber.Ctx, cfgID uuid.UUID, entry *auth.LDAPUser, typed string) *db.User {
	acct, err := ldapAccountForEntry(c.Context(), h.queries, cfgID, entry, typed)
	if err != nil || !acct.Found {
		return nil
	}
	return &acct.User
}

// ProveDirectoryPassword checks the password of the caller's own directory account
// for POST /auth/totp/setup (TOTPHandler.BeginSetup, through the function
// wireAuthCompositions gives it), as a sign-in would: the same directory session
// (open, search, bind), the entry found by the name the account last signed in with
// (users.ldap_login_name; its address when none is stored and the user filter matches
// the address, as the sync searches), and accepted only when that entry is the
// account's (sameAddress, the sync's rule). The bind is counted, before it is made, in
// the sign-in's two budgets: the name's (loginSubject) and the entry's
// (loginEntrySubject). So a guesser holding a stolen session spends the budgets a
// sign-in spends, and Nexara's lock sits in front of the directory's own.
//
// Unlike a sign-in it fails closed: an attempt that cannot be counted is refused 503,
// with nothing sent to the directory. A wrong password is 403 (not 401: see
// refuseWrongPassword), the attempt that uses up a budget the 429 of the sign-in lock
// it arms, audited as a sign-in's is; a locked budget is 429; a directory that cannot
// be reached is 503. A right password gives back only the attempts it took, as
// ProveCurrentPassword does. Nothing typed is logged: only classes of failure.
//
// nil means the password is right and the route may go on.
func (h *AuthHandler) ProveDirectoryPassword(c fiber.Ctx, userID uuid.UUID, password string) error {
	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return totpSetupNotChecked("read the user", userID, err)
	}
	if user.AuthSource != "ldap" {
		return fiber.NewError(fiber.StatusForbidden, "This account does not sign in through a directory")
	}
	if h.ldapHandler == nil {
		slog.Error("two-factor setup: no LDAP handler is wired, so no directory account can prove its password", "user_id", userID)
		return fiber.NewError(fiber.StatusServiceUnavailable, totpDirectoryUnavailableMessage)
	}
	ldapCfg, err := h.queries.GetEnabledLDAPConfig(c.Context())
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		slog.Warn("two-factor setup: no LDAP configuration is enabled, so the directory password cannot be checked", "user_id", userID)
		return fiber.NewError(fiber.StatusServiceUnavailable, totpDirectoryUnavailableMessage)
	case err != nil:
		return totpSetupNotChecked("read the LDAP configuration", userID, err)
	}
	name := user.LdapLoginName
	if name == "" {
		if userFilterMatchesAddress(ldapCfg.UserFilter, ldapCfg.EmailAttribute) != filterMatches {
			return fiber.NewError(fiber.StatusForbidden, totpDirectorySignInAgainMessage)
		}
		name = user.Email
	}
	authCfg, err := h.ldapHandler.BuildLDAPConfigFromDB(ldapCfg)
	if err != nil {
		slog.Error("two-factor setup: the stored LDAP configuration is not usable", "user_id", userID, "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, totpSetupFailedMessage)
	}

	dir, err := h.ldapHandler.openSignIn(authCfg)
	if err != nil {
		slog.Warn("two-factor setup: the directory could not be opened", "user_id", userID, "reason", ldapFailureClass(err))
		return fiber.NewError(fiber.StatusServiceUnavailable, totpDirectoryUnavailableMessage)
	}
	defer dir.Close()
	entry, err := dir.Search(name)
	switch {
	case errors.Is(err, auth.ErrLDAPUserNotFound):
		slog.Warn("two-factor setup: the account's directory entry was not found", "user_id", userID)
		return fiber.NewError(fiber.StatusForbidden, totpDirectoryEntryMissingMessage)
	case err != nil:
		slog.Warn("two-factor setup: the directory search failed", "user_id", userID, "reason", ldapFailureClass(err))
		return fiber.NewError(fiber.StatusServiceUnavailable, totpDirectoryUnavailableMessage)
	case boundUnder(user.LdapConfigID, ldapCfg.ID) && entry.EntryID != user.LdapEntryID,
		entry.Email == "" || !sameAddress(entry.Email, user.Email):
		// A bound account is its entry, whatever another entry's address says.
		slog.Warn("two-factor setup: the name the account signs in with finds another directory entry", "user_id", userID)
		return fiber.NewError(fiber.StatusForbidden, totpDirectoryEntryMissingMessage)
	}

	// An attempt admitted here and then not checked (the next budget is locked, or
	// could not be counted) is handed back, so it cannot leave a lock armed that no
	// password tripped and no audit row records.
	// A browser that has signed in with the name counts in its own budgets, as at sign-in.
	subjects := []uuid.UUID{h.loginSubject(name), h.loginEntrySubject(entry.DN)}
	device := h.trustedLoginDevice(c, subjects[0], &user)
	if device != "" {
		subjects = []uuid.UUID{h.loginDeviceSubject(device, ""), h.loginDeviceSubject(device, entry.DN)}
	}
	attempts := make([]loginAttempt, 0, 2)
	for _, subject := range subjects {
		a, locked := h.admitLoginAttempt(c, subject)
		a.device = device != ""
		if locked == nil && !a.counted {
			locked = fiber.NewError(fiber.StatusServiceUnavailable, totpSetupUnavailableMessage)
		}
		if locked != nil {
			for _, admitted := range attempts {
				h.handBackLoginAttempt(c, admitted)
			}
			return locked
		}
		attempts = append(attempts, a)
	}
	if err := dir.Authenticate(entry, password); err != nil {
		if errors.Is(err, auth.ErrLDAPUnavailable) || errors.Is(err, auth.ErrLDAPUserRefused) {
			// Not checked, or refused by the directory's own policy: nothing is spent.
			slog.Warn("two-factor setup: the directory did not check the password", "user_id", userID, "reason", ldapFailureClass(err))
			for _, a := range attempts {
				h.handBackLoginAttempt(c, a)
			}
			if errors.Is(err, auth.ErrLDAPUserRefused) {
				return fiber.NewError(fiber.StatusForbidden, "The directory refused your account (it may be locked or disabled there), so your password could not be checked.")
			}
			return fiber.NewError(fiber.StatusServiceUnavailable, totpDirectoryUnavailableMessage)
		}
		slog.Warn("two-factor setup: wrong directory password", "user_id", userID, "ip", c.IP(), "reason", ldapFailureClass(err))
		var locked error
		for _, a := range attempts {
			if a.res.admission == lockoutAdmittedLast {
				h.recordLoginLock(c, a, &user)
				if locked == nil {
					locked = lockedFor(c, a.res.retryAfter, loginLockedMessage(a.res.retryAfter))
				}
			}
		}
		if locked != nil {
			return locked
		}
		return fiber.NewError(fiber.StatusForbidden, "Directory password is incorrect")
	}
	for _, a := range attempts {
		h.handBackLoginAttempt(c, a)
	}
	return nil
}

// The answers of a directory account's proof that are not the sign-in's own.
const (
	totpDirectoryUnavailableMessage = "Your directory password cannot be checked right now because the directory could not be reached; " +
		"nothing was changed. Try again shortly."
	totpDirectorySignInAgainMessage = "Nexara does not know the name you sign in to the directory with yet. Sign out and sign in again, " +
		"then set up two-factor authentication."
	totpDirectoryEntryMissingMessage = "Your directory entry could not be found under the name you sign in with, so your password " +
		"cannot be checked. Sign out and sign in again, then set up two-factor authentication."
)

// ldapFailureClass names what went wrong with a directory sign-in, for the log, and
// nothing else: the directory's error text can carry the search filter, and with it
// what was typed into the sign-in form, which is sometimes a password.
func ldapFailureClass(err error) string {
	switch {
	case errors.Is(err, errLDAPSyncTooManyMissing):
		return "too_many_missing"
	case errors.Is(err, auth.ErrLDAPConnection):
		return "connection_failed"
	case errors.Is(err, auth.ErrLDAPBindCredentials):
		return "service_bind_failed"
	case errors.Is(err, auth.ErrLDAPUnavailable):
		return "directory_unavailable"
	case errors.Is(err, auth.ErrLDAPUserRefused):
		return "directory_refused"
	case errors.Is(err, auth.ErrLDAPSearchFailed):
		return "search_failed"
	case errors.Is(err, auth.ErrLDAPFilterInvalid):
		return "filter_invalid"
	case errors.Is(err, auth.ErrLDAPUserNotFound):
		return "user_not_found"
	case errors.Is(err, auth.ErrLDAPUserBindFailed):
		return "wrong_password"
	default:
		return "other"
	}
}

// provisionLDAPUser turns a directory user who has just authenticated into the
// account the sign-in is for: the account ldapAccountForEntry names (the one bound to
// the entry's identifier, else the one the entry's address names, the typed name when
// it reports none), created on first sight and bound to the entry. An account found by
// address is bound to the entry now when the directory exposes an identifier, unless a
// check after the directory can still refuse it (a second factor, or a deactivated
// account): those are bound by the sync, or by a later sign-in. An address that names
// an account bound to another entry is refused (out.mismatch), with nothing created or
// bound. A bound account takes its entry's new address when it has changed
// (followEntryAddress, audited). Then it keeps the display name in step with the
// directory, refuses a deactivated account, and syncs its RBAC roles from the
// directory's groups. It returns the row and true, or false when no session may be
// issued. out may be nil.
//
// The row it returns carries the AuthEpoch the session will be conditional on, and
// that is the epoch of the LAST read of the account after the bind: the lookup's, or,
// when the directory's display name differed, the one UpdateLDAPUserProfile …
// RETURNING * wrote back, or the one CreateLDAPUser (or the lookup after a creation
// race) produced. That is the right place for a directory login: the credential is
// the directory's, which no revoke-all of Nexara's replaces, so what a revoke-all
// must refuse is a sign-in that had already read the account when it landed, and
// every statement from that read to the session insert — the role sync included —
// is on the wrong side of one. A revoke-all that lands before that read is not
// refused: as far as the epoch can tell, that sign-in began after it. A deactivation
// is caught either way, by the is_active check below on the same row and, after it,
// by the insert's own condition.
func (h *AuthHandler) provisionLDAPUser(c fiber.Ctx, ldapCfg db.LdapConfig, ldapUser *auth.LDAPUser, email string, out *directorySignIn) (db.User, bool) {
	if out == nil {
		out = &directorySignIn{}
	}
	refuseMismatch := func(account db.User) (db.User, bool) {
		out.mismatch, out.account = true, &account
		return db.User{}, false
	}

	acct, err := ldapAccountForEntry(c.Context(), h.queries, ldapCfg.ID, ldapUser, email)
	if errors.Is(err, errLDAPEntryMismatch) {
		return refuseMismatch(acct.User)
	}
	if err != nil {
		slog.Warn("ldap login: failed to look up user", "error", err)
		return db.User{}, false
	}
	user := acct.User
	if !acct.Found {
		user, acct, err = h.createLDAPUser(c, ldapCfg.ID, ldapUser, email)
		if errors.Is(err, errLDAPEntryMismatch) {
			return refuseMismatch(acct.User)
		}
		if err != nil {
			return db.User{}, false
		}
	}

	// What the sign-in learned about the account's directory identity is written only
	// once nothing can refuse the sign-in: now for an active account with no second
	// factor, after its code for one with (out.pending, carried server-side in the
	// pending token), and never for a deactivated one.
	learned := pendingDirectoryEntry{ConfigID: ldapCfg.ID.String(), EntryID: ldapUser.EntryID, Email: ldapUser.Email, LoginName: email,
		DisplayName: ldapUser.DisplayName, Groups: ldapUser.Groups, GroupLookupFailed: ldapUser.GroupLookupFailed}
	switch {
	case !user.IsActive:
	case user.TotpSecret.Valid:
		// The name and the roles too wait for the code: the entry that bound may not be
		// the owner's (FinishDirectorySignInAfterSecondFactor applies them).
		out.pending = &learned
		return user, true
	default:
		written, other, err := h.writeDirectoryIdentity(c, ldapCfg.ID, user, acct.Bound, learned)
		if errors.Is(err, errLDAPEntryMismatch) {
			return refuseMismatch(*other)
		}
		if err != nil {
			slog.Warn("ldap login: could not bind the account to its directory entry", "user_id", user.ID, "reason", ldapLinkFailureClass(err))
			return db.User{}, false
		}
		user = written
	}
	if ldapUser.DisplayName != "" && ldapUser.DisplayName != user.DisplayName {
		// Update display name if changed
		if updated, err := h.queries.UpdateLDAPUserProfile(c.Context(), db.UpdateLDAPUserProfileParams{
			ID:          user.ID,
			DisplayName: ldapUser.DisplayName,
		}); err == nil {
			user = updated
		}
	}

	if !user.IsActive {
		slog.Warn("ldap login: account disabled", "email", user.Email, "user_id", user.ID)
		return db.User{}, false
	}

	// Sync RBAC roles from LDAP group mapping, unless the group search failed: then the
	// person signs in with the roles they have.
	if ldapUser.GroupLookupFailed {
		slog.Warn("ldap login: the group search failed; the account's roles are left as they are", "user_id", user.ID)
		return user, true
	}
	mapping := make(map[string]string)
	if len(ldapCfg.GroupRoleMapping) > 0 {
		_ = json.Unmarshal(ldapCfg.GroupRoleMapping, &mapping)
	}
	h.ldapHandler.SyncUserRoles(c, user.ID, ldapUser.Groups, mapping, ldapCfg.DefaultRoleID)

	return user, true
}

// createLDAPUser creates the account of an entry no account answers to, bound to the
// entry when the directory exposes an identifier, unless another account already has
// the address in some case: a new account must not differ from an existing one only by
// case. That is refused like the duplicate key, by the same second lookup, which finds
// the account a concurrent sign-in of this user created (and refuses one bound to
// another entry, errLDAPEntryMismatch) and nothing else, unless the address is an
// invite's pending account, which the entry takes over (adoptPendingAccount). acct
// says how the account answers to the entry.
func (h *AuthHandler) createLDAPUser(c fiber.Ctx, cfgID uuid.UUID, ldapUser *auth.LDAPUser, email string) (db.User, ldapAccount, error) {
	userEmail := ldapUser.Email
	if userEmail == "" {
		userEmail = email
	}
	taken, err := h.queries.EmailTakenIgnoringCase(c.Context(), userEmail)
	if err != nil {
		slog.Warn("ldap login: failed to check the address", "error", err)
		return db.User{}, ldapAccount{}, err
	}
	if taken {
		// An invite's account nobody has taken up yet becomes this entry's.
		adopted, ok, adoptErr := adoptPendingAccount(c, h.queries, h.eventPub, userEmail, "ldap", "", "")
		if adoptErr != nil {
			slog.Warn("ldap login: failed to adopt the pending account", "error", adoptErr)
			return db.User{}, ldapAccount{}, adoptErr
		}
		if ok {
			return adopted, ldapAccount{User: adopted, Found: true}, nil
		}
		err = errEmailTakenInAnotherCase
	} else {
		displayName := ldapUser.DisplayName
		if displayName == "" {
			displayName = userEmail
		}
		params := db.CreateLDAPUserParams{Email: userEmail, DisplayName: displayName, EntryID: ldapUser.EntryID}
		if ldapUser.EntryID != "" {
			params.ConfigID = pgtype.UUID{Bytes: cfgID, Valid: true}
		}
		var user db.User
		user, err = h.queries.CreateLDAPUser(c.Context(), params)
		if err == nil {
			return user, ldapAccount{User: user, Found: true, Bound: ldapUser.EntryID != ""}, nil
		}
	}
	if !isDuplicateKeyError(err) && !errors.Is(err, errEmailTakenInAnotherCase) {
		slog.Warn("ldap login: JIT provisioning failed", "email", userEmail, "error", err)
		return db.User{}, ldapAccount{}, err
	}
	// Handle race condition: another concurrent request may have created this user
	acct, err := ldapAccountForEntry(c.Context(), h.queries, cfgID, ldapUser, email)
	if err != nil || !acct.Found {
		if err == nil {
			err = errors.New("no account after a creation race")
		}
		if !errors.Is(err, errLDAPEntryMismatch) {
			slog.Warn("ldap login: post-race lookup failed", "email", userEmail, "error", err)
		}
		return db.User{}, acct, err
	}
	return acct.User, acct, nil
}

// pendingDirectoryEntry is what a directory sign-in writes about the account once it is
// complete (writeDirectoryIdentity): the entry the bind proved, under which config, its
// address, and the name typed to find it. Server-side only: it travels in the TOTP
// pending token in Redis, and nothing of it comes from or goes to the client.
type pendingDirectoryEntry struct {
	ConfigID  string `json:"config_id"`
	EntryID   string `json:"entry_id"`
	Email     string `json:"email"`
	LoginName string `json:"login_name"`
	// The entry's display name and groups, applied after the code (roles not at all
	// when the group search failed).
	DisplayName       string   `json:"display_name"`
	Groups            []string `json:"groups"`
	GroupLookupFailed bool     `json:"group_lookup_failed"`
}

// writeDirectoryIdentity writes what a completed directory sign-in learned: an account
// bound under no config is bound to the entry (LinkLDAPEntry; audited
// ldap_entry_linked), a bound one takes the entry's address (followEntryAddress), and
// the name that found the entry is kept for the sync (SetLDAPLoginName, best effort).
// A binding another sign-in or the sync wrote first decides: an entry that is not the
// account's is errLDAPEntryMismatch, with the account to audit it under.
func (h *AuthHandler) writeDirectoryIdentity(c fiber.Ctx, cfgID uuid.UUID, user db.User, bound bool, e pendingDirectoryEntry) (written db.User, mismatched *db.User, err error) {
	if !bound && e.EntryID != "" && !user.LdapConfigID.Valid {
		linked, err := h.queries.LinkLDAPEntry(c.Context(), db.LinkLDAPEntryParams{ConfigID: cfgID, EntryID: e.EntryID, ID: user.ID})
		if err != nil {
			again, aerr := ldapAccountForEntry(c.Context(), h.queries, cfgID, &auth.LDAPUser{Email: e.Email, EntryID: e.EntryID}, e.LoginName)
			switch {
			case errors.Is(aerr, errLDAPEntryMismatch):
				return db.User{}, &again.User, aerr
			case aerr != nil || !again.Bound:
				return db.User{}, nil, err
			case again.User.ID != user.ID:
				return db.User{}, &user, errLDAPEntryMismatch
			}
			linked = again.User
		} else {
			details, _ := json.Marshal(map[string]string{"ip": c.IP(), "method": "ldap"})
			AuditLogAs(c, h.queries, h.eventPub, linked.ID, pgtype.UUID{}, "auth", linked.ID.String(), "ldap_entry_linked", details)
		}
		user, bound = linked, true
	}
	if bound {
		if f, ok := h.ldapHandler.followEntryAddress(c.Context(), cfgID, user.ID, user.Email, e.Email); ok {
			if claimAddressKeptAudit(c.Context(), h.rdb, f) {
				AuditLogAs(c, h.queries, h.eventPub, user.ID, pgtype.UUID{}, "user", user.ID.String(), ldapAddressFollowedAction, f.details())
			}
			if f.keptOwnBecause == "" {
				user.Email = f.to
			}
		}
	}
	if err := h.queries.SetLDAPLoginName(c.Context(), db.SetLDAPLoginNameParams{ID: user.ID, LoginName: e.LoginName}); err != nil {
		slog.Warn("ldap login: could not keep the sign-in name for the sync", "user_id", user.ID, "error", err)
	}
	return user, nil, nil
}

// FinishDirectorySignInAfterSecondFactor writes, once its second factor has passed
// (TOTPHandler.VerifyLogin), what the directory sign-in of userID learned (e): the
// binding, the address and the sign-in name, as a sign-in with no second factor writes
// them at once. The account is read again. A config changed since the password step
// writes nothing, roles and name included (the next sign-in will). An account bound
// meanwhile to another entry, or whose entry another account took, is refused 403,
// audited as identity_mismatch, with nothing issued. Then the entry's display name and
// group roles are applied. It returns the account as last written.
func (h *AuthHandler) FinishDirectorySignInAfterSecondFactor(c fiber.Ctx, userID uuid.UUID, e *pendingDirectoryEntry) (db.User, error) {
	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return db.User{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to complete the sign-in")
	}
	cfg, err := h.queries.GetEnabledLDAPConfig(c.Context())
	if err != nil || cfg.ID.String() != e.ConfigID {
		slog.Warn("ldap sign-in after the second factor: the configuration changed since the password step; nothing about the directory entry was written", "user_id", userID)
		return user, nil
	}
	bound := boundUnder(user.LdapConfigID, cfg.ID)
	if bound && (e.EntryID == "" || user.LdapEntryID != e.EntryID) {
		err = errLDAPEntryMismatch
	} else {
		user, _, err = h.writeDirectoryIdentity(c, cfg.ID, user, bound, *e)
	}
	if errors.Is(err, errLDAPEntryMismatch) {
		slog.Warn("ldap sign-in after the second factor: refused, the account is bound to another directory entry", "user_id", userID)
		h.recordFailedSignIn(c, loginAttempt{}, &user, "identity_mismatch")
		return db.User{}, fiber.NewError(fiber.StatusForbidden, ldapEntryMismatchMessage)
	}
	if err != nil {
		slog.Error("ldap sign-in after the second factor: could not bind the account", "user_id", userID, "reason", ldapLinkFailureClass(err))
		return db.User{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to complete the sign-in")
	}
	// The name and the roles the password step held back, as a sign-in without a second
	// factor applies them (provisionLDAPUser).
	if e.DisplayName != "" && e.DisplayName != user.DisplayName {
		if updated, err := h.queries.UpdateLDAPUserProfile(c.Context(), db.UpdateLDAPUserProfileParams{ID: user.ID, DisplayName: e.DisplayName}); err == nil {
			user = updated
		}
	}
	if !e.GroupLookupFailed {
		mapping := make(map[string]string)
		if len(cfg.GroupRoleMapping) > 0 {
			_ = json.Unmarshal(cfg.GroupRoleMapping, &mapping)
		}
		h.ldapHandler.SyncUserRoles(c, user.ID, e.Groups, mapping, cfg.DefaultRoleID)
	}
	return user, nil
}

// errEmailTakenInAnotherCase is a directory account not provisioned because another
// account has its address, spelled differently only in case.
var errEmailTakenInAnotherCase = errors.New("an account has this address in another case")

// signInSupersededMessage is what a sign-in says when its session was refused: the
// user's sessions were ended — by a password change, a sign-out of all devices or
// an administrator's change to the account — after the credential check it ran, so
// the credential it accepted is no longer one to sign in on. The remedy is the one
// the message gives, which is also why the answer is a 401 and not a 409: the
// client's next step is the sign-in form.
const signInSupersededMessage = "Your sign-in could not be completed because your account's sessions were ended while it was in progress " +
	"(a password change, a sign-out of all devices or a change to the account). Please sign in again."

// signInUnavailableMessage is what a sign-in says when the session could not be
// created because the database (or its connection) did not answer. It says only what
// is true in every such case: that nothing was issued — no token, no cookie — so the
// user is not signed in. A failed statement does not prove the insert did not run
// (its reply can be lost after the server committed), so it must not say that no
// session exists; the row, if there is one, belongs to a token nobody holds.
const signInUnavailableMessage = "The sign-in could not be completed right now because the service was too busy or unavailable. " +
	"Nothing was issued, so you are not signed in; please sign in again shortly."

// signInFailedMessage is the same for a failure that is not the database being away
// (a defect): nothing was issued and the user is not signed in.
const signInFailedMessage = "The sign-in could not be completed. Nothing was issued, so you are not signed in; please sign in again."

// signInRefusedAuditAction is the audit action of a sign-in that was refused after
// its credential had been ACCEPTED: the password compared right (or the directory,
// the identity provider or the second factor said yes) and the account's sessions
// were ended before the session could be created. Someone presented a credential
// that a password change, a sign-out of all devices or a deactivation had just
// replaced — usually the owner racing themselves, and sometimes not, which is why it
// is a row of its own and never a "login" row: no session was created. Its details
// are the email and the IP, like the login rows.
const signInRefusedAuditAction = "login_refused_superseded"

// sessionNotCreated answers a sign-in whose session was not created, and tells the
// three things apart that a bare error cannot:
//
//   - ErrSessionRefused is the insert's own answer — the credential check no longer
//     holds — and is a 401 saying so, with no token, no cookie and no `login` audit
//     row: the callers return straight away, so nothing of the sign-in has been
//     issued, and a session that was not created must not be recorded as a login.
//     They do record the refusal itself, as signInRefusedAuditAction, before they get
//     here. It is logged at Info with the user id, which is what lets an operator see
//     that a sign-in lost to a password change, and never anything replayable.
//   - A database failure that is transient (isTransientDBError: unreachable, too
//     busy, out of its bound) is a 503, "nothing was decided, try again".
//   - Anything else is a defect and a 500.
//
// The second and third are NOT a refusal. Reading "could not look" as "refused"
// would blame the credential for the database; reading it as success would issue a
// token for a session that does not exist.
func sessionNotCreated(userID uuid.UUID, err error) error {
	switch {
	case errors.Is(err, auth.ErrSessionRefused):
		slog.Info("sign-in refused: the user's sessions were ended, or the account changed, after its credential check; "+
			"answering 401 and issuing nothing", "user_id", userID)
		return fiber.NewError(fiber.StatusUnauthorized, signInSupersededMessage)
	case isTransientDBError(err):
		slog.Warn("sign-in: the session could not be created; answering 503, nothing was issued",
			"user_id", userID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, signInUnavailableMessage)
	default:
		slog.Error("sign-in: creating the session failed; answering 500, nothing was issued",
			"user_id", userID, "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, signInFailedMessage)
	}
}

// issueTokens creates JWT + session for the given user and returns the auth response.
//
// epoch is the user's auth_epoch AS THE CREDENTIAL CHECK READ IT (see
// SessionManager.CreateSession), and it is a parameter of its own, not read off
// user, because user is not always the row the check read. The second step of a TOTP
// login (VerifyLogin) and the SSO exchange (OIDCTokenExchange) both hand over a user
// they RE-READ after the check — for the active flag and the second factor — and
// that row carries whatever epoch is current now. Creating the session against it
// would hand the insert the generation that a password change or a sign-out of all
// devices has just produced, and the condition would hold for exactly the sign-ins
// it exists to refuse. Every caller has to say where its epoch came from: the row
// read beside the password or the directory bind, the TOTP pending token, or the SSO
// exchange code.
//
// A session that is refused (auth.ErrSessionRefused) issues nothing — no token, no
// cookie, no `login` audit row; the refusal is audited as signInRefusedAuditAction —
// and is answered by sessionNotCreated. The insert is bounded by authDBTimeout, like
// the rest of the auth handlers' deciding database work; a pool with no free
// connection is a 503 and not a request that waits for ever.
func (h *AuthHandler) issueTokens(c fiber.Ctx, user db.User, epoch int64, auditAction string) error {
	refreshToken, err := h.jwtService.GenerateRefreshToken()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to generate refresh token")
	}

	ctx, cancel := h.dbContext(c)
	session, err := h.sessionManager.CreateSession(
		ctx, user.ID, epoch, refreshToken, user.Role,
		c.Get("User-Agent"), c.IP(),
		h.jwtService.RefreshTokenTTL(),
		deviceInfoFromRequest(c),
	)
	// Back to the request's own context before anything else reads it: the audit row
	// and the permissions below do not run on the session insert's bound.
	cancel()
	if err != nil {
		if errors.Is(err, auth.ErrSessionRefused) {
			// A correct credential whose sessions were ended while the sign-in ran is a
			// compromise signal, so it gets a row of its own — not a login row: nothing
			// was created — on a follow-up deadline, so that a slow audit insert cannot
			// hold the refusal.
			refusedDetails, _ := json.Marshal(map[string]string{"email": user.Email, "ip": c.IP()})
			h.withFollowUp(c, func() {
				AuditLogAs(c, h.queries, h.eventPub, user.ID, pgtype.UUID{}, "auth", user.ID.String(), signInRefusedAuditAction, refusedDetails)
			})
		}
		return sessionNotCreated(user.ID, err)
	}

	// Minted once the session exists, because it names it: the console tokens it
	// mints are held to that session while their consoles are open (ConsoleToken).
	// Signing cannot fail for an HMAC key, so no session is left without a token.
	accessToken, expiresAt, err := h.jwtService.GenerateAccessToken(user.ID, user.Email, user.Role, session.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to generate access token")
	}

	details, _ := json.Marshal(map[string]string{"email": user.Email, "ip": c.IP()})
	AuditLogAs(c, h.queries, h.eventPub, user.ID, pgtype.UUID{}, "auth", user.ID.String(), auditAction, details)

	perms, globalPerms := h.loadPerms(c, user.ID)

	setRefreshCookie(c, refreshToken, h.jwtService.RefreshTokenTTL())
	// That cookie takes the place of whatever refresh cookie the browser held, so the
	// session the old one named is ended now rather than left live until it expires.
	// Last, so that nothing after it can fail the sign-in it is a follow-up of.
	h.endReplacedSession(c, user.ID, session.ID)

	return c.JSON(authResponse{
		User: authUserResponse{
			ID:          user.ID,
			Email:       user.Email,
			DisplayName: user.DisplayName,
			Role:        user.Role,
		},
		AccessToken:       accessToken,
		RefreshToken:      "",
		ExpiresAt:         expiresAt.Unix(),
		Permissions:       perms,
		GlobalPermissions: globalPerms,
	})
}

// endReplacedSession ends the session the request's refresh cookie names, when it is
// not kept — the one this sign-in has just created: the sign-in's Set-Cookie takes that
// cookie's place in the browser, so the session can no longer be refreshed from there,
// and whoever holds it — another account signed in from another tab of the same
// browser, or this account's own earlier sign-in — would otherwise keep it, its access
// tokens and the consoles held to it (internal/ws/console_credential.go) live until it
// expires, up to the refresh token's lifetime. The SPA's reset closes what it can see;
// this is the server's half.
//
// It is a follow-up of a sign-in that has already been decided, so it is best effort,
// under a deadline of its own: a session it cannot look up or revoke is logged and left
// as it was, and the sign-in goes on. Only the cookie's CURRENT token is looked at
// (ValidateRefreshToken), never one a refresh rotated away: when a refresh in another
// tab has just rotated it, the browser may yet keep that refresh's cookie rather than
// this one, and ending its session then would sign the browser out of both — so that
// session is left as it was too. A jar with more than one refresh cookie is left
// alone: which of them the new cookie replaces is the browser's to decide, and ending
// the wrong session would strand a cookie that stays.
//
// The session row is revoked in PostgreSQL, which is what ends it, and audited as
// session_replaced under the session's owner, like a sign-out; its details say from
// where, and whether it was the same account. Its Redis row, a cache nothing reads, is
// deleted off the answer's path: the client's read timeout is not the request's
// (SessionManager.mirrorSession), and a Redis that does not answer must not delay the
// sign-in.
func (h *AuthHandler) endReplacedSession(c fiber.Ctx, signedIn, keep uuid.UUID) {
	token := readRefreshTokenFromCookie(c)
	if token == "" || refreshTokenTooLong(token) || refreshCookieCount(c) != 1 {
		return
	}
	ctx, cancel := h.followUp(c.Context())
	defer cancel()
	replaced, err := h.sessionManager.ValidateRefreshToken(ctx, token)
	switch {
	case errors.Is(err, auth.ErrInvalidToken):
		return // no live session holds it: nothing to end
	case err != nil:
		slog.Warn("sign-in: could not look up the session of the refresh cookie it replaced; that session stays live until it ends",
			"user_id", signedIn, "new_session_id", keep, "error", err)
		return
	case replaced.ID == keep:
		return
	}
	if err := h.queries.RevokeSession(ctx, replaced.ID); err != nil {
		slog.Warn("sign-in: could not end the session of the refresh cookie it replaced; that session stays live until it ends",
			"user_id", signedIn, "new_session_id", keep, "replaced_session_id", replaced.ID, "replaced_user_id", replaced.UserID, "error", err)
		return
	}
	slog.Info("sign-in: ended the session of the refresh cookie it replaced",
		"user_id", signedIn, "new_session_id", keep, "replaced_session_id", replaced.ID, "replaced_user_id", replaced.UserID)
	details, _ := json.Marshal(map[string]any{"ip": c.IP(), "same_account": replaced.UserID == signedIn})
	h.withFollowUp(c, func() {
		AuditLogAs(c, h.queries, h.eventPub, replaced.UserID, pgtype.UUID{}, "auth", replaced.UserID.String(), "session_replaced", details)
	})
	go func() { //nolint:gosec // G118: intentionally detached — a cache row's delete must not hold the sign-in
		defer func() {
			if r := recover(); r != nil {
				slog.Error("sign-in: deleting the Redis row of the session it replaced panicked", "replaced_session_id", replaced.ID, "panic", r)
			}
		}()
		fctx, fcancel := h.followUp(context.Background())
		defer fcancel()
		h.sessionManager.ForgetSessions(fctx, []uuid.UUID{replaced.ID})
	}()
}

// IssueTokens is the exported version of issueTokens for cross-handler use.
func (h *AuthHandler) IssueTokens(c fiber.Ctx, user db.User, epoch int64, auditAction string) error {
	return h.issueTokens(c, user, epoch, auditAction)
}

type consoleTokenResponse struct {
	Token     string `json:"token"`
	ExpiresIn int    `json:"expires_in"`
}

// ConsoleToken mints a short-lived (60 second), scope-locked JWT that can ONLY
// be used to open a single console WebSocket matching cluster_id/node/vmid/type.
// Browsers cannot attach Authorization headers to a WebSocket upgrade, so the
// token is passed via query string instead.
//
// The underlying access token + RBAC check happens first — minting requires
// the dedicated console:<resource> permission on the target cluster (view:*
// is deliberately not enough; see migration 000078).
func (h *AuthHandler) ConsoleToken(c fiber.Ctx, p *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}

	clusterID := p.String("console_cluster_id")
	clusterUUID, err := parseParamUUID(clusterID)
	if err != nil {
		return err
	}
	node := p.String("node")
	consoleType := p.String("type")
	vmid := int(p.Int("vmid"))

	// The type's VOCABULARY is the declaration's enum; what stays here is the
	// mapping from type to RBAC resource, and the two cross-field rules about
	// vmid that no per-parameter schema can express.
	var resource string
	switch consoleType {
	case "node_shell":
		resource = "node"
		if vmid != 0 {
			return fiber.NewError(fiber.StatusBadRequest, "vmid must be omitted for node_shell")
		}
	case "vm_serial", "vm_vnc":
		resource = "vm"
		if vmid <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "vmid is required for vm console")
		}
	case "ct_attach", "ct_vnc":
		resource = "container"
		if vmid <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "vmid is required for container console")
		}
	default:
		return fiber.NewError(fiber.StatusBadRequest, "invalid console type")
	}

	// Console tokens scope to a specific cluster — gate on per-cluster perm so
	// a user with console:vm only on cluster X cannot mint a console token
	// for cluster Y.
	//
	// The action is the dedicated "console" family (migration 000078), NOT
	// "view": the built-in Viewer role holds every view:* permission, and
	// gating on view:* handed read-only accounts the hypervisor's shell (at
	// its login prompt: Proxmox skips the login only for root@pam, never for
	// an API token) and every guest console, which for a container with
	// cmode=shell is a root shell inside it, with no login.
	// console_token_authz_test.go pins this invariant.
	if err := requireClusterPerm(c, "console", resource, clusterUUID); err != nil {
		// A refusal for the permission is audited, in the row shape the WebSocket
		// gate writes for a token used on another console (audit.ConsoleOpenRefused).
		if fe := (*fiber.Error)(nil); errors.As(err, &fe) && fe.Code == fiber.StatusForbidden {
			c.Locals(audit.LocalRefusalAudited, true)
			if cluster, details, write := audit.ConsoleOpenRefusal(c.Context(), h.queries, h.rdb, userID, clusterID,
				audit.ConsoleRefusedPermission, consoleType); write {
				AuditLogAs(c, h.queries, h.eventPub, userID, cluster, audit.ConsoleRefusalResource, userID.String(),
					audit.ConsoleOpenRefused, details)
			}
		}
		return err
	}

	// Fetch user details so we can embed them in the scoped JWT.
	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "User not found")
	}
	if !user.IsActive {
		return fiber.NewError(fiber.StatusUnauthorized, "Account is disabled")
	}
	// The token carries the node to /ws/console and /ws/vnc, which open a
	// termproxy or vncproxy at /nodes/{node}/… and dial its vncwebsocket, so
	// it must be one of the cluster's before it is signed. Checked here — after
	// the permission check, and after the account checks, so a disabled
	// account holding a token that has not expired yet gets its 401 whatever
	// node it names — rather than by the registry
	// (Endpoint.NodesCheckedByHandler), because the cluster is in the body.
	// The token lives 60 seconds, so the WS side does not check again.
	if err := requireNodeInCluster(c, lookupOf(h.queries), clusterUUID, node); err != nil {
		return err
	}
	// What the console is held to while it is open (internal/ws/console_credential.go).
	// A session that has ended mints nothing: a console the server closed for it would
	// otherwise reopen on the next reconnect.
	cred, err := LiveCredential(c, h.queries)
	if err != nil {
		return err
	}

	// Console tokens are bound to a single immediate WS upgrade — the SPA
	// mints and connects within ~50ms. 60 seconds is
	// generous but tight enough that a leaked URL or proxy access log
	// entry is unusable by the time it surfaces. Reduced from 5 minutes
	// per remediation 2.7 (≤60s scope for all WS-bound JWTs).
	const consoleTokenTTL = 60 * time.Second
	token, _, err := h.jwtService.GenerateConsoleToken(
		user.ID, user.Email, user.Role,
		cred,
		auth.ConsoleScope{
			ClusterID: clusterID,
			Node:      node,
			VMID:      vmid,
			Type:      consoleType,
		},
		consoleTokenTTL,
	)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to mint console token")
	}

	// Honour silent only for VNC types — the "preview thumbnail" use case.
	// Terminal/serial mints are always user-initiated and always audit. A silent
	// mint is audited too, but at most once per user and guest in
	// silentMintAuditedEvery: any console holder can send silent, so skipping its row
	// altogether would be console access nobody could see, and the preview mints one
	// every few seconds.
	silent := p.Bool("silent") && (consoleType == "vm_vnc" || consoleType == "ct_vnc")
	if silent {
		slog.Info("console_token_mint (silent)",
			"user_id", userID,
			"cluster_id", clusterID,
			"node", node,
			"vmid", vmid,
			"type", consoleType,
		)
	}
	if !silent || h.firstSilentMintInWindow(c, userID, clusterID, vmid) {
		// Field by field rather than p.Raw(): view:audit is a default Viewer
		// grant, and Raw() would publish whatever the caller sent — including
		// any parameter this route later gains.
		fields := map[string]any{
			"cluster_id": clusterID,
			"node":       node,
			"vmid":       vmid,
			"type":       consoleType,
		}
		if silent {
			fields["silent"] = true
		}
		details, _ := json.Marshal(fields)
		// The mint is scoped to one cluster — the same clusterUUID the
		// permission check above gates on — so the audit row carries it.
		// Auditing NULL here marked the mint a global entry, which the scoped
		// audit reads show only to holders of global view:audit: the operator
		// who holds console:vm on this cluster, and who just opened the
		// console, could not see their own mint.
		AuditLogAs(c, h.queries, h.eventPub, userID, ClusterUUID(clusterUUID), "auth", userID.String(), "console_token_mint", details)
	}

	return c.JSON(consoleTokenResponse{
		Token:     token,
		ExpiresIn: int(consoleTokenTTL.Seconds()),
	})
}

// silentMintAuditedEvery is how often a silent console mint is audited for one user
// and guest.
const silentMintAuditedEvery = 10 * time.Minute

// firstSilentMintInWindow reports whether this silent mint is the first for the user
// and guest in silentMintAuditedEvery, and so is to be audited. Without Redis to keep
// the window, or when Redis does not answer, every one is.
func (h *AuthHandler) firstSilentMintInWindow(c fiber.Ctx, userID uuid.UUID, clusterID string, vmid int) bool {
	if h.rdb == nil {
		return true
	}
	key := "console:silent-audit:" + userID.String() + ":" + clusterID + ":" + strconv.Itoa(vmid)
	ctx, cancel := context.WithTimeout(c.Context(), loginLockoutWait)
	defer cancel()
	first, err := boundedByContext(ctx, func(ctx context.Context) (bool, error) {
		return h.rdb.SetNX(ctx, key, "1", silentMintAuditedEvery).Result()
	})
	return err != nil || first
}

type wsTokenResponse struct {
	Token     string `json:"token"`
	ExpiresIn int    `json:"expires_in"`
}

// WSToken mints a short-lived (60s) JWT whose only valid use is upgrading the
// generic /ws hub. It carries the same UserID/Role as the access token but
// is restricted by Claims.WSScope == "hub" — the WS auth middleware refuses
// it on console paths, and refuses regular access tokens on the hub.
//
// The point is to keep the long-lived access token out of the WebSocket
// upgrade entirely. The hub token is carried in the `Sec-WebSocket-Protocol:
// nexara.token, nexara.token.<jwt>` subprotocol header, never in the URL, which
// keeps the JWT out of proxy access logs and Referer.
//
// The route is InteractiveOnly (registry_auth.go): the gate in front refuses an API
// key with 403 and a session that has ended with 401, before this runs. The checks
// here are for the instant since the gate: an account deactivated, or a session
// ended, meanwhile is answered as the gate answers it. A session must stay live
// (LiveCredential) because its access token outlives a sign-out or a revoke, and a
// hub token minted then would open a socket that streams the account's events after
// the account was cut off. The token names the session, and the hub closes a socket
// that is open when it ends (internal/ws/console_credential.go). An account holding no
// permission at all is refused 403.
func (h *AuthHandler) WSToken(c fiber.Ctx, _ *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}

	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "User not found")
	}
	if !user.IsActive {
		// Audit the deny — a disabled user trying to open a WS is a
		// signal worth surfacing in the log. (Successful mints aren't
		// audited; every reconnect mints, so it'd be log noise.)
		AuditLogAs(c, h.queries, h.eventPub, userID, pgtype.UUID{}, "auth", userID.String(), "ws_token_denied_inactive", nil)
		return fiber.NewError(fiber.StatusUnauthorized, "Account is disabled")
	}
	cred, err := LiveCredential(c, h.queries)
	if err != nil {
		return err
	}
	// The hub streams the estate's events and the portal does not use it: an account
	// holding no permission at all (a portal customer) gets no socket, which also
	// keeps customers out of the hub's connection cap. An engine error is not "none".
	staff, err := callerHoldsAnyPermission(c)
	if err != nil {
		return err
	}
	if !staff {
		return fiber.NewError(fiber.StatusForbidden, "The live event stream is for staff accounts")
	}

	const wsHubTokenTTL = 60 * time.Second
	token, _, err := h.jwtService.GenerateWSHubToken(user.ID, user.Email, user.Role, cred, wsHubTokenTTL)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to mint ws token")
	}

	return c.JSON(wsTokenResponse{
		Token:     token,
		ExpiresIn: int(wsHubTokenTTL.Seconds()),
	})
}

// Refresh exchanges a valid refresh token for a new token pair. The refresh
// token is read from the JSON body when present (mobile path) and otherwise
// from the HttpOnly cookie set on prior auth responses (web path).
//
// A refresh token is single-use: the rotation below only succeeds against the
// session's current token, and only while the session is live, so of two
// refreshes presenting the same token one wins, and a refresh that validated just
// before its session was revoked issues nothing. A refusal is one of:
//
//   - 401, cookie cleared: the token is not the live session's — unknown, rotated
//     away, revoked, expired, longer than any refresh token can be (which is
//     refused before it is looked up) — or the session was revoked under the
//     refresh;
//   - 409 refresh_superseded, cookie left alone: the token is the one another
//     refresh of the same live session replaced seconds ago, so this is the loser
//     of a race, and the cookie jar may already hold the winner's newer cookie;
//   - 503, cookie and session left alone: a database call could not be completed
//     — a lookup, the transaction, the rotation, the commit — because the database
//     was unreachable, too busy or out of the bound (isTransientDBError), which
//     says nothing about the token and must not be answered as if it did; a
//     database failure of any other kind is a defect and a 500, with the cookie
//     and the session left alone in the same way.
//
// Its database work is bounded by authDBTimeout, so that a pool with no free
// connection is a 503 and not a request that waits for ever.
func (h *AuthHandler) Refresh(c fiber.Ctx, p *apischema.Params) error {
	// Body is optional — web clients post `{}` and rely on the cookie.
	refreshToken := p.String("refresh_token")

	if refreshToken == "" {
		refreshToken = readRefreshTokenFromCookie(c)
	}

	if refreshToken == "" {
		// Auth state, not a malformed request — return 401 so the SPA's
		// refresh-failure path treats it consistently with stale-cookie
		// rejections, and so an attacker scanning for /auth/refresh cannot
		// distinguish "no cookie" from "stale cookie" via the status code.
		clearRefreshCookie(c)
		return fiber.NewError(fiber.StatusUnauthorized, "Refresh token is required")
	}

	// A token longer than any refresh token can be is not one of ours, however it
	// arrived: answered as the invalid token it is — the same 401 and the same
	// cleared cookie as any other — before it is hashed, looked up or logged. The
	// body parameter is already bounded by the route's schema; the cookie is not.
	if refreshTokenTooLong(refreshToken) {
		clearRefreshCookie(c)
		return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired refresh token")
	}

	// The work below that decides the answer shares one bound, and that includes
	// anything that reads c.Context() (see dbContext). The steps that enforce or
	// record a decision — the revoke of a refused account's session, the race check
	// behind a refusal, the audit row and its event — each get a deadline of their
	// own, so that a request which spent its budget deciding can still do them; see
	// authDBTimeout and followUp.
	ctx, cancel := h.dbContext(c)
	defer cancel()

	session, err := h.sessionManager.ValidateRefreshToken(ctx, refreshToken)
	if err != nil {
		if !errors.Is(err, auth.ErrInvalidToken) {
			// The lookup failed; nothing is known about the token — or its session,
			// which is why this one line carries no session id. See
			// refreshLookupFailed for why that is not the stale-cookie answer.
			return refreshDBFailed("session lookup", "Failed to look up the session", uuid.Nil, err)
		}
		return h.refuseStaleRefresh(ctx, c, refreshToken)
	}

	// The permissions go out in the response, and they are read HERE, before the
	// transaction, for two reasons.
	//
	// They come from the pool, and a request that holds a transaction must not ask
	// the pool for a second connection (see release below). And once the rotation
	// has committed, what is left must be work that cannot stall: a refresh that
	// cannot answer after it committed has rotated the cookie and told nobody, and
	// the old one is then only the previous token (a 409 for a few seconds, a 401
	// after). So the last database read happens while nothing has been changed yet.
	//
	// A read that fails is a refresh that could not be completed: nothing rotated,
	// nothing issued. It used to be answered with an empty list and a success,
	// which signs the user in to a page that shows them nothing.
	perms, globalPerms, err := h.loadPermsStrict(ctx, session.UserID)
	if err != nil {
		return refreshDBFailed("permission lookup", "Failed to load permissions", session.ID, err)
	}

	// The user load, the role-rotation guard and the refresh-token rotation run
	// in one transaction (Finding A11), so they commit or roll back together: a
	// refresh that is refused at the rotation leaves nothing behind.
	//
	// What that does NOT give is a frozen view. At READ COMMITTED each statement
	// reads the latest committed state, so the role guard is check-then-act, and
	// an admin demotion that commits between the user read and this transaction's
	// commit is not excluded. Such a refresh behaves like one that ran an instant
	// before the demotion: its access token carries the old role until it
	// expires, and the NEXT refresh sees the changed role and forces a re-login.
	// The same instant-before reading applies to the permissions above.
	//
	// After the commit nothing here touches the database: the Redis row, which
	// nothing reads (see WriteSessionRedis), is written from its own goroutine.
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		// Could not even get a connection to begin on — the pool was exhausted for
		// the whole bound, or the database is down. Nothing was decided.
		return refreshDBFailed("transaction start", "Failed to start transaction", session.ID, err)
	}
	// release gives the transaction's connection back to the pool. It is idempotent
	// — a rollback on a transaction that is already closed answers pgx.ErrTxClosed,
	// which is not a failure here — so the deferred call is only the backstop, and an
	// explicit call before a pool query costs nothing.
	//
	// It has to be called BEFORE every query that goes to the pool rather than to
	// the transaction: that query needs a connection of its own, and this request
	// is still holding one. With enough such requests at once (one more than the
	// pool has connections, all presenting one cookie) every connection is held by
	// a request waiting for another, and nothing in the process can query the
	// database again. Each branch below that talks to the pool releases first.
	release := releaseTx(tx, "refresh")
	defer release()
	qx := h.queries.WithTx(tx)

	user, err := qx.GetUserByID(ctx, session.UserID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			// Not "the user is gone": the read failed. Revoking the session and
			// clearing the cookie over that would sign out a user whose account is
			// fine, for good, because a database hiccup coincided with a refresh.
			return refreshDBFailed("user lookup", "Failed to load the user", session.ID, err)
		}
		release()
		h.revokeRefusedSession(ctx, session.ID, "user not found")
		clearRefreshCookie(c)
		return fiber.NewError(fiber.StatusUnauthorized, "User not found")
	}

	if !user.IsActive {
		release()
		h.revokeRefusedSession(ctx, session.ID, "account disabled")
		clearRefreshCookie(c)
		return fiber.NewError(fiber.StatusUnauthorized, "Account is disabled")
	}

	// Role rotation guard: if the legacy users.role at session creation is
	// non-empty and has since changed, force re-login. Empty user_role
	// means a pre-migration session — accept it once so the upgrade path
	// does not log out every existing user; it gets populated below.
	if session.UserRole != "" && session.UserRole != user.Role {
		release()
		h.revokeRefusedSession(ctx, session.ID, "role changed")
		clearRefreshCookie(c)
		details, _ := json.Marshal(map[string]string{
			"session_role": session.UserRole,
			"current_role": user.Role,
		})
		h.withFollowUp(c, func() {
			AuditLogAs(c, h.queries, h.eventPub, user.ID, pgtype.UUID{}, "auth", user.ID.String(), "refresh_denied_role_changed", details)
		})
		return fiber.NewError(fiber.StatusUnauthorized, "Role changed; please log in again")
	}

	accessToken, expiresAt, err := h.jwtService.GenerateAccessToken(user.ID, user.Email, user.Role, session.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to generate access token")
	}

	newRefreshToken, err := h.jwtService.GenerateRefreshToken()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to generate refresh token")
	}

	// The rotation is the one step that has to be atomic with the question "is
	// this still the session's live token?", because ValidateRefreshToken asked
	// it in a separate statement some milliseconds ago. When the answer has since
	// become no — a sign-out or a revoke from the session list landed, sign-out
	// everywhere, a password change, an admin, or the session expired, or another
	// refresh presenting this same cookie rotated it first — nothing changes and
	// this refresh LOST. It issues nothing: the access token generated above is
	// dropped unsent, no new cookie is set, no Redis row is written, and the
	// transaction rolls back with nothing in it. How it is refused is
	// refuseStaleRefresh's decision: a loser to a concurrent refresh of the same
	// session answers 409 and leaves the cookie alone, everything else answers as
	// a stale cookie always has — 401, cookie cleared.
	//
	// Before this check the loser of a race with a sign-out rotated the revoked
	// session anyway and went on to mint a 15-minute access token the sign-out
	// had been meant to deny (authRequired trusts the JWT alone), and the loser of
	// two refreshes on one cookie still succeeded with a second, different cookie.
	//
	// An error that is not "lost the race" is a failure, not a refusal: it leaves
	// the cookie alone and stays a 500 — or a 503 when the bound ran out.
	newHash := auth.HashToken(newRefreshToken)
	if err := auth.RotateRefreshToken(ctx, qx, session, newHash, user.Role); err != nil {
		if errors.Is(err, auth.ErrInvalidToken) {
			// Info, with the session id and nothing replayable: a lost rotation is
			// rare, and this line is what tells an operator one from a revoke — the
			// refresh was refused either way, but only here did it get as far as
			// the rotation. If it lost to a concurrent refresh, the 409 is logged
			// as such by RefusalSparesCookie.
			slog.Info("refresh: lost the rotation; the session changed after the refresh validated it",
				"session_id", session.ID)
			// The refusal asks the pool whether this was a race; the transaction's
			// connection has to be back in it first (see release).
			release()
			return h.refuseStaleRefresh(ctx, c, refreshToken)
		}
		return refreshDBFailed("rotate refresh token", "Failed to rotate refresh token", session.ID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		// A COMMIT that returns an error may still have landed, and then the session
		// has been rotated and this client holds the old cookie. The answer is the
		// same as for any other failed step — nothing more can be done from here —
		// but it is logged, and documented, as unconfirmed rather than as "changes
		// nothing": see refreshCommitFailed.
		return refreshCommitFailed(session.ID, err)
	}

	// The Redis row is written from a goroutine of its own, not here: nothing reads
	// it, and the new cookie must not wait on it. With Redis slow or unreachable
	// this used to hold the winner's response for the write's whole timeout, and a
	// loser whose short retry then went out before that cookie arrived carried the
	// OLD one into a second 409.
	go h.mirrorSessionToRedis(session.ID, user.ID, newHash, user.Role) //nolint:gosec // G118: intentionally detached — the cache write must outlive the request (Fiber recycles the request context)

	setRefreshCookie(c, newRefreshToken, h.jwtService.RefreshTokenTTL())

	return c.JSON(authResponse{
		User: authUserResponse{
			ID:          user.ID,
			Email:       user.Email,
			DisplayName: user.DisplayName,
			Role:        user.Role,
		},
		AccessToken:       accessToken,
		RefreshToken:      "",
		ExpiresAt:         expiresAt.Unix(),
		Permissions:       perms,
		GlobalPermissions: globalPerms,
	})
}

// refuseStaleRefresh answers a refresh whose token turned out not to be the
// session's live one, either at validation or when the rotation changed no row.
//
// A token that another refresh of the same live session replaced within
// auth.ConcurrentRefreshTolerance is the loser of a race, and the answer is 409
// refresh_superseded with the cookie LEFT ALONE: the loser's own Set-Cookie
// deletion would race the winner's new cookie in the browser's shared jar and
// could erase it, and a deletion cannot be made conditional on what the jar
// holds. The caller retries once with the newest cookie. Anything else — an
// unknown token, one older than a rotation, a revoked or expired session — is
// 401 with the cookie cleared, as a stale cookie always has been.
//
// Whether to spare the cookie is the only thing RefusalSparesCookie decides, and
// nothing here issues anything either way.
//
// It asks the POOL, so a caller that holds a transaction must have released it
// first (see Refresh's release): this needs a connection of its own.
func (h *AuthHandler) refuseStaleRefresh(ctx context.Context, c fiber.Ctx, refreshToken string) error {
	// The question is a follow-up of the decision that the token is stale, and its
	// answer shapes the refusal: a loser to a concurrent refresh is owed the 409
	// that leaves its cookie alone, and a question asked of an exhausted budget
	// fails and reads as "not a race", which answers 401 and clears the cookie the
	// winner may already have replaced. So it gets a deadline of its own.
	fctx, fcancel := h.followUp(ctx)
	defer fcancel()
	if h.sessionManager.RefusalSparesCookie(fctx, refreshToken) {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			// The code is the contract: the SPA retries on exactly this status and
			// this code. It is written here, not derived from the status by
			// errorHandler (which would say "conflict"); see RefreshSupersededCode.
			"error":   RefreshSupersededCode,
			"message": "This session was refreshed by another request a moment ago; retry the refresh once with the newest refresh cookie.",
		})
	}
	clearRefreshCookie(c)
	return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired refresh token")
}

// dbContext is the bounded context a handler runs its database work in.
//
// It is also installed as the request's own context (c.SetContext), and that is
// not decoration: the helpers every handler shares — AuditLogAs with the event it
// publishes — read c.Context() themselves, and in Fiber that is
// context.Background() unless a handler has set one. A stall in either would
// otherwise be unbounded: a sign-out that was confirmed would wait on its audit
// row for as long as the database took, and the response of a refresh that had
// already rotated its session would wait with it, the new cookie with the
// response. So everything the handler does after this call is bounded, whether it
// takes ctx explicitly or reads c.Context().
//
// This is the bound of the work that DECIDES. What enforces or records a decision
// already made — the audit row, the revoke of a refused account's session, the
// race check behind a refusal, the Redis cleanup — runs under a deadline of its
// own instead (followUp, withFollowUp), because on this one it would get whatever
// the deciding work left, which after a slow decision may be nothing.
//
// The returned cancel puts back the context that was there before, so that
// nothing running after the handler returns sees a cancelled one.
func (h *AuthHandler) dbContext(c fiber.Ctx) (context.Context, context.CancelFunc) {
	d := h.dbTimeout
	if d <= 0 {
		d = authDBTimeout
	}
	parent := c.Context()
	ctx, cancel := context.WithTimeout(parent, d)
	c.SetContext(ctx)
	return ctx, func() {
		cancel()
		c.SetContext(parent)
	}
}

// followUp returns the context for one follow-up of a decision already made: a
// deadline of its own, from a fresh start, on a context detached from the deciding
// work's — which may have spent every second of its budget, and must not take the
// enforcement or the record down with it. The returned cancel must be called.
func (h *AuthHandler) followUp(parent context.Context) (context.Context, context.CancelFunc) {
	d := h.followUpTimeout
	if d <= 0 {
		d = authFollowUpTimeout
	}
	return context.WithTimeout(context.WithoutCancel(parent), d)
}

// withFollowUp runs fn — a call that reads c.Context(), such as AuditLogAs with
// the event it publishes — under a follow-up deadline, and puts the request's
// context back afterwards.
func (h *AuthHandler) withFollowUp(c fiber.Ctx, fn func()) {
	prev := c.Context()
	ctx, cancel := h.followUp(prev)
	c.SetContext(ctx)
	defer func() {
		cancel()
		c.SetContext(prev)
	}()
	fn()
}

// forgetSessions deletes the Redis rows of sessions a handler has just ended, as a
// follow-up of the revoke that ended them. The revoke is in PostgreSQL and is what
// decides; the rows are a cache nothing reads (see SessionManager.WriteSessionRedis),
// and deleting them runs under a deadline of its own so that a Redis that does not
// answer cannot hold the response of a sign-out the database has already confirmed,
// and a request that spent its budget on the revoke still cleans up after it. It is
// best effort and says nothing, and it is the LAST thing a handler does: the audit
// row is what must not be lost, and this is what may take its whole deadline.
func (h *AuthHandler) forgetSessions(ctx context.Context, ids ...uuid.UUID) {
	fctx, cancel := h.followUp(ctx)
	defer cancel()
	h.sessionManager.ForgetSessions(fctx, ids)
}

// releaseTx returns a function that gives a transaction's connection back to the
// pool: it rolls the transaction back on a context of its own — fresh,
// releaseTxTimeout, and not the request's, which has usually just run out — and treats two
// outcomes as the successes they are. A transaction that is already closed
// (committed, or released by an earlier call) has nothing to roll back; and a
// connection pgx has already closed has none either: when a statement's context
// ends mid-flight pgx closes the connection itself, so the rollback that follows
// every bounded stall finds it closed (pgconn.ErrConnClosed), the pool discards
// it, and nothing is left to do — a warning for it on each stall would bury the
// rollbacks that really fail.
//
// It is idempotent, so a handler calls it explicitly before any query that needs a
// connection of its own and defers it as the backstop. A rollback that really
// fails is logged under who's name.
func releaseTx(tx pgx.Tx, who string) func() {
	return func() {
		rbCtx, rbCancel := context.WithTimeout(context.Background(), releaseTxTimeout)
		defer rbCancel()
		rbErr := tx.Rollback(rbCtx)
		if rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) && !errors.Is(rbErr, pgconn.ErrConnClosed) {
			slog.Warn(who+": transaction rollback failed", "error", rbErr)
		}
	}
}

// refreshDBFailed answers a database call of a refresh that did not complete —
// a lookup, the start of the transaction, or the rotation (the commit has
// refreshCommitFailed, which differs in what it says it knows). The same
// rule decides all of them (see isTransientDBError): the database being
// unreachable, too busy or out of its bound is a 503, "nothing was decided,
// retry"; anything else is a defect and a 500, which says so and is not worth
// retrying. Neither touches the cookie or the session, and neither reports
// success; both log, with the session id where it is known — it is what lets an
// operator find the session that was being refreshed — and never a token or a
// hash.
//
// what names the step in the log, message is the 500's text.
func refreshDBFailed(what, message string, sessionID uuid.UUID, err error) error {
	if isTransientDBError(err) {
		return refreshLookupFailed(what, sessionID, err)
	}
	if sessionID == uuid.Nil {
		slog.Error("refresh: "+what+" failed; answering 500 and leaving the cookie alone", "error", err)
	} else {
		slog.Error("refresh: "+what+" failed; answering 500 and leaving the cookie alone", "session_id", sessionID, "error", err)
	}
	return fiber.NewError(fiber.StatusInternalServerError, message)
}

// refreshCommitFailed answers a COMMIT of the refresh that returned an error. The
// status follows the same rule as every other step (see refreshDBFailed), and the
// cookie is left alone, but the log does NOT say that nothing changed, because a
// commit can land and still return a transient error — a reset after the server
// committed, a deadline that ran out while its reply was awaited. Then the session
// has been rotated and the client keeps the old cookie: a 409 for a few seconds
// (the refresh's own race window), a 401 after, and a sign-in.
//
// No behaviour differs from refreshDBFailed; what is pinned is that the line an
// operator reads — and the API reference — call the outcome unconfirmed. Finding
// out would take a second read of the session after the failure, which is not done.
func refreshCommitFailed(sessionID uuid.UUID, err error) error {
	if isTransientDBError(err) {
		slog.Warn("refresh: commit did not complete; its outcome is UNCONFIRMED — the session may have been rotated although this client will not receive the new cookie; answering 503 and leaving the cookie alone",
			"session_id", sessionID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Could not verify the refresh token right now; please retry shortly")
	}
	slog.Error("refresh: commit failed; its outcome is UNCONFIRMED — the session may have been rotated although this client will not receive the new cookie; answering 500 and leaving the cookie alone",
		"session_id", sessionID, "error", err)
	return fiber.NewError(fiber.StatusInternalServerError, "Failed to commit refresh")
}

// revokeRefusedSession ends the session of a refresh that was refused because of
// its account — the user is gone, disabled, or has a different role than the
// session was issued under. The refresh is answered 401 whatever happens here;
// what this decides is whether the session also stops being live.
//
// A revoke that fails leaves it live — and the bound makes failure possible, a
// stalled database now being a timeout rather than a wait. The next refresh on
// that session meets the same refusal and tries again, which is the only thing
// that ends such a session before it expires, so the failure is logged: with the
// session id and why it was being revoked, never a token or a hash.
func (h *AuthHandler) revokeRefusedSession(ctx context.Context, sessionID uuid.UUID, reason string) {
	// The revoke enforces a refusal already decided, so it runs under a deadline of
	// its own and not on whatever the deciding work left of the request's budget.
	fctx, fcancel := h.followUp(ctx)
	defer fcancel()
	if err := h.sessionManager.RevokeSession(fctx, sessionID); err != nil {
		slog.Warn("refresh: could not revoke the session of a refused refresh; it stays live until a later refresh is refused again or it expires",
			"session_id", sessionID, "reason", reason, "error", err)
	}
}

// mirrorSessionToRedis writes the session's Redis row. It runs in its own
// goroutine with its own deadline and no part of the request: the client
// disconnecting must not stop it, nothing waits on it, and a failure is a
// warning and nothing else (see WriteSessionRedis). It recovers, because a panic
// in a goroutine nothing is waiting on would take the whole process down for the
// sake of a cache row.
func (h *AuthHandler) mirrorSessionToRedis(sessionID, userID uuid.UUID, tokenHash, role string) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("refresh: redis cache update panicked", "session_id", sessionID, "panic", r)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.sessionManager.WriteSessionRedis(ctx, sessionID, userID, tokenHash, role, h.jwtService.RefreshTokenTTL()); err != nil {
		slog.Warn("refresh: redis cache update failed", "session_id", sessionID, "error", err)
	}
}

// refreshLookupFailed answers a refresh whose session or user lookup could not be
// made: 503, with the cookie left alone and nothing revoked.
//
// That is a different thing from "no such session", and answering it as one is
// how a database blip signs a user out for good — the 401 clears the cookie, and
// the SPA ends the session on a 401. A 503 is the one answer that says "nothing
// was decided, try again", and the failure is logged because it is otherwise
// invisible.
//
// sessionID is the session being refreshed, when it is known — it is what an
// operator needs to find the session — and uuid.Nil when the failure is the very
// lookup that would have found it. It is never a token or a hash.
func refreshLookupFailed(what string, sessionID uuid.UUID, err error) error {
	if sessionID == uuid.Nil {
		slog.Warn("refresh: "+what+" failed; answering 503 and leaving the cookie and the session alone", "error", err)
	} else {
		slog.Warn("refresh: "+what+" failed; answering 503 and leaving the cookie and the session alone",
			"session_id", sessionID, "error", err)
	}
	return fiber.NewError(fiber.StatusServiceUnavailable, "Could not verify the refresh token right now; please retry shortly")
}

// APIKeyTokenPrefix starts every API key (the generator is in api_keys.go, and
// authRequired and authOptional branch on it in internal/api/middleware.go). A
// bearer that starts with it is a key and never a JWT: a key is one base64url
// word, a JWT three words joined by dots, so no string is both.
const APIKeyTokenPrefix = "nxra_"

// logoutNotYoursMessage is what Logout's 403 says. "Nothing was revoked" is true of
// every refusal: no session was ended. The cookie is left alone as well, except in a
// jar with more than one refresh cookie, which Logout clears whatever it answers
// (see refreshCookieCount) — the message does not claim more than the revoke.
const logoutNotYoursMessage = "This refresh token belongs to another user's session, not to the user of the " +
	"access token or API key sent with it; nothing was revoked."

// refreshCookieCount is how many refresh cookies the request carries. A browser
// sends one. More than one means the jar is ambiguous: the cookie is host-only and
// path-scoped, but a page on a sibling subdomain can plant one of the same name for
// the parent domain, which the browser then sends alongside the real one — in an
// order the server does not control, and of which it reads the first. A deletion
// removes the host-only cookie, so what the server read and what it would delete or
// spare may be two different cookies. Logout and LogoutAll therefore treat such a
// request as they did before they learned to spare a cookie, and clear it: the 403
// would otherwise let a planted cookie that names another user's session leave the
// real one in the browser through the very sign-out meant to remove it.
//
// The cookies are counted as the server parses them (fasthttp drops a pair whose
// value it cannot parse, and that pair cannot displace the real cookie in what the
// handlers read either), across every Cookie header line the request has.
func refreshCookieCount(c fiber.Ctx) int {
	n := 0
	for name := range c.Request().Header.Cookies() {
		if string(name) == RefreshCookieName {
			n++
		}
	}
	return n
}

// signOutIsSomeoneElses reports whether the request names a caller who is not
// owner, the user of the session Logout is about to end.
//
// It is a refusal and not an identity: it returns a bool and never the user, so that
// nothing can be built on it that treats an access token the server has stopped
// vouching for as a signed-in user. A true answer can only turn a sign-out away; a
// false one grants nothing, because false is also what a request that names no one
// gets, and the refresh cookie is the credential Logout acts on. Only Logout may
// call it (TestGuard_SignOutIsSomeoneElsesIsOnlyReachedFromLogout), and
// TestGuard_SignOutIsSomeoneElsesReturnsOnlyABool keeps the answer a bool.
//
// The caller authOptional named — a valid access token or a valid API key — is
// compared first. Where it named no one the bearer token may still say: authOptional
// names a caller only for a token that validates, and a browser's access token is
// exactly what lapses while its refresh cookie lives on. A token this server signed
// still says whom it was issued to whether it has expired, is not valid yet, sits
// after a second space in its header or was turned away for any other reason
// (auth.AccessTokenIsSomeoneElses), which is all a refusal needs. A forged,
// garbled, unsigned or scoped (console, WebSocket) token names no one, and the
// sign-out is held to the cookie, as it always was.
//
// An API key never reaches the JWT parser, however its header is spelled — the
// prefix is looked for past the stray space a second space leaves in front of it,
// as the parser itself reads past it: a key that did not authenticate is not an
// expired credential of anyone's, only a bad one, and there is nothing to read from
// it. (No key could be parsed as a JWT in any case, which is why this is a belt for
// braces rather than a behaviour — see APIKeyTokenPrefix.)
func (h *AuthHandler) signOutIsSomeoneElses(c fiber.Ctx, owner uuid.UUID) bool {
	if named, ok := c.Locals("user_id").(uuid.UUID); ok {
		return named != owner
	}
	token := auth.BearerToken(c.Get("Authorization"))
	if token == "" || strings.HasPrefix(strings.TrimSpace(token), APIKeyTokenPrefix) || h.jwtService == nil {
		return false
	}
	return h.jwtService.AccessTokenIsSomeoneElses(token, owner)
}

// Logout revokes the session identified by the refresh token (cookie for
// browser clients, body for mobile clients) and clears the browser cookie.
//
// The refresh token is the credential, and the route is authOptional so that a
// browser whose access token has expired can still sign out. But a browser's
// cookie jar is shared by all of its tabs, and another tab may have signed
// someone else in since this tab's access token was issued: the cookie in the
// request can belong to another user, and a sign-out from one user's tab must
// neither end the other user's session nor delete their cookie. So when the
// request also says who is signing out, the session must be that user's. It says
// so with a valid access token or API key (authOptional's user_id) or with an
// access token this server signed that authOptional named no one from — expired,
// not yet valid, anything — which signOutIsSomeoneElses reads. A session that is
// not the caller's is a 403, nothing revoked and the cookie left alone. A request
// that names no one — no access token, a forged or garbled one, an API key that
// does not authenticate, a console or WebSocket token — is held to the cookie
// alone, as it always was.
//
// The token may also be the one the session had before its last rotation, for
// auth.PreviousTokenRevocationWindow after that rotation: a sign-out sent while a
// refresh was in flight carries the cookie the refresh was about to replace, and
// without this it would find no session, revoke nothing and still answer
// success, leaving the refresh's new cookie live. The ownership check below
// applies to that match exactly as to a current-token match, and the audit row
// and the log say when it was the previous token that matched.
//
// Three answers, and the third is not the first: 200 when the session was ended,
// or when there was nothing to end (no token, an absurdly long one, one no live
// session holds); 403 for a session that is not the caller's; 503 when a lookup
// could not be made, in which case nothing was revoked and the caller is told so
// rather than shown a success that never happened. The cookie is cleared in every
// case but two — which is why the 503 does not say "try again": a browser's
// second attempt would carry no token. The two are the 403, and a request whose
// body token is not its cookie's (the cookie is then not what the request acted
// on, and nothing has looked at it). Neither applies to a request with more than
// one refresh cookie, whose jar is ambiguous (refreshCookieCount): that one is
// cleared whatever the answer. Its database work is bounded by authDBTimeout; the
// audit row and the Redis cleanup that follow run under deadlines of their own.
func (h *AuthHandler) Logout(c fiber.Ctx) error {
	var req logoutRequest
	// Body is optional for browser clients (cookie carries the token).
	_ = c.Bind().Body(&req)

	cookieToken := readRefreshTokenFromCookie(c)
	token := req.RefreshToken
	if token == "" {
		token = cookieToken
	}

	// The Set-Cookie that deletes the browser's cookie goes out with every answer,
	// so that a stale cookie does not linger after a sign-out even when its token
	// was already invalid. Two requests are spared it, because the cookie in the
	// jar is not theirs to delete: one that is turned away as someone else's (the
	// 403 below), and one whose body token is not its cookie's, which never looked
	// at the cookie. A deletion cannot be made conditional on the cookie's value,
	// so sparing a cookie means not sending one — and that is decided as the
	// answer is, not before the lookup that tells whose session it is. A jar with
	// more than one refresh cookie spares nothing (see refreshCookieCount).
	ambiguous := refreshCookieCount(c) > 1
	spareCookie := !ambiguous && cookieToken != "" && cookieToken != token
	defer func() {
		if !spareCookie {
			clearRefreshCookie(c)
		}
	}()

	// No token, or one longer than any refresh token can be (and than /auth/refresh
	// accepts): there is nothing of ours to revoke, so treat it as the idempotent
	// success it is — before anything is hashed, looked up or logged. The bound
	// counts characters, as the schema's does.
	if token == "" || refreshTokenTooLong(token) {
		return c.JSON(fiber.Map{"message": "Logged out successfully"})
	}

	ctx, cancel := h.dbContext(c)
	defer cancel()

	session, viaPrevious, err := h.sessionManager.FindSessionForLogout(ctx, token)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidToken) {
			// No live session holds this token — already revoked, expired or
			// never ours. Idempotent success, and the cookie that named it is
			// dead: deleting it takes nothing from anyone.
			return c.JSON(fiber.Map{"message": "Logged out successfully"})
		}
		// A lookup could not be made, so nothing is known about the session — and
		// nothing was revoked. That is not "already logged out", and answering 200
		// would tell a signed-in user otherwise. The cookie is still deleted, and
		// that is a choice: with the lookup gone nothing says whose session it
		// names, so deleting it could take another user's cookie (a user who then
		// signs in again — their session is untouched), while leaving it keeps a
		// live credential in the browser of someone who has just asked to sign
		// out, and the SPA signs its page out whatever this answer is, so nobody
		// would know. The second is the worse of the two and by far the likelier,
		// so the cookie goes, and the message must not tell a browser to simply try
		// again. The database being unavailable is a 503; a lookup that failed for
		// any other reason is a defect and a 500, with the same message, because
		// what the caller needs to know is the same: the session may still be
		// active.
		if isTransientDBError(err) {
			slog.Warn("logout: session lookup failed, nothing revoked", "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, logoutUnconfirmedMessage)
		}
		slog.Error("logout: session lookup failed, nothing revoked", "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, logoutUnconfirmedMessage)
	}

	// The session is someone else's when the request names a caller and it is not
	// the session's user. Nothing is revoked, and the cookie — theirs, not the
	// caller's — stays where it is: this is the answer that cancels the deletion
	// deferred above, unless the jar is ambiguous. It is logged, because the
	// caller is told "no" and the one who most needs to know why is whoever finds a
	// sign-out that did nothing: the session and its user, and never a token.
	if h.signOutIsSomeoneElses(c, session.UserID) {
		spareCookie = !ambiguous
		slog.Info("logout: refused, the session belongs to another user than the access token or API key names",
			"session_id", session.ID, "session_user_id", session.UserID)
		return fiber.NewError(fiber.StatusForbidden, logoutNotYoursMessage)
	}

	// The session row is what ends the session, and it is revoked here, on the
	// deciding bound. Its Redis row is deleted at the end, as a follow-up of its own
	// (SessionManager.RevokeSession would do both on this one). A revoke that fails
	// still clears the cookie: whose session it is has been settled by here — the
	// caller's, or the cookie holder's, and it was they who asked.
	if err := h.queries.RevokeSession(ctx, session.ID); err != nil {
		if isTransientDBError(err) {
			slog.Warn("logout: revoking the session did not complete", "session_id", session.ID, "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, logoutUnconfirmedMessage)
		}
		slog.Error("logout: revoking the session failed", "session_id", session.ID, "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to revoke session")
	}

	var details json.RawMessage
	if viaPrevious {
		details = json.RawMessage(logoutMatchedPreviousToken)
		slog.Info("logout: revoked a session by the token it had before its last rotation",
			"session_id", session.ID, "user_id", session.UserID)
	}
	h.withFollowUp(c, func() {
		AuditLogAs(c, h.queries, h.eventPub, session.UserID, pgtype.UUID{}, "auth", session.UserID.String(), "logout", details)
	})
	h.forgetSessions(ctx, session.ID)

	return c.JSON(fiber.Map{"message": "Logged out successfully"})
}

// LogoutAll revokes all sessions for the current user and clears the browser
// refresh cookie — when the cookie is the caller's to clear.
//
// A browser's cookie jar is shared by all of its tabs, so the cookie in the
// request may belong to another user than the one whose access token made it
// (another tab signed them in since). Ending the caller's own sessions is what was
// asked for; deleting someone else's cookie is not part of it. So the cookie is
// cleared when it names one of the caller's own sessions — its current token or
// the one before its last rotation, as Logout matches them — or no live session
// at all (no cookie, an unknown, revoked or expired token: a dead cookie takes
// nothing from anyone), and it is left in the jar when it names another user's
// live session. A request with more than one refresh cookie has an ambiguous jar
// (refreshCookieCount) and is cleared without the cookie being looked at.
//
// The cookie is looked up BEFORE the sessions are revoked, and only the order is
// observable (TestLogoutAll_LooksAtTheCookieBeforeItRevokes): the lookup finds live
// sessions only, so after the revoke the caller's own cookie would read as "no live
// session" — which also clears, so the answer would be the same, reached for a
// reason that is not the cookie's, and the owner test would never run on the
// caller's own session. Asked first, each branch is taken for its own reason.
//
// A lookup that could not be made leaves the cookie alone, and the revoke goes
// ahead all the same — the sessions are what was asked for. Once that revoke has
// succeeded the caller's own cookie is dead anyway, a stale one the next refresh
// refuses and clears, so leaving an unidentified cookie costs nothing but that,
// where deleting it could take another user's live one.
//
// The lookup has a deadline of its own, the follow-up bound from a fresh start
// (followUp), and it runs BEFORE the deciding bound begins: a statement that
// stalls costs the caller at most that and leaves the revoke its whole
// authDBTimeout, which "revoked all the same" needs when the database is slow for
// the lookup and not for the revoke. The price is the worst case, which is the
// lookup, the deciding bound and the two follow-ups: up to 30 seconds, and the API
// reference says so.
//
// Its database work is bounded by authDBTimeout, like Logout's — it is the remedy
// Logout's own 503 points a user to, so it must not be the one that hangs. A revoke
// the database could not complete (see isTransientDBError) is a 503 saying the
// sessions may still be active, with the cookie left alone (the caller is still
// signed in and can try again); any other failure is the 500 it always was. The
// audit row and the Redis cleanup that follow run under deadlines of their own.
func (h *AuthHandler) LogoutAll(c fiber.Ctx, _ *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}

	// Deleting the cookie is the default — an absent cookie, one too long to be a
	// token, one that names no live session and a jar that holds more than one are
	// all handled by deleting — and what is looked for is the one reason not to.
	// FindSessionForLogout is the lookup Logout makes, and this is the second
	// caller the guard in session_rotation_guard_test.go allows it, on purpose:
	// like Logout's, this one issues nothing and only decides what happens to a
	// cookie.
	clearCookie := true
	if token := readRefreshTokenFromCookie(c); token != "" && !refreshTokenTooLong(token) && refreshCookieCount(c) <= 1 {
		lctx, lcancel := h.followUp(c.Context())
		session, _, err := h.sessionManager.FindSessionForLogout(lctx, token)
		lcancel()
		switch {
		case err == nil:
			clearCookie = session.UserID == userID
		case errors.Is(err, auth.ErrInvalidToken):
			// No live session holds it: a dead cookie.
		default:
			clearCookie = false
			if isTransientDBError(err) {
				slog.Warn("logout-all: could not tell whose session the refresh cookie names, leaving it alone", "user_id", userID, "error", err)
			} else {
				slog.Error("logout-all: could not tell whose session the refresh cookie names, leaving it alone", "user_id", userID, "error", err)
			}
		}
	}

	ctx, cancel := h.dbContext(c)
	defer cancel()

	revoked, err := auth.RevokeAllUserSessionsIn(ctx, h.queries, userID)
	if err != nil {
		if isTransientDBError(err) {
			slog.Warn("logout-all: revoking the sessions did not complete", "user_id", userID, "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, logoutAllUnconfirmedMessage)
		}
		slog.Error("logout-all: revoking the sessions failed", "user_id", userID, "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to revoke sessions")
	}

	if clearCookie {
		clearRefreshCookie(c)
	}

	h.withFollowUp(c, func() {
		AuditLogAs(c, h.queries, h.eventPub, userID, pgtype.UUID{}, "auth", userID.String(), "logout_all", nil)
	})
	h.forgetSessions(ctx, revoked...)

	return c.JSON(fiber.Map{"message": "All sessions revoked"})
}

// SetupStatus returns whether initial admin setup has been completed.
func (h *AuthHandler) SetupStatus(c fiber.Ctx, _ *apischema.Params) error {
	count, err := h.queries.CountUsers(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to check user count")
	}
	return c.JSON(fiber.Map{
		"needs_setup": count == 0,
	})
}

// loadPermsStrict loads the flat permissions list for the given user via the RBAC
// engine, and the ones of it held on the whole install, and says so when it cannot.
// The lists are never nil on success — the response fields are always JSON arrays —
// and an engine that is not wired (the no-database unit tests) is a user with none.
func (h *AuthHandler) loadPermsStrict(ctx context.Context, userID uuid.UUID) (perms, global []string, err error) {
	if h.rbac == nil {
		return []string{}, []string{}, nil
	}
	if perms, err = h.rbac.GetFlatPermissions(ctx, userID); err != nil {
		return nil, nil, err
	}
	if global, err = h.rbac.GetGlobalPermissions(ctx, userID); err != nil {
		return nil, nil, err
	}
	if perms == nil {
		perms = []string{}
	}
	return perms, global, nil
}

// loadPerms is loadPermsStrict for a response that can do without: a failed read
// is empty lists. Login and the SSO exchange use it. Refresh does not — it
// answers 503 rather than sign a user in to a page that shows them nothing.
func (h *AuthHandler) loadPerms(c fiber.Ctx, userID uuid.UUID) (perms, global []string) {
	perms, global, err := h.loadPermsStrict(c.Context(), userID)
	if err != nil {
		return []string{}, []string{}
	}
	return perms, global
}

// SSOStatus returns whether OIDC/SSO is enabled and the provider name.
func (h *AuthHandler) SSOStatus(c fiber.Ctx, _ *apischema.Params) error {
	resp := fiber.Map{
		"oidc_enabled":       false,
		"oidc_provider_name": "",
	}

	if h.oidcHandler != nil {
		cfg, err := h.queries.GetEnabledOIDCConfig(c.Context())
		if err == nil {
			resp["oidc_enabled"] = true
			resp["oidc_provider_name"] = cfg.Name
		}
	}

	return c.JSON(resp)
}

// OIDCTokenExchange consumes the short-lived exchange code and issues standard JWT tokens.
//
// The session is created against the auth epoch the exchange code carries — the one
// OIDCHandler.Callback read together with the user, after the identity provider had
// vouched for them — and NOT against the epoch of the user row this handler re-reads
// below. That re-read is for the active flag and the second factor, and it happens
// after whatever has become of the account since the callback: a password change, a
// sign-out of all devices, a deactivation. Its row carries the epoch that produced,
// and a session created against that would be conditional on a generation that is
// already the current one — the check would hold for the very sign-in it exists to
// refuse. So the epoch is READ at the callback and CHECKED here, at the insert; the
// window it closes is the code's lifetime plus the redirect that carries it, the two
// requests being up to five seconds apart.
//
// A code that carries no epoch — written by a release that recorded none, in the
// seconds around an upgrade — cannot be tied to the callback's read, and is refused
// like an expired one; the user starts the sign-in again.
//
// The browser that trades the code must be the one the callback handed it to
// (oidcExchangeBinding): a code lifted from another browser's /oidc-callback link is
// refused, 401, before it is spent — the login CSRF browserBinding describes.
func (h *AuthHandler) OIDCTokenExchange(c fiber.Ctx, p *apischema.Params) error {
	// The route is declared on AuthHandler alone, so a Server wired with an
	// auth handler but no OIDC one reaches here rather than 404ing at the
	// router. This is the same answer either way.
	if h.oidcHandler == nil {
		return fiber.NewError(fiber.StatusNotFound, "OIDC not configured")
	}

	code := p.String("code")
	// Read, not spent, to check the binding: a code lifted from another browser must
	// not cost the browser it was given to its sign-in.
	stored, _ := h.oidcHandler.rdb.Get(c.Context(), "oidc:exchange:"+code).Result()
	if !oidcExchangeBinding.matches(c, code, exchangeBindingDigest(stored)) {
		// Info, not Warn: the route has no rate limit, and anybody can send it.
		slog.Info("oidc token exchange: refused a code that was not handed to this browser", "ip", c.IP())
		return fiber.NewError(fiber.StatusUnauthorized, oidcNotThisBrowserMessage)
	}
	oidcExchangeBinding.spend(c, code, exchangeBindingDigest(stored))

	// Atomic GetDel — single-use exchange code
	data, err := h.oidcHandler.rdb.GetDel(c.Context(), "oidc:exchange:"+code).Result()
	if err != nil {
		return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired exchange code")
	}

	var exchangeData map[string]string
	if err := json.Unmarshal([]byte(data), &exchangeData); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Invalid exchange data")
	}

	userID, err := uuid.Parse(exchangeData["user_id"])
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Invalid user in exchange data")
	}

	epoch, err := strconv.ParseInt(exchangeData[oidcExchangeEpochKey], 10, 64)
	if err != nil {
		slog.Warn("oidc token exchange: the exchange code carries no usable auth epoch; refusing it", "user_id", userID)
		return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired exchange code")
	}

	// A sign-in the callback left to finish after the second factor carries its
	// identity on into the pending token (FinishSignInAfterSecondFactor).
	var deferred *pendingSSOIdentity
	if raw, ok := exchangeData[oidcExchangeIdentityKey]; ok {
		deferred = new(pendingSSOIdentity)
		if err := json.Unmarshal([]byte(raw), deferred); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Invalid exchange data")
		}
	}

	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "User not found")
	}

	if !user.IsActive {
		return fiber.NewError(fiber.StatusForbidden, "Account is disabled")
	}

	return h.issueOrTOTP(c, user, epoch, "oidc_login", deferred, exchangeData[oidcExchangeCallbackEmailKey], nil)
}

// exchangeBindingDigest is the browser binding's digest an exchange code was stored
// with (storeExchange), "" for none.
func exchangeBindingDigest(stored string) string {
	var data map[string]string
	if json.Unmarshal([]byte(stored), &data) != nil {
		return ""
	}
	return data[oidcExchangeBindingKey]
}

// issueOrTOTP checks if the user has TOTP enabled. If so, returns a pending token
// instead of issuing JWT tokens directly. Otherwise, issues tokens normally.
//
// epoch is the auth epoch the credential check read (see issueTokens); with a
// second factor it is written into the pending token, so that the session the
// second step creates minutes later is conditional on the generation the PASSWORD
// step saw, not on whatever the user's row holds when the code is typed.
//
// sso, when not nil, is an SSO sign-in the callback left to finish after the second
// factor; it goes into the pending token. Such a sign-in is never issued tokens here:
// when the account no longer has a second factor (reset since the callback), or no
// second step is wired, it is refused and the next sign-in finishes at the callback.
// callbackEmail, when not "", is an SSO callback's oidc_callback row that waits for the
// session: it rides in the pending token, or is written here once tokens are issued.
//
// directory, when not nil, is what a directory sign-in of an account with a second
// factor writes once its code has passed (FinishDirectorySignInAfterSecondFactor): it
// rides in the pending token, or is written here when no second step is wired.
func (h *AuthHandler) issueOrTOTP(c fiber.Ctx, user db.User, epoch int64, auditAction string, sso *pendingSSOIdentity, callbackEmail string,
	directory *pendingDirectoryEntry) error {
	if sso != nil && (!user.TotpSecret.Valid || h.totpHandler == nil) {
		slog.Warn("oidc token exchange: a sign-in left for its second factor has none to pass; refusing it", "user_id", user.ID)
		return fiber.NewError(fiber.StatusUnauthorized, oidcCouldNotCompleteMessage)
	}
	if user.TotpSecret.Valid && h.totpHandler != nil {
		token, err := h.totpHandler.CreateTOTPPendingToken(c.Context(), user.ID, epoch, auditAction, sso, callbackEmail, directory)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to create TOTP challenge")
		}
		return c.JSON(totpRequiredResponse{
			TOTPRequired:     true,
			TOTPPendingToken: token,
		})
	}
	if directory != nil {
		finished, err := h.FinishDirectorySignInAfterSecondFactor(c, user.ID, directory)
		if err != nil {
			return err
		}
		user = finished
	}
	if err := h.issueTokens(c, user, epoch, auditAction); err != nil {
		return err
	}
	if callbackEmail != "" {
		auditOIDCCallback(c, h.queries, h.eventPub, user.ID, callbackEmail)
	}
	return nil
}

// profileResponse is the response for GET /api/v1/auth/me.
type profileResponse struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	AuthSource  string    `json:"auth_source"`
	TOTPEnabled bool      `json:"totp_enabled"`
	CreatedAt   string    `json:"created_at"`
}

// GetMe returns the current user's profile.
func (h *AuthHandler) GetMe(c fiber.Ctx, _ *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}

	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to fetch user")
	}

	return c.JSON(profileResponse{
		ID:          user.ID,
		Email:       user.Email,
		DisplayName: user.DisplayName,
		Role:        user.Role,
		AuthSource:  user.AuthSource,
		TOTPEnabled: user.TotpSecret.Valid,
		CreatedAt:   user.CreatedAt.Format(time.RFC3339Nano),
	})
}

// UpdateProfile allows the current user to update their own display name.
// Only local users can edit their profile — LDAP/OIDC profiles are managed externally.
func (h *AuthHandler) UpdateProfile(c fiber.Ctx, p *apischema.Params) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}

	user, err := h.queries.GetUserByID(c.Context(), userID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to fetch user")
	}

	if user.AuthSource != "local" {
		return fiber.NewError(fiber.StatusForbidden, "Profile is managed by your identity provider")
	}

	// The declaration bounds the length; the TRIM and the "only whitespace"
	// refusal stay here, because the schema's MinLength counts characters and
	// cannot see that all of them are spaces.
	displayName := strings.TrimSpace(p.String("display_name"))
	if displayName == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Display name is required")
	}

	updated, err := h.queries.UpdateUserDisplayName(c.Context(), db.UpdateUserDisplayNameParams{
		ID:          userID,
		DisplayName: displayName,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to update profile")
	}

	details, _ := json.Marshal(map[string]string{"display_name": displayName})
	AuditLogAs(c, h.queries, h.eventPub, userID, pgtype.UUID{}, "auth", userID.String(), "profile_updated", details)

	return c.JSON(profileResponse{
		ID:          updated.ID,
		Email:       updated.Email,
		DisplayName: updated.DisplayName,
		Role:        updated.Role,
		AuthSource:  updated.AuthSource,
		TOTPEnabled: updated.TotpSecret.Valid,
		CreatedAt:   updated.CreatedAt.Format(time.RFC3339Nano),
	})
}

// ChangePassword allows the current user to change their own password.
// Only available for local auth users, and only from an interactive session: the
// route is declared InteractiveOnly (registry_auth.go), so a request authenticated
// with an API key is refused, 403, by the registry before this handler runs — the
// route proves a password and ends every session of the owner, and a key that has
// leaked must be able to do neither. The handler does not ask how the caller
// authenticated; one owner for that rule is the point.
//
// How often the current password can be guessed is bounded. Each attempt is
// counted BEFORE its password is checked, and passwordLockoutThreshold wrong ones
// within passwordLockoutWindow — here or at the two-factor setup, which counts in
// the same budget (ProveCurrentPassword) — lock the session out of both routes for
// passwordLockoutDuration — 429 with a Retry-After, and the right password is
// refused like any other until the lock ends (password_lockout.go has the rule and
// the reasons). The order of the request is: the read of the account, the count
// (which is also the read of the lock), the check of the password, the hash of the
// new password, and the transaction below. An attempt that cannot be counted is a
// 503 and its password is not checked. Every wrong password is logged, at Warn.
//
// What becomes of the count once the password VERIFIED depends on whether the
// change commits. One that commits makes the secret new, so every attempt counted
// against the old one is cleared, in the follow-up that records the change. A
// request that verified the password and committed nothing — the new password was
// too weak, the database failed, another change got there first — hands back only
// the attempt it took (handBackAttempt, deferred): the attempts already counted
// are guesses at a secret that has not changed, and clearing them would give
// whoever made them a fresh budget each time the owner mistypes a new password.
//
// A wrong current password is answered 403, not 401, and the choice is not
// cosmetic: the SPA's client (api-client.ts, request() in its "refresh" mode)
// takes every 401 for an expired access token, refreshes the session and sends the
// request again once, so each wrong submit used to reach this handler twice, count
// as two attempts, and rotate the session for nothing. The 403 says what is true —
// the caller is who they say they are, and is refused this — and a client replays
// nothing.
//
// The new password and the end of every session of the user are ONE transaction,
// run through the transaction's own queries and nothing else — a request that
// holds a connection must not ask the pool for a second one. So either both
// happen or neither does. They used to be two statements on the pool: a change
// that landed while its revoke failed answered 200 "Password changed
// successfully" with every other session — possibly an attacker's, the reason the
// password was being changed — still live on the old credentials, and a change
// whose answer was lost skipped the revoke altogether and left the user's retry
// refused for using the old password.
//
// Any failure before the COMMIT, any the server itself answered, and a COMMIT that
// never went out because its context had already ended rolled the transaction back,
// and the answer says the password was NOT changed: retrying is safe. The update is conditional on the password that
// was verified (UpdatePassword is a compare-and-swap), so a request that raced
// another change of the same account, or whose account was removed meanwhile,
// changes nothing and is answered 409.
//
// A COMMIT that went out and returns without the server's answer — a reset, an
// EOF, the bound running out — may have landed, and the handler settles it rather
// than guess: it reads the stored hash back once — a locking read, which waits for
// a transaction the server is still finishing — on a follow-up deadline, and
// compares it with the one this request generated. bcrypt salts every hash, so
// equal can only mean that this very transaction committed — the password and the
// end of every session together — and the request goes on as a success: the
// record, the cleanup, the 200. Different means it did not, and the answer says
// NOT changed. An account that is gone is answered 409 and says so. Only when the
// read fails too is the outcome left unconfirmed, and the answer says exactly that
// and how to find out. The Redis rows of the revoked sessions are deleted after
// the commit and never decide anything.
//
// Its database work is bounded by authDBTimeout in two phases, the read of the
// user and then the transaction, because the bcrypt work between them is CPU time,
// not database time: a slow hash must not be charged to the database's bound and
// turn into a deadline on a write that the database would have answered. The
// lockout's Redis steps stay inside the worst case: the count is part of the read
// of the account, under its bound; the hand-back of a request that committed
// nothing is the last thing the handler does, under a follow-up deadline of its
// own, and a request that commits makes no hand-back; the clear after a change
// that did commit runs inside the follow-up of the audit row and shares its
// seconds. Each of them stops waiting when its own context ends, whatever the
// Redis client would have waited (boundedByContext). The Redis cleanup and the
// audit row run under follow-up deadlines of their own.
func (h *AuthHandler) ChangePassword(c fiber.Ctx, p *apischema.Params) error {
	// An API key never gets here: the route is InteractiveOnly (registry_auth.go),
	// which the registry enforces right after authentication.
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}

	user, attempt, err := h.admitPasswordAttempt(c, userID, changePasswordProof)
	if err != nil {
		return err
	}

	if err := h.checkCurrentPassword(user.PasswordHash, p.String("old_password")); err != nil {
		// 403, or the 429 of the last one of the budget: see the note on ChangePassword.
		return h.refuseWrongPassword(c, userID, attempt, changePasswordProof)
	}

	// The password is right, so this attempt was not a guess, and what becomes of
	// the count depends on whether the change commits. If it does, the secret is
	// new and the whole count is cleared with the record of the change, below. If it
	// does not — the new password is refused, the database fails, another change got
	// there first — the request hands back the one attempt it took and nothing more:
	// the guesses already counted are aimed at a secret that has not changed.
	//
	// The hand-back is a defer registered ahead of everything that follows, so that
	// it runs last: after the transaction's connection is back in the pool and the
	// second phase's bound is lifted, under a follow-up deadline of its own.
	committed := false
	defer func() {
		if !committed {
			h.handBackAttempt(c, userID, attempt, changePasswordProof)
		}
	}()

	hashedPassword, hashErr := auth.HashPassword(p.String("new_password"))

	// The second phase's bound starts here, after the hash.
	ctx, cancel := h.dbContext(c)
	defer cancel()

	if hashErr != nil {
		if errors.Is(hashErr, auth.ErrPasswordTooShort) || errors.Is(hashErr, auth.ErrPasswordTooLong) || errors.Is(hashErr, auth.ErrPasswordWeak) {
			return fiber.NewError(fiber.StatusBadRequest, hashErr.Error())
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to process password")
	}

	tx, err := h.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}) // named, not defaulted: see auth.RevokeAllUserSessionsIn
	if err != nil {
		return passwordNotChanged("start the transaction", userID, err)
	}
	release := releaseTx(tx, "change password")
	defer release()
	qx := h.queries.WithTx(tx)

	rows, err := qx.UpdatePassword(ctx, db.UpdatePasswordParams{
		ID:           userID,
		PasswordHash: hashedPassword,
		// The hash the old password was just checked against. The change is made to
		// that password only: without the condition a request that verified the same
		// old password as another would overwrite that request's change — and revoke
		// the sessions it had just created — and an account deleted since the check
		// would be answered "changed" for a change that went nowhere.
		ExpectedHash: user.PasswordHash,
	})
	if err != nil {
		return passwordNotChanged("update the password", userID, err)
	}
	if rows == 0 {
		return passwordNotUpdated(ctx, qx, userID)
	}

	// Revoke all sessions to force re-authentication on all devices, in the same
	// transaction: the change is not made unless this is.
	revoked, err := auth.RevokeAllUserSessionsIn(ctx, qx, userID)
	if err != nil {
		return passwordNotChanged("revoke the user's sessions", userID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		if !commitOutcomeUnknown(err) {
			// The server answered the COMMIT, or it never went out: the transaction
			// rolled back (see commitOutcomeUnknown).
			return passwordNotChanged("commit the transaction", userID, err)
		}
		switch h.settleCommit(ctx, userID, hashedPassword) {
		case changeLanded:
			slog.Warn("change password: the commit did not complete, but reading the user back shows the new password in place: the change was made",
				"user_id", userID, "error", err)
		case changeNotLanded:
			return passwordNotChanged("commit the transaction (reading the user back found the old password in place)", userID, err)
		case changeAccountGone:
			return fiber.NewError(fiber.StatusConflict, passwordAccountRemovedMessage)
		default:
			return passwordCommitUnconfirmed(userID, err)
		}
	}

	// Every other branch above returned: the change is made, whether the COMMIT said
	// so or reading the account back did. The unconfirmed one is not here — it
	// returns, and hands back only its own attempt, the safe thing to do whether or
	// not the change landed.
	committed = true

	// What is left runs under deadlines of its own, so that a request which spent
	// its budget getting here still records the change and cleans up. The record
	// comes first: it is what must not be lost, and the cleanup is a cache that
	// nothing reads and may take its whole deadline. A failure of either is not the
	// user's to hear about.
	h.withFollowUp(c, func() {
		AuditLogAs(c, h.queries, h.eventPub, userID, pgtype.UUID{}, "auth", userID.String(), "password_changed", nil)
		// The secret the counted guesses were aimed at is gone, so forget them. It
		// follows the record and shares its deadline, so that clearing the count adds
		// nothing to the worst case the API reference states.
		h.forgetPasswordFailures(c.Context(), passwordLockoutSubject(c, userID), userID)
	})
	h.forgetSessions(ctx, revoked...)

	return c.JSON(fiber.Map{"message": "Password changed successfully"})
}

// passwordNotChanged answers a failure of ChangePassword before anything was
// committed — the read of the user, or a step of the transaction up to and
// including a COMMIT the server refused: whatever was begun rolls back, nothing
// changed, and the answer says so. The database being away is a 503 and anything
// else a 500 (see isTransientDBError); both are logged, with the step and the user
// id and never a password or a hash.
func passwordNotChanged(step string, userID uuid.UUID, err error) error {
	if isTransientDBError(err) {
		slog.Warn("change password: could not "+step+"; the password was not changed",
			"user_id", userID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, passwordNotChangedUnavailableMessage)
	}
	slog.Error("change password: failed to "+step+"; the password was not changed",
		"user_id", userID, "error", err)
	return fiber.NewError(fiber.StatusInternalServerError, passwordNotChangedMessage)
}

// passwordChangedMeanwhile answers an update that matched no row: the password the
// request had verified is no longer the one in effect, or the account is gone. The
// transaction rolls back, nothing was changed — and no session was revoked — so
// the answer is a 409 that says so, and is not a 200 for a change that went
// nowhere or an overwrite of someone else's.
func passwordChangedMeanwhile(userID uuid.UUID) error {
	slog.Warn("change password: the password changed, or the account was removed, between the check of the old password and the update; nothing was changed",
		"user_id", userID)
	return fiber.NewError(fiber.StatusConflict, passwordChangedMeanwhileMessage)
}

// passwordNotUpdated answers an update that matched no row. UpdatePassword also
// refuses an account deactivated since the check, and that one is answered as
// admitPasswordAttempt answers it, 401 "Account is disabled", rather than as a race
// the user could retry. The account is read again in the same transaction to tell
// the two apart; a read that fails is answered as the race: nothing changed either
// way.
func passwordNotUpdated(ctx context.Context, qx *db.Queries, userID uuid.UUID) error {
	if u, err := qx.GetUserByID(ctx, userID); err == nil && !u.IsActive {
		slog.Warn("change password: the account was deactivated between the check of the old password and the update; nothing was changed",
			"user_id", userID)
		return fiber.NewError(fiber.StatusUnauthorized, "Account is disabled")
	}
	return passwordChangedMeanwhile(userID)
}

// changeOutcome is what settleCommit found: the answers a question that can fail
// has — yes, no, and could not look — and the one the account itself can give,
// that it is no longer there.
type changeOutcome int

const (
	changeUnknown     changeOutcome = iota // the read failed: nothing is known
	changeLanded                           // the stored hash is the one this request generated
	changeNotLanded                        // the stored hash is something else
	changeAccountGone                      // there is no such account any more
)

// settleCommit finds out, after a COMMIT whose outcome is unknown, whether it
// landed: it reads the stored hash back, on a follow-up deadline of its own (the
// request's bound has usually just run out), and compares it with the one this
// request generated. bcrypt salts every hash, so the two are equal only if this
// request's transaction committed, and since the password and the end of every
// session are that one transaction, the sessions are revoked too.
//
// The read is a LOCKING read (GetPasswordHashForSettle, FOR SHARE), and that is
// what makes a hash that is not the new one a proof that the transaction did not
// commit. The COMMIT was sent, and the server finishes a commit it has received
// even when its client has given up: until the commit record is flushed — and any
// wait for a synchronous replica is over — every other session's snapshot still
// sees the old row, so a plain read in that window finds the old hash and would
// call a change that is about to land one that did not. The transaction holds the
// row's lock until it ends, so the locking read waits for it, and under READ
// COMMITTED then returns the newest committed version: the new hash if it
// committed, the old one if it rolled back (the server aborts the transaction of a
// connection that went away before the COMMIT ran, once it notices the peer is
// gone). A transaction that stays open longer than the follow-up deadline is a read
// that fails, which is changeUnknown, and the honest answer. The case is a
// half-open connection whose COMMIT never reached the server: the server has no
// reason yet to think its client has gone, so the transaction stays open holding
// the row's lock, the locking read waits on it and gives up at the deadline, and
// the answer is "could not be confirmed" although nothing will land (a COMMIT the
// server did receive and is slow to finish ends the same way, and does land).
// Telling the two apart would take the server noticing that the connection is dead,
// which it does only when a keepalive probe or a write to the peer fails.
//
// The one exception left is another request, or an administrator, changing the
// password between this COMMIT and this read: the account then holds that later
// password, which reads as "not changed", and holds it either way.
//
// The connection of the transaction is already back in the pool — Commit returns
// it whether it succeeded or not — so asking the pool for this read is not a
// second connection held at once. A read that fails leaves the question open
// (changeUnknown), and is logged; one that finds no account says so
// (changeAccountGone).
func (h *AuthHandler) settleCommit(ctx context.Context, userID uuid.UUID, newHash string) changeOutcome {
	fctx, cancel := h.followUp(ctx)
	defer cancel()
	stored, err := h.queries.GetPasswordHashForSettle(fctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("change password: the account was removed before a commit whose outcome is unknown could be settled",
				"user_id", userID)
			return changeAccountGone
		}
		slog.Warn("change password: could not read the user back to settle a commit whose outcome is unknown",
			"user_id", userID, "error", err)
		return changeUnknown
	}
	if stored == newHash {
		return changeLanded
	}
	return changeNotLanded
}

// passwordCommitUnconfirmed answers a COMMIT that went out, whose answer was lost,
// and whose outcome the read-back could not settle either: the change may have
// landed, the status follows the usual rule, and the message says the change is
// unconfirmed and how to find out.
func passwordCommitUnconfirmed(userID uuid.UUID, err error) error {
	if isTransientDBError(err) {
		slog.Warn("change password: the commit did not complete; its outcome is UNCONFIRMED — the password and the end of the user's sessions may both have taken effect",
			"user_id", userID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, passwordChangeUnconfirmedMessage)
	}
	slog.Error("change password: the commit failed; its outcome is UNCONFIRMED — the password and the end of the user's sessions may both have taken effect",
		"user_id", userID, "error", err)
	return fiber.NewError(fiber.StatusInternalServerError, passwordChangeUnconfirmedMessage)
}
