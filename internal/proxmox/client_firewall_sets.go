package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// FirewallScope is the firewall tree an alias or IP set belongs to: the
// cluster's, or one guest's (pve-firewall serves the same alias and IP set
// routes under /cluster/firewall and /nodes/{node}/{qemu|lxc}/{vmid}/firewall).
// The zero value is the cluster's. A further tree is one more kind and one more
// case in path. A VNet's tree (VNetFirewallScope) holds rules and options only:
// the alias and IP set methods are not for it.
type FirewallScope struct {
	vnet      string
	guest     bool
	node      string
	guestType string
	vmid      int
}

// ClusterFirewallScope is the datacenter's firewall.
func ClusterFirewallScope() FirewallScope { return FirewallScope{} }

// GuestFirewallScope is one guest's firewall; guestType is "qemu" or "lxc" and
// is checked, with the node and VMID, when a call is made.
func GuestFirewallScope(node, guestType string, vmid int) FirewallScope {
	return FirewallScope{guest: true, node: node, guestType: guestType, vmid: vmid}
}

// VNetFirewallScope is one SDN VNet's firewall (pve-network serves it at
// /cluster/sdn/vnets/{vnet}/firewall, from pve-firewall API2/Firewall/Vnet.pm).
func VNetFirewallScope(vnet string) FirewallScope { return FirewallScope{vnet: vnet} }

// path is a part of the scope's firewall tree ("aliases", "ipset/<name>").
func (s FirewallScope) path(part string) (string, error) {
	if s.vnet != "" {
		return "/cluster/sdn/vnets/" + url.PathEscape(s.vnet) + "/firewall/" + part, nil
	}
	if s.guest {
		return guestFirewallPath(s.node, s.guestType, s.vmid, part)
	}
	return "/cluster/firewall/" + part, nil
}

// setPath is path for the alias and IP set calls: a VNet's firewall has none
// (Vnet.pm mounts rules and options only), so its scope is refused here.
func (s FirewallScope) setPath(part string) (string, error) {
	if s.vnet != "" {
		return "", fmt.Errorf("%w: a VNet's firewall has no aliases or IP sets", ErrInvalidInput)
	}
	return s.path(part)
}

// describe names a guest scope in an error; the cluster's is left implied.
func (s FirewallScope) describe() string {
	if s.vnet != "" {
		return " for VNet " + s.vnet
	}
	if s.guest {
		return " for " + s.guestType + " " + strconv.Itoa(s.vmid) + " on " + s.node
	}
	return ""
}

// GetFirewallAliasesIn lists the scope's aliases.
func (c *Client) GetFirewallAliasesIn(ctx context.Context, scope FirewallScope) ([]FirewallAlias, error) {
	path, err := scope.setPath("aliases")
	if err != nil {
		return nil, err
	}
	var aliases []FirewallAlias
	if err := c.do(ctx, path, &aliases); err != nil {
		return nil, fmt.Errorf("get firewall aliases%s: %w", scope.describe(), err)
	}
	return aliases, nil
}

func (c *Client) CreateFirewallAliasIn(ctx context.Context, scope FirewallScope, params FirewallAliasParams) error {
	path, err := scope.setPath("aliases")
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("name", params.Name)
	form.Set("cidr", params.CIDR)
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("create firewall alias %s%s: %w", params.Name, scope.describe(), err)
	}
	return nil
}

func (c *Client) GetFirewallAliasIn(ctx context.Context, scope FirewallScope, name string) (*FirewallAlias, error) {
	path, err := scope.setPath("aliases/" + url.PathEscape(name))
	if err != nil {
		return nil, err
	}
	var alias FirewallAlias
	if err := c.do(ctx, path, &alias); err != nil {
		return nil, fmt.Errorf("get firewall alias %s%s: %w", name, scope.describe(), err)
	}
	return &alias, nil
}

// UpdateFirewallAlias sends only what the caller gave, as pve-firewall's
// update_alias reads it: an omitted cidr or comment keeps its value, and an
// empty comment clears the comment.
func (c *Client) UpdateFirewallAliasIn(ctx context.Context, scope FirewallScope, name string, params FirewallAliasUpdate) error {
	form := url.Values{}
	if params.CIDR != nil {
		form.Set("cidr", *params.CIDR)
	}
	if params.Comment != nil {
		form.Set("comment", *params.Comment)
	}
	if params.Digest != "" {
		form.Set("digest", params.Digest)
	}
	if params.Rename != "" {
		form.Set("rename", params.Rename)
	}
	path, err := scope.setPath("aliases/" + url.PathEscape(name))
	if err != nil {
		return err
	}
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update firewall alias %s%s: %w", name, scope.describe(), err)
	}
	return nil
}

// DeleteFirewallAlias deletes an alias. A digest, when there is one, is the
// alias list's: Proxmox's remove_alias refuses the delete once the list changed
// since it was read (Aliases.pm).
func (c *Client) DeleteFirewallAliasIn(ctx context.Context, scope FirewallScope, name, digest string) error {
	path, err := scope.setPath("aliases/" + url.PathEscape(name))
	if err != nil {
		return err
	}
	if err := c.doDelete(ctx, firewallRuleDeletePath(path, digest), nil); err != nil {
		return fmt.Errorf("delete firewall alias %s%s: %w", name, scope.describe(), err)
	}
	return nil
}

func (c *Client) GetFirewallIPSetsIn(ctx context.Context, scope FirewallScope) ([]FirewallIPSet, error) {
	path, err := scope.setPath("ipset")
	if err != nil {
		return nil, err
	}
	var sets []FirewallIPSet
	if err := c.do(ctx, path, &sets); err != nil {
		return nil, fmt.Errorf("get firewall IP sets%s: %w", scope.describe(), err)
	}
	return sets, nil
}

func (c *Client) CreateFirewallIPSetIn(ctx context.Context, scope FirewallScope, name, comment string) error {
	path, err := scope.setPath("ipset")
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("name", name)
	if comment != "" {
		form.Set("comment", comment)
	}
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("create firewall IP set %s%s: %w", name, scope.describe(), err)
	}
	return nil
}

// UpdateFirewallIPSet renames an IP set or changes its comment. Proxmox does
// both through create_ipset given rename (pve-firewall API2/Firewall/IPSet.pm):
// name is the new name and rename the current one, the same for a comment
// edit. Rules that name the old set are not rewritten.
func (c *Client) UpdateFirewallIPSetIn(ctx context.Context, scope FirewallScope, name string, params FirewallIPSetUpdate) error {
	if err := validatePathSegment("IP set name", name); err != nil {
		return err
	}
	path, err := scope.setPath("ipset")
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("name", name)
	if params.Rename != "" {
		form.Set("name", params.Rename)
	}
	form.Set("rename", name)
	if params.Comment != nil {
		form.Set("comment", *params.Comment)
	}
	if params.Digest != "" {
		form.Set("digest", params.Digest)
	}
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update firewall IP set %s%s: %w", name, scope.describe(), err)
	}
	return nil
}

// DeleteFirewallIPSet deletes an IP set. Without force Proxmox's delete_ipset
// refuses one that still has entries ("IPSet '<name>' is not empty"); with it
// the entries go too (IPSet.pm).
func (c *Client) DeleteFirewallIPSetIn(ctx context.Context, scope FirewallScope, name string, force bool) error {
	path, err := scope.setPath("ipset/" + url.PathEscape(name))
	if err != nil {
		return err
	}
	if force {
		path += "?" + url.Values{"force": {"1"}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete firewall IP set %s%s: %w", name, scope.describe(), err)
	}
	return nil
}

func (c *Client) GetFirewallIPSetEntriesIn(ctx context.Context, scope FirewallScope, name string) ([]FirewallIPSetEntry, error) {
	path, err := scope.setPath("ipset/" + url.PathEscape(name))
	if err != nil {
		return nil, err
	}
	var entries []FirewallIPSetEntry
	if err := c.do(ctx, path, &entries); err != nil {
		return nil, fmt.Errorf("get firewall IP set %s entries%s: %w", name, scope.describe(), err)
	}
	return entries, nil
}

func (c *Client) AddFirewallIPSetEntryIn(ctx context.Context, scope FirewallScope, setName string, params FirewallIPSetEntryParams) error {
	path, err := scope.setPath("ipset/" + url.PathEscape(setName))
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("cidr", params.CIDR)
	if params.NoMatch != nil {
		form.Set("nomatch", strconv.Itoa(*params.NoMatch))
	}
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("add entry to IP set %s%s: %w", setName, scope.describe(), err)
	}
	return nil
}

// UpdateFirewallIPSetEntry sets an entry's nomatch and comment. Proxmox's
// update_ip REPLACES both (IPSet.pm), so both are always sent: an omitted
// nomatch would turn an exclusion into a match.
func (c *Client) UpdateFirewallIPSetEntryIn(ctx context.Context, scope FirewallScope, setName, cidr string, params FirewallIPSetEntryUpdate) error {
	form := url.Values{}
	form.Set("nomatch", "0")
	if params.NoMatch {
		form.Set("nomatch", "1")
	}
	form.Set("comment", params.Comment)
	if params.Digest != "" {
		form.Set("digest", params.Digest)
	}
	// Both halves of the path, because both are caller-supplied and only one of
	// them used to be checked. pveproxy would read a dot in either half
	// literally, as a value PVE's ipset-name or cidr schema refuses (see
	// validatePathSegment); behind a normalising proxy, setName=".." drops the
	// ipset segment and addresses /cluster/firewall/<cidr>, another firewall
	// path entirely, and setName="." the set NAMED by the cidr; cidr="."
	// addresses the set itself, and cidr=".." the IP-set collection. None of
	// them is the entry the caller named.
	//
	// The entry takes the slash-tolerant guard because the handler hands it
	// in decoded and an entry id is a CIDR:
	// "192.0.2.0/24" is a name rather than a traversal.
	if err := validatePathSegment("IP set name", setName); err != nil {
		return err
	}
	if err := validatePathSegmentAllowingSlash("IP set entry", cidr); err != nil {
		return err
	}
	path, err := scope.setPath("ipset/" + url.PathEscape(setName) + "/" + url.PathEscape(cidr))
	if err != nil {
		return err
	}
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update entry %s in IP set %s%s: %w", cidr, setName, scope.describe(), err)
	}
	return nil
}

// DeleteFirewallIPSetEntry removes one entry from an IP set. A digest, when
// there is one, is the set's entries': Proxmox's remove_ip refuses the delete
// once they changed since they were read (IPSet.pm).
func (c *Client) DeleteFirewallIPSetEntryIn(ctx context.Context, scope FirewallScope, setName, cidr, digest string) error {
	// Both halves of the path, because both are caller-supplied and only one of
	// them used to be checked. pveproxy would read a dot in either half
	// literally, as a value PVE's ipset-name or cidr schema refuses (see
	// validatePathSegment); behind a normalising proxy, setName=".." drops the
	// ipset segment and addresses /cluster/firewall/<cidr>, another firewall
	// path entirely, and setName="." the set NAMED by the cidr; cidr="."
	// addresses the set itself, and cidr=".." the IP-set collection, which has
	// no DELETE. Where one lands on a set there — cidr=".", or setName="." —
	// the DELETE removes that whole set if it is empty (Proxmox's delete_ipset
	// refuses one that still has entries, and an entry DELETE never sends
	// force), while the audit row still reads as a single-entry change. The
	// entry takes the slash-tolerant guard because the caller hands it in
	// decoded and an entry id is a CIDR: "192.0.2.0/24" is a name rather than a
	// traversal.
	if err := validatePathSegment("IP set name", setName); err != nil {
		return err
	}
	if err := validatePathSegmentAllowingSlash("IP set entry", cidr); err != nil {
		return err
	}
	path, err := scope.setPath("ipset/" + url.PathEscape(setName) + "/" + url.PathEscape(cidr))
	if err != nil {
		return err
	}
	if err := c.doDelete(ctx, firewallRuleDeletePath(path, digest), nil); err != nil {
		return fmt.Errorf("delete entry %s from IP set %s%s: %w", cidr, setName, scope.describe(), err)
	}
	return nil
}
