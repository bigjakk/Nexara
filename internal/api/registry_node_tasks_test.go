package api

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The node's Task History route forwards its filters to Proxmox's task archive in
// Proxmox's spelling and answers a page with Proxmox's total, newest first.
func TestListNodeTasksRoute(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var queries []string
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api2/json/nodes/pve-01/tasks" {
			return false
		}
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"upid":"UPID:pve-01:0000ABCD:00001234:6700000A:qmstart:101:alice@pve:","node":"pve-01",` +
			`"type":"qmstart","id":"101","user":"alice@pve","starttime":1700000000,"endtime":1700000002,"status":"OK"}],"total":7}`))
		return true
	}}
	path := clusterScope + "/nodes/:node_name/tasks"
	app, dbtx := newPVEAppAs(t, pve, grantsOf("view:task"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewVMHandler(q, backupRunEncKey, nil).ListNodeTasks
		})
	cluster := uuid.MustParse(testClusterID)
	dbtx.lookups = map[string]any{
		"GetNodeByClusterAndName": db.Node{ClusterID: cluster, Name: "pve-01"},
		"GetCluster":              db.Cluster{ID: cluster},
	}
	target := strings.NewReplacer(":cluster_id", testClusterID, ":node_name", "pve-01").Replace(path)

	status, body := sendAs(t, app, http.MethodGet, target+"?start=50&limit=50&vmid=101&typefilter=qmstart&errors=true&statusfilter=error,warning&since=1700000000", "")
	want := "errors=1&limit=50&since=1700000000&source=archive&start=50&statusfilter=error%2Cwarning&typefilter=qmstart&vmid=101"
	if status != http.StatusOK || !strings.Contains(string(body), `"total":7`) || !strings.Contains(string(body), `"items":[{"upid"`) ||
		len(queries) != 1 || queries[0] != want {
		t.Fatalf("answered %d %s after %v, want 200 with total 7 after [%s]", status, body, queries, want)
	}
	if status, _ := sendAs(t, app, http.MethodGet, target+"?statusfilter=bogus", ""); status != http.StatusBadRequest {
		t.Errorf("an unknown status answered %d, want 400", status)
	}
}

// The cluster log route forwards max only when set and answers Proxmox's entries.
func TestClusterLogRoute(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var queries []string
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api2/json/cluster/log" {
			return false
		}
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"7:pve-01","uid":7,"time":1700000000,"pri":3,"tag":"pvedaemon","pid":4242,` +
			`"node":"pve-01","user":"alice@pve","msg":"authentication failure"}]}`))
		return true
	}}
	path := clusterScope + "/log"
	app, dbtx := newPVEAppAs(t, pve, grantsOf("view:node"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewVMHandler(q, backupRunEncKey, nil).GetClusterLog
		})
	dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID)}}
	target := strings.Replace(path, ":cluster_id", testClusterID, 1)
	for _, q := range []string{"", "?max=20"} {
		status, body := sendAs(t, app, http.MethodGet, target+q, "")
		if status != http.StatusOK || !strings.Contains(string(body), `"msg":"authentication failure"`) || !strings.Contains(string(body), `"pri":3`) {
			t.Fatalf("answered %d %s", status, body)
		}
	}
	if len(queries) != 2 || queries[0] != "" || queries[1] != "max=20" {
		t.Errorf("Proxmox saw %q, want [\"\" \"max=20\"]", queries)
	}
}
