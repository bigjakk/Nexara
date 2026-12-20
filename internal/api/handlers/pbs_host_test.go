package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

func pbsPermissionsMirror(t *testing.T) apischema.Properties {
	t.Helper()
	return compiledMirror(t, apischema.Properties{
		"path": {Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(128)},
	})
}

// permissionsCalls are the requests the stand-in PBS saw for /access/permissions.
func permissionsCalls(h *pbsUPIDHarness) []string {
	h.capture.mu.Lock()
	defer h.capture.mu.Unlock()
	var out []string
	for _, call := range h.capture.calls {
		if strings.HasPrefix(call.Target, "/api2/json/access/permissions") {
			out = append(out, call.Target)
		}
	}
	return out
}

// The probe asks PBS once per distinct path of pbsTokenNeeds and answers "held"
// from the privileges PBS lists for the token: absent is missing, never
// assumed held.
func TestGetPBSPermissionsProbe(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.handler.SetReadTimeout(time.Nanosecond) // one read's budget does not bound the probe's 21 reads
	h.mount(http.MethodGet, "/permissions", pbsPermissionsMirror(t), h.handler.GetPBSPermissions)
	// One answer per path, in the order pbsTokenNeeds asks: PBS leaves out a
	// path on which the token holds nothing, and lists a privilege it holds
	// whether or not it propagates.
	h.answer(http.MethodGet, "/access/permissions",
		pbsData(`{"/system/status":{"Sys.Audit":true}}`),
		pbsData(`{}`),
		pbsData(`{"/system/services":{"Sys.Audit":false,"Sys.Modify":false}}`),
		pbsData(`{}`),
		pbsData(`{"/":{"Sys.Audit":true}}`),
		pbsData(`{}`),
		pbsData(`{}`),
		pbsData(`{}`),
		pbsData(`{}`),
		pbsData(`{}`),
	)

	status, body := h.call(t, http.MethodGet, "/permissions", "")
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}
	var got pbsProbe
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("probe: %v (%s)", err, body)
	}
	if !got.Reachable || !got.Authenticated || got.Version != "4.2.14" {
		t.Errorf("probe = %+v, want reachable, authenticated, 4.2.14", got)
	}
	held := map[string]string{}
	for _, need := range got.Needs {
		held[need.ID] = "null"
		if need.Held != nil {
			held[need.ID] = fmt.Sprint(*need.Held)
		}
	}
	want := map[string]string{
		"status": "true", "power": "false", "tasks": "false", "services": "true", "services-act": "false",
		"log": "false", "apt-read": "true", "apt-write": "false", "subscription": "false", "certificates": "false",
		"acme-domains": "false", "acme-domains-write": "false",
		"users": "false", "users-act": "false", "acl": "false", "acl-act": "false", "access": "false",
		"disks": "false", "disks-act": "false",
		"node-config": "false", "node-config-write": "false", "dns": "false", "dns-write": "false",
		"time-write": "false", "network": "false", "network-write": "false",
		"console": "false", "metrics": "true", "metrics-write": "false",
		"traffic": "true", "traffic-write": "false",
		"realms": "false", "realms-allocate": "false",
		"s3": "false", "s3-write": "false", "s3-buckets": "true", "s3-check": "false", "datastore-allocate": "false",
		"access-log": "false", "update-history": "true", "update-history-termlog": "false",
		"notifications": "false", "notifications-write": "false", "mount": "false",
		"remotes": "false", "remotes-write": "false", "encryption-keys": "false", "encryption-keys-write": "false",
	}
	if len(held) != len(want) {
		t.Errorf("held = %v, want %v", held, want)
	}
	for id, w := range want {
		if held[id] != w {
			t.Errorf("need %s held = %s, want %s", id, held[id], w)
		}
	}
	calls := permissionsCalls(h)
	if len(calls) != 20 {
		t.Fatalf("PBS was asked %d times for permissions, want one per distinct path (20): %v", len(calls), calls)
	}
	if !strings.Contains(calls[0], "path="+url.QueryEscape("/system/status")) {
		t.Errorf("the first ask is %q, want the status path", calls[0])
	}
}

// A token PBS does not accept answers authenticated:false without an error, and
// asks nothing more.
func TestGetPBSPermissionsProbeUnauthenticated(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/permissions", pbsPermissionsMirror(t), h.handler.GetPBSPermissions)
	h.answer(http.MethodGet, "/version", pbsRefusal(http.StatusUnauthorized, "authentication failed"))

	status, body := h.call(t, http.MethodGet, "/permissions", "")
	var got pbsProbe
	if err := json.Unmarshal([]byte(body), &got); status != http.StatusOK || err != nil {
		t.Fatalf("status %d: %s (%v)", status, body, err)
	}
	if !strings.Contains(body, `"needs":[]`) {
		t.Errorf("body = %s, want needs as an empty list: a null one crashed the page", body)
	}
	if !got.Reachable || got.Authenticated || got.Message == "" || got.Code != "token_refused" || len(got.Needs) != 0 {
		t.Errorf("probe = %+v, want reachable, not authenticated, a message coded token_refused, no needs", got)
	}
	if n := len(permissionsCalls(h)); n != 0 {
		t.Errorf("PBS was asked for permissions %d times after refusing the token", n)
	}
}

// With path the route answers PBS's map unchanged, and PBS's refusal is a 403
// in PBS's own words.
func TestGetPBSPermissionsForOnePath(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/permissions", pbsPermissionsMirror(t), h.handler.GetPBSPermissions)
	h.answer(http.MethodGet, "/access/permissions",
		pbsData(`{"/datastore/datastore01":{"Datastore.Audit":true}}`),
		pbsRefusal(http.StatusForbidden, "permission check failed."),
	)

	status, body := h.call(t, http.MethodGet, "/permissions?path="+url.QueryEscape("/datastore/datastore01"), "")
	if status != http.StatusOK || !jsonEqual(body, `{"/datastore/datastore01":{"Datastore.Audit":true}}`) {
		t.Fatalf("%d %s", status, body)
	}
	if calls := permissionsCalls(h); len(calls) != 1 || !strings.Contains(calls[0], "path=%2Fdatastore%2Fdatastore01") {
		t.Errorf("PBS was asked %v, want the one path", calls)
	}
	status, body = h.call(t, http.MethodGet, "/permissions?path=%2Fsystem", "")
	if status != http.StatusForbidden || !strings.Contains(body, "PBS refused: permission check failed.") {
		t.Errorf("a refusal = %d %s, want 403 with PBS's sentence", status, body)
	}
}

// A refused host read names PBS's sentence, then the privilege and path from
// the need; one the table does not know gets PBS's sentence alone; anything
// that is not a refusal is mapProxmoxError's.
func TestMapPBSHostError(t *testing.T) {
	t.Parallel()
	refused := fmt.Errorf("get PBS node status: %w: %s", proxmox.ErrForbidden, "permission check failed.")
	for _, tt := range []struct {
		name   string
		err    error
		needID string
		status int
		want   string
	}{
		{"a need", refused, "status", 403,
			"PBS refused: permission check failed. Nexara's token needs Sys.Audit on /system/status for "},
		{"no need", refused, "", 403, "PBS refused: permission check failed."},
		{"a refusal without a sentence", fmt.Errorf("x: %w", proxmox.ErrForbidden), "power", 403,
			"PBS refused. Nexara's token needs Sys.PowerManagement on /system/status"},
		{"not a refusal", proxmox.ErrNotFound, "status", 404, "Resource not found on Proxmox"},
		{"PBS refuses the request", fmt.Errorf("unlock: %w", &proxmox.APIError{StatusCode: 400, Message: "no such user 'alice@pbs'\n"}),
			"users-act", 400, "no such user 'alice@pbs'"},
		{"PBS fails", fmt.Errorf("x: %w", &proxmox.APIError{StatusCode: 500, Message: "disk full"}), "", 502, "disk full"},
		{"the transport fails", fmt.Errorf("x: %w", proxmox.ErrConnectionFailed), "", 502, "Failed to connect"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var fe *fiber.Error
			if !errors.As(mapPBSHostError(tt.err, tt.needID), &fe) {
				t.Fatalf("not a fiber error")
			}
			if fe.Code != tt.status || !strings.HasPrefix(fe.Message, tt.want) {
				t.Errorf("= %d %q, want %d starting %q", fe.Code, fe.Message, tt.status, tt.want)
			}
		})
	}
}

// A config write PBS refused keeps its classes: a stale digest is 409, another
// 4xx is 400 with PBS's sentence, a 5xx stays a gateway error.
func TestMapPBSConfigErrorClasses(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		err    error
		status int
	}{
		{"stale digest", &proxmox.APIError{StatusCode: 400, Message: "detected modified configuration - file changed by other user? Try again."}, 409},
		{"another refusal", &proxmox.APIError{StatusCode: 400, Message: "no such user 'alice@pbs'"}, 400},
		{"PBS fails", &proxmox.APIError{StatusCode: 503, Message: "busy"}, 502},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var fe *fiber.Error
			if !errors.As(mapPBSConfigError(tt.err), &fe) || fe.Code != tt.status {
				t.Errorf("= %v, want %d", fe, tt.status)
			}
		})
	}
}

// The storages that read the server are listed on the clusters whose storage the caller may view, and
// no other.
func TestListPBSPVEStoragesLeavesOutAClusterTheCallerMayNotView(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	seen, hidden := uuid.New(), uuid.New()
	h.engine = newGrantEngine("view:pbs", "view:storage@"+seen.String())
	h.mount(http.MethodGet, "/pve-storages", nil, h.handler.ListPBSPVEStorages)
	h.dbtx.allow("ListPVEStoragesOfPBSServer",
		db.ListPVEStoragesOfPBSServerRow{ClusterID: seen, ClusterName: "cluster01", Storage: "store01"},
		db.ListPVEStoragesOfPBSServerRow{ClusterID: hidden, ClusterName: "cluster02", Storage: "store02"})
	status, body := h.call(t, http.MethodGet, "/pve-storages", "")
	if want := `{"items":[{"cluster_id":"` + seen.String() + `","cluster":"cluster01","storage":"store01"}],"total":1}`; status != http.StatusOK || body != want {
		t.Errorf("status %d %s, want %s", status, body, want)
	}
}
