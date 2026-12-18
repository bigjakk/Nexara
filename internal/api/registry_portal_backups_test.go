package api

import (
	"slices"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// portalBackupRouteCount is how many endpoints registerPortalBackupEndpoints declares.
const portalBackupRouteCount = 2

// The PUT holds three cluster Checks at once (AllOf): a restore overwrites a machine.
var portalBackupRoutesOutsideTheClusterCheckShape = map[string]string{
	"PUT /api/v1/clusters/:cluster_id/portal/backup-storages": "AllOf manage:portal + manage:backup + delete:vm, each at the path's cluster",
}

// Choosing what a restore overwrites needs all three grants: dropping one fails here, not only the doc table.
func TestPortalBackupStoragesPutNeedsAllThreeGrants(t *testing.T) {
	t.Parallel()
	e := declaredEndpoint(t, fiber.MethodPut, portalBackupStoragesPath)
	got := make([]string, 0, len(e.Permissions.AllOf))
	for _, c := range e.Permissions.AllOf {
		got = append(got, c.String())
	}
	if !slices.Equal(got, []string{"manage:portal", "manage:backup", "delete:vm"}) {
		t.Errorf("the route needs %v, want manage:portal, manage:backup and delete:vm", got)
	}
}
