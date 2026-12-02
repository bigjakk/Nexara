package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// The access control calls of a PBS client (proxmox-backup src/api2/access).

// validatePBSUserID refuses a user id that cannot be one path segment: the API
// layer percent-decodes it, so "%2e%2e" or "a%2Fb" arrive here as what they
// mean. A user id is "name@realm", which also rules out "." and "..".
func validatePBSUserID(userid string) error {
	if err := validatePathSegment("user id", userid); err != nil {
		return err
	}
	if !strings.Contains(userid, "@") {
		return fmt.Errorf("%w: %q is not a user id (name@realm)", ErrInvalidInput, userid)
	}
	return nil
}

// ListUsers lists the users the token may audit (only its own user without
// Sys.Audit on /access/users), with each one's tokens when includeTokens is
// set, and the digest of user.cfg.
func (c *PBSClient) ListUsers(ctx context.Context, includeTokens bool) ([]PBSUser, string, error) {
	path := "/access/users"
	if includeTokens {
		path += "?" + url.Values{"include_tokens": {"1"}}.Encode()
	}
	var users []PBSUser
	digest, err := c.doWithDigest(ctx, path, &users)
	if err != nil {
		return nil, "", fmt.Errorf("list PBS users: %w", err)
	}
	return users, digest, nil
}

// GetUser reads one user and the digest of user.cfg, which a change sends back.
func (c *PBSClient) GetUser(ctx context.Context, userid string) (*PBSUser, string, error) {
	if err := validatePBSUserID(userid); err != nil {
		return nil, "", err
	}
	var user PBSUser
	digest, err := c.doWithDigest(ctx, "/access/users/"+url.PathEscape(userid), &user)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS user %s: %w", userid, err)
	}
	user.Digest = digest
	return &user, digest, nil
}

// CreateUser adds a user: form holds userid, and what is set of password,
// comment, email, enable, expire, firstname and lastname. PBS saves the user
// before it sets the password, so a refused password leaves the user created.
func (c *PBSClient) CreateUser(ctx context.Context, form url.Values) error {
	if err := c.doPost(ctx, "/access/users", form, nil); err != nil {
		return fmt.Errorf("create PBS user %s: %w", form.Get("userid"), err)
	}
	return nil
}

// UpdateUser changes a user: form holds what to set, the properties to clear as
// delete, and the digest of the read the change was made from.
func (c *PBSClient) UpdateUser(ctx context.Context, userid string, form url.Values) error {
	if err := validatePBSUserID(userid); err != nil {
		return err
	}
	if err := c.doPut(ctx, "/access/users/"+url.PathEscape(userid), form, nil); err != nil {
		return fmt.Errorf("update PBS user %s: %w", userid, err)
	}
	return nil
}

// DeleteUser removes a user with its tokens and ACL entries; digest, when set,
// is that of the read the removal was decided from.
func (c *PBSClient) DeleteUser(ctx context.Context, userid, digest string) error {
	if err := validatePBSUserID(userid); err != nil {
		return err
	}
	path := "/access/users/" + url.PathEscape(userid)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete PBS user %s: %w", userid, err)
	}
	return nil
}

// UnlockUserTFA clears a user's second-factor lock-out and reports whether the
// user was locked.
func (c *PBSClient) UnlockUserTFA(ctx context.Context, userid string) (bool, error) {
	if err := validatePBSUserID(userid); err != nil {
		return false, err
	}
	var was bool
	if err := c.doPut(ctx, "/access/users/"+url.PathEscape(userid)+"/unlock-tfa", nil, &was); err != nil {
		return false, fmt.Errorf("unlock TFA of PBS user %s: %w", userid, err)
	}
	return was, nil
}

// ListRealms lists the realms users can belong to.
func (c *PBSClient) ListRealms(ctx context.Context) ([]PBSRealm, error) {
	var realms []PBSRealm
	if err := c.do(ctx, "/access/domains", &realms); err != nil {
		return nil, fmt.Errorf("list PBS realms: %w", err)
	}
	return realms, nil
}
