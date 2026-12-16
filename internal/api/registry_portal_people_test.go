package api

// portalPeopleRouteCount is how many endpoints registerPortalPeopleEndpoints declares.
const portalPeopleRouteCount = 6

// The people routes are scoped to the caller's own machine, and no path names a cluster.
var portalPeopleRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/portal/machines/:machine_id/users":                  "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/users":                 "a portal machine, gated by the caller's membership; names no cluster",
	"PUT /api/v1/portal/machines/:machine_id/users/:user_id":         "a portal machine, gated by the caller's membership; names no cluster",
	"DELETE /api/v1/portal/machines/:machine_id/users/:user_id":      "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/users/:user_id/resend": "a portal machine, gated by the caller's membership; names no cluster",
	"DELETE /api/v1/portal/machines/:machine_id/membership":          "a portal machine, gated by the caller's membership; names no cluster",
}
