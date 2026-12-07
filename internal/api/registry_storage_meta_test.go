package api

import "testing"

// storageMetaRouteCount is how many endpoints registerStorageMetaEndpoints declares.
const storageMetaRouteCount = 3

// storageMetaPermissions is the permission each storage-meta route gates on.
var storageMetaPermissions = map[string]string{
	"GET /api/v1/clusters/:cluster_id/storage/:storage_id/rrddata":  "view:storage",
	"GET /api/v1/clusters/:cluster_id/storage/:storage_id/oci-tags": "manage:storage",
	"GET /api/v1/clusters/:cluster_id/storage/:storage_id/identity": "view:storage",
}

func TestStorageMetaRoutesDeclareTheirPermission(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, keyedIn(storageMetaPermissions))
	if len(declared) != storageMetaRouteCount || len(storageMetaPermissions) != storageMetaRouteCount {
		t.Fatalf("declared %d, tally %d, want %d", len(declared), len(storageMetaPermissions), storageMetaRouteCount)
	}
	for key, want := range storageMetaPermissions {
		e := declared[key]
		if e.Permissions.Check == nil || e.Permissions.Describe() != want || e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s declares %q, want a cluster-scoped %s", key, e.Permissions.Describe(), want)
		}
	}
}
