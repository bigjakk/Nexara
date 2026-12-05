package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

func nodeFirewallOptionsPath(node string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	return "/nodes/" + url.PathEscape(node) + "/firewall/options", nil
}

// GetNodeFirewallOptions reads one node's firewall options, with their digest.
func (c *Client) GetNodeFirewallOptions(ctx context.Context, node string) (*NodeFirewallOptions, error) {
	path, err := nodeFirewallOptionsPath(node)
	if err != nil {
		return nil, err
	}
	var opts NodeFirewallOptions
	if err := c.do(ctx, path, &opts); err != nil {
		return nil, fmt.Errorf("get firewall options for node %s: %w", node, err)
	}
	return &opts, nil
}

// SetNodeFirewallOptions changes one node's firewall options. Only the keys in
// opts.Set are sent: pve-firewall's update_options merges, and resets the
// options named in delete.
func (c *Client) SetNodeFirewallOptions(ctx context.Context, node string, opts NodeFirewallOptionsUpdate) error {
	path, err := nodeFirewallOptionsPath(node)
	if err != nil {
		return err
	}
	form := url.Values{}
	for k, v := range opts.Set {
		form.Set(k, v)
	}
	if len(opts.Delete) > 0 {
		form.Set("delete", strings.Join(opts.Delete, ","))
	}
	if opts.Digest != "" {
		form.Set("digest", opts.Digest)
	}
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("set firewall options for node %s: %w", node, err)
	}
	return nil
}
