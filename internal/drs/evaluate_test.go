package drs

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Evaluate must ABORT on its three listings; the helpers' own tests prove nothing about the
// caller. The realistic regression is not a discard (the rolling guard catches that) but a
// checked error logged and proceeded past with an empty map, which reads as careful and passes
// the static guard: these make that edit go red, and pin that a failed Evaluate leaves nothing
// behind (assertStoppedAtTheGate).

// stubEvalQueries stands in for *db.Queries so Evaluate can run without a
// database. Both methods are reads; the call counts are what let the tests
// tell how FAR the evaluation got before it gave up.
type stubEvalQueries struct {
	cfg         db.DrsConfig
	rules       []db.DrsRule
	failures    []db.ListDRSMigrationFailuresRow
	failuresErr error
	cfgCalls    int
	rulesCalls  int
}

func (s *stubEvalQueries) GetDRSConfig(context.Context, uuid.UUID) (db.DrsConfig, error) {
	s.cfgCalls++
	return s.cfg, nil
}

func (s *stubEvalQueries) ListDRSRules(context.Context, uuid.UUID) ([]db.DrsRule, error) {
	s.rulesCalls++
	return s.rules, nil
}

func (s *stubEvalQueries) ListDRSMigrationFailures(context.Context, uuid.UUID) ([]db.ListDRSMigrationFailuresRow, error) {
	return s.failures, s.failuresErr
}

const (
	nodesPath       = "/api2/json/nodes"
	node1QemuPath   = "/api2/json/nodes/pve-01/qemu"
	node1LxcPath    = "/api2/json/nodes/pve-01/lxc"
	node1TasksPath  = "/api2/json/nodes/pve-01/tasks"
	node1VMCfgPath  = "/api2/json/nodes/pve-01/qemu/101/config"
	node1VMMigrate  = "/api2/json/nodes/pve-01/qemu/101/migrate"
	node1Version    = "/api2/json/nodes/pve-01/version"
	node2Version    = "/api2/json/nodes/pve-02/version"
	node2QemuPath   = "/api2/json/nodes/pve-02/qemu"
	node2LxcPath    = "/api2/json/nodes/pve-02/lxc"
	node2TasksPath  = "/api2/json/nodes/pve-02/tasks"
	resourcesPath   = "/api2/json/cluster/resources"
	evalThreshold   = 0.15
	evalGuestVMID   = 101
	evalGuestName   = "linux01"
	evalNodeMaxCPU  = 8
	evalNodeMaxMem  = 16 << 30
	evalGuestMemory = 8 << 30
)

// evaluateHandlers serves every read a healthy Evaluate makes; a test breaks exactly one. The
// cluster is deliberately imbalanced: a balanced one returns before ListDRSRules on every path,
// so "the rules were never read" would hold either way, while here the control does read them.
// Mode is advisory so the fail-open /cluster/options check stays off the path.
func evaluateHandlers() map[string]http.HandlerFunc {
	empty := func(w http.ResponseWriter, _ *http.Request) { haData(w, []struct{}{}) }
	return map[string]http.HandlerFunc{
		nodesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.NodeListEntry{
				{Node: "pve-01", Status: "online", MaxCPU: evalNodeMaxCPU, MaxMem: evalNodeMaxMem},
				{Node: "pve-02", Status: "online", MaxCPU: evalNodeMaxCPU, MaxMem: evalNodeMaxMem},
			})
		},
		node1QemuPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.VirtualMachine{{
				VMID: evalGuestVMID, Name: evalGuestName, Status: "running",
				CPU: 0.5, CPUs: 4, Mem: evalGuestMemory, MaxMem: evalGuestMemory,
			}})
		},
		// detectPassthrough reads every running QEMU guest's config. Empty =
		// no hostpci/usb entries, so the guest stays migratable.
		node1VMCfgPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, proxmox.VMConfig{})
		},
		// pinLocalDiskGuests reads every movable VM's migration preconditions,
		// and the identity rule each node's version.
		node1VMMigrate: runningWithLocalDisks(),
		node1Version:   nodeVersion("9.3.1"),
		node2Version:   nodeVersion("9.3.1"),
		node1LxcPath:   empty,
		node1TasksPath: empty,
		node2QemuPath:  empty,
		node2LxcPath:   empty,
		node2TasksPath: empty,
		haStatusPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HAStatusEntry{
				{ID: "quorum", Type: "quorum", Status: "OK"},
				{ID: "lrm:pve-01", Type: "lrm", Node: "pve-01", Status: "pve-01 (idle, Wed Apr 29 07:55:26 2026)"},
				{ID: "lrm:pve-02", Type: "lrm", Node: "pve-02", Status: "pve-02 (active, watchdog active, Wed Apr 29 07:55:26 2026)"},
			})
		},
		haRulesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HARuleEntry{})
		},
		haResourcesPath: empty,
		resourcesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.ClusterResource{{Type: "qemu", VMID: evalGuestVMID, CPU: 0.5}})
		},
	}
}

// runningWithLocalDisks answers GET …/qemu/{vmid}/migrate as qemu-server does for
// a running VM with these volumes on storage that is not shared (none: shared only).
func runningWithLocalDisks(volids ...string) http.HandlerFunc {
	disks := make([]map[string]any, 0, len(volids))
	for _, v := range volids {
		disks = append(disks, map[string]any{"volid": v, "cdrom": 0, "is_unused": 0, "is_attached": 1})
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		haData(w, map[string]any{"running": 1, "local_disks": disks, "local_resources": []string{}})
	}
}

// nodeVersion answers GET /nodes/{node}/version as pve-manager does.
func nodeVersion(version string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		haData(w, map[string]string{"version": version, "release": version[:3], "repoid": "0123abcd"})
	}
}

// newEvaluateEngine wires an Engine to handlers through the two seams that
// exist for this: evalReads for the config/rule reads, newClient for the
// Proxmox side. Returns the engine, the query stub, and the set of paths the
// server was asked for.
func newEvaluateEngine(t *testing.T, handlers map[string]http.HandlerFunc) (*Engine, *stubEvalQueries, *sync.Map) {
	t.Helper()

	// Every endpoint Evaluate reaches must be read with GET. Asserting it at
	// the wire is what makes "Evaluate writes nothing to Proxmox" a tested
	// claim rather than a reading of the code. Errorf, not Fatalf: this runs
	// on the server's goroutine, where FailNow is not allowed.
	guarded := make(map[string]http.HandlerFunc, len(handlers))
	for path, h := range handlers {
		guarded[path] = func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Errorf("Evaluate sent %s %s; evaluation must only read", r.Method, r.URL.Path)
			}
			h(w, r)
		}
	}

	srv, hit := haTestServer(t, guarded)
	client := newHAClient(t, srv.URL)
	q := &stubEvalQueries{cfg: db.DrsConfig{
		Enabled:            true,
		Mode:               "advisory",
		Weights:            json.RawMessage(`{"cpu":0.3,"memory":0.7}`),
		ImbalanceThreshold: evalThreshold,
		IncludeContainers:  true,
	}}
	e := &Engine{
		logger:    slog.New(slog.DiscardHandler),
		evalReads: q,
		newClient: func(context.Context, uuid.UUID) (*proxmox.Client, error) { return client, nil },
	}
	return e, q, hit
}

// assertOnlyReadEndpoints checks Evaluate asked Proxmox for nothing outside
// the read endpoints the fixture serves. haTestServer records a path before
// dispatching it, so a request to anything unregistered — a migration POST, or
// the deprecated /cluster/ha/groups fallback — shows up here even though it
// was answered with a 404.
func assertOnlyReadEndpoints(t *testing.T, hit *sync.Map, allowed map[string]http.HandlerFunc) {
	t.Helper()
	var unexpected []string
	hit.Range(func(k, _ any) bool {
		path, _ := k.(string)
		if _, ok := allowed[path]; !ok {
			unexpected = append(unexpected, path)
		}
		return true
	})
	if len(unexpected) > 0 {
		sort.Strings(unexpected)
		t.Errorf("Evaluate touched Proxmox endpoints outside the read set: %v", unexpected)
	}
}

// assertStoppedAtTheGate: a failed Evaluate stopped where it said and left nothing behind. Every
// Proxmox call is a GET (assertOnlyReadEndpoints) and every database surface a read. The rule
// read catches the other way to lose a gate: recording the error, planning on, and returning it
// at the end, having planned against the rules the gate was there to refuse.
func assertStoppedAtTheGate(t *testing.T, q *stubEvalQueries, hit *sync.Map, allowed map[string]http.HandlerFunc) {
	t.Helper()
	if q.rulesCalls != 0 {
		t.Errorf("Evaluate went on to read DRS rules (%d times) after a safety gate failed; it should have stopped at the gate", q.rulesCalls)
	}
	assertOnlyReadEndpoints(t, hit, allowed)
}

// TestNewEngine_WiresEvalReadsAndLeavesTheClientSeamUnset pins the two halves
// of the seam contract that the tests below cannot see, because they build the
// Engine by struct literal and never call NewEngine.
//
// newClient == nil is the load-bearing one. It is the only thing keeping the
// branch this file's fixture takes out of production: an Engine that shipped
// with it set would bypass the Proxmox client cache entirely — silently, since
// createClient would still hand back a working client.
func TestNewEngine_WiresEvalReadsAndLeavesTheClientSeamUnset(t *testing.T) {
	// A real (unconnected) *db.Queries, not a nil one: assigning a nil
	// pointer to an interface yields a non-nil interface, which would make
	// the evalReads check below pass without proving anything.
	e := NewEngine(db.New(nil), "", slog.New(slog.DiscardHandler))
	if e.evalReads == nil {
		t.Error("NewEngine left evalReads nil; Evaluate would nil-deref on every cluster")
	}
	if e.newClient != nil {
		t.Error("NewEngine assigned newClient; production would bypass the Proxmox client cache")
	}
}

// TestEvaluate_StopsOnAnUnreadableHAStatus is gate 1 at the caller: an
// unreadable /cluster/ha/status/current must end the evaluation. Swallowing it
// for an empty skip set makes every node look eligible, including the one
// Proxmox HA is evacuating for reboot.
func TestEvaluate_StopsOnAnUnreadableHAStatus(t *testing.T) {
	handlers := evaluateHandlers()
	handlers[haStatusPath] = func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}

	e, q, hit := newEvaluateEngine(t, handlers)
	result, err := e.Evaluate(context.Background(), uuid.New())
	if err == nil {
		t.Fatalf("an unreadable HA status was swallowed; Evaluate returned %+v and DRS would plan against a cleared maintenance filter", result)
	}
	if result != nil {
		t.Errorf("result = %+v alongside the error, want nil", result)
	}
	if !strings.Contains(err.Error(), "HA status") {
		t.Errorf("error %q does not name the HA status read it came from", err)
	}
	assertStoppedAtTheGate(t, q, hit, handlers)
}

// TestEvaluate_StopsWhenNoHALRMStateParses is gate 2 at the caller. The read
// succeeds here — this is the format-change signature, where every LRM entry
// decodes and none of them yields a state. classifyHAEntries counts an
// unparseable state as healthy, so all-unparseable produces a skip set that is
// byte-identical to a healthy cluster's; only Evaluate failing tells them
// apart.
func TestEvaluate_StopsWhenNoHALRMStateParses(t *testing.T) {
	handlers := evaluateHandlers()
	handlers[haStatusPath] = func(w http.ResponseWriter, _ *http.Request) {
		// Bare tokens: the "<node> (<state>, ...)" form gone.
		haData(w, []proxmox.HAStatusEntry{
			{ID: "lrm:pve-01", Type: "lrm", Node: "pve-01", Status: "active"},
			{ID: "lrm:pve-02", Type: "lrm", Node: "pve-02", Status: "maintenance"},
		})
	}

	e, q, hit := newEvaluateEngine(t, handlers)
	result, err := e.Evaluate(context.Background(), uuid.New())
	if err == nil {
		t.Fatalf("an HA status in which nothing parsed was read as a healthy cluster; Evaluate returned %+v", result)
	}
	if result != nil {
		t.Errorf("result = %+v alongside the error, want nil", result)
	}
	if !strings.Contains(err.Error(), "LRM") {
		t.Errorf("error %q does not name the unparseable LRM entries it came from", err)
	}
	assertStoppedAtTheGate(t, q, hit, handlers)
}

// TestEvaluate_StopsOnAnUnreadableHARuleListing is gate 3 at the caller. An
// empty rule set is what a cluster with no affinity rules looks like, so
// proceeding on an unreadable listing is how DRS migrates a guest off its
// node-affinity pin, or onto the node holding its anti-affinity partner, with
// nothing in the log.
func TestEvaluate_StopsOnAnUnreadableHARuleListing(t *testing.T) {
	handlers := evaluateHandlers()
	handlers[haRulesPath] = func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}

	e, q, hit := newEvaluateEngine(t, handlers)
	result, err := e.Evaluate(context.Background(), uuid.New())
	if err == nil {
		t.Fatalf("an unreadable HA rule listing was swallowed; Evaluate returned %+v and DRS would plan with every pin invisible to it", result)
	}
	if result != nil {
		t.Errorf("result = %+v alongside the error, want nil", result)
	}
	if !strings.Contains(err.Error(), "import HA rules") {
		t.Errorf("error %q does not name the HA rule import it came from", err)
	}
	// A 500 is not a PVE-too-old 501, so it must not fall through to the
	// deprecated groups endpoint — assertStoppedAtTheGate catches that, since
	// /cluster/ha/groups is not in the fixture's read set.
	assertStoppedAtTheGate(t, q, hit, handlers)
}

// TestEvaluate_CompletesWhenEveryListingReads is the control, and it carries
// two loads. Without it the three tests above could pass for any reason at all
// — a 404 on /nodes, a client never built — and would keep passing with the
// gates deleted; asserting both guarded listings were actually requested is
// what rules that out. It is also what makes the rule read in
// assertStoppedAtTheGate mean something: this fixture reaches ListDRSRules on
// the successful path, so the error paths not reaching it is the gate's doing.
func TestEvaluate_CompletesWhenEveryListingReads(t *testing.T) {
	handlers := evaluateHandlers()
	e, q, hit := newEvaluateEngine(t, handlers)
	var log bytes.Buffer
	e.logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))

	result, err := e.Evaluate(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("Evaluate on a fixture where every listing reads: %v", err)
	}
	if result == nil {
		t.Fatal("result = nil on a cluster with DRS enabled")
	}
	if q.cfgCalls != 1 {
		t.Errorf("GetDRSConfig called %d times, want 1", q.cfgCalls)
	}
	if q.rulesCalls != 1 {
		t.Fatalf("ListDRSRules called %d times, want 1; the fixture no longer reaches the rule read, which leaves assertStoppedAtTheGate asserting nothing", q.rulesCalls)
	}
	for _, path := range []string{haStatusPath, haRulesPath} {
		if _, queried := hit.Load(path); !queried {
			t.Errorf("%s was never requested; the gate under test is not on Evaluate's path", path)
		}
	}
	if result.Imbalance <= evalThreshold {
		t.Errorf("imbalance = %v, want above the %v threshold so the planner is reached", result.Imbalance, evalThreshold)
	}
	// It runs every minute or so, and what it reads was most of the server log.
	if !strings.Contains(log.String(), "cluster imbalanced") || strings.Contains(log.String(), "level=INFO") {
		t.Errorf("an evaluation says what it reads at debug, and nothing at info:\n%s", log.String())
	}
	assertOnlyReadEndpoints(t, hit, handlers)
}

// A fresh pveproxy worker lists every running guest's CPU as 0, which scores
// the node CPU-idle and can make it the planner's preferred target. pvestatd's
// /cluster/resources figure stands in, for the VM and the container alike.
func TestEvaluate_ScoresGuestCPUFromResourcesWhenTheListReadsZero(t *testing.T) {
	t.Parallel()
	handlers := evaluateHandlers()
	handlers[node1QemuPath] = func(w http.ResponseWriter, _ *http.Request) {
		haData(w, []proxmox.VirtualMachine{{
			VMID: evalGuestVMID, Name: evalGuestName, Status: "running",
			CPU: 0, CPUs: 4, Mem: evalGuestMemory, MaxMem: evalGuestMemory,
		}})
	}
	handlers[node1LxcPath] = func(w http.ResponseWriter, _ *http.Request) {
		haData(w, []proxmox.Container{{VMID: 151, Name: "linux151", Status: "running", CPU: 0, CPUs: 2}})
	}
	handlers[resourcesPath] = func(w http.ResponseWriter, _ *http.Request) {
		haData(w, []proxmox.ClusterResource{
			{Type: "qemu", VMID: evalGuestVMID, CPU: 0.5}, {Type: "lxc", VMID: 151, CPU: 0.5},
		})
	}

	e, _, _ := newEvaluateEngine(t, handlers)
	result, err := e.Evaluate(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	// (0.5 of VM 101's 4 CPUs + 0.5 of CT 151's 2) over pve-01's 8.
	if got := result.NodeScores["pve-01"].CPULoad; got != 0.375 {
		t.Errorf("pve-01 CPULoad = %v, want 0.375 from /cluster/resources", got)
	}
}

// A weight of 1e200 stored before the API refused it made every imbalance +Inf,
// which the evaluate response cannot encode. Evaluate plans with the defaults.
func TestEvaluate_PlansWithDefaultWeightsWhenTheStoredOnesAreOutOfRange(t *testing.T) {
	t.Parallel()
	e, q, _ := newEvaluateEngine(t, evaluateHandlers())
	q.cfg.Weights = json.RawMessage(`{"cpu":1e200,"memory":1e200}`)
	result, err := e.Evaluate(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if result.Weights != DefaultWeights() || math.IsInf(result.Imbalance, 0) || math.IsNaN(result.Imbalance) {
		t.Errorf("weights %+v, imbalance %v; want the defaults and a finite imbalance", result.Weights, result.Imbalance)
	}
}

// A guest whose HA resource has auto-rebalance 0 is one Proxmox's own
// rebalancing never moves, so automatic mode leaves it in place and says so;
// advisory mode still recommends it, the move being the operator's. Two such
// guests on pve-01 and none on pve-02, in PVE's raw resource shape.
func TestEvaluate_AutomaticModeLeavesAutoRebalanceOffGuests(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		mode   string
		moves  bool
		pinned []int
	}{
		{"automatic", false, []int{101, 102}},
		{"advisory", true, nil},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			t.Parallel()
			handlers := evaluateHandlers()
			handlers[node1QemuPath] = func(w http.ResponseWriter, _ *http.Request) {
				haData(w, []proxmox.VirtualMachine{
					{VMID: 101, Name: "linux01", Status: "running", CPU: 0.25, CPUs: 2, Mem: 4 << 30, MaxMem: 4 << 30},
					{VMID: 102, Name: "linux02", Status: "running", CPU: 0.25, CPUs: 2, Mem: 4 << 30, MaxMem: 4 << 30},
				})
			}
			handlers["/api2/json/nodes/pve-01/qemu/102/config"] = handlers[node1VMCfgPath]
			handlers["/api2/json/nodes/pve-01/qemu/102/migrate"] = runningWithLocalDisks()
			handlers["/api2/json/cluster/options"] = func(w http.ResponseWriter, _ *http.Request) { haData(w, map[string]any{}) }
			handlers[haResourcesPath] = func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[` +
					`{"sid":"vm:101","type":"vm","state":"started","auto-rebalance":0,"digest":"0a1b"},` +
					`{"sid":"vm:102","type":"vm","state":"started","auto-rebalance":0,"digest":"0a1b"}]}`))
			}
			e, q, _ := newEvaluateEngine(t, handlers)
			q.cfg.Mode = tt.mode

			result, err := e.Evaluate(context.Background(), uuid.New())
			if err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			if got := len(result.Recommendations) > 0; got != tt.moves {
				t.Errorf("recommended %+v; want a move: %v", result.Recommendations, tt.moves)
			}
			if !slices.Equal(result.AutoRebalanceOffVMIDs, tt.pinned) {
				t.Errorf("AutoRebalanceOffVMIDs = %v, want %v", result.AutoRebalanceOffVMIDs, tt.pinned)
			}
		})
	}
}
