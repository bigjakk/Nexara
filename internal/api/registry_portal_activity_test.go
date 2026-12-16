package api

// portalActivityRouteCount is how many endpoints registerPortalActivityEndpoints declares.
const portalActivityRouteCount = 3

// Every route here is gated on the portal permission of the machine in the path: no cluster is named.
var portalActivityRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/portal/machines/:machine_id/activity":  "a portal machine, gated by the caller's membership; names no cluster",
	"GET /api/v1/portal/machines/:machine_id/password":  "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/password": "a portal machine, gated by the caller's membership; names no cluster",
}
