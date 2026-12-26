package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// The guard for "an account with no permission at all gets nothing from the admin API"
// (a portal user, once one exists). A: the static partition of every route; B: the
// registry sweep run as such a caller; C: planted rows for the handlers B shows read
// the database before they decide; D, the event socket, is in internal/ws.

// reachableWithNoRole is every route a caller holding no permission may reach: the
// Public and SelfService routes of the registry and all legacy routes, each with why that
// is safe. The test fails on a route not listed and on a stale entry.
var reachableWithNoRole = map[string]string{
	// Public
	"POST /api/v1/auth/login":                  "public: issues the session",
	"POST /api/v1/auth/refresh":                "public: exchanges the refresh cookie",
	"GET /api/v1/auth/setup-status":            "public: a bool, whether an admin exists",
	"GET /api/v1/auth/sso-status":              "public: a bool and the provider's display name",
	"GET /api/v1/auth/oidc/authorize":          "public: starts the redirect flow",
	"GET /api/v1/auth/oidc/callback":           "public (legacy): the provider's callback",
	"POST /api/v1/auth/oidc/token-exchange":    "public: exchanges a one-time code",
	"POST /api/v1/auth/totp/verify-login":      "public: second factor of a login",
	"POST /api/v1/auth/password-setup":         "public: the single-use link's token is the credential; the account has no password yet",
	"POST /api/v1/auth/password-setup/check":   "public: reads the address behind a single-use link, spending nothing",
	"POST /api/v1/auth/password-reset":         "public: the single-use reset link's token is the credential",
	"POST /api/v1/auth/password-reset/check":   "public: reads the address behind a single-use reset link, spending nothing",
	"POST /api/v1/auth/password-reset/request": "public: one answer for every address; a link goes only to the account's own mailbox",
	"POST /api/v1/auth/logout":                 "public (legacy): revokes the caller's own session",
	"POST /api/v1/auth/register":               "public (legacy): first user only; afterwards the handler needs a caller who may create accounts",
	"GET /api/v1/version":                      "public: the build version",
	"GET /api/v1/changelog":                    "public: the project's public release notes",
	"GET /api/v1/downloads/:ticket":            "public: a one-use ticket bound to the minting browser, whose mint checked every permission",
	"GET /healthz":                             "public (legacy): container health check",
	// SelfService: the caller's own identity and sessions
	"GET /api/v1/auth/me":                              "self: the caller's own profile",
	"GET /api/v1/portal/me":                            "self: the caller's own portal status; a bool, a bool and a count, no backend field",
	"GET /api/v1/portal/machines":                      "self: only the machines the caller owns or was added to, and an account with none gets an empty list",
	"PUT /api/v1/auth/profile":                         "self: the caller's own profile",
	"POST /api/v1/auth/change-password":                "self: the caller's own password",
	"POST /api/v1/auth/logout-all":                     "self: the caller's own sessions",
	"GET /api/v1/auth/sessions":                        "self: the caller's own sessions",
	"DELETE /api/v1/auth/sessions/:id":                 "self: one of the caller's own sessions, ownership checked in the handler",
	"POST /api/v1/auth/ws-token":                       "self: a hub token; the socket itself grants nothing without a permission",
	"POST /api/v1/support/ui-crashes":                  "self: a line in the server log under the caller's own account, 20 an hour",
	"POST /api/v1/portal/ws-token":                     "self: a portal socket token; every channel names the caller's own id and is checked like its GET",
	"POST /api/v1/auth/totp/setup":                     "self: the caller's own second factor",
	"POST /api/v1/auth/totp/setup/verify":              "self: the caller's own second factor",
	"POST /api/v1/auth/totp/setup/sso-step-up":         "self: the caller's own second factor",
	"DELETE /api/v1/auth/totp":                         "self: the caller's own second factor",
	"GET /api/v1/auth/totp/status":                     "self: the caller's own second factor",
	"POST /api/v1/auth/totp/recovery-codes/regenerate": "self: the caller's own recovery codes",
	"GET /api/v1/rbac/me/permissions":                  "self: the caller's own grants",
	"DELETE /api/v1/favorites":                         "self: the caller's own favorites",
	// Legacy routes: each is refused or emptied for a caller with no permission by its handler
	"GET /api/v1/api-docs":                                              "the product's own API catalogue; says nothing about the estate (accepted)",
	"GET /api/v1/settings":                                              "answers an empty list for the shared scope (TestGlobalSettingsReadsAnswerNothingToAnAccountWithNoPermission)",
	"GET /api/v1/settings/:key":                                         "answers not found for the shared scope (same test); a user-scope row is the caller's own",
	"PUT /api/v1/settings/:key":                                         "shared scope needs manage:settings; a user-scope row is the caller's own",
	"GET /api/v1/settings/branding":                                     "instance branding, rendered for every signed-in account",
	"GET /api/v1/settings/branding/logo-file":                           "instance branding asset",
	"GET /api/v1/settings/branding/favicon-file":                        "instance branding asset",
	"DELETE /api/v1/clusters/:cluster_id/storage/:storage_id/content/*": "handler: delete:storage on the cluster",
	"PATCH /api/v1/clusters/:cluster_id/vm-folders/:folder_id":          "handler: manage:vm_folder on the cluster",
	"POST /api/v1/alert-rules":                                          "handler: manage:alert, on the rule's scope",
	"PUT /api/v1/alert-rules/:id":                                       "handler: manage:alert, on the rule's scope",
	"POST /api/v1/firewall-templates":                                   "handler: manage:network",
	"PUT /api/v1/firewall-templates/:id":                                "handler: manage:network",
}

// TestGuard_NoRoleStaticPartition: every registry route that mounts no gate and is not
// Deferred or Advisory (Public, SelfService, any later kind), and every legacy route, is listed in reachableWithNoRole, and nothing else is. The other shapes
// (Check, Alternatives, AllOf) refuse before the handler (TestGuard_GatesRefuseAnEmptyPermissionSet);
// Deferred and Advisory are swept by TestGuard_NoRoleSweep.
func TestGuard_NoRoleStaticPartition(t *testing.T) {
	t.Parallel()
	s := sharedRouteStub(t)
	actual := map[string]bool{}
	for _, e := range s.registry.Endpoints() {
		// Refused: its declaration is Check, Alternatives or AllOf, the gates tested below. Swept: the handler is the gate. Anything
		// else, including a kind added later, must say why it is open.
		// Portal is a gate too: RequirePortalPermission answers one fixed 404 to anyone who is not a member.
		if sweepGated(e) || e.Permissions.Portal != "" || e.Permissions.Deferred != "" || e.Permissions.Advisory != nil {
			continue
		}
		actual[e.Method+" "+normalizeRoutePath(e.Path)] = true
	}
	for _, key := range legacyRouteKeys(t, s) {
		actual[key] = true
	}
	for _, key := range slices.Sorted(maps.Keys(actual)) {
		if _, ok := reachableWithNoRole[key]; !ok {
			t.Errorf("%s is reachable by an account with no permission and is not in reachableWithNoRole: "+
				"gate it, or list it with the reason it is safe", key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(reachableWithNoRole)) {
		if !actual[key] {
			t.Errorf("reachableWithNoRole lists %s, which is no longer a Public, SelfService or legacy route: drop the entry", key)
		}
	}
}

// TestGuard_GatesRefuseAnEmptyPermissionSet: the four gate constructors a Check,
// Alternatives or AllOf declaration mounts answer 403 to a caller holding nothing, and
// 200 to one holding what they ask for (so the 403 is the gate's and not a broken mount).
// The portal gate holds no RBAC permission: to a caller who is no member it answers its one fixed 404.
func TestGuard_GatesRefuseAnEmptyPermissionSet(t *testing.T) {
	t.Parallel()
	ref := func(action, resource string) handlers.PermissionRef {
		return handlers.PermissionRef{Action: action, Resource: resource, ClusterScoped: true}
	}
	gates := map[string]fiber.Handler{
		"RequirePermission":        handlers.RequirePermission("view", "cluster"),
		"RequireClusterPermission": handlers.RequireClusterPermission("view", "cluster"),
		"RequireAnyPermission":     handlers.RequireAnyPermission(ref("view", "vm"), ref("view", "container")),
		"RequireAllPermissions":    handlers.RequireAllPermissions(ref("view", "audit"), ref("view", "node")),
	}
	holding := grantsOf("view:cluster", "view:vm", "view:audit", "view:node")
	for name, gate := range gates {
		for _, caller := range []struct {
			who    string
			grants map[string]bool
			want   int
		}{{"no permission", nil, http.StatusForbidden}, {"every permission", holding, http.StatusOK}} {
			app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
			app.Use(stubAuth(caller.grants))
			app.Get("/c/:cluster_id", gate, func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
			req := httptest.NewRequest(http.MethodGet, "/c/"+testClusterID, nil)
			req.Header.Set("X-Test-User", "yes")
			if got, _ := send(t, app, req); got != caller.want {
				t.Errorf("%s for %s answered %d, want %d", name, caller.who, got, caller.want)
			}
		}
	}

	// The portal gate: an account that is no member of the machine gets the fixed 404,
	// whatever else it holds, and never reaches the handler.
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	app.Use(sweepAuthAs(&stubRBACEngine{grants: holding}))
	reached := false
	app.Get("/m/:machine_id", handlers.RequirePortalPermission(portal.MachineRead), func(c fiber.Ctx) error {
		reached = true
		return c.SendStatus(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodGet, "/m/"+testClusterID, nil)
	req.Header.Set(sweepAuthHeader, "yes")
	if got, _ := send(t, app, req); got != http.StatusNotFound || reached {
		t.Errorf("RequirePortalPermission for a non-member answered %d (handler reached: %v), want 404 and no", got, reached)
	}
}

// noRoleReadsBeforeDeciding lists the Deferred/Advisory routes that tried to reach the
// database, in the no-role sweep, before they answered, whatever they answered: the
// handler reads first and decides after. Each entry names the test that plants rows for it.
// Routes of the PBS server family are not listed one by one: pbsServerRoutes generates them
// and TestPBSServerRoutesGateBeforeReading covers each.
var noRoleReadsBeforeDeciding = map[string]string{
	"GET /api/v1/clusters":        reasonFiltersAfterRead,
	"GET /api/v1/pbs-servers":     reasonFiltersAfterRead,
	"GET /api/v1/pbs-snapshots":   reasonFiltersAfterRead,
	"GET /api/v1/backup-coverage": reasonFiltersAfterRead,
	"GET /api/v1/search":          reasonFiltersAfterRead,

	"GET /api/v1/alert-rules/:id":          reasonRowFirst,
	"DELETE /api/v1/alert-rules/:id":       reasonRowFirst,
	"GET /api/v1/alerts/:id":               reasonRowFirst,
	"POST /api/v1/alerts/:id/acknowledge":  reasonRowFirst,
	"POST /api/v1/alerts/:id/resolve":      reasonRowFirst,
	"GET /api/v1/migrations/:id":           reasonRowFirst,
	"POST /api/v1/migrations/:id/check":    reasonRowFirst,
	"POST /api/v1/migrations/:id/execute":  reasonRowFirst,
	"POST /api/v1/migrations/:id/cancel":   reasonRowFirst,
	"GET /api/v1/reports/runs/:id":         reasonRowFirst,
	"GET /api/v1/reports/runs/:id/html":    reasonRowFirst,
	"GET /api/v1/reports/runs/:id/csv":     reasonRowFirst,
	"DELETE /api/v1/reports/runs/:id":      reasonRowFirst,
	"POST /api/v1/reports/runs/:id/email":  reasonRowFirst,
	"GET /api/v1/reports/schedules/:id":    reasonRowFirst,
	"PUT /api/v1/reports/schedules/:id":    reasonRowFirst,
	"DELETE /api/v1/reports/schedules/:id": reasonRowFirst,
	"PUT /api/v1/tasks/:upid":              reasonRowFirst,

	"DELETE /api/v1/settings/:key": "own row: a user-scope delete of the caller's own setting, the shared scope needs " +
		"manage:settings (TestSettingsHandlersKeyRowsOnCaller)",
	"POST /api/v1/auth/console-token": "a refused mint writes its refusal to the audit log: a legitimate write, " +
		"and no row of the estate is read before the refusal",
}

const (
	reasonFiltersAfterRead = "lists its rows, then drops those the caller has no grant on " +
		"(covered by TestNoRoleCallerSeesNoPlantedRows)"
	reasonRowFirst = "loads the row it names, to find its cluster, before it can decide " +
		"(covered by TestNoRoleCallerIsRefusedRowsOfOtherClusters)"
)

// pbsServerRoutes is every declared route under the PBS server paths, which resolve the
// server's cluster from its row before they can decide.
func pbsServerRoutes(t *testing.T) map[string]Endpoint {
	t.Helper()
	return declaredEndpointsWhere(t, func(e Endpoint) bool {
		return strings.HasPrefix(e.Path, pbsScope+"/:") && (e.Permissions.Deferred != "" || e.Permissions.Advisory != nil)
	})
}

// TestGuard_NoRoleSweep runs every Deferred and Advisory route as a caller holding no
// permission at all, one request at a time, and counts the database connection attempts
// each makes. No attempt: the handler decided before reading, so it must have refused (4xx)
// or answered exactly an empty list. An attempt, whatever the answer: the route must be
// listed (noRoleReadsBeforeDeciding, or the PBS server family) with the test that covers it.
func TestGuard_NoRoleSweep(t *testing.T) {
	// The handlers log their failures against a database that is not there; a line
	// carrying "coverage:" would be mistaken by go test's summary for its own. Not parallel
	// (it swaps the process's logger), and parallel tests do not run until it is over.
	savedLogger, savedWriter, savedFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		slog.SetDefault(savedLogger)
		log.SetOutput(savedWriter)
		log.SetFlags(savedFlags)
	})
	sweepOutbound.arm(t)
	var connects atomic.Int64
	s := newSweepServerCounting(t, &connects)
	reg := s.buildRegistry()
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	app.Use(recover.New(recover.Config{PanicHandler: sweepPanicHandler}))
	mountRegistry(app, reg, sweepAuthAs(&stubRBACEngine{}), everyNodeIsAMember(), everySessionIsLive())
	pbsRoutes := pbsServerRoutes(t)

	var swept, skipped, decided, read int
	matched := map[string]bool{}
	for _, e := range reg.Endpoints() {
		// Portal routes are swept too: the caller is a member of nothing, so the gate's
		// access decision answers 404.
		if e.Permissions.Deferred == "" && e.Permissions.Advisory == nil && e.Permissions.Portal == "" {
			continue
		}
		route := e.Method + " " + normalizeRoutePath(e.Path)
		for _, v := range sweepVariants {
			req := synthesizeSweepRequest(e, v.includeOptional)
			if !req.ok {
				skipped++
				continue
			}
			swept++
			connects.Store(0)
			o := sweepDispatch(app, e.Method, req.target, req.body)
			switch {
			case o.dispatchErr != nil:
				t.Errorf("%s (%s): %v", route, v.name, o.dispatchErr)
				continue
			case o.status == sweepPanicStatus:
				t.Errorf("%s (%s) panicked: %s", route, v.name, o.message)
				continue
			}
			if n := connects.Load(); n > 0 {
				read++
				_, inPBS := pbsRoutes[route]
				reason, listed := noRoleReadsBeforeDeciding[route]
				if !listed && !inPBS || listed && reason == "" {
					t.Errorf("%s (%s) reached for the database (%d attempts) before answering %d %q to a caller with no "+
						"permission. Gate it earlier, or list it in noRoleReadsBeforeDeciding with the test that plants rows for it",
						route, v.name, n, o.status, o.message)
				}
				matched[route] = true
				continue
			}
			decided++
			switch {
			case o.status == fiber.StatusNotFound && o.message == notFoundFallbackMessage:
				t.Errorf("%s (%s): the synthesized request matched no route", route, v.name)
			case o.status >= 400 && o.status < 500:
				// refused: an error body carries no rows
			case o.status >= 200 && o.status < 300:
				if strings.TrimSpace(string(o.body)) != `{"items":[],"total":0}` {
					t.Errorf("%s (%s) answered %d to a caller with no permission with %.120s, want exactly an empty list", route, v.name, o.status, o.body)
				}
			default:
				t.Errorf("%s (%s) answered %d %q without reaching the database", route, v.name, o.status, o.message)
			}
		}
	}
	for route := range noRoleReadsBeforeDeciding {
		if !matched[route] {
			t.Errorf("noRoleReadsBeforeDeciding lists %s, which no longer reaches for the database before answering: drop the entry", route)
		}
	}
	for route := range pbsRoutes {
		if !matched[route] {
			t.Errorf("%s is a PBS server route that no longer reaches for the database first: it needs no planted-rows coverage, but say so by fixing pbsServerRoutes", route)
		}
	}
	t.Logf("no-role sweep: %d requests, %d decided before any read, %d read first, %d skipped", swept, decided, read, skipped)
	if swept < 500 || skipped > maxAllowedRouteSweepSkips {
		t.Errorf("swept %d requests (%d skipped): the sweep is not seeing the registry", swept, skipped)
	}
}

// isEmptyList reports whether body is the list envelope with no items.
func isEmptyList(body []byte) bool {
	var env struct {
		Items *[]json.RawMessage `json:"items"`
		Total int                `json:"total"`
	}
	return json.Unmarshal(body, &env) == nil && env.Items != nil && len(*env.Items) == 0 && env.Total == 0
}

// TestNoRoleCallerSeesNoPlantedRows: the handlers the sweep shows read before they decide,
// served over rows of a cluster and a PBS server the caller holds no grant on, answer
// none of them (the Advisory lists) or refuse before reading further (the PBS server gates).
func TestNoRoleCallerSeesNoPlantedRows(t *testing.T) {
	t.Parallel()
	const sentinel = "planted-sentinel"
	otherCluster := uuid.New()
	attached := db.PbsServer{ID: uuid.New(), Name: sentinel, ClusterID: pgtype.UUID{Bytes: otherCluster, Valid: true}}
	standalone := db.PbsServer{ID: uuid.New(), Name: sentinel}
	cluster := db.Cluster{ID: otherCluster, Name: sentinel, IsActive: true}

	lists := func(extra map[string][]any) map[string][]any {
		out := map[string][]any{
			"ListClusters":               {cluster},
			"ListNodesByCluster":         {db.Node{ID: uuid.New(), ClusterID: otherCluster, Name: sentinel}},
			"ListStoragePoolsByCluster":  {db.StoragePool{ID: uuid.New(), ClusterID: otherCluster, Storage: sentinel}},
			"ListUpsDevices":             {db.ListUpsDevicesRow{ID: uuid.New(), UpsName: sentinel}},
			"ListPBSServers":             {attached, standalone},
			"ListAllVMs":                 {db.ListAllVMsRow{ID: uuid.New(), ClusterID: otherCluster, Vmid: 101, Name: sentinel, Type: "qemu", ClusterName: sentinel}},
			"ListPBSSnapshotsByBackupID": {db.PbsSnapshot{ID: uuid.New(), PbsServerID: attached.ID, BackupID: "101", Comment: sentinel}},
			"ListPBSSnapshotsByServer":   {db.PbsSnapshot{ID: uuid.New(), PbsServerID: attached.ID, BackupID: "101", Comment: sentinel}},
			"ListPortalAdminMachines":    {db.ListPortalAdminMachinesRow{ID: uuid.New(), ClusterID: otherCluster, ClusterName: sentinel, Vmid: 101, OwnerEmail: sentinel}},
			// What the coverage computation reads besides, empty.
			"ListPVEBackupListingsByCluster":        {},
			"ListPVEBackupArchiveSummaryForCluster": {}, "ListGuestBackupRuns": {}, "ListGuestLifecycleEvents": {},
		}
		maps.Copy(out, extra)
		return out
	}
	backup := func(f func(*handlers.BackupHandler) Handler) func(*db.Queries) Handler {
		return func(q *db.Queries) Handler { return f(handlers.NewBackupHandler(q, backupRunEncKey, nil)) }
	}
	rows := []struct {
		name, method, path, query string
		bind                      func(*db.Queries) Handler
		wantStatus                int // 0: a 200 with an empty list
		server                    *db.PbsServer
	}{
		{"clusters", http.MethodGet, pathPrefix + "clusters", "",
			func(q *db.Queries) Handler { return handlers.NewClusterHandler(q, backupRunEncKey, nil, nil).List }, 0, nil},
		{"pbs servers", http.MethodGet, pathPrefix + "pbs-servers", "",
			func(q *db.Queries) Handler { return handlers.NewPBSHandler(q, backupRunEncKey, nil).List }, 0, nil},
		{"pbs snapshots", http.MethodGet, pathPrefix + "pbs-snapshots", "?backup_id=101",
			backup(func(h *handlers.BackupHandler) Handler { return h.ListSnapshotsByBackupID }), 0, nil},
		{"backup coverage", http.MethodGet, pathPrefix + "backup-coverage", "",
			backup(func(h *handlers.BackupHandler) Handler { return h.GetBackupCoverage }), 0, nil},
		{"search", http.MethodGet, pathPrefix + "search", "?q=planted",
			func(q *db.Queries) Handler { return handlers.NewSearchHandler(q, backupRunEncKey, nil).GlobalSearch }, 0, nil},
		{"portal machines", http.MethodGet, portalAdminScope + "/machines", "",
			func(q *db.Queries) Handler { return handlers.NewPortalStaffHandler(nil, q, nil, nil, "").Machines }, 0, nil},
		{"pbs host gate, cluster-bound", http.MethodGet, pbsBackupScope + "/permissions", "",
			backup(func(h *handlers.BackupHandler) Handler { return h.GetPBSPermissions }), http.StatusForbidden, &attached},
		{"pbs host gate, standalone", http.MethodGet, pbsBackupScope + "/permissions", "",
			backup(func(h *handlers.BackupHandler) Handler { return h.GetPBSPermissions }), http.StatusForbidden, &standalone},
		{"pbs backup gate, cluster-bound", http.MethodGet, pbsBackupScope + "/datastores", "",
			backup(func(h *handlers.BackupHandler) Handler { return h.ListDatastores }), http.StatusForbidden, &attached},
		{"pbs backup gate, standalone", http.MethodGet, pbsBackupScope + "/datastores", "",
			backup(func(h *handlers.BackupHandler) Handler { return h.ListDatastores }), http.StatusForbidden, &standalone},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app, dbtx := newPVEAppAs(t, &backupRunPVE{}, nil, tc.method, tc.path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return tc.bind(q) })
			dbtx.lists = lists(nil)
			url := tc.path
			if tc.server != nil {
				dbtx.lookups = map[string]any{"GetPBSServer": *tc.server}
				url = strings.Replace(url, ":pbs_id", tc.server.ID.String(), 1)
			}
			req := httptest.NewRequest(tc.method, url+tc.query, nil)
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if strings.Contains(string(body), sentinel) {
				t.Errorf("a planted row reached a caller with no permission: %.200s", body)
			}
			if tc.wantStatus == 0 && (resp.StatusCode != http.StatusOK || !isEmptyList(body)) {
				t.Errorf("status %d, body %.200s; want 200 and an empty list", resp.StatusCode, body)
			}
			if tc.wantStatus != 0 && resp.StatusCode != tc.wantStatus {
				t.Errorf("status %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if tc.server != nil && !slices.Equal(dbtx.asked, []string{"GetPBSServer"}) {
				t.Errorf("the gate ran %v, want only GetPBSServer before refusing", dbtx.asked)
			}
		})
	}
	assertCovers(t, reasonFiltersAfterRead, func(route string) bool {
		for _, tc := range rows {
			if tc.method+" "+tc.path == route {
				return true
			}
		}
		return false
	})
}

// assertCovers requires a row for every route noRoleReadsBeforeDeciding lists with reason.
func assertCovers(t *testing.T, reason string, has func(route string) bool) {
	t.Helper()
	for route, r := range noRoleReadsBeforeDeciding {
		if r == reason && !has(route) {
			t.Errorf("%s is listed in noRoleReadsBeforeDeciding as covered, but no row of this test serves it", route)
		}
	}
}

// TestNoRoleCallerIsRefusedRowsOfOtherClusters: each by-id route the sweep shows loading its
// row first, served over a row of a cluster the caller has no grant on (and, where a row may
// belong to none, a global one), answers the RBAC 403 and none of the row.
func TestNoRoleCallerIsRefusedRowsOfOtherClusters(t *testing.T) {
	t.Parallel()
	const sentinel = "planted-sentinel"
	other := uuid.New()
	otherCluster := pgtype.UUID{Bytes: other, Valid: true}
	var noCluster pgtype.UUID
	scopes := map[string]pgtype.UUID{"other cluster": otherCluster, "global": noCluster}

	alert := func(q *db.Queries) *handlers.AlertHandler {
		return handlers.NewAlertHandler(q, backupRunEncKey, nil, nil)
	}
	report := func(q *db.Queries) *handlers.ReportHandler {
		return handlers.NewReportHandler(q, backupRunEncKey, nil, nil)
	}
	migration := func(q *db.Queries) *handlers.MigrationHandler {
		return handlers.NewMigrationHandler(context.Background(), q, backupRunEncKey, nil, nil)
	}
	// rule and history rows may belong to no cluster, so run over both scopes.
	scoped := func(cluster pgtype.UUID) map[string]map[string]any {
		return map[string]map[string]any{
			"GetAlertRule":    {"": db.AlertRule{ID: uuid.New(), ClusterID: cluster, Name: sentinel}},
			"GetAlertHistory": {"": db.AlertHistory{ID: uuid.New(), ClusterID: cluster, ResourceName: sentinel, Metric: "cpu"}},
		}
	}
	type row struct {
		method, path string
		bind         func(*db.Queries) Handler
		lookup       string // the sqlc name of the row it loads
		scoped       bool   // run for a global row too
		row          func(pgtype.UUID) any
	}
	ruleRow := func(c pgtype.UUID) any { return scoped(c)["GetAlertRule"][""] }
	histRow := func(c pgtype.UUID) any { return scoped(c)["GetAlertHistory"][""] }
	jobRow := func(pgtype.UUID) any {
		return db.MigrationJob{ID: uuid.New(), SourceClusterID: other, TargetClusterID: other, ErrorMessage: sentinel, Status: "pending"}
	}
	runRow := func(pgtype.UUID) any { return db.ReportRun{ID: uuid.New(), ClusterID: other, ReportType: sentinel} }
	scheduleRow := func(pgtype.UUID) any { return db.ReportSchedule{ID: uuid.New(), ClusterID: other, Name: sentinel} }
	rows := []row{
		{http.MethodGet, alertRuleScope + "/:id", func(q *db.Queries) Handler { return alert(q).GetRule }, "GetAlertRule", true, ruleRow},
		{http.MethodDelete, alertRuleScope + "/:id", func(q *db.Queries) Handler { return alert(q).DeleteRule }, "GetAlertRule", true, ruleRow},
		{http.MethodGet, alertScope + "/:id", func(q *db.Queries) Handler { return alert(q).GetAlert }, "GetAlertHistory", true, histRow},
		{http.MethodPost, alertScope + "/:id/acknowledge", func(q *db.Queries) Handler { return alert(q).AcknowledgeAlert }, "GetAlertHistory", true, histRow},
		{http.MethodPost, alertScope + "/:id/resolve", func(q *db.Queries) Handler { return alert(q).ResolveAlert }, "GetAlertHistory", true, histRow},
		{http.MethodGet, migrationScope + "/:id", func(q *db.Queries) Handler { return migration(q).Get }, "GetMigrationJob", false, jobRow},
		{http.MethodPost, migrationScope + "/:id/check", func(q *db.Queries) Handler { return migration(q).RunCheck }, "GetMigrationJob", false, jobRow},
		{http.MethodPost, migrationScope + "/:id/execute", func(q *db.Queries) Handler { return migration(q).Execute }, "GetMigrationJob", false, jobRow},
		{http.MethodPost, migrationScope + "/:id/cancel", func(q *db.Queries) Handler { return migration(q).Cancel }, "GetMigrationJob", false, jobRow},
		{http.MethodGet, reportScope + "/runs/:id", func(q *db.Queries) Handler { return report(q).GetRun }, "GetReportRun", false, runRow},
		{http.MethodDelete, reportScope + "/runs/:id", func(q *db.Queries) Handler { return report(q).DeleteRun }, "GetReportRun", false, runRow},
		{http.MethodGet, reportScope + "/runs/:id/html", func(q *db.Queries) Handler { return report(q).GetRunHTML }, "GetReportRunHTML", false,
			func(pgtype.UUID) any {
				return db.GetReportRunHTMLRow{ID: uuid.New(), ClusterID: other, ReportHtml: pgtype.Text{String: sentinel, Valid: true}}
			}},
		{http.MethodGet, reportScope + "/runs/:id/csv", func(q *db.Queries) Handler { return report(q).GetRunCSV }, "GetReportRunCSV", false,
			func(pgtype.UUID) any {
				return db.GetReportRunCSVRow{ID: uuid.New(), ClusterID: other, ReportCsv: pgtype.Text{String: sentinel, Valid: true}}
			}},
		{http.MethodPost, reportScope + "/runs/:id/email", func(q *db.Queries) Handler { return report(q).EmailRun }, "GetReportRunForEmail", false,
			func(pgtype.UUID) any {
				return db.GetReportRunForEmailRow{ID: uuid.New(), ClusterID: other, ReportType: sentinel}
			}},
		{http.MethodGet, reportScope + "/schedules/:id", func(q *db.Queries) Handler { return report(q).GetSchedule }, "GetReportSchedule", false, scheduleRow},
		{http.MethodPut, reportScope + "/schedules/:id", func(q *db.Queries) Handler { return report(q).UpdateSchedule }, "GetReportSchedule", false, scheduleRow},
		{http.MethodDelete, reportScope + "/schedules/:id", func(q *db.Queries) Handler { return report(q).DeleteSchedule }, "GetReportSchedule", false, scheduleRow},
		{http.MethodPut, taskHistoryScope + "/:upid",
			func(q *db.Queries) Handler { return handlers.NewTaskHandler(q, nil, time.Hour).Update }, "GetTaskByUpid", false,
			func(pgtype.UUID) any {
				return db.TaskHistory{ClusterID: other, Description: sentinel, Source: "filed", Status: "running",
					UserID: uuid.MustParse(testUserID)}
			}},
	}
	for _, tc := range rows {
		variants := map[string]pgtype.UUID{"other cluster": otherCluster}
		if tc.scoped {
			variants = scopes
		}
		for scope, cluster := range variants {
			t.Run(tc.method+" "+tc.path+" "+scope, func(t *testing.T) {
				t.Parallel()
				app, dbtx := newPVEAppAs(t, &backupRunPVE{}, nil, tc.method, tc.path,
					func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return tc.bind(q) })
				dbtx.lookups = map[string]any{tc.lookup: tc.row(cluster)}
				sent := synthesizeSweepRequest(declaredEndpoint(t, tc.method, tc.path), false)
				if !sent.ok {
					t.Fatalf("no request for the route: %s", sent.reason)
				}
				req := httptest.NewRequest(tc.method, sent.target, bytes.NewReader(sent.body))
				req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
				req.Header.Set("X-Test-User", "yes")
				resp, err := app.Test(req)
				if err != nil {
					t.Fatalf("app.Test: %v", err)
				}
				defer func() { _ = resp.Body.Close() }()
				body, _ := io.ReadAll(resp.Body)
				var env ErrorResponse
				_ = json.Unmarshal(body, &env)
				if resp.StatusCode != http.StatusForbidden || env.Message != rbacDeniedMessage {
					t.Errorf("status %d %q, want 403 %q: %.200s", resp.StatusCode, env.Message, rbacDeniedMessage, body)
				}
				if strings.Contains(string(body), sentinel) {
					t.Errorf("the planted row reached a caller with no permission: %.200s", body)
				}
			})
		}
	}
	assertCovers(t, reasonRowFirst, func(route string) bool {
		for _, tc := range rows {
			if tc.method+" "+tc.path == route {
				return true
			}
		}
		return false
	})
}

// TestPBSServerRoutesGateBeforeReading: every declared route under the PBS server paths
// (backup and host routes, and the server's own GET/PUT/DELETE), served over a server bound
// to a cluster the caller has no grant on and over a standalone one, answers the RBAC 403 having
// asked the database only for the server row. The gate runs first, not merely somewhere.
func TestPBSServerRoutesGateBeforeReading(t *testing.T) {
	t.Parallel()
	dbtx := &backupRunDBTX{}
	s := newRouteStubServer(t)
	s.backupHandler = handlers.NewBackupHandler(db.New(dbtx), backupRunEncKey, nil)
	s.pbsHandler = handlers.NewPBSHandler(db.New(dbtx), backupRunEncKey, nil)
	reg := s.buildRegistry()
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	mountRegistry(app, reg, stubAuthWith(&stubRBACEngine{}), everyNodeIsAMember(), everySessionIsLive())

	servers := map[string]db.PbsServer{
		"cluster-bound": {ID: uuid.New(), Name: "planted-sentinel", ClusterID: pgtype.UUID{Bytes: uuid.New(), Valid: true}},
		"standalone":    {ID: uuid.New(), Name: "planted-sentinel"},
	}
	var served int
	for _, e := range reg.Endpoints() {
		if !strings.HasPrefix(e.Path, pbsScope+"/:") || (e.Permissions.Deferred == "" && e.Permissions.Advisory == nil) {
			continue
		}
		for kind, server := range servers {
			for _, v := range sweepVariants {
				sent := synthesizeSweepRequest(e, v.includeOptional)
				if !sent.ok {
					continue
				}
				served++
				*dbtx = backupRunDBTX{lookups: map[string]any{"GetPBSServer": server}}
				req := httptest.NewRequest(e.Method, sent.target, bytes.NewReader(sent.body))
				req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
				req.Header.Set("X-Test-User", "yes")
				resp, err := app.Test(req, fiber.TestConfig{Timeout: 15 * time.Second, FailOnTimeout: true})
				if err != nil {
					t.Fatalf("%s %s: %v", e.Method, e.Path, err)
				}
				var env ErrorResponse
				_ = json.NewDecoder(resp.Body).Decode(&env)
				_ = resp.Body.Close()
				// The console-token mint audits its own refusal: a write, no read.
				wantAudits := 0
				if e.Method+" "+e.Path == "POST "+pbsBackupScope+"/console-token" {
					wantAudits = 1
				}
				if resp.StatusCode != http.StatusForbidden || env.Message != rbacDeniedMessage || !slices.Equal(dbtx.asked, []string{"GetPBSServer"}) ||
					len(dbtx.other) != 0 || len(dbtx.audits) != wantAudits {
					t.Errorf("%s %s (%s, %s): status %d, asked %v, other %d, audits %d; want 403 %q after GetPBSServer alone",
						e.Method, e.Path, kind, v.name, resp.StatusCode, dbtx.asked, len(dbtx.other), len(dbtx.audits), rbacDeniedMessage)
				}
			}
		}
	}
	if served < 400 {
		t.Errorf("served %d requests, want at least 400: the walk is not seeing the PBS routes", served)
	}
}
