package portalrestore

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// FirewallClient is what reading and writing a guest's firewall needs of the Proxmox client.
type FirewallClient interface {
	GetGuestFirewallOptions(ctx context.Context, node, guestType string, vmid int) (*proxmox.GuestFirewallOptions, error)
	SetGuestFirewallOptions(ctx context.Context, node, guestType string, vmid int, opts proxmox.GuestFirewallOptionsUpdate) error
	GetVMFirewallRules(ctx context.Context, node, guestType string, vmid int) ([]proxmox.FirewallRule, error)
	CreateVMFirewallRule(ctx context.Context, node, guestType string, vmid int, rule proxmox.FirewallRuleParams) error
	DeleteVMFirewallRule(ctx context.Context, node, guestType string, vmid int, pos int, digest string) error
	GetFirewallAliasesIn(ctx context.Context, scope proxmox.FirewallScope) ([]proxmox.FirewallAlias, error)
	CreateFirewallAliasIn(ctx context.Context, scope proxmox.FirewallScope, params proxmox.FirewallAliasParams) error
	UpdateFirewallAliasIn(ctx context.Context, scope proxmox.FirewallScope, name string, params proxmox.FirewallAliasUpdate) error
	DeleteFirewallAliasIn(ctx context.Context, scope proxmox.FirewallScope, name, digest string) error
	GetFirewallIPSetsIn(ctx context.Context, scope proxmox.FirewallScope) ([]proxmox.FirewallIPSet, error)
	CreateFirewallIPSetIn(ctx context.Context, scope proxmox.FirewallScope, name, comment string) error
	UpdateFirewallIPSetIn(ctx context.Context, scope proxmox.FirewallScope, name string, params proxmox.FirewallIPSetUpdate) error
	DeleteFirewallIPSetIn(ctx context.Context, scope proxmox.FirewallScope, name string, force bool) error
	GetFirewallIPSetEntriesIn(ctx context.Context, scope proxmox.FirewallScope, name string) ([]proxmox.FirewallIPSetEntry, error)
	AddFirewallIPSetEntryIn(ctx context.Context, scope proxmox.FirewallScope, setName string, params proxmox.FirewallIPSetEntryParams) error
	UpdateFirewallIPSetEntryIn(ctx context.Context, scope proxmox.FirewallScope, setName, cidr string, params proxmox.FirewallIPSetEntryUpdate) error
	DeleteFirewallIPSetEntryIn(ctx context.Context, scope proxmox.FirewallScope, setName, cidr, digest string) error
}

// Firewall is a guest's firewall as the restore compares and puts it back: its options, its rules
// in order, its aliases and its IP sets with their entries. Positions, digests and the errors
// pve-firewall derives are left out: they follow from the rest.
type Firewall struct {
	Options map[string]string `json:"options"`
	Rules   []FirewallRule    `json:"rules"`
	Aliases []FirewallAlias   `json:"aliases"`
	IPSets  []FirewallIPSet   `json:"ipsets"`
}

// FirewallRule is one rule.
type FirewallRule struct {
	Type     string `json:"type"`
	Action   string `json:"action"`
	Source   string `json:"source,omitempty"`
	Dest     string `json:"dest,omitempty"`
	Sport    string `json:"sport,omitempty"`
	Dport    string `json:"dport,omitempty"`
	Proto    string `json:"proto,omitempty"`
	Enable   int    `json:"enable"`
	Comment  string `json:"comment,omitempty"`
	Macro    string `json:"macro,omitempty"`
	Log      string `json:"log,omitempty"`
	Iface    string `json:"iface,omitempty"`
	IcmpType string `json:"icmp_type,omitempty"`
}

// FirewallAlias is one alias.
type FirewallAlias struct {
	Name    string `json:"name"`
	CIDR    string `json:"cidr"`
	Comment string `json:"comment,omitempty"`
}

// FirewallIPSet is one IP set; its entries are sorted by network.
type FirewallIPSet struct {
	Name    string          `json:"name"`
	Comment string          `json:"comment,omitempty"`
	Entries []FirewallEntry `json:"entries"`
}

// FirewallEntry is one entry of an IP set.
type FirewallEntry struct {
	CIDR    string `json:"cidr"`
	NoMatch int    `json:"nomatch,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// Equal reports whether two firewalls are the same, an absent list being an empty one.
func (f Firewall) Equal(o Firewall) bool {
	return maps.Equal(f.Options, o.Options) && slices.Equal(f.Rules, o.Rules) && slices.Equal(f.Aliases, o.Aliases) &&
		slices.EqualFunc(f.IPSets, o.IPSets, func(a, b FirewallIPSet) bool {
			return a.Name == b.Name && a.Comment == b.Comment && slices.Equal(a.Entries, b.Entries)
		})
}

// optionValues are the options GuestFirewallOptions carries, as the text they are compared and
// written in.
func optionValues(o *proxmox.GuestFirewallOptions) map[string]string {
	out := map[string]string{}
	for k, v := range map[string]*proxmox.FlexBool{"enable": o.Enable, "dhcp": o.DHCP, "ndp": o.NDP, "radv": o.RAdv,
		"macfilter": o.MACFilter, "ipfilter": o.IPFilter} {
		if v != nil {
			out[k] = "0"
			if *v {
				out[k] = "1"
			}
		}
	}
	for k, v := range map[string]string{"policy_in": o.PolicyIn, "policy_out": o.PolicyOut,
		"log_level_in": o.LogLevelIn, "log_level_out": o.LogLevelOut} {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// ReadFirewall reads a guest's whole firewall. Any read that fails fails it: a partial state
// would compare as a difference and be written over.
func ReadFirewall(ctx context.Context, c FirewallClient, node, guestType string, vmid int) (Firewall, error) {
	scope := proxmox.GuestFirewallScope(node, guestType, vmid)
	opts, err := c.GetGuestFirewallOptions(ctx, node, guestType, vmid)
	if err != nil {
		return Firewall{}, fmt.Errorf("read firewall options: %w", err)
	}
	rules, err := c.GetVMFirewallRules(ctx, node, guestType, vmid)
	if err != nil {
		return Firewall{}, fmt.Errorf("read firewall rules: %w", err)
	}
	aliases, err := c.GetFirewallAliasesIn(ctx, scope)
	if err != nil {
		return Firewall{}, fmt.Errorf("read firewall aliases: %w", err)
	}
	sets, err := c.GetFirewallIPSetsIn(ctx, scope)
	if err != nil {
		return Firewall{}, fmt.Errorf("read firewall IP sets: %w", err)
	}
	fw := Firewall{Options: optionValues(opts), Rules: []FirewallRule{}, Aliases: []FirewallAlias{}, IPSets: []FirewallIPSet{}}
	slices.SortStableFunc(rules, func(a, b proxmox.FirewallRule) int { return a.Pos - b.Pos })
	for _, r := range rules {
		fw.Rules = append(fw.Rules, FirewallRule{Type: r.Type, Action: r.Action, Source: r.Source, Dest: r.Dest,
			Sport: r.Sport, Dport: r.Dport, Proto: r.Proto, Enable: r.Enable, Comment: r.Comment, Macro: r.Macro,
			Log: r.Log, Iface: r.Iface, IcmpType: string(r.IcmpType)})
	}
	for _, a := range aliases {
		fw.Aliases = append(fw.Aliases, FirewallAlias{Name: a.Name, CIDR: a.CIDR, Comment: a.Comment})
	}
	slices.SortFunc(fw.Aliases, func(a, b FirewallAlias) int { return cmpString(a.Name, b.Name) })
	for _, s := range sets {
		entries, err := c.GetFirewallIPSetEntriesIn(ctx, scope, s.Name)
		if err != nil {
			return Firewall{}, fmt.Errorf("read firewall IP set entries: %w", err)
		}
		set := FirewallIPSet{Name: s.Name, Comment: s.Comment, Entries: []FirewallEntry{}}
		for _, e := range entries {
			set.Entries = append(set.Entries, FirewallEntry{CIDR: e.CIDR, NoMatch: e.NoMatch, Comment: e.Comment})
		}
		slices.SortFunc(set.Entries, func(a, b FirewallEntry) int { return cmpString(a.CIDR, b.CIDR) })
		fw.IPSets = append(fw.IPSets, set)
	}
	slices.SortFunc(fw.IPSets, func(a, b FirewallIPSet) int { return cmpString(a.Name, b.Name) })
	return fw, nil
}

func cmpString(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// WriteFirewall puts the guest's firewall from have to want, in the order plan §8.4 gives: the
// options, then aliases and IP sets (created and changed first, so a rule can name them), then the
// rules in order, then the sets and aliases want does not have. A rule POST goes in at the top of
// the list, so the rules are rebuilt from the last to the first. It stops at the first failure;
// the caller reads again and compares.
func WriteFirewall(ctx context.Context, c FirewallClient, node, guestType string, vmid int, have, want Firewall) error {
	scope := proxmox.GuestFirewallScope(node, guestType, vmid)
	if err := writeOptions(ctx, c, node, guestType, vmid, have.Options, want.Options); err != nil {
		return err
	}
	// Aliases first: Proxmox refuses an IP set entry that names an alias it does not hold yet.
	if err := writeAliases(ctx, c, scope, have.Aliases, want.Aliases); err != nil {
		return err
	}
	if err := writeSets(ctx, c, scope, have.IPSets, want.IPSets); err != nil {
		return err
	}
	if !slices.Equal(have.Rules, want.Rules) {
		for pos := len(have.Rules) - 1; pos >= 0; pos-- {
			if err := c.DeleteVMFirewallRule(ctx, node, guestType, vmid, pos, ""); err != nil {
				return fmt.Errorf("delete a firewall rule: %w", err)
			}
		}
		for i := len(want.Rules) - 1; i >= 0; i-- {
			r := want.Rules[i]
			if err := c.CreateVMFirewallRule(ctx, node, guestType, vmid, proxmox.FirewallRuleParams{Type: r.Type,
				Action: r.Action, Source: r.Source, Dest: r.Dest, Sport: r.Sport, Dport: r.Dport, Proto: r.Proto,
				Enable: r.Enable, Comment: r.Comment, Macro: r.Macro, Log: r.Log, Iface: r.Iface, IcmpType: r.IcmpType}); err != nil {
				return fmt.Errorf("create a firewall rule: %w", err)
			}
		}
	}
	for _, s := range have.IPSets {
		if !slices.ContainsFunc(want.IPSets, func(w FirewallIPSet) bool { return w.Name == s.Name }) {
			if err := c.DeleteFirewallIPSetIn(ctx, scope, s.Name, true); err != nil {
				return fmt.Errorf("delete a firewall IP set: %w", err)
			}
		}
	}
	for _, a := range have.Aliases {
		if !slices.ContainsFunc(want.Aliases, func(w FirewallAlias) bool { return w.Name == a.Name }) {
			if err := c.DeleteFirewallAliasIn(ctx, scope, a.Name, ""); err != nil {
				return fmt.Errorf("delete a firewall alias: %w", err)
			}
		}
	}
	return nil
}

func writeOptions(ctx context.Context, c FirewallClient, node, guestType string, vmid int, have, want map[string]string) error {
	var up proxmox.GuestFirewallOptionsUpdate
	changed := false
	setInt := func(key string, dst **int) {
		if v, ok := want[key]; ok && (!hasKey(have, key) || v != have[key]) {
			n, err := strconv.Atoi(v)
			if err == nil {
				*dst, changed = &n, true
			}
		}
	}
	setStr := func(key string, dst **string) {
		if v, ok := want[key]; ok && (!hasKey(have, key) || v != have[key]) {
			*dst, changed = &v, true
		}
	}
	setInt("enable", &up.Enable)
	setInt("dhcp", &up.DHCP)
	setInt("ndp", &up.NDP)
	setInt("radv", &up.RAdv)
	setInt("macfilter", &up.MACFilter)
	setInt("ipfilter", &up.IPFilter)
	setStr("policy_in", &up.PolicyIn)
	setStr("policy_out", &up.PolicyOut)
	setStr("log_level_in", &up.LogLevelIn)
	setStr("log_level_out", &up.LogLevelOut)
	for _, k := range slices.Sorted(maps.Keys(have)) {
		if _, ok := want[k]; !ok && slices.Contains(proxmox.GuestFirewallOptionKeys, k) {
			up.Delete, changed = append(up.Delete, k), true
		}
	}
	if !changed {
		return nil
	}
	if err := c.SetGuestFirewallOptions(ctx, node, guestType, vmid, up); err != nil {
		return fmt.Errorf("write the firewall options: %w", err)
	}
	return nil
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

func writeSets(ctx context.Context, c FirewallClient, scope proxmox.FirewallScope, have, want []FirewallIPSet) error {
	for _, w := range want {
		i := slices.IndexFunc(have, func(h FirewallIPSet) bool { return h.Name == w.Name })
		var h FirewallIPSet
		switch {
		case i < 0:
			if err := c.CreateFirewallIPSetIn(ctx, scope, w.Name, w.Comment); err != nil {
				return fmt.Errorf("create a firewall IP set: %w", err)
			}
		default:
			h = have[i]
			if h.Comment != w.Comment {
				cm := w.Comment
				if err := c.UpdateFirewallIPSetIn(ctx, scope, w.Name, proxmox.FirewallIPSetUpdate{Comment: &cm}); err != nil {
					return fmt.Errorf("change a firewall IP set: %w", err)
				}
			}
		}
		for _, he := range h.Entries {
			if !slices.ContainsFunc(w.Entries, func(we FirewallEntry) bool { return we.CIDR == he.CIDR }) {
				if err := c.DeleteFirewallIPSetEntryIn(ctx, scope, w.Name, he.CIDR, ""); err != nil {
					return fmt.Errorf("delete a firewall IP set entry: %w", err)
				}
			}
		}
		for _, we := range w.Entries {
			j := slices.IndexFunc(h.Entries, func(he FirewallEntry) bool { return he.CIDR == we.CIDR })
			switch {
			case j < 0:
				nm := we.NoMatch
				if err := c.AddFirewallIPSetEntryIn(ctx, scope, w.Name, proxmox.FirewallIPSetEntryParams{CIDR: we.CIDR, NoMatch: &nm, Comment: we.Comment}); err != nil {
					return fmt.Errorf("add a firewall IP set entry: %w", err)
				}
			case h.Entries[j] != we:
				if err := c.UpdateFirewallIPSetEntryIn(ctx, scope, w.Name, we.CIDR, proxmox.FirewallIPSetEntryUpdate{NoMatch: we.NoMatch != 0, Comment: we.Comment}); err != nil {
					return fmt.Errorf("change a firewall IP set entry: %w", err)
				}
			}
		}
	}
	return nil
}

func writeAliases(ctx context.Context, c FirewallClient, scope proxmox.FirewallScope, have, want []FirewallAlias) error {
	for _, w := range want {
		i := slices.IndexFunc(have, func(h FirewallAlias) bool { return h.Name == w.Name })
		switch {
		case i < 0:
			if err := c.CreateFirewallAliasIn(ctx, scope, proxmox.FirewallAliasParams{Name: w.Name, CIDR: w.CIDR, Comment: w.Comment}); err != nil {
				return fmt.Errorf("create a firewall alias: %w", err)
			}
		case have[i] != w:
			cidr, cm := w.CIDR, w.Comment
			if err := c.UpdateFirewallAliasIn(ctx, scope, w.Name, proxmox.FirewallAliasUpdate{CIDR: &cidr, Comment: &cm}); err != nil {
				return fmt.Errorf("change a firewall alias: %w", err)
			}
		}
	}
	return nil
}
