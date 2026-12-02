package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// ListPermissions reads the privileges of an auth id, or of the token itself
// when authID is empty, on one ACL path, or on every path holding an ACL when
// path is empty (proxmox-backup src/api2/access/mod.rs list_permissions).
//
// PBS answers its own privileges to anybody; another auth id's it answers only
// to a caller with Sys.Audit on /access. A path on which the caller holds
// nothing is left out of the map, so "held" is "present".
func (c *PBSClient) ListPermissions(ctx context.Context, authID, path string) (PBSPermissions, error) {
	q := url.Values{}
	if authID != "" {
		q.Set("auth-id", authID)
	}
	if path != "" {
		q.Set("path", path)
	}
	target := "/access/permissions"
	if enc := q.Encode(); enc != "" {
		target += "?" + enc
	}
	var out PBSPermissions
	if err := c.do(ctx, target, &out); err != nil {
		return nil, fmt.Errorf("list PBS permissions: %w", err)
	}
	return out, nil
}
