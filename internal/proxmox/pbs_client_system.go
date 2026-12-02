package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// The server's own system configuration: its node options and notes
// (src/api2/node/config.rs), DNS, time and network interfaces. PBS names the
// node "localhost" in every path.

// GetNodeConfig reads node.cfg and the file's digest, which PBS answers beside
// the data. The file can hold credentials (http-proxy, the notes), so a caller
// hands out a save token for the digest, never the digest itself.
func (c *PBSClient) GetNodeConfig(ctx context.Context) (*PBSNodeConfig, string, error) {
	var cfg PBSNodeConfig
	digest, err := c.doWithDigest(ctx, "/nodes/localhost/config", &cfg)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS node config: %w", err)
	}
	return &cfg, digest, nil
}

// UpdateNodeConfig changes node.cfg: form holds the keys to set, those to clear
// as delete, and the digest of the read the change was made from. PBS merges it
// into the file (Sys.Modify on /system).
func (c *PBSClient) UpdateNodeConfig(ctx context.Context, form url.Values) error {
	if err := c.doPut(ctx, "/nodes/localhost/config", form, nil); err != nil {
		return fmt.Errorf("update PBS node config: %w", err)
	}
	return nil
}
