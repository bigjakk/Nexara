package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// validateTFAEntryID guards a second factor's id, which becomes a path segment
// of GET /access/tfa/{userid}/{id}. PathEscape leaves "." and ".." alone, so
// they are refused by name, as validateAccessName does.
func validateTFAEntryID(id string) error {
	if id == "" {
		return fmt.Errorf("%w: second factor id is required", ErrInvalidInput)
	}
	if len(id) > 128 || hasControlChar(id) || strings.ContainsAny(id, `/\%`) || id == "." || id == ".." {
		return fmt.Errorf("%w: second factor id %q is invalid", ErrInvalidInput, id)
	}
	return nil
}

// ListAccessTFA lists every user's second factors the token may see (GET
// /access/tfa). Proxmox answers with all of them to a caller holding User.Modify
// or Sys.Audit on /access/groups, and otherwise with the caller's own and those
// of the members of the groups it holds one of them on.
func (c *Client) ListAccessTFA(ctx context.Context) ([]AccessUserTFA, error) {
	var out []AccessUserTFA
	if err := c.do(ctx, "/access/tfa", &out); err != nil {
		return nil, fmt.Errorf("list second factors: %w", err)
	}
	sortAccessList(out, func(u AccessUserTFA) string { return u.UserID })
	for i := range out {
		if out[i].Entries == nil {
			out[i].Entries = []AccessTFAEntry{}
		}
	}
	return out, nil
}

// ListAccessUserTFA lists one user's second factors (GET /access/tfa/{userid}).
func (c *Client) ListAccessUserTFA(ctx context.Context, userid string) ([]AccessTFAEntry, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	var out []AccessTFAEntry
	if err := c.do(ctx, "/access/tfa/"+url.PathEscape(userid), &out); err != nil {
		return nil, fmt.Errorf("list second factors of %s: %w", userid, err)
	}
	if out == nil {
		out = []AccessTFAEntry{}
	}
	return out, nil
}

// GetAccessTFAEntry reads one second factor (GET /access/tfa/{userid}/{id}).
func (c *Client) GetAccessTFAEntry(ctx context.Context, userid, id string) (*AccessTFAEntry, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	if err := validateTFAEntryID(id); err != nil {
		return nil, err
	}
	var out AccessTFAEntry
	if err := c.do(ctx, "/access/tfa/"+url.PathEscape(userid)+"/"+url.PathEscape(id), &out); err != nil {
		return nil, fmt.Errorf("get second factor %s of %s: %w", id, userid, err)
	}
	return &out, nil
}

// GetAccessUserTFATypes reads the second-factor types of a user and of its
// realm (GET /access/users/{userid}/tfa). multiple=1 makes Proxmox list every
// configured type rather than the one that signs the user in.
func (c *Client) GetAccessUserTFATypes(ctx context.Context, userid string) (*AccessUserTFATypes, error) {
	if err := validateUserID(userid); err != nil {
		return nil, err
	}
	var out AccessUserTFATypes
	if err := c.do(ctx, "/access/users/"+url.PathEscape(userid)+"/tfa?multiple=1", &out); err != nil {
		return nil, fmt.Errorf("get second factor types of %s: %w", userid, err)
	}
	return &out, nil
}

// UnlockAccessUserTFA lifts a user's second-factor lock (PUT
// /access/users/{userid}/unlock-tfa) and reports whether it was locked.
func (c *Client) UnlockAccessUserTFA(ctx context.Context, userid string) (bool, error) {
	if err := validateUserID(userid); err != nil {
		return false, err
	}
	var wasLocked FlexBool
	if err := c.doPut(ctx, "/access/users/"+url.PathEscape(userid)+"/unlock-tfa", nil, &wasLocked); err != nil {
		return false, fmt.Errorf("unlock second factors of %s: %w", userid, err)
	}
	return bool(wasLocked), nil
}
