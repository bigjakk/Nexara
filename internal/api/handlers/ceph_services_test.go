package handlers

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Shapes from pve-manager MGR.pm and MDS.pm index: a standby MDS has rank -1 and
// no fs_name (null), a configured daemon Ceph does not see only a state.
func TestCephManagerAndMDSListsPassOnWhatProxmoxSends(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	cephMember(t, srv, map[string]string{
		"/api2/json/nodes/pve-01/ceph/mgr": `[{"name":"pve-01","host":"pve-01","addr":"192.0.2.1:6800/1","state":"active",` +
			`"service":true,"direxists":true,"ceph_version_short":"19.2.3"},{"name":"pve-02","host":"pve-02","state":"stopped"}]`,
		"/api2/json/nodes/pve-01/ceph/mds": `[{"name":"pve-01","host":"pve-01","state":"up:active","rank":0,"fs_name":"cephfs",` +
			`"standby_replay":false,"service":true},{"name":"pve-02","host":"pve-02","state":"up:standby","rank":-1,"fs_name":null,` +
			`"standby_replay":true},{"name":"pve-03","host":"pve-03","state":"unknown"}]`,
	})
	srv.Start()
	app, clusterID := cephReadApp(t, srv.URL, []db.Node{{Name: "pve-01", Status: "online"}}, nil)
	for _, tt := range []struct{ route, want string }{
		{"/managers", `"state":"active","ceph_version_short":"19.2.3","service":true,"direxists":true},` +
			`{"name":"pve-02","addr":"","host":"pve-02","state":"stopped","service":false,"direxists":false}`},
		{"/mds", `"service":true,"direxists":false,"rank":0,"standby_replay":false,"fs_name":"cephfs"},` +
			`{"name":"pve-02","addr":"","host":"pve-02","state":"up:standby","service":false,"direxists":false,` +
			`"rank":-1,"standby_replay":true},{"name":"pve-03","addr":"","host":"pve-03","state":"unknown",` +
			`"service":false,"direxists":false,"standby_replay":false}`},
	} {
		status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph"+tt.route)
		if status != http.StatusOK || !strings.Contains(body, tt.want) {
			t.Errorf("GET %s = %d %s, want 200 holding %s", tt.route, status, body, tt.want)
		}
	}
}

// A monitor or metadata server stop or restart asks Ceph and is refused without
// override_ceph_safety (never sent); a manager is never asked; a start is not
// asked; the daemon must be in Ceph's list and its host a node of the cluster.
// The audit identity is the one the collector files the same UPID under.
func TestCephServiceActions(t *testing.T) {
	t.Parallel()
	const (
		unsafe = `{"safe":0,"status":"Error EBUSY: the last monitor would leave quorum"}`
		mons   = `[{"name":"pve-01","host":"pve-01","state":"running"},{"name":"pve-02","host":"pve-02","state":"stopped"},` +
			`{"name":"ghost","host":"pve-99","state":"running"},{"name":"nohost","state":"running"}]`
		mgrs    = `[{"name":"pve-01","host":"pve-01","state":"active"},{"name":"pve-02","host":"pve-02","state":"standby"}]`
		mgrSolo = `[{"name":"pve-01","host":"pve-01","state":"active"}]`
		mdss    = `[{"name":"pve-01","host":"pve-01","state":"up:active","rank":0,"fs_name":"cephfs"}]`
	)
	lists := map[string]string{"monitors": mons, "managers": mgrs, "mds": mdss}
	listPath := map[string]string{"monitors": "mon", "managers": "mgr", "mds": "mds"}
	for _, tt := range []struct {
		name, segment, id, action string
		safety                    string // cmd-safety reply; "" is an unanswered question
		override                  bool
		wantStatus                int
		wantSent, wantAsked       bool
		wantAudit                 string
	}{
		{"mon stop unsafe is refused", "monitors", "pve-01", "stop", unsafe, false, 409, false, true, ""},
		{"mon stop unsafe with the override", "monitors", "pve-01", "stop", unsafe, true, 200, true, true, "mon_stop"},
		{"mon restart unanswered is refused", "monitors", "pve-01", "restart", "", false, 503, false, true, ""},
		{"mds stop unsafe is refused", "mds", "pve-01", "stop", unsafe, false, 409, false, true, ""},
		{"mon stop of a stopped one is not asked", "monitors", "pve-02", "stop", unsafe, false, 200, true, false, "mon_stop"},
		{"mon start is not asked", "monitors", "pve-01", "start", unsafe, false, 200, true, false, "mon_start"},
		{"mgr stop with a standby is not asked", "managers", "pve-01", "stop", unsafe, false, 200, true, false, "mgr_stop"},
		{"mgr stop of the active one, no standby", "managers", "pve-01", "stop", "", false, 409, false, false, ""},
		{"mgr restart of the active one, no standby, override", "managers", "pve-01", "restart", "", true, 200, true, false, "mgr_restart"},
		{"mds restart safe", "mds", "pve-01", "restart", `{"safe":1}`, false, 200, true, true, "mds_restart"},
		{"a name Ceph does not list", "monitors", "nope", "start", "", false, 404, false, false, ""},
		{"a host that is not a node", "monitors", "ghost", "start", "", false, 422, false, false, ""},
		{"a daemon with no host", "monitors", "nohost", "start", "", false, 422, false, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			actPath := "/api2/json/nodes/pve-01/ceph/" + tt.action
			if tt.id == "pve-02" {
				actPath = "/api2/json/nodes/pve-02/ceph/" + tt.action
			}
			list := lists[tt.segment]
			if strings.Contains(tt.name, "no standby") {
				list = mgrSolo
			}
			reply := map[string]string{
				"/api2/json/nodes/pve-01/ceph/" + listPath[tt.segment]: list,
				actPath: `"UPID:pve-01:0000A1B2:00000001:6A8CE407:srv` + tt.action + `:` + listPath[tt.segment] + `.` + tt.id + `:user@pam:"`,
			}
			if tt.safety != "" {
				reply["/api2/json/nodes/pve-01/ceph/cmd-safety"] = tt.safety
			}
			member := cephMember(t, srv, reply)
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"}}
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
				h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
			})
			body := `{}`
			if tt.override {
				body = `{"override_ceph_safety":true}`
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/"+clusterID.String()+"/ceph/"+tt.segment+"/"+tt.id+"/"+tt.action, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			seen := member.seen()
			sent := slices.Contains(seen, actPath)
			asked := slices.Contains(seen, "/api2/json/nodes/pve-01/ceph/cmd-safety")
			audits := captured.auditInserts(t)
			if resp.StatusCode != tt.wantStatus || sent != tt.wantSent || asked != tt.wantAsked {
				t.Fatalf("status %d sent=%v asked=%v; want %d sent=%v asked=%v", resp.StatusCode, sent, asked, tt.wantStatus, tt.wantSent, tt.wantAsked)
			}
			if tt.wantAudit == "" {
				if len(audits) != 0 {
					t.Errorf("audits %v, want none", audits)
				}
				return
			}
			wantType := "ceph_" + listPath[tt.segment]
			if len(audits) != 1 || audits[0].Action != tt.wantAudit || audits[0].ResourceType != wantType || audits[0].ResourceID != tt.id {
				t.Errorf("audits %v; want one %s on %s/%s", audits, tt.wantAudit, wantType, tt.id)
			}
			if got := strings.Contains(string(audits[0].Details), `"ceph_safety_override":true`); got != tt.override {
				t.Errorf("override recorded = %v, want %v", got, tt.override)
			}
		})
	}
}

// A used override whose dispatch Proxmox then refuses is still recorded, as its own action.
func TestCephServiceOverrideWithFailedDispatchIsAudited(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ segment, typ, list, want string }{
		{"monitors", "mon", `[{"name":"pve-01","host":"pve-01","state":"running"}]`, "mon_stop_failed"},
		{"mds", "mds", `[{"name":"pve-01","host":"pve-01","state":"up:active"}]`, "mds_stop_failed"},
		{"managers", "mgr", `[{"name":"pve-01","host":"pve-01","state":"active"}]`, "mgr_stop_failed"},
	} {
		t.Run(tt.segment, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			cephMember(t, srv, map[string]string{
				"/api2/json/nodes/pve-01/ceph/" + tt.typ:  tt.list,
				"/api2/json/nodes/pve-01/ceph/cmd-safety": `{"safe":0,"status":"no"}`,
			}) // the daemon action itself is unanswered: 595
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}}
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
				h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/"+clusterID.String()+"/ceph/"+tt.segment+"/pve-01/stop",
				strings.NewReader(`{"override_ceph_safety":true}`))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			audits := captured.auditInserts(t)
			if resp.StatusCode < 400 || len(audits) != 1 || audits[0].Action != tt.want {
				t.Errorf("status %d, audits %v; want an error and exactly one %s row", resp.StatusCode, audits, tt.want)
			}
		})
	}
}

// A cluster whose nodes run no Ceph answers the manager and MDS lists 409
// 409, not Proxmox's raw "binary not installed" as a 502.
func TestCephServiceListsWithoutCeph(t *testing.T) {
	t.Parallel()
	srv, _ := noCephCluster(t, false)
	app, clusterID := cephReadApp(t, srv.URL, threeNodes, nil)
	for _, route := range []string{"/managers", "/mds"} {
		status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph"+route)
		if status != http.StatusConflict || !strings.Contains(body, "No reachable member of the cluster runs Ceph") {
			t.Errorf("GET %s = %d %s, want 409 naming the missing Ceph", route, status, body)
		}
	}
	if got := cephNotInstalledError().(slugError).ErrorSlug(); got != "ceph_not_installed" {
		t.Errorf("slug = %q, want ceph_not_installed", got)
	}
}

// Create sends the id (the node's name by default) in Proxmox's path and
// mon-address only for a monitor; destroy finds the daemon in Ceph's list, and
// a monitor's is asked with action=destroy and refused without
// override_ceph_safety, whose use is audited, also when the dispatch fails.
// A metadata server's destroy is asked what its Stop is asked, a manager's gets the
// Stop standby rule (Proxmox stops the daemon first); a monitor create or destroy is
// refused while another is running.
func TestCephServiceCreateAndDestroy(t *testing.T) {
	t.Parallel()
	const (
		unsafe = `{"safe":0,"status":"Error EBUSY: the last monitor would leave quorum"}`
		upid   = `"UPID:pve-02:0000A1B2:00000001:6A8CE407:ceph:x:user@pam:"`
	)
	lists := map[string]string{
		"mon": `[{"name":"pve-01","host":"pve-01","state":"running"}]`,
		"mgr": `[{"name":"pve-01","host":"pve-01","state":"active"}]`,
		"mds": `[{"name":"pve-01","host":"pve-01","state":"up:standby"}]`,
	}
	for _, tt := range []struct {
		name, method, segment, typ, target, body string
		safety                                   string // cmd-safety reply; "" is unanswered
		unanswered                               bool   // the daemon's own call is not answered (595)
		wantStatus                               int
		wantPath, wantAddr, wantAudit            string
		wantAsked                                bool
		wantOverride                             bool
		list                                     string        // replaces the daemon list
		running                                  string        // task_type of a running task
		runningAge                               time.Duration // how long ago it started; 0 is just now
	}{
		{name: "mon create", method: "POST", segment: "monitors", typ: "mon", body: `{"node":"pve-02","mon-address":"192.0.2.2"}`,
			wantStatus: 202, wantPath: "/nodes/pve-02/ceph/mon/pve-02", wantAddr: "192.0.2.2", wantAudit: "mon_create"},
		{name: "mgr create under an id", method: "POST", segment: "managers", typ: "mgr", body: `{"node":"pve-02","name":"mgr2"}`,
			wantStatus: 202, wantPath: "/nodes/pve-02/ceph/mgr/mgr2", wantAudit: "mgr_create"},
		{name: "mds id starting with a number", method: "POST", segment: "mds", typ: "mds", body: `{"node":"pve-02","name":"1a"}`,
			wantStatus: 400},
		{name: "mon destroy unsafe is refused", method: "DELETE", segment: "monitors", typ: "mon", target: "pve-01",
			safety: unsafe, wantStatus: 409, wantAsked: true},
		{name: "mon destroy unanswered is refused", method: "DELETE", segment: "monitors", typ: "mon", target: "pve-01",
			wantStatus: 503, wantAsked: true},
		{name: "mon destroy unsafe with the override", method: "DELETE", segment: "monitors", typ: "mon", target: "pve-01?override_ceph_safety=true",
			safety: unsafe, wantStatus: 202, wantPath: "/nodes/pve-01/ceph/mon/pve-01",
			wantAudit: "mon_destroy", wantAsked: true, wantOverride: true},
		{name: "mon destroy refused by Proxmox after the override", method: "DELETE", segment: "monitors", typ: "mon", target: "pve-01?override_ceph_safety=true",
			safety: unsafe, unanswered: true, wantStatus: 502,
			wantAudit: "mon_destroy_failed", wantAsked: true, wantOverride: true},
		{name: "mgr destroy with a standby asks nothing", method: "DELETE", segment: "managers", typ: "mgr", target: "pve-01",
			list:       `[{"name":"pve-01","host":"pve-01","state":"active"},{"name":"b","host":"pve-01","state":"standby"}]`,
			wantStatus: 202, wantPath: "/nodes/pve-01/ceph/mgr/pve-01", wantAudit: "mgr_destroy"},
		{name: "mgr destroy of the only active one", method: "DELETE", segment: "managers", typ: "mgr", target: "pve-01", wantStatus: 409},
		{name: "mgr destroy of the only active one, override", method: "DELETE", segment: "managers", typ: "mgr",
			target: "pve-01?override_ceph_safety=true", wantStatus: 202, wantPath: "/nodes/pve-01/ceph/mgr/pve-01",
			wantAudit: "mgr_destroy", wantOverride: true},
		{name: "mds destroy unsafe is refused", method: "DELETE", segment: "mds", typ: "mds", target: "pve-01",
			list: `[{"name":"pve-01","host":"pve-01","state":"up:active"}]`, safety: unsafe, wantStatus: 409, wantAsked: true},
		{name: "mds destroy of a stopped one is not asked", method: "DELETE", segment: "mds", typ: "mds", target: "pve-01",
			list: `[{"name":"pve-01","host":"pve-01","state":"stopped"}]`, safety: unsafe, wantStatus: 202,
			wantPath: "/nodes/pve-01/ceph/mds/pve-01", wantAudit: "mds_destroy"},
		{name: "mon create while a monitor task runs", method: "POST", segment: "monitors", typ: "mon", body: `{"node":"pve-02"}`,
			running: "cephdestroymon", wantStatus: 409},
		{name: "mon destroy while a monitor task runs", method: "DELETE", segment: "monitors", typ: "mon", target: "pve-01",
			safety: `{"safe":1}`, running: "cephcreatemon", wantStatus: 409, wantAsked: true},
		{name: "mon create beside a monitor task stuck for an hour", method: "POST", segment: "monitors", typ: "mon", body: `{"node":"pve-02"}`,
			running: "cephdestroymon", runningAge: time.Hour, wantStatus: 202, wantPath: "/nodes/pve-02/ceph/mon/pve-02", wantAudit: "mon_create"},
		{name: "mon create beside a running manager task", method: "POST", segment: "monitors", typ: "mon", body: `{"node":"pve-02"}`,
			running: "cephcreatemgr", wantStatus: 202, wantPath: "/nodes/pve-02/ceph/mon/pve-02", wantAudit: "mon_create"},
		{name: "mds destroy of a name Ceph does not list", method: "DELETE", segment: "mds", typ: "mds", target: "nope", wantStatus: 404},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			list := lists[tt.typ]
			if tt.list != "" {
				list = tt.list
			}
			reply := map[string]string{"/api2/json/nodes/pve-01/ceph/" + tt.typ: list}
			if !tt.unanswered && tt.wantPath != "" {
				reply["/api2/json"+tt.wantPath] = upid
			}
			if tt.safety != "" {
				reply["/api2/json/nodes/pve-01/ceph/cmd-safety"] = tt.safety
			}
			member := cephMember(t, srv, reply)
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"}}
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
				var running []db.TaskHistory
				if tt.running != "" {
					running = []db.TaskHistory{{TaskType: tt.running, Status: "running", StartedAt: time.Now().Add(-tt.runningAge)}}
				}
				h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes, running: running}, captured})
			})
			target := "/api/v1/clusters/" + clusterID.String() + "/ceph/" + tt.segment
			if tt.target != "" {
				target += "/" + tt.target
			}
			body := tt.body
			if body == "" {
				body = `{}`
			}
			req := httptest.NewRequest(tt.method, target, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			seen := member.seen()
			asked := slices.Contains(seen, "/api2/json/nodes/pve-01/ceph/cmd-safety")
			if resp.StatusCode != tt.wantStatus || asked != tt.wantAsked {
				t.Fatalf("status %d asked=%v; want %d asked=%v", resp.StatusCode, asked, tt.wantStatus, tt.wantAsked)
			}
			if tt.wantAsked {
				var action string
				for i, path := range seen {
					if strings.HasSuffix(path, "/cmd-safety") {
						action = member.sentForms()[i].Get("action")
					}
				}
				want := "stop" // a metadata server's destroy is asked as its Stop is
				if tt.typ == "mon" {
					want = "destroy"
				}
				if action != want {
					t.Errorf("cmd-safety asked with action %q, want %s", action, want)
				}
			}
			if tt.wantPath != "" || tt.unanswered {
				call := slices.Index(seen, "/api2/json"+tt.wantPath)
				if tt.wantPath != "" && call < 0 {
					t.Fatalf("Proxmox never got %s; saw %v", tt.wantPath, seen)
				}
				if tt.wantAddr != "" && member.sentForms()[call].Get("mon-address") != tt.wantAddr {
					t.Errorf("mon-address sent %q, want %q", member.sentForms()[call].Get("mon-address"), tt.wantAddr)
				}
				if tt.typ != "mon" && member.sentForms()[call].Has("mon-address") {
					t.Errorf("a %s was sent a mon-address", tt.typ)
				}
			}
			audits := captured.auditInserts(t)
			if tt.wantAudit == "" {
				if len(audits) != 0 {
					t.Errorf("audits %v, want none", audits)
				}
				return
			}
			id, _, _ := strings.Cut(tt.target, "?")
			if id == "" {
				id = path.Base(tt.wantPath)
			}
			if len(audits) != 1 || audits[0].Action != tt.wantAudit || audits[0].ResourceType != "ceph_"+tt.typ || audits[0].ResourceID != id {
				t.Fatalf("audits %v; want one %s on ceph_%s/%s", audits, tt.wantAudit, tt.typ, id)
			}
			if got := strings.Contains(string(audits[0].Details), `"ceph_safety_override":true`); got != tt.wantOverride {
				t.Errorf("override recorded = %v, want %v", got, tt.wantOverride)
			}
		})
	}
}

// A CephFS is created under Proxmox's default name when none is sent and sends
// only the options given; destroy decodes the name and sends its two flags as
// Proxmox spells them. Both are filed under the identity the collector uses.
func TestCephFSCreateAndDestroy(t *testing.T) {
	t.Parallel()
	const upid = `"UPID:pve-01:0000A1B2:00000001:6A8CE407:cephfscreate:x:user@pam:"`
	for _, tt := range []struct {
		name, method, target, body string
		wantStatus                 int
		wantPath                   string
		wantForm                   url.Values
		wantAudit, wantID          string
		storages                   string // GET /storage reply; "" is none
	}{
		{"create, defaults", "POST", "", `{}`, 202, "/nodes/pve-01/ceph/fs/cephfs", url.Values{}, "fs_create", "cephfs", ""},
		{"create with options", "POST", "", `{"name":"fs01","pg_num":64,"add-storage":true}`, 202, "/nodes/pve-01/ceph/fs/fs01",
			url.Values{"pg_num": {"64"}, "add-storage": {"1"}}, "fs_create", "fs01", ""},
		{"create under a name Proxmox refuses", "POST", "", `{"name":"a:b"}`, 400, "", nil, "", "", ""},
		{"destroy with both flags", "DELETE", "/a%23b?remove-storages=true&remove-pools=false", "", 202, "/nodes/pve-01/ceph/fs/a#b",
			url.Values{"remove-storages": {"1"}, "remove-pools": {"0"}}, "fs_destroy", "a#b", ""},
		{"destroy, no flags", "DELETE", "/fs01", "", 202, "/nodes/pve-01/ceph/fs/fs01", url.Values{}, "fs_destroy", "fs01", ""},
		{"destroy under an enabled storage with remove-pools", "DELETE", "/fs01?remove-pools=true", "", 409, "", nil, "", "",
			`[{"storage":"store01","type":"cephfs","fs-name":"fs01"}]`},
		{"destroy under a storage with no fs-name", "DELETE", "/fs01?remove-pools=true", "", 409, "", nil, "", "",
			`[{"storage":"store01","type":"cephfs"}]`},
		{"destroy under that storage, removing storages", "DELETE", "/fs01?remove-storages=true", "", 202, "/nodes/pve-01/ceph/fs/fs01",
			url.Values{"remove-storages": {"1"}}, "fs_destroy", "fs01", `[{"storage":"store01","type":"cephfs","fs-name":"fs01"}]`},
		{"destroy beside a disabled and an unrelated storage", "DELETE", "/fs01", "", 202, "/nodes/pve-01/ceph/fs/fs01", url.Values{},
			"fs_destroy", "fs01", `[{"storage":"a","type":"cephfs","fs-name":"fs01","disable":1},{"storage":"b","type":"cephfs","fs-name":"other"}]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			reply := map[string]string{"/api2/json/storage": "[]"}
			if tt.storages != "" {
				reply["/api2/json/storage"] = tt.storages
			}
			if tt.wantPath != "" {
				reply["/api2/json"+tt.wantPath] = upid
			}
			member := cephMember(t, srv, reply)
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}}
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
				h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
			})
			req := httptest.NewRequest(tt.method, "/api/v1/clusters/"+clusterID.String()+"/ceph/fs"+tt.target, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status %d, want %d (Proxmox saw %v)", resp.StatusCode, tt.wantStatus, member.seen())
			}
			audits := captured.auditInserts(t)
			if tt.wantPath == "" {
				if slices.ContainsFunc(member.seen(), func(p string) bool { return strings.Contains(p, "/ceph/fs") }) || len(audits) != 0 {
					t.Errorf("Proxmox saw %v, audits %v; want no fs call and no audit", member.seen(), audits)
				}
				return
			}
			seen := member.seen()
			if got := seen[len(seen)-1]; got != "/api2/json"+tt.wantPath {
				t.Errorf("Proxmox got %q, want %q", got, tt.wantPath)
			}
			if got := member.sentForms()[len(seen)-1]; !maps.EqualFunc(got, tt.wantForm, slices.Equal) {
				t.Errorf("sent %v, want %v", got, tt.wantForm)
			}
			if len(audits) != 1 || audits[0].Action != tt.wantAudit || audits[0].ResourceType != "ceph_fs" || audits[0].ResourceID != tt.wantID {
				t.Errorf("audits %v; want one %s on ceph_fs/%s", audits, tt.wantAudit, tt.wantID)
			}
		})
	}
}
