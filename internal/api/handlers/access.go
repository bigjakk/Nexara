package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auditkey"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// AccessHandler manages a cluster's Proxmox access control: PVE users, API
// tokens, groups, roles and ACLs.
//
// Everything here is a synchronous proxy — no /access/* endpoint returns a
// UPID but the realm sync (access_realms.go, which uses TrackTask) — so the
// others use AuditLog and never TrackTask.
//
// All 27 routes are declared in internal/api/registry_access.go, which states
// their permission and their parameters; nothing below re-checks either. What
// stays here is what the declaration cannot see.
//
// Two invariants run through the whole file:
//
//   - Token secrets never leave this process except in the single response to
//     the operator who minted them. Proxmox returns a secret exactly once and
//     has no read-back endpoint, so there is nothing to re-fetch and nothing
//     that belongs in an audit row. view:audit is held by every built-in
//     Viewer, which makes audit details the wrong place for any credential.
//   - Nexara refuses, by default, to destroy the credential it authenticates
//     with. See guardSelfCredential.
type AccessHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewAccessHandler creates a new AccessHandler.
func NewAccessHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *AccessHandler {
	return &AccessHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

func (h *AccessHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

// AccessResource is the RBAC resource name for this whole family.
// manage:access can mint an Administrator token, so it is Admin-only by
// default — see migrations/000085_access_permissions.up.sql.
//
// It is exported so that the route declarations in
// internal/api/registry_access.go name the same symbol rather than repeating
// the string: a second spelling is a copy that diverges silently the day the
// resource is renamed.
const AccessResource = "access"

// publishAccessChange emits the WS event that invalidates the cluster's access
// queries in connected browsers.
func (h *AccessHandler) publishAccessChange(ctx context.Context, clusterID uuid.UUID, resourceType, resourceID, action string) {
	if h.eventPub == nil {
		return
	}
	h.eventPub.ClusterEvent(ctx, clusterID.String(), events.KindAccessChange, resourceType, resourceID, action)
}

// splitFullTokenID splits "user@realm!tokenname" into its two halves.
// Returns ok=false when s carries no "!", i.e. it is a plain user id.
//
// The cut is at the LAST "!", where PVE's split_tokenid (pve-access-control,
// PVE/AccessControl.pm) puts it: a user name may contain "!" ([^\s:/]+), a realm
// and a token name never do.
func splitFullTokenID(s string) (userid, tokenid string, ok bool) {
	i := strings.LastIndexByte(s, '!')
	if i < 0 {
		return "", "", false
	}
	userid, tokenid = s[:i], s[i+1:]
	if userid == "" || tokenid == "" {
		return "", "", false
	}
	return userid, tokenid, true
}

// selfCredentialSubject reports whether operating on (userid, tokenid) would
// destroy the credential Nexara authenticates with, described by ownTokenID in
// its full "user@realm!tokenname" form.
//
// An empty tokenid means the whole user is the target, which takes its tokens
// with it — so that collides whenever the user matches, whatever the token name.
//
// Kept pure and separate from the handler so the decision is testable without a
// database; the handler supplies ownTokenID from the cluster row.
func selfCredentialSubject(ownTokenID, userid, tokenid string) (string, bool) {
	ownUser, ownToken, ok := splitFullTokenID(ownTokenID)
	if !ok {
		return "", false
	}
	if !strings.EqualFold(ownUser, userid) {
		return "", false
	}
	if tokenid != "" && !strings.EqualFold(ownToken, tokenid) {
		return "", false
	}
	if tokenid == "" {
		return "user " + ownUser, true
	}
	return "token " + ownTokenID, true
}

// errAccessNoQueries is the lookup failure guardSelfCredential reports for an
// AccessHandler built without a database, which has nowhere to read the cluster
// from. No production wiring builds one — NewAccessHandler is called only where
// serverDeps.hasCrypto has already required queries — so this keeps the guard
// total; it is not a state anything reaches.
var errAccessNoQueries = errors.New("access handler has no database")

// selfCredentialRefusal is the whole decision of guardSelfCredential, over
// everything it depends on: whether the caller sent force, whether the cluster
// row could be read (lookupErr) and, if it was, the token id Nexara
// authenticates with, against the account or token the request names.
//
// It returns the refusal, or nil when the request may go on. The guard has three
// outcomes, and each is answered here rather than in a branch nothing tests:
//
//   - the credential is not Nexara's own: nil;
//   - it is: 409, with the way past it, force=true;
//   - Nexara could not tell, because the row could not be read: a refusal too, 404
//     for a cluster that is not there and 500 for any other failure. Neither is a
//     409, which the SPA answers with an override whose title says the action WILL
//     cut Nexara off — not known here. They are the statuses CreateProxmoxClient
//     gives a cluster row it cannot read, so the answer does not depend on which of
//     the two reads met the failure.
//
// force wins over everything, a lookup error included: it is the operator's own
// decision, and guardSelfCredential does not read the row for it at all.
//
// Kept pure and separate from the handler so the decision is testable without a
// database or a Proxmox; TestSelfCredentialRefusal is the table.
func selfCredentialRefusal(force bool, lookupErr error, ownTokenID, userid, tokenid string) error {
	if force {
		return nil
	}
	if lookupErr != nil {
		if errors.Is(lookupErr, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "Cluster not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError,
			"Nexara could not check whether this is the credential it uses to reach this cluster, "+
				"so nothing was changed. Try again.")
	}
	subject, conflict := selfCredentialSubject(ownTokenID, userid, tokenid)
	if !conflict {
		return nil
	}
	return credentialGuardRefusal(
		"This is the " + subject + " Nexara uses to reach this cluster. " +
			"Continuing can cut Nexara off, or take away permissions it relies on, " +
			"until its credentials are updated in Nexara or the change is undone in Proxmox. " +
			"Retry with force=true to proceed anyway.")
}

// guardSelfCredential refuses operations that would sever Nexara's own access
// to the cluster: deleting or regenerating the token it authenticates with,
// deleting the user that owns it, and the updates accessUpdateAffectsAccess and
// accessTokenUpdateAffectsAccess pick out.
//
// This warns rather than blocks outright — an operator rotating credentials by
// hand has a legitimate reason to do exactly this, and a hard block would send
// them to the Proxmox UI to do it less safely. force=true proceeds, and the UI
// puts that behind a type-the-name confirmation. A forced request does not read
// the cluster row for the guard at all.
//
// A failure to read that row is NOT waved through. It once was, on the grounds
// that the caller had already passed an RBAC check and that a lookup hiccup should
// not cost an otherwise-valid operation. The costs run the other way. What the
// guard protects cannot be undone from here — a deleted or regenerated token is
// gone, and the way back is entering new credentials for the cluster by hand —
// while a refusal costs almost nothing: nothing has been sent to Proxmox, a lookup
// that failed a moment ago most likely works now, and an operator who is sure
// passes force=true. Nor is it a read the client build would have failed on next:
// the Proxmox client comes from ClientCache, which reads the row once in ten
// minutes, so this is usually the request's only read of it. A guard that lets the
// request through when it cannot look is off in exactly the case it cannot vouch
// for. selfCredentialRefusal decides all three outcomes; the failure is logged
// here, since the answer says only that the check could not be made.
func (h *AccessHandler) guardSelfCredential(c fiber.Ctx, clusterID uuid.UUID, userid, tokenid string, force bool) error {
	var ownTokenID string
	var lookupErr error
	if !force {
		ownTokenID, lookupErr = h.clusterTokenID(c.Context(), clusterID)
		logGuardLookupFailure(c.Context(), clusterID, lookupErr)
	}
	return selfCredentialRefusal(force, lookupErr, ownTokenID, userid, tokenid)
}

// logGuardLookupFailure records why guardSelfCredential could not read the
// cluster row. It is a Warn only when the guard's own context has ended
// (ctx.Err() != nil), cancelled or out of time: the caller went away, and the
// database is not at fault. Anything else is an Error, whatever the failure's
// chain holds, since a context error there can be the database driver's own
// timeout. Fiber's c.Context() never ends unless something calls SetContext, so
// today the Warn is for a caller that does. A cluster that is not there is the
// caller's mistake and is not logged.
func logGuardLookupFailure(ctx context.Context, clusterID uuid.UUID, err error) {
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		return
	}
	level := slog.LevelError
	if ctx.Err() != nil {
		level = slog.LevelWarn
	}
	slog.Log(ctx, level, "self-credential guard could not read the cluster; refusing the request",
		"cluster_id", clusterID, "error", err)
}

// clusterTokenID reads the token id, in its "user@realm!tokenname" form, that the
// cluster's row authenticates with.
func (h *AccessHandler) clusterTokenID(ctx context.Context, clusterID uuid.UUID) (string, error) {
	if h.queries == nil {
		return "", errAccessNoQueries
	}
	cluster, err := h.queries.GetCluster(ctx, clusterID)
	if err != nil {
		return "", fmt.Errorf("get cluster: %w", err)
	}
	return cluster.TokenID, nil
}

// accessUpdateAffectsAccess reports whether a user update could stop the
// account's API tokens from working.
//
// Disabling the user, giving it an expiry, or changing its group membership all
// can: PVE validates the owning user when it verifies a token, and a group change
// can take permissions away in either direction — leaving a group drops its ACLs,
// and joining one can override what the token inherits, since a group ACL on a
// deeper path replaces the permissions from above and NoAccess cancels roles.
// That is why any groups value is covered. The rest of an edit (comment, email,
// names, the two-factor keys field) cannot affect an API token — realm
// two-factor applies to password logins, not to tokens — and is deliberately not
// guarded: making every edit to nexara@pve demand a force flag would train
// operators to pass it reflexively.
//
// Expire is treated as risky whenever it is set to anything but 0 (never),
// rather than by comparing against the clock: an expiry in the future is still a
// scheduled outage, and the operator should say so deliberately.
func accessUpdateAffectsAccess(req proxmox.UpdateAccessUserParams) bool {
	if req.Enable != nil && !*req.Enable {
		return true
	}
	if req.Expire != nil && *req.Expire != 0 {
		return true
	}
	return req.Groups != nil
}

// accessTokenUpdateAffectsAccess is accessUpdateAffectsAccess for the token
// itself: whether a token update could stop the token working, or shrink what it
// may do. Three changes can.
//
// Regenerate: the previous secret stops working the moment PVE writes the new one.
//
// Expire, set to anything but 0 (never): PVE refuses a token whose expiry has
// passed ("access expired", PVE::AccessControl::verify_token). As on a user,
// a value is judged by being set and not against the clock — an expiry in the
// future is still a scheduled outage, and the operator should say so deliberately —
// and 0, which can only lift an expiry, is not guarded.
//
// PrivSep, set to true. A token without privilege separation holds exactly its
// owning user's permissions; with it, only the permissions granted to the token
// itself, and of those only what the user also holds — PVE::RPCEnvironment's
// permissions intersects the two (pve-access-control, src/PVE/RPCEnvironment.pm).
// Turning separation on can therefore only take permissions away, and a token with
// no ACL entry of its own is left with none; turning it off can only add them, so
// privsep=false is deliberately not guarded. Like any groups value on a user, any
// privsep=true is covered without reading the token's current setting: the handler
// never reads the stored token, and a request that changes nothing costs the
// operator a confirmation, not a token.
//
// The comment cannot affect whether a token authenticates or what it may do, and
// is not guarded, for the reason a user's comment is not: an edit that always
// demands a force flag trains operators to pass it reflexively.
func accessTokenUpdateAffectsAccess(req proxmox.UpdateAccessTokenParams) bool {
	if req.Regenerate {
		return true
	}
	if req.Expire != nil && *req.Expire != 0 {
		return true
	}
	return req.PrivSep != nil && *req.PrivSep
}

// accessUserUpdateDetails builds the audit details of a user update.
//
// It is an allow-list: the account; forced, whether the caller sent force on an
// edit that accessUpdateAffectsAccess covers; and, of the three fields that
// function treats as capable of cutting Nexara off, the ones the request set —
// enable and expire as sent, groups only as the fact that they were set. "Set"
// is the tristate pointer on req, so enable=false, expire=0 and groups="" are
// deliberate values and are recorded, and an omitted field leaves no key.
//
// Nothing else goes in. view:audit is held by every built-in Viewer, and the
// rest of the request informs nothing about the guard: e-mail, comment and names
// are personal, and keys is a credential — YubiKey ids, or on a realm with legacy
// OATH two-factor the TOTP shared secrets themselves. For the same reason
// groups_changed is a bool rather than the list: it says a membership was set,
// not what it became, and since the handler never reads the stored one, not that
// it differs either. append is not recorded: the guard ignores it, as any groups
// value is covered. keys_changed is the same kind of bool for keys, never the
// value: the change observer explains a user's keys edited only by a row that
// says it set them.
//
// forced is the key DeleteUser, UpdateToken and DeleteToken write, with the same
// meaning: the caller sent force on an action the guard covers. It does not say
// the guard would have refused, since the cluster row that would tell is read
// only when force is absent, nor that the account is Nexara's own. force on an
// edit accessUpdateAffectsAccess does not cover, a comment change say, overrides
// nothing and records false.
//
// Pure, so the exact key set is testable without a database, and pinned, as
// accessAuditBuilders requires, by TestAccessUserUpdateDetails,
// TestAccessUserUpdateDetailsRecordsOnlyTheGuardedFields and, through the real
// route, TestAccessUpdateUserAuditRow in internal/api.
func accessUserUpdateDetails(userid string, force bool, req proxmox.UpdateAccessUserParams) map[string]any {
	details := map[string]any{
		"userid": userid,
		"forced": force && accessUpdateAffectsAccess(req),
	}
	if req.Enable != nil {
		details["enable"] = *req.Enable
	}
	if req.Expire != nil {
		details["expire"] = *req.Expire
	}
	if req.Groups != nil {
		details["groups_changed"] = true
	}
	if req.Keys != nil {
		details["keys_changed"] = true
	}
	return details
}

// accessUserCreateDetails builds the audit details of a user create.
//
// It is an allow-list, on the model of accessUserUpdateDetails: the account;
// has_password, whether the request carried a password; and, of the other fields,
// only those the request set: enable and expire as sent, groups as groups_set.
// "Set" is the tristate pointer on fields, so a request's enable=false, expire=0
// or groups="" is recorded, and an omitted field leaves no key. The row records
// the request, not its outcome, and groups_set says the request carried groups
// ("" included, which on a create grants none), not what they are.
//
// Nothing else goes in. view:audit is held by every built-in Viewer, so the
// e-mail, comment and names, which are personal, stay out; so do keys, which can
// hold TOTP secrets (see accessUserResponse), and the group list.
//
// The password is never an argument. The caller derives hasPassword from it
// before the call, and passes the request's AccessUserFields rather than its
// CreateAccessUserParams, so this function has no way to hold the password to
// record it.
//
// Pure, so the exact key set is testable without a database, and pinned, as
// accessAuditBuilders requires, by TestAccessUserCreateDetails,
// TestAccessUserCreateDetailsRecordsOnlyTheAllowedFields and, through the real
// route, TestAccessCreateUserAuditRow in internal/api.
func accessUserCreateDetails(userid string, hasPassword bool, fields proxmox.AccessUserFields) map[string]any {
	details := map[string]any{
		"userid":       userid,
		"has_password": hasPassword,
	}
	if fields.Enable != nil {
		details["enable"] = *fields.Enable
	}
	if fields.Expire != nil {
		details["expire"] = *fields.Expire
	}
	if fields.Groups != nil {
		details["groups_set"] = true
	}
	return details
}

// accessTokenUpdateDetails builds the audit details of a token update.
//
// It is an allow-list, on the model of accessUserUpdateDetails: the account and
// the token; regenerate, whether the request rotated the secret; forced, whether
// the caller sent force on an update that accessTokenUpdateAffectsAccess covers;
// and, of the two other fields that function treats as capable of cutting Nexara
// off, the ones the request set, as sent. "Set" is the tristate pointer on req,
// so expire=0 and privsep=false are deliberate values and are recorded, and an
// omitted field leaves no key.
//
// Nothing else goes in. The comment is free text, and view:audit is held by every
// built-in Viewer. The secret a regeneration returns is not here either: the
// builder is never handed the response that carries it.
//
// forced has the meaning of the key of the same name on DeleteUser, DeleteToken
// and a user edit: the caller sent force on an action the guard covers. It does
// not say the guard would have refused, since the cluster row that would tell is
// read only when force is absent, nor that the token is Nexara's own. force on an
// update accessTokenUpdateAffectsAccess does not cover — a comment change, an
// expire of 0, privsep=false — overrides nothing and records false.
//
// Pure, so the exact key set is testable without a database, and pinned, as
// accessAuditBuilders requires, by TestAccessTokenUpdateDetails,
// TestAccessTokenUpdateDetailsRecordsOnlyTheAllowedFields and, through the real
// route, TestAccessUpdateTokenAuditRow in internal/api.
func accessTokenUpdateDetails(userid, tokenid string, force bool, req proxmox.UpdateAccessTokenParams) map[string]any {
	details := map[string]any{
		"userid":     userid,
		"tokenid":    tokenid,
		"regenerate": req.Regenerate,
		"forced":     force && accessTokenUpdateAffectsAccess(req),
	}
	if req.Expire != nil {
		details["expire"] = *req.Expire
	}
	if req.PrivSep != nil {
		details["privsep"] = *req.PrivSep
	}
	return details
}

// accessParam percent-decodes an /access/* path parameter that the caller has
// already read with a Params accessor.
//
// Fiber v3.6 decodes only the escapes of unreserved characters in a path and
// resolves its dot segments before routing; every other escape stays encoded,
// and the registry hands the handler that segment. That matters more here than for most
// resources because these identifiers legally contain characters a correct
// client must encode: a PVE user id is "name@realm", so encodeURIComponent sends
// "nexara%40pve". Without decoding, every user, token, group, role and realm
// lookup would fail validation on the stray "%" and 400 — from a client doing
// exactly the right thing.
//
// Decoding here is safe because validation happens AFTERWARDS, in the proxmox
// client: "..%2F" (a bare "%2e%2e" is resolved away by the router) becomes "../" and is then rejected outright by
// validateUserID and friends, and the outbound path is re-escaped with
// url.PathEscape. Decoding without that ordering would reintroduce the
// traversal the validators exist to stop. The declarations additionally refuse a
// raw "." or ".." before the handler runs, but they cannot see through an
// escape, which is why the client-side checks remain the anchor of record.
//
// name is passed alongside the value so the rejection can say which parameter
// it was; it is not used to READ the value, because a key the guard in
// registry_paramkey_guard_test.go cannot see as a literal at the accessor call
// is a key it cannot check.
func accessParam(value, name string) (string, error) {
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return "", fiber.NewError(fiber.StatusBadRequest, "Malformed "+name+" in path")
	}
	return decoded, nil
}

// accessUserFieldsFromParams reads the mutable account attributes shared by user
// create and update.
//
// Every field is a TRISTATE and the pointers are what carry it: a nil omits the
// key from the Proxmox form (leave the stored value alone), a pointer to the
// empty string clears it. optStringPtr draws exactly that line — see its doc
// comment — so an omitted `comment` and a `"comment": ""` stay distinguishable
// all the way from the wire to the outbound form.
func accessUserFieldsFromParams(p *apischema.Params) proxmox.AccessUserFields {
	return proxmox.AccessUserFields{
		Comment:   optStringPtr(p.OptString("comment")),
		Email:     optStringPtr(p.OptString("email")),
		FirstName: optStringPtr(p.OptString("firstname")),
		LastName:  optStringPtr(p.OptString("lastname")),
		Groups:    optStringPtr(p.OptString("groups")),
		Keys:      optStringPtr(p.OptString("keys")),
		Enable:    optBoolPtr(p.OptBool("enable")),
		Expire:    optInt64Ptr(p.OptInt("expire")),
	}
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

// ListUsers handles GET /clusters/:cluster_id/access/users.
func (h *AccessHandler) ListUsers(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	users, err := pxClient.GetAccessUsers(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, accessUsersForRead(users))
}

// GetUser handles GET /clusters/:cluster_id/access/users/:userid.
func (h *AccessHandler) GetUser(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	user, err := pxClient.GetAccessUser(c.Context(), userid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(accessUserDetailForRead(*user))
}

// keysWithheld is the type of the field that stands in for keys on the two user
// responses below. It holds nothing, so no value can be put in it, and omitzero
// leaves it out of the JSON: all it does is take the name "keys" away from the
// embedded Proxmox field, which encoding/json would otherwise emit. `json:"-"`
// would not do that: a field tagged so is dropped before encoding/json picks
// the shallowest field of a name, and the embedded keys would still be sent.
type keysWithheld struct{}

// accessUserResponse is one entry of GET .../access/users: every field of
// proxmox.AccessUser except keys, with has_keys in its place.
//
// keys is Proxmox's two-factor field on a user: YubiKey ids or, on a realm with
// legacy OATH two-factor, the TOTP shared secrets themselves — and, once the
// user's entries live in Proxmox's TFA store, only the marker x
// (pve-access-control, API2/TFA.pm). The route is gated on view:access, which
// every built-in Viewer holds, so the value is never sent. has_keys says only
// that the field holds something, so it is not a measure of the account's
// two-factor coverage.
//
// AccessUser is embedded so that a field Proxmox adds to it reaches the
// response without an edit here. The Keys field is what removes the embedded
// one: encoding/json emits only the shallowest field of a name, and this one is
// never emitted, so the key is absent from the body rather than blank. Build it
// with accessUsersForRead, which also blanks the embedded value, so the
// response holds no copy of the secret whatever later becomes of Keys.
type accessUserResponse struct {
	proxmox.AccessUser
	Keys    keysWithheld `json:"keys,omitzero"`
	HasKeys bool         `json:"has_keys"`
}

// accessUserDetailResponse is the body of GET .../access/users/:userid, shaped
// the way accessUserResponse is (see it for what keys holds and why it is
// withheld): proxmox.AccessUserDetail without keys, and with has_keys.
type accessUserDetailResponse struct {
	proxmox.AccessUserDetail
	Keys    keysWithheld `json:"keys,omitzero"`
	HasKeys bool         `json:"has_keys"`
}

// accessUsersForRead is the body of GET .../access/users: every user with its
// keys withheld.
func accessUsersForRead(users []proxmox.AccessUser) []accessUserResponse {
	out := make([]accessUserResponse, len(users))
	for i, u := range users {
		hasKeys := accessKeysSet(u.Keys)
		u.Keys = ""
		out[i] = accessUserResponse{AccessUser: u, HasKeys: hasKeys}
	}
	return out
}

// accessUserDetailForRead is the body of GET .../access/users/:userid, with the
// user's keys withheld the way accessUsersForRead withholds them.
func accessUserDetailForRead(u proxmox.AccessUserDetail) accessUserDetailResponse {
	hasKeys := accessKeysSet(u.Keys)
	u.Keys = ""
	return accessUserDetailResponse{AccessUserDetail: u, HasKeys: hasKeys}
}

// accessKeysSet reports whether a user's keys field holds anything: an absent
// field, an empty one and a whitespace-only one all mean it is not set.
func accessKeysSet(keys string) bool {
	return strings.TrimSpace(keys) != ""
}

// CreateUser handles POST /clusters/:cluster_id/access/users.
func (h *AccessHandler) CreateUser(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.CreateAccessUserParams{
		AccessUserFields: accessUserFieldsFromParams(p),
		UserID:           p.String("userid"),
		Password:         p.String("password"),
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateAccessUser(c.Context(), req); err != nil {
		return mapDuplicateNameError("A user with that ID already exists", err)
	}

	// Whether the account has a password is useful audit context — a
	// passwordless @pve user cannot log in interactively at all — but the
	// password itself must never appear. Derived here, as a bool, so the
	// builder is handed the fact and never the field.
	hasPassword := p.String("password") != ""
	details, _ := json.Marshal(accessUserCreateDetails(req.UserID, hasPassword, req.AccessUserFields))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_user", req.UserID, "created", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_user", req.UserID, "created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateUser handles PUT /clusters/:cluster_id/access/users/:userid.
func (h *AccessHandler) UpdateUser(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	req := proxmox.UpdateAccessUserParams{
		AccessUserFields: accessUserFieldsFromParams(p),
		Append:           p.Bool("append"),
	}
	// An update can sever Nexara's access just as thoroughly as a delete, so
	// the same guard applies. PVE checks the owning user's enabled/expired
	// state when it verifies an API token, so disabling or expiring
	// nexara@pve makes every subsequent call 401 even though the token still
	// exists. Rewriting groups can drop the group-derived ACLs the token
	// depends on. A comment or email change cannot, so those pass freely.
	//
	// force is read once: the value the guard sees is the value the audit row
	// records.
	force := p.Bool("force")
	if accessUpdateAffectsAccess(req) {
		if err := h.guardSelfCredential(c, clusterID, userid, "", force); err != nil {
			return err
		}
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.UpdateAccessUser(c.Context(), userid, req); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(accessUserUpdateDetails(userid, force, req))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_user", userid, "updated", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_user", userid, "updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteUser handles DELETE /clusters/:cluster_id/access/users/:userid.
func (h *AccessHandler) DeleteUser(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	// Proxmox's own GUI offers no Remove for root@pam, though its API accepts the
	// delete and drops root's second factors, tokens, groups and ACL entries with
	// it. Refused whatever force says: force is the self-credential override.
	if userid == rootUser {
		return fiber.NewError(fiber.StatusConflict,
			"root@pam cannot be deleted from Nexara. Proxmox's own console does not offer it either: "+
				"it erases the account's second factors, API tokens, group memberships and ACL entries.")
	}
	force := p.Bool("force")
	if err := h.guardSelfCredential(c, clusterID, userid, "", force); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteAccessUser(c.Context(), userid); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"userid": userid, "forced": force})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_user", userid, "deleted", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_user", userid, "deleted")
	return c.SendStatus(fiber.StatusNoContent)
}

// ---------------------------------------------------------------------------
// API tokens
// ---------------------------------------------------------------------------

// ListTokens handles GET /clusters/:cluster_id/access/users/:userid/tokens.
func (h *AccessHandler) ListTokens(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	tokens, err := pxClient.GetAccessUserTokens(c.Context(), userid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, tokens)
}

// GetToken handles GET /clusters/:cluster_id/access/users/:userid/tokens/:tokenid.
func (h *AccessHandler) GetToken(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	tokenid, err := accessParam(p.String("tokenid"), "tokenid")
	if err != nil {
		return err
	}
	token, err := pxClient.GetAccessUserToken(c.Context(), userid, tokenid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(token)
}

// CreateToken handles POST /clusters/:cluster_id/access/users/:userid/tokens/:tokenid.
//
// The response carries the token secret. This is the only time it exists
// outside the cluster's own config — Proxmox has no read-back endpoint — so the
// caller must surface it to the operator immediately. It is deliberately kept
// out of the audit row.
func (h *AccessHandler) CreateToken(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	tokenid, err := accessParam(p.String("tokenid"), "tokenid")
	if err != nil {
		return err
	}

	req := proxmox.CreateAccessTokenParams{
		Comment: p.String("comment"),
		Expire:  optInt64Ptr(p.OptInt("expire")),
		// An omitted key leaves PrivSep nil — p.OptBool reports it as not
		// supplied, a declared default included (apischema.Property.Default) —
		// so the outbound form carries no privsep at all, which is how
		// Proxmox's own default (privilege separation ON) stays in force.
		PrivSep: optBoolPtr(p.OptBool("privsep")),
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	created, err := pxClient.CreateAccessUserToken(c.Context(), userid, tokenid, req)
	if err != nil {
		return mapProxmoxError(err)
	}

	// That a comment was given, never its text: view:audit is held by every
	// built-in Viewer, and a comment is free text.
	details, _ := json.Marshal(map[string]any{
		"userid":      userid,
		"tokenid":     tokenid,
		"privsep":     bool(created.Info.PrivSep),
		"comment_set": req.Comment != "",
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_token", created.FullTokenID, "created", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_token", created.FullTokenID, "created")
	return c.Status(fiber.StatusCreated).JSON(created)
}

// UpdateToken handles PUT /clusters/:cluster_id/access/users/:userid/tokens/:tokenid.
//
// With regenerate set, the response carries a fresh secret and the old one
// stops working immediately — hence the self-credential guard. It covers every
// update accessTokenUpdateAffectsAccess does, so a non-zero expire and
// privsep=true on the token Nexara authenticates with are refused unless forced,
// as a regeneration is.
func (h *AccessHandler) UpdateToken(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	tokenid, err := accessParam(p.String("tokenid"), "tokenid")
	if err != nil {
		return err
	}

	req := proxmox.UpdateAccessTokenParams{
		Comment:    optStringPtr(p.OptString("comment")),
		Expire:     optInt64Ptr(p.OptInt("expire")),
		PrivSep:    optBoolPtr(p.OptBool("privsep")),
		Regenerate: p.Bool("regenerate"),
	}
	// force is read once: the value the guard sees is the value the audit row
	// records.
	force := p.Bool("force")
	if accessTokenUpdateAffectsAccess(req) {
		if err := h.guardSelfCredential(c, clusterID, userid, tokenid, force); err != nil {
			return err
		}
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	updated, err := pxClient.UpdateAccessUserToken(c.Context(), userid, tokenid, req)
	if err != nil {
		return mapProxmoxError(err)
	}

	action := "updated"
	if req.Regenerate {
		action = "regenerated"
	}
	details, _ := json.Marshal(accessTokenUpdateDetails(userid, tokenid, force, req))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_token", userid+"!"+tokenid, action, details)
	h.publishAccessChange(c.Context(), clusterID, "pve_token", userid+"!"+tokenid, action)
	return c.JSON(updated)
}

// DeleteToken handles DELETE /clusters/:cluster_id/access/users/:userid/tokens/:tokenid.
func (h *AccessHandler) DeleteToken(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	tokenid, err := accessParam(p.String("tokenid"), "tokenid")
	if err != nil {
		return err
	}
	force := p.Bool("force")
	if err := h.guardSelfCredential(c, clusterID, userid, tokenid, force); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteAccessUserToken(c.Context(), userid, tokenid); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"userid": userid, "tokenid": tokenid, "forced": force})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_token", userid+"!"+tokenid, "deleted", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_token", userid+"!"+tokenid, "deleted")
	return c.SendStatus(fiber.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Groups
// ---------------------------------------------------------------------------

// ListGroups handles GET /clusters/:cluster_id/access/groups.
func (h *AccessHandler) ListGroups(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	groups, err := pxClient.GetAccessGroups(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, groups)
}

// GetGroup handles GET /clusters/:cluster_id/access/groups/:groupid.
func (h *AccessHandler) GetGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	groupid, err := accessParam(p.String("groupid"), "groupid")
	if err != nil {
		return err
	}
	group, err := pxClient.GetAccessGroup(c.Context(), groupid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(group)
}

// CreateGroup handles POST /clusters/:cluster_id/access/groups.
func (h *AccessHandler) CreateGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	groupID := p.String("groupid")
	comment := p.String("comment")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateAccessGroup(c.Context(), groupID, comment); err != nil {
		return mapProxmoxError(err)
	}
	// That a comment was given, never its text, as on a token.
	details, _ := json.Marshal(map[string]any{"groupid": groupID, "comment_set": comment != ""})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_group", groupID, "created", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_group", groupID, "created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateGroup handles PUT /clusters/:cluster_id/access/groups/:groupid.
func (h *AccessHandler) UpdateGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	groupid, err := accessParam(p.String("groupid"), "groupid")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// A nil Comment leaves the stored one alone; a pointer to "" clears it.
	// Sending it unconditionally would mean a client that PUTs {} silently
	// wipes the comment.
	comment := optStringPtr(p.OptString("comment"))
	if err := pxClient.UpdateAccessGroup(c.Context(), groupid, proxmox.UpdateAccessGroupParams{Comment: comment}); err != nil {
		return mapProxmoxError(err)
	}
	// Whether the request changed the comment ("" clears it), never its text.
	details, _ := json.Marshal(map[string]any{"groupid": groupid, "comment_changed": comment != nil})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_group", groupid, "updated", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_group", groupid, "updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteGroup handles DELETE /clusters/:cluster_id/access/groups/:groupid.
func (h *AccessHandler) DeleteGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	groupid, err := accessParam(p.String("groupid"), "groupid")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// Deleting a group the token's user is in drops the group's ACL entries
	// (see access_dependency.go). The group is read with the privilege the
	// delete itself needs (Group.Allocate on /access/groups), so a token that may
	// delete it may also look.
	force := p.Bool("force")
	if err := h.guardCredentialDependency(c, clusterID, force, func(ctx context.Context, o ownCredential) (string, error) {
		if !o.userEntriesCount() {
			return "", nil
		}
		group, err := pxClient.GetAccessGroup(ctx, groupid)
		if err != nil {
			return "", err
		}
		return groupDeleteDependency(o, groupid, group.Members), nil
	}); err != nil {
		return err
	}
	if err := pxClient.DeleteAccessGroup(c.Context(), groupid); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"groupid": groupid, "forced": force})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_group", groupid, "deleted", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_group", groupid, "deleted")
	return c.SendStatus(fiber.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Roles
// ---------------------------------------------------------------------------

// ListRoles handles GET /clusters/:cluster_id/access/roles.
//
// The built-in Administrator role's privilege list is Proxmox's complete set of
// valid privileges, so a client can build a privilege picker from this response
// without hardcoding one that drifts as Proxmox adds privileges.
func (h *AccessHandler) ListRoles(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	roles, err := pxClient.GetAccessRoles(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, roles)
}

// GetRole handles GET /clusters/:cluster_id/access/roles/:roleid.
func (h *AccessHandler) GetRole(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	roleid, err := accessParam(p.String("roleid"), "roleid")
	if err != nil {
		return err
	}
	privs, err := pxClient.GetAccessRole(c.Context(), roleid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"roleid": roleid, "privs": privs})
}

// CreateRole handles POST /clusters/:cluster_id/access/roles.
func (h *AccessHandler) CreateRole(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	roleID := p.String("roleid")
	privs := p.String("privs")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateAccessRole(c.Context(), roleID, privs); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"roleid": roleID, "privs": privs})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_role", roleID, "created", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_role", roleID, "created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateRole handles PUT /clusters/:cluster_id/access/roles/:roleid.
func (h *AccessHandler) UpdateRole(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	roleid, err := accessParam(p.String("roleid"), "roleid")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// privs is declared REQUIRED, so this is never the nil that
	// proxmox.UpdateAccessRole refuses — an EMPTY value still reaches it and
	// still clears the role, which is the deliberate spelling of "remove every
	// privilege". That refusal stays in the client: it is the choke point every
	// caller goes through, and this route is only one of them.
	privs := p.String("privs")
	appendPrivs := p.Bool("append")
	// Only a replacement that drops a privilege the role holds can take
	// anything away, so only that one reads the ACL (see access_dependency.go).
	force := p.Bool("force")
	if !appendPrivs {
		if err := h.guardCredentialDependency(c, clusterID, force, func(ctx context.Context, o ownCredential) (string, error) {
			current, err := pxClient.GetAccessRole(ctx, roleid)
			if err != nil {
				return "", err
			}
			if !roleUpdateCanTakeAway(false, current, privs) {
				return "", nil
			}
			reason, err := roleChangeDecision(pxClient, roleid)(ctx, o)
			if reason != "" {
				reason += ", and this edit removes privileges from it"
			}
			return reason, err
		}); err != nil {
			return err
		}
	}
	if err := pxClient.UpdateAccessRole(c.Context(), roleid, proxmox.UpdateAccessRoleParams{
		Privs:  &privs,
		Append: appendPrivs,
	}); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"roleid": roleid, "privs": privs, "append": appendPrivs, "forced": force && !appendPrivs})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_role", roleid, "updated", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_role", roleid, "updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteRole handles DELETE /clusters/:cluster_id/access/roles/:roleid.
func (h *AccessHandler) DeleteRole(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	roleid, err := accessParam(p.String("roleid"), "roleid")
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	force := p.Bool("force")
	if err := h.guardCredentialDependency(c, clusterID, force, roleChangeDecision(pxClient, roleid)); err != nil {
		return err
	}
	if err := pxClient.DeleteAccessRole(c.Context(), roleid); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"roleid": roleid, "forced": force})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_role", roleid, "deleted", details)
	h.publishAccessChange(c.Context(), clusterID, "pve_role", roleid, "deleted")
	return c.SendStatus(fiber.StatusNoContent)
}

// ---------------------------------------------------------------------------
// ACL
// ---------------------------------------------------------------------------

// ListACL handles GET /clusters/:cluster_id/access/acl.
func (h *AccessHandler) ListACL(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	entries, err := pxClient.GetAccessACL(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, entries)
}

// UpdateACL handles PUT /clusters/:cluster_id/access/acl.
//
// Proxmox uses one endpoint for grant and revoke; the request's delete flag
// selects which. The audit action follows suit so the trail reads correctly.
func (h *AccessHandler) UpdateACL(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.UpdateAccessACLParams{
		Path:   p.String("path"),
		Roles:  p.String("roles"),
		Users:  p.String("users"),
		Groups: p.String("groups"),
		Tokens: p.String("tokens"),
		// Tri-state: omitted leaves Proxmox's own propagate default in force.
		Propagate: optBoolPtr(p.OptBool("propagate")),
		Delete:    p.Bool("delete"),
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// A grant can take permissions away as a revoke can (a deeper entry
	// replaces what is inherited, NoAccess cancels), so both are guarded when
	// they name the token, its user or one of the user's groups.
	force := p.Bool("force")
	if err := h.guardCredentialDependency(c, clusterID, force, func(ctx context.Context, o ownCredential) (string, error) {
		var groups []string
		if aclChangeNeedsGroups(o, req) {
			var err error
			if groups, err = userGroupsOf(ctx, pxClient, o); err != nil {
				return "", err
			}
		}
		return aclChangeDependency(o, groups, req), nil
	}); err != nil {
		return err
	}
	// validateACLPath, the "at least one role" rule and the "at least one
	// subject" rule all live in proxmox.UpdateAccessACL. The last of the three
	// is a cross-field requirement apischema cannot state — Requires names a
	// companion a parameter ALWAYS needs, not one of a set — so all three stay
	// at the choke point rather than being half-copied here.
	if err := pxClient.UpdateAccessACL(c.Context(), req); err != nil {
		return mapProxmoxError(err)
	}

	action := "granted"
	if req.Delete {
		action = "revoked"
	}
	details, _ := json.Marshal(accessACLDetails(req, force))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pve_acl", auditkey.ACLPath(req.Path), action, details)
	h.publishAccessChange(c.Context(), clusterID, "pve_acl", auditkey.ACLPath(req.Path), action)
	return c.JSON(fiber.Map{"status": "ok"})
}

// accessACLDetails builds the audit details of an ACL grant or revoke: the
// path, roles and grantees as sent, and propagate only when the request sent
// it — Proxmox's default, 1, applies otherwise — so the change observer
// explains only the grants this row made. delete is the row's action. forced
// is whether the caller sent force, with DeleteUser's meaning: every ACL change
// is one the guard covers, so it does not say the guard would have refused.
//
// Pinned, as accessAuditBuilders requires, by
// TestAccessACLDetailsRecordsTheGrant and, through the real route,
// TestClusterObjectAuditRowsFileUnderOneKey in internal/api.
func accessACLDetails(req proxmox.UpdateAccessACLParams, force bool) map[string]any {
	details := map[string]any{
		"forced": force,
		"path":   req.Path,
		"roles":  req.Roles,
		"users":  req.Users,
		"groups": req.Groups,
		"tokens": req.Tokens,
	}
	if req.Propagate != nil {
		details["propagate"] = *req.Propagate
	}
	return details
}

// ---------------------------------------------------------------------------
// Realms (read-only) and the capability probe
// ---------------------------------------------------------------------------

// ListDomains handles GET /clusters/:cluster_id/access/domains.
//
// Read-only: realm create/update/delete needs the Realm.Allocate privilege,
// which Proxmox places in its root privilege tier — no built-in role except
// Administrator carries it.
func (h *AccessHandler) ListDomains(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	domains, err := pxClient.GetAccessDomains(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, accessDomainsForRead(domains))
}

// GetDomain handles GET /clusters/:cluster_id/access/domains/:realm.
func (h *AccessHandler) GetDomain(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	realm, err := accessParam(p.String("realm"), "realm")
	if err != nil {
		return err
	}
	edit, err := pxClient.GetAccessDomainForEdit(c.Context(), realm)
	if err != nil {
		return mapProxmoxError(err)
	}
	// Proxmox's read returns the realm's two-factor setting whole, the Yubico API
	// key with it, and view:access is held by every built-in Viewer. The client
	// reduces it to its type, as Proxmox's own realm list does, and keeps the
	// other options but the key; shape it again.
	// The token and whether a key is set are a writer's: handed to a viewer the
	// token would show when a credential was rotated (the file's digest moves with it).
	canWrite, err := hasClusterPerm(c, "manage", AccessResource, clusterID)
	if err != nil {
		return err
	}
	token := ""
	if canWrite {
		if token, err = readPVEConfigToken(h.encryptionKey, clusterID, pveCfgDomains, realm, edit.Digest); err != nil {
			return err
		}
	}
	return c.JSON(accessDomainViewOf(edit, token, canWrite))
}

// accessDomainForRead is the body of GET .../access/domains/:realm: the realm's
// configuration without its secrets (proxmox.AccessDomainDetail decodes none) and
// with its two-factor setting reduced to a type. The client has already done that
// (proxmox.RealmTFAType); doing it here too keeps the response from resting on
// one layer, and costs nothing, since the reduction is idempotent. Every other
// field is as the client read it.
func accessDomainForRead(d proxmox.AccessDomainDetail) proxmox.AccessDomainDetail {
	d.TFA = proxmox.RealmTFAType(d.TFA)
	return d
}

// accessDomainsForRead is the body of GET .../access/domains, each realm's
// two-factor setting reduced to a type as accessDomainForRead does it.
func accessDomainsForRead(domains []proxmox.AccessDomain) []proxmox.AccessDomain {
	out := make([]proxmox.AccessDomain, len(domains))
	for i, d := range domains {
		d.TFA = proxmox.RealmTFAType(d.TFA)
		out[i] = d
	}
	return out
}

// accessTokenPolicyResponse is the body of GET .../access/token-policy.
type accessTokenPolicyResponse struct {
	// TokenPolicy is null when none is set, and on a Proxmox before
	// pve-cluster 9.1.11, which has none.
	TokenPolicy *proxmox.TokenPolicy `json:"token_policy"`
	// Now is this server's clock, in seconds since the epoch: the dialogs bound
	// and prefill an expiry by it, a lifetime in seconds ten minutes inside the
	// maximum for a clock that differs from the cluster's, by which Proxmox
	// measures it.
	Now int64 `json:"now"`
}

// GetTokenPolicy handles GET /clusters/:cluster_id/access/token-policy: the
// datacenter token policy the token dialogs follow, read on each open as
// Proxmox's own dialog reads it.
func (h *AccessHandler) GetTokenPolicy(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	policy, err := pxClient.GetTokenPolicy(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(accessTokenPolicyResponse{TokenPolicy: policy, Now: time.Now().Unix()})
}

// GetPermissions handles GET /clusters/:cluster_id/access/permissions.
//
// Without userid it reports what Nexara's own cluster credential is allowed to
// do. Proxmox declares this endpoint `user => 'all'`, so it answers even for a
// token that can do nothing else, which makes it a dependable capability probe:
// the UI can disable what will not work instead of surfacing a 403 after a form
// submit. That matters here because two common setups fall short —
// a privilege-separated token has no User.Modify unless explicitly granted,
// and PVEAdmin lacks both Sys.Modify (role management) and Realm.Allocate.
//
// With userid, a user or a full token id, it reports that one's, as Proxmox's
// own Permissions window does, and path narrows either to one ACL path.
func (h *AccessHandler) GetPermissions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	userid, _ := p.OptString("userid")
	path, _ := p.OptString("path")
	perms, err := pxClient.GetPermissionsOf(c.Context(), userid, path)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(perms)
}
