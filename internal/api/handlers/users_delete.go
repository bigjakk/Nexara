package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// portalOwnsMachinesKey is the check constraint (000177) that refuses to leave an active
// portal machine without an owner.
const portalOwnsMachinesKey = "portal_machines_owner_or_detached"

// detachMachinesField acknowledges the owns_machines refusal: sent with the refusal's confirm
// value, the delete detaches the machines the refusal listed.
const detachMachinesField = "detach_machines"

const (
	ownsMachinesMessage       = "This account owns portal machines: deleting it detaches them, and everyone on them loses portal access"
	ownsHiddenMachinesMessage = "This account owns portal machines you cannot manage: someone who can must detach them or delete the account"
	userNotFoundMessage       = "User not found"
	machinesChangedMessage    = "The account's portal machines changed while it was being deleted: try again"
	deleteNotDoneMessage      = "Failed to delete user: nothing was changed."
	deleteUnconfirmedMessage  = "The delete could not be confirmed: it may have happened, or not. Reload the list to see."
)

// errMachinesChanged is a delete whose account no longer owns exactly the machines it was
// confirmed for: a handover to or from the account landed in between.
var errMachinesChanged = errors.New("the account's portal machines changed")

// ownedMachineJSON is one machine of the owns_machines refusal.
type ownedMachineJSON struct {
	ID          uuid.UUID `json:"id"`
	ClusterID   uuid.UUID `json:"cluster_id"`
	ClusterName string    `json:"cluster_name"`
	Vmid        int32     `json:"vmid"`
	Kind        string    `json:"kind"`
	Name        string    `json:"name"`
}

// accountRemoval is what a delete took with the account: the machines it owned, detached, and its
// places on other people's machines.
type accountRemoval struct {
	detached []db.DetachPortalMachinesOwnedByRow
	left     []db.RemovePortalMembershipsOfRow
}

// Delete handles DELETE /api/v1/users/:id. An account that owns active portal machines cannot
// simply go (portal_machines_owner_or_detached refuses it): the answer is the owns_machines
// gate listing them, and the delete sent again with the gate's confirm value as detach_machines
// detaches them and deletes the account in one transaction. Either way the account leaves the
// machines it is a member of, each audited.
func (h *UserHandler) Delete(c fiber.Ctx, p *apischema.Params) error {
	id, err := parseParamUUID(p.String("id"))
	if err != nil {
		return err
	}

	if id == auth.SystemUserID {
		return fiber.NewError(fiber.StatusForbidden, "Cannot delete the system account")
	}

	// Prevent self-deletion
	callerID, _ := c.Locals("user_id").(uuid.UUID)
	if callerID == id {
		return fiber.NewError(fiber.StatusForbidden, "Cannot delete your own account")
	}

	user, err := h.queries.GetUserByID(c.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, userNotFoundMessage)
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get user")
	}

	var want []uuid.UUID // the machines the delete may detach: none without detach_machines
	if p.Has(detachMachinesField) {
		if want, err = h.confirmedMachines(c, user, p.String(detachMachinesField)); err != nil {
			return renderConfirmRequired(c, err)
		}
	}
	gone, unconfirmed, err := h.deleteAccount(c, user.ID, want)
	if errors.Is(err, errMachinesChanged) {
		return renderConfirmRequired(c, h.ownsMachinesRefusal(c, user.ID))
	}
	if err != nil && !unconfirmed {
		return err
	}
	h.auditUserDeleted(c, user, gone, unconfirmed)
	if err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// confirmedMachines is what a delete sent with detach_machines detaches: the active machines the
// account owns now, provided confirm is their owns_machines confirm value and the caller sees and
// manages each one (manage:portal, and view on its kind, at its cluster, as the staff machine list
// shows them). Otherwise the answer is the refusal again, with what the account owns now (no
// confirm value while it owns one the caller cannot see).
func (h *UserHandler) confirmedMachines(c fiber.Ctx, user db.User, confirm string) ([]uuid.UUID, error) {
	owned, err := h.queries.ListPortalMachinesOwnedBy(c.Context(), pgtype.UUID{Bytes: user.ID, Valid: true})
	if err != nil {
		return nil, deleteNotDone("list the account's machines", user.ID, err)
	}
	want := rowIDs(owned, func(m db.ListPortalMachinesOwnedByRow) uuid.UUID { return m.ID })
	if len(owned) > 0 {
		shown, err := portalMachinesShown(c, owned)
		if err != nil {
			return nil, err
		}
		// The hidden check comes first: no confirm value detaches a machine the caller cannot see.
		if len(shown) < len(owned) || confirm != ownedMachinesConfirm(user.ID, want) {
			return nil, ownsMachinesGate(user.ID, owned, shown)
		}
	}
	return want, nil
}

// deleteAccount deletes the account in one transaction. It first detaches the active machines the
// account owns, which must be exactly want (none, for a delete sent without detach_machines): a
// handover to or from the account since they were read is errMachinesChanged, and nothing changes.
// It then locks the account, so that no invite or handover adds it anywhere from there on (both take
// the machine, then the account, the order kept here), removes its places on active machines so that
// each can be audited (the cascade would drop them unrecorded), and deletes it. An active machine it
// owns by then is errMachinesChanged too: the owner check refuses the delete. The waits have the
// bound a deactivation has, the connection by its deadline and each lock by lock_timeout; the work
// has none, as the cascade through a long-lived account's history takes what it takes. unconfirmed
// is a COMMIT whose answer was lost, so the delete may have happened.
func (h *UserHandler) deleteAccount(c fiber.Ctx, userID uuid.UUID, want []uuid.UUID) (out accountRemoval, unconfirmed bool, err error) {
	if h.pool == nil {
		return out, false, fiber.NewError(fiber.StatusInternalServerError, deleteNotDoneMessage)
	}
	d := h.dbTimeout
	if d <= 0 {
		d = authDBTimeout
	}
	ctx := c.Context()
	beginCtx, cancelBegin := context.WithTimeout(ctx, d)
	// READ COMMITTED, as the other account transactions here pin it: each statement sees what
	// committed before it, so the check sees a handover that landed after the detach.
	tx, err := h.pool.BeginTx(beginCtx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	cancelBegin()
	if err != nil {
		return out, false, deleteNotDone("start the transaction", userID, err)
	}
	defer releaseTx(tx, "delete user")()
	qx := h.queries.WithTx(tx)

	if err := qx.SetLocalLockTimeout(ctx, fmt.Sprintf("%dms", max(d.Milliseconds(), 1))); err != nil {
		return accountRemoval{}, false, deleteNotDone("bound the lock waits", userID, err)
	}
	if out.detached, err = qx.DetachPortalMachinesOwnedBy(ctx, pgtype.UUID{Bytes: userID, Valid: true}); err != nil {
		return accountRemoval{}, false, deleteNotDone("detach the account's machines", userID, err)
	}
	got := rowIDs(out.detached, func(m db.DetachPortalMachinesOwnedByRow) uuid.UUID { return m.ID })
	if ownedMachinesConfirm(userID, got) != ownedMachinesConfirm(userID, want) {
		return accountRemoval{}, false, errMachinesChanged
	}
	if _, err := qx.LockUserForDelete(ctx, userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { // deleted by someone else since it was read: roll back
			return accountRemoval{}, false, fiber.NewError(fiber.StatusNotFound, userNotFoundMessage)
		}
		return accountRemoval{}, false, deleteNotDone("lock the account", userID, err)
	}
	if out.left, err = qx.RemovePortalMembershipsOf(ctx, userID); err != nil {
		return accountRemoval{}, false, deleteNotDone("take the account off its machines", userID, err)
	}
	n, err := qx.DeleteUser(ctx, userID)
	if err != nil {
		if ownsMachinesViolation(err) {
			return accountRemoval{}, false, errMachinesChanged
		}
		return accountRemoval{}, false, deleteNotDone("delete the account", userID, err)
	}
	if n == 0 {
		return accountRemoval{}, false, fiber.NewError(fiber.StatusNotFound, userNotFoundMessage)
	}
	if err := tx.Commit(ctx); err != nil {
		if !commitOutcomeUnknown(err) {
			return accountRemoval{}, false, deleteNotDone("commit the transaction", userID, err)
		}
		slog.Error("delete user: the commit's outcome is UNCONFIRMED; the account may be deleted, with its machines detached and its places removed",
			"user_id", userID, "error", err)
		if isTransientDBError(err) {
			return out, true, fiber.NewError(fiber.StatusServiceUnavailable, deleteUnconfirmedMessage)
		}
		return out, true, fiber.NewError(fiber.StatusInternalServerError, deleteUnconfirmedMessage)
	}
	return out, false, nil
}

// deleteNotDone answers a delete that changed nothing: 503 when the database was away
// (isTransientDBError), else 500, logged with the step and the account's id.
func deleteNotDone(step string, userID uuid.UUID, err error) error {
	if isTransientDBError(err) {
		slog.Warn("delete user: could not "+step+"; nothing was changed", "user_id", userID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, deleteNotDoneMessage)
	}
	slog.Error("delete user: failed to "+step+"; nothing was changed", "user_id", userID, "error", err)
	return fiber.NewError(fiber.StatusInternalServerError, deleteNotDoneMessage)
}

// ownsMachinesRefusal is the refusal of a delete whose account owns active portal machines, read
// afresh. Finding none means they left the account in the meantime: a 409 to try again.
func (h *UserHandler) ownsMachinesRefusal(c fiber.Ctx, userID uuid.UUID) error {
	owned, err := h.queries.ListPortalMachinesOwnedBy(c.Context(), pgtype.UUID{Bytes: userID, Valid: true})
	if err != nil {
		return deleteNotDone("list the account's machines", userID, err)
	}
	if len(owned) == 0 {
		return fiber.NewError(fiber.StatusConflict, machinesChangedMessage)
	}
	shown, err := portalMachinesShown(c, owned)
	if err != nil {
		return err
	}
	return ownsMachinesGate(userID, owned, shown)
}

// ownsMachinesGate is the owns_machines refusal: the machines the caller may see, whether the
// account owns others they may not, and, only when it does not, the confirm value that detaches
// the machines with the account.
func ownsMachinesGate(userID uuid.UUID, owned []db.ListPortalMachinesOwnedByRow, shown []ownedMachineJSON) *confirmRequiredError {
	gate := &confirmRequiredError{Code: "owns_machines", Message: ownsHiddenMachinesMessage,
		Fields: map[string]any{"machines": shown, "hidden": len(shown) < len(owned)}}
	if len(shown) == len(owned) {
		gate.Message = ownsMachinesMessage
		gate.AcknowledgeField = detachMachinesField
		gate.Fields["confirm"] = ownedMachinesConfirm(userID, rowIDs(owned, func(m db.ListPortalMachinesOwnedByRow) uuid.UUID { return m.ID }))
	}
	return gate
}

// portalMachinesShown is what the caller may see of owned: the machines in clusters where they hold
// manage:portal and may view the guest's kind, as the staff machine list shows them.
func portalMachinesShown(c fiber.Ctx, owned []db.ListPortalMachinesOwnedByRow) ([]ownedMachineJSON, error) {
	manage, err := accessibleClusters(c, "manage", "portal")
	if err != nil {
		return nil, err
	}
	view := map[string]clusterAccess{}
	for _, kind := range []string{"vm", "container"} {
		if view[kind], err = accessibleClusters(c, "view", kind); err != nil {
			return nil, err
		}
	}
	shown := make([]ownedMachineJSON, 0, len(owned))
	for _, m := range owned {
		kind := guestKind(m.GuestType)
		if !manage.PermitsCluster(m.ClusterID) || !view[kind].PermitsCluster(m.ClusterID) {
			continue
		}
		shown = append(shown, ownedMachineJSON{ID: m.ID, ClusterID: m.ClusterID, ClusterName: m.ClusterName,
			Vmid: m.Vmid, Kind: kind, Name: portalMachineName(m.GuestType, m.GuestRowType, m.GuestName, m.DisplayName)})
	}
	return shown, nil
}

// ownedMachinesConfirm is the confirm value of an account's machines: a digest of the account's id
// and theirs, in any order. It pins a delete to the account and the machines its refusal listed; it
// is not a secret.
func ownedMachinesConfirm(userID uuid.UUID, ids []uuid.UUID) string {
	sorted := slices.Clone(ids)
	slices.SortFunc(sorted, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	sum := sha256.New()
	sum.Write(userID[:])
	for _, id := range sorted {
		sum.Write(id[:])
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func rowIDs[T any](rows []T, id func(T) uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = id(r)
	}
	return out
}

// ownsMachinesViolation reports the check of 000177 refusing to leave an active portal machine
// without its owner.
func ownsMachinesViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgerrcode.CheckViolation && pgErr.ConstraintName == portalOwnsMachinesKey
}

// auditUserDeleted records a delete, then, under each machine's cluster, each machine it detached and
// each it took the account off (as staff Remove records a person, with the reason). Each row has its
// own follow-up deadline: a slow database delays the answer rather than lose a row. Every row of a
// delete that could not be confirmed says so.
func (h *UserHandler) auditUserDeleted(c fiber.Ctx, user db.User, gone accountRemoval, unconfirmed bool) {
	details := map[string]any{"email": user.Email}
	if len(gone.detached) > 0 {
		details["machines_detached"] = len(gone.detached)
	}
	if len(gone.left) > 0 {
		details["removed_from_machines"] = len(gone.left)
	}
	if unconfirmed {
		details["outcome"] = "unconfirmed"
	}
	raw, _ := json.Marshal(details)
	h.withFollowUp(c, func() {
		AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, "user", user.ID.String(), "user_deleted", raw)
	})
	machineRow := func(machine, cluster uuid.UUID, action string, details map[string]any) {
		details["machine_id"] = machine.String()
		if unconfirmed {
			details["outcome"] = "unconfirmed"
		}
		raw, _ := json.Marshal(details)
		h.withFollowUp(c, func() {
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster), "portal_machine", machine.String(), action, raw)
		})
	}
	for _, m := range gone.detached {
		machineRow(m.ID, m.ClusterID, "portal_machine_detached", map[string]any{"vmid": m.Vmid, "reason": "owner_deleted"})
	}
	for _, m := range gone.left {
		machineRow(m.MachineID, m.ClusterID, "portal_person_removed",
			map[string]any{"vmid": m.Vmid, "user_id": user.ID.String(), "reason": "account_deleted"})
	}
}
