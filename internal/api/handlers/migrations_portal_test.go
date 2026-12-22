package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/migration"
)

type fakePortalMoveStore struct {
	rec   *db.PortalMachine
	uid   string // of the guest on the source
	lock  string
	held  bool // a pending move is in the way
	twins []db.Vm
}

func (f fakePortalMoveStore) GetActivePortalMachineByGuest(context.Context, db.GetActivePortalMachineByGuestParams) (db.PortalMachine, error) {
	if f.rec == nil {
		return db.PortalMachine{}, pgx.ErrNoRows
	}
	return *f.rec, nil
}

func (f fakePortalMoveStore) GetVMByClusterAndVmid(context.Context, db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	return db.Vm{Uid: f.uid, Type: "qemu", LockState: f.lock}, nil
}

func (f fakePortalMoveStore) HasHeldPortalMove(context.Context, db.HasHeldPortalMoveParams) (bool, error) {
	return f.held, nil
}

func (f fakePortalMoveStore) AdoptPortalMachineUID(context.Context, db.AdoptPortalMachineUIDParams) (int64, error) {
	return 1, nil
}

func (f fakePortalMoveStore) ListGuestsByUID(context.Context, db.ListGuestsByUIDParams) ([]db.Vm, error) {
	return f.twins, nil
}

// Who moves a handover, what the pre-flight says of it, and who may read that line.
func TestPortalMoveDecision(t *testing.T) {
	t.Parallel()
	src, dst := uuid.New(), uuid.New()
	grants := func(cluster uuid.UUID, perms ...string) []string {
		for i := range perms {
			perms[i] += "@" + cluster.String()
		}
		return perms
	}
	sees := grants(src, "manage:portal", "view:vm")
	gives := grants(dst, "manage:portal", "view:vm", "execute:vm", "console:vm", "manage:vm", "delete:vm")
	all := slices.Concat(sees, gives)
	without := func(p string) []string {
		return slices.DeleteFunc(slices.Clone(all), func(g string) bool { return g == p+"@"+dst.String() })
	}
	ownedBy := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	rec := &db.PortalMachine{ID: uuid.New(), GuestType: "qemu", PveUid: "uid-1", OwnerID: ownedBy}
	blank := &db.PortalMachine{ID: uuid.New(), GuestType: "qemu", OwnerID: ownedBy}
	handed := fakePortalMoveStore{rec: rec, uid: "uid-1"}

	for _, tt := range []struct {
		name    string
		grants  []string
		store   fakePortalMoveStore
		intra   bool
		moves   bool
		message string
		reads   bool // the saved line, later
	}{
		{name: "moves", grants: all, store: handed, moves: true, message: portalCheckMoves, reads: true},
		{name: "a migration still running", grants: all, store: fakePortalMoveStore{rec: rec, uid: "uid-1", lock: "migrate"}, message: portalCheckRunning, reads: true},
		{name: "an earlier move in the way", grants: all, store: fakePortalMoveStore{held: true}, message: portalStillMoving, reads: true},
		{name: "not handed over", grants: all, store: fakePortalMoveStore{}, reads: true},
		{name: "inside one cluster", grants: all, store: handed, intra: true, reads: true},
		{name: "another guest holds the VMID", grants: all, store: fakePortalMoveStore{rec: rec, uid: "uid-2"}, reads: true},
		{name: "may not see the handover", grants: gives, store: handed},
		{name: "no portal on the target", grants: without("manage:portal"), store: handed, message: portalCheckNoTarget, reads: true},
		{name: "cannot give the guest on the target", grants: without("delete:vm"), store: handed, message: portalCheckNoTarget, reads: true},
		{name: "no identity yet, the guest has one", grants: all, store: fakePortalMoveStore{rec: blank, uid: "uid-1"}, moves: true, message: portalCheckMoves, reads: true},
		{name: "no owner", grants: all, store: fakePortalMoveStore{rec: &db.PortalMachine{GuestType: "qemu", PveUid: "uid-1"}, uid: "uid-1"}, message: portalCheckNoOwner, reads: true},
		{name: "no identity", grants: all, store: fakePortalMoveStore{rec: blank}, message: portalCheckNoUID, reads: true},
		{name: "identity already on the target", grants: all, store: fakePortalMoveStore{rec: rec, uid: "uid-1", twins: []db.Vm{{}}}, message: portalCheckTwin, reads: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			job := db.MigrationJob{SourceClusterID: src, TargetClusterID: dst, Vmid: 100, VmType: "qemu", MigrationType: migration.TypeCrossCluster}
			if tt.intra {
				job.TargetClusterID, job.MigrationType = src, migration.TypeIntraCluster
			}
			saved, _ := json.Marshal(migration.PreFlightReport{Checks: []migration.CheckResult{{Name: portalCheckName}}})
			var plan portalMovePlan
			resp := migrationJobResponse{CheckResults: saved}
			app := fiber.New()
			app.Get("/", func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				c.Locals("rbac_engine", newGrantEngine(tt.grants...))
				var err error
				if plan, err = planPortalMove(c, tt.store, job); err != nil {
					return err
				}
				return hidePortalCheck(c, job, &resp)
			})
			res, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
			if err != nil || res.StatusCode != http.StatusOK {
				t.Fatalf("request: %v %v", res, err)
			}
			_ = res.Body.Close()
			if plan.machine.Valid != tt.moves || plan.message != tt.message {
				t.Errorf("moves %v, %q; want %v, %q", plan.machine.Valid, plan.message, tt.moves, tt.message)
			}
			if got := strings.Contains(string(resp.CheckResults), portalCheckName); got != tt.reads {
				t.Errorf("line readable %v, want %v", got, tt.reads)
			}
		})
	}
}
