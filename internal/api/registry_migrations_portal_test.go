package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/migration"
)

type settleRecorder struct {
	cluster uuid.UUID
	vmid    int32
	held    bool
}

func (r *settleRecorder) SettleFor(_ context.Context, cluster uuid.UUID, vmid int32) (bool, error) {
	r.cluster, r.vmid = cluster, vmid
	return r.held, nil
}

// A cross-cluster job of a handed-over guest, over the real routes: the claim carries the machine
// and who decided, and no job read shows the handover to a caller who may not see portal machines.
func TestMigrationRoutes_PortalHandover(t *testing.T) {
	t.Parallel()
	cluster, target, machine := uuid.MustParse(testClusterID), uuid.MustParse(testTargetClusterID), uuid.New()
	report, _ := json.Marshal(migration.PreFlightReport{Passed: true, Checks: []migration.CheckResult{{Name: "portal_machine"}}})
	job := db.MigrationJob{ID: uuid.MustParse(testMigrationJobID), SourceClusterID: cluster, TargetClusterID: target,
		Vmid: 101, VmType: "qemu", MigrationType: migration.TypeCrossCluster, Status: migration.StatusPending, CheckResults: report,
		SourceNode: "pve-01"} // a node the fake does not hold: the check ends before Proxmox
	stopped, stop := context.WithCancel(context.Background())
	stop() // the started job's goroutine does nothing
	settled := &settleRecorder{}
	bind := func(pick func(*handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error) func(*db.Queries) func(fiber.Ctx, *apischema.Params) error {
		return func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return pick(handlers.NewMigrationHandler(stopped, q, backupRunEncKey, nil, settled))
		}
	}
	open := func(method, path string, grants []string, pick func(*handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error) (*fiber.App, *backupRunDBTX) {
		pve := (&pve93Stub{}).pve()
		pve.listed = []auth.ScopedPermission{{Action: "view", Resource: "migration", ScopeType: "cluster", ScopeID: testClusterID}} // the list's scope
		app, dbtx := newPVEAppAs(t, pve, grantsOf(grants...), method, path, bind(pick))
		dbtx.lookups = map[string]any{
			"GetMigrationJob":               job,
			"GetActivePortalMachineByGuest": db.PortalMachine{ID: machine, GuestType: "qemu", PveUid: "uid-1", OwnerID: pgtype.UUID{Bytes: uuid.New(), Valid: true}},
			"GetVMByClusterAndVmid":         db.Vm{ID: uuid.New(), Uid: "uid-1", Type: "qemu"},
			"ClaimMigrationJob":             struct{ Count int64 }{1},
			"HasHeldPortalMove":             struct{ Held bool }{false},
		}
		dbtx.lists = map[string][]any{"ListGuestsByUID": {}, "ListMigrationJobs": {job}, "ListMigrationJobsByCluster": {job}}
		return app, dbtx
	}

	staff := []string{"manage:migration", "view:migration", "manage:portal", "view:vm", "execute:vm", "console:vm", "manage:vm", "delete:vm"}
	app, dbtx := open(fiber.MethodPost, migrationScope+"/:id/execute", staff,
		func(h *handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error { return h.Execute })
	status, body := sendAs(t, app, http.MethodPost, migrationRoute(migrationScope+"/:id/execute"), "")
	args := dbtx.askedWith["ClaimMigrationJob"]
	if status != http.StatusOK || len(args) != 3 || args[1] != (pgtype.UUID{Bytes: machine, Valid: true}) || args[2] == uuid.Nil {
		t.Errorf("execute answered %d %s with the claim %v", status, body, args)
	}
	if settled.cluster != cluster || settled.vmid != 101 {
		t.Errorf("the move to the guest was not settled first: %+v", settled)
	}

	// An earlier move still in the way starts nothing.
	settled.held = true
	app, dbtx = open(fiber.MethodPost, migrationScope+"/:id/execute", staff,
		func(h *handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error { return h.Execute })
	status, body = sendAs(t, app, http.MethodPost, migrationRoute(migrationScope+"/:id/execute"), "")
	if status != http.StatusConflict || dbtx.askedWith["ClaimMigrationJob"] != nil || strings.Contains(string(body), "customer") {
		t.Errorf("execute with a move in the way answered %d %s", status, body)
	}

	// The check's own line reaches the report it answers and saves.
	app, dbtx = open(fiber.MethodPost, migrationScope+"/:id/check", staff,
		func(h *handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error { return h.RunCheck })
	dbtx.execs = []string{"BeginMigrationJobCheck", "SaveMigrationJobChecks"}
	status, body = sendAs(t, app, http.MethodPost, migrationRoute(migrationScope+"/:id/check"), "")
	if status != http.StatusOK || !strings.Contains(string(body), "Their access moves with it") {
		t.Errorf("check answered %d %s", status, body)
	}

	for path, pick := range map[string]func(h *handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error{
		migrationScope + "/:id":      func(h *handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error { return h.Get },
		migrationScope:               func(h *handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error { return h.List },
		clusterScope + "/migrations": func(h *handlers.MigrationHandler) func(fiber.Ctx, *apischema.Params) error { return h.ListByCluster },
	} {
		for _, sees := range []bool{false, true} {
			grants := []string{"view:migration"}
			if sees {
				grants = staff
			}
			app, _ := open(fiber.MethodGet, path, grants, pick)
			status, body := sendAs(t, app, http.MethodGet, migrationRoute(path), "")
			if status != http.StatusOK || !strings.Contains(string(body), testMigrationJobID) || strings.Contains(string(body), "portal_machine") != sees {
				t.Errorf("GET %s, sees %v: %d %s", path, sees, status, body)
			}
		}
	}
}
