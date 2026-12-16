package api

// portalSnapshotRouteCount is how many endpoints registerPortalSnapshotEndpoints declares.
const portalSnapshotRouteCount = 4

// Every snapshot route is gated on the portal permission of the machine in the path: no cluster is named.
var portalSnapshotRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/portal/machines/:machine_id/snapshots":                 "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/snapshots":                "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/snapshots/:name/rollback": "a portal machine, gated by the caller's membership; names no cluster",
	"DELETE /api/v1/portal/machines/:machine_id/snapshots/:name":        "a portal machine, gated by the caller's membership; names no cluster",
}
