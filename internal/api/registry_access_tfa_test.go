package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The second-factor routes over the real declarations and handlers. Proxmox's own
// listing is the shape (TFA.pm): a TOTP entry carries no `enable` (default 1), and
// a stand-in key proves nothing past the five schema fields is passed on.
const accessTFASecret = "PROBE-TFA-SECRET-NOT-REAL"

const accessTFAListJSON = `{"data":[
	{"userid":"root@pam","entries":[
		{"id":"t1","type":"totp","description":"phone","created":1700000000,"secret":"` + accessTFASecret + `"},
		{"id":"w1","type":"webauthn","description":"key","created":1700000001,"enable":0},
		{"id":"r1","type":"recovery","description":"","created":1700000002,"enable":1},
		{"id":"u1","type":"u2f","description":"old","created":1700000003},
		{"id":"y1","type":"yubico","description":"","created":1700000004}],
	 "totp-locked":1,"tfa-locked-until":1767225600},
	{"userid":"alice@pve","entries":[]}]}`

func TestAccessTFAReads(t *testing.T) {
	t.Parallel()
	app := newAccessReadApp(t, map[string]string{
		"/api2/json/access/tfa":                  accessTFAListJSON,
		"/api2/json/access/tfa/root@pam/w1":      `{"data":{"id":"w1","type":"webauthn","description":"key","created":1700000001,"enable":0,"keys":"` + accessTFASecret + `"}}`,
		"/api2/json/access/users/alice@pve/tfa":  `{"data":{"realm":"oath","user":["totp","recovery"]}}`,
		"/api2/json/access/users/nexara@pve/tfa": `{"data":{}}`,
	}, func(h *handlers.AccessHandler) []realRoute {
		return []realRoute{
			{fiber.MethodGet, accessScope + "/tfa", h.ListTFA},
			{fiber.MethodGet, accessScope + "/tfa/:userid/:id", h.GetTFAEntry},
			{fiber.MethodGet, accessScope + "/users/:userid/tfa", h.GetUserTFATypes},
		}
	})

	tests := []struct {
		name, target, user, want string
	}{
		{"every entry type, enable defaulting to true, locks kept", accessScope + "/tfa", "",
			`{"items":[{"userid":"alice@pve","entries":[],"totp-locked":false,"tfa-locked-until":0},` +
				`{"userid":"root@pam","entries":[` +
				`{"id":"t1","type":"totp","description":"phone","created":1700000000,"enable":true},` +
				`{"id":"w1","type":"webauthn","description":"key","created":1700000001,"enable":false},` +
				`{"id":"r1","type":"recovery","description":"","created":1700000002,"enable":true},` +
				`{"id":"u1","type":"u2f","description":"old","created":1700000003,"enable":true},` +
				`{"id":"y1","type":"yubico","description":"","created":1700000004,"enable":true}],` +
				`"totp-locked":true,"tfa-locked-until":1767225600}],"total":2}`},
		{"one entry", accessScope + "/tfa/:userid/w1", "root%40pam",
			`{"id":"w1","type":"webauthn","description":"key","created":1700000001,"enable":false}`},
		{"the types array of multiple=1", accessScope + "/users/:userid/tfa", "alice%40pve",
			`{"realm":"oath","types":["totp","recovery"]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := strings.Replace(accessRoute(tt.target), testAccessUserID, tt.user, 1)
			status, body := getAccessRead(t, app, target)
			if status != fiber.StatusOK || body != tt.want {
				t.Errorf("status %d, body\n%s\nwant\n%s", status, body, tt.want)
			}
			if strings.Contains(body, accessTFASecret) {
				t.Errorf("a Proxmox-side secret reached the body: %s", body)
			}
		})
	}
}

// Unlock answers Proxmox's boolean, is audited with it, and a refusal by Proxmox
// leaves no audit row.
func TestAccessUnlockTFA(t *testing.T) {
	t.Parallel()
	const alice = "alice@pve"
	unlock := "/api2/json/access/users/" + alice + "/unlock-tfa"
	tests := []struct {
		name      string
		pveStatus int
		pveBody   string
		// userBody/userStatus: the follow-up read of the PVE user.
		userBody   string
		userStatus int
		want       auditWant
	}{
		{
			name: "a locked user", pveBody: `{"data":1}`,
			want: auditWant{
				status: fiber.StatusOK, body: []string{`"was_locked":true`}, method: http.MethodPut, path: unlock,
				audit: auditRow("pve_user", alice, "tfa_unlocked", `{"userid":"alice@pve","was_locked":true}`),
			},
		},
		{
			name: "a user that was not locked", pveBody: `{"data":0}`,
			want: auditWant{
				status: fiber.StatusOK, body: []string{`"was_locked":false`}, method: http.MethodPut, path: unlock,
				audit: auditRow("pve_user", alice, "tfa_unlocked", `{"userid":"alice@pve","was_locked":false}`),
			},
		},
		{
			// proxmox-tfa answers "no such user" for a user with no TFA entry.
			name: "no TFA entry, user exists", pveStatus: http.StatusInternalServerError,
			pveBody: `{"data":null,"message":"no such user\n"}`, userBody: `{"data":{"enable":1}}`,
			want: auditWant{
				status: fiber.StatusOK, body: []string{`"was_locked":false`}, method: http.MethodPut, path: unlock,
				after: "/api2/json/access/users/" + alice,
				audit: auditRow("pve_user", alice, "tfa_unlocked", `{"userid":"alice@pve","was_locked":false}`),
			},
		},
		{
			name: "no TFA entry, no such PVE user", pveStatus: http.StatusInternalServerError,
			pveBody: `{"data":null,"message":"no such user\n"}`, userStatus: http.StatusInternalServerError,
			userBody: `{"data":null,"message":"no such user ('alice@pve')\n"}`,
			want: auditWant{status: fiber.StatusNotFound, method: http.MethodPut, path: unlock,
				after: "/api2/json/access/users/" + alice},
		},
		{
			name: "Proxmox refuses", pveStatus: http.StatusForbidden,
			pveBody: `{"data":null,"message":"Permission check failed (permission denied)"}`,
			want:    auditWant{status: fiber.StatusForbidden, method: http.MethodPut, path: unlock},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, pve, store := newAccessApp(t, manageAccess, func(h *handlers.AccessHandler) []realRoute {
				return []realRoute{{fiber.MethodPut, accessScope + "/users/:userid/unlock-tfa", h.UnlockUserTFA}}
			})
			if tt.pveStatus != 0 {
				pve.refuse(tt.want.path, tt.pveStatus, tt.pveBody)
			} else {
				pve.reply(tt.want.path, tt.pveBody)
			}
			if tt.userBody != "" {
				user := "GET /api2/json/access/users/" + alice
				if tt.userStatus != 0 {
					pve.refuse(user, tt.userStatus, tt.userBody)
				} else {
					pve.reply(user, tt.userBody)
				}
			}
			req := jsonRequest(http.MethodPut, strings.Replace(accessRoute(accessScope+"/users/:userid/unlock-tfa"), testAccessUserID, "alice%40pve", 1), "")
			req.Header.Set("X-Test-User", "yes")
			requireAudited(t, app, pve, store, req, tt.want)
		})
	}
}
