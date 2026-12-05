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

// The cluster's aliases and IP sets: the scoped methods of
// client_firewall_sets.go on the cluster's own tree.

func (c *Client) GetFirewallAliases(ctx context.Context) ([]FirewallAlias, error) {
	return c.GetFirewallAliasesIn(ctx, ClusterFirewallScope())
}

func (c *Client) CreateFirewallAlias(ctx context.Context, params FirewallAliasParams) error {
	return c.CreateFirewallAliasIn(ctx, ClusterFirewallScope(), params)
}

func (c *Client) GetFirewallAlias(ctx context.Context, name string) (*FirewallAlias, error) {
	return c.GetFirewallAliasIn(ctx, ClusterFirewallScope(), name)
}

func (c *Client) UpdateFirewallAlias(ctx context.Context, name string, params FirewallAliasUpdate) error {
	return c.UpdateFirewallAliasIn(ctx, ClusterFirewallScope(), name, params)
}

func (c *Client) DeleteFirewallAlias(ctx context.Context, name, digest string) error {
	return c.DeleteFirewallAliasIn(ctx, ClusterFirewallScope(), name, digest)
}

func (c *Client) GetFirewallIPSets(ctx context.Context) ([]FirewallIPSet, error) {
	return c.GetFirewallIPSetsIn(ctx, ClusterFirewallScope())
}

func (c *Client) CreateFirewallIPSet(ctx context.Context, name, comment string) error {
	return c.CreateFirewallIPSetIn(ctx, ClusterFirewallScope(), name, comment)
}

func (c *Client) UpdateFirewallIPSet(ctx context.Context, name string, params FirewallIPSetUpdate) error {
	return c.UpdateFirewallIPSetIn(ctx, ClusterFirewallScope(), name, params)
}

func (c *Client) DeleteFirewallIPSet(ctx context.Context, name string, force bool) error {
	return c.DeleteFirewallIPSetIn(ctx, ClusterFirewallScope(), name, force)
}

func (c *Client) GetFirewallIPSetEntries(ctx context.Context, name string) ([]FirewallIPSetEntry, error) {
	return c.GetFirewallIPSetEntriesIn(ctx, ClusterFirewallScope(), name)
}

func (c *Client) AddFirewallIPSetEntry(ctx context.Context, setName string, params FirewallIPSetEntryParams) error {
	return c.AddFirewallIPSetEntryIn(ctx, ClusterFirewallScope(), setName, params)
}

func (c *Client) UpdateFirewallIPSetEntry(ctx context.Context, setName, cidr string, params FirewallIPSetEntryUpdate) error {
	return c.UpdateFirewallIPSetEntryIn(ctx, ClusterFirewallScope(), setName, cidr, params)
}

func (c *Client) DeleteFirewallIPSetEntry(ctx context.Context, setName, cidr, digest string) error {
	return c.DeleteFirewallIPSetEntryIn(ctx, ClusterFirewallScope(), setName, cidr, digest)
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
