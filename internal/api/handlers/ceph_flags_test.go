package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// runningJobDBTX answers the rolling-update lookup with a running job.
type runningJobDBTX struct{ cephAuditDBTX }

func (runningJobDBTX) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	if queryNameOf(sql) == "HasRunningJobForCluster" {
		return replayRow{struct{ B bool }{true}}
	}
	return failRow{err: errCaptured}
}

func cephFlagsApp(t *testing.T, srv *httptest.Server, captured *captureDBTX, perms ...string) (*fiber.App, string) {
	t.Helper()
	nodes := []db.Node{{Name: "pve-01", Status: "online"}}
	var h *CephHandler
	app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(ch *CephHandler) {
		ch.queries = db.New(runningJobDBTX{cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured}})
		h = ch
	})
	cluster := apischema.Properties{"cluster_id": apischema.StdOption("cluster-id")}
	body := apischema.Properties{"cluster_id": apischema.StdOption("cluster-id")}
	for _, name := range proxmox.CephOSDFlagNames {
		body[name] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	engine := newGrantEngine(perms...)
	flags := "/api/v1/clusters/:cluster_id/ceph/flags"
	app.Get(flags, func(c fiber.Ctx) error { c.Locals("rbac_engine", engine); return c.Next() },
		withRequestParams(t, cluster, []string{"cluster_id"}, h.GetFlags))
	app.Put(flags, withRequestParams(t, body, []string{"cluster_id"}, h.SetFlags))
	return app, "/api/v1/clusters/" + clusterID.String() + "/ceph/flags"
}

// A flags PUT sends Proxmox only the flags it names (1 or 0), audits which were
// set and cleared on the task, and refuses an empty body before Proxmox; the GET
// carries the rolling-update field only for a caller who may view rolling updates.
func TestCephGlobalFlagsRoutes(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:00001234:00000000:68000000:cephsetflags::root@pam:"
	var puts []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"data":[{"name":"noout","description":"d","value":1}]}`))
			return
		}
		_ = r.ParseForm()
		puts = append(puts, r.PostForm)
		_, _ = w.Write([]byte(`{"data":"` + upid + `"}`))
	}))
	t.Cleanup(srv.Close)
	captured := &captureDBTX{}
	app, target := cephFlagsApp(t, srv, captured, "view:ceph", "view:rolling_update")

	put := func(body string) (int, string) {
		req := httptest.NewRequest(http.MethodPut, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	if status, body := put(`{"noout":false,"pause":true}`); status != http.StatusAccepted || !strings.Contains(body, upid) {
		t.Errorf("PUT = %d %s, want 202 with the UPID", status, body)
	}
	if status, _ := put(`{}`); status != http.StatusBadRequest {
		t.Errorf("empty PUT = %d, want 400", status)
	}
	if want := []url.Values{{"noout": {"0"}, "pause": {"1"}}}; !reflect.DeepEqual(puts, want) {
		t.Errorf("Proxmox got %v, want exactly %v", puts, want)
	}
	audits := captured.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "osd_flags_set" || audits[0].ResourceType != "ceph_osd" ||
		!strings.Contains(string(audits[0].Details), `"set":["pause"]`) ||
		!strings.Contains(string(audits[0].Details), `"unset":["noout"]`) {
		t.Errorf("audit rows %v; want one osd_flags_set naming set pause and unset noout", audits)
	}

	status, body := cephCall(t, app, http.MethodGet, target)
	if status != http.StatusOK || !strings.Contains(body, `"name":"noout"`) || !strings.Contains(body, `"rolling_update_running":true`) {
		t.Errorf("GET = %d %s, want the flags and a running update", status, body)
	}
	app2, target2 := cephFlagsApp(t, srv, &captureDBTX{}, "view:ceph")
	if _, body := cephCall(t, app2, http.MethodGet, target2); strings.Contains(body, "rolling_update_running") {
		t.Errorf("GET without view:rolling_update = %s, want no rolling_update_running", body)
	}

	// An API node without Ceph is explained, not relayed as a bare 502.
	nope := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"data":null,"message":"binary not installed: /usr/bin/ceph-mon\n"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(nope.Close)
	app3, target3 := cephFlagsApp(t, nope, &captureDBTX{}, "view:ceph")
	if status, body := cephCall(t, app3, http.MethodGet, target3); status != http.StatusBadGateway || !strings.Contains(body, "has no Ceph") {
		t.Errorf("GET on a node without Ceph = %d %s, want 502 naming the missing Ceph", status, body)
	}
}
