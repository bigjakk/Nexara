package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// nodeSystemRouteCount is how many endpoints registerNodeSystemEndpoints declares.
const nodeSystemRouteCount = 1

// nodeSystemPermissions is the permission of each route registerNodeSystemEndpoints
// declares; TestEveryDeclaredNodeRouteIsInTheTally defers to it.
var nodeSystemPermissions = map[string]string{
	"GET " + nodeScope + "/:node_name/disks/zfs/:pool_name": "view:node",
}

func TestNodeSystemRoutesAreDeclaredWithTheirPermission(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, func(e Endpoint) bool {
		_, ok := nodeSystemPermissions[e.Method+" "+e.Path]
		return ok
	})
	if len(declared) != nodeSystemRouteCount || len(nodeSystemPermissions) != nodeSystemRouteCount {
		t.Fatalf("declared %d, tallied %d, want %d", len(declared), len(nodeSystemPermissions), nodeSystemRouteCount)
	}
	for key, want := range nodeSystemPermissions {
		if got := declared[key].Permissions.Describe(); got != want {
			t.Errorf("%s declares %q, want %q", key, got, want)
		}
	}
}

// A degraded pool as Proxmox answers it (pve-storage Disks/ZFS.pm): optional
// fields absent, nested vdevs, a section with no counters, and a fractional
// counter, which zpool's "1.2K" becomes. The route must hand all of it on.
func TestNodeZFSPoolDetailPassesTheTreeThrough(t *testing.T) {
	t.Parallel()
	const upstream = `{"data":{"name":"store01","state":"DEGRADED","status":"One or more devices has been removed.",` +
		`"scan":"scrub repaired 0B in 00:10:01","errors":"No known data errors","children":[` +
		`{"name":"store01","state":"DEGRADED","read":0,"write":0,"cksum":0,"msg":"","children":[` +
		`{"name":"mirror-0","state":"DEGRADED","read":0,"write":0,"cksum":0,"msg":"","children":[` +
		`{"name":"/dev/sda1","state":"ONLINE","read":0,"write":0,"cksum":1.2,"msg":"","leaf":1},` +
		`{"name":"/dev/sdb1","state":"REMOVED","read":0,"write":0,"cksum":0,"msg":"was /dev/sdb1","leaf":1}]}]},` +
		`{"name":"spares","msg":"","children":[{"name":"/dev/sdc1","state":"AVAIL","msg":"","leaf":1}]}]}}`
	var asked string
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api2/json/nodes/pve-01/disks/zfs/store01" {
			return false
		}
		asked = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(upstream))
		return true
	}}
	path := nodeScope + "/:node_name/disks/zfs/:pool_name"
	app, _ := newPVEAppAs(t, pve, grantsOf("view:node"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewNodeHandler(q, backupRunEncKey, nil).GetZFSPool
		})
	status, body := sendAs(t, app, http.MethodGet, nodeRoute(path), "")
	if status != http.StatusOK || asked == "" {
		t.Fatalf("answered %d %s after asking %q", status, body, asked)
	}
	var got struct {
		State    string  `json:"state"`
		Action   *string `json:"action"`
		Children []struct {
			Name     string `json:"name"`
			Children []struct {
				Name     string `json:"name"`
				Children []struct {
					Cksum *float64 `json:"cksum"`
					State string   `json:"state"`
				} `json:"children"`
			} `json:"children"`
		} `json:"children"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("answer %s: %v", body, err)
	}
	disks := got.Children[0].Children[0].Children
	if got.State != "DEGRADED" || got.Action != nil || len(got.Children) != 2 || len(disks) != 2 ||
		disks[0].Cksum == nil || *disks[0].Cksum != 1.2 || disks[1].State != "REMOVED" {
		t.Fatalf("the tree came back as %s", body)
	}
}
