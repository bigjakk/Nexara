package api

import (
	"slices"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// portalBackupRouteCount is how many endpoints registerPortalBackupEndpoints declares.
const portalBackupRouteCount = 2

// portalBackupListRouteCount is how many endpoints registerPortalBackupListEndpoint declares.
const portalBackupListRouteCount = 1

// portalBackupMadeRouteCount is how many endpoints registerPortalBackupMadeEndpoints declares.
const portalBackupMadeRouteCount = 4

// portalRestoreRouteCount is how many endpoints registerPortalRestoreEndpoints declares.
const portalRestoreRouteCount = 2

// The PUT holds four cluster Checks at once (AllOf): a restore overwrites a machine of either kind.
var portalBackupRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/clusters/:cluster_id/portal/backup-storages":             "AllOf manage:portal + view:storage (it shows the storage names), each at the path's cluster",
	"PUT /api/v1/clusters/:cluster_id/portal/backup-storages":             "AllOf manage:portal + manage:backup + delete:vm + delete:container, each at the path's cluster",
	"GET /api/v1/portal/machines/:machine_id/backups":                     "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/backups/:backup_id/check":   "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/backups/:backup_id/restore": "a portal machine, gated by the caller's membership; names no cluster",
	"POST /api/v1/portal/machines/:machine_id/backups":                    "a portal machine, gated by the caller's membership; names no cluster",
	"DELETE /api/v1/portal/machines/:machine_id/backups/:backup_id":       "a portal machine, gated by the caller's membership; names no cluster",
	"GET /api/v1/portal/machines/:machine_id/backup-schedule":             "a portal machine, gated by the caller's membership; names no cluster",
	"PUT /api/v1/portal/machines/:machine_id/backup-schedule":             "a portal machine, gated by the caller's membership; names no cluster",
}

// Choosing what a restore overwrites needs every grant: dropping one fails here, not only the doc table.
func TestPortalBackupStoragesPutNeedsEveryGrant(t *testing.T) {
	t.Parallel()
	e := declaredEndpoint(t, fiber.MethodPut, portalBackupStoragesPath)
	got := make([]string, 0, len(e.Permissions.AllOf))
	for _, c := range e.Permissions.AllOf {
		got = append(got, c.String())
	}
	if !slices.Equal(got, []string{"manage:portal", "manage:backup", "delete:vm", "delete:container"}) {
		t.Errorf("the route needs %v, want manage:portal, manage:backup, delete:vm and delete:container", got)
	}
}
