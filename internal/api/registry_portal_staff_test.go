package api

// portalStaffRouteCount is how many endpoints registerPortalStaffEndpoints declares.
const portalStaffRouteCount = 10

// The guest routes are cluster Checks and need no entry; the list spans the install.
var portalStaffRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/portal-admin/machines": "Advisory: manage:portal over every cluster, filtered to the caller's clusters in the handler",
}
