// Package restoretest is the portal restore engine's fake Proxmox guest, shared by the engine's and
// Resolve's tests: one fake, in the shapes the real API answers in.
package restoretest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// Node is one guest on a Proxmox node, with the shapes the real API answers in: a rule POST
// goes in at the top of the list, a PUT of options merges and resets what delete names, and
// positions are the list's indices.
type Node struct {
	mu       sync.Mutex
	Cfg      proxmox.VMConfig
	TaskStat string // GetTaskStatus' status
	Exit     string
	Options  map[string]string
	Rules    []proxmox.FirewallRule
	Aliases  []proxmox.FirewallAlias
	Sets     map[string][]proxmox.FirewallIPSetEntry
	Comments map[string]string
	SetCfgs  []map[string]string
	Writes   int // firewall write calls
	FailFW   error
	FailSet  error // what SetVMConfig answers (nothing is written)
	Calls    []string

	Container bool // an LXC guest
	Pending   []proxmox.GuestPendingEntry
	FailPend  error                     // what a read of the pending changes answers instead
	Gone      bool                      // no node holds its configuration
	FailCfg   error                     // what a read of the configuration answers instead
	At        string                    // the one node that holds it, "" for any
	Resources []proxmox.ClusterResource // the cluster's listing
	FailList  error                     // what the listing answers instead
}

// configOn is the configuration as the guest type's own path on the node answers it: for a guest of the
// other type, or one that is not there, the error of a missing file.
func (n *Node) configOn(node string, container bool, vmid int) (proxmox.VMConfig, error) {
	if n.FailCfg != nil {
		return nil, n.FailCfg
	}
	if n.Gone || container != n.Container || n.At != "" && n.At != node {
		return nil, &proxmox.APIError{StatusCode: http.StatusInternalServerError,
			Message: fmt.Sprintf("Configuration file 'nodes/%s/%s/%d.conf' does not exist\n", node, map[bool]string{true: "lxc", false: "qemu-server"}[container], vmid)}
	}
	return n.Cfg, nil
}

func (n *Node) GetClusterResources(context.Context, string) ([]proxmox.ClusterResource, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.Resources, n.FailList
}

func (n *Node) note(s string) { n.Calls = append(n.Calls, s) }

func (n *Node) GetTaskStatus(context.Context, string, string) (*proxmox.TaskStatus, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.note("task")
	return &proxmox.TaskStatus{Status: n.TaskStat, ExitStatus: n.Exit}, nil
}

func (n *Node) GetVMConfig(_ context.Context, node string, vmid int) (proxmox.VMConfig, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.configOn(node, false, vmid)
}

func (n *Node) GetCTConfig(_ context.Context, node string, vmid int) (proxmox.VMConfig, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.configOn(node, true, vmid)
}

func (n *Node) GetGuestPending(context.Context, string, string, int) ([]proxmox.GuestPendingEntry, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.Pending, n.FailPend
}

func (n *Node) SetVMConfig(_ context.Context, node string, vmid int, f map[string]string) error {
	return n.setConfig(node, false, vmid, f)
}

func (n *Node) SetContainerConfig(_ context.Context, node string, vmid int, f map[string]string) error {
	return n.setConfig(node, true, vmid, f)
}

func (n *Node) setConfig(node string, container bool, vmid int, f map[string]string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, err := n.configOn(node, container, vmid); err != nil {
		return err
	}
	n.SetCfgs = append(n.SetCfgs, f)
	if n.FailSet != nil {
		return n.FailSet
	}
	for k, v := range f {
		if k == "delete" {
			for _, d := range splitComma(v) {
				delete(n.Cfg, d)
			}
			continue
		}
		n.Cfg[k] = v
	}
	return nil
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, c := range s {
		if c == ',' {
			out, cur = append(out, cur), ""
			continue
		}
		cur += string(c)
	}
	return append(out, cur)
}

func (n *Node) GetGuestFirewallOptions(_ context.Context, node, guestType string, vmid int) (*proxmox.GuestFirewallOptions, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, err := n.configOn(node, guestType == "lxc", vmid); err != nil {
		return nil, err
	}
	o := &proxmox.GuestFirewallOptions{}
	for k, v := range n.Options {
		b := proxmox.FlexBool(v == "1")
		switch k {
		case "enable":
			o.Enable = &b
		case "dhcp":
			o.DHCP = &b
		case "policy_in":
			o.PolicyIn = v
		case "policy_out":
			o.PolicyOut = v
		}
	}
	return o, nil
}

func (n *Node) SetGuestFirewallOptions(_ context.Context, _, _ string, _ int, o proxmox.GuestFirewallOptionsUpdate) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	if n.FailFW != nil {
		return n.FailFW
	}
	ints := map[string]*int{"enable": o.Enable, "dhcp": o.DHCP}
	for k, v := range ints {
		if v != nil {
			n.Options[k] = map[bool]string{true: "1", false: "0"}[*v != 0]
		}
	}
	if o.PolicyIn != nil {
		n.Options["policy_in"] = *o.PolicyIn
	}
	if o.PolicyOut != nil {
		n.Options["policy_out"] = *o.PolicyOut
	}
	for _, d := range o.Delete {
		delete(n.Options, d)
	}
	return nil
}

func (n *Node) GetVMFirewallRules(context.Context, string, string, int) ([]proxmox.FirewallRule, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := slices.Clone(n.Rules)
	for i := range out {
		out[i].Pos = i
	}
	return out, nil
}

func (n *Node) CreateVMFirewallRule(_ context.Context, _, _ string, _ int, r proxmox.FirewallRuleParams) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	if n.FailFW != nil {
		return n.FailFW
	}
	n.Rules = append([]proxmox.FirewallRule{{Type: r.Type, Action: r.Action, Source: r.Source, Dest: r.Dest, Sport: r.Sport,
		Dport: r.Dport, Proto: r.Proto, Enable: r.Enable, Comment: r.Comment, Macro: r.Macro, Log: r.Log, Iface: r.Iface,
		IcmpType: proxmox.FlexString(r.IcmpType)}}, n.Rules...)
	return nil
}

func (n *Node) DeleteVMFirewallRule(_ context.Context, _, _ string, _ int, pos int, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	if n.FailFW != nil {
		return n.FailFW
	}
	if pos < 0 || pos >= len(n.Rules) {
		return errors.New("no such rule")
	}
	n.Rules = slices.Delete(n.Rules, pos, pos+1)
	return nil
}

func (n *Node) GetFirewallAliasesIn(context.Context, proxmox.FirewallScope) ([]proxmox.FirewallAlias, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.Aliases), nil
}

func (n *Node) CreateFirewallAliasIn(_ context.Context, _ proxmox.FirewallScope, p proxmox.FirewallAliasParams) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	n.Aliases = append(n.Aliases, proxmox.FirewallAlias{Name: p.Name, CIDR: p.CIDR, Comment: p.Comment})
	return nil
}

func (n *Node) UpdateFirewallAliasIn(_ context.Context, _ proxmox.FirewallScope, name string, p proxmox.FirewallAliasUpdate) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	for i := range n.Aliases {
		if n.Aliases[i].Name == name {
			n.Aliases[i].CIDR, n.Aliases[i].Comment = *p.CIDR, *p.Comment
		}
	}
	return nil
}

func (n *Node) DeleteFirewallAliasIn(_ context.Context, _ proxmox.FirewallScope, name, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	n.Aliases = slices.DeleteFunc(n.Aliases, func(a proxmox.FirewallAlias) bool { return a.Name == name })
	return nil
}

func (n *Node) GetFirewallIPSetsIn(context.Context, proxmox.FirewallScope) ([]proxmox.FirewallIPSet, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]proxmox.FirewallIPSet, 0, len(n.Sets))
	for name := range n.Sets {
		out = append(out, proxmox.FirewallIPSet{Name: name, Comment: n.Comments[name]})
	}
	return out, nil
}

func (n *Node) CreateFirewallIPSetIn(_ context.Context, _ proxmox.FirewallScope, name, comment string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	n.Sets[name], n.Comments[name] = nil, comment
	return nil
}

func (n *Node) UpdateFirewallIPSetIn(_ context.Context, _ proxmox.FirewallScope, name string, p proxmox.FirewallIPSetUpdate) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	n.Comments[name] = *p.Comment
	return nil
}

func (n *Node) DeleteFirewallIPSetIn(_ context.Context, _ proxmox.FirewallScope, name string, _ bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	delete(n.Sets, name)
	return nil
}

func (n *Node) GetFirewallIPSetEntriesIn(_ context.Context, _ proxmox.FirewallScope, name string) ([]proxmox.FirewallIPSetEntry, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.Sets[name]), nil
}

func (n *Node) AddFirewallIPSetEntryIn(_ context.Context, _ proxmox.FirewallScope, set string, p proxmox.FirewallIPSetEntryParams) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	// The fidelity row: IPSet.pm resolves a name in an entry (one that does not start like an address)
	// through the guest's aliases and refuses an alias it does not hold.
	if c := p.CIDR[0]; (c < '0' || c > '9') && c != ':' && !slices.ContainsFunc(n.Aliases, func(a proxmox.FirewallAlias) bool { return a.Name == p.CIDR }) {
		return errors.New("no such alias " + p.CIDR)
	}
	e := proxmox.FirewallIPSetEntry{CIDR: p.CIDR, Comment: p.Comment}
	if p.NoMatch != nil {
		e.NoMatch = *p.NoMatch
	}
	n.Sets[set] = append(n.Sets[set], e)
	return nil
}

func (n *Node) UpdateFirewallIPSetEntryIn(_ context.Context, _ proxmox.FirewallScope, set, cidr string, p proxmox.FirewallIPSetEntryUpdate) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	for i := range n.Sets[set] {
		if n.Sets[set][i].CIDR == cidr {
			n.Sets[set][i].NoMatch, n.Sets[set][i].Comment = map[bool]int{true: 1}[p.NoMatch], p.Comment
		}
	}
	return nil
}

func (n *Node) DeleteFirewallIPSetEntryIn(_ context.Context, _ proxmox.FirewallScope, set, cidr, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Writes++
	n.Sets[set] = slices.DeleteFunc(n.Sets[set], func(e proxmox.FirewallIPSetEntry) bool { return e.CIDR == cidr })
	return nil
}

// NewNode is a guest with the given configuration and an empty firewall.
func NewNode(cfg proxmox.VMConfig) *Node {
	return &Node{Cfg: cfg, Options: map[string]string{}, Sets: map[string][]proxmox.FirewallIPSetEntry{},
		Comments: map[string]string{}}
}
