package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// SDNDryRun is what applying the pending SDN configuration would change on one
// node: unified diffs of its FRR and /etc/network/interfaces.d/sdn files.
// Proxmox leaves a key out when its file would not change, so "" is no change.
// The diffs can carry secrets; the handler masks them before they leave.
type SDNDryRun struct {
	FRRDiff        string `json:"frr-diff"`
	InterfacesDiff string `json:"interfaces-diff"`
}

// GetSDNDryRun reads GET /cluster/sdn/dry-run?node=, which Proxmox answers on
// that node (pve-network API2/Network/SDN.pm, Sys.Audit on /nodes/{node}).
func (c *Client) GetSDNDryRun(ctx context.Context, node string) (*SDNDryRun, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var out SDNDryRun
	if err := c.do(ctx, "/cluster/sdn/dry-run?node="+url.QueryEscape(node), &out); err != nil {
		return nil, fmt.Errorf("get SDN dry-run on %s: %w", node, err)
	}
	return &out, nil
}
