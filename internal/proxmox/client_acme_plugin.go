package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetACMEPluginForEdit reads one plugin for an edit screen and for the save's
// credential gate. It returns the plugin WITHOUT its data (the DNS API
// credentials), whether data is stored, and Proxmox's RAW digest of plugins.cfg,
// which holds every plugin's credentials: the caller turns it into a save token
// and never hands it out.
func (c *Client) GetACMEPluginForEdit(ctx context.Context, id string) (plugin *ACMEPlugin, digest string, hasData bool, err error) {
	if err := validatePathSegment("ACME plugin id", id); err != nil {
		return nil, "", false, err
	}
	var raw struct {
		ACMEPlugin
		Digest string `json:"digest"`
	}
	if err := c.do(ctx, "/cluster/acme/plugins/"+url.PathEscape(id), &raw); err != nil {
		return nil, "", false, fmt.Errorf("get ACME plugin %s: %w", id, err)
	}
	p := raw.ACMEPlugin
	hasData = p.Data != ""
	p.Data = ""
	return &p, raw.Digest, hasData, nil
}
