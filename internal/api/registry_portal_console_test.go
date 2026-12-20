package api

// portalConsoleRouteCount is how many endpoints registerPortalConsoleEndpoints declares.
const portalConsoleRouteCount = 2

// portalConsoleRoutesOutsideTheClusterCheckShape is the portal console route: scoped to
// the caller's own machine, and its path names no cluster.
var portalConsoleRoutesOutsideTheClusterCheckShape = map[string]string{
	"POST /api/v1/portal/machines/:machine_id/console-token": "a portal machine's console, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/ws-token":                           "the caller's own portal socket token; names no cluster",
}
