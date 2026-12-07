package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A bulk restart carries dry-run (and only what is set) to Proxmox's own route,
// is filed under the daemon type's Ceph resource with the task, and a type
// other than osd cannot ask for only_outdated.
func TestCephBulkRestartRoutes(t *testing.T) {
	t.Parallel()
	const upid = `"UPID:pve-01:0000A1B2:00000001:6A8CE407:srvrestart:cluster-mon:user@pam:"`
	for _, tt := range []struct {
		name, route, body string
		wantStatus        int
		wantPath          string
		wantForm          url.Values
		wantType, wantID  string
		wantAction        string
	}{
		{"cluster mon dry run", "/restart-bulk", `{"service_type":"mon","dry_run":true}`, 202,
			"/api2/json/cluster/ceph/restart-bulk", url.Values{"service-type": {"mon"}, "dry-run": {"1"}},
			"ceph_mon", "cluster", "mon_bulk_restart_dry_run"},
		{"cluster osd forced", "/restart-bulk", `{"service_type":"osd","dry_run":false,"force":true,"only_outdated":true,"timeout":90}`, 202,
			"/api2/json/cluster/ceph/restart-bulk",
			url.Values{"service-type": {"osd"}, "force": {"1"}, "only-outdated": {"1"}, "timeout": {"90"}},
			"ceph_osd", "cluster", "osd_bulk_restart"},
		{"node osd dry run", "/nodes/pve-01/restart-bulk", `{"dry_run":true,"set_noout":false}`, 202,
			"/api2/json/nodes/pve-01/ceph/restart-bulk",
			url.Values{"service-type": {"osd"}, "dry-run": {"1"}, "set-noout": {"0"}},
			"ceph_osd", "pve-01", "osd_bulk_restart_dry_run"},
		{"resume of a real run without force", "/nodes/pve-01/restart-bulk", `{"dry_run":false,"resume":true}`, 400, "", nil, "", "", ""},
		{"resume with force", "/nodes/pve-01/restart-bulk", `{"dry_run":false,"resume":true,"force":true}`, 202,
			"/api2/json/nodes/pve-01/ceph/restart-bulk", url.Values{"service-type": {"osd"}, "force": {"1"}, "resume": {"1"}},
			"ceph_osd", "pve-01", "osd_bulk_restart"},
		{"a forced run Proxmox does not answer", "/restart-bulk", `{"service_type":"mgr","dry_run":false,"force":true}`, 502,
			"/api2/json/cluster/ceph/restart-bulk", nil, "ceph_mgr", "cluster", "mgr_bulk_restart_failed"},
		{"only_outdated of a mgr", "/restart-bulk", `{"service_type":"mgr","dry_run":false,"only_outdated":true}`, 400, "", nil, "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			reply := map[string]string{"/api2/json/cluster/ceph/status": `{"health":{"status":"HEALTH_ERR","checks":{` +
				`"OSD_FULL":{"severity":"HEALTH_ERR","muted":1,"summary":{"message":"x"}},` +
				`"SLOW_OPS":{"severity":"HEALTH_WARN","summary":{"message":"x"}}}}}`}
			unanswered := tt.wantStatus == 502 // Proxmox does not answer the restart
			if !unanswered {
				reply[tt.wantPath] = upid
			}
			member := cephMember(t, srv, reply)
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}}
			var h *CephHandler
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(ch *CephHandler) {
				ch.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
				h = ch
			})
			props := func(extra apischema.Properties) apischema.Properties {
				out := apischema.Properties{"cluster_id": apischema.StdOption("cluster-id")}
				for k, v := range extra {
					out[k] = v
				}
				out["dry_run"] = apischema.Property{Type: apischema.Boolean}
				for _, k := range []string{"force", "only_outdated"} {
					out[k] = apischema.Property{Type: apischema.Boolean, Optional: true}
				}
				out["timeout"] = apischema.Property{Type: apischema.Integer, Optional: true}
				return compiledMirror(t, out)
			}
			base := "/api/v1/clusters/:cluster_id/ceph"
			app.Post(base+"/restart-bulk", withRequestParams(t, props(apischema.Properties{
				"service_type": {Type: apischema.String}}), []string{"cluster_id"}, h.RestartBulkCluster))
			app.Post(base+"/nodes/:node_name/restart-bulk", withRequestParams(t, props(apischema.Properties{
				"node_name": apischema.StdOption("node-name"),
				"set_noout": {Type: apischema.Boolean, Optional: true},
				"resume":    {Type: apischema.Boolean, Optional: true},
			}), []string{"cluster_id", "node_name"}, h.RestartBulkNode))

			req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/"+clusterID.String()+"/ceph"+tt.route, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			audits := captured.auditInserts(t)
			var forms []url.Values // what the restart route itself received
			for i, target := range member.targets {
				if target == tt.wantPath {
					forms = append(forms, member.forms[i])
				}
			}
			if tt.wantStatus == 400 {
				if len(member.targets) != 0 || len(audits) != 0 {
					t.Errorf("a refused request reached Proxmox %v or the audit log %v", member.targets, audits)
				}
				return
			}
			if !unanswered && (len(forms) != 1 || !reflect.DeepEqual(forms[0], tt.wantForm)) {
				t.Errorf("Proxmox got %v, want exactly one %v", forms, tt.wantForm)
			}
			if len(audits) != 1 || audits[0].ResourceType != tt.wantType || audits[0].ResourceID != tt.wantID || audits[0].Action != tt.wantAction {
				t.Fatalf("audits %v; want one %s on %s/%s", audits, tt.wantAction, tt.wantType, tt.wantID)
			}
			// A real run records the checks no force steps past; a dry run reads nothing.
			details := string(audits[0].Details)
			if got := strings.Contains(details, `"health_at_dispatch":["OSD_FULL (muted)"]`); got != !strings.Contains(tt.wantAction, "dry_run") {
				t.Errorf("health_at_dispatch recorded = %v in %s", got, details)
			}
			if got := strings.Contains(details, `"entry_health_check":"skipped (resume)"`); got != strings.Contains(tt.body, `"resume":true`) {
				t.Errorf("entry_health_check recorded = %v in %s", got, details)
			}
		})
	}
}
