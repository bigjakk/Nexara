package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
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
	"github.com/bigjakk/nexara/internal/safeconv"
)

// portalStaffRead is what the staff view of a machine reads; the transaction has it too.
type portalStaffRead interface {
	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (db.User, error)
	ListPortalMachineMembersForStaff(ctx context.Context, machineID uuid.UUID) ([]db.ListPortalMachineMembersForStaffRow, error)
}

// portalStaffReader is the handler's own (non-transactional) reads.
type portalStaffReader interface {
	portalStaffRead
	portal.ConfigQuerier
	GetActivePortalMachineByGuest(ctx context.Context, arg db.GetActivePortalMachineByGuestParams) (db.PortalMachine, error)
	ListPortalAdminMachines(ctx context.Context, clusterIDs []uuid.UUID) ([]db.ListPortalAdminMachinesRow, error)
}

// portalStaffTx is what a staff change does inside its one transaction: the invite's
// queries (so Invite shares it) plus the record's own.
type portalStaffTx interface {
	portal.InviteTx
	portalStaffRead
	LockActivePortalMachineByGuest(ctx context.Context, arg db.LockActivePortalMachineByGuestParams) (db.PortalMachine, error)
	InsertPortalMachine(ctx context.Context, arg db.InsertPortalMachineParams) error
	UpdatePortalMachineLimits(ctx context.Context, arg db.UpdatePortalMachineLimitsParams) (int64, error)
	RemoveAllPortalMachineMembers(ctx context.Context, machineID uuid.UUID) (int64, error)
	RemovePortalMachineMember(ctx context.Context, arg db.RemovePortalMachineMemberParams) (int64, error)
	SuspendPortalMachine(ctx context.Context, id uuid.UUID) (int64, error)
	ResumePortalMachine(ctx context.Context, id uuid.UUID) (int64, error)
	ConfirmPortalMachineIdentity(ctx context.Context, arg db.ConfirmPortalMachineIdentityParams) (int64, error)
	DetachPortalMachineByID(ctx context.Context, id uuid.UUID) (int64, error)
}

// PortalStaffHandler is the staff side of one handed-over machine: hand it over, change
// its owner and limits, suspend, resume, re-anchor, remove a person, resend an invite,
// detach; and the install-wide list of machines. Every change is one transaction with its
// audit row, and the handover is one with the invite it sends.
type PortalStaffHandler struct {
	q      portalStaffReader
	begin  func(ctx context.Context, fn func(portalStaffTx) error) error
	mailer portal.Mailer // nil: no encryption key, so no mail can go out
	pub    audit.Publisher
	// record writes one audit row once its change has committed: AuditLog, so the row, the event
	// and the syslog copy exist only for a change that happened.
	record func(c fiber.Ctx, clusterID, machineID uuid.UUID, action string, details json.RawMessage)
}

// NewPortalStaffHandler creates the handler. mailer may be nil.
func NewPortalStaffHandler(pool *pgxpool.Pool, queries *db.Queries, eventPub *events.Publisher, mailer portal.Mailer) *PortalStaffHandler {
	h := &PortalStaffHandler{q: queries, mailer: mailer}
	h.record = func(c fiber.Ctx, clusterID, machineID uuid.UUID, action string, details json.RawMessage) {
		AuditLog(c, queries, eventPub, ClusterUUID(clusterID), "portal_machine", machineID.String(), action, details)
	}
	if eventPub != nil { // a nil *events.Publisher in the interface would not compare equal to nil
		h.pub = eventPub
	}
	h.begin = func(ctx context.Context, fn func(portalStaffTx) error) (err error) {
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
		if err := fn(queries.WithTx(tx)); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit portal change: %w", err)
		}
		return nil
	}
	return h
}

// The wire shapes. The owner and the people carry the account's real status.
type staffMachineJSON struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	State           string    `json:"state"`
	Suspended       bool      `json:"suspended"`
	SnapshotLimit   int       `json:"snapshot_limit"`
	PeopleLimit     int       `json:"people_limit"`
	MemorySnapshots bool      `json:"memory_snapshots"`
	CreatedAt       string    `json:"created_at"`
}

type staffOwnerJSON struct {
	UserID      uuid.UUID `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Status      string    `json:"status"`
}

type staffPersonJSON struct {
	staffOwnerJSON
	Permissions []string `json:"permissions"`
}

// staffIdentityJSON is what staff compare before confirming a machine: what the record holds and
// what the guest on the VMID is now (null when there is none).
type staffIdentityJSON struct {
	Stored struct {
		Name      string `json:"name"`
		UID       string `json:"uid"`
		FirstSeen string `json:"first_seen"`
		Type      string `json:"type"`
	} `json:"stored"`
	Current *struct {
		Name      string `json:"name"`
		UID       string `json:"uid"`
		CreatedAt string `json:"created_at"`
		Type      string `json:"type"`
	} `json:"current"`
}

type staffPortalJSON struct {
	HandedOver bool              `json:"handed_over"`
	Machine    staffMachineJSON  `json:"machine"`
	Identity   staffIdentityJSON `json:"identity"`
	Owner      staffOwnerJSON    `json:"owner"`
	People     []staffPersonJSON `json:"people"`
	Mail       string            `json:"mail,omitempty"` // only on the answer to a PUT
}

type staffNotHandedOverJSON struct {
	HandedOver bool `json:"handed_over"`
	Defaults   struct {
		SnapshotLimit   int  `json:"snapshot_limit"`
		PeopleLimit     int  `json:"people_limit"`
		MemorySnapshots bool `json:"memory_snapshots"`
	} `json:"defaults"`
}

func accountStatus(pending bool) string {
	if pending {
		return "invited"
	}
	return "active"
}

// pendingAccount: a local account that has no password yet.
func pendingAccount(u db.User) bool { return u.PasswordHash == "" && u.AuthSource == "local" }

// staffMachineState is what the identity check would conclude, changing nothing: a record
// the check would detach reads as unavailable (the portal ends it on the next use).
func staffMachineState(rec portal.Record, g *portal.Guest) string {
	switch portal.Decide(rec, g).State {
	case portal.Available:
		return string(portal.Available)
	case portal.ReviewNeeded:
		return string(portal.ReviewNeeded)
	default:
		return string(portal.Unavailable)
	}
}

func guestOf(vm *db.Vm) *portal.Guest {
	if vm == nil {
		return nil
	}
	return &portal.Guest{UID: vm.Uid, CreatedAt: vm.CreatedAt, Type: vm.Type}
}

// view builds the StaffPortal answer of an active record.
func portalStaffView(ctx context.Context, q portalStaffRead, m db.PortalMachine) (staffPortalJSON, error) {
	var vm *db.Vm
	row, err := q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: m.ClusterID, Vmid: m.Vmid})
	switch {
	case err == nil:
		vm = &row
	case !errors.Is(err, pgx.ErrNoRows):
		return staffPortalJSON{}, fmt.Errorf("read guest: %w", err)
	}
	out := staffPortalJSON{HandedOver: true, People: []staffPersonJSON{}}
	out.Machine = staffMachineJSON{
		ID: m.ID, Name: m.DisplayName, Suspended: m.SuspendedAt.Valid,
		SnapshotLimit: int(m.SnapshotLimit), PeopleLimit: int(m.PeopleLimit), MemorySnapshots: m.MemorySnapshots, CreatedAt: m.CreatedAt.Format(time.RFC3339),
		State: staffMachineState(portal.Record{
			PveUID: m.PveUid, GuestFirstSeen: m.GuestFirstSeen, GuestType: m.GuestType, ReviewNeeded: m.ReviewNeededAt.Valid,
		}, guestOf(vm)),
	}
	out.Identity.Stored.Name, out.Identity.Stored.UID = m.DisplayName, m.PveUid
	out.Identity.Stored.FirstSeen, out.Identity.Stored.Type = m.GuestFirstSeen.Format(time.RFC3339Nano), m.GuestType
	if vm != nil {
		out.Machine.Name = vm.Name // staff see the guest's own name
		out.Identity.Current = &struct {
			Name      string `json:"name"`
			UID       string `json:"uid"`
			CreatedAt string `json:"created_at"`
			Type      string `json:"type"`
		}{vm.Name, vm.Uid, vm.CreatedAt.Format(time.RFC3339Nano), vm.Type}
	}
	if !m.OwnerID.Valid {
		return staffPortalJSON{}, errors.New("active record without an owner")
	}
	owner, err := q.GetUserByID(ctx, uuid.UUID(m.OwnerID.Bytes))
	if err != nil {
		return staffPortalJSON{}, fmt.Errorf("read owner: %w", err)
	}
	out.Owner = staffOwnerJSON{UserID: owner.ID, Email: owner.Email, DisplayName: owner.DisplayName, Status: accountStatus(pendingAccount(owner))}
	members, err := q.ListPortalMachineMembersForStaff(ctx, m.ID)
	if err != nil {
		return staffPortalJSON{}, fmt.Errorf("read people: %w", err)
	}
	for _, mu := range members {
		perms := mu.Permissions
		if perms == nil {
			perms = []string{}
		}
		out.People = append(out.People, staffPersonJSON{
			staffOwnerJSON: staffOwnerJSON{UserID: mu.UserID, Email: mu.Email, DisplayName: mu.DisplayName, Status: accountStatus(mu.Pending)},
			Permissions:    perms,
		})
	}
	return out, nil
}

// staffCall is one request's identity, and the audit rows its change owes once it has committed.
type staffCall struct {
	caller    uuid.UUID
	clusterID uuid.UUID
	vmid      int32
	rows      []staffAuditRow
}

type staffAuditRow struct {
	machineID uuid.UUID
	action    string
	extra     map[string]any
}

func (h *PortalStaffHandler) newCall(c fiber.Ctx, p *apischema.Params) (*staffCall, error) {
	caller, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return nil, fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return nil, err
	}
	return &staffCall{caller: caller, clusterID: clusterID, vmid: safeconv.Int32(int(p.Int("vmid")))}, nil
}

// owe queues an audit row for after the commit. Never a token, an address or a staff name: the
// machine, the guest's VMID and whatever extra the action needs.
func (sc *staffCall) owe(machineID uuid.UUID, action string, extra map[string]any) {
	sc.rows = append(sc.rows, staffAuditRow{machineID, action, extra})
}

// flush writes the owed rows. A row that cannot be encoded is logged; the change has happened.
func (h *PortalStaffHandler) flush(c fiber.Ctx, sc *staffCall) {
	for _, r := range sc.rows {
		details := map[string]any{"machine_id": r.machineID.String(), "vmid": sc.vmid}
		for k, v := range r.extra {
			details[k] = v
		}
		raw, err := json.Marshal(details)
		if err != nil {
			slog.Error("portal staff audit: encoding the details failed", "action", r.action, "error", err)
			continue
		}
		h.record(c, sc.clusterID, r.machineID, r.action, raw)
	}
	sc.rows = nil
}

// portalFail is a refusal with its own error code, in the envelope.
func portalFail(c fiber.Ctx, status int, slug, message string, details map[string]string) error {
	body := fiber.Map{"error": slug, "message": message}
	if details != nil {
		body["details"] = details
	}
	return c.Status(status).JSON(body)
}

var (
	errStaffNotHandedOver   = errors.New("portal: the guest is not handed over")
	errStaffGuestMissing    = errors.New("portal: the guest is not in this cluster")
	errStaffTemplate        = errors.New("portal: the guest is a template")
	errStaffConflict        = errors.New("portal: the machine changed while this request ran")
	errStaffNeedOwner       = errors.New("portal: a first handover needs an owner address")
	errStaffNotInReview     = errors.New("portal: the machine is not waiting for a confirmation")
	errStaffNotInvited      = errors.New("portal: the account already has a password")
	errStaffIsOwner         = errors.New("portal: the account owns the machine")
	errStaffNoPerson        = errors.New("portal: the person is not on the machine")
	errStaffIdentityChanged = errors.New("portal: the guest on the VMID is not the one reviewed")
)

// staffError maps what a change returned to its answer.
func staffError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, errStaffNotHandedOver):
		return fiber.NewError(fiber.StatusNotFound, "This guest is not handed over")
	case errors.Is(err, errStaffGuestMissing):
		return fiber.NewError(fiber.StatusNotFound, "Guest not found in this cluster")
	case errors.Is(err, errStaffNoPerson):
		return fiber.NewError(fiber.StatusNotFound, "That person is not on this machine")
	case errors.Is(err, errStaffTemplate):
		return portalFail(c, fiber.StatusConflict, "guest_is_template", "A template cannot be handed over.", nil)
	case errors.Is(err, errStaffConflict), errors.Is(err, portal.ErrNoAccess):
		return portalFail(c, fiber.StatusConflict, "conflict", "The machine changed while this request ran. Reload and try again.", nil)
	case errors.Is(err, errStaffNotInReview):
		return portalFail(c, fiber.StatusConflict, "not_in_review", "This machine is not waiting for a confirmation.", nil)
	case errors.Is(err, errStaffIdentityChanged):
		return portalFail(c, fiber.StatusConflict, "identity_changed", "The guest on this VMID is not the one you reviewed. Reload and compare again.", nil)
	case errors.Is(err, errStaffNotInvited):
		return portalFail(c, fiber.StatusConflict, "not_invited", "This person has already set a password.", nil)
	case errors.Is(err, errStaffIsOwner):
		return portalFail(c, fiber.StatusConflict, "is_owner", "This person owns the machine: change the owner instead.", nil)
	case errors.Is(err, errStaffNeedOwner):
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.",
			map[string]string{"owner_email": "is required to hand a machine over"})
	case errors.Is(err, portal.ErrInvitesNotSetUp):
		return portalInvitesNotSetUp(c)
	case errors.Is(err, portal.ErrInvalidInvite):
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.",
			map[string]string{"owner_email": "cannot be used for a portal account"})
	case errors.Is(err, portal.ErrTooManyPeople):
		return portalFail(c, fiber.StatusConflict, "too_many_people", "This machine already has the most people it can have.", nil)
	case errors.Is(err, portal.ErrInviteRateLimited):
		return portalFail(c, fiber.StatusTooManyRequests, "too_many_invites", "Too many invites in the last hour. Try again later.", nil)
	}
	slog.Error("portal staff change failed", "error", err)
	return fiber.NewError(fiber.StatusInternalServerError, "The change could not be made")
}

// guestKind is the RBAC resource of a guest type.
func guestKind(guestType string) string { return guestResource(guestType == "lxc") }

// handoverNeeds is what a caller must hold, on the cluster and for the guest's kind, to give a guest
// to someone: the portal's owner gets power, the console, settings and deletion, and nobody grants
// through it what they do not hold themselves.
var handoverNeeds = []string{"view", "execute", "console", "manage", "delete"}

func requireHandoverPerms(c fiber.Ctx, clusterID uuid.UUID, kind string, actions ...string) error {
	for _, a := range actions {
		if err := requireGuestActionPerm(c, a, kind, clusterID, "Handing over a "+kind); err != nil {
			return err
		}
	}
	return nil
}

// guestKindOf reads the kind of the guest on the VMID: the guest's own type, or the record's when the
// guest is gone. ok is false when neither exists.
func (h *PortalStaffHandler) guestKindOf(ctx context.Context, sc *staffCall, rec *db.PortalMachine) (kind string, ok bool, err error) {
	row, err := h.q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	switch {
	case err == nil:
		return guestKind(row.Type), true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return "", false, fmt.Errorf("read guest: %w", err)
	case rec != nil:
		return guestKind(rec.GuestType), true, nil
	}
	return "", false, nil
}

// Get handles GET /clusters/:cluster_id/guests/:vmid/portal. view on the guest's kind is needed, for
// the guest or the record that names it.
func (h *PortalStaffHandler) Get(c fiber.Ctx, p *apischema.Params) error {
	sc, err := h.newCall(c, p)
	if err != nil {
		return err
	}
	m, err := h.q.GetActivePortalMachineByGuest(c.Context(), db.GetActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	var rec *db.PortalMachine
	if err == nil {
		rec = &m
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return staffError(c, err)
	}
	kind, found, err := h.guestKindOf(c.Context(), sc, rec)
	if err != nil {
		return staffError(c, err)
	}
	if found {
		if err := requireHandoverPerms(c, sc.clusterID, kind, "view"); err != nil {
			return err
		}
	}
	if rec == nil {
		d, derr := portal.LoadDefaults(c.Context(), h.q)
		if derr != nil {
			return staffError(c, derr)
		}
		var out staffNotHandedOverJSON
		out.Defaults.SnapshotLimit, out.Defaults.PeopleLimit, out.Defaults.MemorySnapshots = d.SnapshotLimit, d.PeopleLimit, d.MemorySnapshots
		return c.JSON(out)
	}
	out, err := portalStaffView(c.Context(), h.q, m)
	if err != nil {
		return staffError(c, err)
	}
	return c.JSON(out)
}

// handover is what Put asks of the transaction.
type handover struct {
	machineID  uuid.UUID // the existing record's, or the id a new one will get
	isNew      bool
	kind       string // the guest's kind the caller was checked for
	ownerEmail string
	limit      *int32
	people     *int32
	memory     *bool
	defaults   portal.Defaults

	invited bool // set by the transaction: an invite ran in it
}

// prelude runs first inside the transaction: it locks or creates the record and reports whether
// the owner invite is to run. It runs again from scratch when the invite's retry does, so the
// audit rows it owes start over.
func (h *PortalStaffHandler) prelude(ctx context.Context, tx portalStaffTx, sc *staffCall, ho *handover) (invite bool, err error) {
	ho.invited, sc.rows = false, nil
	rec, err := tx.LockActivePortalMachineByGuest(ctx, db.LockActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if !ho.isNew {
			return false, errStaffConflict
		}
		if ho.ownerEmail == "" {
			return false, errStaffNeedOwner
		}
		vm, err := tx.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, errStaffGuestMissing
		}
		if err != nil {
			return false, fmt.Errorf("read guest: %w", err)
		}
		if vm.Template {
			return false, errStaffTemplate
		}
		if guestKind(vm.Type) != ho.kind {
			return false, errStaffConflict // another kind than the caller was checked for
		}
		limit, memory := int32(ho.defaults.SnapshotLimit), ho.defaults.MemorySnapshots //nolint:gosec // 0..100, checked by LoadDefaults
		if ho.limit != nil {
			limit = *ho.limit
		}
		people := int32(ho.defaults.PeopleLimit) //nolint:gosec // 0..20, checked by LoadDefaults
		if ho.people != nil {
			people = *ho.people
		}
		if ho.memory != nil {
			memory = *ho.memory
		}
		// The caller is the owner until the invite sets the real one, in this same transaction.
		if err := tx.InsertPortalMachine(ctx, db.InsertPortalMachineParams{
			ID: ho.machineID, ClusterID: sc.clusterID, Vmid: sc.vmid, GuestType: vm.Type, PveUid: vm.Uid,
			GuestFirstSeen: vm.CreatedAt, OwnerID: pgtype.UUID{Bytes: sc.caller, Valid: true},
			SnapshotLimit: limit, PeopleLimit: people, MemorySnapshots: memory, DisplayName: portal.GuestDisplayName(vm.Name),
			CreatedBy: pgtype.UUID{Bytes: sc.caller, Valid: true},
		}); err != nil {
			return false, fmt.Errorf("insert machine: %w", err)
		}
		sc.owe(ho.machineID, "portal_handover", map[string]any{"snapshot_limit": limit, "people_limit": people, "memory_snapshots": memory})
		ho.invited = true
		return true, nil
	case err != nil:
		return false, fmt.Errorf("lock machine: %w", err)
	}

	if ho.isNew || rec.ID != ho.machineID || guestKind(rec.GuestType) != ho.kind && ho.ownerEmail != "" {
		return false, errStaffConflict
	}
	if ho.ownerEmail != "" {
		change, err := h.ownerDiffers(ctx, tx, rec, ho.ownerEmail)
		if err != nil {
			return false, err
		}
		if change {
			// A new owner starts with nobody: the old owner's people go with them.
			if _, err := tx.RemoveAllPortalMachineMembers(ctx, rec.ID); err != nil {
				return false, fmt.Errorf("remove people: %w", err)
			}
			previous := ""
			if rec.OwnerID.Valid {
				previous = uuid.UUID(rec.OwnerID.Bytes).String()
			}
			sc.owe(rec.ID, "portal_owner_change", map[string]any{"previous_owner_id": previous})
			invite = true
		}
	}
	if ho.limit != nil || ho.people != nil || ho.memory != nil {
		arg := db.UpdatePortalMachineLimitsParams{ID: rec.ID}
		extra := map[string]any{}
		if ho.limit != nil {
			arg.SnapshotLimit = pgtype.Int4{Int32: *ho.limit, Valid: true}
			extra["snapshot_limit"] = *ho.limit
		}
		if ho.people != nil {
			arg.PeopleLimit = pgtype.Int4{Int32: *ho.people, Valid: true}
			extra["people_limit"] = *ho.people
		}
		if ho.memory != nil {
			arg.MemorySnapshots = pgtype.Bool{Bool: *ho.memory, Valid: true}
			extra["memory_snapshots"] = *ho.memory
		}
		n, err := tx.UpdatePortalMachineLimits(ctx, arg)
		if err != nil {
			return false, fmt.Errorf("update limits: %w", err)
		}
		if n == 0 {
			return false, errStaffConflict
		}
		sc.owe(rec.ID, "portal_limits_update", extra)
	}
	ho.invited = invite
	return invite, nil
}

// ownerDiffers: the address names someone other than the record's owner (ignoring case, as
// the invite matches an account).
func (h *PortalStaffHandler) ownerDiffers(ctx context.Context, tx portalStaffRead, rec db.PortalMachine, email string) (bool, error) {
	if !rec.OwnerID.Valid {
		return true, nil
	}
	owner, err := tx.GetUserByID(ctx, uuid.UUID(rec.OwnerID.Bytes))
	if err != nil {
		return false, fmt.Errorf("read owner: %w", err)
	}
	return !strings.EqualFold(owner.Email, strings.TrimSpace(email)), nil
}

// inviteDeps wires Invite into the staff transaction: the transaction Invite begins first
// runs pre, and runs the invite's own steps only when pre says an invite is due.
func (h *PortalStaffHandler) inviteDeps(pre func(context.Context, portalStaffTx) (bool, error)) portal.InviteDeps {
	return portal.InviteDeps{
		Config: h.q,
		Mailer: h.mailer,
		Events: h.pub,
		Begin: func(ctx context.Context, fn func(portal.InviteTx) error) error {
			return h.begin(ctx, func(tx portalStaffTx) error {
				due, err := pre(ctx, tx)
				if err != nil || !due {
					return err
				}
				return fn(tx)
			})
		},
	}
}

// Put handles PUT /clusters/:cluster_id/guests/:vmid/portal.
func (h *PortalStaffHandler) Put(c fiber.Ctx, p *apischema.Params) error {
	sc, err := h.newCall(c, p)
	if err != nil {
		return err
	}
	ho := handover{}
	problems := map[string]string{}
	if v, ok := p.OptString("owner_email"); ok {
		if ho.ownerEmail, err = portal.ParseInviteAddress(v); err != nil {
			problems["owner_email"] = "must be an email address"
		}
	}
	if v, ok := p.OptInt("snapshot_limit"); ok {
		if v < 0 || v > portal.MaxSnapshotLimit {
			problems["snapshot_limit"] = fmt.Sprintf("must be a whole number from 0 to %d", portal.MaxSnapshotLimit)
		} else {
			n := int32(v) //nolint:gosec // 0..100, checked above
			ho.limit = &n
		}
	}
	if v, ok := p.OptInt("people_limit"); ok {
		if v < 0 || v > portal.MaxPeopleLimit {
			problems["people_limit"] = fmt.Sprintf("must be a whole number from 0 to %d", portal.MaxPeopleLimit)
		} else {
			n := int32(v) //nolint:gosec // 0..20, checked above
			ho.people = &n
		}
	}
	if v, ok := p.OptBool("memory_snapshots"); ok {
		ho.memory = &v
	}
	if len(problems) > 0 {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.", problems)
	}

	ctx := c.Context()
	existing, err := h.q.GetActivePortalMachineByGuest(ctx, db.GetActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	var rec *db.PortalMachine
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if ho.ownerEmail == "" {
			return staffError(c, errStaffNeedOwner)
		}
		ho.isNew, ho.machineID = true, uuid.New()
	case err != nil:
		return staffError(c, err)
	default:
		ho.machineID, rec = existing.ID, &existing
	}
	kind, found, err := h.guestKindOf(ctx, sc, rec)
	if err != nil {
		return staffError(c, err)
	}
	if !found {
		return staffError(c, errStaffGuestMissing)
	}
	ho.kind = kind
	// A handover or a new owner gives the person what the caller could do with the guest: nobody
	// grants through the portal what they do not hold.
	if ho.isNew || ho.ownerEmail != "" {
		if err := requireHandoverPerms(c, sc.clusterID, kind, handoverNeeds...); err != nil {
			return err
		}
	}
	if ho.defaults, err = portal.LoadDefaults(ctx, h.q); err != nil {
		return staffError(c, err)
	}

	mail := "none"
	if ho.ownerEmail != "" {
		// The invite sets the owner; its transaction is the one that holds the record.
		res, err := portal.Invite(ctx, h.inviteDeps(func(ctx context.Context, tx portalStaffTx) (bool, error) {
			return h.prelude(ctx, tx, sc, &ho)
		}), portal.InviteRequest{
			InviterID: sc.caller, InviterIsStaff: true, MachineID: ho.machineID, Email: ho.ownerEmail, Role: portal.RoleOwner,
		})
		if err != nil {
			return staffError(c, err)
		}
		if ho.invited {
			mail = string(res.Mail)
		}
	} else if err := h.begin(ctx, func(tx portalStaffTx) error {
		_, err := h.prelude(ctx, tx, sc, &ho)
		return err
	}); err != nil {
		return staffError(c, err)
	}
	h.flush(c, sc)

	m, err := h.q.GetActivePortalMachineByGuest(ctx, db.GetActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	if err != nil {
		return staffError(c, err)
	}
	out, err := portalStaffView(ctx, h.q, m)
	if err != nil {
		return staffError(c, err)
	}
	out.Mail = mail
	return c.JSON(out)
}

// change runs one staff action on the guest's active record: locked and acted on in one
// transaction, its audit rows written once that has committed, answered 204. pre, when set, runs
// first with the record read (nil when there is none) and may refuse.
func (h *PortalStaffHandler) change(c fiber.Ctx, p *apischema.Params,
	pre func(c fiber.Ctx, sc *staffCall, rec *db.PortalMachine) error,
	act func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error) error {
	sc, err := h.newCall(c, p)
	if err != nil {
		return err
	}
	ctx := c.Context()
	if pre != nil {
		existing, err := h.q.GetActivePortalMachineByGuest(ctx, db.GetActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		var rec *db.PortalMachine
		switch {
		case err == nil:
			rec = &existing
		case !errors.Is(err, pgx.ErrNoRows):
			return staffError(c, err)
		}
		if err := pre(c, sc, rec); err != nil {
			return err
		}
	}
	if err := h.begin(ctx, func(tx portalStaffTx) error {
		sc.rows = nil
		rec, err := tx.LockActivePortalMachineByGuest(ctx, db.LockActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		if errors.Is(err, pgx.ErrNoRows) {
			return errStaffNotHandedOver
		}
		if err != nil {
			return fmt.Errorf("lock machine: %w", err)
		}
		return act(ctx, tx, sc, rec)
	}); err != nil {
		return staffError(c, err)
	}
	h.flush(c, sc)
	return c.SendStatus(fiber.StatusNoContent)
}

// Suspend handles POST …/portal/suspend.
func (h *PortalStaffHandler) Suspend(c fiber.Ctx, p *apischema.Params) error {
	return h.change(c, p, nil, func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error {
		if _, err := tx.SuspendPortalMachine(ctx, rec.ID); err != nil {
			return fmt.Errorf("suspend: %w", err)
		}
		sc.owe(rec.ID, "portal_suspend", nil)
		return nil
	})
}

// Resume handles POST …/portal/resume.
func (h *PortalStaffHandler) Resume(c fiber.Ctx, p *apischema.Params) error {
	return h.change(c, p, nil, func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error {
		if _, err := tx.ResumePortalMachine(ctx, rec.ID); err != nil {
			return fmt.Errorf("resume: %w", err)
		}
		sc.owe(rec.ID, "portal_resume", nil)
		return nil
	})
}

// ConfirmIdentity handles POST …/portal/confirm-identity: the record takes the guest now on the
// VMID as the one it was handed over for, but only the guest staff reviewed (expected_uid and
// expected_created_at are what GET showed as current) and only a machine whose identity check is
// waiting for it. The caller needs what a handover needs: confirming gives the owner this guest.
func (h *PortalStaffHandler) ConfirmIdentity(c fiber.Ctx, p *apischema.Params) error {
	expectedUID := p.String("expected_uid")
	expectedAt, perr := time.Parse(time.RFC3339Nano, p.String("expected_created_at"))
	if perr != nil {
		return portalFail(c, fiber.StatusUnprocessableEntity, "invalid_request", "Some of the fields are not valid.",
			map[string]string{"expected_created_at": "must be a time like 2026-01-02T03:04:05Z"})
	}
	checkedKind := "" // the kind the caller was checked for; "" when there was no guest to check
	pre := func(c fiber.Ctx, sc *staffCall, rec *db.PortalMachine) error {
		kind, found, err := h.guestKindOf(c.Context(), sc, rec)
		if err != nil {
			return staffError(c, err)
		}
		if !found {
			return nil // the transaction answers: nothing is handed over
		}
		checkedKind = kind
		return requireHandoverPerms(c, sc.clusterID, kind, handoverNeeds...)
	}
	return h.change(c, p, pre, func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error {
		vm, err := tx.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		if errors.Is(err, pgx.ErrNoRows) {
			return errStaffIdentityChanged
		}
		if err != nil {
			return fmt.Errorf("read guest: %w", err)
		}
		// The kind is read again here: the guest may have been replaced by one of the other
		// kind since the permission check, and the caller was checked for the first only.
		if vm.Template || vm.Type != rec.GuestType || guestKind(vm.Type) != checkedKind || vm.Uid != expectedUID || !vm.CreatedAt.Equal(expectedAt) {
			return errStaffIdentityChanged
		}
		// The decided state, not the stored review time: the check marks a record on its next use.
		state := portal.Decide(portal.Record{PveUID: rec.PveUid, GuestFirstSeen: rec.GuestFirstSeen, GuestType: rec.GuestType,
			ReviewNeeded: rec.ReviewNeededAt.Valid}, guestOf(&vm))
		if state.State != portal.ReviewNeeded {
			return errStaffNotInReview
		}
		n, err := tx.ConfirmPortalMachineIdentity(ctx, db.ConfirmPortalMachineIdentityParams{ID: rec.ID, PveUid: vm.Uid, GuestFirstSeen: vm.CreatedAt})
		if err != nil {
			return fmt.Errorf("confirm identity: %w", err)
		}
		if n == 0 {
			return errStaffConflict
		}
		sc.owe(rec.ID, "portal_identity_confirmed", map[string]any{"uid": vm.Uid, "created_at": vm.CreatedAt.Format(time.RFC3339Nano)})
		return nil
	})
}

// Detach handles DELETE …/portal: access ends, the record and its history stay.
func (h *PortalStaffHandler) Detach(c fiber.Ctx, p *apischema.Params) error {
	return h.change(c, p, nil, func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error {
		if _, err := tx.DetachPortalMachineByID(ctx, rec.ID); err != nil {
			return fmt.Errorf("detach: %w", err)
		}
		sc.owe(rec.ID, "portal_machine_detached", map[string]any{"reason": "staff"})
		return nil
	})
}

// RemovePerson handles DELETE …/portal/users/:user_id. The owner is not removed this way.
func (h *PortalStaffHandler) RemovePerson(c fiber.Ctx, p *apischema.Params) error {
	userID, err := parseParamUUID(p.String("user_id"))
	if err != nil {
		return err
	}
	return h.change(c, p, nil, func(ctx context.Context, tx portalStaffTx, sc *staffCall, rec db.PortalMachine) error {
		if rec.OwnerID.Valid && uuid.UUID(rec.OwnerID.Bytes) == userID {
			return errStaffIsOwner
		}
		n, err := tx.RemovePortalMachineMember(ctx, db.RemovePortalMachineMemberParams{MachineID: rec.ID, UserID: userID})
		if err != nil {
			return fmt.Errorf("remove person: %w", err)
		}
		if n == 0 {
			return errStaffNoPerson
		}
		sc.owe(rec.ID, "portal_person_removed", map[string]any{"user_id": userID.String()})
		return nil
	})
}

// Resend handles POST …/portal/users/:user_id/resend: a fresh set-password link for a person
// who has not set a password yet.
func (h *PortalStaffHandler) Resend(c fiber.Ctx, p *apischema.Params) error {
	sc, err := h.newCall(c, p)
	if err != nil {
		return err
	}
	userID, err := parseParamUUID(p.String("user_id"))
	if err != nil {
		return err
	}
	ctx := c.Context()
	rec, err := h.q.GetActivePortalMachineByGuest(ctx, db.GetActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
	if errors.Is(err, pgx.ErrNoRows) {
		return staffError(c, errStaffNotHandedOver)
	}
	if err != nil {
		return staffError(c, err)
	}
	target, err := h.q.GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return staffError(c, errStaffNoPerson)
	}
	if err != nil {
		return staffError(c, err)
	}
	req := portal.InviteRequest{InviterID: sc.caller, InviterIsStaff: true, MachineID: rec.ID, Email: target.Email, Role: portal.RoleOwner}
	isOwner := rec.OwnerID.Valid && uuid.UUID(rec.OwnerID.Bytes) == userID
	if !isOwner {
		req.Role = portal.RoleMember
		// The member is on the machine already, so these are never applied: an invite edits no one.
		members, err := h.q.ListPortalMachineMembersForStaff(ctx, rec.ID)
		if err != nil {
			return staffError(c, err)
		}
		found := false
		for _, mu := range members {
			if mu.UserID == userID {
				found = true
				for _, s := range mu.Permissions {
					if portal.Known(portal.Permission(s)) {
						req.Permissions = append(req.Permissions, portal.Permission(s))
					}
				}
			}
		}
		if !found {
			return staffError(c, errStaffNoPerson)
		}
	}
	if !pendingAccount(target) {
		return staffError(c, errStaffNotInvited)
	}
	// Inside the invite's transaction the person must still be on the machine and still waiting:
	// a removal that landed in between is not undone by the invite's add. A database error there is
	// an error, not a conflict.
	res, err := portal.Invite(ctx, h.inviteDeps(func(ctx context.Context, tx portalStaffTx) (bool, error) {
		sc.rows = nil
		locked, err := tx.LockActivePortalMachineByGuest(ctx, db.LockActivePortalMachineByGuestParams{ClusterID: sc.clusterID, Vmid: sc.vmid})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && locked.ID != rec.ID {
			return false, errStaffConflict
		}
		if err != nil {
			return false, fmt.Errorf("lock machine: %w", err)
		}
		u, err := tx.GetUserByID(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, errStaffConflict
		}
		if err != nil {
			return false, fmt.Errorf("read person: %w", err)
		}
		if !pendingAccount(u) || u.Email != target.Email {
			return false, errStaffConflict
		}
		if !isOwner {
			members, err := tx.ListPortalMachineMembersForStaff(ctx, rec.ID)
			if err != nil {
				return false, fmt.Errorf("read people: %w", err)
			}
			if !containsMember(members, userID) {
				return false, errStaffConflict
			}
		} else if !locked.OwnerID.Valid || uuid.UUID(locked.OwnerID.Bytes) != userID {
			return false, errStaffConflict
		}
		sc.owe(rec.ID, "portal_invite_resent", map[string]any{"user_id": userID.String()})
		return true, nil
	}), req)
	if err != nil {
		return staffError(c, err)
	}
	h.flush(c, sc)
	return c.JSON(fiber.Map{"mail": string(res.Mail)})
}

func containsMember(members []db.ListPortalMachineMembersForStaffRow, id uuid.UUID) bool {
	for _, m := range members {
		if m.UserID == id {
			return true
		}
	}
	return false
}

type staffMachineRowJSON struct {
	ID          uuid.UUID `json:"id"`
	ClusterID   uuid.UUID `json:"cluster_id"`
	ClusterName string    `json:"cluster_name"`
	Vmid        int32     `json:"vmid"`
	GuestName   string    `json:"guest_name"`
	Kind        string    `json:"kind"`
	OwnerEmail  string    `json:"owner_email"`
	OwnerStatus string    `json:"owner_status"`
	PeopleCount int64     `json:"people_count"`
	State       string    `json:"state"`
	Suspended   bool      `json:"suspended"`
}

// Machines handles GET /portal-admin/machines: every active machine in the clusters where the
// caller holds manage:portal.
func (h *PortalStaffHandler) Machines(c fiber.Ctx, _ *apischema.Params) error {
	access, err := accessibleClusters(c, "manage", "portal")
	if err != nil {
		return err
	}
	ids, query := clusterScopeFilter(access)
	if !query {
		return RespondItems(c, []staffMachineRowJSON{})
	}
	rows, err := h.q.ListPortalAdminMachines(c.Context(), ids)
	if err != nil {
		slog.Error("portal machines list failed", "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list the portal's machines")
	}
	// A row shows only to a caller who may view that kind of guest in its cluster.
	canView := map[string]clusterAccess{}
	for _, kind := range []string{"vm", "container"} {
		if canView[kind], err = accessibleClusters(c, "view", kind); err != nil {
			return err
		}
	}
	items := make([]staffMachineRowJSON, 0, len(rows))
	for _, r := range rows {
		if !access.PermitsCluster(r.ClusterID) || !canView[guestKind(r.GuestType)].PermitsCluster(r.ClusterID) {
			continue
		}
		var g *portal.Guest
		if r.GuestRowType.Valid {
			g = &portal.Guest{UID: r.GuestUid.String, CreatedAt: r.GuestCreatedAt.Time, Type: r.GuestRowType.String}
		}
		name := r.GuestName
		if g == nil {
			name = r.DisplayName
		}
		kind := "vm"
		if r.GuestType == "lxc" {
			kind = "container"
		}
		items = append(items, staffMachineRowJSON{
			ID: r.ID, ClusterID: r.ClusterID, ClusterName: r.ClusterName, Vmid: r.Vmid, GuestName: name, Kind: kind,
			OwnerEmail: r.OwnerEmail, OwnerStatus: accountStatus(r.OwnerPending), PeopleCount: r.PeopleCount,
			State: staffMachineState(portal.Record{
				PveUID: r.PveUid, GuestFirstSeen: r.GuestFirstSeen, GuestType: r.GuestType, ReviewNeeded: r.ReviewNeededAt.Valid,
			}, g),
			Suspended: r.SuspendedAt.Valid,
		})
	}
	return RespondItems(c, items)
}

// detachPortalOnDestroy ends the portal's record of a guest whose destroy was just dispatched:
// the VMID will name another guest one day, and nobody keeps access to this one's machine.
// The destroy has gone out, so a failure here is logged and not returned.
func detachPortalOnDestroy(c fiber.Ctx, q *db.Queries, pub *events.Publisher, clusterID uuid.UUID, vmid int32) {
	id, err := q.DetachPortalMachineByGuest(c.Context(), db.DetachPortalMachineByGuestParams{ClusterID: clusterID, Vmid: vmid})
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		slog.Error("portal: detaching the record of a destroyed guest failed", "cluster_id", clusterID, "vmid", vmid, "error", err)
		return
	}
	details, _ := json.Marshal(map[string]any{"vmid": vmid, "reason": "destroyed"})
	AuditLog(c, q, pub, ClusterUUID(clusterID), "portal_machine", id.String(), "portal_machine_detached", details)
}
