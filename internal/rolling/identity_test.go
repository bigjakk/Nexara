package rolling

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// nodeVersions answers GET /nodes/{node}/version as pve-manager does, from a
// node-to-version map; any other request is refused.
func nodeVersions(versions map[string]string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		node, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api2/json/nodes/"), "/version")
		if v, known := versions[node]; ok && known {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"version":"` + v + `","release":"` + v[:3] + `","repoid":"0123abcd"}}`))
			return
		}
		if next != nil {
			next(w, r)
			return
		}
		http.Error(w, "refused", http.StatusInternalServerError)
	}
}

// A drain leaves out the targets its node refuses for a guest with a uid, and
// fails the node, saying why, when none is left. The usual order, an older node
// drained onto upgraded ones, keeps every target.
func TestDrainTargets_LeaveOutNodesThatWouldDropTheGuestsIdentity(t *testing.T) {
	t.Parallel()
	versions := map[string]string{"pve-01": "9.2.32", "pve-02": "9.3.1", "pve-03": "9.2.32", "pve-04": "9.3.1"}
	for _, tt := range []struct {
		name, source string
		targets      []string
		wantKept     []string
		wantFailure  string
	}{
		{"older node drained", "pve-01", []string{"pve-02", "pve-03"}, []string{"pve-02", "pve-03"}, ""},
		{"upgraded node drained", "pve-02", []string{"pve-01", "pve-04"}, []string{"pve-04"}, ""},
		{"upgraded node, only older targets", "pve-02", []string{"pve-01"}, nil,
			"no available target nodes for migration: pve-01 runs Proxmox VE 9.2.32, and a guest on pve-02 needs 9.2.33 or later to keep its identity"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o, client, _ := engineOn(t, &memberDB{t: t}, nodeVersions(versions, nil))

			kept, failure := o.drainTargets(context.Background(), client, tt.source, tt.targets)
			if !slices.Equal(kept, tt.wantKept) || failure != tt.wantFailure {
				t.Errorf("kept %v, failure %q; want %v, %q", kept, failure, tt.wantKept, tt.wantFailure)
			}
		})
	}
}

// Both drains choose their targets through drainTargets: an upgraded node whose
// only other node is older fails with the reason, and nothing is migrated.
func TestDrain_FailsANodeWhoseTargetsWouldDropTheGuestsIdentity(t *testing.T) {
	t.Parallel()
	const reason = "no available target nodes for migration: pve-01 runs Proxmox VE 9.2.32, " +
		"and a guest on pve-02 needs 9.2.33 or later to keep its identity"
	for _, tt := range []struct {
		name  string
		drain func(*Orchestrator, *proxmox.Client, db.RollingUpdateJob, db.RollingUpdateNode)
		want  string
	}{
		{"startNode", func(o *Orchestrator, c *proxmox.Client, j db.RollingUpdateJob, n db.RollingUpdateNode) {
			o.startNode(context.Background(), c, j, n)
		}, reason},
		{"resumeDrain", func(o *Orchestrator, c *proxmox.Client, j db.RollingUpdateJob, n db.RollingUpdateNode) {
			o.resumeDrain(context.Background(), c, j, n, []GuestSnapshot{{VMID: 201, Type: "qemu"}})
		}, "resume drain — " + reason},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cluster := uuid.New()
			d := &memberDB{t: t, cluster: cluster, members: []string{"pve-02"}, jobStatus: "running", accept: map[string]int64{
				"SetNodePackagesJSON": 1, "SetNodeGuestsJSON": 1, "SetNodeDrainStarted": 1, "TouchRollingUpdateNode": 1}}
			o, client, sent := engineOn(t, d, nodeVersions(map[string]string{"pve-01": "9.2.32", "pve-02": "9.3.1"},
				func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.Method + " " + r.URL.Path {
					case "GET /api2/json/nodes":
						_, _ = w.Write([]byte(`{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`))
					case "GET /api2/json/nodes/pve-02/apt/update":
						_, _ = w.Write([]byte(`{"data":[{"Package":"pve-manager","OldVersion":"9.3.1","Version":"9.3.2"}]}`))
					case "GET /api2/json/nodes/pve-02/qemu":
						_, _ = w.Write([]byte(`{"data":[{"vmid":201,"name":"linux02","status":"running"}]}`))
					case "GET /api2/json/nodes/pve-02/lxc", "GET /api2/json/cluster/ha/rules":
						_, _ = w.Write([]byte(`{"data":[]}`))
					default:
						http.Error(w, "refused", http.StatusInternalServerError)
					}
				}))
			job := db.RollingUpdateJob{ID: uuid.New(), ClusterID: cluster, Status: "running", DrainGuests: true}
			node := db.RollingUpdateNode{ID: uuid.New(), JobID: job.ID, NodeName: "pve-02", Step: "pending"}

			tt.drain(o, client, job, node)

			migrated := slices.ContainsFunc(sent(), func(s string) bool { return strings.HasSuffix(s, "/migrate") })
			if !slices.Equal(d.failures, []string{tt.want}) || migrated {
				t.Errorf("failed %q after sending %v; want %q and no migration", d.failures, sent(), tt.want)
			}
		})
	}
}

// The pre-flight applies the same rule: an upgraded node whose targets all run
// older releases, as in the canary pattern, is blocked; drained after the older
// node, which is upgraded by then, it is not.
func TestAnalyzeHAConstraints_ReportsANodeTheIdentityRuleLeavesNoTarget(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		drain []string
		want  []string
	}{
		{"upgraded node, older targets", []string{"pve-01"}, []string{"No available target nodes when draining pve-01: " +
			"pve-02 runs Proxmox VE 9.2.32, and a guest on pve-01 needs 9.2.33 or later to keep its identity"}},
		{"drained after the older node", []string{"pve-02", "pve-01"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ha := haStub{resourcesBody: `{"data":[]}`, groupsBody: `{"data":[]}`, rulesBody: `{"data":[]}`}
			_, client, _ := engineOn(t, nil, nodeVersions(map[string]string{"pve-01": "9.3.1", "pve-02": "9.2.32"},
				func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/api2/json/nodes":
						_, _ = w.Write([]byte(`{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`))
					case "/api2/json/nodes/pve-01/qemu":
						_, _ = w.Write([]byte(`{"data":[{"vmid":101,"name":"linux01","status":"running"}]}`))
					case "/api2/json/nodes/pve-02/qemu":
						_, _ = w.Write([]byte(`{"data":[{"vmid":102,"name":"linux02","status":"running"}]}`))
					case "/api2/json/nodes/pve-01/lxc", "/api2/json/nodes/pve-02/lxc":
						_, _ = w.Write([]byte(`{"data":[]}`))
					default:
						ha.handler()(w, r)
					}
				}))
			q := db.New(&memberDB{t: t, rowsFor: map[string][][]any{"ListDRSRules": {}}})

			report, err := AnalyzeHAConstraints(context.Background(), client, q, uuid.New(), tt.drain)
			if err != nil {
				t.Fatalf("AnalyzeHAConstraints: %v", err)
			}
			var got []string
			for _, c := range report.Conflicts {
				if c.Severity == "error" {
					got = append(got, c.Message)
				}
			}
			if !slices.Equal(got, tt.want) || report.HasErrors != (tt.want != nil) {
				t.Errorf("errors %q (has_errors %v), want %q", got, report.HasErrors, tt.want)
			}
		})
	}
}

// A node whose upgrade left it below 9.2.33 takes back no guest from a node at
// 9.2.33 or later, whose migration would refuse one with a uid.
func TestRestore_LeavesAGuestWhoseSourceRefusesThisNode(t *testing.T) {
	t.Parallel()
	d := &memberDB{t: t, jobStatus: "running", accept: map[string]int64{"SetNodeRestoreStarted": 1, "SetNodeRestoreCompleted": 1}}
	o, client, sent := engineOn(t, d, nodeVersions(map[string]string{"pve-01": "9.2.32", "pve-02": "9.3.1"},
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api2/json/nodes":
				_, _ = w.Write([]byte(`{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`))
			case "/api2/json/nodes/pve-02/qemu":
				_, _ = w.Write([]byte(`{"data":[{"vmid":101,"status":"running"}]}`))
			default:
				http.Error(w, "refused", http.StatusInternalServerError)
			}
		}))
	job := db.RollingUpdateJob{ID: uuid.New(), Status: "running", AutoRestoreGuests: true, WithLocalDisks: true}
	node := db.RollingUpdateNode{ID: uuid.New(), JobID: job.ID, NodeName: "pve-01", Step: "health_check",
		GuestsJson: []byte(`[{"vmid":101,"type":"qemu"}]`), StoppedPassthroughJson: []byte(`[]`)}

	o.advanceHealthCheck(context.Background(), client, job, node)

	if slices.Contains(sent(), "POST /api2/json/nodes/pve-02/qemu/101/migrate") || !slices.Contains(d.writes, "SetNodeRestoreCompleted") {
		t.Errorf("sent %v, wrote %v; want no migration and the restore completed", sent(), d.writes)
	}
}
