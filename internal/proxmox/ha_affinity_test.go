package proxmox

import (
	"maps"
	"reflect"
	"slices"
	"testing"
)

func TestHANodeTargets(t *testing.T) {
	t.Parallel()
	online := []string{"pve-01", "pve-02", "pve-03"}
	for _, tt := range []struct {
		name          string
		rule          HARuleEntry
		failback      bool
		allowed, pref []string
	}{
		{"positive strict with priorities, failback", HARuleEntry{Nodes: "pve-01:2,pve-02:1", Strict: 1}, true, []string{"pve-01", "pve-02"}, []string{"pve-01"}},
		{"positive strict with priorities, no failback", HARuleEntry{Nodes: "pve-01:2,pve-02:1", Strict: 1}, false, []string{"pve-01", "pve-02"}, []string{"pve-01", "pve-02"}},
		{"no affinity key is positive", HARuleEntry{Nodes: "pve-02", Strict: 1}, true, []string{"pve-02"}, []string{"pve-02"}},
		{"positive non-strict keeps the rest at -1", HARuleEntry{Nodes: "pve-01", Affinity: "positive"}, true, online, []string{"pve-01"}},
		{"negative strict is the complement", HARuleEntry{Nodes: "pve-03", Affinity: "negative", Strict: 1}, true, []string{"pve-01", "pve-02"}, []string{"pve-01", "pve-02"}},
		{"negative non-strict keeps the avoided node at -1", HARuleEntry{Nodes: "pve-03", Affinity: "negative"}, true, online, []string{"pve-01", "pve-02"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			allowed, pref := HANodeTargets(tt.rule, online, tt.failback)
			if !reflect.DeepEqual(keys(allowed), sorted(tt.allowed)) || !reflect.DeepEqual(keys(pref), sorted(tt.pref)) {
				t.Fatalf("allowed=%v preferred=%v, want %v / %v", keys(allowed), keys(pref), tt.allowed, tt.pref)
			}
		})
	}
}

func keys(m map[string]bool) []string { return slices.Sorted(maps.Keys(m)) }

func sorted(s []string) []string { return slices.Sorted(slices.Values(s)) }
