package rolling

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/drs"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const gib = int64(1) << 30

// A drain sends a guest only where it fits, counting what the drain already
// sent there; otherwise the OOM killer takes the migration and a resident guest.
func TestSelectTarget_RefusesANodeWithoutRoomForTheGuest(t *testing.T) {
	t.Parallel()
	ha := HAConstraints{loaded: true}
	// pve-01 is the emptier node by guest count, so it wins without a ledger.
	workloads := map[string][]drs.Workload{
		"pve-03": {{VMID: 100, Type: "qemu", Mem: 24 * gib}, {VMID: 101, Type: "qemu", Mem: 16 * gib}},
		"pve-02": {{VMID: 7}, {VMID: 8}},
	}
	ledger := func(free01, free02 int64) MemoryLedger {
		return NewMemoryLedger([]proxmox.NodeListEntry{
			{Node: "pve-01", Status: "online", MaxMem: 128 * gib, Mem: 128*gib - free01},
			{Node: "pve-02", Status: "online", MaxMem: 128 * gib, Mem: 128*gib - free02},
		})
	}
	for _, tt := range []struct {
		name  string
		mem   MemoryLedger
		moved []int // guests booked onto pve-01 before the pick
		want  string
	}{
		{"no ledger checks nothing", nil, nil, "pve-01"},
		{"room on both: the usual pick", ledger(64*gib, 64*gib), nil, "pve-01"},
		{"no room on pve-01", ledger(12*gib, 64*gib), nil, "pve-02"},
		{"room until the drain filled it", ledger(36*gib, 64*gib), []int{101}, "pve-02"},
		{"no room anywhere", ledger(12*gib, 20*gib), nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, vmid := range tt.moved {
				tt.mem.MoveGuest(workloads, GuestSnapshot{VMID: vmid, Type: "qemu"}, "pve-03", "pve-01")
			}
			got, err := SelectTarget(GuestSnapshot{VMID: 100, Type: "qemu"}, "pve-03", []string{"pve-01", "pve-02"}, ha, nil, workloads, tt.mem)
			if tt.want == "" {
				if !errors.Is(err, ErrNoMemoryTarget) {
					t.Fatalf("got %q, %v; want ErrNoMemoryTarget", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

// Both drains pass the ledger and fail a node, naming the cause, when no node
// has room or when Proxmox's migration (for an HA guest, a qmigrate we hold no
// task for) leaves the guest where it was.
func TestDrain_FailsOnNoRoomAndOnAMigrationThatLeftTheGuest(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-02:00000001:00000001:00000001:hamigrate:201:nexara@pve!api:"
	drains := map[string]func(*Orchestrator, *proxmox.Client, db.RollingUpdateJob, db.RollingUpdateNode){
		"startNode": func(o *Orchestrator, c *proxmox.Client, j db.RollingUpdateJob, n db.RollingUpdateNode) {
			o.startNode(context.Background(), c, j, n)
		},
		"resumeDrain": func(o *Orchestrator, c *proxmox.Client, j db.RollingUpdateJob, n db.RollingUpdateNode) {
			o.resumeDrain(context.Background(), c, j, n, []GuestSnapshot{{VMID: 201, Type: "qemu", Status: "running"}})
		},
	}
	for _, tt := range []struct {
		name        string
		pve01Used   string // bytes in use on the only target, of its 32 GiB
		want        string
		wantMigrate bool
	}{
		{"no room", "25769803776", "no valid target for qemu 201: no target node has enough free memory: " +
			"VM 201 needs 16.0 GiB, the most any allowed node has free beyond its reserve is 6.0 GiB (pve-01; ZFS ARC, if any, counts as used)", false},
		{"left on source", "0", "qemu 201 has not moved to pve-01: it is still on pve-02; its migration failed or, " +
			"for an HA guest, may still be queued (see its task log and the HA status)", true},
	} {
		for drainName, drain := range drains {
			t.Run(tt.name+"/"+drainName, func(t *testing.T) {
				t.Parallel()
				want := tt.want
				if drainName == "resumeDrain" {
					want = "resume drain — " + want
				}
				cluster := uuid.New()
				d := &memberDB{t: t, cluster: cluster, members: []string{"pve-02"}, jobStatus: "running", audits: true,
					rowsFor: map[string][][]any{"ListDRSRules": nil}, accept: map[string]int64{
						"SetNodePackagesJSON": 1, "SetNodeGuestsJSON": 1, "SetNodeDrainStarted": 1, "TouchRollingUpdateNode": 1}}
				ha := haStub{resourcesBody: `{"data":[]}`, groupsBody: `{"data":[]}`, rulesBody: `{"data":[]}`}.handler()
				var resourcePolls atomic.Int32
				o, client, sent := engineOn(t, d, nodeVersions(map[string]string{"pve-01": "9.3.1", "pve-02": "9.3.1"},
					func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						write := func(s string) { _, _ = w.Write([]byte(s)) }
						switch r.Method + " " + r.URL.Path {
						case "GET /api2/json/nodes":
							write(`{"data":[{"node":"pve-01","status":"online","maxmem":34359738368,"mem":` + tt.pve01Used + `},` +
								`{"node":"pve-02","status":"online","maxmem":34359738368,"mem":17179869184}]}`)
						case "GET /api2/json/nodes/pve-02/apt/update":
							write(`{"data":[{"Package":"pve-manager","OldVersion":"9.3.1","Version":"9.3.2"}]}`)
						case "GET /api2/json/nodes/pve-02/qemu":
							write(`{"data":[{"vmid":201,"name":"linux02","status":"running","mem":17179869184,"maxmem":17179869184}]}`)
						case "GET /api2/json/nodes/pve-01/qemu", "GET /api2/json/nodes/pve-01/lxc", "GET /api2/json/nodes/pve-02/lxc":
							write(`{"data":[]}`)
						case "GET /api2/json/nodes/pve-02/qemu/201/config":
							write(`{"data":{}}`)
						case "POST /api2/json/nodes/pve-02/qemu/201/migrate":
							write(`{"data":"` + upid + `"}`)
						case "GET /api2/json/nodes/pve-02/tasks/" + upid + "/status":
							write(`{"data":{"status":"stopped","exitstatus":"OK"}}`)
						case "GET /api2/json/cluster/resources":
							// Locked while HA's qmigrate runs, then unlocked where it started.
							lock := map[bool]string{true: "migrate", false: ""}[resourcePolls.Add(1) == 2]
							write(`{"data":[{"type":"qemu","vmid":201,"node":"pve-02","lock":"` + lock + `"}]}`)
						default:
							ha(w, r)
						}
					}))
				o.pollEvery = time.Millisecond
				job := db.RollingUpdateJob{ID: uuid.New(), ClusterID: cluster, Status: "running", DrainGuests: true}
				node := db.RollingUpdateNode{ID: uuid.New(), JobID: job.ID, NodeName: "pve-02", Step: "pending"}

				drain(o, client, job, node)

				migrated := slices.ContainsFunc(sent(), func(s string) bool { return strings.HasSuffix(s, "/migrate") })
				if !slices.Equal(d.failures, []string{want}) || migrated != tt.wantMigrate {
					t.Errorf("failed %q, migrated %v; want %q, %v\nsent %v", d.failures, migrated, want, tt.wantMigrate, sent())
				}
			})
		}
	}
}

// The pre-flight counts memory as the drain does: what guests hold against
// each node's live use and reserve, not summed maxmem, which a ballooned
// cluster exceeds. It also places guests, so two that fit apart may not together.
func TestAnalyzeCapacity_CountsLiveUseAsTheDrainDoes(t *testing.T) {
	t.Parallel()
	const g = 1 << 30
	for _, tt := range []struct {
		name       string
		free       [2]int // GiB free beyond the reserve on pve-02, pve-03
		wantErrors bool
	}{
		// pve-01's guests hold 6 + 6 GiB; pve-02's and pve-03's own each have
		// 16 GiB maxmem, which the old rule took off their free memory.
		{"ballooned guests fit", [2]int{14, 0}, false},
		{"no room for what they hold", [2]int{6, 4}, true},
		{"room for each, not for both", [2]int{8, 4}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			used := func(free int) string { return strconv.Itoa(32*g - 2*g - free*g) } // 32 GiB, 2 GiB reserve
			_, client, _ := engineOn(t, nil, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				write := func(s string) { _, _ = w.Write([]byte(s)) }
				switch r.URL.Path {
				case "/api2/json/nodes":
					write(`{"data":[{"node":"pve-01","status":"online","maxmem":34359738368,"mem":17179869184},` +
						`{"node":"pve-02","status":"online","maxmem":34359738368,"mem":` + used(tt.free[0]) + `},` +
						`{"node":"pve-03","status":"online","maxmem":34359738368,"mem":` + used(tt.free[1]) + `}]}`)
				case "/api2/json/nodes/pve-01/qemu":
					write(`{"data":[{"vmid":101,"name":"linux01","status":"running","mem":6442450944,"maxmem":17179869184},` +
						`{"vmid":102,"name":"linux02","status":"running","mem":6442450944,"maxmem":8589934592}]}`)
				case "/api2/json/nodes/pve-02/qemu", "/api2/json/nodes/pve-03/qemu":
					write(`{"data":[{"vmid":103,"name":"linux03","status":"running","mem":4294967296,"maxmem":17179869184}]}`)
				case "/api2/json/nodes/pve-01/qemu/101/config", "/api2/json/nodes/pve-01/qemu/102/config":
					write(`{"data":{}}`)
				default:
					write(`{"data":[]}`)
				}
			})
			_, hasErrors, err := AnalyzeCapacity(context.Background(), client, []string{"pve-01"}, 1)
			if err != nil || hasErrors != tt.wantErrors {
				t.Fatalf("hasErrors %v, err %v; want %v", hasErrors, err, tt.wantErrors)
			}
		})
	}
}
