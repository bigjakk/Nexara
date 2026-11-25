package drs

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// A guest on a node at 9.2.33 or later is never planned onto an older node,
// whose move its source refuses for a guest with a uid; one on an older node
// goes anywhere, as in a rolling update's drain. pve-01 holds VMs 101 and 102,
// and the planner moves 101 when it may.
func TestEvaluate_KeepsGuestsOffNodesThatWouldDropTheirIdentity(t *testing.T) {
	t.Parallel()
	const (
		old = "9.2.32"
		now = "9.3.1"
	)
	for _, tt := range []struct {
		name, v1, v2 string
		want         []int
		wantRefused  []IdentityRefusedNode
	}{
		{"new source, old target", now, old, nil, []IdentityRefusedNode{{Node: "pve-02", Version: old}}},
		{"old source, new target", old, now, []int{101}, nil},
		{"both new", now, now, []int{101}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			handlers := evaluateHandlers()
			handlers[node1QemuPath] = func(w http.ResponseWriter, _ *http.Request) {
				haData(w, []proxmox.VirtualMachine{
					{VMID: 101, Status: "running", CPU: 0.5, CPUs: 4, Mem: 8 << 30, MaxMem: 8 << 30},
					{VMID: 102, Status: "running", CPU: 0.25, CPUs: 4, Mem: 4 << 30, MaxMem: 4 << 30},
				})
			}
			handlers[node1VM102Cfg] = func(w http.ResponseWriter, _ *http.Request) { haData(w, proxmox.VMConfig{}) }
			handlers[node1Version] = nodeVersion(tt.v1)
			handlers[node2Version] = nodeVersion(tt.v2)
			e, _, _ := newEvaluateEngine(t, handlers)

			result, err := e.Evaluate(context.Background(), uuid.New())
			if err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			got := make([]int, 0, len(result.Recommendations))
			for _, r := range result.Recommendations {
				got = append(got, r.VMID)
			}
			if !slices.Equal(got, tt.want) || !slices.Equal(result.IdentityRefusedNodes, tt.wantRefused) {
				t.Errorf("recommended %v with %v refused, want %v with %v", got, result.IdentityRefusedNodes, tt.want, tt.wantRefused)
			}
		})
	}
}
