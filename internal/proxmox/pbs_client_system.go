package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strings"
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

// GetDNS reads the server's resolvers and the digest of /etc/resolv.conf, which
// holds no secret, so the raw digest goes back with the write (Sys.Audit on
// /system/network/dns).
func (c *PBSClient) GetDNS(ctx context.Context) (*PBSDNSConfig, string, error) {
	var cfg PBSDNSConfig
	digest, err := c.doWithDigest(ctx, "/nodes/localhost/dns", &cfg)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS DNS settings: %w", err)
	}
	if cfg.Digest != "" {
		digest = cfg.Digest
	}
	cfg.Digest = ""
	return &cfg, digest, nil
}

// UpdateDNS changes the resolvers: form holds the values to set, those to clear
// as delete, and the digest of the read the change was made from.
func (c *PBSClient) UpdateDNS(ctx context.Context, form url.Values) error {
	if err := c.doPut(ctx, "/nodes/localhost/dns", form, nil); err != nil {
		return fmt.Errorf("update PBS DNS settings: %w", err)
	}
	return nil
}

// GetTime reads the server's clock and time zone, which PBS answers to anybody.
// From PBS 4.2.3 the zone comes from timedatectl and may end in a newline.
func (c *PBSClient) GetTime(ctx context.Context) (*PBSTime, error) {
	var t PBSTime
	if err := c.do(ctx, "/nodes/localhost/time", &t); err != nil {
		return nil, fmt.Errorf("get PBS time: %w", err)
	}
	t.Timezone = strings.TrimSpace(t.Timezone)
	return &t, nil
}

// SetTimezone sets the server's time zone (Sys.Modify on /system/time).
func (c *PBSClient) SetTimezone(ctx context.Context, timezone string) error {
	if timezone == "" {
		return fmt.Errorf("time zone is required")
	}
	if err := c.doPut(ctx, "/nodes/localhost/time", url.Values{"timezone": {timezone}}, nil); err != nil {
		return fmt.Errorf("set PBS time zone: %w", err)
	}
	return nil
}

// GetWebAuthnConfig reads the server's WebAuthn settings, which PBS answers to
// anybody (src/api2/config/access/tfa.rs). Unconfigured, PBS answers null and
// this returns the empty config.
func (c *PBSClient) GetWebAuthnConfig(ctx context.Context) (*PBSWebAuthnConfig, error) {
	var cfg PBSWebAuthnConfig
	if err := c.do(ctx, "/config/access/tfa/webauthn", &cfg); err != nil {
		return nil, fmt.Errorf("get PBS WebAuthn settings: %w", err)
	}
	return &cfg, nil
}
