package api

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// Every route under /pbs-servers/:pbs_id acts on a server whose row decides its
// scope, so each is Deferred to requirePBSPerm. The guard here holds all of them
// to that shape, the one the backup tally holds its routes to by name, so the
// PBS area registrars (registry_pbs_{content,sync,jobs,datastore}.go) keep a
// route count each and nothing per route.

// pbsContentRouteCount is how many endpoints registerPBSContentEndpoints declares.
const pbsContentRouteCount = 12

// pbsSyncRouteCount is how many endpoints registerPBSSyncEndpoints declares.
const pbsSyncRouteCount = 10

// pbsJobRouteCount is how many endpoints registerPBSJobEndpoints declares.
const pbsJobRouteCount = 9

// pbsDatastoreRouteCount is how many endpoints registerPBSDatastoreEndpoints declares.
const pbsDatastoreRouteCount = 3

// pbsHostRouteCount is how many endpoints registerPBSHostEndpoints declares.
const pbsHostRouteCount = 2

// pbsCertificateRouteCount is how many endpoints registerPBSCertificateEndpoints declares.
const pbsCertificateRouteCount = 22

// pbsAccessRouteCount is how many endpoints registerPBSAccessEndpoints declares.
const pbsAccessRouteCount = 20

// pbsDiskRouteCount is how many endpoints registerPBSDiskEndpoints declares.
const pbsDiskRouteCount = 10

// pbsSystemRouteCount is how many endpoints registerPBSSystemEndpoints declares.
const pbsSystemRouteCount = 8

// pbsNetworkRouteCount is how many endpoints registerPBSNetworkEndpoints declares.
const pbsNetworkRouteCount = 7

// pbsDatastoreAdminRouteCount is how many endpoints registerPBSDatastoreAdminEndpoints declares (mount and unmount included).
const pbsDatastoreAdminRouteCount = 8

// pbsS3RouteCount is how many endpoints registerPBSS3Endpoints declares.
const pbsS3RouteCount = 8

// pbsRemoteRouteCount is how many endpoints registerPBSRemoteEndpoints declares.
const pbsRemoteRouteCount = 4

// pbsEncryptionKeyRouteCount is how many endpoints registerPBSEncryptionKeyEndpoints declares.
const pbsEncryptionKeyRouteCount = 4

// pbsShellRouteCount is how many endpoints registerPBSShellEndpoints declares.
const pbsShellRouteCount = 1

// pbsStatusRouteCount is how many endpoints registerPBSStatusEndpoints declares.
const pbsStatusRouteCount = 9

// pbsAdminRouteCount is how many endpoints registerPBSAdminEndpoints declares.
const pbsAdminRouteCount = 12

// pbsMetricRouteCount is how many endpoints registerPBSMetricEndpoints declares.
const pbsMetricRouteCount = 15

// pbsRealmRouteCount is how many endpoints registerPBSRealmEndpoints declares.
const pbsRealmRouteCount = 21

// pbsLogRouteCount is how many endpoints registerPBSLogEndpoints declares.
const pbsLogRouteCount = 6

// pbsNotifyRouteCount is how many endpoints registerPBSNotifyEndpoints declares.
const pbsNotifyRouteCount = 19

// backupRoutesMovedToPBSAreas is how many of the backup tally's routes
// (backupRouteCount) a PBS area registrar declares now: the datastore config read.
const backupRoutesMovedToPBSAreas = 1

// pbsServerRoutesExempt are the routes under /pbs-servers/:pbs_id that are not
// the server's own actions, with why.
var pbsServerRoutesExempt = map[string]string{
	"GET " + pbsBackupScope + "/history": "a History route (registry_pbs_history.go): a Check on global " +
		"view:audit, view:pbs and view:backup",
}

// pbsAreaRoutesOutsideTheClusterCheckShape is the PBS area registrars' part of
// routesOutsideTheClusterCheckShape, built from their declarations, because the
// guard below holds each to what a reason written here would say. Only routes
// under /pbs-servers/:pbs_id are taken, and none the backup tally lists already.
var pbsAreaRoutesOutsideTheClusterCheckShape = func() map[string]string {
	reg := NewRegistry()
	h := &handlers.BackupHandler{}
	registerPBSContentEndpoints(reg, h)
	registerPBSSyncEndpoints(reg, h)
	registerPBSJobEndpoints(reg, h)
	registerPBSDatastoreEndpoints(reg, h)
	registerPBSHostEndpoints(reg, h)
	registerPBSCertificateEndpoints(reg, h)
	registerPBSAccessEndpoints(reg, h)
	registerPBSDiskEndpoints(reg, h)
	registerPBSSystemEndpoints(reg, h)
	registerPBSNetworkEndpoints(reg, h)
	registerPBSShellEndpoints(reg, h)
	registerPBSS3Endpoints(reg, h)
	registerPBSRemoteEndpoints(reg, h)
	registerPBSEncryptionKeyEndpoints(reg, h)
	registerPBSDatastoreAdminEndpoints(reg, h)
	registerPBSStatusEndpoints(reg, h)
	registerPBSAdminEndpoints(reg, h)
	registerPBSMetricEndpoints(reg, h)
	registerPBSRealmEndpoints(reg, h)
	registerPBSLogEndpoints(reg, h)
	registerPBSNotifyEndpoints(reg, h)
	out := map[string]string{}
	for _, e := range reg.Endpoints() {
		key := e.Method + " " + e.Path
		if _, listed := backupRoutesOutsideTheClusterCheckShape[key]; listed || !strings.HasPrefix(e.Path, pbsBackupScope+"/") {
			continue
		}
		out[key] = "Deferred: requirePBSPerm (requirePBSHostPerm for a host route) loads the PBS server row and " +
			"gates on its cluster, or instance-wide when the server is standalone " +
			"(TestGuard_PBSServerRoutesGateThroughRequirePBSPerm)"
	}
	return out
}()

// TestGuard_PBSServerRoutesGateThroughRequirePBSPerm: Deferred, with a reason
// naming requirePBSPerm and "standalone", which the handler keeps by reaching
// requirePBSPerm with only the actions the Description names (Deferred renders
// as a bare word); and every path parameter but upid (validatePBSTaskUPID's, in
// the client) refusing a dot segment, which a normalising proxy resolves.
func TestGuard_PBSServerRoutesGateThroughRequirePBSPerm(t *testing.T) {
	t.Parallel()
	graph := buildCallGraph(t)
	routes := declaredEndpointsWhere(t, underPath(pbsBackupScope+"/"))
	for key := range pbsServerRoutesExempt {
		if _, ok := routes[key]; !ok {
			t.Errorf("pbsServerRoutesExempt lists %s, which is not declared: drop the entry", key)
		}
		delete(routes, key)
	}
	// The 23 backup routes under the scope before the PBS area registrars, and
	// the namespace list: fewer means the walk is not seeing the registry.
	if len(routes) < 24 {
		t.Fatalf("the guard sees %d routes under %s, want at least 24", len(routes), pbsBackupScope)
	}

	// A route's gate is named by its Deferred reason: requirePBSHostPerm for a
	// host route (resource pbs), requirePBSPerm for the backup routes.
	backupPermission := regexp.MustCompile(`\b(view|manage|delete|execute):backup\b`)
	hostPermission := regexp.MustCompile(`\b(view|manage|delete|console):pbs\b`)
	// The second permission of an AllOf route, on a resource other than pbs.
	secondPermission := regexp.MustCompile(`\b(manage|delete):(access|certificate)\b`)
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		e := routes[key]
		if e.Permissions.Deferred == "" {
			t.Errorf("%s declares %q, want Deferred: requirePBSPerm reads the scope from the server's row",
				key, e.Permissions.Describe())
			continue
		}
		gate, permission := "requirePBSPerm", backupPermission
		if strings.Contains(e.Permissions.Deferred, "requirePBSHostPerm") {
			gate, permission = "requirePBSHostPerm", hostPermission
		}
		for _, phrase := range []string{gate, "standalone"} {
			if !strings.Contains(e.Permissions.Deferred, phrase) {
				t.Errorf("%s: the Deferred reason does not name %q: %q", key, phrase, e.Permissions.Deferred)
			}
		}
		described := map[string]bool{}
		for _, m := range permission.FindAllStringSubmatch(e.Description, -1) {
			described[m[1]] = true
		}
		if len(described) == 0 {
			t.Errorf("%s: the Description names no %s permission, so the docs tell an operator building "+
				"a role nothing: %q", key, permission, e.Description)
		}
		// The second gate's action counts as described when the Description names it.
		for _, m := range secondPermission.FindAllStringSubmatch(e.Description, -1) {
			described[m[1]] = true
		}
		// A host route that asks delete:backup beyond its own gate (a create that
		// reuses a datastore) names the action by it.
		if gate == "requirePBSHostPerm" && strings.Contains(e.Description, "delete:backup") {
			described["delete"] = true
		}
		handler := routeHandlerKey(e.Handler)
		if !reachesFunc(graph, handler, "BackupHandler."+gate) {
			t.Errorf("%s: %s never reaches %s, which its Deferred reason promises", key, handler, gate)
		}
		actions := graph.literalActionsFor(handler)
		if len(actions) == 0 {
			t.Errorf("%s: %s passes no action literal to %s, so its permission cannot be checked "+
				"against its Description", key, handler, gate)
		}
		for action := range actions {
			if !described[action] {
				t.Errorf("%s: %s gates on %q, which its Description does not name", key, handler, action)
			}
		}
		// An AllOf route names its second permission in the Description and
		// reaches requirePBSScopePerm for it, on the scope the first gate returned.
		second := secondPermission.MatchString(e.Description) ||
			(gate == "requirePBSHostPerm" && backupPermission.MatchString(e.Description))
		if reached := reachesFunc(graph, handler, "requirePBSScopePerm"); second != reached {
			t.Errorf("%s: its Description names a second permission = %v, but its handler reaches "+
				"requirePBSScopePerm = %v", key, second, reached)
		}
		for _, name := range pathParamNames(e.Path) {
			if name == "upid" {
				continue
			}
			props := apischema.Properties{name: e.Parameters[name]}
			if err := props.Compile(); err != nil {
				t.Fatalf("%s: parameter %s does not compile: %v", key, name, err)
			}
			for _, dots := range []string{".", ".."} {
				if _, err := props.Validate(map[string]any{name: dots}); err == nil {
					t.Errorf("%s: path parameter %s accepts %q", key, name, dots)
				}
			}
		}
	}
}

// reachesFunc reports whether fn calls target, itself or through the helpers it
// calls, in the handlers call graph (buildCallGraph).
func reachesFunc(g *callGraph, fn, target string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(key string) bool {
		if seen[key] {
			return false
		}
		seen[key] = true
		for callee := range g.calls[key] {
			if callee == target || walk(callee) {
				return true
			}
		}
		return false
	}
	return walk(fn)
}
