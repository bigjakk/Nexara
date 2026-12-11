package api

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// nodeLogRouteCount is how many endpoints registerNodeLogEndpoints declares.
const nodeLogRouteCount = 6

// nodeLogPermissions is the permission of each route registerNodeLogEndpoints
// declares: Proxmox asks Sys.Syslog or Sys.Audit; the access log and the termlog
// need manage:node (pveproxy logs every sendkey, and a failed notification test's
// error text), the apt history view:node. TestEveryDeclaredNodeRouteIsInTheTally defers to it.
var nodeLogPermissions = map[string]string{
	"GET " + nodeScope + "/:node_name/access-log":                 "manage:node",
	"GET " + nodeScope + "/:node_name/access-log/stats":           "manage:node",
	"GET " + nodeScope + "/:node_name/apt/history":                "view:node",
	"GET " + nodeScope + "/:node_name/apt/transaction-changelogs": "view:node",
	"GET " + nodeScope + "/:node_name/apt/termlog":                "manage:node",
	"GET " + nodeScope + "/:node_name/apt/installed-changelog":    "view:node",
}

func TestNodeLogRoutesAreViewNode(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, func(e Endpoint) bool {
		_, ok := nodeLogPermissions[e.Method+" "+e.Path]
		return ok
	})
	if len(declared) != nodeLogRouteCount || len(nodeLogPermissions) != nodeLogRouteCount {
		t.Fatalf("declared %d, tallied %d, want %d", len(declared), len(nodeLogPermissions), nodeLogRouteCount)
	}
	for key, want := range nodeLogPermissions {
		if got := declared[key].Permissions.Describe(); got != want {
			t.Errorf("%s declares %q, want %q", key, got, want)
		}
	}
}

// Each log route reads its own Proxmox path and sends only what the caller set,
// under Proxmox's hyphenated names (an unset key, even a defaulted one, is a
// filter nobody asked for); the termlog is always styled; and a node before
// 9.2.31 answers 501, which says so by name.
func TestNodeLogRoutesReachProxmoxAsItSpellsThem(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, route, query, upstream, wantQuery string
		reply                                   string
		wantStatus                              int
	}{
		{"access log filters", "access-log",
			"auth_id=alice@pve&auth_id_exact=true&client=192.0.2.5&min_status=400&since=0&limit=2&cursor=c-1",
			"access-log", "auth-id=alice%40pve&auth-id-exact=1&client=192.0.2.5&cursor=c-1&limit=2&min-status=400&since=0",
			`{"data":{"complete":0,"entries":[],"gaps":[],"invalid-lines":0}}`, http.StatusOK},
		{"access log unset", "access-log", "", "access-log", "",
			`{"data":{"complete":1,"entries":[],"gaps":[],"invalid-lines":0}}`, http.StatusOK},
		{"statistics", "access-log/stats", "bucket=60&top=5&path_group=/nodes", "access-log/stats",
			"bucket=60&path-group=%2Fnodes&top=5", `{"data":{}}`, http.StatusOK},
		{"history", "apt/history", "package=pve-manager&limit=3", "apt/history", "limit=3&package=pve-manager",
			`{"data":[]}`, http.StatusOK},
		{"history unset", "apt/history", "", "apt/history", "", `{"data":[]}`, http.StatusOK},
		{"transaction changelogs", "apt/transaction-changelogs", "start_time=1764100000&start_index=2",
			"apt/transaction-changelogs", "start-index=2&start-time=1764100000", `{"data":[]}`, http.StatusOK},
		{"termlog", "apt/termlog", "start_time=1764100000", "apt/termlog", "format=styled&start-time=1764100000",
			`{"data":"Unpacking\n"}`, http.StatusOK},
		{"installed changelog", "apt/installed-changelog", "name=pve-manager&since_version=9.2.0&to_version=9.3.1",
			"apt/installed-changelog", "name=pve-manager&since-version=9.2.0&to-version=9.3.1", `{"data":[]}`, http.StatusOK},
		{"a node before 9.2.31", "apt/history", "", "apt/history", "", "", http.StatusNotImplemented},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var queries []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/nodes/pve-01/"+tt.upstream {
					return false
				}
				mu.Lock()
				queries = append(queries, r.URL.RawQuery)
				mu.Unlock()
				if tt.wantStatus == http.StatusNotImplemented {
					http.Error(w, `{"message":"Method 'GET /nodes/pve-01/apt/history' not implemented"}`, http.StatusNotImplemented)
					return true
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.reply))
				return true
			}}
			path := nodeScope + "/:node_name/" + tt.route
			app, _ := newPVEAppAs(t, pve, grantsOf("view:node", "manage:node"), fiber.MethodGet, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					h := handlers.NewNodeHandler(q, backupRunEncKey, nil)
					return map[string]func(fiber.Ctx, *apischema.Params) error{
						"access-log": h.GetNodeAccessLog, "access-log/stats": h.GetNodeAccessLogStats,
						"apt/history": h.GetNodeAptHistory, "apt/transaction-changelogs": h.GetNodeAptTransactionChangelogs,
						"apt/termlog": h.GetNodeAptTermlog, "apt/installed-changelog": h.GetNodeAptInstalledChangelog,
					}[tt.route]
				})
			target := nodeRoute(path)
			if tt.query != "" {
				target += "?" + tt.query
			}
			status, body := sendAs(t, app, http.MethodGet, target, "")
			mu.Lock()
			defer mu.Unlock()
			if status != tt.wantStatus || !slices.Equal(queries, []string{tt.wantQuery}) {
				t.Fatalf("answered %d %s after asking %q; want %d after %q", status, body, queries, tt.wantStatus, tt.wantQuery)
			}
			if tt.wantStatus == http.StatusNotImplemented && !containsAll(string(body), "needs Proxmox VE 9.2.31", "pve-01") {
				t.Errorf("the 501 reads %s, want it to name 9.2.31 and the node", body)
			}
		})
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
