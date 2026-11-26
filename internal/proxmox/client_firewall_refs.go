package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// The lists Proxmox's rule editor fills its pickers from: the aliases and IP
// sets a rule may name (refs), and the rule macros. pve-firewall serves refs
// at the cluster with the dc and sdn scopes, and macros to any user.

// refsQuery is the optional type filter of a refs read ("alias" or "ipset").
func refsQuery(path, refType string) string {
	if refType == "" {
		return path
	}
	return path + "?" + url.Values{"type": {refType}}.Encode()
}

// GetClusterFirewallRefs lists the aliases and IP sets a cluster or node rule
// may name. refType, when set, keeps one kind.
func (c *Client) GetClusterFirewallRefs(ctx context.Context, refType string) ([]FirewallRef, error) {
	var refs []FirewallRef
	if err := c.do(ctx, refsQuery("/cluster/firewall/refs", refType), &refs); err != nil {
		return nil, fmt.Errorf("get firewall refs: %w", err)
	}
	return refs, nil
}

// GetFirewallMacros lists the rule macros and their descriptions.
func (c *Client) GetFirewallMacros(ctx context.Context) ([]FirewallMacro, error) {
	var macros []FirewallMacro
	if err := c.do(ctx, "/cluster/firewall/macros", &macros); err != nil {
		return nil, fmt.Errorf("get firewall macros: %w", err)
	}
	return macros, nil
}

// GetGuestFirewallRefs lists the aliases and IP sets one guest's rules may
// name: the cluster's and the guest's own (guestType "qemu" or "lxc").
func (c *Client) GetGuestFirewallRefs(ctx context.Context, node, guestType string, vmid int, refType string) ([]FirewallRef, error) {
	path, err := guestFirewallPath(node, guestType, vmid, "refs")
	if err != nil {
		return nil, err
	}
	var refs []FirewallRef
	if err := c.do(ctx, refsQuery(path, refType), &refs); err != nil {
		return nil, fmt.Errorf("get firewall refs for %s %d on %s: %w", guestType, vmid, node, err)
	}
	return refs, nil
}
