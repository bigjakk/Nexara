package drs

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// warnCounter is a slog.Handler that counts records at WARN level or above. It
// backs the assertion that the PVE 9 HA-rules path does not log a warning on
// every DRS evaluation (the original "HA groups migrated to rules" spam).
type warnCounter struct {
	mu    sync.Mutex
	warns int
}

func (h *warnCounter) Enabled(context.Context, slog.Level) bool { return true }
func (h *warnCounter) Handle(_ context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		h.mu.Lock()
		h.warns++
		h.mu.Unlock()
	}
	return nil
}
func (h *warnCounter) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *warnCounter) WithGroup(string) slog.Handler      { return h }

var haOnline = []string{"pve1", "pve2", "pve3"}

const (
	haRulesPath     = "/api2/json/cluster/ha/rules"
	haGroupsPath    = "/api2/json/cluster/ha/groups"
	haResourcesPath = "/api2/json/cluster/ha/resources"
	haStatusPath    = "/api2/json/cluster/ha/status/current"
)

// haTestServer serves the Proxmox HA endpoints from handlers and records which
// paths were requested in the returned sync.Map.
func haTestServer(t *testing.T, handlers map[string]http.HandlerFunc) (*httptest.Server, *sync.Map) {
	t.Helper()
	hit := &sync.Map{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Store(r.URL.Path, true)
		if h, ok := handlers[r.URL.Path]; ok {
			h(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, hit
}

// haData writes v inside the Proxmox {"data": ...} envelope.
func haData(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": v})
}

func newHAClient(t *testing.T, baseURL string) *proxmox.Client {
	t.Helper()
	c, err := proxmox.NewClient(proxmox.ClientConfig{
		BaseURL:     baseURL,
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// TestImportHARules_PVE9RulesUsedAndGroupsNotQueried verifies that when the
// PVE 9+ rules API returns rules, they are imported and the deprecated groups
// endpoint is never touched.
func TestImportHARules_PVE9RulesUsedAndGroupsNotQueried(t *testing.T) {
	srv, hit := haTestServer(t, map[string]http.HandlerFunc{
		haRulesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HARuleEntry{
				{Rule: "pin-100", Type: "node-affinity", Resources: "vm:100", Nodes: "pve1", Strict: 1},
			})
		},
		haResourcesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HAResource{{SID: "vm:100"}})
		},
	})
	e := &Engine{logger: slog.Default()}
	rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
	if err != nil {
		t.Fatalf("importHARules: %v", err)
	}

	if len(rules) != 1 || rules[0].Type != RuleTypePin {
		t.Fatalf("expected 1 pin rule, got %+v", rules)
	}
	if len(rules[0].VMIDs) != 1 || rules[0].VMIDs[0] != 100 {
		t.Fatalf("expected VMID 100, got %+v", rules[0].VMIDs)
	}
	if _, queried := hit.Load(haGroupsPath); queried {
		t.Fatal("legacy /cluster/ha/groups must not be queried on PVE 9")
	}
}

// TestImportHARules_EmptyPVE9RulesDoNotFallBackToGroups is the regression test
// for the dispatch bug: an available-but-empty rules API must not fall through
// to /cluster/ha/groups (which PVE 9 answers with a 500 on every cycle).
func TestImportHARules_EmptyPVE9RulesDoNotFallBackToGroups(t *testing.T) {
	wc := &warnCounter{}
	srv, hit := haTestServer(t, map[string]http.HandlerFunc{
		haRulesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HARuleEntry{}) // PVE 9, no rules defined
		},
	})
	e := &Engine{logger: slog.New(wc)}
	rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
	if err != nil {
		t.Fatalf("importHARules: %v", err)
	}

	if len(rules) != 0 {
		t.Fatalf("expected no rules, got %+v", rules)
	}
	if _, queried := hit.Load(haGroupsPath); queried {
		t.Fatal("an available-but-empty rules API must NOT fall back to /cluster/ha/groups")
	}
	if wc.warns != 0 {
		t.Fatalf("expected no warnings on an empty PVE 9 rule set, got %d", wc.warns)
	}
}

// TestImportHARules_FallsBackToGroupsOnPVE8 verifies the legacy path still runs
// when the rules endpoint is genuinely unavailable (PVE 8).
func TestImportHARules_FallsBackToGroupsOnPVE8(t *testing.T) {
	srv, hit := haTestServer(t, map[string]http.HandlerFunc{
		haRulesPath: func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "not implemented", http.StatusNotImplemented) // PVE 8: no rules API
		},
		haResourcesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HAResource{{SID: "vm:100", Group: "restricted-grp"}})
		},
		haGroupsPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HAGroup{{Group: "restricted-grp", Nodes: "pve1:100,pve2", Restricted: 1}})
		},
	})
	e := &Engine{logger: slog.Default()}
	rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
	if err != nil {
		t.Fatalf("importHARules: %v", err)
	}

	if _, queried := hit.Load(haGroupsPath); !queried {
		t.Fatal("expected fallback to /cluster/ha/groups on PVE 8")
	}
	if len(rules) != 1 || rules[0].Type != RuleTypePin || len(rules[0].VMIDs) != 1 || rules[0].VMIDs[0] != 100 {
		t.Fatalf("expected a legacy pin rule for VM 100, got %+v", rules)
	}
}

// groupsMigrated answers the way PVE 9 soft-disables the groups endpoint.
func groupsMigrated(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data":    nil,
		"message": "cannot index groups: ha groups have been migrated to rules\n",
	})
}

// TestImportHARules_GroupsMigratedErrorIsQuiet: a "migrated to rules" 500 from the legacy groups
// path is PVE saying there are no groups, handled quietly. It is reached through a 501 on the
// rules listing, which no real PVE pairs with that 500 (they are different pve-ha-manager
// versions, and one client asks one node): cheap insurance, not evidence a real PVE takes it.
func TestImportHARules_GroupsMigratedErrorIsQuiet(t *testing.T) {
	wc := &warnCounter{}
	srv, _ := haTestServer(t, map[string]http.HandlerFunc{
		haRulesPath: func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "not implemented", http.StatusNotImplemented)
		},
		haResourcesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HAResource{})
		},
		haGroupsPath: groupsMigrated,
	})
	e := &Engine{logger: slog.New(wc)}
	rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
	if err != nil {
		t.Fatalf("importHARules: %v", err)
	}

	if len(rules) != 0 {
		t.Fatalf("expected no rules, got %+v", rules)
	}
	if wc.warns != 0 {
		t.Fatalf("the 'migrated to rules' response must not warn, got %d", wc.warns)
	}
}

// TestImportHARules_UnreadableRulesAreSurfaced: only "this PVE has no rules" falls back; any
// error once did, and a transient 500 gave an empty rule set, so DRS migrated guests blind to
// every pin (see importHARules). 500/503 could not answer; 404 is a proxy, since no real PVE
// answers 404 here; 403 is a token without the HA privilege. None may touch /cluster/ha/groups,
// the path by which the set came back empty.
func TestImportHARules_UnreadableRulesAreSurfaced(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
	}{
		{"transient server error", http.StatusInternalServerError},
		{"cluster not quorate", http.StatusServiceUnavailable},
		{"a proxy or rewrite answering 404", http.StatusNotFound},
		{"token lacks the HA privilege", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, hit := haTestServer(t, map[string]http.HandlerFunc{
				haRulesPath: func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "nope", tt.status)
				},
				haResourcesPath: func(w http.ResponseWriter, _ *http.Request) {
					haData(w, []proxmox.HAResource{})
				},
				haGroupsPath: groupsMigrated,
			})
			e := &Engine{logger: slog.Default()}
			rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
			if err == nil {
				t.Fatalf("a %d on /cluster/ha/rules read as a cluster with no HA rules (got %+v); DRS would migrate unconstrained", tt.status, rules)
			}
			if rules != nil {
				t.Errorf("rules = %+v alongside the error, want nil", rules)
			}
			if _, queried := hit.Load(haGroupsPath); queried {
				t.Error("fell back to /cluster/ha/groups on a listing that merely failed — only a 501 means this PVE has no rules endpoint")
			}
		})
	}
}

// TestImportHARulesLegacy_UnreadableListingsAreSurfaced holds the same line one
// layer down.
//
// On a genuine PVE 8 the legacy resources + groups pair IS the rule source, and
// it used to warn-and-return-nil on any failure — the identical collapse, with
// the identical consequence: an empty rule set that reads as a cluster with no
// restricted HA groups. "migrated to rules" stays benign because it is an
// answer, not a failure.
func TestImportHARulesLegacy_UnreadableListingsAreSurfaced(t *testing.T) {
	pve8Rules := func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not implemented", http.StatusNotImplemented)
	}
	for _, tt := range []struct {
		name      string
		resources http.HandlerFunc
		groups    http.HandlerFunc
		wantErr   bool
	}{
		{
			name:      "resources listing fails",
			resources: func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) },
			groups: func(w http.ResponseWriter, _ *http.Request) {
				haData(w, []proxmox.HAGroup{})
			},
			wantErr: true,
		},
		{
			name: "groups listing fails for a reason other than the migration",
			resources: func(w http.ResponseWriter, _ *http.Request) {
				haData(w, []proxmox.HAResource{{SID: "vm:100", Group: "restricted-grp"}})
			},
			groups:  func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) },
			wantErr: true,
		},
		{
			name: "groups migrated to rules is an answer, not a failure",
			resources: func(w http.ResponseWriter, _ *http.Request) {
				haData(w, []proxmox.HAResource{})
			},
			groups:  groupsMigrated,
			wantErr: false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := haTestServer(t, map[string]http.HandlerFunc{
				haRulesPath:     pve8Rules,
				haResourcesPath: tt.resources,
				haGroupsPath:    tt.groups,
			})
			e := &Engine{logger: slog.Default()}
			rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
			if tt.wantErr && err == nil {
				t.Fatalf("an unreadable legacy listing read as a cluster with no HA groups (got %+v)", rules)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("importHARules: %v", err)
			}
			if len(rules) != 0 {
				t.Errorf("rules = %+v, want none", rules)
			}
		})
	}
}

// TestImportHARules_NodeAffinityTargets: DRS targets what Proxmox would leave a guest on. An
// avoid rule is no pin to its nodes, priorities pick the top class under failback, and a guest
// with failback off may go to any node at priority >= 0.
func TestImportHARules_NodeAffinityTargets(t *testing.T) {
	t.Parallel()
	zero := 0
	for _, tt := range []struct {
		name string
		rule proxmox.HARuleEntry
		res  proxmox.HAResource
		want []string
	}{
		{"priorities, failback absent", proxmox.HARuleEntry{Nodes: "pve1:2,pve2:1", Strict: 1}, proxmox.HAResource{SID: "vm:100"}, []string{"pve1"}},
		{"priorities, failback 0", proxmox.HARuleEntry{Nodes: "pve1:2,pve2:1", Strict: 1}, proxmox.HAResource{SID: "vm:100", Failback: &zero}, []string{"pve1", "pve2"}},
		{"unreadable resources listing is an error", proxmox.HARuleEntry{Nodes: "pve1", Strict: 1}, proxmox.HAResource{}, nil},
		{"avoid pve3", proxmox.HARuleEntry{Nodes: "pve3", Affinity: "negative", Strict: 1}, proxmox.HAResource{SID: "vm:100"}, []string{"pve1", "pve2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.rule.Rule, tt.rule.Type, tt.rule.Resources = "r1", "node-affinity", "vm:100"
			srv, _ := haTestServer(t, map[string]http.HandlerFunc{
				haRulesPath: func(w http.ResponseWriter, _ *http.Request) { haData(w, []proxmox.HARuleEntry{tt.rule}) },
				haResourcesPath: func(w http.ResponseWriter, _ *http.Request) {
					if tt.want == nil {
						http.Error(w, "boom", http.StatusInternalServerError)
						return
					}
					haData(w, []proxmox.HAResource{tt.res})
				},
			})
			e := &Engine{logger: slog.Default()}
			rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
			if tt.want == nil {
				if err == nil {
					t.Fatalf("an unreadable HA resources listing read as failback on everywhere: %+v", rules)
				}
				return
			}
			if err != nil || len(rules) != 1 {
				t.Fatalf("importHARules = %+v, %v", rules, err)
			}
			if !slices.Equal(rules[0].NodeNames, tt.want) {
				t.Fatalf("targets = %v, want %v", rules[0].NodeNames, tt.want)
			}
		})
	}
}

// A rule check_feasibility faults is dropped by Proxmox's HA stack
// (PVE::HA::Rules::transform), so DRS must not pin by it either. Served in
// PVE's shape (Rules.pm $get_api_ha_rule); the rule beside it proves the
// listing was read.
func TestImportHARules_SkipsARuleProxmoxDrops(t *testing.T) {
	t.Parallel()
	srv, _ := haTestServer(t, map[string]http.HandlerFunc{
		haRulesPath: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[` +
				`{"rule":"rule01","type":"node-affinity","resources":"vm:100","nodes":"pve1","strict":1,` +
				`"affinity":"positive","order":1,"digest":"0a1b",` +
				`"errors":{"resources":["resource 'vm:100' is already used in another node affinity rule"]}},` +
				`{"rule":"rule02","type":"node-affinity","resources":"vm:101","nodes":"pve2","strict":1,` +
				`"affinity":"positive","order":2,"digest":"0a1b"}]}`))
		},
		haResourcesPath: func(w http.ResponseWriter, _ *http.Request) {
			haData(w, []proxmox.HAResource{{SID: "vm:100"}, {SID: "vm:101"}})
		},
	})
	e := &Engine{logger: slog.New(slog.DiscardHandler)}
	rules, err := e.importHARules(context.Background(), newHAClient(t, srv.URL), haOnline, haOnline)
	if err != nil {
		t.Fatalf("importHARules: %v", err)
	}
	if len(rules) != 1 || !slices.Equal(rules[0].VMIDs, []int{101}) {
		t.Fatalf("imported %+v, want only rule02's pin of VM 101", rules)
	}
}
