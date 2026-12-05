package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// rrdRouteCount is how many endpoints registerRRDEndpoints declares. See
// vmRouteCount in registry_vms_test.go for why the registry total is a sum.
const rrdRouteCount = 3

// rrdPermissions is the permission each rrddata route gates on: Proxmox's Sys.Audit
// on a node and VM.Audit on a guest, as the node, VM and container reads do.
var rrdPermissions = map[string]string{
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/rrddata":  "view:node",
	"GET /api/v1/clusters/:cluster_id/vms/:vm_id/rrddata":        "view:vm",
	"GET /api/v1/clusters/:cluster_id/containers/:ct_id/rrddata": "view:container",
}

func TestRRDRoutesDeclareTheirPermissionAndValidateTheQuery(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, keyedIn(rrdPermissions))
	if len(declared) != rrdRouteCount || len(rrdPermissions) != rrdRouteCount {
		t.Fatalf("declared %d rrddata routes, tally %d, want %d", len(declared), len(rrdPermissions), rrdRouteCount)
	}
	for key, want := range rrdPermissions {
		e := declared[key]
		if e.Permissions.Check == nil || e.Permissions.Describe() != want || e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s declares %q, want a cluster-scoped %s", key, e.Permissions.Describe(), want)
		}
	}
	// decade is node-only and not in Proxmox's GUI; timeframe is required.
	for _, tt := range []struct {
		query string
		want  int
	}{
		{"?timeframe=week&cf=MAX", fiber.StatusNoContent},
		{"?timeframe=year", fiber.StatusNoContent},
		{"?timeframe=decade", fiber.StatusBadRequest},
		{"", fiber.StatusBadRequest},
		{"?timeframe=hour&cf=MIN", fiber.StatusBadRequest},
	} {
		cap := &capture{}
		e := declaredEndpoint(t, fiber.MethodGet, clusterScope+"/vms/:vm_id/rrddata")
		e.Handler = cap.handler()
		e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), e)
		target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID).Replace(e.Path)
		if status, env := send(t, app, httptest.NewRequest(http.MethodGet, target+tt.query, nil)); status != tt.want {
			t.Errorf("%q: status = %d (%q), want %d", tt.query, status, env.Message, tt.want)
		}
	}
}
