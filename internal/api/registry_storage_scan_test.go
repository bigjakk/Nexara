package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// The scan routes: manage:storage, a node name the cluster holds checked by serve, and the
// two that take a password declared as POST bodies so it never reaches a URL.
func TestStorageScanRoutes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		method, kind, query, body string
		want                      int
	}{
		{http.MethodGet, "nfs", "?server=192.0.2.30", "", fiber.StatusNoContent},
		{http.MethodGet, "nfs", "", "", fiber.StatusBadRequest},
		{http.MethodGet, "lvm", "?node=pve-01", "", fiber.StatusNoContent},
		{http.MethodGet, "lvmthin", "?vg=vg_data", "", fiber.StatusNoContent},
		{http.MethodGet, "zfs", "", "", fiber.StatusNoContent},
		{http.MethodPost, "cifs", "", `{"server":"nas01","password":"x"}`, fiber.StatusNoContent},
		{http.MethodPost, "cifs", "?password=x", `{"server":"nas01"}`, fiber.StatusBadRequest},
	} {
		t.Run(tc.method+" "+tc.kind+tc.query+tc.body, func(t *testing.T) {
			t.Parallel()
			path := clusterScope + "/scan/" + tc.kind
			if e := declaredEndpoint(t, tc.method, path); e.Permissions.Describe() != "manage:storage" {
				t.Fatalf("declares %q, want manage:storage", e.Permissions.Describe())
			}
			app := newRegistryApp(t, noAuth(), probeStorageEndpoint(t, tc.method, path, &capture{}))
			target := storageRoute(path) + tc.query
			req := httptest.NewRequest(tc.method, target, nil)
			if tc.body != "" {
				req = jsonRequest(tc.method, target, tc.body)
			}
			if status, env := send(t, app, req); status != tc.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tc.want)
			}
		})
	}
}
