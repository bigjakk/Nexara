package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/audit"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
)

// portalPeopleTx is what a people change does inside its one transaction: the invite's own
// queries (so portal.Invite shares it) plus the caller's standing and the member rows.
type portalPeopleTx interface {
	portal.InviteTx
	GetPortalAccess(ctx context.Context, arg db.GetPortalAccessParams) (db.GetPortalAccessRow, error)
	GetPortalPerson(ctx context.Context, arg db.GetPortalPersonParams) (db.GetPortalPersonRow, error)
	PortalAddressIsOnMachine(ctx context.Context, arg db.PortalAddressIsOnMachineParams) (bool, error)
	UpdatePortalMemberPermissions(ctx context.Context, arg db.UpdatePortalMemberPermissionsParams) (int64, error)
	RemovePortalMachineMember(ctx context.Context, arg db.RemovePortalMachineMemberParams) (int64, error)
}

// portalPeopleReader is the handler's own reads.
type portalPeopleReader interface {
	portal.ConfigQuerier
	GetPortalMachineOwner(ctx context.Context, id uuid.UUID) (db.GetPortalMachineOwnerRow, error)
	ListPortalPeople(ctx context.Context, machineID uuid.UUID) ([]db.ListPortalPeopleRow, error)
	GetPortalPerson(ctx context.Context, arg db.GetPortalPersonParams) (db.GetPortalPersonRow, error)
}

// PortalPeopleHandler is a machine's people as they manage them themselves: list, invite, change,
// remove, resend, leave. The invite is portal.Invite (the staff handover's), run inside the
// transaction that first re-checks the caller on the locked machine.
type PortalPeopleHandler struct {
	q      portalPeopleReader
	begin  func(ctx context.Context, fn func(portalPeopleTx) error) error
	deps   portal.InviteDeps // everything but Begin, which inviteDeps fills per call
	mailer portal.Mailer     // nil: no encryption key, so no invite can be sent
	pub    audit.Publisher   // nil allowed
	// record writes one audit row once its change has committed (AuditLog).
	record func(c fiber.Ctx, clusterID, machineID uuid.UUID, action string, details json.RawMessage)
}

// portalTxRunner runs fn in one read-committed transaction over queries bound to it.
func portalTxRunner[T any](pool *pgxpool.Pool, with func(pgx.Tx) T) func(context.Context, func(T) error) error {
	return func(ctx context.Context, fn func(T) error) (err error) {
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return fmt.Errorf("begin portal change: %w", err)
		}
		defer func() {
			rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				slog.Warn("portal change: rollback failed", "error", rbErr)
			}
		}()
		if err := fn(with(tx)); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit portal change: %w", err)
		}
		return nil
	}
}

// NewPortalPeopleHandler creates the handler. mailer may be nil.
func NewPortalPeopleHandler(pool *pgxpool.Pool, queries *db.Queries, eventPub *events.Publisher, mailer portal.Mailer) *PortalPeopleHandler {
	h := &PortalPeopleHandler{q: queries, mailer: mailer}
	if eventPub != nil { // a nil *events.Publisher in the interface would not compare equal to nil
		h.pub = eventPub
	}
	h.deps = portal.InviteDeps{Config: queries, Mailer: mailer, Events: h.pub}
	h.record = func(c fiber.Ctx, clusterID, machineID uuid.UUID, action string, details json.RawMessage) {
		AuditLog(c, queries, eventPub, ClusterUUID(clusterID), "portal_machine", machineID.String(), action, details)
	}
	h.begin = portalTxRunner(pool, func(tx pgx.Tx) portalPeopleTx { return queries.WithTx(tx) })
	return h
}

// The wire shapes.
type portalPersonJSON struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	IsOwner     bool      `json:"is_owner"`
	IsYou       bool      `json:"is_you"`
	Status      string    `json:"status"`
	Permissions []string  `json:"permissions"`
	CanManage   bool      `json:"can_manage"`
}

// invalidEmailMessage is the one sentence of every 422 invalid_email: a malformed address and an
// address that cannot be used read alike.
const invalidEmailMessage = "That address can't be invited."

// Local refusals; each has its own answer in peopleError.
var (
	errPeopleNotAllowed   = errors.New("portal people: not allowed on this person")
	errPeopleNotGrantable = errors.New("portal people: the caller does not hold what they grant")
	errPeopleLostRight    = errors.New("portal people: the caller no longer holds the permission")
	errPeopleNoPerson     = errors.New("portal people: not on this machine")
	errPeopleAlready      = errors.New("portal people: already on this machine")
	errPeopleNotInvited   = errors.New("portal people: already opened the machine")
	errPeopleIsOwner      = errors.New("portal people: the owner")
)

// peopleError maps what a people change returned to its fixed answer: never Proxmox text, a
// node, a cluster or a staff name.
func peopleError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, errPeopleNotAllowed):
		return portalFail(c, fiber.StatusForbidden, "not_allowed", "You can't change this person.", nil)
	case errors.Is(err, errPeopleNotGrantable), errors.Is(err, portal.ErrForbidden):
		return portalFail(c, fiber.StatusForbidden, "not_grantable", "You can only give permissions you hold", nil)
	case errors.Is(err, errPeopleLostRight):
		return fiber.NewError(fiber.StatusForbidden, "You do not have permission to do this")
	case errors.Is(err, errPeopleNoPerson), errors.Is(err, portal.ErrInviteeChanged):
		return portalFail(c, fiber.StatusNotFound, "person_not_found", "That person isn't on this machine.", nil)
	case errors.Is(err, errPeopleAlready):
		return portalFail(c, fiber.StatusConflict, "already_member", "That person already has access to this machine.", nil)
	case errors.Is(err, errPeopleNotInvited):
		return portalFail(c, fiber.StatusConflict, "not_invited", "That person has already opened this machine.", nil)
	case errors.Is(err, errPeopleIsOwner):
		return portalFail(c, fiber.StatusConflict, "is_owner", "The owner can't leave their machine.", nil)
	case errors.Is(err, portal.ErrTooManyPeople):
		return portalFail(c, fiber.StatusConflict, "too_many_people", "This machine already has the most people it can have.", nil)
	case errors.Is(err, portal.ErrInviteRateLimited):
		return portalFail(c, fiber.StatusTooManyRequests, "too_many_invites", "Too many invites for now. Try again later.", nil)
	case errors.Is(err, portal.ErrInvitesNotSetUp):
		return portalFail(c, fiber.StatusConflict, "invites_not_ready", "Invites aren't set up yet: ask your provider", nil)
	case errors.Is(err, portal.ErrInvalidInvite):
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_email", invalidEmailMessage, nil)
	case errors.Is(err, portal.ErrSuspended):
		return portalConflict("machine_suspended", "This machine is suspended")
	case errors.Is(err, portal.ErrNoAccess):
		return portalNotFound()
	}
	slog.Error("portal people change failed", "error", err)
	return fiber.NewError(fiber.StatusInternalServerError, "The change could not be made")
}

func portalStrings(in []portal.Permission) []string {
	out := make([]string, len(in))
	for i, p := range in {
		out[i] = string(p)
	}
	return out
}

// standing is the caller's rights on the machine, read under its lock.
type standing struct {
	isOwner bool
	perms   []portal.Permission // what the caller holds (portal.Held)
	denied  []string            // what the provider turned off for the machine
}

func (s standing) holds(p portal.Permission) bool { return slices.Contains(s.perms, p) }

// mayManage: the caller may change or remove the person whose stored set is stored, compared by what
// both hold on the machine now.
func (s standing) mayManage(stored []string) bool {
	return portal.MayManage(s.isOwner, s.perms, portal.Held(false, stored, s.denied), false)
}

// lock takes the machine's row lock and reads the caller's standing from the database, so a
// person removed (or cut down) since the gate cannot act on what the gate saw. need "" asks
// only that the caller is still on the machine.
func lockPortalMachine(ctx context.Context, tx portalPeopleTx, caller, machineID uuid.UUID, need portal.Permission) (db.GetPortalMachineForInviteRow, standing, error) {
	m, err := tx.GetPortalMachineForInvite(ctx, machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, standing{}, portal.ErrNoAccess
	}
	if err != nil {
		return m, standing{}, fmt.Errorf("lock machine: %w", err)
	}
	row, err := tx.GetPortalAccess(ctx, db.GetPortalAccessParams{UserID: caller, MachineID: machineID})
	if errors.Is(err, pgx.ErrNoRows) {
		return m, standing{}, portal.ErrNoAccess
	}
	if err != nil {
		return m, standing{}, fmt.Errorf("read caller: %w", err)
	}
	st := standing{isOwner: row.IsOwner, perms: portal.Held(row.IsOwner, row.MemberPermissions, row.DeniedPermissions), denied: row.DeniedPermissions}
	if need != "" {
		// Removing a person only takes access away: it works while suspended.
		if row.SuspendedAt.Valid && need != portal.UserDelete {
			return m, st, portal.ErrSuspended
		}
		if !st.holds(need) {
			return m, st, errPeopleLostRight
		}
	}
	return m, st, nil
}

func ownerIs(m db.GetPortalMachineForInviteRow, id uuid.UUID) bool {
	return m.OwnerID.Valid && uuid.UUID(m.OwnerID.Bytes) == id
}

// inviteDeps wires portal.Invite into one transaction that first runs pre; pre says whether the
// invite is due.
func (h *PortalPeopleHandler) inviteDeps(pre func(context.Context, portalPeopleTx) error) portal.InviteDeps {
	d := h.deps
	d.Begin = func(ctx context.Context, fn func(portal.InviteTx) error) error {
		return h.begin(ctx, func(tx portalPeopleTx) error {
			if err := pre(ctx, tx); err != nil {
				return err
			}
			return fn(tx)
		})
	}
	return d
}

// callerOf is the signed-in account.
func callerOf(c fiber.Ctx) (uuid.UUID, error) {
	id, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return uuid.Nil, fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	return id, nil
}

// viewOf shapes one person for the caller. can_manage is the subset rule, never for oneself or
// the owner.
func viewOf(caller uuid.UUID, st standing, id uuid.UUID, email string, perms []portal.Permission, owner, opened bool) portalPersonJSON {
	p := portalPersonJSON{ID: id, Email: portal.DisplayAddress(email), IsOwner: owner, IsYou: id == caller, Status: "active", Permissions: portalStrings(perms)}
	if !opened {
		p.Status = "invited"
	}
	p.CanManage = !owner && !p.IsYou && portal.MayManage(st.isOwner, st.perms, perms, false)
	return p
}

// portalAccessOf is the caller's access the gate left in the request, held to p again.
func portalAccessOf(c fiber.Ctx, p portal.Permission) (portal.Access, error) {
	a, ok := c.Locals(LocalsPortalAccess).(portal.Access)
	if !ok {
		slog.Error("portal people: the gate left no access in the request")
		return portal.Access{}, fiber.NewError(fiber.StatusInternalServerError, "Portal access not resolved")
	}
	if err := a.Allow(p); err != nil {
		return a, portalRefusal(err)
	}
	return a, nil
}

// List handles GET /portal/machines/:machine_id/users.
func (h *PortalPeopleHandler) List(c fiber.Ctx, _ *apischema.Params) error {
	a, err := portalAccessOf(c, portal.UserRead)
	if err != nil {
		return err
	}
	caller, err := callerOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	owner, err := h.q.GetPortalMachineOwner(ctx, a.MachineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return portalNotFound()
	}
	if err != nil {
		slog.Error("portal people: reading the owner failed", "machine_id", a.MachineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	members, err := h.q.ListPortalPeople(ctx, a.MachineID)
	if err != nil {
		slog.Error("portal people: reading the people failed", "machine_id", a.MachineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	ready, err := h.invitesReady(ctx)
	if err != nil {
		slog.Error("portal people: reading the invite settings failed", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	st := standing{isOwner: a.IsOwner, perms: a.Effective(), denied: a.Denied}
	// The owner opened the machine by definition: only members are ever "invited".
	items := []portalPersonJSON{viewOf(caller, st, owner.ID, owner.Email, portal.Held(true, nil, a.Denied), true, true)}
	for _, m := range members {
		items = append(items, viewOf(caller, st, m.UserID, m.Email, portal.Held(false, m.Permissions, a.Denied), false, m.FirstOpenedAt.Valid))
	}
	return c.JSON(fiber.Map{"items": items, "limit": a.PeopleLimit, "invites_ready": ready})
}

// invitesReady: the portal address and an email channel are set and mail can be sent.
func (h *PortalPeopleHandler) invitesReady(ctx context.Context) (bool, error) {
	if h.mailer == nil {
		return false, nil
	}
	s, err := portal.LoadSettings(ctx, h.q)
	if err != nil {
		return false, fmt.Errorf("load settings: %w", err)
	}
	r, err := portal.CheckReady(ctx, h.q, s)
	if err != nil {
		return false, fmt.Errorf("check ready: %w", err)
	}
	return r.Invites(), nil
}

// permissionsOf reads the body's permission list through portal.Normalize.
func permissionsOf(p *apischema.Params) ([]portal.Permission, error) {
	return portal.Normalize(portalPermissions(p.Strings("permissions")))
}

func portalPermissions(names []string) []portal.Permission {
	out := make([]portal.Permission, len(names))
	for i, s := range names {
		out[i] = portal.Permission(s)
	}
	return out
}

func invalidPermissions(c fiber.Ctx) error {
	return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_permissions", "Some of those permissions aren't valid.", nil)
}

// mailWord is the invite's mail outcome as the portal says it: sent, or failed.
func mailWord(m portal.MailOutcome) string {
	if m == portal.MailFailed {
		return "failed"
	}
	return "sent"
}

// Add handles POST /portal/machines/:machine_id/users. Every address gets the same answer.
func (h *PortalPeopleHandler) Add(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.UserCreate)
	if err != nil {
		return err
	}
	caller, err := callerOf(c)
	if err != nil {
		return err
	}
	email, err := portal.ParseInviteAddress(p.String("email"))
	if err != nil {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_email", invalidEmailMessage, nil)
	}
	perms, err := permissionsOf(p)
	if err != nil {
		return invalidPermissions(c)
	}
	if !portal.MayGrant(a.Effective(), perms) {
		return peopleError(c, errPeopleNotGrantable)
	}
	if h.mailer == nil {
		return peopleError(c, portal.ErrInvitesNotSetUp)
	}
	pre := func(ctx context.Context, tx portalPeopleTx) error {
		_, st, err := lockPortalMachine(ctx, tx, caller, a.MachineID, portal.UserCreate)
		if err != nil {
			return err
		}
		if !portal.MayGrant(st.perms, perms) {
			return errPeopleNotGrantable
		}
		// No row lock here: the invite takes the inviter's lock first and the account rows
		// after it, and a lock on an account row ahead of that could deadlock with the staff
		// handover, which runs the same invite.
		on, err := tx.PortalAddressIsOnMachine(ctx, db.PortalAddressIsOnMachineParams{MachineID: a.MachineID, Email: email})
		if err != nil {
			return fmt.Errorf("check address: %w", err)
		}
		if on {
			return errPeopleAlready
		}
		return nil
	}
	res, err := portal.Invite(c.Context(), h.inviteDeps(pre), portal.InviteRequest{
		InviterID: caller, MachineID: a.MachineID, Email: email, Role: portal.RoleMember, Permissions: perms,
		InviterPermissions: a.Effective(),
	})
	if err != nil {
		return peopleError(c, err)
	}
	h.audit(c, guest, a.MachineID, "portal_member_add", map[string]any{
		"target_user_id": res.UserID.String(), "permissions": portalStrings(perms),
	})
	st := standing{isOwner: a.IsOwner, perms: a.Effective(), denied: a.Denied}
	return c.JSON(fiber.Map{
		"person": viewOf(caller, st, res.UserID, email, perms, false, false),
		"mail":   mailWord(res.Mail),
	})
}

// audit writes an action's row after its commit: the machine, its VMID (which is what puts the
// row in the guest's History), the target and how it was done, never an address.
func (h *PortalPeopleHandler) audit(c fiber.Ctx, guest db.Vm, machineID uuid.UUID, action string, extra map[string]any) {
	details := map[string]any{"machine_id": machineID.String(), "vmid": guest.Vmid, "via": "portal"}
	for k, v := range extra {
		details[k] = v
	}
	raw, err := json.Marshal(details)
	if err != nil {
		slog.Error("portal people audit: encoding the details failed", "action", action, "error", err)
		return
	}
	h.record(c, guest.ClusterID, machineID, action, raw)
}

// auditTx writes the row inside the change's transaction; the returned func announces it after
// the commit.
func (h *PortalPeopleHandler) auditTx(ctx context.Context, tx portalPeopleTx, m db.GetPortalMachineForInviteRow, caller uuid.UUID, action string, extra map[string]any) (func(), error) {
	details := map[string]any{"machine_id": m.ID.String(), "vmid": m.Vmid, "via": "portal"}
	for k, v := range extra {
		details[k] = v
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return nil, fmt.Errorf("encode audit details: %w", err)
	}
	announce, err := audit.WriteDeferred(ctx, tx, h.pub, db.InsertAuditLogParams{
		ClusterID: pgtype.UUID{Bytes: m.ClusterID, Valid: true}, UserID: pgtype.UUID{Bytes: caller, Valid: true},
		ResourceType: "portal_machine", ResourceID: m.ID.String(), Action: action, Details: raw,
	})
	if err != nil {
		return nil, fmt.Errorf("audit %s: %w", action, err)
	}
	return announce, nil
}

// Update handles PUT /portal/machines/:machine_id/users/:user_id.
func (h *PortalPeopleHandler) Update(c fiber.Ctx, p *apischema.Params) error {
	a, _, err := portalGuestFor(c, portal.UserUpdate)
	if err != nil {
		return err
	}
	caller, err := callerOf(c)
	if err != nil {
		return err
	}
	target, err := parseParamUUID(p.String("user_id"))
	if err != nil {
		return err
	}
	perms, err := permissionsOf(p)
	if err != nil {
		return invalidPermissions(c)
	}
	if target == caller {
		return peopleError(c, errPeopleNotAllowed)
	}
	var (
		person   db.GetPortalPersonRow
		view     standing
		announce func()
	)
	err = h.begin(c.Context(), func(tx portalPeopleTx) error {
		announce = nil
		m, st, old, row, err := h.lockTarget(c.Context(), tx, caller, a.MachineID, target, portal.UserUpdate)
		if err != nil {
			return err
		}
		if !portal.MayGrant(st.perms, perms) {
			return errPeopleNotGrantable
		}
		n, err := tx.UpdatePortalMemberPermissions(c.Context(), db.UpdatePortalMemberPermissionsParams{
			MachineID: a.MachineID, UserID: target, Permissions: portalStrings(perms),
		})
		if err != nil {
			return fmt.Errorf("update permissions: %w", err)
		}
		if n == 0 {
			return errPeopleNoPerson
		}
		if announce, err = h.auditTx(c.Context(), tx, m, caller, "portal_member_update", map[string]any{
			"target_user_id": target.String(), "old_permissions": portalStrings(old), "new_permissions": portalStrings(perms),
		}); err != nil {
			return err
		}
		person, view = row, st
		return nil
	})
	if err != nil {
		return peopleError(c, err)
	}
	announce()
	return c.JSON(viewOf(caller, view, target, person.Email, perms, false, person.FirstOpenedAt.Valid))
}

// lockTarget is the common start of an update or a removal of another person, in the
// transaction: the machine locked, the caller's standing read, then the refusals in order.
func (h *PortalPeopleHandler) lockTarget(ctx context.Context, tx portalPeopleTx, caller, machineID, target uuid.UUID, need portal.Permission) (db.GetPortalMachineForInviteRow, standing, []portal.Permission, db.GetPortalPersonRow, error) {
	m, st, err := lockPortalMachine(ctx, tx, caller, machineID, need)
	if err != nil {
		return m, st, nil, db.GetPortalPersonRow{}, err
	}
	if ownerIs(m, target) {
		return m, st, nil, db.GetPortalPersonRow{}, errPeopleNotAllowed
	}
	row, err := tx.GetPortalPerson(ctx, db.GetPortalPersonParams{MachineID: machineID, UserID: target})
	if errors.Is(err, pgx.ErrNoRows) {
		return m, st, nil, row, errPeopleNoPerson
	}
	if err != nil {
		return m, st, nil, row, fmt.Errorf("read person: %w", err)
	}
	old := portal.ParseStored(row.Permissions) // for the audit row: all that is stored
	if !st.mayManage(row.Permissions) {
		return m, st, old, row, errPeopleNotAllowed
	}
	return m, st, old, row, nil
}

// Remove handles DELETE /portal/machines/:machine_id/users/:user_id.
func (h *PortalPeopleHandler) Remove(c fiber.Ctx, p *apischema.Params) error {
	a, err := portalAccessOf(c, portal.UserDelete) // not the guest: it works on any machine state
	if err != nil {
		return err
	}
	caller, err := callerOf(c)
	if err != nil {
		return err
	}
	target, err := parseParamUUID(p.String("user_id"))
	if err != nil {
		return err
	}
	if target == caller {
		return peopleError(c, errPeopleNotAllowed)
	}
	var announce func()
	err = h.begin(c.Context(), func(tx portalPeopleTx) error {
		announce = nil
		m, _, old, _, err := h.lockTarget(c.Context(), tx, caller, a.MachineID, target, portal.UserDelete)
		if err != nil {
			return err
		}
		n, err := tx.RemovePortalMachineMember(c.Context(), db.RemovePortalMachineMemberParams{MachineID: a.MachineID, UserID: target})
		if err != nil {
			return fmt.Errorf("remove person: %w", err)
		}
		if n == 0 {
			return errPeopleNoPerson
		}
		announce, err = h.auditTx(c.Context(), tx, m, caller, "portal_member_remove", map[string]any{
			"target_user_id": target.String(), "permissions": portalStrings(old),
		})
		return err
	})
	if err != nil {
		return peopleError(c, err)
	}
	announce()
	return c.SendStatus(fiber.StatusNoContent)
}

// Leave handles DELETE /portal/machines/:machine_id/membership: a member leaves. A read, so it
// works on a suspended or unavailable machine too.
func (h *PortalPeopleHandler) Leave(c fiber.Ctx, _ *apischema.Params) error {
	a, err := portalAccessOf(c, portal.MachineRead)
	if err != nil {
		return err
	}
	caller, err := callerOf(c)
	if err != nil {
		return err
	}
	if a.IsOwner {
		return peopleError(c, errPeopleIsOwner)
	}
	var announce func()
	err = h.begin(c.Context(), func(tx portalPeopleTx) error {
		announce = nil
		m, _, err := lockPortalMachine(c.Context(), tx, caller, a.MachineID, "")
		if err != nil {
			return err
		}
		if ownerIs(m, caller) {
			return errPeopleIsOwner
		}
		n, err := tx.RemovePortalMachineMember(c.Context(), db.RemovePortalMachineMemberParams{MachineID: a.MachineID, UserID: caller})
		if err != nil {
			return fmt.Errorf("leave: %w", err)
		}
		if n == 0 {
			return portal.ErrNoAccess
		}
		announce, err = h.auditTx(c.Context(), tx, m, caller, "portal_member_leave", map[string]any{"target_user_id": caller.String()})
		return err
	})
	if err != nil {
		return peopleError(c, err)
	}
	announce()
	return c.SendStatus(fiber.StatusNoContent)
}

// Resend handles POST /portal/machines/:machine_id/users/:user_id/resend: only for a person who
// has not opened the machine yet. A person without a password gets a new set-password link (the
// old one is spent); one with an account gets the access notice again.
func (h *PortalPeopleHandler) Resend(c fiber.Ctx, p *apischema.Params) error {
	a, guest, err := portalGuestFor(c, portal.UserCreate)
	if err != nil {
		return err
	}
	caller, err := callerOf(c)
	if err != nil {
		return err
	}
	target, err := parseParamUUID(p.String("user_id"))
	if err != nil {
		return err
	}
	if h.mailer == nil {
		return peopleError(c, portal.ErrInvitesNotSetUp)
	}
	person, err := h.q.GetPortalPerson(c.Context(), db.GetPortalPersonParams{MachineID: a.MachineID, UserID: target})
	if errors.Is(err, pgx.ErrNoRows) {
		return h.notAMember(c, a.MachineID, target)
	}
	if err != nil {
		slog.Error("portal people: reading the person failed", "machine_id", a.MachineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	if person.FirstOpenedAt.Valid {
		return peopleError(c, errPeopleNotInvited)
	}
	// Inside the invite's transaction the person must still be on the machine, still not opened it
	// and still be that address: a removal in between is not undone by the invite's add.
	pre := func(ctx context.Context, tx portalPeopleTx) error {
		_, st, err := lockPortalMachine(ctx, tx, caller, a.MachineID, portal.UserCreate)
		if err != nil {
			return err
		}
		now, err := tx.GetPortalPerson(ctx, db.GetPortalPersonParams{MachineID: a.MachineID, UserID: target})
		if errors.Is(err, pgx.ErrNoRows) {
			return errPeopleNoPerson
		}
		if err != nil {
			return fmt.Errorf("read person: %w", err)
		}
		if now.FirstOpenedAt.Valid {
			return errPeopleNotInvited
		}
		if now.Email != person.Email {
			return errPeopleNoPerson
		}
		// A new link replaces the person's earlier ones, on every machine they are invited to:
		// only someone who may manage them may do that.
		if !st.mayManage(now.Permissions) {
			return errPeopleNotAllowed
		}
		return nil
	}
	res, err := portal.Invite(c.Context(), h.inviteDeps(pre), portal.InviteRequest{
		InviterID: caller, MachineID: a.MachineID, Email: person.Email, Role: portal.RoleMember,
		InviterPermissions: a.Effective(), InviteeID: target,
	})
	if err != nil {
		return peopleError(c, err)
	}
	h.audit(c, guest, a.MachineID, "portal_invite_resend", map[string]any{"target_user_id": target.String()})
	return c.JSON(fiber.Map{"mail": mailWord(res.Mail)})
}

// notAMember: the id names nobody on the machine, or the owner (who has opened it).
func (h *PortalPeopleHandler) notAMember(c fiber.Ctx, machineID, target uuid.UUID) error {
	owner, err := h.q.GetPortalMachineOwner(c.Context(), machineID)
	if err != nil {
		slog.Error("portal people: reading the owner failed", "machine_id", machineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	if owner.ID == target {
		return peopleError(c, errPeopleNotInvited)
	}
	return peopleError(c, errPeopleNoPerson)
}
