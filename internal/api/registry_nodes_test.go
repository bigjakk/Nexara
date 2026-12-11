package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// These tests drive the REAL declarations — the ones setupRoutes mounts —
// rather than a fixture shaped like them, so a change to registry_nodes.go
// that quietly loosened a parameter would show up here.

// nodeRouteCount is how many endpoints registerNodeEndpoints declares. See
// vmRouteCount in registry_vms_test.go for why the registry total is a sum
// of per-domain constants rather than one number.
//
// It is the 38 routes migrated from hand-placed checks
// (nodeLegacyPermissions) plus the 8 routes declared from the start
// (nodeAddedPermissions): the node options and notes routes, the two
// memory-module routes, the directory destroy and the live status and
// subscription reads.
const nodeRouteCount = 46

const (
	testNodeRowID = "5c4b3a29-1817-4655-9443-000000000038"
	testNodeName  = "pve-01"
)

// nodeRoute renders one node route's path with the test ids substituted.
func nodeRoute(path string) string {
	return strings.NewReplacer(
		":cluster_id", testClusterID,
		":node_id", testNodeRowID,
		":node_name", testNodeName,
		":pool_name", "store01",
		":vg_name", "store02",
		":service", "pveproxy",
		":action", "restart",
		":pos", "0",
	).Replace(path)
}

// nodeLegacyPermissions is what each handler checked with a hand-placed call BEFORE Phase 6d,
// transcribed from `git show HEAD:` over the six NodeHandler files at commit be1379f: 38
// requireClusterPerm calls across 38 handlers, one each, every one hoisting (nothing here is
// Deferred, Advisory, Public, SelfService or global). The support bundle (manage:node) and the
// five firewall routes (gated on a :firewall resource) are the entries that are NOT :node. It
// is a HISTORICAL RECORD of what the handlers enforced, not of what the registry should
// declare: :firewall was never in the permission catalogue, so those five 403'd every caller
// until they were repointed to :network, which nodeIntendedPermissionChanges records.
// Rewriting a row to match a new declaration would freeze a regression under the name of the
// test meant to catch it; add to the divergence map instead.
var nodeLegacyPermissions = map[string]string{
	"GET /api/v1/clusters/:cluster_id/nodes":                                        "view:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_id/disks":                         "view:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_id/network-interfaces":            "view:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_id/pci-devices":                   "view:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/dns":                         "view:node",
	"PUT /api/v1/clusters/:cluster_id/nodes/:node_name/dns":                         "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/time":                        "view:node",
	"PUT /api/v1/clusters/:cluster_id/nodes/:node_name/time":                        "manage:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/shutdown":                   "manage:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/reboot":                     "manage:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/maintenance":                "manage:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/evacuate":                   "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/list":                  "view:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/smart":                 "view:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs":                   "view:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs":                  "manage:node",
	"DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs/:pool_name":     "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvm":                   "view:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvm":                  "manage:node",
	"DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvm/:vg_name":       "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvmthin":               "view:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvmthin":              "manage:node",
	"DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvmthin/:pool_name": "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/directory":             "view:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/directory":            "manage:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/initgpt":              "manage:node",
	"PUT /api/v1/clusters/:cluster_id/nodes/:node_name/disks/wipe":                  "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/services":                    "view:node",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/services/:service/:action":  "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/syslog":                      "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/journal":                     "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/report":                      "manage:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/sensors":                     "view:node",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules":              "view:firewall",
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules":             "manage:firewall",
	"PUT /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules/:pos":         "manage:firewall",
	"DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules/:pos":      "manage:firewall",
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/log":                "view:firewall",
}

// nodeIntendedPermissionChanges are the routes whose declaration is DELIBERATELY not what the
// handler enforced before the migration, each with the permission it now declares and why.
// Every entry must also appear in nodeLegacyPermissions, so the pair reads "was X, is now Y,
// because Z"; a route declaring neither is a drift and fails. No test here can judge whether
// the new permission is the RIGHT one (TestGuard_DeclaredPermissionsExistInTheCatalogue checks
// existence, not appropriateness): adding an entry is a review decision.
var nodeIntendedPermissionChanges = map[string]struct {
	now    string
	reason string
}{
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules": {
		"view:network",
		"the :firewall resource is not in the permission catalogue",
	},
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules": {
		"manage:network",
		"the :firewall resource is not in the permission catalogue",
	},
	"PUT /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules/:pos": {
		"manage:network",
		"the :firewall resource is not in the permission catalogue",
	},
	"DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/rules/:pos": {
		"delete:network",
		"the :firewall resource is not in the permission catalogue, and a firewall delete is delete:network",
	},
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/firewall/log": {
		"view:network",
		"the :firewall resource is not in the permission catalogue",
	},
}

// nodeAddedPermissions are the node routes declared from the day they existed, so there was
// never a handler check to transcribe: each with the permission it declares and why. They are
// kept out of nodeLegacyPermissions on purpose: that table is a historical record, which a
// route with no handler in it would turn into a statement of intent. The two maps are
// disjoint and between them hold every route registerNodeEndpoints declares. As with
// nodeIntendedPermissionChanges, adding an entry is a review decision; the reason is what
// there is to review.
var nodeAddedPermissions = map[string]struct {
	permission string
	reason     string
}{
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/options": {
		"view:node",
		"a node's settings are read like its DNS and timezone, on the node resource",
	},
	"PUT /api/v1/clusters/:cluster_id/nodes/:node_name/options": {
		"manage:node",
		"a node's settings are written like its DNS and timezone, on the node resource — not on " +
			"certificate, which gates the ACME half of the same config file",
	},
	// The one read in this table that is NOT view:node, and the reason it exists:
	// the notes are free text that old nodes sometimes hold credentials in, and
	// every built-in Viewer holds view:node. The operator decided they are read
	// with manage:node, the permission that writes them.
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/notes": {
		"manage:node",
		"a node's notes can hold credentials and every built-in Viewer holds view:node, so they are read " +
			"with the permission that writes them",
	},
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/memory-modules": {
		"view:node",
		"the stored DIMM inventory is hardware telemetry like the node's disks and PCI devices, and reading it dials nothing",
	},
	"POST /api/v1/clusters/:cluster_id/nodes/:node_name/memory-modules/refresh": {
		"manage:node",
		"it opens a root SSH session on the node to run dmidecode, so it sits with the operator actions like the support bundle",
	},
	"DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/directory/:name": {
		"manage:node",
		"a directory destroy is gated like the ZFS, LVM and LVM-thin destroys beside it",
	},
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/status": {
		"view:node",
		"a node's live status is read like its DNS and time, on the node resource",
	},
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/subscription": {
		"view:node",
		"the subscription is read like the status beside it; the read never carries the key, server ID or signature",
	},
}

// declaredNodeEndpoints returns every declaration in this domain, keyed
// "METHOD path".
//
// It filters on the node scope AND on the handler having come from
// registerNodeEndpoints, which the path prefix alone cannot do: the seven
// node-hardware listings the VM dialogs use (/bridges, /hardware/*, …) sit
// under the same prefix and are declared in registry_vms.go. The
// difference that separates them is the tally tables, so anything under the
// prefix that is in none of them is reported rather than silently filtered —
// see TestEveryDeclaredNodeRouteIsInTheTally.
func declaredNodeEndpoints(t *testing.T) map[string]Endpoint {
	t.Helper()
	s := sharedRouteStub(t)
	out := map[string]Endpoint{}
	for _, e := range s.registry.Endpoints() {
		key := e.Method + " " + e.Path
		_, legacy := nodeLegacyPermissions[key]
		_, added := nodeAddedPermissions[key]
		if legacy || added {
			out[key] = e
		}
	}
	return out
}

// TestNodeRoutesDeclareTheSamePermissionTheyEnforced is the tally that
// makes this migration a refactor rather than a change.
//
// All 38 hand-placed calls move into middleware — this is the first batch
// since Phase 6b where nothing at all stays in a handler — so the tally
// checks the action AND the resource of each one, not merely the shape.
// Checking only the action would let the firewall routes drift onto
// view:node and still pass, which is the exact confusion the declarations'
// prose calls out.
func TestNodeRoutesDeclareTheSamePermissionTheyEnforced(t *testing.T) {
	declared := declaredNodeEndpoints(t)
	if len(declared) != nodeRouteCount {
		t.Fatalf("the registry declares %d node routes, want %d", len(declared), nodeRouteCount)
	}
	if len(nodeLegacyPermissions)+len(nodeAddedPermissions) != nodeRouteCount {
		t.Fatalf("nodeLegacyPermissions has %d entries and nodeAddedPermissions %d, want %d between them — "+
			"the tables must cover every route", len(nodeLegacyPermissions), len(nodeAddedPermissions), nodeRouteCount)
	}
	// Disjoint: a route in both would be counted twice towards the total above
	// while a third one went unaccounted for, and would be held to the historical
	// record AND to a statement of intent.
	for key := range nodeAddedPermissions {
		if _, dup := nodeLegacyPermissions[key]; dup {
			t.Errorf("%s is in both nodeLegacyPermissions and nodeAddedPermissions", key)
		}
	}

	// The divergence map only means anything against the legacy record: an
	// entry naming a route that was never enforced, or claiming a "change"
	// to the permission the handler already used, is a stale exemption.
	for key, changed := range nodeIntendedPermissionChanges {
		was, ok := nodeLegacyPermissions[key]
		if !ok {
			t.Errorf("nodeIntendedPermissionChanges names %s, which is not in the legacy table", key)
			continue
		}
		if was == changed.now {
			t.Errorf("nodeIntendedPermissionChanges says %s moved to %q, but that is what it already enforced",
				key, changed.now)
		}
		if changed.reason == "" {
			t.Errorf("nodeIntendedPermissionChanges[%s] has no reason", key)
		}
	}

	byPermission := map[string]int{}
	for key, want := range nodeLegacyPermissions {
		e, ok := declared[key]
		if !ok {
			t.Errorf("%s was gated %s before the migration but is not declared in the registry", key, want)
			continue
		}
		if e.Permissions.Check == nil {
			t.Errorf("%s declares %q rather than a Check; its cluster is the first parameter in its own path",
				key, e.Permissions.Describe())
			continue
		}
		got := e.Permissions.Describe()
		if changed, intended := nodeIntendedPermissionChanges[key]; intended {
			if got != changed.now {
				t.Errorf("%s was enforced as %q and is meant to declare %q (%s), but declares %q",
					key, want, changed.now, changed.reason, got)
			}
		} else if got != want {
			t.Errorf("%s declares %q but the handler enforced %q before the migration", key, got, want)
		}
		if e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s is %s-scoped; requireClusterPerm resolved the cluster from the path",
				key, e.Permissions.Check.Scope)
		}
		byPermission[got]++
	}

	// The per-permission breakdown, so a failure says WHICH pair drifted rather than only that
	// the total moved. Tallied over what each route DECLARES, not over the legacy table:
	// counting the legacy value would compare one hand-written map against hand-written
	// constants, true by construction and unable to notice a declaration drift. The legacy
	// shape (be1379f) was view:node 16, manage:node 17, view:firewall 2, manage:firewall 3;
	// the last two moved to :network, and the rule delete to delete:network (2026-11-19).
	for _, tt := range []struct {
		permission string
		calls      int
	}{
		{"view:node", 14},
		{"manage:node", 19},
		{"view:network", 2},
		{"manage:network", 2},
		{"delete:network", 1},
	} {
		if byPermission[tt.permission] != tt.calls {
			t.Errorf("%d routes declare %s, want %d", byPermission[tt.permission], tt.permission, tt.calls)
		}
	}
	for _, gone := range []string{"view:firewall", "manage:firewall"} {
		if byPermission[gone] != 0 {
			t.Errorf("%d routes still declare %s, a resource no migration seeds",
				byPermission[gone], gone)
		}
	}

	// The routes declared from the start have no handler check to compare with,
	// so they are held to the permission recorded for them instead. They stay out
	// of byPermission: that breakdown is the legacy shape, and a count that moved
	// with every new route would stop saying which migrated pair drifted.
	for key, want := range nodeAddedPermissions {
		if want.reason == "" {
			t.Errorf("nodeAddedPermissions[%s] has no reason", key)
		}
		e, ok := declared[key]
		if !ok {
			t.Errorf("%s is expected in the registry (nodeAddedPermissions) but is not declared", key)
			continue
		}
		if e.Permissions.Check == nil {
			t.Errorf("%s declares %q rather than a Check; its cluster is the first parameter in its own path",
				key, e.Permissions.Describe())
			continue
		}
		if got := e.Permissions.Describe(); got != want.permission {
			t.Errorf("%s declares %q, want %q (%s)", key, got, want.permission, want.reason)
		}
		if e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s is %s-scoped; a node belongs to the cluster in its path", key, e.Permissions.Check.Scope)
		}
	}
}

// TestEveryDeclaredNodeRouteIsInTheTally is the other direction of the tally, a SEPARATE test
// because the tally above opens with two t.Fatalf count checks, and a newly declared node
// route trips the first of them, so a loop sharing that body would never run in the one
// situation it exists for. The eight VM-dialog hardware listings share the node prefix and
// are declared in registry_vms.go and registry_mappings.go, so they are named explicitly
// rather than skipped by a looser prefix rule that would swallow a real omission. Five other
// domains mount routes under this prefix and keep their own tallies (registry_acme_test.go,
// registry_rolling_update_test.go, registry_apt_repositories_test.go, registry_metrics_test.go,
// and the node's History in registry_history_test.go): deferring keeps every route in exactly
// one tally, and a copy here would be a second list.
func TestEveryDeclaredNodeRouteIsInTheTally(t *testing.T) {
	vmDialogRoutes := map[string]bool{
		"GET " + clusterScope + "/nodes/:node_name/bridges":                true,
		"GET " + clusterScope + "/nodes/:node_name/hardware/usb":           true,
		"GET " + clusterScope + "/nodes/:node_name/hardware/pci":           true,
		"GET " + clusterScope + "/nodes/:node_name/hardware/pci/:id/mdev":  true, // GL6: the PCI dialog's MDev Type
		"GET " + clusterScope + "/nodes/:node_name/machine-types":          true,
		"GET " + clusterScope + "/nodes/:node_name/cpu-models":             true,
		"GET " + clusterScope + "/nodes/:node_name/cpu-flags":              true,
		"GET " + clusterScope + "/nodes/:node_name/isos":                   true,
		"GET " + clusterScope + "/nodes/:node_name/migration-capabilities": true,
		"GET " + clusterScope + "/nodes/:node_name/usb-mappings":           true,
		"GET " + clusterScope + "/nodes/:node_name/pci-mappings":           true,
		"GET " + clusterScope + "/nodes/:node_name/dir-mappings":           true,
		"GET " + clusterScope + "/nodes/:node_name/tasks":                  true, // BT1: the node's Task History
	}
	s := sharedRouteStub(t)
	seen := 0
	for _, e := range s.registry.Endpoints() {
		key := e.Method + " " + e.Path
		if !strings.HasPrefix(e.Path, nodeScope) {
			continue
		}
		seen++
		_, inNodeTally := nodeLegacyPermissions[key]
		if _, added := nodeAddedPermissions[key]; added {
			inNodeTally = true
		}
		_, inACMETally := acmeLegacyPermissions[key]
		inACMETally = inACMETally || inCustomCertificateRoutes(key)
		_, inRollingTally := rollingLegacyPermissions[key]
		_, inAptTally := aptLegacyPermissions[key]
		_, inMetricsTally := metricsLegacyPermissions[key]
		_, inRRDTally := rrdPermissions[key]
		inMetricsTally = inMetricsTally || inRRDTally
		_, inHistoryTally := historyRoutesOutsideTheClusterCheckShape[key]
		_, inStorageTally := storageLegacyPermissions[key]
		_, inLogTally := nodeLogPermissions[key]
		_, inBulkTally := nodeBulkPermissions[key]
		_, inSystemTally := nodeSystemPermissions[key]
		_, inFirewallOptionTally := nodeFirewallOptionPermissions[key]
		inStorageTally = inStorageTally || inLogTally || inBulkTally || inSystemTally || inFirewallOptionTally
		if inNodeTally || inACMETally || inRollingTally || inAptTally || inMetricsTally || inHistoryTally ||
			inStorageTally || vmDialogRoutes[key] {
			continue
		}
		t.Errorf("%s is declared under the node scope but is in none of nodeLegacyPermissions, "+
			"nodeAddedPermissions, acmeLegacyPermissions, rollingLegacyPermissions, "+
			"aptLegacyPermissions, metricsLegacyPermissions, storageLegacyPermissions, the History routes or the "+
			"VM-dialog hardware set — add it to its domain's tally, or the tally stops being a review surface", key)
	}
	if seen == 0 {
		t.Fatal("no declared route matched the node scope; this guard would pass vacuously")
	}
}

// TestNodeNameFormatIsNoLooserThanTheShellGuard is the reason this domain needed a decision
// rather than a default. :node_name reaches a shell: SetNodeMaintenance interpolates it into
// an ha-manager command, single-quoted, and nodeMaintenanceNameRe is the defence in depth on
// top. THREE incompatible copies of "is this a node name" exist (that one, rolling_update.go's
// validateNodeName and proxmox.validateNodeName) and apischema's node-name format is a fourth;
// the declaration must be at least as strict as the tightest, never looser. It is: the format
// bars the underscore all three allow, requires an alphanumeric at BOTH ends, and caps the
// length at 63 where the loosest caps at 64. This asserts that against the mounted route,
// because what matters is what the ROUTE accepts.
func TestNodeNameFormatIsNoLooserThanTheShellGuard(t *testing.T) {
	// The maintenance route is the one that reaches the shell, so it is the
	// one driven here.
	const path = clusterScope + "/nodes/:node_name/maintenance"
	e := declaredEndpoint(t, fiber.MethodPost, path)
	if got := e.Parameters["node_name"].Format; got != "node-name" {
		t.Fatalf("node_name declares format %q, want node-name", got)
	}

	for _, tt := range []struct {
		name     string
		nodeName string
		want     int
	}{
		{"an ordinary node name", "pve-01", fiber.StatusNoContent},
		{"a dotted node name", "pve-01.example.com", fiber.StatusBadRequest},
		// Every one of these is accepted by nodeMaintenanceNameRe and
		// refused by the declaration, which is the direction that is safe.
		{"an underscore", "pve_01", fiber.StatusBadRequest},
		{"a leading dot", ".pve01", fiber.StatusBadRequest},
		{"a trailing dash", "pve01-", fiber.StatusBadRequest},
		{"a shell metacharacter", "pve01;id", fiber.StatusBadRequest},
		{"a quote", "pve01'", fiber.StatusBadRequest},
		// Percent-encoded because a raw space is not a legal request target.
		// Fiber hands the segment to the schema without decoding it, so the
		// value the format sees still carries characters it refuses either
		// way — which is the point: there is no spelling of a space that
		// reaches the shell.
		{"a space", "pve%2001", fiber.StatusBadRequest},
		{"64 characters", strings.Repeat("a", 64), fiber.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodPost, path, cap))
			target := strings.NewReplacer(
				":cluster_id", testClusterID,
				":node_name", tt.nodeName,
			).Replace(path)
			status, env := send(t, app, jsonRequest(http.MethodPost, target, `{"enable":true}`))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
			if tt.want == fiber.StatusBadRequest && cap.called {
				t.Error("the handler ran for a node name the schema rejected")
			}
		})
	}
}

// probeNodeEndpoint is a declared node endpoint with its handler swapped
// for a capture.
func probeNodeEndpoint(t *testing.T, method, path string, cap *capture) Endpoint {
	t.Helper()
	e := declaredEndpoint(t, method, path)
	e.Handler = cap.handler()
	e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
	return e
}

// TestNodeCleanupFlagsAreCoercedRatherThanSilentlyFalse pins the behaviour
// change the declaration makes on the three disk-destroying DELETEs.
//
// They read their two flags with fiber.Query[bool], which answers FALSE for
// anything it cannot parse — so ?cleanup-disks=yes left the disks alone and
// said nothing. Declared as booleans, the coercion accepts every spelling
// apischema knows and a value that means neither is a 400 naming the field.
func TestNodeCleanupFlagsAreCoercedRatherThanSilentlyFalse(t *testing.T) {
	const path = clusterScope + "/nodes/:node_name/disks/zfs/:pool_name"
	for _, tt := range []struct {
		query string
		want  int
		disks bool
	}{
		{query: "", want: fiber.StatusNoContent, disks: false},
		{query: "?cleanup-disks=true", want: fiber.StatusNoContent, disks: true},
		{query: "?cleanup-disks=1&cleanup-config=1", want: fiber.StatusNoContent, disks: true},
		// fiber.Query[bool] answered false for this and carried on.
		{query: "?cleanup-disks=yes", want: fiber.StatusNoContent, disks: true},
		{query: "?cleanup-disks=maybe", want: fiber.StatusBadRequest},
		{query: "?cleanup_disks=true", want: fiber.StatusBadRequest},
	} {
		t.Run(tt.query, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodDelete, path, cap))
			status, env := send(t, app, httptest.NewRequest(http.MethodDelete, nodeRoute(path)+tt.query, nil))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
			if tt.want != fiber.StatusNoContent {
				return
			}
			if got := cap.params.Bool("cleanup-disks"); got != tt.disks {
				t.Errorf("cleanup-disks = %v, want %v", got, tt.disks)
			}
		})
	}
}

// nodeValidValues is one acceptable value per REQUIRED node parameter, so that a case about
// one parameter fills in every other required one and fails for the reason under test, not
// for a missing sibling (a Validate call that supplies a single key always errors, which
// would make every "this value is refused" assertion pass vacuously). The storage-object
// names are the placeholder scheme's storeNN rather than "tank"/"vg0": these are route
// substitutions, so a name that could collide with a real pool buys nothing.
var nodeValidValues = map[string]any{
	"cluster_id":   testClusterID,
	"node_name":    testNodeName,
	"pool_name":    "store01",
	"vg_name":      "store02",
	"volume-group": "store02",
	"service":      "pveproxy",
	"action":       "restart",
	"pos":          0,
	"disk":         "/dev/sda",
	"device":       "/dev/sda",
	"devices":      "/dev/sda",
	"name":         "store01",
	"raidlevel":    "mirror",
	"filesystem":   "ext4",
	"enable":       true,
	"search":       "example.com",
	"timezone":     "Etc/UTC",
	"type":         "in",
}

// nodeParamsWith fills every required parameter of e with a known-good
// value, then applies overrides. It FAILS rather than guesses when a
// required parameter has no entry above, so a new one cannot quietly make
// a caller of this helper vacuous.
func nodeParamsWith(t *testing.T, e Endpoint, overrides map[string]any) map[string]any {
	t.Helper()
	out := map[string]any{}
	for name, prop := range e.Parameters {
		if prop.Optional {
			continue
		}
		v, ok := nodeValidValues[name]
		if !ok {
			t.Fatalf("%s %s: no known-good value for required parameter %q; add one to nodeValidValues",
				e.Method, e.Path, name)
		}
		out[name] = v
	}
	maps.Copy(out, overrides)
	return out
}

// TestNodeDeleteRoutesRefuseATraversalSegment covers the parameters that
// become a Proxmox PATH segment.
//
// proxmox.validatePathSegment is the existing guard on three of the four:
// it refuses exactly "." and ".." and anything carrying a separator. The
// declaration states the same rule one layer earlier and names the field.
// The fourth is the one that is new — :service is relayed into a Proxmox
// path by proxmox.ServiceAction WITHOUT that guard, so the schema is the
// only thing keeping a traversal segment out of it.
func TestNodeDeleteRoutesRefuseATraversalSegment(t *testing.T) {
	for _, tt := range []struct {
		name   string
		method string
		path   string
		param  string
	}{
		{"zfs pool", fiber.MethodDelete, clusterScope + "/nodes/:node_name/disks/zfs/:pool_name", "pool_name"},
		{"lvm volume group", fiber.MethodDelete, clusterScope + "/nodes/:node_name/disks/lvm/:vg_name", "vg_name"},
		{"lvmthin pool", fiber.MethodDelete, clusterScope + "/nodes/:node_name/disks/lvmthin/:pool_name", "pool_name"},
		{"directory", fiber.MethodDelete, clusterScope + "/nodes/:node_name/disks/directory/:name", "name"},
		{"service", fiber.MethodPost, clusterScope + "/nodes/:node_name/services/:service/:action", "service"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := declaredEndpoint(t, tt.method, tt.path)
			prop, ok := e.Parameters[tt.param]
			if !ok {
				t.Fatalf("%s declares no %q parameter", tt.path, tt.param)
			}
			if prop.Pattern == "" {
				t.Fatalf("%s: %q carries no pattern, so nothing keeps \"..\" out of a Proxmox path segment",
					tt.path, tt.param)
			}
			if prop.MaxLength == nil {
				t.Errorf("%s: %q carries no length bound", tt.path, tt.param)
			}
			// The whole set is valid apart from the one value under test, so
			// the rejection has to NAME that parameter — otherwise the case
			// would pass on a missing sibling instead.
			if _, err := e.Parameters.Validate(nodeParamsWith(t, e, nil)); err != nil {
				t.Fatalf("%s: the known-good parameter set was rejected: %v", tt.path, err)
			}
			for _, bad := range []string{".", "..", "a/b", `a\b`, "-leading", ""} {
				_, err := e.Parameters.Validate(nodeParamsWith(t, e, map[string]any{tt.param: bad}))
				if err == nil {
					t.Errorf("%s: %q accepted %q", tt.path, tt.param, bad)
					continue
				}
				if !strings.HasPrefix(err.Error(), tt.param+":") {
					t.Errorf("%s: %q = %q was rejected, but the message blames something else: %v",
						tt.path, tt.param, bad, err)
				}
			}
		})
	}
}

// A directory storage made in Nexara can be destroyed there: the DELETE reaches
// Proxmox's dirremove with the cleanups asked for, and is recorded as the
// node's task.
func TestNodeDirectoryDestroySendsItsCleanups(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:dirremove:store05:user@pam!test:"
	pve := &accessUpdatePVE{}
	pve.reply("/api2/json/nodes/"+testNodeName+"/disks/directory/store05", `{"data":"`+upid+`"}`)
	store := newClusterStore(t, pve.serve(t), "", "")
	h := handlers.NewNodeHandler(db.New(store), accessUpdateEncKey, nil)
	path := nodeScope + "/:node_name/disks/directory/:name"
	app := mountReal(t, stubAuth(grantsOf("manage:node")), realRoute{fiber.MethodDelete, path, h.DeleteDirectory})

	req := httptest.NewRequest(http.MethodDelete,
		strings.Replace(nodeRoute(path), ":name", "store05", 1)+"?cleanup-disks=1&cleanup-config=1", nil)
	req.Header.Set("X-Test-User", "yes")
	if status, body := sendBody(t, app, req); status != fiber.StatusOK {
		t.Fatalf("status = %d (%s), want 200", status, body)
	}
	sent := pve.requests()
	if len(sent) != 1 || sent[0].method != http.MethodDelete ||
		sent[0].path != "/api2/json/nodes/pve-01/disks/directory/store05" ||
		sent[0].query != "cleanup-config=1&cleanup-disks=1" {
		t.Fatalf("Proxmox received %+v, want one DELETE of the directory with both cleanups", sent)
	}
	if row := oneAccessAuditRow(t, store.auditRows()); row.resourceType != "node" || row.action != "delete_directory" {
		t.Errorf("audit row = %+v, want the node's delete_directory", row)
	}
}

// The disk routes take the options of Proxmox's own (pve-storage API2/Disks.pm)
// and hand them on as it spells them: the list's filters, smart's healthonly and
// initgpt's uuid. Each was an unknown parameter, a 400, before.
func TestNodeDiskRoutesPassProxmoxsOptions(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:diskinit:sdb:user@pam!test:"
	for _, tt := range []struct {
		name, method, path, query, body, reply string
		handler                                func(*handlers.NodeHandler) Handler
		wantQuery                              string
		wantForm                               url.Values
	}{
		{name: "list", method: fiber.MethodGet, path: "/disks/list",
			query: "?include-partitions=1&skipsmart=1&type=unused", reply: `{"data":[]}`,
			handler:   func(h *handlers.NodeHandler) Handler { return h.ListLiveDisks },
			wantQuery: "include-partitions=1&skipsmart=1&type=unused"},
		{name: "smart", method: fiber.MethodGet, path: "/disks/smart",
			query: "?disk=/dev/sda&healthonly=1", reply: `{"data":{"health":"PASSED"}}`,
			handler:   func(h *handlers.NodeHandler) Handler { return h.GetDiskSMART },
			wantQuery: "disk=%2Fdev%2Fsda&healthonly=1"},
		{name: "initgpt", method: fiber.MethodPost, path: "/disks/initgpt",
			body: `{"disk":"/dev/sdb","uuid":"0f0f0f0f-0000-4000-8000-00000000000a"}`, reply: `{"data":"` + upid + `"}`,
			handler:  func(h *handlers.NodeHandler) Handler { return h.InitializeGPT },
			wantForm: url.Values{"disk": {"/dev/sdb"}, "uuid": {"0f0f0f0f-0000-4000-8000-00000000000a"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply("/api2/json/nodes/"+testNodeName+tt.path, tt.reply)
			store := newClusterStore(t, pve.serve(t), "", "")
			h := handlers.NewNodeHandler(db.New(store), accessUpdateEncKey, nil)
			path := nodeScope + "/:node_name" + tt.path
			app := mountReal(t, stubAuth(grantsOf("view:node", "manage:node")), realRoute{tt.method, path, tt.handler(h)})

			req := httptest.NewRequest(tt.method, nodeRoute(path)+tt.query, strings.NewReader(tt.body))
			req.Header.Set("X-Test-User", "yes")
			if tt.body != "" {
				req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			}
			if status, body := sendBody(t, app, req); status != fiber.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}
			sent := pve.requests()
			if len(sent) != 1 || sent[0].query != tt.wantQuery ||
				(tt.wantForm != nil && !reflect.DeepEqual(sent[0].form, tt.wantForm)) {
				t.Fatalf("Proxmox received %+v, want query %q and form %v", sent, tt.wantQuery, tt.wantForm)
			}
		})
	}
}

// The live disk list answers what Proxmox's Disks view shows, in get_disks'
// shape (pve-storage Diskmanage.pm:744-899): an OSD's osdid and osdid-list are
// regex captures, so strings, and a partition names its disk in parent.
func TestNodeLiveDiskListAnswersProxmoxsFields(t *testing.T) {
	t.Parallel()
	pve := &accessUpdatePVE{}
	pve.reply("/api2/json/nodes/"+testNodeName+"/disks/list", `{"data":[`+
		`{"devpath":"/dev/sda","type":"ssd","size":1000204886016,"gpt":1,"used":"partitions","health":"PASSED",`+
		`"wearout":98,"rpm":0,"vendor":"ATA","model":"Example SSD","serial":"S0000001","wwn":"0x5000000000000001",`+
		`"transport":"sata","by_id_link":"/dev/disk/by-id/ata-Example_SSD_S0000001","osdid":-1,"osdid-list":null},`+
		`{"devpath":"/dev/sda2","parent":"/dev/sda","type":"partition","size":536870912,"gpt":1,"used":"EFI",`+
		`"mounted":1,"osdid":-1,"osdid-list":null},`+
		`{"devpath":"/dev/sdb","type":"hdd","size":4000787030016,"gpt":0,"used":"LVM","health":"PASSED",`+
		`"wearout":"N/A","rpm":"7200","vendor":"ATA","model":"Example HDD","serial":"S0000002","wwn":"unknown",`+
		`"osdid":"3","osdid-list":["3"],"bluestore":1,"osdencrypted":0,"db":1}]}`)
	store := newClusterStore(t, pve.serve(t), "", "")
	h := handlers.NewNodeHandler(db.New(store), accessUpdateEncKey, nil)
	path := nodeScope + "/:node_name/disks/list"
	app := mountReal(t, stubAuth(grantsOf("view:node")), realRoute{fiber.MethodGet, path, h.ListLiveDisks})

	req := httptest.NewRequest(http.MethodGet, nodeRoute(path)+"?include-partitions=1", nil)
	req.Header.Set("X-Test-User", "yes")
	status, body := sendBody(t, app, req)
	var got struct{ Items []map[string]any }
	if err := json.Unmarshal(body, &got); status != fiber.StatusOK || err != nil || len(got.Items) != 3 {
		t.Fatalf("answered %d %s (%v), want the three entries", status, body, err)
	}
	for i, want := range []map[string]any{
		{"dev_path": "/dev/sda", "wearout": "98", "used": "partitions", "gpt": 1.0, "osdid": -1.0,
			"osdid_list": []any{}, "transport": "sata", "by_id_link": "/dev/disk/by-id/ata-Example_SSD_S0000001"},
		{"dev_path": "/dev/sda2", "parent": "/dev/sda", "disk_type": "partition", "mounted": true, "used": "EFI"},
		{"dev_path": "/dev/sdb", "osdid": 3.0, "osdid_list": []any{3.0}, "db": 1.0, "rpm": 7200.0,
			"vendor": "ATA", "wwn": "unknown", "mounted": false, "parent": ""},
	} {
		for key, value := range want {
			if !reflect.DeepEqual(got.Items[i][key], value) {
				t.Errorf("%s: %s = %#v, want %#v", want["dev_path"], key, got.Items[i][key], value)
			}
		}
	}
}

// The journal's filters reach Proxmox as it spells them, and a structured read
// decodes though its numbers come as strings; a node known to be older than
// 9.2.4, which refuses them, is not asked.
func TestNodeJournalFiltersReachProxmox(t *testing.T) {
	t.Parallel()
	const records = `{"data":[{"ty":"cursor","c":"s=01;i=1"},{"ty":"host","h":"pve-01"},` +
		`{"t":1764100000000000,"id":"pveproxy","pid":"1234","msg":"worker started","p":"6"},` +
		`{"ty":"reboot","t":1764100001000000},{"ty":"cursor","c":"s=01;i=2"}]}`
	pid, prio := proxmox.FlexInt(1234), proxmox.FlexInt(6)
	want := proxmox.JournalRecords{FirstCursor: "s=01;i=1", LastCursor: "s=01;i=2", Host: "pve-01",
		Entries: []proxmox.JournalEntry{
			{TimeUS: 1764100000000000, Identifier: "pveproxy", PID: &pid, Message: "worker started", Priority: &prio},
			{Reboot: true, TimeUS: 1764100001000000},
		}}
	for _, tt := range []struct {
		name, version string
		wantStatus    int
		wantQueries   []string
	}{
		{"a 9.3 node", "pve-manager/9.3.1/0123abcd", http.StatusOK,
			[]string{"lastentries=500&priority=3&structured=1&unit=pveproxy"}},
		{"a 9.2.3 node", "pve-manager/9.2.3/0123abcd", http.StatusBadRequest, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var queries []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/nodes/pve-01/journal" {
					return false
				}
				mu.Lock()
				queries = append(queries, r.URL.RawQuery)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(records))
				return true
			}}
			path := nodeScope + "/:node_name/journal"
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:node"), fiber.MethodGet, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).GetNodeJournal
				})
			dbtx.lookups = map[string]any{"GetNodeByClusterAndName": db.Node{
				ClusterID: uuid.MustParse(testClusterID), Name: "pve-01", PveVersion: tt.version}}
			status, body := sendAs(t, app, http.MethodGet, nodeRoute(path)+"?structured=1&priority=3&unit=pveproxy", "")
			mu.Lock()
			defer mu.Unlock()
			if status != tt.wantStatus || !slices.Equal(queries, tt.wantQueries) {
				t.Fatalf("answered %d %s after asking %q; want %d after %q", status, body, queries, tt.wantStatus, tt.wantQueries)
			}
			if status != http.StatusOK {
				return
			}
			var got proxmox.JournalRecords
			if err := json.Unmarshal(body, &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("answered %s (%v), want %+v", body, err, want)
			}
		})
	}
}

// TestNodeDeviceParametersAreAnchoredAtDev pins the other value class this
// domain hands to a node: a block device.
//
// PVE's own `disk` parameter carries the pattern ^/dev/[a-zA-Z0-9/]+$, so a
// bare "sda" has never been a working request and the anchor costs nothing
// a caller wanted. What it buys is that a value the UI never produces
// cannot reach a node as a device name at all.
func TestNodeDeviceParametersAreAnchoredAtDev(t *testing.T) {
	for _, tt := range []struct {
		method string
		path   string
		param  string
	}{
		{fiber.MethodGet, clusterScope + "/nodes/:node_name/disks/smart", "disk"},
		{fiber.MethodPost, clusterScope + "/nodes/:node_name/disks/initgpt", "disk"},
		{fiber.MethodPut, clusterScope + "/nodes/:node_name/disks/wipe", "disk"},
		{fiber.MethodPost, clusterScope + "/nodes/:node_name/disks/lvm", "device"},
		{fiber.MethodPost, clusterScope + "/nodes/:node_name/disks/lvmthin", "device"},
		{fiber.MethodPost, clusterScope + "/nodes/:node_name/disks/directory", "device"},
		{fiber.MethodPost, clusterScope + "/nodes/:node_name/disks/zfs", "devices"},
	} {
		t.Run(tt.path+" "+tt.param, func(t *testing.T) {
			e := declaredEndpoint(t, tt.method, tt.path)
			if e.Parameters[tt.param].Optional {
				t.Errorf("%s: %q is optional, but the handler refused an empty one", tt.path, tt.param)
			}
			// A single-device parameter cannot express a list, and the list
			// parameter accepts a single device too, so all four routes take
			// the same single-device spellings.
			for _, good := range []string{"/dev/sda", "/dev/nvme0n1", "/dev/disk/by-id/ata-CT500"} {
				if _, err := e.Parameters.Validate(nodeParamsWith(t, e, map[string]any{tt.param: good})); err != nil {
					t.Errorf("%s: %q rejected %q: %v", tt.path, tt.param, good, err)
				}
			}
			for _, bad := range []string{
				"sda", "", "/etc/passwd", "/dev/sda;id",
				// Both traversal shapes, not only the leading one: an anchor
				// that checks the FIRST character refuses the first of these
				// and accepts the second.
				"/dev/../etc/passwd", "/dev/sda/../../etc/passwd",
			} {
				_, err := e.Parameters.Validate(nodeParamsWith(t, e, map[string]any{tt.param: bad}))
				if err == nil {
					t.Errorf("%s: %q accepted %q", tt.path, tt.param, bad)
					continue
				}
				if !strings.HasPrefix(err.Error(), tt.param+":") {
					t.Errorf("%s: %q = %q was rejected, but the message blames something else: %v",
						tt.path, tt.param, bad, err)
				}
			}
		})
	}
	// Only the ZFS create takes a LIST, and it has to keep taking one.
	e := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/nodes/:node_name/disks/zfs")
	if _, err := e.Parameters.Validate(nodeParamsWith(t, e, map[string]any{
		"devices": "/dev/sda,/dev/sdb",
	})); err != nil {
		t.Errorf("the ZFS create refused a two-device list: %v", err)
	}
}

// TestNodeCreateBodiesRequireOnlyWhatTheHandlersDid pins each create
// body's required SET against what the prior handler refused, derived from
// `git show HEAD:internal/api/handlers/node_disks.go`.
//
// It is a SET rather than a list of positive cases because the dialogs send
// every key they know on every submit: a parameter that quietly became
// required would be invisible to a fixture-driven test.
func TestNodeCreateBodiesRequireOnlyWhatTheHandlersDid(t *testing.T) {
	for _, tt := range []struct {
		path string
		want []string
	}{
		// `if req.Name == "" || req.RaidLevel == "" || req.Devices == ""`
		{clusterScope + "/nodes/:node_name/disks/zfs", []string{"devices", "name", "raidlevel"}},
		// `if req.Name == "" || req.Device == ""` — add_storage is a plain flag.
		{clusterScope + "/nodes/:node_name/disks/lvm", []string{"device", "name"}},
		{clusterScope + "/nodes/:node_name/disks/lvmthin", []string{"device", "name"}},
		// `if req.Name == "" || req.Device == "" || req.Filesystem == ""`
		{clusterScope + "/nodes/:node_name/disks/directory", []string{"device", "filesystem", "name"}},
		// `if req.Disk == ""`
		{clusterScope + "/nodes/:node_name/disks/initgpt", []string{"disk"}},
	} {
		t.Run(tt.path, func(t *testing.T) {
			e := declaredEndpoint(t, fiber.MethodPost, tt.path)
			var got []string
			for name, prop := range e.Parameters {
				// The path parameters are required by construction and are not
				// what this pins.
				if name == "cluster_id" || name == "node_name" {
					continue
				}
				if !prop.Optional {
					got = append(got, name)
				}
			}
			sort.Strings(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("required body parameters = %v, want %v", got, tt.want)
			}
		})
	}

	// The wipe route is a PUT rather than a POST and carries the same one
	// required field as initgpt.
	e := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/nodes/:node_name/disks/wipe")
	if e.Parameters["disk"].Optional {
		t.Error("the wipe route's disk is optional, but the handler refused an empty one")
	}
}

// TestNodeFirewallRuleRequiredSetDiffersByVerb pins the one asymmetry
// between the two firewall rule bodies.
//
// CreateNodeFirewallRule refused an empty type or action;
// UpdateNodeFirewallRule refused neither, because Proxmox's rule update
// keeps the existing values for the keys a caller omits. Making them
// required on both would look tidier and would reject a request that has
// always worked.
func TestNodeFirewallRuleRequiredSetDiffersByVerb(t *testing.T) {
	create := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/nodes/:node_name/firewall/rules")
	for _, name := range []string{"type", "action"} {
		if create.Parameters[name].Optional {
			t.Errorf("create: %q is optional, but the handler refused an empty one", name)
		}
	}
	update := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/nodes/:node_name/firewall/rules/:pos")
	for _, name := range []string{"type", "action"} {
		if !update.Parameters[name].Optional {
			t.Errorf("update: %q is required, but the handler accepted a body without it", name)
		}
	}
	// Everything else on both is optional, so the only required parameters
	// on the update are its path ones.
	var required []string
	for name, prop := range update.Parameters {
		if !prop.Optional {
			required = append(required, name)
		}
	}
	sort.Strings(required)
	if want := []string{"cluster_id", "node_name", "pos"}; !slices.Equal(required, want) {
		t.Errorf("the update's required set is %v, want %v", required, want)
	}
}

// TestNodeSyslogPagingIsBoundedRatherThanClamped covers the two query
// parameters the syslog route used to CLAMP.
//
// ?limit=50000 answered with 5000 rows and ?start=abc answered from the
// top, both silently — a substituted page or offset is indistinguishable
// from the caller's own, so a paging bug looks like missing data. The
// declaration bounds them instead.
func TestNodeSyslogPagingIsBoundedRatherThanClamped(t *testing.T) {
	const path = clusterScope + "/nodes/:node_name/syslog"
	e := declaredEndpoint(t, fiber.MethodGet, path)
	if got := e.Parameters["start"].Default; got != -1 {
		t.Errorf("start default = %#v, want -1 — the value the handler substituted", got)
	}
	if got := e.Parameters["limit"].Default; got != 500 {
		t.Errorf("limit default = %#v, want 500", got)
	}

	for _, tt := range []struct {
		query string
		want  int
		start int64
		limit int64
	}{
		{query: "", want: fiber.StatusNoContent, start: -1, limit: 500},
		{query: "?start=0&limit=5000", want: fiber.StatusNoContent, start: 0, limit: 5000},
		{query: "?limit=50000", want: fiber.StatusBadRequest},
		{query: "?limit=0", want: fiber.StatusBadRequest},
		// strconv.Atoi mapped this to 0 and read from the top.
		{query: "?start=abc", want: fiber.StatusBadRequest},
		{query: "?start=-2", want: fiber.StatusBadRequest},
		{query: "?lim=10", want: fiber.StatusBadRequest},
	} {
		t.Run(tt.query, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodGet, path, cap))
			status, env := send(t, app, httptest.NewRequest(http.MethodGet, nodeRoute(path)+tt.query, nil))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
			if tt.want != fiber.StatusNoContent {
				return
			}
			if got := cap.params.Int("start"); got != tt.start {
				t.Errorf("start = %d, want %d", got, tt.start)
			}
			if got := cap.params.Int("limit"); got != tt.limit {
				t.Errorf("limit = %d, want %d", got, tt.limit)
			}
		})
	}
}

// TestNodeJournalLastEntriesStaysDefaultless is the journal's counterpart
// to the disk-attach index: the parameter carries NO default, because the
// handler's fallback to 500 lines turns on "the caller bounded this request
// no other way" — a cross-field rule no per-parameter default can express.
// The handler's p.OptInt read would ignore one (apischema.Property.Default);
// the docs would not, and would promise a line count on every cursor-paged
// request.
func TestNodeJournalLastEntriesStaysDefaultless(t *testing.T) {
	const path = clusterScope + "/nodes/:node_name/journal"
	e := declaredEndpoint(t, fiber.MethodGet, path)
	last := e.Parameters["lastentries"]
	if !last.Optional {
		t.Error("lastentries is required; a caller must be able to page by cursor instead")
	}
	if last.Default != nil {
		t.Errorf("lastentries declares default %#v; it must have NONE — an omitted one asks for no "+
			"line count, and a default would document one", last.Default)
	}

	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodGet, path, cap))
	status, env := send(t, app, httptest.NewRequest(http.MethodGet, nodeRoute(path)+"?startcursor=s=abc", nil))
	if status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204", status, env.Message)
	}
	if cap.params.Has("lastentries") {
		t.Error("lastentries reads as supplied on a cursor-paged request")
	}

	// And the bound still bites at both ends.
	for _, q := range []string{"?lastentries=0", "?lastentries=50000", "?lastentries=abc"} {
		cap := &capture{}
		app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodGet, path, cap))
		if status, env := send(t, app, httptest.NewRequest(http.MethodGet, nodeRoute(path)+q, nil)); status != fiber.StatusBadRequest {
			t.Errorf("%q: status = %d (%q), want 400", q, status, env.Message)
		}
	}
}

// TestNodeSyslogTimesKeepTheirEmptySentinel is the compatibility assertion
// for this domain.
//
// The syslog panel sends since and until only when they are set, but an
// external caller sending ?since= has always meant "use the default
// window". apischema treats "" as a value the caller supplied and every
// registered format rejects it, so borrowing a format for either would 400
// a request that has always worked.
func TestNodeSyslogTimesKeepTheirEmptySentinel(t *testing.T) {
	for _, path := range []string{
		clusterScope + "/nodes/:node_name/syslog",
		clusterScope + "/nodes/:node_name/journal",
	} {
		t.Run(path, func(t *testing.T) {
			e := declaredEndpoint(t, fiber.MethodGet, path)
			for _, name := range []string{"since", "until"} {
				if got := e.Parameters[name].Format; got != "" {
					t.Errorf("%s declares format %q; the empty string is a meaningful value here", name, got)
				}
			}
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodGet, path, cap))
			status, env := send(t, app, httptest.NewRequest(http.MethodGet, nodeRoute(path)+"?since=&until=", nil))
			if status != fiber.StatusNoContent {
				t.Fatalf("status = %d (%q), want 204 — an empty window is how the default is asked for",
					status, env.Message)
			}
			if got := cap.params.String("since"); got != "" {
				t.Errorf("since = %q, want the empty sentinel to survive", got)
			}
		})
	}
}

// TestNodeEvacuateTargetKeepsItsEmptySentinel is the same assertion for the
// one body parameter with a sentinel: the dialog sends target_node
// unconditionally and leaves it EMPTY to mean "let Nexara choose", which
// the handler branches on twice.
func TestNodeEvacuateTargetKeepsItsEmptySentinel(t *testing.T) {
	const path = clusterScope + "/nodes/:node_name/evacuate"
	e := declaredEndpoint(t, fiber.MethodPost, path)
	if got := e.Parameters["target_node"].Format; got != "" {
		t.Errorf("target_node declares format %q; the empty string is a meaningful value here", got)
	}

	for _, tt := range []struct {
		body string
		want int
	}{
		{`{}`, fiber.StatusNoContent},
		{`{"target_node":""}`, fiber.StatusNoContent},
		{`{"target_node":"pve-02"}`, fiber.StatusNoContent},
		{`{"target_node":"a/b"}`, fiber.StatusBadRequest},
		{`{"target":"pve-02"}`, fiber.StatusBadRequest},
	} {
		t.Run(tt.body, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodPost, path, cap))
			status, env := send(t, app, jsonRequest(http.MethodPost, nodeRoute(path), tt.body))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
		})
	}
}

// TestNodeRowIDRoutesAreGatedByTheirDeclaration proves one of this
// domain's gates end to end — that the declaration is what refuses a
// caller, not a call the handler still makes.
func TestNodeRowIDRoutesAreGatedByTheirDeclaration(t *testing.T) {
	const path = clusterScope + "/nodes/:node_id/disks"
	e := declaredEndpoint(t, fiber.MethodGet, path)
	if e.Permissions.Describe() != "view:node" {
		t.Fatalf("the disk listing declares %q, want view:node", e.Permissions.Describe())
	}

	cap := &capture{}
	gated := e
	gated.Handler = cap.handler()
	target := nodeRoute(path)

	t.Run("a caller holding an unrelated grant is refused", func(t *testing.T) {
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:vm": true}), gated)
		status, _ := send(t, app, authedRequest(http.MethodGet, target))
		if status != fiber.StatusForbidden {
			t.Fatalf("status = %d, want 403", status)
		}
		if cap.called {
			t.Error("the handler ran for a caller without the declared permission")
		}
	})

	t.Run("a caller holding view:node gets through", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:node": true}), gated)
		status, env := send(t, app, authedRequest(http.MethodGet, target))
		if status != fiber.StatusNoContent {
			t.Fatalf("status = %d (%q), want 204", status, env.Message)
		}
		if !cap.called {
			t.Error("the handler did not run for a caller holding the declared permission")
		}
	})

	t.Run("an anonymous caller is refused before the gate", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:node": true}), gated)
		status, _ := send(t, app, httptest.NewRequest(http.MethodGet, target, nil))
		if status != fiber.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", status)
		}
		if cap.called {
			t.Error("the handler ran for a request carrying no session")
		}
	})

	t.Run("a node id that is not a uuid never reaches the handler", func(t *testing.T) {
		cap := &capture{}
		app := newRegistryApp(t, noAuth(), probeNodeEndpoint(t, fiber.MethodGet, path, cap))
		bad := strings.Replace(target, testNodeRowID, "not-a-uuid", 1)
		status, env := send(t, app, httptest.NewRequest(http.MethodGet, bad, nil))
		if status != fiber.StatusBadRequest {
			t.Fatalf("status = %d (%q), want 400", status, env.Message)
		}
		if cap.called {
			t.Error("the handler ran for a node id the schema rejected")
		}
	})
}

// TestEveryNodeEndpointIsDocumented holds the declarations to the standard
// that makes this whole effort worth doing.
func TestEveryNodeEndpointIsDocumented(t *testing.T) {
	for key, e := range declaredNodeEndpoints(t) {
		if err := e.Parameters.Compile(); err != nil {
			t.Errorf("%s: %v", key, err)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s has no description", key)
		}
		if e.Group != "Nodes" {
			t.Errorf("%s is in group %q, want Nodes", key, e.Group)
		}
		for name, prop := range e.Parameters {
			if strings.TrimSpace(prop.Description) == "" {
				t.Errorf("%s: parameter %q has no description", key, name)
			}
		}
	}
}

// TestNodeNameClientAcceptsEveryNameTheFormatDoes closes the loop between the declaration and
// the client, from the client's side: TestNodeNameFormatIsNoLooserThanTheShellGuard keeps a
// bad name out; this pins that a name the declaration ADMITS reaches Proxmox, because the
// layer that refuses it has no way to say so. proxmox.validateNodeName is reached from more
// than declared routes (the collector, scheduler and DRS, rolling and migration engines call
// the same methods with node names PVE chose), and reconcileRunningTasks swallows the error
// and files the task as vanished, so an over-tight client guard surfaces as missing data. It
// drives the witnesses from apischema.LookupRule rather than a restated list. "pve..01"
// motivated it: validateNodeName used to refuse ".." as a SUBSTRING.
func TestNodeNameClientAcceptsEveryNameTheFormatDoes(t *testing.T) {
	rule, ok := apischema.LookupRule("node-name")
	if !ok {
		t.Fatal("apischema has no node-name rule; this guard would pass vacuously")
	}
	if len(rule.Accepts) == 0 {
		t.Fatal("node-name carries no Accepts witnesses; this guard would pass vacuously")
	}

	for _, node := range rule.Accepts {
		// url.PathEscape in the name so that a witness added later cannot
		// corrupt the output of the run that catches the regression.
		t.Run(url.PathEscape(node), func(t *testing.T) {
			// RequestURI and not URL.Path: net/http has already decoded Path
			// by the time this runs, which makes "%2F.." and "/.."
			// indistinguishable.
			var seen []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen = append(seen, r.RequestURI)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":null}`))
			}))
			defer srv.Close()

			client, err := proxmox.NewClient(proxmox.ClientConfig{
				BaseURL:     srv.URL,
				TokenID:     "user@pam!test",
				TokenSecret: "secret-token-value",
			})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			if _, err := client.GetNodeStatus(context.Background(), node); err != nil {
				t.Fatalf("the client refuses %q, which the node-name format accepts: %v — "+
					"a route may declare this name and then never be able to act on it", node, err)
			}
			want := "/api2/json/nodes/" + url.PathEscape(node) + "/status"
			if len(seen) != 1 {
				t.Fatalf("issued %d requests %q, want exactly 1", len(seen), seen)
			}
			if seen[0] != want {
				t.Errorf("request target = %q, want %q", seen[0], want)
			}
		})
	}
}

// TestNodeReportIsRedactedOnItsWayOut follows the download through the real
// declaration and handler: the subscription key leaves masked, and the
// datacenter notes only to a caller holding manage:cluster.
func TestNodeReportIsRedactedOnItsWayOut(t *testing.T) {
	t.Parallel()
	report := "# pvesubscription get\nkey: pve2c-0123456789\n\n# cat /etc/pve/datacenter.cfg\n#dc note\nkeyboard: en-us\n"
	raw, _ := json.Marshal(report)
	for _, manager := range []bool{false, true} {
		pve := &haCreatePVE{replies: map[string]string{"GET /api2/json/nodes/pve-01/report": string(raw)}}
		dbtx := &haCreateDBTX{}
		e := declaredEndpoint(t, fiber.MethodGet, "/api/v1/clusters/:cluster_id/nodes/:node_name/report")
		e.Handler = handlers.NewNodeHandler(db.New(dbtx), haCreateEncKey, nil).GetNodeReport
		app := newHAStandInApp(t, e, pve, dbtx, map[string]bool{"manage:node": true, "manage:cluster": manager})
		req := jsonRequest(fiber.MethodGet, "/api/v1/clusters/"+testClusterID+"/nodes/pve-01/report", "")
		req.Header.Set("X-Test-User", "yes")
		status, body := sendBody(t, app, req)
		if status != fiber.StatusOK {
			t.Fatalf("manager=%v: status %d %s", manager, status, body)
		}
		if strings.Contains(string(body), "pve2c-0123456789") {
			t.Errorf("manager=%v: the subscription key left unmasked: %s", manager, body)
		}
		if has := strings.Contains(string(body), "dc note"); has != manager {
			t.Errorf("manager=%v: the datacenter notes in the report = %v", manager, has)
		}
	}
}
