package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// A PBS server's remotes (proxmox-backup src/api2/config/remote.rs). remote.cfg
// holds each remote's password, which PBS never answers: a read carries the
// file's digest, and a write sends it back.

// GetRemote reads one remote, its password left out, and the digest of remote.cfg.
func (c *PBSClient) GetRemote(ctx context.Context, name string) (*PBSRemote, string, error) {
	if err := validatePathSegment("remote name", name); err != nil {
		return nil, "", err
	}
	var remote PBSRemote
	digest, err := c.doWithDigest(ctx, "/config/remote/"+url.PathEscape(name), &remote)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS remote %s: %w", name, err)
	}
	return &remote, digest, nil
}

// CreateRemote adds a remote: form holds name, host, auth-id, password and what
// else is set. The password is scrubbed from an error's text.
func (c *PBSClient) CreateRemote(ctx context.Context, form url.Values) error {
	if err := c.doPost(ctx, "/config/remote", form, nil); err != nil {
		return fmt.Errorf("create PBS remote: %w", err)
	}
	return nil
}

// UpdateRemote changes a remote: form holds what is set, delete the properties to
// clear and the digest of remote.cfg the change was made from.
func (c *PBSClient) UpdateRemote(ctx context.Context, name string, form url.Values) error {
	if err := validatePathSegment("remote name", name); err != nil {
		return err
	}
	if err := c.doPut(ctx, "/config/remote/"+url.PathEscape(name), form, nil); err != nil {
		return fmt.Errorf("update PBS remote %s: %w", name, err)
	}
	return nil
}

// DeleteRemote removes a remote; PBS refuses one a sync job still uses. digest,
// when set, is the digest of remote.cfg the caller read.
func (c *PBSClient) DeleteRemote(ctx context.Context, name, digest string) error {
	if err := validatePathSegment("remote name", name); err != nil {
		return err
	}
	path := "/config/remote/" + url.PathEscape(name)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete PBS remote %s: %w", name, err)
	}
	return nil
}
