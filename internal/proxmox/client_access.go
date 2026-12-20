package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Identifier patterns, taken from the PVE API schema's declared formats so the
// client rejects exactly what pveproxy would reject, and no more.
//
//	pve-userid   name@realm, maxLength 64 (PVE::AccessControl::verify_username)
//	token-subid  ^[A-Za-z][A-Za-z0-9.\-_]+$   (declared inline on the token endpoints)
//	pve-groupid  / pve-roleid   [A-Za-z0-9.\-_]+
//	pve-realm    ^[A-Za-z][A-Za-z0-9.\-_]+$, maxLength 32
var (
	accessRealmPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*$`)
	accessTokenIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]+$`)
	accessNamePattern    = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// RoleAdministrator is Proxmox's built-in superuser role: every privilege the
// cluster defines, including the seven that PVEAdmin lacks
// (Mapping.Modify, Permissions.Modify, Realm.Allocate, Sys.AccessNetwork,
// Sys.Incoming, Sys.Modify, Sys.PowerMgmt). Nexara needs the full set — node
// power actions alone require Sys.PowerMgmt — so this is what onboarding
// grants and what cluster deletion looks for when revoking.
const RoleAdministrator = "Administrator"

// validateUserID guards a caller-supplied PVE user id ("name@realm") that
// becomes one segment of a request path.
//
// Every /access/* identifier gets a validator rather than relying on
// url.PathEscape, for the reason spelled out on validatePathSegment: escaping
// leaves ".." intact, and while pveproxy takes it literally, a normalising
// proxy in front of it resolves it upward onto a different endpoint with
// different permissions. The outbound call carries the cluster's API token, so
// "Proxmox will reject it" is not a defence — the request must never be built
// at all.
func validateUserID(userid string) error {
	if userid == "" {
		return fmt.Errorf("%w: user id is required", ErrInvalidInput)
	}
	if len(userid) > 64 {
		return fmt.Errorf("%w: user id is too long (max 64)", ErrInvalidInput)
	}
	if hasControlChar(userid) {
		return fmt.Errorf("%w: user id must not contain control characters", ErrInvalidInput)
	}
	name, realm, ok := strings.Cut(userid, "@")
	if !ok {
		return fmt.Errorf("%w: user id %q must be in name@realm form", ErrInvalidInput, userid)
	}
	// Cut splits on the FIRST "@", so a second one lands in realm and is
	// caught by accessRealmPattern below.
	if name == "" {
		return fmt.Errorf("%w: user id %q has an empty name", ErrInvalidInput, userid)
	}
	// Proxmox's own rule for the name is [^\s:/]+ (PVE::Auth::Plugin); control
	// characters are refused above.
	if strings.ContainsAny(name, `/\% :`) || name == "." || name == ".." {
		return fmt.Errorf("%w: user id %q has an invalid name", ErrInvalidInput, userid)
	}
	if !accessRealmPattern.MatchString(realm) {
		return fmt.Errorf("%w: user id %q has an invalid realm", ErrInvalidInput, userid)
	}
	return nil
}

// validateTokenID guards a caller-supplied API token name — the part after the
// "!" in "user@realm!tokenname". It is a bare name here, not the full token id.
func validateTokenID(tokenid string) error {
	if tokenid == "" {
		return fmt.Errorf("%w: token name is required", ErrInvalidInput)
	}
	if len(tokenid) > 64 {
		return fmt.Errorf("%w: token name is too long (max 64)", ErrInvalidInput)
	}
	if !accessTokenIDPattern.MatchString(tokenid) {
		return fmt.Errorf("%w: token name %q must start with a letter and contain only letters, digits, dot, dash or underscore", ErrInvalidInput, tokenid)
	}
	return nil
}

// validateFullTokenID guards a complete token id ("user@realm!tokenname").
//
// Used on the one that comes BACK from Proxmox rather than the ones going out:
// the mint response echoes a full-tokenid that becomes an Authorization header,
// a stored column and an audit value, and no other validator sees it.
//
// It splits at the LAST "!", as Proxmox does (pve-access-control, AccessControl.pm
// token_full_regex): a user name may contain "!", a realm and a token name may not.
func validateFullTokenID(full string) error {
	i := strings.LastIndex(full, "!")
	if i < 0 {
		return fmt.Errorf("%w: token id %q must be in user@realm!name form", ErrInvalidInput, full)
	}
	userid, name := full[:i], full[i+1:]
	if err := validateUserID(userid); err != nil {
		return err
	}
	return validateTokenID(name)
}

// validateGroupID guards a caller-supplied PVE group id.
func validateGroupID(groupid string) error {
	return validateAccessName("group id", groupid, 64)
}

// validateRoleID guards a caller-supplied PVE role id.
func validateRoleID(roleid string) error {
	return validateAccessName("role id", roleid, 64)
}

// validateRealm guards a caller-supplied authentication realm id.
func validateRealm(realm string) error {
	if realm == "" {
		return fmt.Errorf("%w: realm is required", ErrInvalidInput)
	}
	if len(realm) > 32 {
		return fmt.Errorf("%w: realm is too long (max 32)", ErrInvalidInput)
	}
	if !accessRealmPattern.MatchString(realm) {
		return fmt.Errorf("%w: realm %q must start with a letter and contain only letters, digits, dot, dash or underscore", ErrInvalidInput, realm)
	}
	return nil
}

func validateAccessName(kind, value string, maxLen int) error {
	if value == "" {
		return fmt.Errorf("%w: %s is required", ErrInvalidInput, kind)
	}
	if len(value) > maxLen {
		return fmt.Errorf("%w: %s is too long (max %d)", ErrInvalidInput, kind, maxLen)
	}
	// "." and ".." pass accessNamePattern because dot is a legal character in a
	// group or role id — PVE's own pve-groupid and pve-roleid formats admit
	// both as whole names, and pveproxy, which takes a dot segment literally
	// (see validatePathSegment), would read them as a group or role of that
	// name. They are rejected outright anyway, escaped or not: a normalising
	// proxy in front of pveproxy resolves "/access/groups/." onto
	// "/access/groups", the collection endpoint rather than the member one, and
	// "/access/groups/.." one level further up, onto "/access". The cost is a
	// group or role literally named "." or "..", which Nexara cannot address.
	if value == "." || value == ".." {
		return fmt.Errorf("%w: %q is not a valid %s", ErrInvalidInput, value, kind)
	}
	if !accessNamePattern.MatchString(value) {
		return fmt.Errorf("%w: %s %q must contain only letters, digits, dot, dash or underscore", ErrInvalidInput, kind, value)
	}
	return nil
}

// validateACLPath guards the ACL path. It travels in the request BODY rather
// than the URL, so traversal is not the concern here — a malformed path is.
// PVE ACL paths are absolute and slash-separated ("/", "/vms/100", "/storage/local").
func validateACLPath(path string) error {
	if path == "" {
		return fmt.Errorf("%w: ACL path is required", ErrInvalidInput)
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("%w: ACL path %q must start with /", ErrInvalidInput, path)
	}
	if len(path) > 256 {
		return fmt.Errorf("%w: ACL path is too long (max 256)", ErrInvalidInput)
	}
	if hasControlChar(path) {
		return fmt.Errorf("%w: ACL path must not contain control characters", ErrInvalidInput)
	}
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("%w: ACL path %q must not contain relative segments", ErrInvalidInput, path)
		}
	}
	return nil
}

// sortAccessList orders a collection by a stable key.
//
// Not cosmetic. Proxmox builds several of these responses by iterating a Perl
// hash — GET /access/users/{userid}/token is literally `keys %$tokens` with no
// sort, where the sibling endpoints do use `sort keys` — and Perl randomises
// hash order per process. The list therefore comes back in a different order on
// almost every request.
//
// In a table with per-row delete buttons that is a hazard, not an annoyance: a
// refetch landing between render and click moves the rows under the pointer, so
// the operator revokes a different credential than the one they aimed at. That
// happened during verification of this feature.
//
// Sorting here rather than in the UI keeps the ordering guarantee in one place
// and gives every API consumer the same stable list.
func sortAccessList[T any](items []T, keyOf func(T) string) {
	sort.SliceStable(items, func(i, j int) bool { return keyOf(items[i]) < keyOf(items[j]) })
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

// GetAccessUsers lists the cluster's PVE users. full=1 is what makes PVE
// include each user's groups and tokens; without it both are absent.
func (c *Client) GetAccessUsers(ctx context.Context) ([]AccessUser, error) {
	var users []AccessUser
	if err := c.do(ctx, "/access/users?full=1", &users); err != nil {
		return nil, fmt.Errorf("get access users: %w", err)
	}
	for i := range users {
		for j := range users[i].Tokens {
			users[i].Tokens[j].UserID = users[i].UserID
		}
	}
	sortAccessList(users, func(u AccessUser) string { return u.UserID })
	return users, nil
}

// GetAccessUser returns a single PVE user.
//
// The result type differs from the one GetAccessUsers returns: this endpoint
// sends groups as an array where the index sends a comma-separated string. See
// AccessUserDetail.
func (c *Client) GetAccessUser(ctx context.Context, userid string) (*AccessUserDetail, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	var user AccessUserDetail
	if err := c.do(ctx, "/access/users/"+url.PathEscape(userid), &user); err != nil {
		return nil, fmt.Errorf("get access user %s: %w", userid, err)
	}
	// The detail endpoint omits userid from its body; restore it so callers
	// can identify the user they just fetched.
	user.UserID = userid
	return &user, nil
}

// CreateAccessUser creates a PVE user.
func (c *Client) CreateAccessUser(ctx context.Context, params CreateAccessUserParams) error {
	if err := validateUserID(params.UserID); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("userid", params.UserID)
	setAccessUserFields(form, params.AccessUserFields)
	if params.Password != "" {
		form.Set("password", params.Password)
	}
	if err := c.doPost(ctx, "/access/users", form, nil); err != nil {
		return fmt.Errorf("create access user %s: %w", params.UserID, err)
	}
	return nil
}

// UpdateAccessUser updates a PVE user.
func (c *Client) UpdateAccessUser(ctx context.Context, userid string, params UpdateAccessUserParams) error {
	if err := validateUserID(userid); err != nil {
		return err
	}
	form := url.Values{}
	setAccessUserFields(form, params.AccessUserFields)
	if params.Append {
		form.Set("append", "1")
	}
	if err := c.doPut(ctx, "/access/users/"+url.PathEscape(userid), form, nil); err != nil {
		return fmt.Errorf("update access user %s: %w", userid, err)
	}
	return nil
}

// DeleteAccessUser removes a PVE user and, with it, every token it owns.
func (c *Client) DeleteAccessUser(ctx context.Context, userid string) error {
	if err := validateUserID(userid); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/access/users/"+url.PathEscape(userid), nil); err != nil {
		return fmt.Errorf("delete access user %s: %w", userid, err)
	}
	return nil
}

// setAccessUserFields writes the fields shared by user create and update.
// Pointer fields are tri-state: nil omits the key entirely (leave unchanged),
// a set pointer writes it — including an empty string, which clears it.
func setAccessUserFields(form url.Values, f AccessUserFields) {
	if f.Comment != nil {
		form.Set("comment", *f.Comment)
	}
	if f.Email != nil {
		form.Set("email", *f.Email)
	}
	if f.FirstName != nil {
		form.Set("firstname", *f.FirstName)
	}
	if f.LastName != nil {
		form.Set("lastname", *f.LastName)
	}
	if f.Groups != nil {
		form.Set("groups", *f.Groups)
	}
	if f.Keys != nil {
		form.Set("keys", *f.Keys)
	}
	if f.Enable != nil {
		form.Set("enable", boolToPVE(*f.Enable))
	}
	if f.Expire != nil {
		form.Set("expire", strconv.FormatInt(*f.Expire, 10))
	}
}

// boolToPVE renders a Go bool the way Proxmox expects it in a form body.
func boolToPVE(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// ---------------------------------------------------------------------------
// API tokens
// ---------------------------------------------------------------------------

// GetAccessUserTokens lists the API tokens owned by a user.
func (c *Client) GetAccessUserTokens(ctx context.Context, userid string) ([]AccessToken, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	var tokens []AccessToken
	path := "/access/users/" + url.PathEscape(userid) + "/token"
	if err := c.do(ctx, path, &tokens); err != nil {
		return nil, fmt.Errorf("get tokens for %s: %w", userid, err)
	}
	for i := range tokens {
		tokens[i].UserID = userid
	}
	sortAccessList(tokens, func(t AccessToken) string { return t.TokenID })
	return tokens, nil
}

// GetAccessUserToken returns one API token's metadata. The secret is not
// included — Proxmox returns it only once, at creation.
func (c *Client) GetAccessUserToken(ctx context.Context, userid, tokenid string) (*AccessToken, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	if err := validateTokenID(tokenid); err != nil {
		return nil, err
	}
	var token AccessToken
	path := "/access/users/" + url.PathEscape(userid) + "/token/" + url.PathEscape(tokenid)
	if err := c.do(ctx, path, &token); err != nil {
		return nil, fmt.Errorf("get token %s!%s: %w", userid, tokenid, err)
	}
	token.UserID = userid
	token.TokenID = tokenid
	return &token, nil
}

// GetOwnToken returns the metadata of the API token this client authenticates
// with, its expiry among them, split at the LAST "!" as validateFullTokenID
// does. A token is never its user's "self" to Proxmox (User.pm read_token,
// RPCEnvironment.pm userid-param), so reading its own entry takes User.Modify
// over that user, and a narrower token gets ErrForbidden.
func (c *Client) GetOwnToken(ctx context.Context) (*AccessToken, error) {
	i := strings.LastIndex(c.tokenID, "!")
	if i < 0 {
		return nil, fmt.Errorf("%w: the client authenticates with no API token", ErrInvalidInput)
	}
	return c.GetAccessUserToken(ctx, c.tokenID[:i], c.tokenID[i+1:])
}

// CreateAccessUserToken mints a new API token.
//
// The returned Value is the token secret and Proxmox will never show it again —
// there is no read-back endpoint. Callers must either hand it to the operator
// once or store it encrypted; it must never reach a log or an audit row.
//
// This deliberately returns a struct rather than (string, error): a bare
// (string, error) on *Client is what TestGuard_UPIDMethodListInSync watches for,
// and the guard is right that such a signature reads as a task UPID.
func (c *Client) CreateAccessUserToken(ctx context.Context, userid, tokenid string, params CreateAccessTokenParams) (*AccessTokenCreated, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	if err := validateTokenID(tokenid); err != nil {
		return nil, err
	}
	form := url.Values{}
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	if params.Expire != nil {
		form.Set("expire", strconv.FormatInt(*params.Expire, 10))
	}
	if params.PrivSep != nil {
		form.Set("privsep", boolToPVE(*params.PrivSep))
	}

	var created AccessTokenCreated
	path := "/access/users/" + url.PathEscape(userid) + "/token/" + url.PathEscape(tokenid)
	if err := c.doPost(ctx, path, form, &created); err != nil {
		return nil, fmt.Errorf("create token %s!%s: %w", userid, tokenid, err)
	}
	return &created, nil
}

// UpdateAccessUserToken updates a token's metadata. When params.Regenerate is
// set, the response carries a fresh secret and the previous one stops working
// immediately — same one-shot handling as CreateAccessUserToken.
//
// Proxmox answers with the token as stored, FLAT (User.pm update_token_info
// returns {%$token}), and adds value and full-tokenid only when it regenerated
// the secret; the create answer nests the same fields under info. It is
// returned in the create's shape, so a caller reads both the same way, and
// Value is empty unless the secret was regenerated.
func (c *Client) UpdateAccessUserToken(ctx context.Context, userid, tokenid string, params UpdateAccessTokenParams) (*AccessTokenCreated, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	if err := validateTokenID(tokenid); err != nil {
		return nil, err
	}
	form := url.Values{}
	if params.Comment != nil {
		form.Set("comment", *params.Comment)
	}
	if params.Expire != nil {
		form.Set("expire", strconv.FormatInt(*params.Expire, 10))
	}
	if params.PrivSep != nil {
		form.Set("privsep", boolToPVE(*params.PrivSep))
	}
	if params.Regenerate {
		form.Set("regenerate", "1")
	}

	var flat struct {
		FullTokenID string   `json:"full-tokenid"`
		Value       string   `json:"value"`
		Comment     string   `json:"comment"`
		Expire      FlexInt  `json:"expire"`
		PrivSep     FlexBool `json:"privsep"`
	}
	path := "/access/users/" + url.PathEscape(userid) + "/token/" + url.PathEscape(tokenid)
	if err := c.doPut(ctx, path, form, &flat); err != nil {
		return nil, fmt.Errorf("update token %s!%s: %w", userid, tokenid, err)
	}
	return &AccessTokenCreated{
		FullTokenID: flat.FullTokenID,
		Value:       flat.Value,
		Info:        AccessTokenInfo{Comment: flat.Comment, Expire: flat.Expire, PrivSep: flat.PrivSep},
	}, nil
}

// DeleteAccessUserToken revokes an API token.
func (c *Client) DeleteAccessUserToken(ctx context.Context, userid, tokenid string) error {
	if err := validateUserID(userid); err != nil {
		return err
	}
	if err := validateTokenID(tokenid); err != nil {
		return err
	}
	path := "/access/users/" + url.PathEscape(userid) + "/token/" + url.PathEscape(tokenid)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete token %s!%s: %w", userid, tokenid, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Groups
// ---------------------------------------------------------------------------

// GetAccessGroups lists the cluster's PVE groups.
func (c *Client) GetAccessGroups(ctx context.Context) ([]AccessGroup, error) {
	var groups []AccessGroup
	if err := c.do(ctx, "/access/groups", &groups); err != nil {
		return nil, fmt.Errorf("get access groups: %w", err)
	}
	sortAccessList(groups, func(g AccessGroup) string { return g.GroupID })
	return groups, nil
}

// GetAccessGroup returns one group, including its member list.
func (c *Client) GetAccessGroup(ctx context.Context, groupid string) (*AccessGroupDetail, error) {
	if err := validateGroupID(groupid); err != nil {
		return nil, err
	}
	var group AccessGroupDetail
	if err := c.do(ctx, "/access/groups/"+url.PathEscape(groupid), &group); err != nil {
		return nil, fmt.Errorf("get access group %s: %w", groupid, err)
	}
	group.GroupID = groupid
	return &group, nil
}

// CreateAccessGroup creates a PVE group.
func (c *Client) CreateAccessGroup(ctx context.Context, groupid, comment string) error {
	if err := validateGroupID(groupid); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("groupid", groupid)
	if comment != "" {
		form.Set("comment", comment)
	}
	if err := c.doPost(ctx, "/access/groups", form, nil); err != nil {
		return fmt.Errorf("create access group %s: %w", groupid, err)
	}
	return nil
}

// UpdateAccessGroup updates a group. A nil Comment leaves the existing one
// alone; an empty non-nil Comment clears it.
func (c *Client) UpdateAccessGroup(ctx context.Context, groupid string, params UpdateAccessGroupParams) error {
	if err := validateGroupID(groupid); err != nil {
		return err
	}
	form := url.Values{}
	if params.Comment != nil {
		form.Set("comment", *params.Comment)
	}
	if err := c.doPut(ctx, "/access/groups/"+url.PathEscape(groupid), form, nil); err != nil {
		return fmt.Errorf("update access group %s: %w", groupid, err)
	}
	return nil
}

// DeleteAccessGroup removes a PVE group.
func (c *Client) DeleteAccessGroup(ctx context.Context, groupid string) error {
	if err := validateGroupID(groupid); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/access/groups/"+url.PathEscape(groupid), nil); err != nil {
		return fmt.Errorf("delete access group %s: %w", groupid, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Roles
// ---------------------------------------------------------------------------

// GetAccessRoles lists the cluster's roles and their privileges.
//
// The built-in "Administrator" role is defined by Proxmox as the complete set
// of valid privileges, so its Privs field doubles as an authoritative, version-
// current privilege catalogue for a role editor — no hardcoded list needed.
func (c *Client) GetAccessRoles(ctx context.Context) ([]AccessRole, error) {
	var roles []AccessRole
	if err := c.do(ctx, "/access/roles", &roles); err != nil {
		return nil, fmt.Errorf("get access roles: %w", err)
	}
	sortAccessList(roles, func(r AccessRole) string { return r.RoleID })
	return roles, nil
}

// GetAccessRole returns one role's privilege map.
func (c *Client) GetAccessRole(ctx context.Context, roleid string) (map[string]FlexBool, error) {
	if err := validateRoleID(roleid); err != nil {
		return nil, err
	}
	privs := map[string]FlexBool{}
	if err := c.do(ctx, "/access/roles/"+url.PathEscape(roleid), &privs); err != nil {
		return nil, fmt.Errorf("get access role %s: %w", roleid, err)
	}
	return privs, nil
}

// CreateAccessRole creates a custom role. privs is a comma-separated
// privilege list, e.g. "VM.Audit,VM.PowerMgmt".
func (c *Client) CreateAccessRole(ctx context.Context, roleid, privs string) error {
	if err := validateRoleID(roleid); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("roleid", roleid)
	if privs != "" {
		form.Set("privs", privs)
	}
	if err := c.doPost(ctx, "/access/roles", form, nil); err != nil {
		return fmt.Errorf("create access role %s: %w", roleid, err)
	}
	return nil
}

// UpdateAccessRole replaces a role's privilege list, or appends to it when
// params.Append is set.
//
// A nil Privs is rejected rather than sent as empty: an empty privs value
// strips every privilege from the role, so treating "field omitted" as "remove
// everything" would let a malformed request silently disarm a role that guards
// real resources. An explicit "" still clears it.
func (c *Client) UpdateAccessRole(ctx context.Context, roleid string, params UpdateAccessRoleParams) error {
	if err := validateRoleID(roleid); err != nil {
		return err
	}
	if params.Privs == nil {
		return fmt.Errorf("%w: privs is required (send an empty string to clear the role's privileges)", ErrInvalidInput)
	}
	form := url.Values{}
	form.Set("privs", *params.Privs)
	if params.Append {
		form.Set("append", "1")
	}
	if err := c.doPut(ctx, "/access/roles/"+url.PathEscape(roleid), form, nil); err != nil {
		return fmt.Errorf("update access role %s: %w", roleid, err)
	}
	return nil
}

// DeleteAccessRole removes a custom role.
func (c *Client) DeleteAccessRole(ctx context.Context, roleid string) error {
	if err := validateRoleID(roleid); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/access/roles/"+url.PathEscape(roleid), nil); err != nil {
		return fmt.Errorf("delete access role %s: %w", roleid, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// ACL
// ---------------------------------------------------------------------------

// GetAccessACL lists the cluster's access control entries.
func (c *Client) GetAccessACL(ctx context.Context) ([]AccessACLEntry, error) {
	var entries []AccessACLEntry
	if err := c.do(ctx, "/access/acl", &entries); err != nil {
		return nil, fmt.Errorf("get access acl: %w", err)
	}
	sortAccessList(entries, func(e AccessACLEntry) string {
		return e.Path + "\x00" + e.Type + "\x00" + e.UGID + "\x00" + e.RoleID
	})
	return entries, nil
}

// UpdateAccessACL grants or revokes roles on a path. Proxmox uses one endpoint
// for both: params.Delete flips it from grant to revoke.
func (c *Client) UpdateAccessACL(ctx context.Context, params UpdateAccessACLParams) error {
	if err := validateACLPath(params.Path); err != nil {
		return err
	}
	if params.Roles == "" {
		return fmt.Errorf("%w: at least one role is required", ErrInvalidInput)
	}
	if params.Users == "" && params.Groups == "" && params.Tokens == "" {
		return fmt.Errorf("%w: an ACL update needs at least one user, group or token", ErrInvalidInput)
	}

	form := url.Values{}
	form.Set("path", params.Path)
	form.Set("roles", params.Roles)
	if params.Users != "" {
		form.Set("users", params.Users)
	}
	if params.Groups != "" {
		form.Set("groups", params.Groups)
	}
	if params.Tokens != "" {
		form.Set("tokens", params.Tokens)
	}
	if params.Propagate != nil {
		form.Set("propagate", boolToPVE(*params.Propagate))
	}
	if params.Delete {
		form.Set("delete", "1")
	}

	if err := c.doPut(ctx, "/access/acl", form, nil); err != nil {
		verb := "grant"
		if params.Delete {
			verb = "revoke"
		}
		return fmt.Errorf("%s acl on %s: %w", verb, params.Path, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Realms (read-only) and effective permissions
// ---------------------------------------------------------------------------

// GetAccessDomains lists the cluster's authentication realms, each with its TFA
// reduced by RealmTFAType.
//
// Read-only by design: realm create/update/delete requires the Realm.Allocate
// privilege, which sits in Proxmox's root privilege tier and is carried by no
// built-in role except Administrator.
func (c *Client) GetAccessDomains(ctx context.Context) ([]AccessDomain, error) {
	var domains []AccessDomain
	if err := c.do(ctx, "/access/domains", &domains); err != nil {
		return nil, fmt.Errorf("get access domains: %w", err)
	}
	// Proxmox's list already sends the type alone. Reducing it here keeps that
	// from being something a caller has to trust.
	for i := range domains {
		domains[i].TFA = RealmTFAType(domains[i].TFA)
	}
	sortAccessList(domains, func(d AccessDomain) string { return d.Realm })
	return domains, nil
}

// GetAccessDomain returns one realm's configuration, as far as AccessDomainDetail
// decodes it, with TFA reduced by RealmTFAType and the rest of the two-factor
// setting parsed by realmTFAOptions.
//
// Proxmox's read returns the realm's section as stored, and domains.cfg holds
// secrets: an OIDC realm's client-key, and the Yubico API key inside a tfa. That
// is why AccessDomainDetail decodes only the keys it lists, and why the tfa string
// is taken apart here, so that it never leaves the client whole. An LDAP/AD bind
// password is not in the realm's config: Proxmox keeps it under
// /etc/pve/priv/realm.
func (c *Client) GetAccessDomain(ctx context.Context, realm string) (*AccessDomainDetail, error) {
	if err := validateRealm(realm); err != nil {
		return nil, err
	}
	var domain AccessDomainDetail
	if err := c.do(ctx, "/access/domains/"+url.PathEscape(realm), &domain); err != nil {
		return nil, fmt.Errorf("get access domain %s: %w", realm, err)
	}
	domain.Realm = realm
	domain.TFAOptions = realmTFAOptions(domain.TFA)
	domain.TFA = RealmTFAType(domain.TFA)
	return &domain, nil
}

// realmTFAOptions returns a realm's stored tfa as RealmTFAOptions, or nil when it
// sets none or does not parse as pve-common's parse_property_string parses it
// over $tfa_format (pve-access-control Auth/Plugin.pm): parts split on commas, a
// blank one skipped, each key=value with a value and a key given once, every key
// one of $tfa_format's six, type present and yubico or oath, digits an integer
// from 6 to 8 and step one of 10 or more. Proxmox's read drops a tfa it cannot
// parse, since an invalid value can still hold the key (API2/Domains.pm read).
// The key is passed over and never kept.
func realmTFAOptions(tfa string) *RealmTFAOptions {
	parts := map[string]string{}
	for part := range strings.SplitSeq(tfa, ",") {
		if strings.Trim(part, " \t\n\r\f\v") == "" {
			continue
		}
		key, value, ok := strings.Cut(part, "=")
		if !ok || key == "" || value == "" || strings.Contains(part, "\n") {
			return nil
		}
		if _, dup := parts[key]; dup {
			return nil
		}
		parts[key] = value
	}
	var opts RealmTFAOptions
	for key, value := range parts {
		switch key {
		case "type":
			if realmTFAKnown(value) == "" {
				return nil
			}
		case "key":
		case "id":
			opts.ID = value
		case "url":
			opts.URL = value
		case "digits", "step":
			n, err := strconv.Atoi(value)
			if err != nil || key == "digits" && (n < 6 || n > 8) || key == "step" && n < 10 {
				return nil
			}
			if key == "digits" {
				opts.Digits = &n
			} else {
				opts.Step = &n
			}
		default:
			return nil
		}
	}
	if _, typed := parts["type"]; !typed || opts == (RealmTFAOptions{}) {
		return nil
	}
	return &opts
}

// GetRealmSyncAttributes returns an LDAP or AD realm's sync_attributes, the
// mappings it adds onto the user fields a sync writes (pve-access-control
// Auth/LDAP.pm get_users), and nothing else of its configuration, which holds
// secrets (GetAccessDomain).
func (c *Client) GetRealmSyncAttributes(ctx context.Context, realm string) (string, error) {
	if err := validateRealm(realm); err != nil {
		return "", err
	}
	var domain struct {
		SyncAttributes string `json:"sync_attributes"`
	}
	if err := c.do(ctx, "/access/domains/"+url.PathEscape(realm), &domain); err != nil {
		return "", fmt.Errorf("get access domain %s: %w", realm, err)
	}
	return domain.SyncAttributes, nil
}

// realmTFATypes are the two-factor types Proxmox has: the enum of the type key
// in $tfa_format (pve-access-control, src/PVE/Auth/Plugin.pm). It is an
// allowlist by design: a type Proxmox adds later reads as "" in both realm reads
// until it is added here.
var realmTFATypes = []string{"yubico", "oath"}

// RealmTFAType reduces a realm's two-factor setting to its type, "yubico" or
// "oath", or "" when there is none.
//
// Proxmox stores the setting as a property string,
// type=yubico,id=<API ID>,key=<API key>,url=<API URL>, and GET
// /access/domains/{realm} returns it whole, the Yubico API key, an HMAC secret,
// included. Its realm list, which anyone may read, sends the type alone (the
// index in API2/Domains.pm keeps only what parse_tfa_config gives as its type),
// and this does the same.
//
// The type is the value of the first type= part. Proxmox checks tfa against
// $tfa_format when it is written and again when domains.cfg is loaded, and drops
// a value that fails (SectionConfig.pm), so every string it returns has exactly
// one part that starts with type=, and that part is the type key: a part's key is
// what precedes its first =, so an id, key or url that merely holds type= is not
// one. A bare type, as the list sends it, is returned as it is, which makes this
// idempotent. The result is picked from realmTFATypes and never cut out of tfa, so
// it can be nothing but a type.
func RealmTFAType(tfa string) string {
	if known := realmTFAKnown(tfa); known != "" {
		return known
	}
	for part := range strings.SplitSeq(tfa, ",") {
		if value, ok := strings.CutPrefix(part, "type="); ok {
			return realmTFAKnown(value)
		}
	}
	return ""
}

// realmTFAKnown returns the element of realmTFATypes that s equals, or "".
func realmTFAKnown(s string) string {
	for _, known := range realmTFATypes {
		if s == known {
			return known
		}
	}
	return ""
}

// GetTokenPolicy returns the datacenter token policy, or nil when none is set
// (and on a Proxmox before pve-cluster 9.1.11, which has none). Proxmox returns
// the option to any caller, whatever it may otherwise read (API2/Cluster.pm
// get_options).
func (c *Client) GetTokenPolicy(ctx context.Context) (*TokenPolicy, error) {
	policy, err := getTokenPolicy(ctx, c.apiClient)
	if err != nil {
		return nil, fmt.Errorf("get token policy: %w", err)
	}
	return policy, nil
}

// GetEffectivePermissions returns the privilege map for the credential this
// client authenticates with: path -> privilege -> propagate.
//
// The underlying endpoint is declared `user => 'all'` in Proxmox, so it answers
// for any authenticated caller regardless of what that caller can otherwise do.
// That makes it a reliable capability probe: the UI can disable what Nexara's
// token cannot perform instead of surfacing a bare 403 after a form submit.
func (c *Client) GetEffectivePermissions(ctx context.Context) (AccessPermissions, error) {
	return c.GetPermissionsOf(ctx, "", "")
}

// GetPermissionsOf returns the effective permissions of userid, a user id or a
// full token id, or of this client's own credential when it is empty, and only
// those on path when that is set (API2/AccessControl.pm permissions). Proxmox
// answers for any other id only to a caller with Sys.Audit on /access.
func (c *Client) GetPermissionsOf(ctx context.Context, userid, path string) (AccessPermissions, error) {
	query := url.Values{}
	if userid != "" {
		if err := validateUserOrTokenID(userid); err != nil {
			return nil, err
		}
		query.Set("userid", userid)
	}
	if path != "" {
		if err := validateACLPath(path); err != nil {
			return nil, err
		}
		query.Set("path", path)
	}
	target := "/access/permissions"
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	perms := AccessPermissions{}
	if err := c.do(ctx, target, &perms); err != nil {
		return nil, fmt.Errorf("get effective permissions: %w", err)
	}
	return perms, nil
}

// validateUserOrTokenID guards a user id or a full token id
// ("user@realm!tokenname"), as Proxmox's userid_or_token_regex takes either: a
// token id when what follows the last "!" is a token name, and a user id
// otherwise, since a user name may hold a "!" itself.
func validateUserOrTokenID(id string) error {
	if validateFullTokenID(id) == nil {
		return nil
	}
	return validateUserID(id)
}
