package api

// supportRouteCount is how many endpoints registerSupportEndpoints declares.
const supportRouteCount = 3

// supportRoutesOutsideTheClusterCheckShape records why none of the routes is a cluster's.
var supportRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/support/logs": "the log files are the install's, not one cluster's",
	"GET /api/v1/support/bundle": "AllOf, install-wide: a bundle holds every cluster's tasks, nodes and connections, " +
		"so it needs each permission that shows them",
	"POST /api/v1/support/bundle": "AllOf, as the GET: it mints the ticket for the same bundle",
}
