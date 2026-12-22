package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/migration"
	"github.com/bigjakk/nexara/internal/portal"
)

// A migration to another cluster and the guest's handover to a customer: whether the handover
// follows the guest is decided from the caller's permissions when the job is started, never
// taken from the request, and the pre-flight says so beforehand.

// portalCheckName names the pre-flight check about the handover.
const portalCheckName = "portal_machine"

const (
	portalCheckMoves    = "This machine is handed over to a customer. Their access moves with it."
	portalCheckStays    = "This machine is handed over to a customer. Their access will not move with it: "
	portalCheckNoTarget = portalCheckStays + "you may not hand over machines on the target cluster."
	portalCheckNoUID    = portalCheckStays + "it has no identity to follow. Hand it over again after the move."
	portalCheckNoOwner  = portalCheckStays + "it has no owner. Hand it over again after the move."
	portalCheckTwin     = portalCheckStays + "the target cluster already has a guest with the same identity. Hand it over again after the move."
)

const (
	portalCheckRunning = portalCheckStays + "a migration of this guest is still running."
	// While an earlier move of the handover is in the way: the pre-flight's line, and what
	// starting a job answers, which anyone who may migrate reads and so names no customer.
	portalStillMoving    = "This machine's customer access is still being moved. Try again in a moment."
	portalMoveUnfinished = "The last move of this guest is still being finished. Try again in a moment."
)

// portalMoveStore is what the decision reads; *db.Queries satisfies it.
type portalMoveStore interface {
	GetActivePortalMachineByGuest(ctx context.Context, arg db.GetActivePortalMachineByGuestParams) (db.PortalMachine, error)
	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	ListGuestsByUID(ctx context.Context, arg db.ListGuestsByUIDParams) ([]db.Vm, error)
	AdoptPortalMachineUID(ctx context.Context, arg db.AdoptPortalMachineUIDParams) (int64, error)
	HasHeldPortalMove(ctx context.Context, arg db.HasHeldPortalMoveParams) (bool, error)
}

// portalMovePlan is what a job does with its source guest's handover. message is empty when
// there is none, or the caller may not know of it.
type portalMovePlan struct {
	machine pgtype.UUID // set only when the handover moves
	message string
}

// seesPortalMachine reports whether the caller sees a handed over guest of this kind on the
// cluster, as Admin > Portal lists them.
func seesPortalMachine(c fiber.Ctx, clusterID uuid.UUID, guestType string) (bool, error) {
	manage, err := hasClusterPerm(c, "manage", "portal", clusterID)
	if err != nil || !manage {
		return false, err
	}
	return hasClusterPerm(c, "view", guestKind(guestType), clusterID)
}

// mayHandOver reports whether the caller could hand a guest of this kind over on the cluster.
func mayHandOver(c fiber.Ctx, clusterID uuid.UUID, guestType string) (bool, error) {
	manage, err := hasClusterPerm(c, "manage", "portal", clusterID)
	if err != nil || !manage {
		return false, err
	}
	err = requireHandoverPerms(c, clusterID, guestKind(guestType), handoverNeeds...)
	var refused *fiber.Error
	if errors.As(err, &refused) && refused.Code == fiber.StatusForbidden {
		return false, nil
	}
	return err == nil, err
}

// planPortalMove decides it for one job.
func planPortalMove(c fiber.Ctx, q portalMoveStore, job db.MigrationJob) (portalMovePlan, error) {
	var none portalMovePlan
	if job.MigrationType != migration.TypeCrossCluster {
		return none, nil
	}
	// A handover on its way to this guest is not on a record here yet.
	held, err := q.HasHeldPortalMove(c.Context(), db.HasHeldPortalMoveParams{ClusterID: job.SourceClusterID, Vmid: job.Vmid})
	if err != nil {
		return none, fmt.Errorf("read the moves: %w", err)
	}
	if held {
		sees, err := seesPortalMachine(c, job.SourceClusterID, job.VmType)
		if err != nil || !sees {
			return none, err
		}
		return portalMovePlan{message: portalStillMoving}, nil
	}
	rec, err := q.GetActivePortalMachineByGuest(c.Context(), db.GetActivePortalMachineByGuestParams{ClusterID: job.SourceClusterID, Vmid: job.Vmid})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && rec.GuestType != job.VmType {
		return none, nil
	}
	if err != nil {
		return none, fmt.Errorf("read the handover: %w", err)
	}
	guest, err := q.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{ClusterID: job.SourceClusterID, Vmid: job.Vmid})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return none, fmt.Errorf("read the guest: %w", err)
	}
	found := err == nil
	if found && guest.Uid != "" && rec.PveUid != "" && guest.Uid != rec.PveUid {
		return none, nil // another guest than the one handed over: the portal ends that record
	}
	sees, err := seesPortalMachine(c, job.SourceClusterID, job.VmType)
	if err != nil || !sees {
		return none, err
	}
	// A second job would fail on the lock, and must not take the first one's move with it.
	if found && guest.LockState == "migrate" {
		return portalMovePlan{message: portalCheckRunning}, nil
	}
	// A record with no identity yet takes the guest's, as the portal's next look would.
	if rec.PveUid == "" && found {
		d := portal.Decide(portal.Record{PveUID: rec.PveUid, GuestFirstSeen: rec.GuestFirstSeen, GuestType: rec.GuestType,
			ReviewNeeded: rec.ReviewNeededAt.Valid}, &portal.Guest{UID: guest.Uid, CreatedAt: guest.CreatedAt, Type: guest.Type})
		if d.AdoptUID != "" {
			if _, err := q.AdoptPortalMachineUID(c.Context(), db.AdoptPortalMachineUIDParams{ID: rec.ID, PveUid: d.AdoptUID, ExpectedFirstSeen: rec.GuestFirstSeen}); err != nil {
				return none, fmt.Errorf("adopt the identity: %w", err)
			}
			rec.PveUid = d.AdoptUID
		}
	}
	allowed, err := mayHandOver(c, job.TargetClusterID, job.VmType)
	switch {
	case err != nil:
		return none, err
	case !allowed:
		return portalMovePlan{message: portalCheckNoTarget}, nil
	case !rec.OwnerID.Valid:
		return portalMovePlan{message: portalCheckNoOwner}, nil
	case rec.PveUid == "":
		return portalMovePlan{message: portalCheckNoUID}, nil
	}
	// A guest already there with this identity could be taken for the one arriving.
	twins, err := q.ListGuestsByUID(c.Context(), db.ListGuestsByUIDParams{ClusterID: job.TargetClusterID, Uid: rec.PveUid, Type: rec.GuestType})
	if err != nil {
		return none, fmt.Errorf("look for the identity on the target: %w", err)
	}
	if len(twins) > 0 {
		return portalMovePlan{message: portalCheckTwin}, nil
	}
	return portalMovePlan{machine: pgtype.UUID{Bytes: rec.ID, Valid: true}, message: portalCheckMoves}, nil
}

// checks is the pre-flight's line for the plan.
func (p portalMovePlan) checks() []migration.CheckResult {
	if p.message == "" {
		return nil
	}
	return []migration.CheckResult{{Name: portalCheckName, Severity: migration.SeverityWarn, Message: p.message}}
}

// encodeChecks re-encodes a saved pre-flight report without the named check. Every job's goes
// through it, so the shape does not tell a report with a line dropped from an untouched one.
func encodeChecks(raw json.RawMessage, drop string) json.RawMessage {
	var report migration.PreFlightReport
	if len(raw) == 0 {
		return raw
	}
	if json.Unmarshal(raw, &report) != nil {
		return nil // what cannot be read cannot be stripped
	}
	if report.Checks == nil {
		return raw
	}
	report.Checks = slices.DeleteFunc(report.Checks, func(c migration.CheckResult) bool { return c.Name == drop })
	out, err := json.Marshal(report)
	if err != nil {
		return nil
	}
	return out
}

// hidePortalCheck drops the saved pre-flight's line about a handover for a caller who may not
// see it: the report is read with view:migration.
func hidePortalCheck(c fiber.Ctx, job db.MigrationJob, resp *migrationJobResponse) error {
	if !bytes.Contains(resp.CheckResults, []byte(`"`+portalCheckName+`"`)) {
		return nil
	}
	sees, err := seesPortalMachine(c, job.SourceClusterID, job.VmType)
	if err != nil || sees {
		return err
	}
	resp.CheckResults = encodeChecks(resp.CheckResults, portalCheckName)
	return nil
}
