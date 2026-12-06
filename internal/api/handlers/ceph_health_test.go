package handlers

import (
	"io"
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

// The mute route forwards ttl and sticky for a mute only, relays Ceph's refusal of a
// check it is not raising as 400, refuses a lowercase code before Proxmox, and audits
// what was muted.
func TestSetHealthMute(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, code, body string
		reply            int
		replyBody        string
		want             url.Values // nil: nothing may reach Proxmox
		wantStatus       int
		wantAudit        string
	}{
		{"mute with ttl", "OSDMAP_FLAGS", `{"value":true,"ttl":"1h","sticky":true}`, 200, `{"data":null}`,
			url.Values{"value": {"1"}, "ttl": {"1h"}, "sticky": {"1"}}, 200, "health_muted"},
		{"unmute", "OSDMAP_FLAGS", `{"value":false,"ttl":"1h"}`, 200, `{"data":null}`,
			url.Values{"value": {"0"}}, 200, "health_unmuted"},
		{"lowercase code", "osdmap_flags", `{"value":true}`, 200, `{"data":null}`, nil, 400, ""},
		{"API node without Ceph", "OSD_DOWN", `{"value":true}`, 500,
			`{"data":null,"message":"binary not installed: /usr/bin/ceph-mon\n"}`,
			url.Values{"value": {"1"}}, 409, ""},
		{"check not raised", "OSD_DOWN", `{"value":true}`, 400,
			`{"data":null,"errors":{"code":"cannot mute 'OSD_DOWN', ceph does not currently report it"}}`,
			url.Values{"value": {"1"}}, 400, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var gotMethod string
			var form url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				_ = r.ParseForm()
				form = r.PostForm
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.reply)
				_, _ = w.Write([]byte(tt.replyBody))
			}))
			t.Cleanup(srv.Close)
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}}
			var h *CephHandler
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(ch *CephHandler) {
				ch.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
				h = ch
			})
			app.Put("/api/v1/clusters/:cluster_id/ceph/health-mute/:code", withRequestParams(t, apischema.Properties{
				"cluster_id": apischema.StdOption("cluster-id"),
				"code":       {Type: apischema.String},
				"value":      {Type: apischema.Boolean},
				"ttl":        {Type: apischema.String, Optional: true},
				"sticky":     {Type: apischema.Boolean, Optional: true},
			}, []string{"cluster_id", "code"}, h.SetHealthMute))

			req := httptest.NewRequest(http.MethodPut,
				"/api/v1/clusters/"+clusterID.String()+"/ceph/health-mute/"+tt.code, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()

			if tt.name == "API node without Ceph" && !strings.Contains(string(body), "API node has no Ceph") {
				t.Errorf("body %s, want the API-node-has-no-Ceph sentence", body)
			}
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("PUT = %d %s, want %d", resp.StatusCode, body, tt.wantStatus)
			}
			if (tt.want == nil) != (gotMethod == "") || (tt.want != nil && !reflect.DeepEqual(form, tt.want)) {
				t.Errorf("Proxmox got %q %v, want %v", gotMethod, form, tt.want)
			}
			audits := captured.auditInserts(t)
			if tt.wantAudit == "" && len(audits) != 0 ||
				tt.wantAudit != "" && (len(audits) != 1 || audits[0].Action != tt.wantAudit || audits[0].ResourceType != "ceph_health") {
				t.Errorf("audit rows %v, want %q on ceph_health", audits, tt.wantAudit)
			}
		})
	}
}
