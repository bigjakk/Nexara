package api

// portalAdminRouteCount and passwordSetupRouteCount are how many endpoints
// registerPortalAdminEndpoints and registerPasswordSetupEndpoints declare.
const (
	portalAdminRouteCount   = 4
	passwordSetupRouteCount = 5
)

// portalAdminRoutesOutsideTheClusterCheckShape is every route of both domains: the
// settings are instance-wide, and the set-password routes are public.
var portalAdminRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/portal-admin/settings":              "instance-wide settings: manage:portal at the global scope, no cluster",
	"PUT /api/v1/portal-admin/settings":              "instance-wide settings: manage:portal at the global scope, no cluster",
	"POST /api/v1/portal-admin/settings/test-mail":   "instance-wide settings: manage:portal at the global scope, no cluster",
	"POST /api/v1/portal-admin/settings/test-notice": "instance-wide settings: manage:portal at the global scope, no cluster",
	"POST /api/v1/auth/password-setup/check":         "Public: the single-use link's token in the body is the credential",
	"POST /api/v1/auth/password-setup":               "Public: the single-use link's token in the body is the credential",
	"POST /api/v1/auth/password-reset/check":         "Public: the single-use link's token in the body is the credential",
	"POST /api/v1/auth/password-reset":               "Public: the single-use link's token in the body is the credential",
	"POST /api/v1/auth/password-reset/request":       "Public: the answer is the same for every address",
}
