package api

// downloadRouteCount is how many endpoints registerDownloadEndpoints declares.
const downloadRouteCount = 1

// downloadRoutesOutsideTheClusterCheckShape lists the one route no cluster scopes.
var downloadRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/downloads/:ticket": "Public: " + downloadRedeemReason,
}
