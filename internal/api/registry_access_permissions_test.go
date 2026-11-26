package api

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// TestAccessPermissionsOfAnID: a user's or a token's permissions, as Proxmox's
// Permissions window asks for them, reach Proxmox with userid and path; without
// them the route stays the probe of Nexara's own credential, and a relative path
// is refused before anything is sent.
func TestAccessPermissionsOfAnID(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, query string
		status      int
		sent        url.Values // nil: nothing reaches Proxmox
	}{
		{"a token on one path", "?userid=alice%40pve%21token01&path=%2Fvms", fiber.StatusOK,
			url.Values{"userid": {"alice@pve!token01"}, "path": {"/vms"}}},
		{"Nexara's own credential", "", fiber.StatusOK, url.Values{}},
		{"a relative path", "?path=vms", fiber.StatusBadRequest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app, pve, _ := newAccessApp(t, grantsOf("view:"+handlers.AccessResource), func(h *handlers.AccessHandler) []realRoute {
				return []realRoute{{fiber.MethodGet, accessScope + "/permissions", h.GetPermissions}}
			})
			pve.reply("/api2/json/access/permissions", `{"data":{"/vms":{"VM.Audit":1}}}`)
			status, body := getAccessRead(t, app, accessRoute(accessScope+"/permissions")+tc.query)
			if status != tc.status {
				t.Fatalf("status = %d (%s), want %d", status, body, tc.status)
			}
			reqs := pve.requests()
			if tc.sent == nil {
				if len(reqs) != 0 {
					t.Fatalf("Proxmox was asked %+v, want nothing", reqs)
				}
				return
			}
			if len(reqs) != 1 || reqs[0].path != "/api2/json/access/permissions" {
				t.Fatalf("Proxmox was asked %+v, want one permissions read", reqs)
			}
			got, err := url.ParseQuery(reqs[0].query)
			if err != nil || !reflect.DeepEqual(got, tc.sent) || !strings.Contains(body, "VM.Audit") {
				t.Errorf("Proxmox got the query %q (%v), want %v; the caller got %s", reqs[0].query, err, tc.sent, body)
			}
		})
	}
}
