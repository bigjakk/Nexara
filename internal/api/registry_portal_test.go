package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/portal"
)

// portalRouteCount is how many endpoints registerPortalEndpoints declares.
const portalRouteCount = 3

// portalRoutesOutsideTheClusterCheckShape is every route in this domain: a portal
// route is scoped to the caller's own machines, and no path here names a cluster.
var portalRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/portal/me":                   "the caller's own portal status; names no cluster",
	"GET /api/v1/portal/machines":             "the caller's own machines; names no cluster",
	"GET /api/v1/portal/machines/:machine_id": "a portal machine, gated by the caller's membership; names no cluster",
}

// TestGuard_PortalRoutesAreExactlyThePortalAndSelfServiceKinds: everything under
// /api/v1/portal/ is a Portal-kind or SelfService declaration, nothing under it is
// a route router.go adds, and the Portal kind is used nowhere else.
func TestGuard_PortalRoutesAreExactlyThePortalAndSelfServiceKinds(t *testing.T) {
	t.Parallel()
	s := sharedRouteStub(t)
	declared := map[string]bool{}
	var portalKind, selfService int
	for _, e := range s.registry.Endpoints() {
		key := e.Method + " " + e.Path
		under := strings.HasPrefix(e.Path, pathPrefix+"portal/")
		declared[key] = true
		// A route that names a machine in its path must be gated on membership of it:
		// SelfService there would be an IDOR the reviewed list could wave through.
		if slices.Contains(pathParamNames(e.Path), portalMachineParam) && e.Permissions.Portal == "" {
			t.Errorf("%s names :machine_id but is %s, not the Portal kind", key, e.Permissions.Describe())
		}
		switch {
		case e.Permissions.Portal != "":
			portalKind++
			if !under {
				t.Errorf("%s declares the Portal kind outside /api/v1/portal/", key)
			}
		case under && e.Permissions.SelfService != "":
			selfService++
		case under:
			t.Errorf("%s is under /api/v1/portal/ and is neither Portal nor SelfService: %s", key, e.Permissions.Describe())
		}
	}
	for _, r := range s.app.GetRoutes(true) {
		key := r.Method + " " + r.Path
		if r.Method != "USE" && strings.HasPrefix(r.Path, pathPrefix+"portal/") && !declared[key] {
			t.Errorf("%s is mounted under /api/v1/portal/ without a registry declaration", key)
		}
	}
	if portalKind == 0 || selfService == 0 {
		t.Errorf("saw %d Portal and %d SelfService routes, so this guard checked nothing", portalKind, selfService)
	}
}

// TestGuard_PortalDeclarationsNameAPortalPermission holds validatePortal's rule on the
// live registry, so a declaration that slipped past it cannot mount a gate that admits nobody.
func TestGuard_PortalDeclarationsNameAPortalPermission(t *testing.T) {
	t.Parallel()
	var seen int
	for _, e := range sharedRouteStub(t).registry.Endpoints() {
		if e.Permissions.Portal == "" {
			continue
		}
		seen++
		if !portal.Known(portal.Permission(e.Permissions.Portal)) {
			t.Errorf("%s %s declares Portal %q, which is not in the portal vocabulary", e.Method, e.Path, e.Permissions.Portal)
		}
	}
	if seen == 0 {
		t.Error("no Portal declaration seen, so this guard checked nothing")
	}
}
