package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// HA migrate and relocate through the real handler against a stand-in Proxmox: the
// guest's own execute permission (and that of every guest moving along), the
// options' version floor, blockers queueing nothing, and the form sent.
func TestHAMotionRoutes(t *testing.T) {
	t.Parallel()
	const (
		now   = "pve-manager/9.2.33/0123abcd"
		old   = "pve-manager/9.2.32/0123abcd"
		queue = `{"data":{"sid":"vm:101","requested-node":"pve-02"}}`
		pair  = `{"data":[{"rule":"r1","type":"resource-affinity","affinity":"positive","resources":"vm:101,ct:102"}]}`
		off   = `{"data":[{"rule":"r1","type":"resource-affinity","affinity":"positive","disable":1,"resources":"vm:101,ct:102"}]}`
	)
	for _, tt := range []struct {
		name, verb, sid, body, rules, answer string
		rulesStatus                          int
		grants                               []string
		inventory                            string // the bare VMID's type in the inventory
		versions                             string // every node's version
		want                                 int
		sent                                 []string
		actions                              []string
	}{
		{name: "manage:ha alone", verb: "migrate", sid: "101", body: `{"node":"pve-02"}`, grants: []string{"manage:ha"},
			inventory: "qemu", want: 403},
		{name: "a container without execute:container", verb: "migrate", sid: "ct%3A102", body: `{"node":"pve-02"}`,
			grants: []string{"manage:ha", "execute:vm"}, want: 403},
		{name: "a bare VMID typed a container by the inventory", verb: "relocate", sid: "102", body: `{"node":"pve-02"}`,
			grants: []string{"manage:ha", "execute:vm"}, inventory: "lxc", want: 403},
		{name: "conntrack on a container", verb: "migrate", sid: "ct%3A102", body: `{"node":"pve-02","with_conntrack_state":true}`,
			grants: []string{"manage:ha", "execute:container"}, versions: now, want: 400},
		{name: "an option with a node on 9.2.32", verb: "migrate", sid: "vm%3A101", body: `{"node":"pve-02","skip_config_check":true}`,
			grants: []string{"manage:ha", "execute:vm"}, versions: old, want: 400},
		{name: "an option with a node of unknown version", verb: "migrate", sid: "vm%3A101", body: `{"node":"pve-02","skip_config_check":true}`,
			grants: []string{"manage:ha", "execute:vm"}, versions: "", want: 400},
		{name: "a container moving along", verb: "migrate", sid: "vm%3A101", body: `{"node":"pve-02"}`, rules: pair,
			grants: []string{"manage:ha", "execute:vm"}, want: 403},
		{name: "a disabled rule moves nothing along", verb: "migrate", sid: "vm%3A101", body: `{"node":"pve-02"}`, rules: off,
			answer: queue, grants: []string{"manage:ha", "execute:vm"}, want: 200,
			sent: []string{"node=pve-02"}, actions: []string{"migrate_requested"}},
		{name: "blockers queue nothing", verb: "migrate", sid: "vm%3A101", body: `{"node":"pve-02"}`,
			answer: `{"data":{"sid":"vm:101","requested-node":"pve-02","blocking-resources":[{"sid":"vm:103","cause":"resource-affinity"}]}}`,
			grants: []string{"manage:ha", "execute:vm"}, want: 200, sent: []string{"node=pve-02"}, actions: []string{"migrate_blocked"}},
		{name: "options and a guest moving along", verb: "migrate", sid: "vm%3A101", rules: pair, versions: now,
			body:   `{"node":"pve-02","skip_config_check":true,"with_conntrack_state":true}`,
			answer: `{"data":{"sid":"vm:101","requested-node":"pve-02","comigrated-resources":["ct:102"]}}`,
			grants: []string{"manage:ha", "execute:vm", "execute:container"}, want: 200,
			sent:    []string{"node=pve-02&skip-config-check=1&with-conntrack-state=1"},
			actions: []string{"migrate_requested", "migrate_requested"}},
		{name: "rules unreadable", verb: "migrate", sid: "vm%3A101", body: `{"node":"pve-02"}`, rulesStatus: 500,
			rules: `{"data":null}`, answer: queue, grants: []string{"manage:ha", "execute:vm"}, want: 502},
		{name: "PVE 8 answers null", verb: "relocate", sid: "vm%3A101", body: `{"node":"pve-02"}`, answer: `{"data":null}`,
			rulesStatus: 501, rules: `{"data":null}`,
			grants: []string{"manage:ha", "execute:vm"}, want: 200, sent: []string{"node=pve-02"}, actions: []string{"relocate_requested"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rules := tt.rules
			if rules == "" {
				rules = `{"data":[]}`
			}
			stub := &pve93Stub{answers: map[string]string{
				"GET /cluster/ha/rules": rules,
				"POST /cluster/ha/resources/" + strings.ReplaceAll(tt.sid, "%3A", ":") + "/" + tt.verb: tt.answer,
			}}
			if tt.rulesStatus != 0 {
				stub.statuses = map[string]int{"GET /cluster/ha/rules": tt.rulesStatus}
			}
			path := haScope + "/resources/:sid/" + tt.verb
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(tt.grants...), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					h := handlers.NewHAHandler(q, backupRunEncKey, nil)
					if tt.verb == "relocate" {
						return h.RelocateResource
					}
					return h.MigrateResource
				})
			cluster := uuid.MustParse(testClusterID)
			dbtx.lookups = map[string]any{
				"GetCluster":              db.Cluster{ID: cluster},
				"GetNodeByClusterAndName": db.Node{ClusterID: cluster, Name: "pve-02", PveVersion: tt.versions},
			}
			if tt.inventory != "" {
				dbtx.lookups["GetVMByClusterAndVmid"] = db.Vm{ClusterID: cluster, Vmid: 102, Type: tt.inventory}
			}
			dbtx.lists = map[string][]any{"ListNodesByCluster": {
				db.Node{ClusterID: cluster, Name: "pve-01", PveVersion: tt.versions},
				db.Node{ClusterID: cluster, Name: "pve-02", PveVersion: tt.versions},
			}}
			target := strings.Replace(backupRoute(path), ":sid", tt.sid, 1)
			status, body := sendAs(t, app, http.MethodPost, target, tt.body)
			if status != tt.want || !slices.Equal(stub.sent(), tt.sent) {
				t.Fatalf("answered %d %s after sending %v; want %d after %v", status, body, stub.sent(), tt.want, tt.sent)
			}
			// Refused before the inventory is read: no hint that the VMID exists.
			if tt.name == "manage:ha alone" && len(dbtx.asked) > 0 {
				t.Errorf("read %v before refusing a caller with no execute permission", dbtx.asked)
			}
			var actions []string
			for _, a := range dbtx.decodedAudits(t) {
				actions = append(actions, a.action)
			}
			if !slices.Equal(actions, tt.actions) {
				t.Errorf("audited %v, want %v", actions, tt.actions)
			}
			if tt.name == "PVE 8 answers null" && !strings.Contains(string(body), `"requested_node":"pve-02"`) {
				t.Errorf("answered %s, want requested_node pve-02", body)
			}
			if tt.name == "PVE 8 answers null" && !strings.Contains(dbtx.decodedAudits(t)[0].raw, `"node":"pve-02"`) {
				t.Errorf("audit %s, want node pve-02", dbtx.decodedAudits(t)[0].raw)
			}
			if tt.name == "blockers queue nothing" && !strings.Contains(string(body), `"status":"blocked"`) {
				t.Errorf("answered %s, want status blocked", body)
			}
		})
	}
}
