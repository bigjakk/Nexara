package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// A VNet's firewall (pve-firewall API2/Firewall/Vnet.pm, mounted by pve-network
// at /cluster/sdn/vnets/{vnet}/firewall; Proxmox VE 8.3): its rules, which are
// RulesBase's, so the update and delete take the list digest as every rule set
// does (client_firewall.go), and three options.

// VNetFirewallOptions are a VNet firewall's options, from GET .../options; a
// key Proxmox leaves out is at its default (enable 0, policy_forward ACCEPT).
type VNetFirewallOptions struct {
	Enable          *FlexBool `json:"enable,omitempty"`
	PolicyForward   string    `json:"policy_forward,omitempty"`
	LogLevelForward string    `json:"log_level_forward,omitempty"`
	Digest          string    `json:"digest,omitempty"`
}

// VNetFirewallOptionKeys are the options the options PUT sets and may reset
// with delete (Firewall.pm $vnet_option_properties).
var VNetFirewallOptionKeys = []string{"enable", "policy_forward", "log_level_forward"}

// VNetFirewallOptionsUpdate is an options PUT: a nil field is not sent
// (update merges), Delete resets the options it names.
type VNetFirewallOptionsUpdate struct {
	Enable          *int
	PolicyForward   *string
	LogLevelForward *string
	Delete          []string
	Digest          string
}

// vnetScope is the VNet's firewall tree, its name checked as a path segment.
func vnetScope(vnet string) (FirewallScope, error) {
	if err := validatePathSegment("SDN vnet", vnet); err != nil {
		return FirewallScope{}, err
	}
	return VNetFirewallScope(vnet), nil
}

// GetVNetFirewallRules lists the VNet's firewall rules.
func (c *Client) GetVNetFirewallRules(ctx context.Context, vnet string) ([]FirewallRule, error) {
	scope, err := vnetScope(vnet)
	if err != nil {
		return nil, err
	}
	path, _ := scope.path("rules")
	var rules []FirewallRule
	if err := c.do(ctx, path, &rules); err != nil {
		return nil, fmt.Errorf("get firewall rules%s: %w", scope.describe(), err)
	}
	return rules, nil
}

// CreateVNetFirewallRule adds a rule at the top of the VNet's list.
func (c *Client) CreateVNetFirewallRule(ctx context.Context, vnet string, rule FirewallRuleParams) error {
	scope, err := vnetScope(vnet)
	if err != nil {
		return err
	}
	path, _ := scope.path("rules")
	if err := c.doPost(ctx, path, firewallRuleToForm(rule), nil); err != nil {
		return fmt.Errorf("create firewall rule%s: %w", scope.describe(), err)
	}
	return nil
}

// UpdateVNetFirewallRule changes (or moves) one of the VNet's rules; a digest
// makes Proxmox refuse the write once the list changed since it was read.
func (c *Client) UpdateVNetFirewallRule(ctx context.Context, vnet string, pos int, rule FirewallRuleUpdate, digest string) error {
	scope, err := vnetScope(vnet)
	if err != nil {
		return err
	}
	path, _ := scope.path("rules/" + strconv.Itoa(pos))
	if err := c.doPut(ctx, path, firewallRuleUpdateForm(rule, digest), nil); err != nil {
		return fmt.Errorf("update firewall rule %d%s: %w", pos, scope.describe(), err)
	}
	return nil
}

// DeleteVNetFirewallRule deletes one of the VNet's rules.
func (c *Client) DeleteVNetFirewallRule(ctx context.Context, vnet string, pos int, digest string) error {
	scope, err := vnetScope(vnet)
	if err != nil {
		return err
	}
	path, _ := scope.path("rules/" + strconv.Itoa(pos))
	if err := c.doDelete(ctx, firewallRuleDeletePath(path, digest), nil); err != nil {
		return fmt.Errorf("delete firewall rule %d%s: %w", pos, scope.describe(), err)
	}
	return nil
}

// GetVNetFirewallOptions reads the VNet firewall's options, with their digest.
func (c *Client) GetVNetFirewallOptions(ctx context.Context, vnet string) (*VNetFirewallOptions, error) {
	scope, err := vnetScope(vnet)
	if err != nil {
		return nil, err
	}
	path, _ := scope.path("options")
	var opts VNetFirewallOptions
	if err := c.do(ctx, path, &opts); err != nil {
		return nil, fmt.Errorf("get firewall options%s: %w", scope.describe(), err)
	}
	return &opts, nil
}

// SetVNetFirewallOptions changes the VNet firewall's options: only the fields
// given are sent, Delete resets the options it names.
func (c *Client) SetVNetFirewallOptions(ctx context.Context, vnet string, opts VNetFirewallOptionsUpdate) error {
	scope, err := vnetScope(vnet)
	if err != nil {
		return err
	}
	path, _ := scope.path("options")
	form := url.Values{}
	if opts.Enable != nil {
		form.Set("enable", strconv.Itoa(*opts.Enable))
	}
	if opts.PolicyForward != nil {
		form.Set("policy_forward", *opts.PolicyForward)
	}
	if opts.LogLevelForward != nil {
		form.Set("log_level_forward", *opts.LogLevelForward)
	}
	if len(opts.Delete) > 0 {
		form.Set("delete", strings.Join(opts.Delete, ","))
	}
	if opts.Digest != "" {
		form.Set("digest", opts.Digest)
	}
	// No lock-token: Vnet.pm and RulesBase take none (additionalProperties 0) and lock with
	// lock_vnetfw_conf, not the SDN lock, so ER's token must not be added to the firewall writes.
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("set firewall options%s: %w", scope.describe(), err)
	}
	return nil
}
