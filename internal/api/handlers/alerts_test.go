package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/notifications"
)

func baseAlertRule() db.AlertRule {
	return db.AlertRule{
		ID:              uuid.New(),
		Name:            "High CPU",
		Description:     "fires when cpu is hot",
		Enabled:         true,
		Severity:        "warning",
		Metric:          "cpu_usage",
		Operator:        ">",
		Threshold:       90,
		DurationSeconds: 300,
		ScopeType:       "cluster",
		ClusterID:       pgtype.UUID{Bytes: uuid.New(), Valid: true},
		CooldownSeconds: 600,
		EscalationChain: json.RawMessage(`[]`),
		MessageTemplate: "",
	}
}

// storedScope is the scope resolveAlertRuleScope hands the merge for a request
// that leaves every scope field alone.
func storedScope(r db.AlertRule) alertRuleScope {
	return alertRuleScope{
		ScopeType: r.ScopeType,
		ClusterID: r.ClusterID,
		NodeID:    r.NodeID,
		VMVmid:    r.VmVmid,
	}
}

// TestMergeAlertRuleUpdate pins the partial-update merge contract the UI relies
// on. Bodies decode through encoding/json like the real handler so the
// pointer-vs-zero distinction (nil = absent, non-nil zero = explicit set) is
// exercised end to end. Regression background: the enable/disable toggle used
// to send a placeholder threshold of 0, which turned rules like
// "cpu_usage > 90" into "cpu_usage > 0".
func TestMergeAlertRuleUpdate(t *testing.T) {
	tests := []struct {
		name     string
		existing func(r db.AlertRule) db.AlertRule
		// scope is what the handler would have resolved for this body; nil
		// means the request touched no scope field, so the stored one stands.
		scope   func(r db.AlertRule) alertRuleScope
		body    string
		wantErr bool
		check   func(t *testing.T, existing db.AlertRule, params db.UpdateAlertRuleParams)
	}{
		{
			name: "enabled-only body keeps everything else",
			body: `{"enabled":false}`,
			check: func(t *testing.T, existing db.AlertRule, params db.UpdateAlertRuleParams) {
				// Explicit want-literal built from the existing row — an
				// independent oracle, deliberately not derived from a second
				// mergeAlertRuleUpdate call.
				want := db.UpdateAlertRuleParams{
					ID:              existing.ID,
					Name:            existing.Name,
					Description:     existing.Description,
					Enabled:         false,
					Severity:        existing.Severity,
					Metric:          existing.Metric,
					Operator:        existing.Operator,
					Threshold:       existing.Threshold,
					DurationSeconds: existing.DurationSeconds,
					ScopeType:       existing.ScopeType,
					ClusterID:       existing.ClusterID,
					NodeID:          existing.NodeID,
					VmVmid:          existing.VmVmid,
					CooldownSeconds: existing.CooldownSeconds,
					EscalationChain: existing.EscalationChain,
					MessageTemplate: existing.MessageTemplate,
				}
				if !reflect.DeepEqual(params, want) {
					t.Fatalf("params = %+v, want %+v", params, want)
				}
			},
		},
		{
			name: "explicit zero threshold is applied",
			body: `{"threshold":0}`,
			check: func(t *testing.T, _ db.AlertRule, params db.UpdateAlertRuleParams) {
				if params.Threshold != 0 {
					t.Fatalf("threshold = %v, want 0 (a present zero is an explicit set)", params.Threshold)
				}
				if !params.Enabled {
					t.Fatal("enabled must keep its stored value")
				}
			},
		},
		{
			// "" is the sentinel the engine reads as "use the built-in
			// message", so clearing has to be expressible on the wire.
			name: "empty message_template clears the custom template",
			existing: func(r db.AlertRule) db.AlertRule {
				r.MessageTemplate = "{{.ResourceName}} is hot"
				return r
			},
			body: `{"message_template":""}`,
			check: func(t *testing.T, _ db.AlertRule, params db.UpdateAlertRuleParams) {
				if params.MessageTemplate != "" {
					t.Fatalf("message_template = %q, want cleared", params.MessageTemplate)
				}
			},
		},
		{
			name: "omitted message_template keeps the stored one",
			existing: func(r db.AlertRule) db.AlertRule {
				r.MessageTemplate = "{{.ResourceName}} is hot"
				return r
			},
			body: `{"enabled":true}`,
			check: func(t *testing.T, existing db.AlertRule, params db.UpdateAlertRuleParams) {
				if params.MessageTemplate != existing.MessageTemplate {
					t.Fatalf("message_template = %q, want %q", params.MessageTemplate, existing.MessageTemplate)
				}
			},
		},
		{
			name: "empty description clears it",
			body: `{"description":""}`,
			check: func(t *testing.T, _ db.AlertRule, params db.UpdateAlertRuleParams) {
				if params.Description != "" {
					t.Fatalf("description = %q, want cleared", params.Description)
				}
			},
		},
		{
			// A vm→cluster rescope used to keep vm_vmid, which the engine then
			// stamped onto every alert the rule raised.
			name: "rescoping to cluster drops the vm binding",
			existing: func(r db.AlertRule) db.AlertRule {
				r.ScopeType = "vm"
				r.VmVmid = pgtype.Int4{Int32: 101, Valid: true}
				return r
			},
			scope: func(r db.AlertRule) alertRuleScope {
				s := storedScope(r)
				s.ScopeType = "cluster"
				return s
			},
			body: `{"scope_type":"cluster"}`,
			check: func(t *testing.T, _ db.AlertRule, params db.UpdateAlertRuleParams) {
				if params.VmVmid.Valid {
					t.Fatalf("vm_vmid = %+v, want cleared on a cluster-scoped rule", params.VmVmid)
				}
			},
		},
		{
			name: "rescoping to vm without a vmid is rejected",
			scope: func(r db.AlertRule) alertRuleScope {
				s := storedScope(r)
				s.ScopeType = "vm"
				return s
			},
			body:    `{"scope_type":"vm"}`,
			wantErr: true,
		},
		{
			name: "rescoping to node without a node_id is rejected",
			scope: func(r db.AlertRule) alertRuleScope {
				s := storedScope(r)
				s.ScopeType = "node"
				return s
			},
			body:    `{"scope_type":"node"}`,
			wantErr: true,
		},
		{
			// Rules predating the scope checks may be incoherent; the toggle
			// must not start failing on them.
			name: "untouched scope is not re-checked on a legacy incoherent rule",
			existing: func(r db.AlertRule) db.AlertRule {
				r.ScopeType = "vm" // stored without a vm_vmid
				return r
			},
			body: `{"enabled":false}`,
			check: func(t *testing.T, _ db.AlertRule, params db.UpdateAlertRuleParams) {
				if params.ScopeType != "vm" {
					t.Fatalf("scope_type = %q, want the stored value untouched", params.ScopeType)
				}
			},
		},
		{
			name:    "invalid metric rejected",
			body:    `{"metric":"not_a_metric"}`,
			wantErr: true,
		},
		{
			name:    "invalid severity rejected",
			body:    `{"severity":"catastrophic"}`,
			wantErr: true,
		},
		{
			// Ranging over an integer can stall the evaluation tick.
			name:    "a template with a range rejected",
			body:    `{"message_template":"{{range 99999999999}}{{end}}"}`,
			wantErr: true,
		},
		{
			name:    "a template calling a template rejected",
			body:    `{"message_template":"{{define \"a\"}}x{{end}}{{template \"a\"}}"}`,
			wantErr: true,
		},
		{
			name:    "out-of-range duration rejected",
			body:    `{"duration_seconds":86401}`,
			wantErr: true,
		},
		{
			// The metric/scope pair is validated on the MERGED values: moving
			// an existing node-scoped rule to snapshot_age_days must be
			// rejected even though the request never mentions scope_type.
			name: "snapshot_age_days with node scope rejected",
			existing: func(r db.AlertRule) db.AlertRule {
				r.ScopeType = "node"
				r.NodeID = pgtype.UUID{Bytes: uuid.New(), Valid: true}
				return r
			},
			body:    `{"metric":"snapshot_age_days"}`,
			wantErr: true,
		},
		{
			// Same rule for the Veeam guest metrics, which read the same kind
			// of per-guest inventory.
			name: "veeam_rpo_hours with node scope rejected",
			existing: func(r db.AlertRule) db.AlertRule {
				r.ScopeType = "node"
				r.NodeID = pgtype.UUID{Bytes: uuid.New(), Valid: true}
				return r
			},
			body:    `{"metric":"veeam_rpo_hours"}`,
			wantErr: true,
		},
		{
			// A repository is shared across every cluster its server
			// protects, so a cluster-scoped rule would be a claim about
			// infrastructure that cluster does not own.
			name:    "veeam_repo_used_percent with cluster scope rejected",
			body:    `{"metric":"veeam_repo_used_percent"}`,
			wantErr: true,
		},
		{
			// And the converse: a per-node metric has nothing to read at
			// global scope, so it would never fire either.
			name: "cpu_usage with global scope rejected",
			scope: func(r db.AlertRule) alertRuleScope {
				s := storedScope(r)
				s.ScopeType = "global"
				return s
			},
			body:    `{"scope_type":"global"}`,
			wantErr: true,
		},
		{
			name: "cpu_usage with ups scope rejected",
			scope: func(r db.AlertRule) alertRuleScope {
				s := storedScope(r)
				s.ScopeType, s.UpsID = "ups", pgtype.UUID{Bytes: uuid.New(), Valid: true}
				return s
			},
			body:    `{"scope_type":"ups"}`,
			wantErr: true,
		},
		{
			// A malware verdict is 0-3. The form's percentage default of 90
			// produced a rule that was accepted, stored, evaluated every tick,
			// and could never be true.
			name:    "veeam_malware_status threshold out of range rejected",
			body:    `{"metric":"veeam_malware_status","threshold":90}`,
			wantErr: true,
		},
		{
			name:    "veeam_malware_status threshold in range accepted",
			body:    `{"metric":"veeam_malware_status","threshold":2}`,
			wantErr: false,
		},
		{
			name: "veeam_repo_used_percent with global scope accepted",
			scope: func(r db.AlertRule) alertRuleScope {
				s := storedScope(r)
				s.ScopeType = "global"
				return s
			},
			body:    `{"metric":"veeam_repo_used_percent","scope_type":"global"}`,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			existing := baseAlertRule()
			if tt.existing != nil {
				existing = tt.existing(existing)
			}
			scope := storedScope(existing)
			if tt.scope != nil {
				scope = tt.scope(existing)
			}
			var req createAlertRuleRequest
			if err := json.Unmarshal([]byte(tt.body), &req); err != nil {
				t.Fatalf("unmarshal %q: %v", tt.body, err)
			}

			params, err := mergeAlertRuleUpdate(existing, req, scope)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("mergeAlertRuleUpdate(%s) = nil error, want rejection", tt.body)
				}
				return
			}
			if err != nil {
				t.Fatalf("mergeAlertRuleUpdate(%s): %v", tt.body, err)
			}
			if tt.check != nil {
				tt.check(t, existing, params)
			}
		})
	}
}

func TestNormalizeAlertRuleScope(t *testing.T) {
	cluster := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	node := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	vmid := pgtype.Int4{Int32: 101, Valid: true}

	ups := pgtype.UUID{Bytes: uuid.New(), Valid: true}

	tests := []struct {
		name     string
		in       alertRuleScope
		wantNode bool
		wantVM   bool
		wantUps  bool
		// A UPS's rule is filed under no cluster, as a global rule is: one
		// left on it would hand the cluster's alert viewers its alerts.
		dropsCluster bool
	}{
		{
			name: "cluster scope keeps neither binding",
			in:   alertRuleScope{ScopeType: "cluster", ClusterID: cluster, NodeID: node, VMVmid: vmid},
		},
		{
			name:     "node scope keeps the node only",
			in:       alertRuleScope{ScopeType: "node", ClusterID: cluster, NodeID: node, VMVmid: vmid},
			wantNode: true,
		},
		{
			name:   "vm scope keeps the vmid only",
			in:     alertRuleScope{ScopeType: "vm", ClusterID: cluster, NodeID: node, VMVmid: vmid},
			wantVM: true,
		},
		{
			name:         "ups scope keeps the UPS alone",
			in:           alertRuleScope{ScopeType: "ups", ClusterID: cluster, NodeID: node, VMVmid: vmid, UpsID: ups},
			wantUps:      true,
			dropsCluster: true,
		},
		{
			name: "another scope drops a stored UPS",
			in:   alertRuleScope{ScopeType: "cluster", ClusterID: cluster, UpsID: ups},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeAlertRuleScope(tt.in)
			if got.NodeID.Valid != tt.wantNode {
				t.Errorf("node_id valid = %v, want %v", got.NodeID.Valid, tt.wantNode)
			}
			if got.VMVmid.Valid != tt.wantVM {
				t.Errorf("vm_vmid valid = %v, want %v", got.VMVmid.Valid, tt.wantVM)
			}
			if got.UpsID.Valid != tt.wantUps {
				t.Errorf("ups_id valid = %v, want %v", got.UpsID.Valid, tt.wantUps)
			}
			if tt.dropsCluster && got.ClusterID.Valid {
				t.Errorf("cluster_id = %+v, want none", got.ClusterID)
			} else if !tt.dropsCluster && got.ClusterID != tt.in.ClusterID {
				t.Errorf("cluster_id = %+v, want it untouched", got.ClusterID)
			}
		})
	}
}

// Every scope type needs the binding the engine evaluates on; without it the
// rule is accepted and then fails on every tick without ever firing.
func TestValidateAlertRuleScope(t *testing.T) {
	cluster := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	node := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	vmid := pgtype.Int4{Int32: 101, Valid: true}

	tests := []struct {
		name    string
		scope   alertRuleScope
		wantErr bool
	}{
		{name: "cluster with cluster_id", scope: alertRuleScope{ScopeType: "cluster", ClusterID: cluster}},
		{name: "cluster without cluster_id", scope: alertRuleScope{ScopeType: "cluster"}, wantErr: true},
		{name: "node with node_id", scope: alertRuleScope{ScopeType: "node", ClusterID: cluster, NodeID: node}},
		{name: "node without node_id", scope: alertRuleScope{ScopeType: "node", ClusterID: cluster}, wantErr: true},
		{name: "vm with cluster and vmid", scope: alertRuleScope{ScopeType: "vm", ClusterID: cluster, VMVmid: vmid}},
		{name: "vm without vmid", scope: alertRuleScope{ScopeType: "vm", ClusterID: cluster}, wantErr: true},
		{name: "vm without cluster_id", scope: alertRuleScope{ScopeType: "vm", VMVmid: vmid}, wantErr: true},
		{name: "ups with ups_id", scope: alertRuleScope{ScopeType: "ups", UpsID: pgtype.UUID{Bytes: uuid.New(), Valid: true}}},
		{name: "ups without ups_id", scope: alertRuleScope{ScopeType: "ups"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAlertRuleScope(tt.scope)
			if tt.wantErr && err == nil {
				t.Fatal("got nil error, want rejection")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("got %v, want accepted", err)
			}
		})
	}
}

// newAlertRuleTestApp wires CreateRule with NIL queries: every case below must
// reach its verdict before any database access, so a regression that moves the
// node lookup ahead of the permission gate panics on the nil Queries and fails
// loudly instead of silently reintroducing a node-existence oracle.
// alertTestCluster is the one cluster the cluster-alert-manager role manages.
var alertTestCluster = uuid.MustParse("a7300000-0000-4000-8000-000000000001")

func newAlertRuleTestApp(t *testing.T) *fiber.App {
	t.Helper()
	handler := NewAlertHandler(nil, testEncryptionKey, nil, nil)
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		if role := c.Get("X-Test-Role"); role != "" {
			c.Locals("role", role)
			c.Locals("user_id", uuid.New())
		}
		return c.Next()
	})
	installStubEngineMiddleware(app)
	app.Use(func(c fiber.Ctx) error {
		switch c.Get("X-Test-Role") {
		case "alert-manager": // global manage:alert and nothing else
			c.Locals("rbac_engine", newGrantEngine("manage:alert"))
		case "cluster-alert-manager": // manage:alert on one cluster, view:ups everywhere
			c.Locals("rbac_engine", upsCaller{clusterGrantEngine{"manage", "alert", alertTestCluster}, []string{"view:ups"}})
		}
		return c.Next()
	})
	app.Post("/alert-rules", handler.CreateRule)
	return app
}

// A rule whose scope has no binding is one the engine can never evaluate: it
// errors once per tick, forever, and the rule silently never fires. Creating
// one used to return 201.
func TestCreateRule_GatesAndScopeBindings(t *testing.T) {
	app := newAlertRuleTestApp(t)
	clusterID := uuid.New().String()
	nodeID := uuid.New().String()
	upsID := uuid.New().String()
	const base = `"name":"x","metric":"cpu_usage","operator":">","threshold":90`
	const ups = `"name":"x","metric":"ups_on_battery","operator":">","threshold":0,"scope_type":"ups"`

	tests := []struct {
		name   string
		role   string
		body   string
		status int
	}{
		{
			name:   "a node-scoped create is refused before the node lookup",
			role:   "viewer",
			body:   `{` + base + `,"scope_type":"node","cluster_id":"` + clusterID + `","node_id":"` + nodeID + `"}`,
			status: http.StatusForbidden,
		},
		{
			name:   "no cluster permission is refused",
			role:   "viewer",
			body:   `{` + base + `,"cluster_id":"` + clusterID + `"}`,
			status: http.StatusForbidden,
		},
		{
			name:   "a rule naming no cluster needs global manage:alert",
			role:   "viewer",
			body:   `{` + base + `}`,
			status: http.StatusForbidden,
		},
		{
			name:   "node_id without a cluster_id would authorize after the lookup",
			role:   "admin",
			body:   `{` + base + `,"scope_type":"node","node_id":"` + nodeID + `"}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "cluster scope needs a cluster",
			role:   "admin",
			body:   `{` + base + `}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "node scope needs a node",
			role:   "admin",
			body:   `{` + base + `,"scope_type":"node","cluster_id":"` + clusterID + `"}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "vm scope needs a vmid",
			role:   "admin",
			body:   `{` + base + `,"scope_type":"vm","cluster_id":"` + clusterID + `"}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "a vmid on a cluster-scoped rule is refused, not dropped",
			role:   "admin",
			body:   `{` + base + `,"cluster_id":"` + clusterID + `","vm_vmid":101}`,
			status: http.StatusBadRequest,
		},
		{
			// Its cluster would pass the cluster's own check, then be stripped:
			// a rule filed under no cluster on the strength of a cluster grant.
			name:   "a UPS's rule names no cluster, so a cluster's grant cannot make one",
			role:   "cluster-alert-manager",
			body:   `{` + ups + `,"cluster_id":"` + alertTestCluster.String() + `","ups_id":"` + upsID + `"}`,
			status: http.StatusForbidden,
		},
		{
			// Its alerts name the worst UPS and its reading, as a UPS's rule's do.
			name:   "a rule on a UPS metric needs view:ups at global scope too",
			role:   "alert-manager",
			body:   `{"name":"x","metric":"ups_on_battery","operator":">","threshold":0,"scope_type":"global"}`,
			status: http.StatusForbidden,
		},
		{
			name:   "binding a UPS needs view:ups before the UPS is looked up",
			role:   "alert-manager",
			body:   `{` + ups + `,"ups_id":"` + upsID + `"}`,
			status: http.StatusForbidden,
		},
		{
			name:   "ups scope needs a UPS",
			role:   "admin",
			body:   `{` + ups + `}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "name is required",
			role:   "admin",
			body:   `{"metric":"cpu_usage","operator":">","threshold":90,"cluster_id":"` + clusterID + `"}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "threshold is required",
			role:   "admin",
			body:   `{"name":"x","metric":"cpu_usage","operator":">","cluster_id":"` + clusterID + `"}`,
			status: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/alert-rules", bytes.NewReader([]byte(tt.body)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-Role", tt.role)

			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != tt.status {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status = %d, want %d (body %s)", resp.StatusCode, tt.status, body)
			}
		})
	}
}

func TestValidateAlertRuleBindings(t *testing.T) {
	vmid := int32(101)

	tests := []struct {
		name      string
		req       createAlertRuleRequest
		scopeType string
		wantErr   bool
	}{
		{name: "node_id with node scope", req: createAlertRuleRequest{NodeID: uuid.New().String()}, scopeType: "node"},
		{name: "node_id with cluster scope", req: createAlertRuleRequest{NodeID: uuid.New().String()}, scopeType: "cluster", wantErr: true},
		{name: "node_id with vm scope", req: createAlertRuleRequest{NodeID: uuid.New().String()}, scopeType: "vm", wantErr: true},
		{name: "vm_vmid with vm scope", req: createAlertRuleRequest{VMVmid: &vmid}, scopeType: "vm"},
		{name: "vm_vmid with cluster scope", req: createAlertRuleRequest{VMVmid: &vmid}, scopeType: "cluster", wantErr: true},
		{name: "vm_vmid with node scope", req: createAlertRuleRequest{VMVmid: &vmid}, scopeType: "node", wantErr: true},
		{name: "no binding at all", req: createAlertRuleRequest{}, scopeType: "cluster"},
		{name: "ups_id with ups scope", req: createAlertRuleRequest{UpsID: uuid.New().String()}, scopeType: "ups"},
		{name: "ups_id with global scope", req: createAlertRuleRequest{UpsID: uuid.New().String()}, scopeType: "global", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAlertRuleBindings(tt.req, tt.scopeType)
			if tt.wantErr && err == nil {
				t.Fatal("got nil error, want rejection")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("got %v, want accepted", err)
			}
		})
	}
}

func TestAlertRuleScopeTouched(t *testing.T) {
	vmid := int32(101)

	tests := []struct {
		name string
		req  createAlertRuleRequest
		want bool
	}{
		{name: "empty body", req: createAlertRuleRequest{}},
		{name: "enabled only", req: createAlertRuleRequest{Enabled: new(bool)}},
		{name: "scope_type", req: createAlertRuleRequest{ScopeType: "vm"}, want: true},
		{name: "cluster_id", req: createAlertRuleRequest{ClusterID: uuid.New().String()}, want: true},
		{name: "node_id", req: createAlertRuleRequest{NodeID: uuid.New().String()}, want: true},
		{name: "vm_vmid", req: createAlertRuleRequest{VMVmid: &vmid}, want: true},
		{name: "ups_id", req: createAlertRuleRequest{UpsID: uuid.New().String()}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := alertRuleScopeTouched(tt.req); got != tt.want {
				t.Fatalf("alertRuleScopeTouched = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestMaxDurationFor pins the metric-aware duration cap.
//
// The uniform 86400 cap that preceded it made pve_backup_failed unable to watch
// a weekly backup at all: the window could never reach back far enough to
// include the run it existed to check, so the rule was accepted, stored,
// evaluated every tick, and could never fire. The browser caught this — the
// API rejected a 30-day window with "must be between 0 and 86400" — which no
// unit test would have, because every test until now used the default 300.
func TestMaxDurationFor(t *testing.T) {
	tests := []struct {
		metric string
		want   int32
	}{
		// Windowed: duration_seconds is the span being counted.
		{"pve_backup_failed", maxWindowedDurationSec},
		{"pve_task_failed", maxWindowedDurationSec},
		// Level metrics: duration_seconds is how long the threshold must hold,
		// where more than a day is already an extreme rule.
		{"cpu_usage", maxDurationSec},
		{"mem_percent", maxDurationSec},
		{"veeam_job_failed", maxDurationSec},
		{"snapshot_age_days", maxDurationSec},
		// An unknown metric is rejected before the cap is consulted; the
		// conservative default is still the right answer here.
		{"bogus", maxDurationSec},
	}
	for _, tt := range tests {
		if got := maxDurationFor(tt.metric); got != tt.want {
			t.Errorf("maxDurationFor(%q) = %d, want %d", tt.metric, got, tt.want)
		}
	}

	if maxWindowedDurationSec <= 7*24*60*60 {
		t.Errorf("windowed cap %d does not exceed a week, so a weekly backup "+
			"cannot be covered by its own alert window", maxWindowedDurationSec)
	}
}

// A stored rule on a UPS metric answers for view:ups while an update leaves it
// live, and turning it off stays open to whoever can reach it.
func TestUpdateRule_UpsMetricNeedsViewUps(t *testing.T) {
	t.Parallel()
	rule := db.AlertRule{ID: uuid.New(), Name: "x", Enabled: true, Severity: "warning", Metric: "ups_on_battery",
		Operator: ">", ScopeType: "global", EscalationChain: json.RawMessage("[]")}
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"retuned and left live", `{"threshold":1}`, http.StatusForbidden},
		// Moved to another UPS metric while turned off: still a UPS rule.
		{"retuned while turned off", `{"metric":"ups_load","enabled":false}`, http.StatusForbidden},
		{"turned off", `{"enabled":false}`, http.StatusOK},
	} {
		dbtx := &auditRowsDBTX{rowFor: map[string]any{"GetAlertRule": rule, "UpdateAlertRule": rule},
			execOK: map[string]bool{"InsertAuditLog": true}}
		h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, nil)
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.Use(func(c fiber.Ctx) error {
			c.Locals("user_id", uuid.New())
			c.Locals("rbac_engine", newGrantEngine("manage:alert")) // and no view:ups
			return c.Next()
		})
		app.Put("/alert-rules/:id", h.UpdateRule)
		req := httptest.NewRequest(http.MethodPut, "/alert-rules/"+rule.ID.String(), bytes.NewReader([]byte(tc.body)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, resp.StatusCode, tc.want)
		}
	}
}

// Without the global view:ups no alert route serves a UPS alert: the listings
// and the counts, the dead-letter queue's included, send the UPS metrics to SQL
// as hidden, the alert listing drops a UPS row that comes back anyway, and one
// alert answers 404 as if missing. The view:ups pass is the anchor: the same
// rows and routes then serve it.
func TestAlertReads_HideUPSAlertsWithoutViewUps(t *testing.T) {
	t.Parallel()
	upsAlert := db.AlertHistory{ID: uuid.New(), State: "firing", Metric: notifications.MetricUPSOnBattery}
	cpuAlert := db.AlertHistory{ID: uuid.New(), State: "firing", Metric: "cpu_usage"}
	idParam := apischema.Properties{"id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}
	for _, canUps := range []bool{false, true} {
		grants := []string{"view:alert", "acknowledge:alert", "view:notification_dlq"}
		wantHidden, wantStatus := notifications.UPSMetrics(), http.StatusNotFound
		if canUps {
			grants, wantHidden, wantStatus = append(grants, "view:ups"), []string{}, http.StatusOK
		}
		dbtx := &auditRowsDBTX{rowsFor: map[string][]any{"ListAlertHistoryFiltered": {upsAlert, cpuAlert}},
			rowFor: map[string]any{"GetAlertHistory": upsAlert, "GetAlertSummary": db.GetAlertSummaryRow{},
				"CountNotificationDLQByState": db.CountNotificationDLQByStateRow{}},
			execOK: map[string]bool{"AcknowledgeAlert": true, "ResolveAlert": true, "InsertAuditLog": true}}
		h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, nil)
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.Use(func(c fiber.Ctx) error {
			c.Locals("user_id", uuid.New())
			c.Locals("rbac_engine", newGrantEngine(grants...))
			return c.Next()
		})
		app.Get("/alerts/summary", withParams(t, apischema.Properties{}, h.GetAlertSummary))
		app.Get("/alerts", withParams(t, alertListMirror(t, apischema.Properties{
			"state": {Type: apischema.String, Optional: true}, "severity": {Type: apischema.String, Optional: true},
		}), h.ListAlerts))
		app.Get("/alerts/:id", withRequestParams(t, idParam, []string{"id"}, h.GetAlert))
		app.Post("/alerts/:id/acknowledge", withRequestParams(t, idParam, []string{"id"}, h.AcknowledgeAlert))
		app.Post("/alerts/:id/resolve", withRequestParams(t, idParam, []string{"id"}, h.ResolveAlert))
		dlq := NewNotificationDLQHandler(db.New(dbtx), nil, nil)
		app.Get("/notification-dlq/summary", withParams(t, apischema.Properties{}, dlq.Summary))
		app.Get("/notification-dlq", withParams(t, dlqListMirror(t), dlq.List))
		send := func(method, path string) (int, string) {
			resp, err := app.Test(httptest.NewRequest(method, path, nil))
			if err != nil {
				t.Fatalf("%s %s: %v", method, path, err)
			}
			defer func() { _ = resp.Body.Close() }()
			return resp.StatusCode, readBody(t, resp.Body)
		}

		_, list := send(http.MethodGet, "/alerts")
		if strings.Contains(list, upsAlert.ID.String()) != canUps || !strings.Contains(list, cpuAlert.ID.String()) {
			t.Errorf("view:ups %v: listing = %s", canUps, list)
		}
		for _, path := range []string{"/alerts/summary", "/notification-dlq", "/notification-dlq/summary"} {
			if status, body := send(http.MethodGet, path); status != http.StatusOK {
				t.Fatalf("view:ups %v: GET %s = %d %s", canUps, path, status, body)
			}
		}
		dbtx.mu.Lock()
		sent := append(slices.Clone(dbtx.calls), dbtx.rowCalls...)
		dbtx.mu.Unlock()
		for _, name := range []string{"ListAlertHistoryFiltered", "GetAlertSummary", "ListNotificationDLQ",
			"CountNotificationDLQByState"} {
			i := slices.IndexFunc(sent, func(q capturedQuery) bool { return strings.Contains(q.sql, "-- name: "+name+" ") })
			if i < 0 {
				t.Fatalf("view:ups %v: %s never ran", canUps, name)
			}
			j := slices.IndexFunc(sent[i].args, func(a any) bool { _, ok := a.([]string); return ok })
			if j < 0 || sent[i].args[j].([]string) == nil || !slices.Equal(sent[i].args[j].([]string), wantHidden) {
				t.Errorf("view:ups %v: %s was sent %v, want hidden metrics %#v", canUps, name, sent[i].args, wantHidden)
			}
		}
		for _, r := range []struct{ method, suffix string }{
			{http.MethodGet, ""}, {http.MethodPost, "/acknowledge"}, {http.MethodPost, "/resolve"},
		} {
			if status, body := send(r.method, "/alerts/"+upsAlert.ID.String()+r.suffix); status != wantStatus {
				t.Errorf("view:ups %v: %s /alerts/:id%s = %d %s, want %d", canUps, r.method, r.suffix, status, body, wantStatus)
			}
		}
	}
}

// failingDispatcher answers every send with err.
type failingDispatcher struct{ err error }

func (failingDispatcher) Type() string { return "webhook" }
func (d failingDispatcher) Send(context.Context, json.RawMessage, notifications.AlertPayload) error {
	return d.err
}

// A failed channel test says why, as the failure's class: nothing the target
// said, no secret (notifications.FailureClass).
func TestTestChannel_ReturnsTheReason(t *testing.T) {
	t.Parallel()
	enc, err := crypto.Encrypt(`{"url":"https://hooks.example.com/PROBE-SECRET"}`, testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	ch := db.NotificationChannel{ID: uuid.New(), Name: "hook01", ChannelType: "webhook", ConfigEncrypted: enc}
	dbtx := &auditRowsDBTX{rowFor: map[string]any{"GetNotificationChannel": ch}}
	reg := notifications.NewRegistry()
	reg.Register(failingDispatcher{err: fmt.Errorf("send request: %w", &url.Error{Op: "Post",
		URL: "https://hooks.example.com/PROBE-SECRET", Err: errors.New(`malformed HTTP response "SSH-2.0-OpenSSH_9.6"`)})})
	h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, reg)
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Post("/notification-channels/:id/test", withRequestParams(t,
		apischema.Properties{"id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}},
		[]string{"id"}, h.TestChannel))
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/notification-channels/"+ch.ID.String()+"/test", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body := readBody(t, resp.Body)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "the request failed") ||
		strings.Contains(body, "PROBE-SECRET") || strings.Contains(body, "SSH-2.0") {
		t.Errorf("status %d, body %s: want 502 with the failure's class, nothing the target said", resp.StatusCode, body)
	}
}

// resolveRecorder records the alerts a manual resolve notifies about.
type resolveRecorder struct{ got []db.AlertHistory }

func (r *resolveRecorder) NotifyResolved(_ context.Context, a db.AlertHistory) {
	r.got = append(r.got, a)
}

// A manual Resolve hands the alert, as it stood, to the engine's resolution
// notice (notifications.Engine.NotifyResolved).
func TestResolveAlert_Notifies(t *testing.T) {
	t.Parallel()
	alert := db.AlertHistory{ID: uuid.New(), State: "firing", Metric: "cpu_usage", EscalationLevel: 1}
	dbtx := &auditRowsDBTX{rowFor: map[string]any{"GetAlertHistory": alert},
		execOK: map[string]bool{"ResolveAlert": true, "InsertAuditLog": true}}
	h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, nil)
	rec := &resolveRecorder{}
	h.resolved = rec
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		c.Locals("rbac_engine", newGrantEngine("acknowledge:alert"))
		return c.Next()
	})
	app.Post("/alerts/:id/resolve", withRequestParams(t,
		apischema.Properties{"id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}},
		[]string{"id"}, h.ResolveAlert))
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/alerts/"+alert.ID.String()+"/resolve", nil))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(rec.got) != 1 || rec.got[0].ID != alert.ID || rec.got[0].State != "firing" {
		t.Errorf("status %d, notified %+v: want the firing alert notified once", resp.StatusCode, rec.got)
	}
}

// A channel whose target is on a private network is refused with the prompt
// code until the caller confirms it; the confirmation is stored and audited.
// A loopback target is refused outright, confirmed or not.
func TestCreateChannel_PrivateTargetNeedsConfirming(t *testing.T) {
	t.Parallel()
	mirror := apischema.Properties{
		"name":                  {Type: apischema.String},
		"channel_type":          {Type: apischema.String},
		"config":                {Type: apischema.Object},
		"enabled":               {Type: apischema.Boolean, Optional: true, Default: true},
		"allow_private_address": {Type: apischema.Boolean, Optional: true, Default: false},
	}
	for _, tt := range []struct {
		name, url string
		allow     bool
		status    int
		stored    bool
		says      string
	}{
		{"private, not confirmed", "https://10.0.0.5/hook", false, http.StatusUnprocessableEntity, false, ""},
		{"private, confirmed", "https://10.0.0.5/hook", true, http.StatusCreated, true, ""},
		{"loopback, confirmed", "https://127.0.0.1/hook", true, http.StatusBadRequest, false, "a loopback, link-local"},
		{"cloud metadata, confirmed", "https://100.100.100.200/hook", true, http.StatusBadRequest, false, "a cloud metadata address"},
		{"public, confirmed", "https://203.0.113.10/hook", true, http.StatusCreated, false, ""},
	} {
		dbtx := &auditRowsDBTX{rowFor: map[string]any{"InsertNotificationChannel": db.NotificationChannel{ID: uuid.New()}},
			execOK: map[string]bool{"InsertAuditLog": true}}
		h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, nil)
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.Use(func(c fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
		app.Post("/notification-channels", withRequestParams(t, mirror, nil, h.CreateChannel))
		body, _ := json.Marshal(map[string]any{"name": "hook01", "channel_type": "webhook",
			"config": map[string]string{"url": tt.url}, "allow_private_address": tt.allow})
		req := httptest.NewRequest(http.MethodPost, "/notification-channels", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		got := readBody(t, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != tt.status {
			t.Errorf("%s: status %d %s, want %d", tt.name, resp.StatusCode, got, tt.status)
		}
		if !strings.Contains(got, tt.says) {
			t.Errorf("%s: %s does not say %q", tt.name, got, tt.says)
		}
		if tt.status == http.StatusUnprocessableEntity && !strings.Contains(got, "private_address_confirm_required") {
			t.Errorf("%s: %s lacks the prompt code", tt.name, got)
		}
		inserts := slices.DeleteFunc(slices.Clone(dbtx.rowCalls), func(q capturedQuery) bool {
			return !strings.Contains(q.sql, "-- name: InsertNotificationChannel ")
		})
		if stored := len(inserts) == 1 && inserts[0].args[5] == true; stored != tt.stored || (len(inserts) == 1) != (tt.status == http.StatusCreated) {
			t.Errorf("%s: inserts %v, want allowance stored %v", tt.name, inserts, tt.stored)
		}
		audits := dbtx.execsOf("InsertAuditLog")
		if tt.stored && (len(audits) != 1 || !strings.Contains(string(audits[0][5].(json.RawMessage)), `"allow_private_address":true`)) {
			t.Errorf("%s: audit %v does not record the allowance", tt.name, audits)
		}
	}
}

// New settings on an update are checked as a create's are; an update that
// keeps the settings keeps their allowance, and so the carrier-grade NAT a
// channel from before v1.18.0 keeps (000157), which new settings never get back.
func TestUpdateChannel_PrivateTarget(t *testing.T) {
	t.Parallel()
	mirror := apischema.Properties{
		"id":                    {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"name":                  {Type: apischema.String, Optional: true},
		"channel_type":          {Type: apischema.String, Optional: true},
		"config":                {Type: apischema.Object, Optional: true},
		"enabled":               {Type: apischema.Boolean, Optional: true},
		"allow_private_address": {Type: apischema.Boolean, Optional: true, Default: false},
	}
	confirmed := db.NotificationChannel{ID: uuid.New(), ChannelType: "webhook", AllowPrivateAddress: true}
	grandfathered := db.NotificationChannel{ID: uuid.New(), ChannelType: "webhook", CgnatGrandfathered: true}
	for _, tt := range []struct {
		name, body         string
		existing           db.NotificationChannel
		status             int
		stored, keepsCGNAT bool
	}{
		{"new private settings, not confirmed", `{"config":{"url":"https://10.0.0.5/hook"}}`, confirmed, http.StatusUnprocessableEntity, false, false},
		{"a rename", `{"name":"hook02"}`, confirmed, http.StatusOK, true, false},
		// The type picks which setting is the target, so the allowance goes.
		{"a type change without config", `{"channel_type":"slack"}`, confirmed, http.StatusOK, false, false},
		{"a rename from before v1.18.0", `{"name":"hook02"}`, grandfathered, http.StatusOK, false, true},
		{"new CGNAT settings from before v1.18.0", `{"config":{"url":"https://100.64.0.10/hook"}}`, grandfathered, http.StatusUnprocessableEntity, false, false},
		{"new public settings from before v1.18.0", `{"config":{"url":"https://203.0.113.10/hook"}}`, grandfathered, http.StatusOK, false, false},
		{"a type change from before v1.18.0", `{"channel_type":"slack"}`, grandfathered, http.StatusOK, false, false},
	} {
		existing := tt.existing
		dbtx := &auditRowsDBTX{rowFor: map[string]any{"GetNotificationChannel": existing, "GetNotificationChannelForUpdate": existing, "UpdateNotificationChannel": existing, "GetSetting": pgx.ErrNoRows},
			execOK: map[string]bool{"InsertAuditLog": true}}
		h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, nil)
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.Use(func(c fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
		app.Put("/notification-channels/:id", withRequestParams(t, mirror, []string{"id"}, h.UpdateChannel))
		req := httptest.NewRequest(http.MethodPut, "/notification-channels/"+existing.ID.String(), strings.NewReader(tt.body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		updates := slices.DeleteFunc(slices.Clone(dbtx.rowCalls), func(q capturedQuery) bool {
			return !strings.Contains(q.sql, "-- name: UpdateNotificationChannel ")
		})
		wrote := resp.StatusCode == http.StatusOK
		if resp.StatusCode != tt.status || (len(updates) == 1) != wrote ||
			(wrote && (updates[0].args[5] != tt.stored || updates[0].args[6] != tt.keepsCGNAT)) {
			t.Errorf("%s: status %d, updates %v; want %d, allowance kept %v, CGNAT kept %v",
				tt.name, resp.StatusCode, updates, tt.status, tt.stored, tt.keepsCGNAT)
		}
	}
}

// A Resolve whose update finds the alert already resolved — the engine, or
// another caller, got there first and sent its own "resolved" — sends none.
func TestResolveAlert_RacedSendsNoSecondResolution(t *testing.T) {
	t.Parallel()
	alert := db.AlertHistory{ID: uuid.New(), State: "firing", Metric: "cpu_usage"}
	dbtx := &auditRowsDBTX{rowFor: map[string]any{"GetAlertHistory": alert},
		execNone: map[string]bool{"ResolveAlert": true}, execOK: map[string]bool{"InsertAuditLog": true}}
	h := NewAlertHandler(db.New(dbtx), testEncryptionKey, nil, nil)
	rec := &resolveRecorder{}
	h.resolved = rec
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		c.Locals("rbac_engine", newGrantEngine("acknowledge:alert"))
		return c.Next()
	})
	app.Post("/alerts/:id/resolve", withRequestParams(t,
		apischema.Properties{"id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}},
		[]string{"id"}, h.ResolveAlert))
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/alerts/"+alert.ID.String()+"/resolve", nil))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusConflict || len(rec.got) != 0 {
		t.Errorf("status %d, notified %d times: want 409 and no notification", resp.StatusCode, len(rec.got))
	}
}

// A channel's own templates are held to a notification template's limits when
// its settings are saved, and the answer names the setting.
func TestCreateChannel_RefusesATemplatePastItsLimits(t *testing.T) {
	t.Parallel()
	h := NewAlertHandler(db.New(&auditRowsDBTX{}), testEncryptionKey, nil, nil)
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Use(func(c fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Post("/notification-channels", withRequestParams(t, apischema.Properties{
		"name": {Type: apischema.String}, "channel_type": {Type: apischema.String}, "config": {Type: apischema.Object},
		"enabled":               {Type: apischema.Boolean, Optional: true, Default: true},
		"allow_private_address": {Type: apischema.Boolean, Optional: true, Default: false},
	}, nil, h.CreateChannel))
	body := `{"name":"hook01","channel_type":"webhook","config":{"url":"https://203.0.113.10/x","body_template":"{{block \"b\" .}}x{{end}}"}}`
	req := httptest.NewRequest(http.MethodPost, "/notification-channels", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	got := readBody(t, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(got, "body_template") {
		t.Errorf("status %d %s: want 400 naming body_template", resp.StatusCode, got)
	}
}

// An email channel's list entry says where its mail goes, with no credential; other types and
// an unreadable configuration say nothing.
func TestChannelSummary(t *testing.T) {
	t.Parallel()
	enc := func(cfg string) string {
		s, err := crypto.Encrypt(cfg, testEncryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	h := NewAlertHandler(nil, testEncryptionKey, nil, nil)
	for _, tc := range []struct {
		name, typ, cfg string
		want           map[string]string
	}{
		{"email", "email", enc(`{"host":"smtp.example.com","port":587,"from":"nexara@example.com","username":"u","password":"s3cret"}`),
			map[string]string{"host": "smtp.example.com", "from": "nexara@example.com"}},
		{"webhook", "webhook", enc(`{"host":"smtp.example.com","from":"x@example.com"}`), nil},
		{"unreadable", "email", "not encrypted", nil},
	} {
		if got := h.channelSummary(db.NotificationChannel{ChannelType: tc.typ, ConfigEncrypted: tc.cfg}); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: summary = %v, want %v", tc.name, got, tc.want)
		}
	}
}
