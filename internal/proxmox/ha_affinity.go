package proxmox

import (
	"strconv"
	"strings"
)

// HANodePriorities returns the effective node -> priority map a node-affinity
// rule gives its resources, over the cluster node set `cluster`. It mirrors
// pve-ha-manager's Rules/NodeAffinity.pm:
//   - a negative rule is inverted first (invert_negative_node_affinity_rules,
//     ~l.390): the complement of the listed nodes at priority 0;
//   - a positive rule lists "node[:priority]", priority defaulting to 0;
//   - a non-strict rule then adds every remaining node at priority -1
//     (plugin_compile, ~l.185-200); a strict one allows nothing else.
//
// An empty affinity is positive (the key is absent on rules from before 5.2.5).
func HANodePriorities(rule HARuleEntry, cluster []string) map[string]int {
	listed := make(map[string]int)
	for _, part := range strings.Split(rule.Nodes, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, prio, _ := strings.Cut(part, ":")
		p := 0
		if v, err := strconv.Atoi(prio); err == nil {
			p = v
		}
		listed[name] = p
	}

	out := make(map[string]int, len(cluster))
	if rule.Affinity == "negative" {
		for _, n := range cluster {
			if _, avoided := listed[n]; !avoided {
				out[n] = 0
			}
		}
	} else {
		for n, p := range listed {
			out[n] = p
		}
	}
	if rule.Strict == 0 {
		for _, n := range cluster {
			if _, ok := out[n]; !ok {
				out[n] = -1
			}
		}
	}
	return out
}

// HANodeTargets mirrors get_node_affinity (NodeAffinity.pm ~l.435): allowed is
// every ONLINE node the rule permits, preferred the highest-priority class
// among them (what HA moves a guest to when failback is on). With failback off
// HA leaves a guest where it is, so preferred is every online allowed node at
// priority >= 0 instead.
func HANodeTargets(rule HARuleEntry, online []string, failback bool) (allowed, preferred map[string]bool) {
	onlineSet := make(map[string]bool, len(online))
	for _, n := range online {
		onlineSet[n] = true
	}
	prios := make(map[string]int)
	for n, p := range HANodePriorities(rule, online) {
		if onlineSet[n] { // get_node_affinity skips offline nodes
			prios[n] = p
		}
	}
	allowed = make(map[string]bool, len(prios))
	preferred = make(map[string]bool, len(prios))
	top, haveTop := 0, false
	for n, p := range prios {
		allowed[n] = true
		if !haveTop || p > top {
			top, haveTop = p, true
		}
	}
	for n, p := range prios {
		if failback && p == top || !failback && p >= 0 {
			preferred[n] = true
		}
	}
	return allowed, preferred
}
