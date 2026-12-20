package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

const jobsRoute = accessScope + "/realm-sync-jobs"

// The realm sync job routes through their real declarations over the stand-in
// Proxmox, whose token user is nexara@pve: what reaches Proxmox, the audit row,
// and the guard an enabled job is held to (realm "p.e" is a realm whose "." matches
// the "v" of nexara@pve, as Proxmox's own regex does).
func TestAccessRealmSyncJobs(t *testing.T) {
	t.Parallel()
	const stored = `{"data":{"type":"realm-sync","realm":"realm01","schedule":"daily","scope":"users","comment":"c","enabled":0}}`
	const storedOwn = `{"data":{"type":"realm-sync","realm":"p.e","schedule":"daily","scope":"users","enabled":0}}`
	// A job written elsewhere may name no scope: the realm's defaults decide it when it runs.
	const storedRootPam = `{"data":{"type":"realm-sync","realm":"p.m","schedule":"daily","enabled":0}}`
	const storedNoScope = `{"data":{"type":"realm-sync","realm":"realm01","schedule":"daily","enabled":0}}`
	for _, tc := range []struct {
		name         string
		method       string
		job          string // the job id in the path; "" is the collection
		query, body  string
		read         string // what Proxmox answers for the job's read
		wantStatus   int
		wantForm     url.Values // what Proxmox received; nil: nothing was written
		wantAction   string
		wantInDetail string
		userGroups   string // the token user's read
	}{
		{name: "create", method: "POST", body: `{"job_id":"job01","realm":"realm01","schedule":"daily","scope":"both","remove-vanished":"none"}`,
			wantStatus: 201, wantForm: url.Values{"realm": {"realm01"}, "schedule": {"daily"}, "scope": {"both"}, "remove-vanished": {"none"}},
			wantAction: "created", wantInDetail: `"realm":"realm01"`},
		{name: "an enabled job for the token user's realm is refused", method: "POST",
			body:       `{"job_id":"job01","realm":"p.e","schedule":"daily","scope":"users"}`,
			wantStatus: fiber.StatusConflict},
		{name: "an enabled job whose realm matches root@pam is refused", method: "POST",
			body:       `{"job_id":"job01","realm":"p.m","schedule":"daily","scope":"users"}`,
			wantStatus: fiber.StatusConflict},
		{name: "forced, it is created", method: "POST", query: "?force=true",
			body:       `{"job_id":"job01","realm":"p.e","schedule":"daily","scope":"users"}`,
			wantStatus: 201, wantForm: url.Values{"realm": {"p.e"}, "schedule": {"daily"}, "scope": {"users"}},
			wantAction: "created", wantInDetail: `"forced":true`},
		{name: "a disabled job for it is not held to the guard", method: "POST",
			body:       `{"job_id":"job01","realm":"p.e","schedule":"daily","scope":"users","enabled":false}`,
			wantStatus: 201, wantForm: url.Values{"realm": {"p.e"}, "schedule": {"daily"}, "scope": {"users"}, "enabled": {"0"}},
			wantAction: "created"},
		{name: "an edit clears with delete", method: "PUT", job: "job01", read: stored,
			body: `{"schedule":"weekly","delete":["comment"]}`, wantStatus: 200,
			wantForm:   url.Values{"schedule": {"weekly"}, "delete": {"comment"}},
			wantAction: "updated", wantInDetail: `"cleared":["comment"]`},
		{name: "a key both sent and cleared is refused", method: "PUT", job: "job01", read: stored,
			body: `{"comment":"x","delete":["comment"]}`, wantStatus: 400},
		{name: "enabling a job of the token user's realm is refused", method: "PUT", job: "job01", read: storedOwn,
			body: `{"enabled":true}`, wantStatus: fiber.StatusConflict},
		{name: "enabling a job that matches root@pam with no scope is refused", method: "PUT", job: "job01", read: storedRootPam,
			body: `{"enabled":true}`, wantStatus: fiber.StatusConflict},
		{name: "enabling a job with no scope, the token user in one of the realm's groups, is refused", method: "PUT", job: "job01",
			read: storedNoScope, body: `{"enabled":true}`, userGroups: `{"data":{"groups":["ops-realm01"]}}`, wantStatus: fiber.StatusConflict},
		{name: "remove", method: "DELETE", job: "job01", wantStatus: 204, wantForm: url.Values{}, wantAction: "deleted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app, pve, store := newAccessApp(t, grantsOf("view:"+handlers.AccessResource, "manage:"+handlers.AccessResource),
				func(h *handlers.AccessHandler) []realRoute {
					return []realRoute{
						{fiber.MethodPost, jobsRoute, h.CreateRealmSyncJob},
						{fiber.MethodPut, jobsRoute + "/:job_id", h.UpdateRealmSyncJob},
						{fiber.MethodDelete, jobsRoute + "/:job_id", h.DeleteRealmSyncJob},
					}
				})
			if tc.userGroups != "" {
				pve.reply("GET /api2/json/access/users/nexara@pve", tc.userGroups)
			}
			pve.reply("GET /api2/json/access/domains", `{"data":[{"realm":"pam","type":"pam"},{"realm":"pve","type":"pve"},{"realm":"realm01","type":"ldap"},{"realm":"real.m01","type":"ldap"}]}`)
			pve.reply("GET /api2/json/access/groups", `{"data":[{"groupid":"devs-realm01"},{"groupid":"ops-real.m01"}]}`)
			if tc.read != "" {
				pve.reply("GET /api2/json/cluster/jobs/realm-sync/job01", tc.read)
			}
			target := accessRoute(jobsRoute)
			if tc.job != "" {
				target += "/" + tc.job
			}
			req := jsonRequest(tc.method, target+tc.query, tc.body)
			req.Header.Set("X-Test-User", "yes")
			status, raw := sendBody(t, app, req)
			if status != tc.wantStatus {
				t.Fatalf("status = %d (%s), want %d", status, clipForFailure(string(raw), 300), tc.wantStatus)
			}
			var written *accessUpdatePVERequest
			for _, r := range pve.requests() {
				if r.method != http.MethodGet {
					r := r
					written = &r
				}
			}
			switch {
			case tc.wantForm == nil && written != nil:
				t.Fatalf("a refused request reached Proxmox: %s %s %v", written.method, written.path, written.form)
			case tc.wantForm != nil && (written == nil || !sameForm(written.form, tc.wantForm)):
				t.Fatalf("Proxmox received %+v, want %v", written, tc.wantForm)
			}
			if tc.wantAction == "" {
				if rows := store.auditRows(); len(rows) != 0 {
					t.Fatalf("the request wrote %d audit rows, want none", len(rows))
				}
				return
			}
			row := oneAccessAuditRow(t, store.auditRows())
			if row.resourceType != "pve_realm_sync_job" || row.resourceID != "job01" || row.action != tc.wantAction ||
				!strings.Contains(row.details, tc.wantInDetail) {
				t.Errorf("audit row = %+v, want pve_realm_sync_job job01 %s with %q", row, tc.wantAction, tc.wantInDetail)
			}
		})
	}
}
