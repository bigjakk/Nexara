package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The bug this guards: GetHistorical used to hand the raw ceph_cluster_metrics
// hypertable straight to the client. At the 10s collection interval that
// docker-compose ships, a 7-day window is tens of thousands of rows — and
// CephMetricsChart draws that into four charts on a 60s refetch. The PBS equivalent produced a 6.4MB response that
// froze the whole SPA for ~10s. Bucketing is what keeps the response bounded,
// so the invariant worth pinning is the point count, not the constants.
//
// This ranges over the timeframe table rather than restating it, so a
// timeframe added later is held to the same bound without a new test row.
func TestCephMetricsWindowBounded(t *testing.T) {
	// A few hundred points is already finer than the pixels available to draw
	// them; well past that and we are shipping data no one can see.
	const maxPointsPerSeries = 256

	for timeframe := range cephMetricsTimeframes {
		t.Run(timeframe, func(t *testing.T) {
			window, bucketSeconds := cephMetricsWindow(timeframe)

			if bucketSeconds <= 0 {
				// time_bucket() rejects a zero or negative width outright, so
				// this would be a 500 on every request rather than a silent
				// fallback to raw rows.
				t.Fatalf("bucketSeconds = %d, must be positive", bucketSeconds)
			}
			if window <= 0 {
				t.Fatalf("window = %v, must be positive", window)
			}

			points := int64(window/time.Second) / int64(bucketSeconds)
			if points > maxPointsPerSeries {
				t.Errorf("timeframe %q yields %d points "+
					"(window %v / bucket %ds), want <= %d",
					timeframe, points, window, bucketSeconds,
					maxPointsPerSeries)
			}
		})
	}
}

// An unrecognised ?timeframe= must still resolve to a bounded window — the
// query is driven by whatever the client sends. The default doubles as the
// documented value for a missing parameter, so it has to be a real key.
func TestCephMetricsWindowFallback(t *testing.T) {
	fallback, ok := cephMetricsTimeframes[CephMetricsDefaultTimeframe]
	if !ok {
		t.Fatalf("default timeframe %q is not in the table",
			CephMetricsDefaultTimeframe)
	}

	for _, timeframe := range []string{"", "not-a-timeframe", "1H", "30d"} {
		t.Run("falls back: "+timeframe, func(t *testing.T) {
			window, bucketSeconds := cephMetricsWindow(timeframe)
			if window != fallback.window || bucketSeconds != fallback.bucketSeconds {
				t.Errorf("cephMetricsWindow(%q) = (%v, %d), want (%v, %d)",
					timeframe, window, bucketSeconds,
					fallback.window, fallback.bucketSeconds)
			}
		})
	}
}

// TestCephMetricsTimeframesCoverTheTable holds the exported enum and the
// window table together.
//
// CephMetricsTimeframes is what the endpoint declaration in
// internal/api/registry_ceph.go validates ?timeframe= against, and
// cephMetricsTimeframes is what cephMetricsWindow looks the value up in.
// Two lists, one vocabulary: a timeframe added to the table but not the
// slice is unreachable through the API, and one added to the slice but not
// the table passes validation and then silently serves the default window.
// Both directions fail here.
func TestCephMetricsTimeframesCoverTheTable(t *testing.T) {
	for _, tf := range CephMetricsTimeframes {
		if _, ok := cephMetricsTimeframes[tf]; !ok {
			t.Errorf("CephMetricsTimeframes offers %q, but cephMetricsTimeframes has no window for it — "+
				"the schema would accept it and cephMetricsWindow would silently serve the default", tf)
		}
	}
	for tf := range cephMetricsTimeframes {
		if !slices.Contains(CephMetricsTimeframes, tf) {
			t.Errorf("cephMetricsTimeframes defines a window for %q, but CephMetricsTimeframes does not "+
				"offer it — the schema's enum makes it unreachable", tf)
		}
	}
	if !slices.Contains(CephMetricsTimeframes, CephMetricsDefaultTimeframe) {
		t.Errorf("the default timeframe %q is not in CephMetricsTimeframes, so the declaration's "+
			"Default would fail its own enum", CephMetricsDefaultTimeframe)
	}
}

// TestCephOSDActionsCoverTheDisruptiveSet keeps the exported action
// vocabulary honest against the two places that reason about an action.
//
// CephOSDActions is what the pre-flight endpoint validates ?action=
// against; cephDisruptiveOSDActions decides whether that action gets a
// redundancy warning, and osdServingAfter decides what the cluster looks
// like afterwards. An action the enum accepts but osdServingAfter has no
// case for falls to the default branch and is graded as if nothing
// happened — an advisory check that answers "ok" to an action it does not
// understand.
func TestCephOSDActionsCoverTheDisruptiveSet(t *testing.T) {
	for action := range cephDisruptiveOSDActions {
		if !slices.Contains(CephOSDActions, action) {
			t.Errorf("cephDisruptiveOSDActions names %q, which CephOSDActions does not offer — "+
				"the warning it carries is unreachable", action)
		}
	}

	// osdServingAfter has no exported shape to inspect, so this drives it:
	// every declared action must produce a verdict that depends on the
	// action rather than on the OSD's current state alone. A serving OSD
	// is the input, so anything disruptive must answer false and anything
	// else must answer true.
	serving := cephOSDResponse{ID: 1, Up: 1, In: 1, Host: "pve-01"}
	for _, action := range CephOSDActions {
		got := osdServingAfter(serving, action)
		if want := !cephDisruptiveOSDActions[action]; got != want {
			t.Errorf("osdServingAfter(serving, %q) = %v, want %v — the action is %sdisruptive",
				action, got, want, map[bool]string{true: "", false: "not "}[cephDisruptiveOSDActions[action]])
		}
	}
}

// cephPoolDeleteMirror is the pool delete route's parameters: the pool name,
// as cephPoolNameMirror has it, and remove_storages.
func cephPoolDeleteMirror(t *testing.T) apischema.Properties {
	t.Helper()
	props := cephPoolNameMirror(t)
	props["remove_storages"] = apischema.Property{Type: apischema.Boolean, Optional: true}
	return props
}

// cephNodesDBTX is pathParamDBTX with a node list of its own.
type cephNodesDBTX struct {
	pathParamDBTX
	nodes   []db.Node
	running []db.TaskHistory // the cluster's running tasks (none by default)
}

func (d cephNodesDBTX) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	if strings.Contains(sql, "FROM task_history") {
		return &nodeRows{tasks: append([]db.TaskHistory{}, d.running...)}, nil
	}
	if !strings.Contains(sql, "FROM nodes") {
		return nil, errPathParamUnexpectedQuery
	}
	return &nodeRows{rows: d.nodes}, nil
}

// cephCacheQueries is pathParamCacheQueries with the member endpoints the
// cache fails over between.
type cephCacheQueries struct {
	pathParamCacheQueries
	endpoints []db.ListNodeEndpointsRow
}

func (q cephCacheQueries) ListNodeEndpoints(context.Context, uuid.UUID) ([]db.ListNodeEndpointsRow, error) {
	return q.endpoints, nil
}

// cephNotInstalled, as a cephMember reply, is the 500 a node without ceph-mon
// answers every node-scoped Ceph call with (PVE/Ceph/Tools.pm check_ceph_installed).
const cephNotInstalled = "binary not installed"

// cephMember is a stand-in Proxmox node: it records each path asked of it and
// answers those in reply, 595 (pveproxy failing to forward) for any other.
func cephMember(t *testing.T, srv *httptest.Server, reply map[string]string) *proxmoxCapture {
	t.Helper()
	capture := &proxmoxCapture{}
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		capture.record(r.URL.Path, r.Form) // query and body
		body, ok := reply[r.URL.Path]
		if !ok {
			w.WriteHeader(595)
			return
		}
		if body == cephNotInstalled {
			http.Error(w, `{"data":null,"message":"binary not installed: /usr/bin/ceph-mon\n"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":` + body + `}`))
	})
	t.Cleanup(srv.Close)
	return capture
}

// cephReadApp mounts the Ceph routes these tests drive on a fresh app with a
// fresh client cache for a cluster at apiURL.
func cephReadApp(t *testing.T, apiURL string, nodes []db.Node, endpoints []db.ListNodeEndpointsRow) (*fiber.App, uuid.UUID) {
	t.Helper()
	return cephReadAppWith(t, apiURL, nodes, endpoints, nil)
}

// cephReadAppWith is cephReadApp with a chance to adjust the handler first.
func cephReadAppWith(t *testing.T, apiURL string, nodes []db.Node, endpoints []db.ListNodeEndpointsRow, tweak func(*CephHandler)) (*fiber.App, uuid.UUID) {
	t.Helper()
	encrypted, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cluster := db.Cluster{ID: uuid.New(), Name: "cluster01", ApiUrl: apiURL,
		TokenID: "user@pam!test", TokenSecretEncrypted: encrypted, IsActive: true}
	cache := proxmox.NewClientCache(cephCacheQueries{pathParamCacheQueries{cluster: cluster}, endpoints},
		pathParamEncKey, nil, nil)
	h := NewCephHandler(db.New(cephNodesDBTX{nodes: nodes}), pathParamEncKey, nil)
	if tweak != nil {
		tweak(h)
	}

	clusterOnly := apischema.Properties{"cluster_id": apischema.StdOption("cluster-id")}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		SetProxmoxCacheLocal(c, cache)
		c.Locals("user_id", uuid.New()) // AuditLog records only for a signed-in actor
		return c.Next()
	})
	base := "/api/v1/clusters/:cluster_id/ceph"
	app.Get(base+"/status", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.GetStatus))
	app.Get(base+"/osds", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.ListOSDs))
	app.Get(base+"/pools", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.ListPools))
	app.Get(base+"/pool-defaults", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.GetPoolDefaults))
	app.Get(base+"/monitors", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.ListMonitors))
	app.Get(base+"/fs", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.ListFS))
	app.Get(base+"/pools/:pool_name/status", withRequestParams(t, cephPoolNameMirror(t),
		[]string{"cluster_id", "pool_name"}, h.GetPoolStatus))
	app.Delete(base+"/pools/:pool_name", withRequestParams(t, cephPoolDeleteMirror(t),
		[]string{"cluster_id", "pool_name"}, h.DeletePool))
	poolUpdate := cephPoolNameMirror(t) // a fresh map, so it can take the body's keys
	for _, key := range []string{"size", "min_size", "pg_num", "pg_num_min"} {
		poolUpdate[key] = apischema.Property{Type: apischema.Integer, Optional: true}
	}
	for _, key := range []string{"pg_autoscale_mode", "crush_rule_name", "application", "target_size"} {
		poolUpdate[key] = apischema.Property{Type: apischema.String, Optional: true}
	}
	poolUpdate["target_size_ratio"] = apischema.Property{Type: apischema.Number, Optional: true}
	app.Put(base+"/pools/:pool_name", withRequestParams(t, poolUpdate,
		[]string{"cluster_id", "pool_name"}, h.UpdatePool))
	osdAction := compiledMirror(t, apischema.Properties{
		"cluster_id":           apischema.StdOption("cluster-id"),
		"osd_id":               {Type: apischema.Integer},
		"override_ceph_safety": {Type: apischema.Boolean, Optional: true},
	})
	app.Post(base+"/osds/:osd_id/stop", withRequestParams(t, osdAction, []string{"cluster_id", "osd_id"}, h.StopOSD))
	app.Post(base+"/osds/:osd_id/restart", withRequestParams(t, osdAction, []string{"cluster_id", "osd_id"}, h.RestartOSD))
	app.Post(base+"/osds/:osd_id/out", withRequestParams(t, osdAction, []string{"cluster_id", "osd_id"}, h.SetOSDOut))
	osdRead := compiledMirror(t, apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"osd_id":     {Type: apischema.Integer},
		"type":       {Type: apischema.String, Optional: true},
		"deep":       {Type: apischema.Boolean, Optional: true},
	})
	for path, get := range map[string]func(fiber.Ctx, *apischema.Params) error{"metadata": h.GetOSDMetadata, "lv-info": h.GetOSDLVInfo} {
		app.Get(base+"/osds/:osd_id/"+path, withRequestParams(t, osdRead, []string{"cluster_id", "osd_id"}, get))
	}
	app.Post(base+"/osds/:osd_id/scrub", withRequestParams(t, osdRead, []string{"cluster_id", "osd_id"}, h.ScrubOSD))
	for path, get := range map[string]func(fiber.Ctx, *apischema.Params) error{
		"/config/raw": h.GetConfigRaw, "/config/db": h.GetConfigDB, "/crush": h.GetCrush,
	} {
		app.Get(base+path, withRequestParams(t, clusterOnly, []string{"cluster_id"}, get))
	}
	cephLog := compiledMirror(t, apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"node":       {Type: apischema.String, Optional: true},
		"start":      {Type: apischema.Integer, Optional: true, Default: -1, Minimum: apischema.Ptr(-1.0)},
		"limit":      {Type: apischema.Integer, Optional: true, Default: 500},
	})
	app.Get(base+"/log", withRequestParams(t, cephLog, []string{"cluster_id"}, h.GetLog))
	app.Get(base+"/managers", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.ListManagers))
	app.Get(base+"/mds", withRequestParams(t, clusterOnly, []string{"cluster_id"}, h.ListMDS))
	app.Get(base+"/metadata", withRequestParams(t, apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"scope":      {Type: apischema.String, Optional: true},
	}, []string{"cluster_id"}, h.GetMetadata))
	serviceAction := compiledMirror(t, apischema.Properties{
		"cluster_id":           apischema.StdOption("cluster-id"),
		"name":                 {Type: apischema.String},
		"override_ceph_safety": {Type: apischema.Boolean, Optional: true},
	})
	for segment, actions := range map[string][3]func(fiber.Ctx, *apischema.Params) error{
		"monitors": {h.StartMonitor, h.StopMonitor, h.RestartMonitor},
		"managers": {h.StartManager, h.StopManager, h.RestartManager},
		"mds":      {h.StartMDS, h.StopMDS, h.RestartMDS},
	} {
		for i, verb := range []string{"start", "stop", "restart"} {
			app.Post(base+"/"+segment+"/:name/"+verb, withRequestParams(t, serviceAction, []string{"cluster_id", "name"}, actions[i]))
		}
	}
	lifecycleCreate := compiledMirror(t, apischema.Properties{
		"cluster_id":  apischema.StdOption("cluster-id"),
		"node":        apischema.StdOption("node-name"),
		"name":        {Type: apischema.String, Optional: true},
		"mon-address": {Type: apischema.String, Optional: true},
	})
	lifecycleDestroy := compiledMirror(t, apischema.Properties{
		"cluster_id":           apischema.StdOption("cluster-id"),
		"name":                 {Type: apischema.String},
		"override_ceph_safety": {Type: apischema.Boolean, Optional: true},
	})
	for segment, fns := range map[string][2]func(fiber.Ctx, *apischema.Params) error{
		"monitors": {h.CreateMonitor, h.DestroyMonitor},
		"managers": {h.CreateManager, h.DestroyManager},
		"mds":      {h.CreateMDS, h.DestroyMDS},
	} {
		app.Post(base+"/"+segment, withRequestParams(t, lifecycleCreate, []string{"cluster_id"}, fns[0]))
		app.Delete(base+"/"+segment+"/:name", withRequestParams(t, lifecycleDestroy, []string{"cluster_id", "name"}, fns[1]))
	}
	fsCreate := compiledMirror(t, apischema.Properties{
		"cluster_id":  apischema.StdOption("cluster-id"),
		"name":        {Type: apischema.String, Optional: true},
		"pg_num":      {Type: apischema.Integer, Optional: true},
		"add-storage": {Type: apischema.Boolean, Optional: true},
	})
	fsDestroy := compiledMirror(t, apischema.Properties{
		"cluster_id":      apischema.StdOption("cluster-id"),
		"name":            {Type: apischema.String},
		"remove-storages": {Type: apischema.Boolean, Optional: true},
		"remove-pools":    {Type: apischema.Boolean, Optional: true},
	})
	app.Post(base+"/fs", withRequestParams(t, fsCreate, []string{"cluster_id"}, h.CreateFS))
	app.Delete(base+"/fs/:name", withRequestParams(t, fsDestroy, []string{"cluster_id", "name"}, h.DestroyFS))
	return app, cluster.ID
}

func cephCall(t *testing.T, app *fiber.App, method, target string) (int, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(method, target, nil), fiber.TestConfig{Timeout: 0})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

const cephStatusFixture = `{"health":{"status":"HEALTH_WARN"},"monmap":{"num_mons":3},
	"osdmap":{"num_osds":3,"num_up_osds":2,"num_in_osds":3},
	"pgmap":{"num_pgs":97,"pgs_by_state":[{"state_name":"active+undersized+degraded","count":16},
	{"state_name":"active+clean","count":81}]}}`

// D5: the node behind the cluster's api_url reboots while the database still
// calls it online. A read that finds the endpoint gone takes the client from
// the cache once more, which now points at the member the cache chose, and a
// write is not re-sent anywhere. Each row gets a fresh cache.
func TestCephReadsSurviveTheEndpointNodeGoingDown(t *testing.T) {
	t.Parallel()
	// The cache fails over only for an api_url on pveproxy's port, so the
	// member listens on 127.0.0.2:8006 and the endpoint is 127.0.0.3:8006,
	// where nothing listens.
	ln, err := net.Listen("tcp", "127.0.0.2:8006")
	if err != nil {
		// Free on CI by construction; a developer machine may hold the port.
		if os.Getenv("CI") != "" {
			t.Fatalf("cannot listen on 127.0.0.2:8006: %v", err)
		}
		t.Skipf("cannot listen on 127.0.0.2:8006: %v", err)
	}
	srv := httptest.NewUnstartedServer(nil)
	_ = srv.Listener.Close()
	srv.Listener = ln
	member := cephMember(t, srv, map[string]string{
		"/api2/json/cluster/ceph/status":   cephStatusFixture,
		"/api2/json/nodes/pve-02/ceph/osd": `{"root":{"type":"root","children":[]}}`,
	})
	srv.StartTLS()
	sum := sha256.Sum256(srv.Certificate().Raw)
	nodes := []db.Node{{Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"}}
	endpoints := []db.ListNodeEndpointsRow{
		{Name: "pve-01", Address: "127.0.0.3", SslFingerprint: strings.Repeat("AA", 32), Status: "online"},
		{Name: "pve-02", Address: "127.0.0.2", SslFingerprint: hex.EncodeToString(sum[:]), Status: "online"},
	}

	for _, tt := range []struct {
		method, route string
		wantPaths     []string
		wantStatus    int
		wantBody      string // D9: the PG states reach the answer as Proxmox gave them
	}{
		{http.MethodGet, "/status", []string{"/api2/json/cluster/ceph/status"}, http.StatusOK,
			`"num_pgs":97,"pgs_by_state":[{"state_name":"active+undersized+degraded","count":16},` +
				`{"state_name":"active+clean","count":81}]`},
		// Through the member, pve-01 is a node it cannot forward to (595).
		{http.MethodGet, "/osds", []string{"/api2/json/nodes/pve-01/ceph/osd", "/api2/json/nodes/pve-02/ceph/osd"},
			http.StatusOK, ""},
		{http.MethodDelete, "/pools/store01", nil, http.StatusBadGateway, ""},
	} {
		app, clusterID := cephReadApp(t, "https://127.0.0.3:8006", nodes, endpoints)
		target := "/api/v1/clusters/" + clusterID.String() + "/ceph" + tt.route
		member.reset()
		status, body := cephCall(t, app, tt.method, target)
		if status != tt.wantStatus {
			t.Errorf("%s %s = %d %s, want %d", tt.method, tt.route, status, body, tt.wantStatus)
		}
		if !strings.Contains(body, tt.wantBody) {
			t.Errorf("%s %s answered %s, want it to hold %s", tt.method, tt.route, body, tt.wantBody)
		}
		if got := member.seen(); !slices.Equal(got, tt.wantPaths) {
			t.Errorf("%s %s: the member was asked %q, want %q", tt.method, tt.route, got, tt.wantPaths)
		}
	}
}

// The endpoint is up but the node in the path is not: pveproxy answers 595, and
// the read is asked again about the next node through the same endpoint.
func TestCephReadMovesOnFromANodeTheEndpointCannotReach(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	endpoint := cephMember(t, srv, map[string]string{
		"/api2/json/nodes/pve-02/ceph/osd": `{"root":{"type":"root","children":[]}}`,
	})
	srv.Start()
	app, clusterID := cephReadApp(t, srv.URL, []db.Node{
		{Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"},
	}, nil)

	status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph/osds")
	if status != http.StatusOK {
		t.Errorf("status = %d %s, want 200", status, body)
	}
	want := []string{"/api2/json/nodes/pve-01/ceph/osd", "/api2/json/nodes/pve-02/ceph/osd"}
	if got := endpoint.seen(); !slices.Equal(got, want) {
		t.Errorf("Proxmox was asked %q, want %q", got, want)
	}
}

// A compute-only first online node refuses every node-scoped Ceph call before it
// does anything (Tools.pm check_ceph_inited), so a read and a write alike are asked
// of the next node, which the answer and the audit row name. Any other failure of a
// write is not re-sent.
func TestCephCallsSkipANodeWithoutCeph(t *testing.T) {
	t.Parallel()
	path := func(node, rest string) string { return "/api2/json/nodes/" + node + "/ceph/" + rest }
	const tree = `{"root":{"leaf":0,"children":[{"type":"host","name":"pve-02","id":-2,` +
		`"children":[{"type":"osd","id":1,"name":"osd.1","status":"up","in":1}]}]}}`
	for _, tt := range []struct {
		name, method, route string
		reply               map[string]string
		wantStatus          int
		wantPaths           []string
		wantNode            string // in the answer and the audit row; "" for neither
	}{
		{"pool list", http.MethodGet, "/pools", map[string]string{
			path("pve-01", "pool"): cephNotInstalled,
			path("pve-02", "pool"): `[{"pool":2,"pool_name":"store01","size":3,"min_size":2,"pg_num":32}]`,
		}, http.StatusOK, []string{path("pve-01", "pool"), path("pve-01", "pools"), path("pve-02", "pool")}, ""},
		{"pool delete", http.MethodDelete, "/pools/store01", map[string]string{
			path("pve-01", "pool/store01"): cephNotInstalled,
			path("pve-02", "pool/store01"): `"UPID:pve-02:00001234:00000000:68000000:cephdestroypool:store01:root@pam:"`,
		}, http.StatusAccepted, []string{path("pve-01", "pool/store01"), path("pve-02", "pool/store01")}, "pve-02"},
		{"pool delete after a 595", http.MethodDelete, "/pools/store01", map[string]string{
			path("pve-02", "pool/store01"): `"UPID:pve-02:00001234:00000000:68000000:cephdestroypool:store01:root@pam:"`,
		}, http.StatusBadGateway, []string{path("pve-01", "pool/store01")}, ""},
		{"OSD out", http.MethodPost, "/osds/1/out", map[string]string{
			path("pve-01", "osd"): cephNotInstalled, path("pve-02", "osd"): tree, path("pve-02", "osd/1/out"): "null",
		}, http.StatusOK, []string{path("pve-01", "osd"), path("pve-02", "osd"), path("pve-02", "osd/1/out")}, "pve-02"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			member := cephMember(t, srv, tt.reply)
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"}}
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
				h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
			})
			status, body := cephCall(t, app, tt.method, "/api/v1/clusters/"+clusterID.String()+"/ceph"+tt.route)
			audits := captured.auditInserts(t)
			if status != tt.wantStatus || !slices.Equal(member.seen(), tt.wantPaths) {
				t.Errorf("%s %s = %d %s after %q; want %d after %q", tt.method, tt.route, status, body,
					member.seen(), tt.wantStatus, tt.wantPaths)
			}
			if node := `"node":"` + tt.wantNode + `"`; tt.wantNode != "" &&
				(!strings.Contains(body, node) || len(audits) != 1 || !strings.Contains(string(audits[0].Details), node)) {
				t.Errorf("answer %s, audit rows %v; want both to name %s", body, audits, tt.wantNode)
			}
		})
	}
}

// Ceph leaves a muted check out of its status, and Proxmox's ceph/Status.js fades it:
// it comes after the live checks, marked, and stays off the dashboard. Current Ceph says
// full and near full only as health checks (OSD_NEARFULL), which count unless muted.
// The checks are Ceph's shape with Proxmox's blocks-restart (Ceph/Services.pm:716-728).
func TestCephStatusMarksMutedChecksAndFullness(t *testing.T) {
	t.Parallel()
	check := func(code, message string, muted bool) string {
		return fmt.Sprintf(`%q:{"severity":"HEALTH_WARN","summary":{"message":%q,"count":1},"detail":[],`+
			`"muted":%t,"blocks-restart":{"osd":1,"mon":0,"mgr":0,"mds":0}}`, code, message, muted)
	}
	// A mute carries its own check's summary (Ceph's HealthMonitor).
	mute := func(code, summary string) string {
		return fmt.Sprintf(`{"code":%q,"ttl":"2026-11-27T01:10:00.000000+0000","sticky":false,"summary":%q,"count":1}`, code, summary)
	}
	for _, tt := range []struct {
		name, health string // Ceph's health status, its checks and mutes
		wantChecks   []string
		wantNearFull bool
		wantIssues   []string // the dashboard's, from the checks as stored
	}{
		{"a muted check", `"status":"HEALTH_WARN","checks":{` + check("MON_DISK_LOW", "mon pve-01 is low on space", true) +
			`,` + check("OSD_DOWN", "1 osds down", false) + `},"mutes":[` + mute("MON_DISK_LOW", "mon pve-01 is low on space") + `]`,
			[]string{"OSD_DOWN", "MON_DISK_LOW muted"}, false, []string{"1 osds down"}},
		{"near full", `"status":"HEALTH_WARN","checks":{` + check("OSD_NEARFULL", "1 nearfull osd(s)", false) + `}`,
			[]string{"OSD_NEARFULL"}, true, []string{"1 nearfull osd(s)"}},
		{"near full, muted", `"status":"HEALTH_OK","checks":{` + check("OSD_NEARFULL", "1 nearfull osd(s)", true) +
			`},"mutes":[` + mute("OSD_NEARFULL", "1 nearfull osd(s)") + `]`, []string{"OSD_NEARFULL muted"}, false, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			cephMember(t, srv, map[string]string{"/api2/json/cluster/ceph/status": `{"health":{` + tt.health +
				`},"monmap":{"num_mons":3},"osdmap":{"num_osds":3,"num_up_osds":2,"num_in_osds":3},` +
				`"pgmap":{"num_pgs":97,"degraded_objects":120,"degraded_total":3000,"recovering_bytes_per_sec":4194304}}`})
			srv.Start()
			app, clusterID := cephReadApp(t, srv.URL, []db.Node{{Name: "pve-01", Status: "online"}}, nil)
			status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph/status")
			var got struct {
				Health struct {
					Status string
					Checks []proxmox.CephHealthCheckItem
				}
				OSDMap struct {
					NearFull bool `json:"nearfull"`
				}
			}
			if err := json.Unmarshal([]byte(body), &got); status != http.StatusOK || err != nil {
				t.Fatalf("GET /status = %d %s (%v)", status, body, err)
			}
			checks := make([]string, 0, len(got.Health.Checks))
			for _, c := range got.Health.Checks {
				checks = append(checks, strings.TrimSpace(c.Type+map[bool]string{true: " muted"}[c.Muted]))
			}
			stored, _ := json.Marshal(got.Health.Checks)
			dashboard := cephIssues(got.Health.Status, stored)
			issues := make([]string, 0, len(dashboard))
			for _, iss := range dashboard {
				issues = append(issues, iss.Detail)
			}
			if !slices.Equal(checks, tt.wantChecks) || got.OSDMap.NearFull != tt.wantNearFull || !slices.Equal(issues, tt.wantIssues) ||
				!strings.Contains(body, `"degraded_objects":120,"degraded_total":3000,"recovering_bytes_per_sec":4194304`) {
				t.Errorf("checks %q, nearfull %v, dashboard %q in %s; want %q, %v, %q and the recovery counts",
					checks, got.OSDMap.NearFull, issues, body, tt.wantChecks, tt.wantNearFull, tt.wantIssues)
			}
		})
	}
}

// A compute-only node behind the API address answers the cluster route with
// "binary not installed"; the page's status comes from a member that runs Ceph.
func TestCephStatusComesFromANodeThatRunsCeph(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/nodes":
			_, _ = w.Write([]byte(`{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`))
		case "/api2/json/nodes/pve-02/ceph/status":
			_, _ = w.Write([]byte(`{"data":` + cephStatusFixture + `}`))
		default:
			http.Error(w, `{"data":null,"message":"binary not installed: /usr/bin/ceph-mon\n"}`, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	app, clusterID := cephReadApp(t, srv.URL, []db.Node{{Name: "pve-01", Status: "online"}}, nil)

	status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph/status")
	if status != http.StatusOK || !strings.Contains(body, `"num_pgs":97`) {
		t.Errorf("status = %d %s, want 200 with the member's status", status, body)
	}
}

// noCephCluster is a stand-in Proxmox whose three nodes run no Ceph, pve-03
// down when down is set, counting the requests it gets.
func noCephCluster(t *testing.T, down bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api2/json/nodes":
			_, _ = w.Write([]byte(`{"data":[{"node":"pve-01"},{"node":"pve-02"},{"node":"pve-03"}]}`))
		case down && r.URL.Path == "/api2/json/nodes/pve-03/ceph/status":
			w.WriteHeader(595)
		default:
			http.Error(w, `{"data":null,"message":"binary not installed: /usr/bin/ceph-mon\n"}`, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

var threeNodes = []db.Node{{Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"}, {Name: "pve-03", Status: "online"}}

// On a cluster without Ceph with a node down, the page still reads "no Ceph",
// and one poll walks the members once: the cluster route, /nodes, three nodes.
func TestCephStatusWithoutCephAndANodeDown(t *testing.T) {
	t.Parallel()
	srv, requests := noCephCluster(t, true)
	app, clusterID := cephReadApp(t, srv.URL, threeNodes, nil)
	status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph/status")
	if !strings.Contains(body, "binary not installed") || requests.Load() != 5 {
		t.Errorf("status = %d %s after %d requests, want the not-installed answer after 5", status, body, requests.Load())
	}
}

// A walk that found no member running Ceph is trusted for ten minutes: a poll
// inside the window asks the endpoint alone, one after it walks again.
func TestCephStatusRemembersAClusterWithoutCeph(t *testing.T) {
	t.Parallel()
	srv, requests := noCephCluster(t, false)
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	app, clusterID := cephReadAppWith(t, srv.URL, threeNodes, nil, func(h *CephHandler) {
		h.noCeph = newNoCephMemo(func() time.Time { return time.Unix(0, now.Load()) })
	})
	target := "/api/v1/clusters/" + clusterID.String() + "/ceph/status"
	for _, want := range []struct {
		after    time.Duration
		requests int32
	}{{0, 5}, {time.Minute, 1}, {11 * time.Minute, 5}} {
		now.Add(int64(want.after))
		requests.Store(0)
		if _, body := cephCall(t, app, http.MethodGet, target); !strings.Contains(body, "binary not installed") || requests.Load() != want.requests {
			t.Errorf("after %v: %s in %d requests, want not installed in %d", want.after, body, requests.Load(), want.requests)
		}
	}
}

// cephAuditDBTX is cephNodesDBTX that also keeps the audit rows written.
type cephAuditDBTX struct {
	cephNodesDBTX
	captured *captureDBTX
}

func (d cephAuditDBTX) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return d.captured.Exec(ctx, sql, args...)
}

// Proxmox's console asks Ceph before a stop; Nexara asks before a stop and a restart, and
// without override_ceph_safety refuses on a "not safe" (409) or an unanswered question (503)
// before anything is sent to the daemon. With the flag the action is dispatched and audited
// with Ceph's verdict. A "safe" answer (PVE 8 sends 1/0, not a boolean) needs no flag and
// leaves no override in the audit.
func TestOSDStopAndRestartRefusedWhenCephSaysNo(t *testing.T) {
	t.Parallel()
	const (
		tree   = `{"root":{"type":"root","children":[{"type":"host","name":"pve-01","children":[{"type":"osd","id":1,"name":"osd.1","status":"up","in":1}]}]}}`
		unsafe = `{"safe":0,"status":"Error EBUSY: 12 PGs would become inactive"}`
		safe   = `{"safe":1}`
	)
	for _, tt := range []struct {
		action, name string
		safety       string // the cmd-safety reply; "" is an unanswered question
		wantStatus   int    // without the flag
		wantText     string
	}{
		{"stop", "not safe", unsafe, http.StatusConflict, "12 PGs would become inactive"},
		{"restart", "not safe", unsafe, http.StatusConflict, "12 PGs would become inactive"},
		{"stop", "unanswered", "", http.StatusServiceUnavailable, "could not be asked"},
		{"restart", "unanswered", "", http.StatusServiceUnavailable, "could not be asked"},
		{"stop", "safe", safe, http.StatusOK, ""},
	} {
		t.Run(tt.action+" "+tt.name, func(t *testing.T) {
			t.Parallel()
			actPath := "/api2/json/nodes/pve-01/ceph/" + tt.action
			for _, override := range []bool{false, true} {
				srv := httptest.NewUnstartedServer(nil)
				reply := map[string]string{
					"/api2/json/nodes/pve-01/ceph/osd": tree,
					actPath:                            `"UPID:pve-01:0000:0000:0000:srvstop:osd.1:user@pam:"`,
				}
				if tt.safety != "" {
					reply["/api2/json/nodes/pve-01/ceph/cmd-safety"] = tt.safety
				}
				member := cephMember(t, srv, reply)
				srv.Start()
				captured := &captureDBTX{}
				nodes := []db.Node{{Name: "pve-01", Status: "online"}}
				app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
					h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
				})
				target := "/api/v1/clusters/" + clusterID.String() + "/ceph/osds/1/" + tt.action
				body := `{}`
				if override {
					body = `{"override_ceph_safety":true}`
				}
				req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
				if err != nil {
					t.Fatalf("app.Test: %v", err)
				}
				text, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				sent := slices.Contains(member.seen(), actPath)
				audits := captured.auditInserts(t)

				if tt.wantStatus == http.StatusOK {
					if resp.StatusCode != http.StatusOK || !sent || len(audits) != 1 ||
						strings.Contains(string(audits[0].Details), "ceph_safety_override") {
						t.Errorf("safe (override=%v): %d %s, sent=%v, audits=%v; want dispatched, one audit row, no override", override, resp.StatusCode, text, sent, audits)
					}
					continue
				}
				if !override {
					if resp.StatusCode != tt.wantStatus || !strings.Contains(string(text), tt.wantText) || !strings.Contains(string(text), CephSafetyAPIHint) || sent {
						t.Errorf("refused: %d %s, daemon action sent=%v; want %d with %q and nothing sent",
							resp.StatusCode, text, sent, tt.wantStatus, tt.wantText)
					}
					continue
				}
				if resp.StatusCode != http.StatusOK || !sent || len(audits) != 1 ||
					!strings.Contains(string(audits[0].Details), `"ceph_safety_override":true`) {
					t.Errorf("override: %d %s, sent=%v, audits=%v; want 200, dispatched, one audit row marked as an override",
						resp.StatusCode, text, sent, audits)
				}
			}
		})
	}
}

// An override whose dispatch Proxmox then refuses is still recorded, as its own action: the
// success name would read as a stop that happened and explain an unrelated OSD going down.
func TestOSDOverrideWithFailedDispatchIsAuditedAsFailed(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	cephMember(t, srv, map[string]string{
		"/api2/json/nodes/pve-01/ceph/osd":        `{"root":{"type":"root","children":[{"type":"host","name":"pve-01","children":[{"type":"osd","id":1,"name":"osd.1","status":"up","in":1}]}]}}`,
		"/api2/json/nodes/pve-01/ceph/cmd-safety": `{"safe":0,"status":"no"}`,
	}) // the daemon action itself is unanswered: 595
	srv.Start()
	captured := &captureDBTX{}
	nodes := []db.Node{{Name: "pve-01", Status: "online"}}
	app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
		h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/"+clusterID.String()+"/ceph/osds/1/stop",
		strings.NewReader(`{"override_ceph_safety":true}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	_ = resp.Body.Close()
	audits := captured.auditInserts(t)
	if resp.StatusCode < 400 || len(audits) != 1 || audits[0].Action != "osd_stop_failed" {
		t.Errorf("status %d, audits %v; want an error and exactly one osd_stop_failed row", resp.StatusCode, audits)
	}
}

// The pool list dropped what Proxmox's Pools grid shows besides size and PGs, the
// type among it, and there was no read of one pool, whose status names its rule,
// or of the cluster's pool defaults (strings, from cfg/value). Proxmox sends an
// unset option as null (Pool.pm lspools, getpool).
func TestCephPoolReadsPassOnWhatProxmoxSends(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	cephMember(t, srv, map[string]string{
		"/api2/json/nodes/pve-01/ceph/pool": `[{"pool":2,"pool_name":"store01","size":3,"min_size":2,` +
			`"pg_num":32,"pg_num_min":null,"pg_num_final":64,"crush_rule":0,"crush_rule_name":"replicated_rule",` +
			`"pg_autoscale_mode":"on","target_size":null,"target_size_ratio":0.1,"type":"replicated",` +
			`"application_metadata":{"rbd":{}},"autoscale_status":{},"bytes_used":0,"percent_used":0},` +
			`{"pool":3,"pool_name":"store02-data","size":3,"min_size":2,"pg_num":128,"pg_num_min":null,` +
			`"pg_num_final":null,"crush_rule":1,"crush_rule_name":"store02-data","pg_autoscale_mode":"warn",` +
			`"target_size":null,"target_size_ratio":null,"type":"erasure","application_metadata":{"rbd":{}}}]`,
		"/api2/json/nodes/pve-01/ceph/pool/store01/status": `{"id":2,"name":"store01","size":3,"min_size":2,` +
			`"pg_num":32,"pg_num_min":null,"pgp_num":32,"crush_rule":"replicated_rule","pg_autoscale_mode":"on",` +
			`"target_size":null,"target_size_ratio":0.1,"noscrub":false,"nodelete":false,"fast_read":false}`,
		"/api2/json/nodes/pve-01/ceph/cfg/value": `{"global":{"osd-pool-default-size":"3"}}`,
	})
	srv.Start()
	app, clusterID := cephReadApp(t, srv.URL, []db.Node{{Name: "pve-01", Status: "online"}}, nil)
	base := "/api/v1/clusters/" + clusterID.String() + "/ceph"

	for _, tt := range []struct {
		route string
		want  []string
	}{
		{"/pools", []string{
			`"pg_num_final":64,"crush_rule_name":"replicated_rule","target_size_ratio":0.1,` +
				`"application_metadata":{"rbd":{}}`,
			`"type":"erasure","crush_rule_name":"store02-data","application_metadata":{"rbd":{}}}`,
		}},
		{"/pools/store01/status", []string{`{"name":"store01","id":2,"size":3,"min_size":2,"pg_num":32,` +
			`"pgp_num":32,"crush_rule_name":"replicated_rule","pg_autoscale_mode":"on","target_size_ratio":0.1}`}},
		{"/pool-defaults", []string{`{"size":3,"min_size":null}`}},
	} {
		status, body := cephCall(t, app, http.MethodGet, base+tt.route)
		if status != http.StatusOK {
			t.Errorf("GET %s = %d %s, want 200", tt.route, status, body)
		}
		for _, want := range tt.want {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s answered %s, want it to hold %s", tt.route, body, want)
			}
		}
	}
}

// The monitor list kept only name, host, address and rank, so quorum read false,
// and the CephFS list only the first data pool. Shapes from pve-manager MON.pm
// listmon (quorum 1, service and direxists true) and FS.pm index (9.1.18).
func TestCephMonitorAndFSReadsPassOnWhatProxmoxSends(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	cephMember(t, srv, map[string]string{
		"/api2/json/nodes/pve-01/ceph/mon": `[{"name":"pve-01","host":"pve-01","addr":"192.0.2.1:6789/0","rank":0,` +
			`"quorum":1,"state":"running","service":true,"direxists":true,"ceph_version_short":"19.2.3",` +
			`"ceph_version":"ceph version 19.2.3 (0000000000000000000000000000000000000000) squid (stable)"},` +
			`{"name":"pve-02","host":"pve-02","addr":"192.0.2.2:6789/0","rank":1,"state":"stopped","service":true}]`,
		"/api2/json/nodes/pve-01/ceph/fs": `[{"name":"cephfs","metadata_pool":"pool01_metadata","metadata_pool_id":3,` +
			`"data_pool":"pool01_data","data_pools":["pool01_data","pool01_ec"],"data_pool_ids":[2,4]}]`,
	})
	srv.Start()
	app, clusterID := cephReadApp(t, srv.URL, []db.Node{{Name: "pve-01", Status: "online"}}, nil)
	for _, tt := range []struct{ route, want string }{
		{"/monitors", `"rank":0,"quorum":true,"state":"running","ceph_version":"ceph version 19.2.3 ` +
			`(0000000000000000000000000000000000000000) squid (stable)","ceph_version_short":"19.2.3",` +
			`"service":true,"direxists":true},{"name":"pve-02","addr":"192.0.2.2:6789/0","host":"pve-02","rank":1,` +
			`"quorum":false,"state":"stopped","service":true,"direxists":false}`},
		{"/fs", `"data_pool":"pool01_data","metadata_pool_id":3,"data_pools":["pool01_data","pool01_ec"],"data_pool_ids":[2,4]}`},
	} {
		status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph"+tt.route)
		if status != http.StatusOK || !strings.Contains(body, tt.want) {
			t.Errorf("GET %s = %d %s, want 200 holding %s", tt.route, status, body, tt.want)
		}
	}
}

// A pool edit sends Proxmox only the keys the caller sent, the rule under
// Proxmox's name and a cleared ratio as 0, and audits the cephsetpool task.
func TestUpdatePoolSendsOnlyWhatWasAsked(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:00001234:00000000:68000000:cephsetpool:store01:root@pam:"
	var method string
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		_ = r.ParseForm()
		form = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":"` + upid + `"}`))
	}))
	t.Cleanup(srv.Close)
	captured := &captureDBTX{}
	nodes := []db.Node{{Name: "pve-01", Status: "online"}}
	app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
		h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
	})

	req := httptest.NewRequest(http.MethodPut, "/api/v1/clusters/"+clusterID.String()+"/ceph/pools/store01",
		strings.NewReader(`{"pg_num":64,"crush_rule_name":"replicated_rule","target_size_ratio":0}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	want := url.Values{"pg_num": {"64"}, "crush_rule": {"replicated_rule"}, "target_size_ratio": {"0"}}
	if resp.StatusCode != http.StatusAccepted || !strings.Contains(string(body), upid) {
		t.Errorf("PUT = %d %s, want 202 with the UPID", resp.StatusCode, body)
	}
	if method != http.MethodPut || !reflect.DeepEqual(form, want) {
		t.Errorf("Proxmox got %s %v, want PUT %v", method, form, want)
	}
	if audits := captured.auditInserts(t); len(audits) != 1 || audits[0].Action != "update" ||
		!strings.Contains(string(audits[0].Details), upid) {
		t.Errorf("audit rows %v; want one update row naming the task", audits)
	}
}

// Proxmox's Destroy always sends remove_storages=1; without it a pool's
// pveceph-managed storage is left behind, pointing at nothing.
func TestDeletePoolForwardsRemoveStorages(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:00001234:00000000:68000000:cephdestroypool:store01:root@pam:"
	for _, tt := range []struct{ query, want string }{
		{"?remove_storages=1", "remove_storages=1"},
		{"", ""},
	} {
		var got string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":"` + upid + `"}`))
		}))
		t.Cleanup(srv.Close)
		nodes := []db.Node{{Name: "pve-01", Status: "online"}}
		app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
			h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, &captureDBTX{}})
		})
		status, body := cephCall(t, app, http.MethodDelete,
			"/api/v1/clusters/"+clusterID.String()+"/ceph/pools/store01"+tt.query)
		if status != http.StatusAccepted || got != tt.want {
			t.Errorf("DELETE %q = %d %s, Proxmox asked %q; want 202 and %q", tt.query, status, body, got, tt.want)
		}
	}
}

// Details and scrub go to the OSD's own host (pve-02), never the node that answered the tree.
// metadata and lv-info relay Proxmox's shape; deep is sent only when set; the audit action names it.
func TestOSDDetailsAndScrubGoToTheOSDsHost(t *testing.T) {
	t.Parallel()
	const tree = `{"root":{"type":"root","children":[{"type":"host","name":"pve-02","children":[{"type":"osd","id":4,"name":"osd.4","status":"down","in":1}]}]}}`
	const meta = `{"osd":{"hostname":"pve-02","id":4,"mem_usage":0,"osd_data":"/var/lib/ceph/osd/ceph-4","osd_objectstore":"bluestore",` +
		`"version":"19.2.3 (squid)","front_addr":"[v2:192.0.2.2:6800/1234,v1:192.0.2.2:6801/1234]","back_addr":"[v2:192.0.2.3:6802/1234,v1:192.0.2.3:6803/1234]","hb_front_addr":"","hb_back_addr":""},` +
		`"devices":[{"device":"block","dev_node":"/dev/dm-1","physical_device":"sda","size":1000,"support_discard":true,"type":"ssd"}]}`
	for _, tt := range []struct {
		name, method, route, body, wantPath, wantForm, wantAudit, wantAction string
	}{
		{"metadata, unit down", "GET", "metadata", "", "/api2/json/nodes/pve-02/ceph/osd/4/metadata", "", "", ""},
		{"lv-info", "GET", "lv-info?type=db", "", "/api2/json/nodes/pve-02/ceph/osd/4/lv-info", "", "", ""},
		{"scrub", "POST", "scrub", `{}`, "/api2/json/nodes/pve-02/ceph/osd/4/scrub", "", "osd_scrub", "scrub"},
		{"deep scrub", "POST", "scrub", `{"deep":true}`, "/api2/json/nodes/pve-02/ceph/osd/4/scrub", "1", "osd_deep_scrub", "deep-scrub"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			member := cephMember(t, srv, map[string]string{
				"/api2/json/nodes/pve-01/ceph/osd":            tree,
				"/api2/json/nodes/pve-02/ceph/osd/4/metadata": meta,
				"/api2/json/nodes/pve-02/ceph/osd/4/lv-info":  `{"lv_name":"osd-block-x","lv_size":1000,"creation_time":"2026-01-01 00:00:00 +0000"}`,
				"/api2/json/nodes/pve-02/ceph/osd/4/scrub":    `null`,
			})
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"}}
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
				h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
			})
			req := httptest.NewRequest(tt.method, "/api/v1/clusters/"+clusterID.String()+"/ceph/osds/4/"+tt.route, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			out, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != 200 || !slices.Contains(member.seen(), tt.wantPath) {
				t.Fatalf("status %d %s, seen %v; want 200 and %s", resp.StatusCode, out, member.seen(), tt.wantPath)
			}
			if tt.method == "GET" && !strings.Contains(string(out), `"lv_name"`) && !strings.Contains(string(out), `"osd_objectstore":"bluestore"`) {
				t.Errorf("body %s lacks Proxmox's fields", out)
			}
			if tt.route == "lv-info?type=db" && lastForm(member).Get("type") != "db" {
				t.Errorf("lv-info type reached Proxmox as %q, want db", lastForm(member).Get("type"))
			}
			if tt.wantAction != "" && !strings.Contains(string(out), `"action":"`+tt.wantAction+`"`) {
				t.Errorf("answer %s, want action %q", out, tt.wantAction)
			}
			if got := lastForm(member).Get("deep"); got != tt.wantForm {
				t.Errorf("deep sent as %q, want %q", got, tt.wantForm)
			}
			audits := captured.auditInserts(t)
			if tt.wantAudit == "" && len(audits) != 0 || tt.wantAudit != "" && (len(audits) != 1 || audits[0].Action != tt.wantAudit) {
				t.Errorf("audits %v, want %q", audits, tt.wantAudit)
			}
		})
	}
}

// lastForm is the form of the last request the fake member saw.
func lastForm(m *proxmoxCapture) url.Values {
	forms := m.sentForms()
	if len(forms) == 0 {
		return url.Values{}
	}
	return forms[len(forms)-1]
}
