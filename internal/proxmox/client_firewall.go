package proxmox

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Firewall rules are addressed BY POSITION, so a write aimed at position N of
// a list that has changed since it was read lands on whatever rule is at N
// now. Proxmox's answer is the list digest (FirewallRule.Digest), and every
// rule update and delete below takes it.
//
// Transcribed from pve-firewall src/PVE/API2/Firewall/Rules.pm (RulesBase,
// shared by the cluster, node, guest and security-group rule sets):
//
//   - update_rule (PUT .../rules/{pos}, moveto included) and delete_rule
//     (DELETE .../rules/{pos}) both run, under the config lock and BEFORE
//     the position check, `PVE::Tools::assert_if_modified($digest,
//     $param->{digest})` against copy_list_with_digest of the current list.
//   - assert_if_modified (pve-common src/PVE/Tools.pm) does nothing unless
//     BOTH digests are non-empty, and otherwise dies "detected modified
//     configuration - file changed by other user? Try again." — a plain die,
//     so pveproxy answers it as a 500 carrying that sentence.
//   - create_rule accepts a digest (add_rule_properties adds it to every rule
//     method) but never compares it: a create prepends, so there is no
//     position to go stale. The create methods therefore take none.
//
// So an EMPTY digest is not an error and not a check — it is exactly the
// unconditional write these methods made before they took one. That is the
// contract: send it when the caller has one, omit the key otherwise.

// firewallRuleDigestForm adds digest to an update's form, when there is one.
func firewallRuleDigestForm(form url.Values, digest string) url.Values {
	if digest != "" {
		form.Set("digest", digest)
	}
	return form
}

// firewallRuleDeletePath appends digest to a rule DELETE's path as a query
// parameter, when there is one — a DELETE carries its parameters in the
// query, the way the other DELETE-with-parameters methods in this package
// send theirs.
func firewallRuleDeletePath(path, digest string) string {
	if digest == "" {
		return path
	}
	return path + "?" + url.Values{"digest": {digest}}.Encode()
}

func (c *Client) GetClusterFirewallRules(ctx context.Context) ([]FirewallRule, error) {
	var rules []FirewallRule
	if err := c.do(ctx, "/cluster/firewall/rules", &rules); err != nil {
		return nil, fmt.Errorf("get cluster firewall rules: %w", err)
	}
	return rules, nil
}
func (c *Client) CreateClusterFirewallRule(ctx context.Context, rule FirewallRuleParams) error {
	form := firewallRuleToForm(rule)
	if err := c.doPost(ctx, "/cluster/firewall/rules", form, nil); err != nil {
		return fmt.Errorf("create cluster firewall rule: %w", err)
	}
	return nil
}
func (c *Client) UpdateClusterFirewallRule(ctx context.Context, pos int, rule FirewallRuleUpdate, digest string) error {
	form := firewallRuleUpdateForm(rule, digest)
	path := "/cluster/firewall/rules/" + strconv.Itoa(pos)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update cluster firewall rule %d: %w", pos, err)
	}
	return nil
}
func (c *Client) DeleteClusterFirewallRule(ctx context.Context, pos int, digest string) error {
	path := firewallRuleDeletePath("/cluster/firewall/rules/"+strconv.Itoa(pos), digest)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete cluster firewall rule %d: %w", pos, err)
	}
	return nil
}
func (c *Client) GetNodeFirewallRules(ctx context.Context, node string) ([]FirewallRule, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	path := "/nodes/" + url.PathEscape(node) + "/firewall/rules"
	var rules []FirewallRule
	if err := c.do(ctx, path, &rules); err != nil {
		return nil, fmt.Errorf("get firewall rules on %s: %w", node, err)
	}
	return rules, nil
}
func (c *Client) UpdateNodeFirewallRule(ctx context.Context, node string, pos int, rule FirewallRuleUpdate, digest string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	form := firewallRuleUpdateForm(rule, digest)
	path := "/nodes/" + url.PathEscape(node) + "/firewall/rules/" + strconv.Itoa(pos)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update firewall rule %d on %s: %w", pos, node, err)
	}
	return nil
}

// ErrUnknownGuestType is returned by the guest-firewall methods when they are
// handed a guest type other than "qemu" or "lxc". It is Nexara's bug, not the
// API caller's (the type comes from the vms row, never from a request), so it
// is deliberately NOT wrapped in ErrInvalidInput: that would be answered as a
// 400 blaming a caller who sent nothing wrong.
var ErrUnknownGuestType = errors.New("unknown guest type")

// guestFirewallRulesPath is the rule collection of one guest's firewall:
// /nodes/{node}/qemu/{vmid}/firewall/rules for a VM and
// /nodes/{node}/lxc/{vmid}/firewall/rules for a container.
//
// Proxmox serves the two as separate, identically-shaped trees:
// qemu-server src/PVE/API2/Qemu.pm registers PVE::API2::Firewall::VM at
// '{vmid}/firewall' and pve-container src/PVE/API2/LXC.pm registers
// PVE::API2::Firewall::CT there; both (pve-firewall
// src/PVE/API2/Firewall/VM.pm) mount their rules under 'rules' —
// VMRules and CTRules in src/PVE/API2/Firewall/Rules.pm, which differ only
// in rule_env ('vm' vs 'ct') and share RulesBase's methods, parameters and
// digest check.
//
// Upstream, neither tree checks that the VMID is a guest of ITS type: both
// load and save /etc/pve/firewall/{vmid}.fw (Firewall.pm load_vmfw_conf /
// save_vmfw_conf), and verify_rule treats 'vm' and 'ct' alike. So the qemu
// path happens to reach a container's rules today. The type is still
// carried, because that is an accident of implementation, not the API
// Proxmox documents for a container — and an unexpected type is refused
// rather than defaulted to qemu, so a row this code does not understand never
// silently lands on the VM tree.
func guestFirewallRulesPath(node, guestType string, vmid int) (string, error) {
	return guestFirewallPath(node, guestType, vmid, "rules")
}

// guestFirewallPath is a part of one guest's firewall tree, rules, options or
// refs, checked as guestFirewallRulesPath says.
func guestFirewallPath(node, guestType string, vmid int, part string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateVMID(vmid); err != nil {
		return "", err
	}
	switch guestType {
	case ResourceTypeQEMU, ResourceTypeLXC:
	default:
		return "", fmt.Errorf("%w %q for guest %d", ErrUnknownGuestType, guestType, vmid)
	}
	return "/nodes/" + url.PathEscape(node) + "/" + guestType + "/" + strconv.Itoa(vmid) + "/firewall/" + part, nil
}

// GetVMFirewallRules lists one guest's firewall rules. guestType is the
// guest's Proxmox type, "qemu" or "lxc" (see guestFirewallRulesPath).
func (c *Client) GetVMFirewallRules(ctx context.Context, node, guestType string, vmid int) ([]FirewallRule, error) {
	path, err := guestFirewallRulesPath(node, guestType, vmid)
	if err != nil {
		return nil, err
	}
	var rules []FirewallRule
	if err := c.do(ctx, path, &rules); err != nil {
		return nil, fmt.Errorf("get firewall rules for %s %d on %s: %w", guestType, vmid, node, err)
	}
	return rules, nil
}

// CreateVMFirewallRule adds a rule to one guest's firewall (see
// GetVMFirewallRules for guestType).
func (c *Client) CreateVMFirewallRule(ctx context.Context, node, guestType string, vmid int, rule FirewallRuleParams) error {
	path, err := guestFirewallRulesPath(node, guestType, vmid)
	if err != nil {
		return err
	}
	form := firewallRuleToForm(rule)
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("create firewall rule for %s %d on %s: %w", guestType, vmid, node, err)
	}
	return nil
}

// UpdateVMFirewallRule changes one of a guest's firewall rules (see
// GetVMFirewallRules for guestType).
func (c *Client) UpdateVMFirewallRule(ctx context.Context, node, guestType string, vmid int, pos int, rule FirewallRuleUpdate, digest string) error {
	path, err := guestFirewallRulesPath(node, guestType, vmid)
	if err != nil {
		return err
	}
	form := firewallRuleUpdateForm(rule, digest)
	if err := c.doPut(ctx, path+"/"+strconv.Itoa(pos), form, nil); err != nil {
		return fmt.Errorf("update firewall rule %d for %s %d on %s: %w", pos, guestType, vmid, node, err)
	}
	return nil
}

// DeleteVMFirewallRule deletes one of a guest's firewall rules (see
// GetVMFirewallRules for guestType).
func (c *Client) DeleteVMFirewallRule(ctx context.Context, node, guestType string, vmid int, pos int, digest string) error {
	path, err := guestFirewallRulesPath(node, guestType, vmid)
	if err != nil {
		return err
	}
	if err := c.doDelete(ctx, firewallRuleDeletePath(path+"/"+strconv.Itoa(pos), digest), nil); err != nil {
		return fmt.Errorf("delete firewall rule %d for %s %d on %s: %w", pos, guestType, vmid, node, err)
	}
	return nil
}

// GetGuestFirewallOptions reads one guest's firewall options, with the
// digest of those options.
func (c *Client) GetGuestFirewallOptions(ctx context.Context, node, guestType string, vmid int) (*GuestFirewallOptions, error) {
	path, err := guestFirewallPath(node, guestType, vmid, "options")
	if err != nil {
		return nil, err
	}
	var opts GuestFirewallOptions
	if err := c.do(ctx, path, &opts); err != nil {
		return nil, fmt.Errorf("get firewall options for %s %d on %s: %w", guestType, vmid, node, err)
	}
	return &opts, nil
}

// SetGuestFirewallOptions changes one guest's firewall options. Only the
// fields given are sent: pve-firewall's update_options merges, and resets the
// options named in delete.
func (c *Client) SetGuestFirewallOptions(ctx context.Context, node, guestType string, vmid int, opts GuestFirewallOptionsUpdate) error {
	path, err := guestFirewallPath(node, guestType, vmid, "options")
	if err != nil {
		return err
	}
	form := url.Values{}
	for _, f := range []struct {
		key string
		v   *int
	}{
		{"enable", opts.Enable}, {"dhcp", opts.DHCP}, {"ndp", opts.NDP}, {"radv", opts.RAdv},
		{"macfilter", opts.MACFilter}, {"ipfilter", opts.IPFilter},
	} {
		if f.v != nil {
			form.Set(f.key, strconv.Itoa(*f.v))
		}
	}
	for _, f := range []struct {
		key string
		v   *string
	}{
		{"policy_in", opts.PolicyIn}, {"policy_out", opts.PolicyOut},
		{"log_level_in", opts.LogLevelIn}, {"log_level_out", opts.LogLevelOut},
	} {
		if f.v != nil {
			form.Set(f.key, *f.v)
		}
	}
	if len(opts.Delete) > 0 {
		form.Set("delete", strings.Join(opts.Delete, ","))
	}
	if opts.Digest != "" {
		form.Set("digest", opts.Digest)
	}
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("set firewall options for %s %d on %s: %w", guestType, vmid, node, err)
	}
	return nil
}

// GetClusterFirewallOptions reads the cluster firewall's options, with their
// digest.
func (c *Client) GetClusterFirewallOptions(ctx context.Context) (*ClusterFirewallOptions, error) {
	var opts ClusterFirewallOptions
	if err := c.do(ctx, "/cluster/firewall/options", &opts); err != nil {
		return nil, fmt.Errorf("get cluster firewall options: %w", err)
	}
	return &opts, nil
}

// SetClusterFirewallOptions changes the cluster firewall's options: only the
// fields given are sent, Delete resets the options it names, and a digest
// makes Proxmox refuse the write once the options changed since it was read.
func (c *Client) SetClusterFirewallOptions(ctx context.Context, opts ClusterFirewallOptionsUpdate) error {
	form := firewallOptionsToForm(opts)
	if err := c.doPut(ctx, "/cluster/firewall/options", form, nil); err != nil {
		return fmt.Errorf("set cluster firewall options: %w", err)
	}
	return nil
}
func (c *Client) GetFirewallAliases(ctx context.Context) ([]FirewallAlias, error) {
	var aliases []FirewallAlias
	if err := c.do(ctx, "/cluster/firewall/aliases", &aliases); err != nil {
		return nil, fmt.Errorf("get firewall aliases: %w", err)
	}
	return aliases, nil
}
func (c *Client) CreateFirewallAlias(ctx context.Context, params FirewallAliasParams) error {
	form := url.Values{}
	form.Set("name", params.Name)
	form.Set("cidr", params.CIDR)
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	if err := c.doPost(ctx, "/cluster/firewall/aliases", form, nil); err != nil {
		return fmt.Errorf("create firewall alias %s: %w", params.Name, err)
	}
	return nil
}
func (c *Client) GetFirewallAlias(ctx context.Context, name string) (*FirewallAlias, error) {
	path := "/cluster/firewall/aliases/" + url.PathEscape(name)
	var alias FirewallAlias
	if err := c.do(ctx, path, &alias); err != nil {
		return nil, fmt.Errorf("get firewall alias %s: %w", name, err)
	}
	return &alias, nil
}

// UpdateFirewallAlias sends only what the caller gave, as pve-firewall's
// update_alias reads it: an omitted cidr or comment keeps its value, and an
// empty comment clears the comment.
func (c *Client) UpdateFirewallAlias(ctx context.Context, name string, params FirewallAliasUpdate) error {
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
	path := "/cluster/firewall/aliases/" + url.PathEscape(name)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update firewall alias %s: %w", name, err)
	}
	return nil
}

// DeleteFirewallAlias deletes an alias. A digest, when there is one, is the
// alias list's: Proxmox's remove_alias refuses the delete once the list changed
// since it was read (Aliases.pm).
func (c *Client) DeleteFirewallAlias(ctx context.Context, name, digest string) error {
	path := firewallRuleDeletePath("/cluster/firewall/aliases/"+url.PathEscape(name), digest)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete firewall alias %s: %w", name, err)
	}
	return nil
}
func (c *Client) GetFirewallIPSets(ctx context.Context) ([]FirewallIPSet, error) {
	var sets []FirewallIPSet
	if err := c.do(ctx, "/cluster/firewall/ipset", &sets); err != nil {
		return nil, fmt.Errorf("get firewall IP sets: %w", err)
	}
	return sets, nil
}
func (c *Client) CreateFirewallIPSet(ctx context.Context, name, comment string) error {
	form := url.Values{}
	form.Set("name", name)
	if comment != "" {
		form.Set("comment", comment)
	}
	if err := c.doPost(ctx, "/cluster/firewall/ipset", form, nil); err != nil {
		return fmt.Errorf("create firewall IP set %s: %w", name, err)
	}
	return nil
}

// UpdateFirewallIPSet renames an IP set or changes its comment. Proxmox does
// both through create_ipset given rename (pve-firewall API2/Firewall/IPSet.pm):
// name is the new name and rename the current one, the same for a comment
// edit. Rules that name the old set are not rewritten.
func (c *Client) UpdateFirewallIPSet(ctx context.Context, name string, params FirewallIPSetUpdate) error {
	if err := validatePathSegment("IP set name", name); err != nil {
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
	if err := c.doPost(ctx, "/cluster/firewall/ipset", form, nil); err != nil {
		return fmt.Errorf("update firewall IP set %s: %w", name, err)
	}
	return nil
}

// DeleteFirewallIPSet deletes an IP set. Without force Proxmox's delete_ipset
// refuses one that still has entries ("IPSet '<name>' is not empty"); with it
// the entries go too (IPSet.pm).
func (c *Client) DeleteFirewallIPSet(ctx context.Context, name string, force bool) error {
	path := "/cluster/firewall/ipset/" + url.PathEscape(name)
	if force {
		path += "?" + url.Values{"force": {"1"}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete firewall IP set %s: %w", name, err)
	}
	return nil
}
func (c *Client) GetFirewallIPSetEntries(ctx context.Context, name string) ([]FirewallIPSetEntry, error) {
	path := "/cluster/firewall/ipset/" + url.PathEscape(name)
	var entries []FirewallIPSetEntry
	if err := c.do(ctx, path, &entries); err != nil {
		return nil, fmt.Errorf("get firewall IP set %s entries: %w", name, err)
	}
	return entries, nil
}
func (c *Client) AddFirewallIPSetEntry(ctx context.Context, setName string, params FirewallIPSetEntryParams) error {
	form := url.Values{}
	form.Set("cidr", params.CIDR)
	if params.NoMatch != nil {
		form.Set("nomatch", strconv.Itoa(*params.NoMatch))
	}
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	path := "/cluster/firewall/ipset/" + url.PathEscape(setName)
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("add entry to IP set %s: %w", setName, err)
	}
	return nil
}

// UpdateFirewallIPSetEntry sets an entry's nomatch and comment. Proxmox's
// update_ip REPLACES both (IPSet.pm), so both are always sent: an omitted
// nomatch would turn an exclusion into a match.
func (c *Client) UpdateFirewallIPSetEntry(ctx context.Context, setName, cidr string, params FirewallIPSetEntryUpdate) error {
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
	path := "/cluster/firewall/ipset/" + url.PathEscape(setName) + "/" + url.PathEscape(cidr)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update entry %s in IP set %s: %w", cidr, setName, err)
	}
	return nil
}

// DeleteFirewallIPSetEntry removes one entry from an IP set. A digest, when
// there is one, is the set's entries': Proxmox's remove_ip refuses the delete
// once they changed since they were read (IPSet.pm).
func (c *Client) DeleteFirewallIPSetEntry(ctx context.Context, setName, cidr, digest string) error {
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
	path := firewallRuleDeletePath("/cluster/firewall/ipset/"+url.PathEscape(setName)+"/"+url.PathEscape(cidr), digest)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete entry %s from IP set %s: %w", cidr, setName, err)
	}
	return nil
}
func (c *Client) GetFirewallSecurityGroups(ctx context.Context) ([]FirewallSecurityGroup, error) {
	var groups []FirewallSecurityGroup
	if err := c.do(ctx, "/cluster/firewall/groups", &groups); err != nil {
		return nil, fmt.Errorf("get firewall security groups: %w", err)
	}
	return groups, nil
}
func (c *Client) CreateFirewallSecurityGroup(ctx context.Context, params FirewallSecurityGroupParams) error {
	form := url.Values{}
	form.Set("group", params.Group)
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	if err := c.doPost(ctx, "/cluster/firewall/groups", form, nil); err != nil {
		return fmt.Errorf("create security group %s: %w", params.Group, err)
	}
	return nil
}

// UpdateFirewallSecurityGroup renames a security group or changes its comment,
// through create_security_group given rename (pve-firewall
// API2/Firewall/Groups.pm): group is the new name and rename the current one,
// the same for a comment edit. A rename copies the group, rewrites every group
// rule naming it in cluster.fw, each host.fw and each guest's .fw, and drops the
// old one; the digest is that of the group list.
func (c *Client) UpdateFirewallSecurityGroup(ctx context.Context, group string, params FirewallSecurityGroupUpdate) error {
	if err := validatePathSegment("security group name", group); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("group", group)
	if params.Rename != "" {
		form.Set("group", params.Rename)
	}
	form.Set("rename", group)
	if params.Comment != nil {
		form.Set("comment", *params.Comment)
	}
	if params.Digest != "" {
		form.Set("digest", params.Digest)
	}
	if err := c.doPost(ctx, "/cluster/firewall/groups", form, nil); err != nil {
		return fmt.Errorf("update security group %s: %w", group, err)
	}
	return nil
}
func (c *Client) DeleteFirewallSecurityGroup(ctx context.Context, group string) error {
	path := "/cluster/firewall/groups/" + url.PathEscape(group)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete security group %s: %w", group, err)
	}
	return nil
}
func (c *Client) GetSecurityGroupRules(ctx context.Context, group string) ([]FirewallRule, error) {
	path := "/cluster/firewall/groups/" + url.PathEscape(group)
	var rules []FirewallRule
	if err := c.do(ctx, path, &rules); err != nil {
		return nil, fmt.Errorf("get security group %s rules: %w", group, err)
	}
	return rules, nil
}
func (c *Client) CreateSecurityGroupRule(ctx context.Context, group string, params FirewallRuleParams) error {
	form := firewallRuleToForm(params)
	path := "/cluster/firewall/groups/" + url.PathEscape(group)
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("create rule in security group %s: %w", group, err)
	}
	return nil
}
func (c *Client) UpdateSecurityGroupRule(ctx context.Context, group string, pos int, params FirewallRuleUpdate, digest string) error {
	form := firewallRuleUpdateForm(params, digest)
	path := "/cluster/firewall/groups/" + url.PathEscape(group) + "/" + strconv.Itoa(pos)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update rule %d in security group %s: %w", pos, group, err)
	}
	return nil
}
func (c *Client) DeleteSecurityGroupRule(ctx context.Context, group string, pos int, digest string) error {
	path := firewallRuleDeletePath("/cluster/firewall/groups/"+url.PathEscape(group)+"/"+strconv.Itoa(pos), digest)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete rule %d from security group %s: %w", pos, group, err)
	}
	return nil
}
